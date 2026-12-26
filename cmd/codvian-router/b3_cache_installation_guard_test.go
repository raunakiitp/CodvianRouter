// Call-site guard for Lane B3: production installs caches through
// degrade.WrapWithSemantic in main.go (openStack). If that call is
// removed or the stores are dropped, this test fails.
//
// Bite proof: neutralise the call site (set exact/semantic nil or bypass
// degrade.WrapWithSemantic), run `go test -run TestProductionCacheInstallationCallSite`
// and watch it fail; restore and it passes.
package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/degrade"
)

func newGuardStack(t *testing.T) *stack {
	t.Helper()
	dir := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-x","object":"chat.completion","model":"m","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(srv.Close)

	cfgJSON, err := json.Marshal(map[string]any{
		"version":  1,
		"listen":   "127.0.0.1:20129",
		"data_dir": filepath.Join(dir, "data"),
		"providers": []map[string]any{
			{"id": "mock", "name": "mock", "base_url": srv.URL, "wire_format": "openai", "enabled": true, "models": []map[string]any{{"id": "m"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, cfgJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := openStack(options{configPath: cfgPath})
	if err != nil {
		t.Fatalf("openStack: %v", err)
	}
	t.Cleanup(func() {
		if st.asyncLed != nil {
			st.asyncLed.Close()
		}
		if st.led != nil {
			_ = st.led.Close()
		}
		if st.feedback != nil {
			_ = st.feedback.Close()
		}
		if st.persistReasoning != nil {
			_ = st.persistReasoning.Close()
		}
	})
	return st
}

func TestProductionCacheInstallationCallSite(t *testing.T) {
	st := newGuardStack(t)

	if st.exact == nil {
		t.Fatal("production cache installation missing: st.exact is nil")
	}
	if st.semantic == nil {
		t.Fatal("production cache installation missing: st.semantic is nil")
	}
	if _, ok := st.serving.(*degrade.StaleEngine); !ok {
		t.Fatal("production cache installation missing: serving engine is not a degrade.StaleEngine")
	}
}
