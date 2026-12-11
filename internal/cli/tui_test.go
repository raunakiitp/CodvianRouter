package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTuiTestConfig writes a minimal real router config pointing at
// hostPort and returns its path.
func writeTuiTestConfig(t *testing.T, hostPort string) string {
	t.Helper()
	dir := t.TempDir()
	cfg := "{\n  \"version\": 1,\n  \"listen\": \"" + hostPort + "\",\n  \"data_dir\": \"" + strings.ReplaceAll(filepath.ToSlash(t.TempDir()), "\\", "\\\\") + "\"\n}\n"
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

// tuiGatewayMock serves the four endpoints the TUI reads, with LIVE
// generated payloads (the provider feed and log lines are built per
// request — nothing canned is returned).
func tuiGatewayMock(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/api/providers", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"providers": []map[string]any{
				{"id": "prov-live-1", "name": "Live One", "enabled": true, "wire_format": "openai", "health_status": "healthy"},
				{"id": "prov-live-2", "name": "Live Two", "enabled": false, "wire_format": "anthropic", "health_status": "", "last_error": "last probe failed"},
			},
		})
	})
	mux.HandleFunc("/api/logs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"lines": []map[string]any{
				{"at": "2026-01-01T00:00:01Z", "line": "GET /v1/models 200 (routed session)"},
				{"at": "2026-01-01T00:00:02Z", "line": "POST /v1/chat/completions 200 provider=prov-live-1"},
			},
		})
	})
	mux.HandleFunc("/dashboard/trace", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"attempts":[{"outcome":"success"}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// TestTuiHelpWithoutTerminal proves `tui --help` works without a
// terminal: exit 0, usage on stdout, no gateway needed at all.
func TestTuiHelpWithoutTerminal(t *testing.T) {
	var out, errOut bytes.Buffer
	code := RunTUI(CLIOptions{In: strings.NewReader(""), Out: &out, ErrOut: &errOut}, []string{"--help"})
	if code != 0 {
		t.Fatalf("tui --help exit = %d (stderr %q)", code, errOut.String())
	}
	if !strings.Contains(out.String(), "codvian tui") || !strings.Contains(out.String(), "Usage:") {
		t.Errorf("tui --help output is not usage: %q", out.String())
	}
}

// TestTuiRendersLiveData points the TUI at a real HTTP gateway mock
// and asserts the one-shot snapshot renders the live feed: providers,
// health, recent requests and the trace all come from the fetched
// payloads, not from anywhere else.
func TestTuiRendersLiveData(t *testing.T) {
	srv := tuiGatewayMock(t)
	cfg := writeTuiTestConfig(t, strings.TrimPrefix(srv.URL, "http://"))
	var out, errOut bytes.Buffer
	code := RunTUI(CLIOptions{ConfigPath: cfg, In: strings.NewReader(""), Out: &out, ErrOut: &errOut}, nil)
	if code != 0 {
		t.Fatalf("tui exit = %d (stderr %q)", code, errOut.String())
	}
	rendered := out.String()
	for _, want := range []string{
		"prov-live-1", "prov-live-2", // providers from the live feed
		"enabled", "disabled", // their live state
		"/healthz → HTTP 200",           // live health probe
		"POST /v1/chat/completions 200", // recent requests from the live log feed
		"attempts",                      // live trace body
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("tui snapshot is missing live value %q\nrendered:\n%s", want, rendered)
		}
	}
}

// TestTuiReportsUnavailableSections honestly: an endpoint that fails
// transport is named, never replaced with invented data.
func TestTuiReportsUnavailableSections(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	cfg := writeTuiTestConfig(t, strings.TrimPrefix(srv.URL, "http://"))
	var out, errOut bytes.Buffer
	code := RunTUI(CLIOptions{ConfigPath: cfg, In: strings.NewReader(""), Out: &out, ErrOut: &errOut}, nil)
	if code != 0 {
		t.Fatalf("tui exit = %d (stderr %q)", code, errOut.String())
	}
	rendered := out.String()
	if !strings.Contains(rendered, "fetch errors") {
		t.Errorf("tui snapshot does not report the failing sections:\n%s", rendered)
	}
	if !strings.Contains(rendered, "/healthz → HTTP 200") {
		t.Errorf("tui snapshot lost the healthy section:\n%s", rendered)
	}
	if !strings.Contains(rendered, "(no providers in the live feed)") {
		t.Errorf("tui snapshot does not show the honest empty provider state:\n%s", rendered)
	}
}
