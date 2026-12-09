package providers

// Openference OAuth (catalog "openference").
//
// Flow: "Sign in with Openference" — an OAuth 2.0 authorization-code
// flow with PKCE (RFC 7636) against Openference's hosted authorization
// page, with a loopback redirect. Openference publishes the whole
// client surface in its own docs: the authorize and token endpoints,
// the scopes, S256 PKCE, and refresh tokens that ROTATE on every use
// (reuse revokes the family, so the rotated pair must be persisted).
// Access tokens are short-lived ES256 JWTs (~1 hour).
//
// Openference's docs also describe an RFC 8628 device flow for headless
// installs (POST /oauth/device, then poll /oauth/token with
// grant_type=urn:ietf:params:oauth:grant-type:device_code); this
// handler implements the browser PKCE code flow only.
//
// Openference publishes a first-party public client (its docs name the
// client id and note the client is first-party), so the flow takes no
// client secret. The operator supplies that client id through
// CODVIAN_OAUTH_OPENFERENCE_CLIENT_ID, mirroring the dashboard OAuth
// providers' env-based client configuration (the same convention as
// GitLab Duo), so deployments can register their own client if the
// first-party one is not offered to them.
//
// Sources:
//   - https://openference.com/.well-known/openid-configuration
//     (Openference's published OAuth discovery: authorize/token/device
//     endpoints, scopes, S256 challenge, token auth method none)
//   - Openference's published client-integration docs
//     (docs.openference.com — the OAuth client table: endpoints,
//     scopes, loopback PKCE, rotating refresh tokens, device flow)

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
)

const (
	openferenceClientIDEnv = "CODVIAN_OAUTH_OPENFERENCE_CLIENT_ID"
	openferenceAuthorize   = "https://openference.com/app/oauth/authorize"
	openferenceToken       = "https://openference.com/oauth/token"
	openferenceScopes      = "openid profile email model:invoke offline_access"
)

// openferenceClientID returns the operator-configured Openference
// client id (the docs publish a first-party public client).
func openferenceClientID() string {
	return strings.TrimSpace(os.Getenv(openferenceClientIDEnv))
}

type openferenceHandler struct {
	baseHandler
}

func openferenceInfo() Info {
	return Info{
		ID:          "openference",
		Name:        "Openference",
		Alias:       "of",
		Flow:        FlowPKCE,
		BaseURL:     "https://api.openference.com/v1",
		DocsURL:     "https://openference.com/.well-known/openid-configuration",
		Implemented: true,
	}
}

func (openferenceHandler) Info() Info { return openferenceInfo() }

// StartAuthorization builds Openference's PKCE authorization URL for
// the loopback redirect URI the operator's callback server listens on.
func (openferenceHandler) StartAuthorization(redirectURI string) (string, string, string, error) {
	if strings.TrimSpace(redirectURI) == "" {
		return "", "", "", fmt.Errorf("providers: openference: redirect_uri is required (Openference sends the browser back to the loopback callback)")
	}
	clientID := openferenceClientID()
	if clientID == "" {
		return "", "", "", fmt.Errorf("providers: openference: client id not configured (set %s to Openference's published OAuth client id; see openference.com/.well-known/openid-configuration)", openferenceClientIDEnv)
	}
	verifier, challenge, err := newPKCE()
	if err != nil {
		return "", "", "", err
	}
	state, err := newState()
	if err != nil {
		return "", "", "", err
	}
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", openferenceScopes)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	return state, endpoint("openference", "auth", openferenceAuthorize) + "?" + q.Encode(), verifier, nil
}

// ExchangeCode swaps the authorization code for tokens at Openference's
// token endpoint (form-encoded, PKCE, no client secret).
func (openferenceHandler) ExchangeCode(ctx context.Context, cl *http.Client, code, redirectURI, verifier string) (*TokenResult, error) {
	clientID := openferenceClientID()
	if clientID == "" {
		return nil, fmt.Errorf("providers: openference: client id not configured (set %s)", openferenceClientIDEnv)
	}
	if strings.TrimSpace(code) == "" {
		return nil, fmt.Errorf("providers: openference: authorization code is required")
	}
	if strings.TrimSpace(verifier) == "" {
		return nil, fmt.Errorf("providers: openference: PKCE code_verifier is required")
	}
	if strings.TrimSpace(redirectURI) == "" {
		return nil, fmt.Errorf("providers: openference: redirect_uri is required")
	}
	tokenURL := endpoint("openference", "token", openferenceToken)
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", verifier)
	form.Set("client_id", clientID)
	var resp oauthTokenResponse
	if err := postForm(ctx, cl, tokenURL, form, &resp, nil); err != nil {
		return nil, err
	}
	if resp.AccessToken == "" {
		return nil, fmt.Errorf("providers: openference: token response carried no access_token")
	}
	return resp.result(tokenURL), nil
}

// Refresh swaps the stored refresh token for a fresh (rotated) pair at
// Openference's token endpoint; Openference rotates refresh tokens on
// every use, so the rotated pair must be persisted.
func (openferenceHandler) Refresh(ctx context.Context, cl *http.Client, refreshToken string) (*TokenResult, error) {
	if strings.TrimSpace(refreshToken) == "" {
		return nil, ErrNoRefresh
	}
	clientID := openferenceClientID()
	if clientID == "" {
		return nil, fmt.Errorf("providers: openference: client id not configured (set %s)", openferenceClientIDEnv)
	}
	tokenURL := endpoint("openference", "token", openferenceToken)
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("client_id", clientID)
	var resp oauthTokenResponse
	if err := postForm(ctx, cl, tokenURL, form, &resp, nil); err != nil {
		return nil, err
	}
	if resp.AccessToken == "" {
		return nil, fmt.Errorf("providers: openference: refresh response carried no access_token")
	}
	return resp.result(tokenURL), nil
}

var _ Handler = openferenceHandler{}
