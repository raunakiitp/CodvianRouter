package providers

// Kilo Code OAuth (catalog "kilocode") and MegaBrain (catalog
// "megabrain") share one OAuth 2.0 device-authorization surface: the
// "device" login method of the Kilo Gateway, which Kilo's own
// open-source CLI performs with `kilo auth login` and which MegaBrain's
// gateway is built on (MegaBrain's own CLI signs in the same way).
//
// The exchange, as Kilo's repository documents it step by step:
//
//	POST {base}/api/device-auth/codes ->
//	  {code, verificationUrl, expiresIn}
//	GET  {base}/api/device-auth/codes/{code}   (polled every 3s)
//	  202 -> pending
//	  200 -> {status:"approved", token, userEmail}   (the credential)
//	  403 -> denied
//	  410 -> expired
//
// The issued token is long-lived and the surface publishes NO refresh
// grant — re-login is the recovery — so TokenURL is empty and Refresh
// refuses with ErrNoRefresh rather than inventing an endpoint.
//
// Sources:
//   - Kilo: https://github.com/Kilo-Org/kilocode/issues/14991 (Kilo's
//     own repo: the `device` login method of the `kilo` integration,
//     the POST/GET /api/device-auth/codes endpoints and the
//     202/200/403/410 poll semantics) and https://kilo.ai/docs (the
//     `kilo auth login` CLI).
//   - MegaBrain: https://getmegabrain.com/help/get-started (the sign-in
//     "browser opens a page with a code; approve it") and its published
//     open-source CLI (@getmegabrain/cli), which performs the same
//     device authorization against api.getmegabrain.com.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// gatewayDeviceHandler is the documented Kilo-Gateway device-authorization
// flow, parameterized by the provider's info and API host. Its zero
// behaviour is safe: it holds no per-flow state (all state rides in the
// returned DeviceCode).
type gatewayDeviceHandler struct {
	baseHandler
	info Info
	base string // the API host carrying /api/device-auth/codes
}

func (h gatewayDeviceHandler) Info() Info { return h.info }

// StartDevice requests a one-time device code and the verification page.
func (h gatewayDeviceHandler) StartDevice(ctx context.Context, cl *http.Client) (*DeviceCode, error) {
	codesURL := endpoint(h.info.ID, "device", h.base+"/api/device-auth/codes")
	var resp struct {
		Code            string `json:"code"`
		VerificationURL string `json:"verificationUrl"`
		ExpiresIn       int    `json:"expiresIn"`
	}
	if err := postJSON(ctx, cl, codesURL, map[string]any{}, &resp, nil); err != nil {
		return nil, err
	}
	if resp.Code == "" || resp.VerificationURL == "" {
		return nil, fmt.Errorf("providers: %s: device-auth response missing code/verificationUrl", h.info.ID)
	}
	return &DeviceCode{
		DeviceCode:              resp.Code,
		VerificationURI:         resp.VerificationURL,
		VerificationURIComplete: resp.VerificationURL,
		ExpiresIn:               resp.ExpiresIn,
		Interval:                3, // the published client polls every 3 s
		state:                   map[string]string{"code": resp.Code},
	}, nil
}

// PollDevice polls the device code ONCE. 202 (or a "pending" status) is
// ErrAuthorizationPending; 200 with status "approved" hands back the
// long-lived token; 403/410 and any other status are terminal.
func (h gatewayDeviceHandler) PollDevice(ctx context.Context, cl *http.Client, dc *DeviceCode) (*TokenResult, error) {
	if dc == nil || dc.state["code"] == "" {
		return nil, fmt.Errorf("providers: %s: poll called without a device-code offer", h.info.ID)
	}
	pollURL := endpoint(h.info.ID, "poll", h.base+"/api/device-auth/codes") + "/" + url.PathEscape(dc.state["code"])
	status, raw, err := doTokenRaw(ctx, cl, pollURL, http.MethodGet, "", nil, nil)
	if err != nil {
		return nil, err
	}
	switch status {
	case http.StatusAccepted:
		return nil, ErrAuthorizationPending
	case http.StatusOK:
		var resp struct {
			Status string `json:"status"`
			Token  string `json:"token"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, fmt.Errorf("providers: %s: decode device-auth poll: %w", h.info.ID, err)
		}
		switch resp.Status {
		case "approved":
			if resp.Token == "" {
				return nil, fmt.Errorf("providers: %s: approved device-auth response carried no token", h.info.ID)
			}
			// Long-lived token, no refresh grant (see the file comment).
			return &TokenResult{AccessToken: resp.Token, TokenType: "bearer", TokenURL: ""}, nil
		case "pending":
			return nil, ErrAuthorizationPending
		}
		return nil, fmt.Errorf("providers: %s: device authorization ended with status %q", h.info.ID, resp.Status)
	case http.StatusForbidden:
		return nil, fmt.Errorf("providers: %s: device authorization denied", h.info.ID)
	case http.StatusGone:
		return nil, fmt.Errorf("providers: %s: device code expired", h.info.ID)
	}
	return nil, fmt.Errorf("providers: %s: device-auth poll failed: status %d: %s", h.info.ID, status, truncateBody(raw))
}

// Refresh refuses: the documented flow has no refresh grant — a lapsed
// token means a fresh device login.
func (h gatewayDeviceHandler) Refresh(ctx context.Context, cl *http.Client, refreshToken string) (*TokenResult, error) {
	return nil, ErrNoRefresh
}

func kilocodeInfo() Info {
	return Info{
		ID:          "kilocode",
		Name:        "Kilo Code",
		Alias:       "kc",
		Flow:        FlowDeviceCode,
		BaseURL:     "https://ai-gateway.kilo.ai/api/v1",
		DocsURL:     "https://github.com/Kilo-Org/kilocode/issues/14991",
		Implemented: true,
	}
}

func megabrainInfo() Info {
	return Info{
		ID:          "megabrain",
		Name:        "MegaBrain",
		Alias:       "mb",
		Flow:        FlowDeviceCode,
		DocsURL:     "https://getmegabrain.com/help/get-started",
		Implemented: true,
	}
}

var _ Handler = gatewayDeviceHandler{}
