// Table-driven tests for the chat-integration payload builders and the
// Telegram endpoint URL contract. The URL round trip is a security
// surface: the bot token lives in the URL path and the chat_id in the
// query, so a parsing or escaping regression would leak or corrupt
// delivery targets.
package integrations

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// testToken is a well-formed Bot API token: 9 digits, colon, 35 secret
// characters from [A-Za-z0-9_-].
const testToken = "123456789:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func TestParseKindTable(t *testing.T) {
	cases := map[string]struct {
		kind Kind
		ok   bool
	}{
		"slack":       {KindSlack, true},
		"  discord  ": {KindDiscord, true},
		"Telegram":    {KindTelegram, true},
		"":            {"", false},
		"email":       {"", false},
	}
	for in, want := range cases {
		k, ok := ParseKind(in)
		if ok != want.ok || (ok && k != want.kind) {
			t.Errorf("ParseKind(%q) = (%q, %v); want (%q, %v)", in, k, ok, want.kind, want.ok)
		}
	}
}

func TestKindValidMethod(t *testing.T) {
	for _, k := range []Kind{KindSlack, KindDiscord, KindTelegram} {
		if !k.Valid() {
			t.Errorf("Kind(%q).Valid() = false; want true", k)
		}
	}
	for _, k := range []Kind{"", "webhook", "teams"} {
		if k.Valid() {
			t.Errorf("Kind(%q).Valid() = true; want false", k)
		}
	}
}

func TestDiscordColorTable(t *testing.T) {
	cases := map[string]int{
		"test.ping":       DiscordColorTest,
		"quota.exceeded":  DiscordColorQuota,
		"budget.warning":  DiscordColorQuota,
		"chat.completed":  DiscordColorCompleted,
		"provider.failed": DiscordColorFailed,
		"other.event":     DiscordColorDefault,
	}
	for event, want := range cases {
		if got := DiscordColor(event); got != want {
			t.Errorf("DiscordColor(%q) = %#x; want %#x", event, got, want)
		}
	}
}

func TestSummaryTable(t *testing.T) {
	cases := []struct {
		name    string
		payload map[string]any
		want    string
	}{
		{"empty payload", map[string]any{}, ""},
		{"keys sorted", map[string]any{"zebra": 1, "alpha": "x"}, "alpha=x zebra=1"},
		{"values via %v", map[string]any{"ok": true, "n": 1.5}, "n=1.5 ok=true"},
	}
	for _, tc := range cases {
		if got := Summary(tc.payload); got != tc.want {
			t.Errorf("%s: Summary = %q; want %q", tc.name, got, tc.want)
		}
	}
}

func unmarshal(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("payload is not valid JSON: %v\n%s", err, raw)
	}
	return doc
}

// TestTransformSlackBodyShape: the Slack body is Block Kit — a section
// block with the bold event plus the sorted summary, and a context
// block carrying the RFC3339 timestamp and the product name.
func TestTransformSlackBodyShape(t *testing.T) {
	ts := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	raw, err := Transform(KindSlack, "chat.completed", map[string]any{"model": "m"}, "", ts)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	doc := unmarshal(t, raw)
	blocks := doc["blocks"].([]any)
	if len(blocks) != 2 {
		t.Fatalf("blocks = %d; want a section and a context block", len(blocks))
	}
	section := blocks[0].(map[string]any)
	if section["type"] != "section" {
		t.Errorf("first block type = %v; want section", section["type"])
	}
	text := section["text"].(map[string]any)
	if text["type"] != "mrkdwn" {
		t.Errorf("section text type = %v; want mrkdwn", text["type"])
	}
	if !strings.Contains(text["text"].(string), "*chat.completed*") {
		t.Errorf("section text %q does not carry the bold event", text["text"])
	}
	if !strings.Contains(text["text"].(string), "model=m") {
		t.Errorf("section text %q does not carry the summary", text["text"])
	}
	ctx := blocks[1].(map[string]any)
	if ctx["type"] != "context" {
		t.Errorf("second block type = %v; want context", ctx["type"])
	}
	elements := ctx["elements"].([]any)
	wantTS := "2026-03-04T05:06:07Z • codvian-router"
	if elements[0].(map[string]any)["text"] != wantTS {
		t.Errorf("context text = %v; want %q", elements[0].(map[string]any)["text"], wantTS)
	}
}

// TestTransformDiscordEmbedShape: one embed with the event title, the
// per-event colour, an RFC3339 timestamp, and one inline field per
// payload key (sorted).
func TestTransformDiscordEmbedShape(t *testing.T) {
	ts := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	raw, err := Transform(KindDiscord, "provider.failed", map[string]any{"b": 2, "a": 1}, "", ts)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	doc := unmarshal(t, raw)
	embeds := doc["embeds"].([]any)
	if len(embeds) != 1 {
		t.Fatalf("embeds = %d; want 1", len(embeds))
	}
	embed := embeds[0].(map[string]any)
	if embed["title"] != "provider.failed" {
		t.Errorf("title = %v", embed["title"])
	}
	color, ok := embed["color"].(float64)
	if !ok || int(color) != DiscordColorFailed {
		t.Errorf("color = %v; want %#x", embed["color"], DiscordColorFailed)
	}
	if embed["timestamp"] != "2026-03-04T05:06:07Z" {
		t.Errorf("timestamp = %v", embed["timestamp"])
	}
	fields := embed["fields"].([]any)
	if len(fields) != 2 {
		t.Fatalf("fields = %d; want one per payload key", len(fields))
	}
	if fields[0].(map[string]any)["name"] != "a" || fields[1].(map[string]any)["name"] != "b" {
		t.Errorf("field names = %v, %v; want sorted a, b", fields[0].(map[string]any)["name"], fields[1].(map[string]any)["name"])
	}
	for _, f := range fields {
		if f.(map[string]any)["inline"] != true {
			t.Errorf("field %v not inline", f.(map[string]any)["name"])
		}
	}
}

// TestTransformTelegramBodyEscapes: the Telegram text is MarkdownV2 —
// the event and summary must be escaped so a payload cannot inject
// formatting; an empty chat_id is refused.
func TestTransformTelegramBodyEscapes(t *testing.T) {
	if _, err := Transform(KindTelegram, "chat.completed", nil, "  ", time.Now()); err == nil {
		t.Error("Transform(telegram, empty chat_id) succeeded; want an error naming chat_id")
	}
	raw, err := Transform(KindTelegram, "chat.completed", map[string]any{"model": "m1"}, "42", time.Now())
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	doc := unmarshal(t, raw)
	if doc["chat_id"] != "42" {
		t.Errorf("chat_id = %v; want 42", doc["chat_id"])
	}
	if doc["parse_mode"] != "MarkdownV2" {
		t.Errorf("parse_mode = %v; want MarkdownV2", doc["parse_mode"])
	}
	text := doc["text"].(string)
	if !strings.Contains(text, `chat\.completed`) {
		t.Errorf("text %q does not escape the event's dot for MarkdownV2", text)
	}
	if !strings.Contains(text, `m1`) {
		t.Errorf("text %q lost the payload summary", text)
	}
}

// TestEscapeTelegramMarkdownTable: every MarkdownV2 metacharacter is
// preceded by a backslash, the backslash itself is escaped FIRST (so
// the added escapes survive), and ordinary text passes through.
func TestEscapeTelegramMarkdownTable(t *testing.T) {
	cases := map[string]string{
		"":      "",
		"plain": "plain",
		`*`:     `\*`,
		`\`:     `\\`,
		`a_b`:   `a\_b`,
		`a\*b`:  `a\\\*b`,
		`x{y}.`: `x\{y\}\.`,
	}
	for in, want := range cases {
		if got := EscapeTelegramMarkdown(in); got != want {
			t.Errorf("EscapeTelegramMarkdown(%q) = %q; want %q", in, got, want)
		}
	}
}

// TestParseTelegramURLTable: the Bot API URL yields token + chat_id;
// a wrong host, a non-bot path, a malformed token or a missing
// chat_id is refused.
func TestParseTelegramURLTable(t *testing.T) {
	good := "https://api.telegram.org/bot" + testToken + "/sendMessage?chat_id=-100200"
	token, chatID, err := ParseTelegramURL(good)
	if err != nil {
		t.Fatalf("ParseTelegramURL(good) = %v", err)
	}
	if token != testToken {
		t.Errorf("token = %q; want the full bot token", token)
	}
	if chatID != "-100200" {
		t.Errorf("chatID = %q; want -100200", chatID)
	}
	bad := map[string]string{
		"wrong host":      "https://evil.example/bot" + testToken + "/sendMessage?chat_id=1",
		"no bot prefix":   "https://api.telegram.org/abc/sendMessage?chat_id=1",
		"malformed token": "https://api.telegram.org/bot12345/sendMessage?chat_id=1",
		"no chat_id":      "https://api.telegram.org/bot" + testToken + "/sendMessage",
		"unparseable":     "://not-a-url",
	}
	for name, url := range bad {
		if _, _, err := ParseTelegramURL(url); err == nil {
			t.Errorf("%s: ParseTelegramURL(%q) succeeded; want an error", name, url)
		}
	}
}

// TestChatIDFromURLTable: the delivery-time read works on ANY host
// (the URL was validated at registration) and refuses a URL with no
// chat_id.
func TestChatIDFromURLTable(t *testing.T) {
	cid, err := ChatIDFromURL("https://mock.example/hook?chat_id=777")
	if err != nil || cid != "777" {
		t.Errorf("ChatIDFromURL = (%q, %v); want (777, nil)", cid, err)
	}
	if _, err := ChatIDFromURL("https://mock.example/hook"); err == nil {
		t.Error("missing chat_id accepted")
	}
	if _, err := ChatIDFromURL("://bad"); err == nil {
		t.Error("unparseable URL accepted")
	}
}

// TestTelegramChatIDHostValidation: the metadata-token read DOES
// check the host — a chat_id from a non-telegram URL is refused.
func TestTelegramChatIDHostValidation(t *testing.T) {
	if cid, err := TelegramChatID("https://api.telegram.org/bot" + testToken + "/sendMessage?chat_id=9"); err != nil || cid != "9" {
		t.Errorf("TelegramChatID = (%q, %v); want (9, nil)", cid, err)
	}
	if _, err := TelegramChatID("https://evil.example/hook?chat_id=9"); err == nil {
		t.Error("non-telegram host accepted")
	}
}

// TestBuildTelegramURLRoundTrip: Build → Parse is the identity on
// token and chat_id; a malformed token or an empty chat_id is refused.
func TestBuildTelegramURLRoundTrip(t *testing.T) {
	url, err := BuildTelegramURL(testToken, "-100 200")
	if err != nil {
		t.Fatalf("BuildTelegramURL: %v", err)
	}
	token, chatID, err := ParseTelegramURL(url)
	if err != nil {
		t.Fatalf("ParseTelegramURL(BuildTelegramURL(...)): %v (%s)", err, url)
	}
	if token != testToken {
		t.Errorf("round-trip token = %q; want %q", token, testToken)
	}
	if chatID != "-100 200" {
		t.Errorf("round-trip chatID = %q; want %q", chatID, "-100 200")
	}
	if _, err := BuildTelegramURL("bad", "1"); err == nil {
		t.Error("malformed token accepted")
	}
	if _, err := BuildTelegramURL(testToken, "  "); err == nil {
		t.Error("empty chat_id accepted")
	}
}

// TestTransformUnknownKindRefusedDetail: the error names the bad kind
// (config validation surfaces it to the operator).
func TestTransformUnknownKindRefusedDetail(t *testing.T) {
	_, err := Transform(Kind("pigeon"), "x", nil, "", time.Now())
	if err == nil || !strings.Contains(err.Error(), "pigeon") {
		t.Errorf("Transform(pigeon) = %v; want an error naming the kind", err)
	}
}
