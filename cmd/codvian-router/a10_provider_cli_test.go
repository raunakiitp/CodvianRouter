package main

// A10.1 item 5 - provider list / add / remove, through the REAL CLI
// entry (run()) against a local mock upstream: add live-tests the key
// and stores the provider in the config; list shows the real registry
// from disk; remove persists the removal and prints the
// restart/DELETE note.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
)

// a10ProviderUpstream is the mock upstream the provider subcommands
// probe: a model list and a working chat endpoint.
func a10ProviderUpstream() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"mock-model"}]}`))
		case "/v1/chat/completions":
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"hi"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

// a10LoadConfig loads the isolated test's saved config the same way
// the CLI resolves it.
func a10LoadConfig(t *testing.T) *config.Config {
	t.Helper()
	path, err := resolveConfigPath("")
	if err != nil {
		t.Fatalf("resolveConfigPath: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load saved config: %v", err)
	}
	return cfg
}

func TestRunProviderListAddRemove(t *testing.T) {
	mock := a10ProviderUpstream()
	defer mock.Close()
	isolateUserDirs(t)
	if c := run([]string{"init"}); c != 0 {
		t.Fatalf("init exit = %d, want 0", c)
	}

	// list on an empty registry: exit 0, prints nothing (an empty
	// state reads as empty).
	var code int
	var out string
	out, _ = a10CaptureOutput(t, func() {
		code = run([]string{"provider", "list"})
	})
	if code != 0 {
		t.Fatalf("provider list on empty registry exit = %d, want 0 (stdout %q)", code, out)
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("provider list on an empty registry printed %q, want nothing", out)
	}

	// add: live-tests the key against the mock and stores the
	// provider in the config file.
	var added string
	added, _ = a10CaptureOutput(t, func() {
		code = run([]string{"provider", "add", mock.URL, "sk-mock-key", "--name", "Mock Upstream"})
	})
	if code != 0 {
		t.Fatalf("provider add exit = %d, want 0 (stdout %q)", code, added)
	}
	i := strings.Index(added, " (prov_")
	if i < 0 {
		t.Fatalf("provider add output %q does not name the provider id", added)
	}
	id := added[i+2:]
	if j := strings.Index(id, ")"); j >= 0 {
		id = id[:j]
	}
	if !strings.HasPrefix(id, "prov_") {
		t.Errorf("provider id %q is not a prov_ id", id)
	}
	cfg := a10LoadConfig(t)
	found := false
	for _, p := range cfg.Providers {
		if p.ID == id && p.BaseURL == mock.URL {
			found = true
		}
	}
	if !found {
		t.Errorf("provider %s (%s) was not persisted in the config", id, mock.URL)
	}

	// list: shows the real registry from disk.
	out, _ = a10CaptureOutput(t, func() {
		code = run([]string{"provider", "list"})
	})
	if code != 0 {
		t.Fatalf("provider list exit = %d, want 0", code)
	}
	if !strings.Contains(out, id) || !strings.Contains(out, mock.URL) ||
		!strings.Contains(out, "wire=openai") || !strings.Contains(out, "models=1") ||
		!strings.Contains(out, "enabled=true") {
		t.Errorf("provider list output %q does not show the stored provider", out)
	}

	// remove: persists and prints the restart/DELETE note.
	out, _ = a10CaptureOutput(t, func() {
		code = run([]string{"provider", "remove", id})
	})
	if code != 0 {
		t.Fatalf("provider remove exit = %d, want 0 (stdout %q)", code, out)
	}
	if !strings.Contains(out, "restart the router to drop it live") ||
		!strings.Contains(out, "DELETE /api/providers/"+id) {
		t.Errorf("provider remove output %q does not carry the restart/DELETE note", out)
	}
	cfg = a10LoadConfig(t)
	for _, p := range cfg.Providers {
		if p.ID == id {
			t.Errorf("provider %s is still in the config after remove", id)
		}
	}

	// Removing it again is an honest failure.
	var errOut string
	_, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"provider", "remove", id})
	})
	if code == 0 {
		t.Fatalf("provider remove of a removed id exit = 0, want non-zero")
	}
	if !strings.Contains(errOut, "not found") {
		t.Errorf("second remove stderr %q does not say not found", errOut)
	}

	// Usage errors through the real entry.
	if c := run([]string{"provider", "add", mock.URL}); c != 2 {
		t.Errorf("provider add without a key exit = %d, want 2", c)
	}
	if c := run([]string{"provider", "remove"}); c != 2 {
		t.Errorf("provider remove without an id exit = %d, want 2", c)
	}
}

// TestRunProviderAddRejectsDeadUpstream: add is honest — an
// unreachable upstream rejects the add instead of storing a dead
// provider.
func TestRunProviderAddRejectsDeadUpstream(t *testing.T) {
	isolateUserDirs(t)
	if c := run([]string{"init"}); c != 0 {
		t.Fatalf("init exit = %d, want 0", c)
	}
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "denied"})
	}))
	defer dead.Close()
	var code int
	_, errOut := a10CaptureOutput(t, func() {
		code = run([]string{"provider", "add", dead.URL, "sk-bad"})
	})
	if code == 0 {
		t.Fatalf("provider add against a 403 upstream exit = 0, want non-zero")
	}
	if !strings.Contains(errOut, "cannot add provider") {
		t.Errorf("provider add rejection stderr %q is not the honest error", errOut)
	}
	if cfg := a10LoadConfig(t); len(cfg.Providers) != 0 {
		t.Errorf("a rejected add left %d provider(s) in the config", len(cfg.Providers))
	}
	if _, err := os.Stat(resolveConfigPathMust(t)); err != nil {
		t.Fatalf("config should exist after init: %v", err)
	}
}

func resolveConfigPathMust(t *testing.T) string {
	t.Helper()
	p, err := resolveConfigPath("")
	if err != nil {
		t.Fatalf("resolveConfigPath: %v", err)
	}
	return p
}
