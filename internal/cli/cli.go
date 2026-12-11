// Package cli holds the Codvian Router CLI-breadth surface (lane G34):
// shell completion, the interactive repl, the live-data TUI, the
// generated per-endpoint api.* wrappers, the per-client setup-*
// commands, and the launch/gateway subsystem.
//
// Everything in this package talks to a real running gateway over
// HTTP and to the real config on disk — nothing here fabricates data.
// The cmd/codvian-router binary wires these entry points into its
// verb dispatch and registers the setup manager lookup seam, because
// the agent config managers live in package main.
package cli

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
)

// CLIOptions is the shared option surface for the cli package entry
// points. ConfigPath is the router config path flag value ("" =
// default); ClientConfig overrides the client config path for the
// setup-* commands; In/Out/ErrOut are the IO streams (os defaults
// when nil).
type CLIOptions struct {
	ConfigPath   string
	ClientConfig string
	In           io.Reader
	Out          io.Writer
	ErrOut       io.Writer
}

// outw returns the stdout writer (os.Stdout when unset).
func (o CLIOptions) outw() io.Writer {
	if o.Out != nil {
		return o.Out
	}
	return os.Stdout
}

// errw returns the stderr writer (os.Stderr when unset).
func (o CLIOptions) errw() io.Writer {
	if o.ErrOut != nil {
		return o.ErrOut
	}
	return os.Stderr
}

// inw returns the stdin reader (os.Stdin when unset).
func (o CLIOptions) inw() io.Reader {
	if o.In != nil {
		return o.In
	}
	return os.Stdin
}

// APIResponse is one completed gateway call: the HTTP status and the
// raw body. Wrappers never invent a body — an error transport failure
// is an error, and a non-2xx status is reported as-is for the caller
// to inspect.
type APIResponse struct {
	Status int
	Body   []byte
}

// OK reports whether the response status is 2xx.
func (r *APIResponse) OK() bool { return r.Status >= 200 && r.Status < 300 }

// GatewayClient is a minimal authenticated client for a running
// gateway. The key comes from the environment (a stored gateway key
// exists in the config only as a hash, so the raw value can only be
// supplied by the operator or minted fresh).
type GatewayClient struct {
	BaseURL    string
	Key        string
	HTTPClient *http.Client
}

// NewGatewayClient builds a client for baseURL (e.g.
// http://127.0.0.1:20128) with the optional bearer key.
func NewGatewayClient(baseURL, key string) *GatewayClient {
	return &GatewayClient{BaseURL: strings.TrimRight(baseURL, "/"), Key: key, HTTPClient: &http.Client{Timeout: 15 * time.Second}}
}

// Do performs one HTTP call against the gateway. A nil body means
// GET-style no content; a non-nil body is sent as JSON.
func (g *GatewayClient) Do(method, path string, body []byte) (*APIResponse, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, g.BaseURL+path, rdr)
	if err != nil {
		return nil, fmt.Errorf("api: cannot build %s %s: %w", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if g.Key != "" {
		req.Header.Set("Authorization", "Bearer "+g.Key)
	}
	hc := g.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("api: %s %s failed: %w", method, path, err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		return nil, fmt.Errorf("api: %s %s: cannot read response body: %w", method, path, err)
	}
	return &APIResponse{Status: resp.StatusCode, Body: buf.Bytes()}, nil
}

// LoadResolvedConfig loads the router config from opts.ConfigPath (or
// the default path) and returns it together with the resolved path.
func LoadResolvedConfig(opts CLIOptions) (*config.Config, string, error) {
	path := opts.ConfigPath
	if path == "" {
		p, err := config.DefaultConfigPath()
		if err != nil {
			return nil, "", err
		}
		path = p
	}
	cfg, err := config.Load(path)
	if err != nil {
		return nil, path, err
	}
	return cfg, path, nil
}

// GatewayBaseURL derives the gateway base URL from a loaded config's
// listen address (e.g. 127.0.0.1:20128 → http://127.0.0.1:20128).
func GatewayBaseURL(cfg *config.Config) (string, error) {
	if cfg == nil || cfg.Listen == "" {
		return "", fmt.Errorf("cli: config has no listen address; start the gateway first")
	}
	hostPort := cfg.Listen
	if i := strings.LastIndex(hostPort, "]"); strings.HasPrefix(hostPort, "[") && i >= 0 {
		// [::1]:20128 — host is bracketed, keep it as-is.
		return "http://" + hostPort, nil
	}
	if strings.Count(hostPort, ":") > 1 {
		return "http://" + hostPort, nil
	}
	return "http://" + hostPort, nil
}

// GatewayPort extracts the numeric port out of a listen address.
func GatewayPort(listen string) (int, error) {
	i := strings.LastIndex(listen, ":")
	if i < 0 {
		return 0, fmt.Errorf("cli: listen address %q has no port", listen)
	}
	p, err := strconv.Atoi(listen[i+1:])
	if err != nil {
		return 0, fmt.Errorf("cli: cannot parse port out of %q: %w", listen, err)
	}
	return p, nil
}

// gatewayKeyFromEnv returns the operator-supplied gateway key, if any.
// A stored key cannot be recovered from the config (only its hash is
// kept), so the raw value can only come from the environment.
func gatewayKeyFromEnv() string {
	if k := os.Getenv("CODVIAN_ROUTER_GATEWAY_KEY"); k != "" {
		return k
	}
	return os.Getenv("CODVIAN_ROUTER_API_KEY")
}

// probeHealthOK probes url (GET, 2s timeout) and reports a 200.
func probeHealthOK(url string) bool {
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Get(url)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode == 200
}

// gatewayClientFor loads the config, derives the base URL and builds
// an authenticated client (key from the environment when present).
func gatewayClientFor(opts CLIOptions) (*GatewayClient, *config.Config, string, error) {
	cfg, path, err := LoadResolvedConfig(opts)
	if err != nil {
		return nil, nil, path, err
	}
	base, err := GatewayBaseURL(cfg)
	if err != nil {
		return nil, cfg, path, err
	}
	return NewGatewayClient(base, gatewayKeyFromEnv()), cfg, path, nil
}
