package providers

// WorkBuddy OAuth (catalog "workbuddy").
//
// Flow: the WorkBuddy Open Platform's OAuth 2.1 authorization-code flow
// — the third-party-app sign-in WorkBuddy documents for its Open API.
// A registered third-party application (a "Hardware app" or "Buddy
// app" on the WorkBuddy Open Platform) sends the user to WorkBuddy's
// authorize page with its client_id, redirect_uri and scopes; after the
// user approves, WorkBuddy redirects back with a single-use code
// (valid 10 minutes) that the app exchanges at the token endpoint for
// an access_token (1 hour), a refresh_token, and the user's open_id.
// Refresh uses the same token endpoint with grant_type=refresh_token.
//
// This is a confidential-client flow: the app authenticates with its
// client_id AND client_secret (the secret must never ship in a client),
// and WorkBuddy's published surface has no PKCE parameter. The client
// credentials are per-application — WorkBuddy publishes no universal
// client — so the operator supplies them via
// CODVIAN_OAUTH_WORKBUDDY_CLIENT_ID / CODVIAN_OAUTH_WORKBUDDY_CLIENT_SECRET.
//
// Source: https://open.workbuddy.cn/en/docs/openapi
// (Auth API: GET /openapi/v2/authorize parameters, the code callback,
// POST /openapi/v2/token for authorization_code and refresh_token, the
// response fields access_token/refresh_token/expires_in/scope, and the
// 400 authorization_pending / slow_down device-poll error codes).

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
)

const (
	workbuddyClientIDEnv     = "CODVIAN_OAUTH_WORKBUDDY_CLIENT_ID"
	workbuddyClientSecretEnv = "CODVIAN_OAUTH_WORKBUDDY_CLIENT_SECRET"
	workbuddyAuthorize       = "https://www.workbuddy.cn/openapi/v2/authorize"
	workbuddyToken           = "https://www.workbuddy.cn/openapi/v2/token"
)

func workbuddyClientID() string     { return strings.TrimSpace(os.Getenv(workbuddyClientIDEnv)) }
func workbuddyClientSecret() string { return strings.TrimSpace(os.Getenv(workbuddyClientSecretEnv)) }

// workbuddyCreds returns the operator-configured application
// credentials, or an error naming the missing env var.
func workbuddyCreds() (string, string, error) {
	id, secret := workbuddyClientID(), workbuddyClientSecret()
	if id == "" || secret == "" {
		return "", "", fmt.Errorf("providers: workbuddy: application credentials not configured (set %s and %s from your WorkBuddy Open Platform app; see open.workbuddy.cn/en/docs/openapi)", workbuddyClientIDEnv, workbuddyClientSecretEnv)
	}
	return id, secret, nil
}

type workbuddyHandler struct {
	baseHandler
}

func workbuddyInfo() Info {
	return Info{
		ID:          "workbuddy",
		Name:        "WorkBuddy",
		Alias:       "wb",
		Flow:        FlowBrowserSignIn,
		DocsURL:     "https://open.workbuddy.cn/en/docs/openapi",
		Implemented: true,
	}
}

func (workbuddyHandler) Info() Info { return workbuddyInfo() }

// StartAuthorization builds the WorkBuddy Open Platform authorize URL
// with the operator's application id and the callback URL.
func (workbuddyHandler) StartAuthorization(redirectURI string) (string, string, string, error) {
	if strings.TrimSpace(redirectURI) == "" {
		return "", "", "", fmt.Errorf("providers: workbuddy: redirect_uri is required (must be a callback URL registered on your WorkBuddy app)")
	}
	clientID, _, err := workbuddyCreds()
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
	q.Set("state", state)
	return state, endpoint("workbuddy", "auth", workbuddyAuthorize) + "?" + q.Encode(), "", nil
}

// ExchangeCode swaps the authorization code for tokens at WorkBuddy's
// token endpoint (form-encoded; client id + secret authenticate the
// application).
func (workbuddyHandler) ExchangeCode(ctx context.Context, cl *http.Client, code, redirectURI, verifier string) (*TokenResult, error) {
	clientID, clientSecret, err := workbuddyCreds()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(code) == "" {
		return nil, fmt.Errorf("providers: workbuddy: authorization code is required")
	}
	if strings.TrimSpace(redirectURI) == "" {
		return nil, fmt.Errorf("providers: workbuddy: redirect_uri is required (must byte-match the authorize request)")
	}
	tokenURL := endpoint("workbuddy", "token", workbuddyToken)
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	var resp oauthTokenResponse
	if err := postForm(ctx, cl, tokenURL, form, &resp, nil); err != nil {
		return nil, err
	}
	if resp.AccessToken == "" {
		return nil, fmt.Errorf("providers: workbuddy: token response carried no access_token")
	}
	return resp.result(tokenURL), nil
}

// Refresh swaps the stored refresh token for fresh tokens at WorkBuddy's
// token endpoint (grant_type=refresh_token, app credentials).
func (workbuddyHandler) Refresh(ctx context.Context, cl *http.Client, refreshToken string) (*TokenResult, error) {
	if strings.TrimSpace(refreshToken) == "" {
		return nil, ErrNoRefresh
	}
	clientID, clientSecret, err := workbuddyCreds()
	if err != nil {
		return nil, err
	}
	tokenURL := endpoint("workbuddy", "token", workbuddyToken)
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	var resp oauthTokenResponse
	if err := postForm(ctx, cl, tokenURL, form, &resp, nil); err != nil {
		return nil, err
	}
	if resp.AccessToken == "" {
		return nil, fmt.Errorf("providers: workbuddy: refresh response carried no access_token")
	}
	return resp.result(tokenURL), nil
}

var _ Handler = workbuddyHandler{}
