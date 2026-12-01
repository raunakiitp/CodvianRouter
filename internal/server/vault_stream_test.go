package server

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/guardrails"
)

// simpleSealer is a reversible, stdlib-only Sealer for tests: base64 with a
// fixed prefix. Good enough to round-trip vault tokens in memory.
type simpleSealer struct{}

func (simpleSealer) Seal(plaintext []byte) (string, error) {
	return "testvault:" + base64.StdEncoding.EncodeToString(plaintext), nil
}

func (simpleSealer) Unseal(sealed string) ([]byte, error) {
	const prefix = "testvault:"
	if !strings.HasPrefix(sealed, prefix) {
		return nil, nil
	}
	return base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, prefix))
}

// TestStreamRestoreThenRedactOrdering proves the A8.4 stream restore-then-redact
// ordering on the live stream encoder: vault tokens are restored BEFORE the
// final redaction pass, per field (per chunk), so a restored PII value is
// caught by redaction and never reaches the client in plaintext.
//
// If the order were redact-then-restore, the [VAULT:email:...] token (not a
// PII match) would survive redaction, then be restored to the raw email and
// leak. With restore-then-redact the raw email never appears.
func TestStreamRestoreThenRedactOrdering(t *testing.T) {
	vault := guardrails.NewVault(simpleSealer{}, "")
	token, err := vault.Mint("email", "alice@example.com")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if !strings.HasPrefix(token, "[VAULT:email:") {
		t.Fatalf("token = %q, want a [VAULT:email:] token", token)
	}

	delta := "Receiving your address at " + token + " now."
	eng := &fakeEngine{deltas: []string{delta}}
	srv := newTestServer(t, eng, WithStaticKeys("test-key-123"),
		WithResponseSanitization(true), WithReversibleVault(vault))

	body := `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":true}`
	rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions", body, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	got := rec.Body.String()

	// Restore happened (the token is gone) and redaction happened after it
	// (the restored PII is redacted), i.e. restore-then-redact.
	if strings.Contains(got, "alice@example.com") {
		t.Fatalf("stream leaked the restored raw email: %s", got)
	}
	if strings.Contains(got, "[VAULT:") {
		t.Fatalf("stream carried an unredeemed vault token: %s", got)
	}
	if !strings.Contains(got, "[REDACTED:EMAIL]") {
		t.Fatalf("stream did not redact the restored PII (redact did not run after restore): %s", got)
	}
}
