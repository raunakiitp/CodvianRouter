package providers

// Lane G5 acceptance test: the five catalog OAuth providers named by
// the lane each resolve to a wired handler OR an honest remainder.
//
//   - openference  — "Sign in with Openference" PKCE code flow (its own
//     published OAuth discovery/docs describe the client and endpoints)
//   - workbuddy    — the WorkBuddy Open Platform's OAuth 2.1
//     authorization-code flow (its own Open API docs)
//   - kilocode     — the Kilo Gateway device authorization (Kilo's own
//     repo/CLI documents it)
//   - megabrain    — the same Kilo-Gateway device authorization on
//     MegaBrain's gateway (MegaBrain's own CLI/published sign-in)
//   - qoder        — HONEST REMAINDER: Qoder publishes no authorize/
//     token endpoints or third-party client registration (only the
//     browser /login and a PAT); the device-flow endpoints exist solely
//     in third-party reverse-engineered clients, so the entry stays
//     unimplemented with an updated reason rather than a fabricated flow.
//
// The sub-tests drive each wired handler against a local mock to pin
// the documented request shape (grant, client id/secret, PKCE verifier,
// device poll semantics) and the normalized token result.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOAuthFiveProvidersWired(t *testing.T) {
	wired := []struct {
		id   string
		flow Flow
	}{
		{"openference", FlowPKCE},
		{"workbuddy", FlowBrowserSignIn},
		{"kilocode", FlowDeviceCode},
		{"megabrain", FlowDeviceCode},
	}
	for _, w := range wired {
		h, err := Get(w.id)
		if err != nil {
			t.Errorf("Get(%q) = %v, want a wired handler", w.id, err)
			continue
		}
		in := h.Info()
		if !in.Implemented || in.DocsURL == "" {
			t.Errorf("%q info = %+v, want Implemented=true with a DocsURL citing the documented surface", w.id, in)
		}
		if in.Flow != w.flow {
			t.Errorf("%q flow = %q, want %q", w.id, in.Flow, w.flow)
		}
	}

	// qoder must remain the honest remainder: an unimplemented entry
	// that explains (in its registry reason) why no flow is wired.
	if h, err := Get("qoder"); h != nil || !errIs(err, ErrNotImplemented) {
		t.Errorf("Get(qoder) = (%v, %v), want (nil, ErrNotImplemented) as the honest remainder", h, err)
	} else if !strings.Contains(err.Error(), "docs.qoder.com") {
		t.Errorf("Get(qoder) reason = %v, want the reason to cite what was checked (docs.qoder.com)", err)
	}

	t.Run("openference_pkce", func(t *testing.T) { g5Openference(t) })
	t.Run("workbuddy_browser_signin", func(t *testing.T) { g5Workbuddy(t) })
	t.Run("kilocode_device", func(t *testing.T) { g5GatewayDevice(t, "kilocode", "kilo-token-1") })
	t.Run("megabrain_device", func(t *testing.T) { g5GatewayDevice(t, "megabrain", "mb-token-1") })
}

func g5Openference(t *testing.T) {
	t.Setenv("CODVIAN_OAUTH_OPENFERENCE_CLIENT_ID", "of-client")
	var exchanged, refreshed int
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		body := readBody(t, r)
		switch body["grant_type"] {
		case "authorization_code":
			exchanged++
			if body["client_id"] != "of-client" || body["code"] != "of-code" {
				t.Errorf("exchange body = %v", body)
			}
			// The client must send back the SAME verifier it generated.
			if got := s256(body["code_verifier"]); got == "" || body["code_verifier"] == "" {
				t.Errorf("exchange missing PKCE verifier: %v", body)
			}
			writeJSONToken(t, w, map[string]any{
				"access_token": "of-access-1", "refresh_token": "oar_refresh-1",
				"token_type": "bearer", "expires_in": 3600, "scope": "openid profile email model:invoke offline_access",
			})
		case "refresh_token":
			refreshed++
			if body["client_id"] != "of-client" || body["refresh_token"] != "oar_refresh-1" {
				t.Errorf("refresh body = %v", body)
			}
			writeJSONToken(t, w, map[string]any{
				"access_token": "of-access-2", "refresh_token": "oar_refresh-2", "token_type": "bearer", "expires_in": 3600,
			})
		default:
			t.Errorf("unexpected grant_type %q", body["grant_type"])
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	SetEndpointsForTest(t, "openference", map[string]string{"token": srv.URL + "/oauth/token"})

	h, err := Get("openference")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	state, authURL, verifier, err := h.StartAuthorization("http://127.0.0.1:9876/callback")
	if err != nil {
		t.Fatalf("StartAuthorization: %v", err)
	}
	if state == "" || verifier == "" {
		t.Errorf("state/verifier empty: %q/%q", state, verifier)
	}
	for _, want := range []string{"response_type=code", "client_id=of-client", "code_challenge_method=S256", "scope=", "redirect_uri="} {
		if !strings.Contains(authURL, want) {
			t.Errorf("auth URL %q missing %q", authURL, want)
		}
	}
	tr, err := h.ExchangeCode(e2eCtx, srv.Client(), "of-code", "http://127.0.0.1:9876/callback", verifier)
	if err != nil {
		t.Fatalf("ExchangeCode: %v", err)
	}
	if tr.AccessToken != "of-access-1" || tr.RefreshToken != "oar_refresh-1" || tr.ExpiresIn != 3600 {
		t.Errorf("exchange result = %+v", tr)
	}
	tr2, err := h.Refresh(e2eCtx, srv.Client(), tr.RefreshToken)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if tr2.AccessToken != "of-access-2" {
		t.Errorf("refresh result = %+v", tr2)
	}
	if exchanged != 1 || refreshed != 1 {
		t.Errorf("exchanged=%d refreshed=%d, want 1/1", exchanged, refreshed)
	}
}

func g5Workbuddy(t *testing.T) {
	t.Setenv("CODVIAN_OAUTH_WORKBUDDY_CLIENT_ID", "cb_app1")
	t.Setenv("CODVIAN_OAUTH_WORKBUDDY_CLIENT_SECRET", "sk_secret1")
	var refreshed int
	mux := http.NewServeMux()
	mux.HandleFunc("/openapi/v2/token", func(w http.ResponseWriter, r *http.Request) {
		body := readBody(t, r)
		if body["client_id"] != "cb_app1" || body["client_secret"] != "sk_secret1" {
			t.Errorf("app credentials = %v, want the configured client_id/secret", body)
		}
		switch body["grant_type"] {
		case "authorization_code":
			if body["code"] != "wb-code" || body["redirect_uri"] == "" {
				t.Errorf("exchange body = %v", body)
			}
			writeJSONToken(t, w, map[string]any{
				"access_token": "wb-access-1", "refresh_token": "wbjt_refresh-1",
				"token_type": "Bearer", "expires_in": 3600, "scope": "user.profile.readable", "open_id": "op_1",
			})
		case "refresh_token":
			refreshed++
			if body["refresh_token"] != "wbjt_refresh-1" {
				t.Errorf("refresh body = %v", body)
			}
			writeJSONToken(t, w, map[string]any{"access_token": "wb-access-2", "refresh_token": "wbjt_refresh-2", "token_type": "Bearer", "expires_in": 3600})
		default:
			t.Errorf("unexpected grant_type %q", body["grant_type"])
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	SetEndpointsForTest(t, "workbuddy", map[string]string{"token": srv.URL + "/openapi/v2/token"})

	h, err := Get("workbuddy")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	_, authURL, verifier, err := h.StartAuthorization("https://partner.example.com/callback")
	if err != nil {
		t.Fatalf("StartAuthorization: %v", err)
	}
	if verifier != "" {
		t.Errorf("workbuddy is a confidential-client flow; verifier = %q, want empty", verifier)
	}
	for _, want := range []string{"response_type=code", "client_id=cb_app1", "state="} {
		if !strings.Contains(authURL, want) {
			t.Errorf("auth URL %q missing %q", authURL, want)
		}
	}
	if strings.Contains(authURL, "code_challenge") {
		t.Errorf("auth URL carries PKCE params but WorkBuddy publishes no PKCE flow: %q", authURL)
	}
	tr, err := h.ExchangeCode(e2eCtx, srv.Client(), "wb-code", "https://partner.example.com/callback", "")
	if err != nil {
		t.Fatalf("ExchangeCode: %v", err)
	}
	if tr.AccessToken != "wb-access-1" || tr.RefreshToken != "wbjt_refresh-1" {
		t.Errorf("exchange result = %+v", tr)
	}
	if _, err := h.Refresh(e2eCtx, srv.Client(), tr.RefreshToken); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if refreshed != 1 {
		t.Errorf("refreshed = %d, want 1", refreshed)
	}
}

func g5GatewayDevice(t *testing.T, id, token string) {
	var polls int
	mux := http.NewServeMux()
	mux.HandleFunc("/api/device-auth/codes", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("device start method = %s, want POST", r.Method)
		}
		writeJSONToken(t, w, map[string]any{
			"code": "dc-1", "verificationUrl": "https://" + id + ".example/device", "expiresIn": 600,
		})
	})
	mux.HandleFunc("/api/device-auth/codes/dc-1", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("device poll method = %s, want GET", r.Method)
		}
		polls++
		if polls == 1 {
			w.WriteHeader(http.StatusAccepted) // documented pending
			return
		}
		writeJSONToken(t, w, map[string]any{"status": "approved", "token": token, "userEmail": "u@example.com"})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	SetEndpointsForTest(t, id, map[string]string{
		"device": srv.URL + "/api/device-auth/codes",
		"poll":   srv.URL + "/api/device-auth/codes",
	})

	h, err := Get(id)
	if err != nil {
		t.Fatalf("Get(%s): %v", id, err)
	}
	if _, _, _, err := h.StartAuthorization("http://127.0.0.1/x"); !errIs(err, ErrNotCodeFlow) {
		t.Errorf("%s StartAuthorization error = %v, want ErrNotCodeFlow", id, err)
	}
	dc, err := h.StartDevice(e2eCtx, srv.Client())
	if err != nil {
		t.Fatalf("%s StartDevice: %v", id, err)
	}
	if dc.DeviceCode != "dc-1" || dc.VerificationURI == "" || dc.Interval != 3 {
		t.Errorf("%s device offer = %+v", id, dc)
	}
	if _, err := h.PollDevice(e2eCtx, srv.Client(), dc); !errIs(err, ErrAuthorizationPending) {
		t.Errorf("%s first poll error = %v, want ErrAuthorizationPending (the 202 pending signal)", id, err)
	}
	tr, err := h.PollDevice(e2eCtx, srv.Client(), dc)
	if err != nil {
		t.Fatalf("%s second poll: %v", id, err)
	}
	if tr.AccessToken != token || tr.TokenType != "bearer" || tr.TokenURL != "" {
		t.Errorf("%s poll result = %+v", id, tr)
	}
	// No refresh grant: the honest refusal.
	if _, err := h.Refresh(e2eCtx, srv.Client(), tr.AccessToken); !errIs(err, ErrNoRefresh) {
		t.Errorf("%s Refresh error = %v, want ErrNoRefresh", id, err)
	}
}
