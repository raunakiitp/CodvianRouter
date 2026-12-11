// Package server — G32 inbound Telegram chat bot.
//
// POST /api/telegram/update receives Telegram webhook updates, verifies
// them against the operator-configured webhook secret BEFORE any
// processing, translates the inbound chat message into a canonical
// OpenAI chat-completions request and serves it through the SAME
// handler an API client hits (handleChatCompletions) — so provider
// selection, routing strategy, guardrails, budgets and cost
// accounting all behave exactly as for a normal API call, and the
// ledger records the routed message exactly like one. The model's
// reply is then sent back to the same Telegram chat through the Bot
// API sendMessage endpoint.
//
// Session handling: each chat's committed (user, assistant) turns are
// kept in memory and replayed as chat history, so a follow-up message
// in the same chat continues the conversation. A turn is committed
// only after its reply was actually sent; a refused turn (guardrail
// block, budget refusal, …) leaves nothing behind and gets no reply.
//
// HONEST LIMITS (not hidden):
//   - The endpoint is dark (404) unless config telegram_bot.enabled
//     is set. The webhook secret — not a gateway key — is the route's
//     credential, the same deliberate public-POST carve-out the guard
//     table review made for POST /oauth/token.
//   - Session history is in-memory only: a gateway restart starts
//     every chat fresh. Nothing is persisted, and history is capped
//     (telegramMaxSessionTurns) so a long chat cannot grow without
//     bound.
//   - Reply delivery is best-effort: a Bot API failure is logged and
//     surfaced in the handler's response body, never fabricated as a
//     success.
package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
)

// telegramSecretHeader is the request header Telegram sets on every
// webhook delivery when the bot's setWebhook call carried a
// secret_token. Verifying it is the route's authentication.
const telegramSecretHeader = "X-Telegram-Bot-Api-Secret-Token"

// telegramMaxSessionTurns caps the per-chat replayed history (in
// (user, assistant) turn pairs). Oldest turns are dropped first.
const telegramMaxSessionTurns = 20

// telegramSendTimeout bounds one Bot API sendMessage call.
const telegramSendTimeout = 10 * time.Second

// telegramBotHTTPClient is the Bot API delivery client. Production
// uses the SSRF-safe egress client (internal/egress) — the same
// boundary every other server-initiated request to an
// operator-configured URL goes through (webhook delivery). It is a
// variable so tests can point deliveries at an httptest origin, the
// same injection point webhookEgress (webhooks_api.go) offers for
// deterministic DNS.
var telegramBotHTTPClient = func() *http.Client {
	return defaultEgressGuard().Client(telegramSendTimeout, 0, nil)
}

// telegramTurn is one committed conversation turn in a chat session.
type telegramTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// telegramUser is the sender block of an inbound Telegram message
// (only the fields the gateway reads; the rest is ignored).
type telegramUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name,omitempty"`
}

// telegramChat identifies the chat a message belongs to. Telegram
// chat ids are int64 and negative for groups.
type telegramChat struct {
	ID int64 `json:"id"`
}

// telegramMessage is the message block of an update. Only text
// messages are routed; every other kind is acknowledged and ignored.
type telegramMessage struct {
	MessageID int64         `json:"message_id"`
	From      *telegramUser `json:"from,omitempty"`
	Chat      telegramChat  `json:"chat"`
	Text      string        `json:"text,omitempty"`
}

// telegramUpdate is the webhook body Telegram POSTs. Only the
// message / edited_message kinds carry a routable chat text; the
// other update kinds (callback_query, inline_query, …) are ignored.
type telegramUpdate struct {
	UpdateID      int64            `json:"update_id"`
	Message       *telegramMessage `json:"message,omitempty"`
	EditedMessage *telegramMessage `json:"edited_message,omitempty"`
}

// telegramChatCompletionResponse is the subset of the canonical OpenAI
// chat-completions response the bot needs to extract the reply text.
type telegramChatCompletionResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// telegramBotSettings returns the effective inbound bot settings, or
// nil when the operator has not opted in (the endpoint answers 404).
func (s *Server) telegramBotSettings() *config.TelegramBotConfig {
	if s.cfg == nil || s.cfg.TelegramBot == nil || !s.cfg.TelegramBot.Enabled {
		return nil
	}
	return s.cfg.TelegramBot
}

// handleTelegramUpdate serves POST /api/telegram/update (G32).
func (s *Server) handleTelegramUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	bot := s.telegramBotSettings()
	if bot == nil {
		// Off by default: dark, deliberately indistinguishable from
		// any other unconfigured route.
		writeError(w, http.StatusNotFound, "the inbound Telegram chat bot is disabled — set telegram_bot.enabled in the config to opt in")
		return
	}
	// Verify the webhook secret BEFORE accepting any update. The
	// compare is constant-time: the secret is this route's only
	// credential.
	secret := r.Header.Get(telegramSecretHeader)
	if secret == "" || subtle.ConstantTimeCompare([]byte(secret), []byte(bot.WebhookSecret)) != 1 {
		writeError(w, http.StatusUnauthorized, "invalid or missing "+telegramSecretHeader)
		return
	}
	var upd telegramUpdate
	if err := json.NewDecoder(r.Body).Decode(&upd); err != nil {
		writeError(w, http.StatusBadRequest, "invalid update body")
		return
	}
	msg := upd.Message
	if msg == nil {
		msg = upd.EditedMessage
	}
	if msg == nil || strings.TrimSpace(msg.Text) == "" {
		// Not a routable text update (photo, callback query, …):
		// acknowledge so Telegram does not retry, route nothing.
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}
	chatID := msg.Chat.ID
	userText := strings.TrimSpace(msg.Text)

	// Snapshot the session history plus this turn's user message.
	// The snapshot is NOT committed: the turn lands in the session
	// only after a reply was actually sent, so a refused turn
	// (guardrail block, budget refusal, …) leaves nothing behind.
	turns := s.telegramSessionTurns(chatID, userText)
	body, err := json.Marshal(map[string]any{
		"model":    bot.Model,
		"messages": turns,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Serve through the canonical chat path — the same handler, and
	// therefore the same provider selection, strategy, guardrails,
	// cost accounting and ledger recording, as any API client.
	inner := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	inner = inner.WithContext(r.Context())
	rec := httptest.NewRecorder()
	s.handleChatCompletions(rec, inner)
	if rec.Code != http.StatusOK {
		// Refused (guardrails, budget, invalid model, …): no reply
		// goes back to the chat and the refused turn is dropped.
		s.logger.Printf("telegram: chat %d not replied (chat path status %d)", chatID, rec.Code)
		writeJSON(w, http.StatusOK, map[string]any{"status": "not_replied", "chat_path_status": rec.Code})
		return
	}
	var resp telegramChatCompletionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		s.logger.Printf("telegram: chat %d not replied (unreadable chat path response: %v)", chatID, err)
		writeJSON(w, http.StatusOK, map[string]any{"status": "not_replied", "reason": "unreadable chat path response"})
		return
	}
	reply := ""
	if len(resp.Choices) > 0 {
		reply = strings.TrimSpace(resp.Choices[0].Message.Content)
	}
	if reply == "" {
		s.logger.Printf("telegram: chat %d not replied (empty model reply)", chatID)
		writeJSON(w, http.StatusOK, map[string]any{"status": "not_replied", "reason": "empty model reply"})
		return
	}
	if err := s.telegramSendMessage(bot, chatID, reply); err != nil {
		// Honest failure: nothing was sent, so the turn is not
		// committed and the caller sees the real error.
		s.logger.Printf("telegram: chat %d reply delivery failed: %v", chatID, err)
		writeJSON(w, http.StatusOK, map[string]any{"status": "not_replied", "reason": "reply delivery failed: " + err.Error()})
		return
	}
	s.telegramCommitTurn(chatID, userText, reply)
	writeJSON(w, http.StatusOK, map[string]any{"status": "replied"})
}

// telegramSessionTurns returns the per-chat history snapshot with the
// new user message appended (not committed — see handleTelegramUpdate).
func (s *Server) telegramSessionTurns(chatID int64, userText string) []telegramTurn {
	s.telegramMu.Lock()
	defer s.telegramMu.Unlock()
	if s.telegramTurns == nil {
		s.telegramTurns = make(map[int64][]telegramTurn)
	}
	turns := make([]telegramTurn, 0, len(s.telegramTurns[chatID])+1)
	turns = append(turns, s.telegramTurns[chatID]...)
	turns = append(turns, telegramTurn{Role: "user", Content: userText})
	return turns
}

// telegramCommitTurn appends a completed (user, assistant) turn to the
// chat's session history, dropping the oldest turns beyond the cap.
func (s *Server) telegramCommitTurn(chatID int64, userText, reply string) {
	s.telegramMu.Lock()
	defer s.telegramMu.Unlock()
	if s.telegramTurns == nil {
		s.telegramTurns = make(map[int64][]telegramTurn)
	}
	turns := append(s.telegramTurns[chatID],
		telegramTurn{Role: "user", Content: userText},
		telegramTurn{Role: "assistant", Content: reply},
	)
	if over := len(turns) - 2*telegramMaxSessionTurns; over > 0 {
		turns = append([]telegramTurn(nil), turns[over:]...)
	}
	s.telegramTurns[chatID] = turns
}

// telegramSendMessage sends the reply to the chat through the Bot API
// sendMessage endpoint (POST {base}/bot{token}/sendMessage). It
// performs a REAL delivery against the configured Bot API origin and
// requires an ok:true Bot API response; anything else is an error.
func (s *Server) telegramSendMessage(bot *config.TelegramBotConfig, chatID int64, text string) error {
	url := bot.BotAPIURL() + "/bot" + bot.BotToken + "/sendMessage"
	payload, err := json.Marshal(map[string]any{"chat_id": chatID, "text": text})
	if err != nil {
		return fmt.Errorf("encoding sendMessage body: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), telegramSendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("building sendMessage request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := telegramBotHTTPClient().Do(req)
	if err != nil {
		return fmt.Errorf("sendMessage call: %w", err)
	}
	defer func() { _, _ = io.Copy(io.Discard, resp.Body); _ = resp.Body.Close() }()
	var ack struct {
		OK          bool   `json:"ok"`
		Description string `json:"description,omitempty"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ack); err != nil {
		return fmt.Errorf("sendMessage status %d: unreadable Bot API response: %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK || !ack.OK {
		return fmt.Errorf("sendMessage status %d: Bot API answered ok=%v %s", resp.StatusCode, ack.OK, ack.Description)
	}
	return nil
}
