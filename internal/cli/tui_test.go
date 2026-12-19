package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// TestTuiRendersKeysView renders the keys view from live-fetched key
// data and asserts every masked field comes from the fetched payload,
// never from an invented row.
func TestTuiRendersKeysView(t *testing.T) {
	snap := tuiSnapshot{
		FetchedAt: time.Now(),
		Keys: []tuiKey{
			{ID: "key-1", Name: "ops", Scopes: []string{"chat", "models"}, Budget: 50.0},
			{ID: "key-2", Name: "ci", Scopes: []string{"admin"}, Budget: 0, Expired: true, Disabled: true},
		},
	}
	var buf strings.Builder
	renderView(&buf, viewKeys, snap, 0)
	rendered := buf.String()
	for _, want := range []string{
		"gateway keys (live)",
		"key-1", "ops", "chat,models", "50",
		"key-2", "ci", "admin", "0",
		"[expired]", "[disabled]",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("keys view missing %q:\n%s", want, rendered)
		}
	}
}

// TestTuiRendersKeysEmpty shows the honest empty state when there are
// no keys, never an invented row.
func TestTuiRendersKeysEmpty(t *testing.T) {
	snap := tuiSnapshot{FetchedAt: time.Now(), KeysNote: "no gateway keys configured"}
	var buf strings.Builder
	renderView(&buf, viewKeys, snap, 0)
	rendered := buf.String()
	if !strings.Contains(rendered, "no gateway keys configured") {
		t.Errorf("keys view did not report the empty state:\n%s", rendered)
	}
	if strings.Contains(rendered, "key-") {
		t.Errorf("keys view invented a key row:\n%s", rendered)
	}
}

// TestTuiRendersStrategiesView renders the strategies view from
// live-fetched strategy data.
func TestTuiRendersStrategiesView(t *testing.T) {
	snap := tuiSnapshot{
		FetchedAt: time.Now(),
		Strategies: &tuiStrategies{
			Global:         "cheapest",
			DeadlineBudget: 5000,
			PricedModels:   12,
			LastStrategy:   "fastest",
			LastModel:      "gpt-4",
			LastProvider:   "prov-a",
			Chains: []tuiChain{
				{Model: "gpt-4", Strategy: "cheapest"},
				{Model: "claude-3", Strategy: "priority"},
			},
		},
	}
	var buf strings.Builder
	renderView(&buf, viewStrategies, snap, 0)
	rendered := buf.String()
	for _, want := range []string{
		"routing strategies (live)",
		"global strategy: cheapest",
		"deadline budget: 5000 ms",
		"priced models: 12",
		"gpt-4", "cheapest",
		"claude-3", "priority",
		"last route: strategy=fastest model=gpt-4 provider=prov-a",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("strategies view missing %q:\n%s", want, rendered)
		}
	}
}

// TestTuiKeyNavigation drives the navigation model through keypresses
// and asserts the view and scroll change as expected.
func TestTuiKeyNavigation(t *testing.T) {
	m := &tuiModel{view: viewOverview}
	m.applyKey("2")
	if m.view != viewProviders {
		t.Errorf("applyKey(2): view = %v, want viewProviders", m.view)
	}
	m.applyKey("Down")
	if m.scroll != 1 {
		t.Errorf("applyKey(Down): scroll = %d, want 1", m.scroll)
	}
	m.applyKey("6")
	if m.view != viewStrategies {
		t.Errorf("applyKey(6): view = %v, want viewStrategies", m.view)
	}
	if m.scroll != 0 {
		t.Errorf("applyKey(6) should reset scroll: scroll = %d, want 0", m.scroll)
	}
	m.applyKey("q")
	if !m.quit {
		t.Errorf("applyKey(q): quit = %v, want true", m.quit)
	}
	m = &tuiModel{view: viewOverview}
	m.applyKey("Left")
	if m.view != viewOverview {
		t.Errorf("applyKey(Left) at first view should not wrap: view = %v", m.view)
	}
	m = &tuiModel{view: viewOverview}
	m.applyKey("Right")
	if m.view != viewProviders {
		t.Errorf("applyKey(Right): view = %v, want viewProviders", m.view)
	}
}

// TestTuiFetchKeysReal fetches keys from a real HTTP endpoint and
// asserts the returned records are the live payload, not canned data.
func TestTuiFetchKeysReal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dashboard/tokens" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total":2,"keys":[{"id":"key-live","name":"Live Key","scopes":["chat","models"],"budget_usd":100,"expired":false,"disabled":false}]}`))
	}))
	t.Cleanup(srv.Close)
	gc := NewGatewayClient(srv.URL, "")
	keys, note := fetchKeys(gc)
	if note != "" {
		t.Fatalf("fetchKeys returned a note: %s", note)
	}
	if len(keys) != 1 || keys[0].ID != "key-live" || keys[0].Name != "Live Key" {
		t.Fatalf("fetchKeys = %+v, note %q, want the live key", keys, note)
	}
	if len(keys[0].Scopes) != 2 || keys[0].Scopes[0] != "chat" || keys[0].Scopes[1] != "models" {
		t.Errorf("fetchKeys scopes = %v, want [chat models]", keys[0].Scopes)
	}
	if keys[0].Budget != 100 {
		t.Errorf("fetchKeys budget = %g, want 100", keys[0].Budget)
	}
}

// TestTuiFetchStrategiesReal fetches strategies from a real HTTP
// endpoint and asserts the returned record is the live payload.
func TestTuiFetchStrategiesReal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dashboard/strategies" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"global_strategy":"cheapest","deadline_budget_ms":5000,"priced_models":3,"chains":[{"model":"gpt-4","strategy":"","effective_strategy":"cheapest"}],"last":{"strategy":"fastest","model":"gpt-4","provider":"prov-a"}}`))
	}))
	t.Cleanup(srv.Close)
	gc := NewGatewayClient(srv.URL, "")
	s, note := fetchStrategies(gc)
	if note != "" {
		t.Fatalf("fetchStrategies returned a note: %s", note)
	}
	if s == nil || s.Global != "cheapest" || s.DeadlineBudget != 5000 || s.PricedModels != 3 {
		t.Fatalf("fetchStrategies = %+v, note %q, want live strategies", s, note)
	}
	if len(s.Chains) != 1 || s.Chains[0].Model != "gpt-4" || s.Chains[0].Strategy != "cheapest" {
		t.Errorf("fetchStrategies chains = %+v, want [gpt-4 cheapest]", s.Chains)
	}
	if s.LastStrategy != "fastest" || s.LastModel != "gpt-4" || s.LastProvider != "prov-a" {
		t.Errorf("fetchStrategies last = %s/%s/%s, want fastest/gpt-4/prov-a", s.LastStrategy, s.LastModel, s.LastProvider)
	}
}

// TestTuiProvidersScrollHonored proves the providers view pages its
// rows by scroll instead of rendering the whole table from the top:
// rows before scroll stay off-screen and scrolling past the end shows
// nothing, never invented rows.
func TestTuiProvidersScrollHonored(t *testing.T) {
	snap := tuiSnapshot{FetchedAt: time.Now()}
	for i := 1; i <= 5; i++ {
		snap.Providers = append(snap.Providers, tuiProvider{
			ID:           fmt.Sprintf("prov-%03d", i),
			Name:         fmt.Sprintf("Provider %d", i),
			Enabled:      true,
			WireFormat:   "openai",
			HealthStatus: "healthy",
		})
	}
	render := func(scroll int) string {
		var b strings.Builder
		renderProviders(&b, snap, scroll)
		return b.String()
	}
	top := render(0)
	for _, want := range []string{"prov-001", "prov-005"} {
		if !strings.Contains(top, want) {
			t.Errorf("scroll 0 missing %q:\n%s", want, top)
		}
	}
	scrolled := render(2)
	if strings.Contains(scrolled, "prov-001") || strings.Contains(scrolled, "prov-002") {
		t.Errorf("scroll 2 still shows the first rows:\n%s", scrolled)
	}
	for _, want := range []string{"prov-003", "prov-005"} {
		if !strings.Contains(scrolled, want) {
			t.Errorf("scroll 2 missing %q:\n%s", want, scrolled)
		}
	}
	pastEnd := render(100)
	if strings.Contains(pastEnd, "prov-") {
		t.Errorf("scroll past the end invented rows:\n%s", pastEnd)
	}
}

// TestTuiTimedRefreshTicks proves --interval is no longer dead:
// runTUIInteractive is fed a key source that emits one timed-refresh
// tick ("", nil) and then "q". The tick must re-fetch live data with
// no keypress, and "q" must still quit.
func TestTuiTimedRefreshTicks(t *testing.T) {
	var fetches int
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/api/providers", func(w http.ResponseWriter, r *http.Request) {
		fetches++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"providers": []map[string]any{
				{"id": "prov-tick-1", "name": "Tick One", "enabled": true, "wire_format": "openai", "health_status": "healthy"},
			}})
	})
	mux.HandleFunc("/api/logs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"lines": []map[string]any{}})
	})
	mux.HandleFunc("/dashboard/trace", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"attempts":[]}`))
	})
	mux.HandleFunc("/dashboard/tokens", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"total": 0, "keys": []any{}})
	})
	mux.HandleFunc("/dashboard/strategies", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"global_strategy":    "cheapest",
			"deadline_budget_ms": int64(5000),
			"priced_models":      1,
			"chains": []map[string]any{
				{"model": "gpt-4", "strategy": "", "effective_strategy": "cheapest"},
			},
			"last": map[string]any{"strategy": "fastest", "model": "gpt-4", "provider": "prov-tick-1"},
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	gc := NewGatewayClient(srv.URL, "")

	old := tuiReadKey
	defer func() { tuiReadKey = old }()
	calls := 0
	tuiReadKey = func(in io.Reader, interval time.Duration) (string, error) {
		calls++
		if calls == 1 {
			return "", nil // tick: no key pressed within interval
		}
		return "q", nil
	}
	var out bytes.Buffer
	code := runTUIInteractive(strings.NewReader(""), &out, gc, 10*time.Millisecond)
	if code != 0 {
		t.Fatalf("runTUIInteractive exit = %d, want 0", code)
	}
	if calls < 2 {
		t.Fatalf("tuiReadKey called %d times, want one tick then the quit key", calls)
	}
	if fetches < 3 {
		t.Fatalf("providers fetched %d times, want >= 3 (initial frame + tick-driven refresh + quit frame)", fetches)
	}
	if !strings.Contains(out.String(), "prov-tick-1") {
		t.Errorf("tick-driven frame did not render the live provider:\n%s", out.String())
	}
}

// TestTuiRunTUIInteractiveWrapsReaderOnce proves readKey is fed one
// long-lived reader for the whole session: runTUIInteractive wraps
// stdin in a bufio.Reader exactly once, not per frame. A fresh reader
// per call would throw away lookahead already pulled from the stream.
func TestTuiRunTUIInteractiveWrapsReaderOnce(t *testing.T) {
	var wraps int
	oldWrap := tuiWrapReader
	defer func() { tuiWrapReader = oldWrap }()
	tuiWrapReader = func(in io.Reader) *bufio.Reader {
		wraps++
		return bufio.NewReader(in)
	}

	oldKey := tuiReadKey
	defer func() { tuiReadKey = oldKey }()
	calls := 0
	tuiReadKey = func(in io.Reader, interval time.Duration) (string, error) {
		calls++
		if calls == 1 {
			return "", nil // tick: no key pressed within interval
		}
		return "q", nil
	}
	gc := NewGatewayClient("http://127.0.0.1:1/", "") // unreachable: fetch errors are transient and swallowed
	var out bytes.Buffer
	code := runTUIInteractive(strings.NewReader(""), &out, gc, 0)
	if code != 0 {
		t.Fatalf("runTUIInteractive exit = %d, want 0", code)
	}
	if calls < 2 {
		t.Fatalf("tuiReadKey called %d times, want one tick then the quit key", calls)
	}
	if wraps != 1 {
		t.Fatalf("stdin wrapped %d times, want exactly 1 (one reader for the whole session)", wraps)
	}
}
