package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestOCRProductionStack is the openStack end-to-end bite proof for item
// (1): the production stack builds the OCR executor registry (Mistral from
// the catalog config when keyed, engine-backed fallback otherwise) and the
// async job runner, and the engine's media path executes an OCR call
// against a stub upstream whose body carries {model, document} only. Item
// (6)'s provider label is wired by runServe via WithModelProviderLabel and
// unit-proven by TestModelProviderLabelOptIn.
func TestOCRProductionStackEndToEnd(t *testing.T) {
	var upstreamBody bytes.Buffer
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(&upstreamBody, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pages":[{"index":0,"markdown":"# stub"}],"model":"mistral-ocr-latest","usage_info":{"pages_processed":1}}`))
	}))
	defer upstream.Close()

	dir := t.TempDir()
	// Local stub upstream: private endpoints are rejected by default;
	// the operator opts in with CODVIAN_ROUTER_ALLOW_PRIVATE_ENDPOINTS.
	t.Setenv("CODVIAN_ROUTER_ALLOW_PRIVATE_ENDPOINTS", "1")
	cfg := map[string]any{
		"version":  1,
		"listen":   "127.0.0.1:20128",
		"data_dir": filepath.Join(dir, "data"),
		"providers": []map[string]any{{
			"id":          "mistral",
			"name":        "Mistral",
			"base_url":    upstream.URL,
			"wire_format": "openai",
			"quota_hint":  -1,
			"enabled":     true,
			"models":      []map[string]any{{"id": "mistral-ocr-latest"}},
		}},
	}
	cfgJSON, err := json.Marshal(cfg)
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
		st.syncCachesOnShutdown(context.Background())
		if st.asyncLed != nil {
			st.asyncLed.Close()
		}
		if st.led != nil {
			_ = st.led.Close()
		}
		if st.feedback != nil {
			_ = st.feedback.Close()
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	body := []byte(`{"document":{"type":"document_url","document_url":"https://example.com/d.pdf"},"model":"mistral-ocr-latest"}`)
	resp, err := st.engine.MediaPassthrough(ctx, provider.MediaPassthroughRequest{
		ProviderID: "mistral",
		Model:      "mistral-ocr-latest",
		Endpoint:   provider.EndpointOCR,
		Method:     http.MethodPost,
		Path:       "ocr",
		Body:       body,
	})
	if err != nil {
		t.Fatalf("MediaPassthrough OCR: %v", err)
	}
	if resp == nil || resp.Status < 200 || resp.Status >= 300 {
		t.Fatalf("upstream status = %d, want 2xx", resp.Status)
	}
	got := upstreamBody.String()
	if strings.Contains(got, "provider") || strings.Contains(got, "async") {
		t.Fatalf("upstream body = %q, carries gateway-only fields", got)
	}
	if !strings.Contains(got, `"model":"mistral-ocr-latest"`) || !strings.Contains(got, `"document"`) {
		t.Fatalf("upstream body = %q, want model + document", got)
	}
	var out struct {
		Pages []struct {
			Markdown string `json:"markdown"`
		} `json:"pages"`
		UsageInfo struct {
			PagesProcessed int `json:"pages_processed"`
		} `json:"usage_info"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		t.Fatalf("decode upstream response: %v", err)
	}
	if len(out.Pages) != 1 || out.Pages[0].Markdown != "# stub" || out.UsageInfo.PagesProcessed != 1 {
		t.Fatalf("upstream response = %+v, want one page '# stub' and pages_processed 1", out)
	}
}
