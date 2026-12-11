package autorouter

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// decideCatalog is a small candidate pool for the auto/decide tests.
func decideCatalog() []CatalogModel {
	return []CatalogModel{
		{Provider: "provA", Model: "alpha", Category: "chat", Tier: "premium"},
		{Provider: "provB", Model: "beta", Category: "chat", Tier: "cheap"},
		{Provider: "provC", Model: "gamma", Category: "coding", Tier: "cheap"},
	}
}

// deciderTestServer is a local test double for the two network backends:
// it decodes the {prompt, models} body and answers {model} with pick's
// result (models[0] when pick is nil or returns "").
func deciderTestServer(t *testing.T, pick func(prompt string, models []string) string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Prompt string   `json:"prompt"`
			Models []string `json:"models"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		model := ""
		if pick != nil {
			model = pick(req.Prompt, req.Models)
		}
		if model == "" && len(req.Models) > 0 {
			model = req.Models[0]
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"model": model})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// fixedAnswerDecider always answers with model, whatever the pool.
type fixedAnswerDecider struct{ model string }

func (fixedAnswerDecider) Backend() string { return "test" }
func (d fixedAnswerDecider) Decide(context.Context, string, []CatalogModel) (string, error) {
	return d.model, nil
}

// TestAutoDecideResolve exercises the per-request decider pipeline in
// autorouter: with no decider the entry point is OFF and answers the
// same honest unknown-variant error as any unknown id; each of the
// three backends (through a local test double) resolves and its note
// names the backend AND the picked model; a backend error is a typed
// *DeciderError naming the backend; an out-of-catalog pick and an empty
// catalog both fail closed.
func TestAutoDecideResolve(t *testing.T) {
	cat := decideCatalog()
	ctx := context.Background()

	// OFF by default: no decider -> the SAME honest unknown-variant
	// error as any unknown id, never a pick.
	if res, err := ResolveAutoDecide(ctx, cat, "hi", nil); err == nil {
		t.Fatalf("auto/decide with no decider: got %+v, want the honest unknown-variant error", res)
	} else if !strings.Contains(err.Error(), "unknown auto variant") {
		t.Fatalf("auto/decide with no decider error = %q, want the unknown-variant error", err.Error())
	}

	urlSrv := deciderTestServer(t, func(_ string, models []string) string {
		for _, m := range models {
			if m == "gamma" {
				return m
			}
		}
		return models[0]
	})
	svcSrv := deciderTestServer(t, func(_ string, _ []string) string { return "beta" })

	cases := []struct {
		name    string
		decider Decider
		backend string
		pick    string
	}{
		{"in-process", InProcessDecider{}, DeciderBackendInProcess, cat[0].Model},
		{"in-process ranked", InProcessDecider{Ranker: reverseOrderRanker}, DeciderBackendInProcess, cat[len(cat)-1].Model},
		{"decider-url", URLDecider{URL: urlSrv.URL}, DeciderBackendURL, "gamma"},
		{"decider-service", ServiceDecider{URL: svcSrv.URL}, DeciderBackendService, "beta"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := ResolveAutoDecide(ctx, cat, "which model?", c.decider)
			if err != nil {
				t.Fatalf("ResolveAutoDecide(%s): %v", c.name, err)
			}
			if res.AutoID != "auto/decide" {
				t.Errorf("AutoID = %q, want auto/decide", res.AutoID)
			}
			if res.Model != c.pick {
				t.Errorf("model = %q, want %q", res.Model, c.pick)
			}
			if !strings.Contains(res.Notes, c.backend) {
				t.Errorf("notes %q do not name the backend %q", res.Notes, c.backend)
			}
			if !strings.Contains(res.Notes, c.pick) {
				t.Errorf("notes %q do not name the picked model %q", res.Notes, c.pick)
			}
		})
	}

	// A backend error is a typed *DeciderError naming the backend.
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(dead.Close)
	_, err := ResolveAutoDecide(ctx, cat, "hi", URLDecider{URL: dead.URL})
	if err == nil {
		t.Fatal("URLDecider against a 500 endpoint: expected an error")
	}
	var de *DeciderError
	if !errors.As(err, &de) {
		t.Fatalf("error %v is %T, want *DeciderError", err, err)
	}
	if de.Backend != DeciderBackendURL {
		t.Errorf("DeciderError.Backend = %q, want %q", de.Backend, DeciderBackendURL)
	}

	// A decider naming a model outside the catalog fails closed with a
	// typed error — never an invented model.
	_, err = ResolveAutoDecide(ctx, cat, "hi", fixedAnswerDecider{model: "not-in-catalog"})
	if err == nil {
		t.Fatal("decider naming an unknown model: expected an error")
	}
	var de2 *DeciderError
	if !errors.As(err, &de2) {
		t.Fatalf("error %v is %T, want *DeciderError", err, err)
	}

	// Empty catalog fails closed with the same honest error as any
	// other variant.
	if _, err := ResolveAutoDecide(ctx, nil, "hi", InProcessDecider{}); err == nil || !strings.Contains(err.Error(), "empty catalog") {
		t.Errorf("empty catalog error = %v, want it to say empty catalog", err)
	}
}
