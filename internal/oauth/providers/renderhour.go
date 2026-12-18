package providers

// RenderHour OAuth (catalog "renderhour").
//
// Flow: OAuth 2.0 authorization code with PKCE (RFC 7636) against
// RenderHour's own published OAuth discovery document
// (https://renderhour.com/.well-known/oauth-authorization-server), which
// publishes:
//
//	authorize https://renderhour.com/oauth/authorize
//	token     https://renderhour.com/api/oauth/token
//	register  https://renderhour.com/api/oauth/register   (RFC 7591 dynamic
//	          client registration, public client — token_endpoint_auth_method "none")
//
// RenderHour's MCP docs sign in with "OAuth with PKCE": an MCP client
// registers a public client at the published registration endpoint and
// then runs authorize → code exchange → token. No client secret exists,
// so ExchangeCode and Refresh send only client_id (+ verifier / refresh
// token). The operator registers a client once through the published
// registration endpoint (RenderHour's MCP connector docs describe the
// same self-service registration) and supplies the client id through
// CODVIAN_OAUTH_RENDERHOUR_CLIENT_ID.
//
// Nothing here invents an endpoint: every URL below is verbatim from
// RenderHour's published discovery document.
//
// Sources:
//   - https://renderhour.com/.well-known/oauth-authorization-server
//     (RenderHour's published OAuth discovery: authorize /oauth/authorize,
//      token /api/oauth/token, register /api/oauth/register; grants
//      authorization_code + refresh_token; PKCE S256; public client,
//      no scopes_supported declared so no scope is requested)
//   - https://renderhour.com/mcp (MCP sign-in: "OAuth with PKCE", no
//      key pasted into the client; agents sign in through OAuth)

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
)

const (
	renderhourClientIDEnv = "CODVIAN_OAUTH_RENDERHOUR_CLIENT_ID"
	renderhourAuthorize   = "https://renderhour.com/oauth/authorize"
	renderhourToken       = "https://renderhour.com/api/oauth/token"
)

// renderhourClientID returns the operator-registered RenderHour public
// client id. RenderHour publishes a self-service RFC 7591 registration
// endpoint (discovery's registration_endpoint); this handler never
// invents a client id of its own.
func renderhourClientID() string {
	return strings.TrimSpace(os.Getenv(renderhourClientIDEnv))
}

type renderhourHandler struct {
	baseHandler
	info Info
}

func renderhourInfo() Info {
	return Info{
		ID:          "renderhour",
		Name:        "RenderHour",
		Flow:        FlowPKCE,
		BaseURL:     "https://renderhour.com/api/mcp",
		DocsURL:     "https://renderhour.com/.well-known/oauth-authorization-server",
		Implemented: true,
	}
}

func (h renderhourHandler) Info() Info { return h.info }

// StartAuthorization builds RenderHour's PKCE authorization URL for the
// loopback redirect URI the operator's callback server listens on.
func (h renderhourHandler) StartAuthorization(redirectURI string) (string, string, string, error) {
	if strings.TrimSpace(redirectURI) == "" {
		return "", "", "", fmt.Errorf("providers: renderhour: redirect_uri is required (RenderHour sends the browser back to the loopback callback)")
	}
	clientID := renderhourClientID()
	if clientID == "" {
		return "", "", "", fmt.Errorf("providers: renderhour: client id not configured (register a public client at https://renderhour.com/api/oauth/register and set %s)", renderhourClientIDEnv)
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
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	return state, endpoint("renderhour", "auth", renderhourAuthorize) + "?" + q.Encode(), verifier, nil
}

// ExchangeCode swaps the authorization code for tokens at RenderHour's
// token endpoint (form-encoded, PKCE, no client secret).
func (h renderhourHandler) ExchangeCode(ctx context.Context, cl *http.Client, code, redirectURI, verifier string) (*TokenResult, error) {
	clientID := renderhourClientID()
	if clientID == "" {
		return nil, fmt.Errorf("providers: renderhour: client id not configured (set %s)", renderhourClientIDEnv)
	}
	if strings.TrimSpace(code) == "" {
		return nil, fmt.Errorf("providers: renderhour: authorization code is required")
	}
	if strings.TrimSpace(verifier) == "" {
		return nil, fmt.Errorf("providers: renderhour: PKCE code_verifier is required")
	}
	if strings.TrimSpace(redirectURI) == "" {
		return nil, fmt.Errorf("providers: renderhour: redirect_uri is required")
	}
	tokenURL := endpoint("renderhour", "token", renderhourToken)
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
		return nil, fmt.Errorf("providers: renderhour: token response carried no access_token")
	}
	return resp.result(tokenURL), nil
}

// Refresh swaps the stored refresh token for fresh tokens at RenderHour's
// token endpoint (refresh_token grant, no client secret).
func (h renderhourHandler) Refresh(ctx context.Context, cl *http.Client, refreshToken string) (*TokenResult, error) {
	if strings.TrimSpace(refreshToken) == "" {
		return nil, ErrNoRefresh
	}
	clientID := renderhourClientID()
	if clientID == "" {
		return nil, fmt.Errorf("providers: renderhour: client id not configured (set %s)", renderhourClientIDEnv)
	}
	tokenURL := endpoint("renderhour", "token", renderhourToken)
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("client_id", clientID)
	var resp oauthTokenResponse
	if err := postForm(ctx, cl, tokenURL, form, &resp, nil); err != nil {
		return nil, err
	}
	if resp.AccessToken == "" {
		return nil, fmt.Errorf("providers: renderhour: refresh response carried no access_token")
	}
	return resp.result(tokenURL), nil
}

var _ Handler = renderhourHandler{}
