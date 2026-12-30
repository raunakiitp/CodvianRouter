// Package config — G32 inbound Telegram chat bot operator settings.
//
// TelegramBotConfig is the explicit opt-in for the inbound Telegram
// chat bot (POST /api/telegram/update): Telegram-format chat updates
// are translated to canonical OpenAI chat completions at the server
// edge and served through the same engine as API clients (provider
// selection, strategy, guardrails, cost accounting, ledger), and the
// model's reply is sent back to the same Telegram chat.
//
// The whole feature is OFF unless the operator sets
// telegram_bot.enabled = true in the config file. There is no default
// secret, no default bot token and no default model: an operator who
// enables the bot must supply all three. webhook_secret is the value
// Telegram echoes back in the X-Telegram-Bot-Api-Secret-Token header
// on every webhook delivery (set it when calling setWebhook with
// secret_token); it is this route's credential — no gateway key is
// involved. bot_token is the Bot API token used to send replies;
// bot_api_base_url overrides the Bot API origin (default
// https://api.telegram.org) for deployments that front the Bot API
// with a local proxy.
package config

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/webhooks/integrations"
)

// DefaultTelegramBotAPIURL is the Bot API origin used when
// telegram_bot.bot_api_base_url is empty.
const DefaultTelegramBotAPIURL = "https://api.telegram.org"

// TelegramBotConfig is the operator opt-in block for the inbound
// Telegram chat bot. See the package-level comment above for the
// credential and defaulting rules.
type TelegramBotConfig struct {
	// Enabled turns the inbound bot on. Off by default: when false
	// (or when the whole block is absent) POST /api/telegram/update
	// answers 404 and no update is ever routed or answered.
	Enabled bool `json:"enabled"`

	// WebhookSecret is the shared secret Telegram echoes in the
	// X-Telegram-Bot-Api-Secret-Token header on every webhook
	// delivery. Required when enabled; every update is verified
	// against it (constant-time) before any processing.
	WebhookSecret string `json:"webhook_secret"`

	// BotToken is the Bot API token the gateway uses to send the
	// model's reply back to the chat. Required when enabled.
	BotToken string `json:"bot_token"`

	// Model is the model id every inbound chat message is routed to
	// through the normal chat path (provider selection, strategy,
	// guardrails, cost accounting). Required when enabled — the bot
	// never guesses a model.
	Model string `json:"model"`

	// BotAPIBaseURL overrides the Bot API origin replies are sent
	// to. Optional; empty means DefaultTelegramBotAPIURL.
	BotAPIBaseURL string `json:"bot_api_base_url,omitempty"`

	// SenderAllowlist is the optional list of Telegram user IDs
	// permitted to use the bot. When empty (or absent), all senders
	// are allowed. When non-empty, only senders whose From.ID is in
	// this list may route messages; others are refused honestly with
	// a 403 response before any chat path processing.
	SenderAllowlist []int64 `json:"sender_allowlist,omitempty"`
}

// Validate rejects an enabled block that is missing a required field
// or carries a malformed one. A disabled block is not validated:
// absent/empty fields are exactly what "off" looks like.
func (t *TelegramBotConfig) Validate() error {
	if t == nil || !t.Enabled {
		return nil
	}
	if strings.TrimSpace(t.WebhookSecret) == "" {
		return fmt.Errorf("config: telegram_bot.webhook_secret must not be empty when telegram_bot.enabled is true")
	}
	if err := integrations.ValidateTelegramToken(t.BotToken); err != nil {
		return fmt.Errorf("config: telegram_bot.bot_token: %v", err)
	}
	if strings.TrimSpace(t.Model) == "" {
		return fmt.Errorf("config: telegram_bot.model must not be empty when telegram_bot.enabled is true")
	}
	if u := t.BotAPIURL(); u != DefaultTelegramBotAPIURL {
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("config: telegram_bot.bot_api_base_url %q is not an http(s) URL", t.BotAPIBaseURL)
		}
	}
	return nil
}

// BotAPIURL returns the effective Bot API origin (the operator
// override or the Telegram default).
func (t *TelegramBotConfig) BotAPIURL() string {
	if t == nil || strings.TrimSpace(t.BotAPIBaseURL) == "" {
		return DefaultTelegramBotAPIURL
	}
	return strings.TrimRight(strings.TrimSpace(t.BotAPIBaseURL), "/")
}
