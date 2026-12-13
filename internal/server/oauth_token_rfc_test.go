package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// postToken posts a form-encoded /oauth/token request and returns the
// status + decoded error code/description.
func postToken(t *testing.T, srv *Server, form url.Values) (int, string, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "127.0.0.1:54321"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	srv.FlushAccessLog()
	var body struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body.Error, body.Description
}

// TestOAuthTokenRFC6749ErrorMapping pins every error mapping of the
// token endpoint: client-authentication failures are invalid_client
// with HTTP 401 (RFC 6749 section 5.2); a bad code presented by a
// KNOWN client is invalid_grant with HTTP 400; malformed requests and
// unsupported grants stay 400.
func TestOAuthTokenRFC6749ErrorMapping(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	iss, err := srv.oauthIssuer()
	if err != nil {
		t.Fatalf("issuer: %v", err)
	}
	client, secret, err := iss.RegisterClient("confidential", []string{"https://example.test/cb"}, nil, false)
	if err != nil {
		t.Fatalf("register client: %v", err)
	}

	// Unknown client_id -> 401 invalid_client.
	code, ecode, _ := postToken(t, srv, url.Values{
		"grant_type": {"authorization_code"}, "code": {"x"}, "client_id": {"oc_does_not_exist"},
		"redirect_uri": {"https://example.test/cb"}, "code_verifier": {"v"},
	})
	if code != http.StatusUnauthorized || ecode != "invalid_client" {
		t.Errorf("unknown client: status=%d error=%q, want 401 invalid_client", code, ecode)
	}

	// Known client + bad secret -> 401 invalid_client.
	code, ecode, _ = postToken(t, srv, url.Values{
		"grant_type": {"authorization_code"}, "code": {"x"}, "client_id": {client.ID},
		"redirect_uri": {"https://example.test/cb"}, "code_verifier": {"v"}, "client_secret": {"wrong" + secret},
	})
	if code != http.StatusUnauthorized || ecode != "invalid_client" {
		t.Errorf("bad secret: status=%d error=%q, want 401 invalid_client", code, ecode)
	}

	// Known client + correct secret + bad code -> 400 invalid_grant.
	code, ecode, _ = postToken(t, srv, url.Values{
		"grant_type": {"authorization_code"}, "code": {"not-a-real-code"}, "client_id": {client.ID},
		"redirect_uri": {"https://example.test/cb"}, "code_verifier": {"v"}, "client_secret": {secret},
	})
	if code != http.StatusBadRequest || ecode != "invalid_grant" {
		t.Errorf("bad code: status=%d error=%q, want 400 invalid_grant", code, ecode)
	}

	// Known client + bad refresh token -> 400 invalid_grant.
	code, ecode, _ = postToken(t, srv, url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {"nope"}, "client_id": {client.ID}, "client_secret": {secret},
	})
	if code != http.StatusBadRequest || ecode != "invalid_grant" {
		t.Errorf("bad refresh token: status=%d error=%q, want 400 invalid_grant", code, ecode)
	}

	// Missing grant_type -> 400 invalid_request.
	code, ecode, _ = postToken(t, srv, url.Values{"client_id": {client.ID}})
	if code != http.StatusBadRequest || ecode != "invalid_request" {
		t.Errorf("missing grant_type: status=%d error=%q, want 400 invalid_request", code, ecode)
	}

	// Unsupported grant -> 400 unsupported_grant_type.
	code, ecode, _ = postToken(t, srv, url.Values{"grant_type": {"client_credentials"}, "client_id": {client.ID}})
	if code != http.StatusBadRequest || ecode != "unsupported_grant_type" {
		t.Errorf("unsupported grant: status=%d error=%q, want 400 unsupported_grant_type", code, ecode)
	}
}

// TestOAuthGrantsSchemaHasNoDrift proves the handler accepts every
// grant the wire schema declares (oauthGrants is the single source
// both consume): each declared grant, sent with all of its declared
// fields present, must NOT answer unsupported_grant_type.
func TestOAuthGrantsSchemaHasNoDrift(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	for grant, fields := range oauthGrants {
		form := url.Values{}
		for _, f := range fields {
			if f == "grant_type" {
				form.Set("grant_type", grant) // the declared grant itself
				continue
			}
			form.Set(f, "value-"+f)
		}
		if grant == "authorization_code" {
			form.Set("redirect_uri", "https://example.test/cb")
		}
		_, ecode, desc := postToken(t, srv, form)
		if ecode == "unsupported_grant_type" {
			t.Errorf("grant %q is declared in oauthGrants but the handler rejects it as unsupported (%s)", grant, desc)
		}
		if ecode == "" {
			t.Errorf("grant %q with all fields set returned no error and no tokens (unexpected success with fake values)", grant)
		}
		if strings.Contains(desc, "grant_type") && strings.Contains(desc, "is not supported") {
			t.Errorf("grant %q: description reports unsupported (%s)", grant, desc)
		}
	}
}
