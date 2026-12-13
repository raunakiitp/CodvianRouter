package oauth

import (
	"errors"
	"testing"
	"time"
)

// The client-authentication-first ordering: a client-auth failure
// must map to the RFC 6749 section 5.2 invalid_client sentinels (the
// token endpoint answers 401), and must NOT consume the single-use
// code or the refresh token — a legitimate client exchanges afterward.
func TestExchangeCodeUnknownClientDoesNotBurnCode(t *testing.T) {
	iss, err := NewIssuer("")
	if err != nil {
		t.Fatalf("issuer: %v", err)
	}
	client, secret, err := iss.RegisterClient("legit", []string{"https://example.test/cb"}, nil, false)
	if err != nil {
		t.Fatalf("register client: %v", err)
	}
	challenge, method := CodeChallengeS256("verifier-value"), "S256"
	code, err := iss.Authorize(client.ID, "https://example.test/cb", nil, challenge, method, "operator", client.Scopes)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if code == "" {
		t.Fatal("authorize returned an empty code")
	}

	// An ATTACKER presents the intercepted code with their own
	// client_id: the issuer must answer the invalid_client sentinel
	// and must NOT burn the code.
	if _, err := iss.ExchangeCode(code, "oc_attacker", "https://example.test/cb", "verifier-value", ""); !errors.Is(err, ErrUnknownClient) {
		t.Fatalf("unknown client error = %v, want ErrUnknownClient", err)
	}
	resp, err := iss.ExchangeCode(code, client.ID, "https://example.test/cb", "verifier-value", secret)
	if err != nil {
		t.Fatalf("legitimate exchange after attacker attempt: %v (the code must not be burned by a client-auth failure)", err)
	}
	if resp.AccessToken == "" || resp.RefreshToken == "" {
		t.Fatal("legitimate exchange returned no tokens")
	}
}

func TestRefreshTokenUnknownClientDoesNotBurnToken(t *testing.T) {
	iss, err := NewIssuer("")
	if err != nil {
		t.Fatalf("issuer: %v", err)
	}
	client, secret, err := iss.RegisterClient("legit", []string{"https://example.test/cb"}, nil, false)
	if err != nil {
		t.Fatalf("register client: %v", err)
	}
	challenge, method := CodeChallengeS256("v"), "S256"
	code, err := iss.Authorize(client.ID, "https://example.test/cb", nil, challenge, method, "operator", client.Scopes)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if code == "" {
		t.Fatal("authorize returned an empty code")
	}
	first, err := iss.ExchangeCode(code, client.ID, "https://example.test/cb", "v", secret)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	time.Sleep(10 * time.Millisecond)

	if _, err := iss.RefreshToken(first.RefreshToken, "oc_attacker", ""); !errors.Is(err, ErrUnknownClient) {
		t.Fatalf("unknown client error = %v, want ErrUnknownClient", err)
	}
	rotated, err := iss.RefreshToken(first.RefreshToken, client.ID, secret)
	if err != nil {
		t.Fatalf("legitimate refresh after attacker attempt: %v (the token must not be burned by a client-auth failure)", err)
	}
	if rotated.AccessToken == "" {
		t.Fatal("rotated token response missing access_token")
	}
}

func TestExchangeCodeBadSecretIsInvalidClient(t *testing.T) {
	iss, err := NewIssuer("")
	if err != nil {
		t.Fatalf("issuer: %v", err)
	}
	client, secret, err := iss.RegisterClient("legit", []string{"https://example.test/cb"}, nil, false)
	if err != nil {
		t.Fatalf("register client: %v", err)
	}
	challenge, method := CodeChallengeS256("v"), "S256"
	code, err := iss.Authorize(client.ID, "https://example.test/cb", nil, challenge, method, "operator", client.Scopes)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if code == "" {
		t.Fatal("authorize returned an empty code")
	}
	if _, err := iss.ExchangeCode(code, client.ID, "https://example.test/cb", "v", "wrong-"+secret); !errors.Is(err, ErrInvalidClientCredentials) {
		t.Fatalf("bad secret error = %v, want ErrInvalidClientCredentials", err)
	}
}
