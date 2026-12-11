// Per-request model decider (auto/decide).
//
// auto/decide is a flat auto/* variant whose model is chosen PER
// REQUEST by a pluggable decider instead of by a fixed strategy: the
// decider names one concrete model from the request's candidate
// catalog, and the existing account-selection chain then picks the
// account/provider for that model. It is the sibling of auto/nadir
// (a live decision endpoint) but with three selectable backends and an
// in-process default that needs no network.
//
// Backends (chosen by config, see DeciderConfig):
//   - in-process (the default): decides locally with no network call,
//     ranking the candidate pool with the caller's ModelRanker (the
//     same 16-factor ranker the balanced pick uses); with no ranker it
//     takes catalog order.
//   - decider-url: POSTs the prompt + candidate model ids to an
//     operator-configured decider URL and uses the model it returns.
//   - decider-service: the local decider-service backend, the same
//     wire as decider-url but for a service running on the local host.
//
// The whole entry point is OFF BY DEFAULT behind its env/config flag:
// with no decider installed, ResolveAutoDecide answers the same honest
// unknown auto-variant error as any unknown variant. It is opt-in and
// never a silent default.
//
// Hard rules (shared with the rest of the variant resolver):
//   - No fail-open fallback: a nil decider is the honest unknown-id
//     error; an empty catalog is the same honest empty-catalog error
//     every other variant returns; there is never a silent downgrade to
//     plain auto or to a billable model.
//   - A backend error, or a decider that names a model outside the
//     candidate catalog, surfaces as a *DeciderError naming the
//     backend — never an invented model.
package autorouter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// The three decider backend names. They are recorded verbatim in the
// auto/decide decision note so an operator can see which backend
// answered.
const (
	// DeciderBackendInProcess is the default backend: a local decision
	// with no network call.
	DeciderBackendInProcess = "in-process"
	// DeciderBackendURL is the decider-URL backend.
	DeciderBackendURL = "decider-url"
	// DeciderBackendService is the local decider-service backend.
	DeciderBackendService = "decider-service"
)

// deciderHTTPTimeout bounds one network decision call when the caller
// injects no client.
const deciderHTTPTimeout = 5 * time.Second

// Decider picks ONE concrete model for one request from the request's
// candidate catalog. It is the pluggable per-request model decider
// behind the auto/decide variant. The account (and provider) is chosen
// downstream by the existing account-selection chain; the decider only
// names the model.
type Decider interface {
	// Backend names the backend that answered ("in-process",
	// "decider-url", "decider-service"). It is recorded in the
	// decision note.
	Backend() string
	// Decide returns the picked model id, which must be an element of
	// candidates. An error means the decider could not decide; the
	// caller surfaces it (fail-closed, never a silent downgrade).
	Decide(ctx context.Context, prompt string, candidates []CatalogModel) (string, error)
}

// DeciderError is the typed error for a decider backend failure. It
// names the backend so a caller can tell which backend answered (or
// failed) — never a silent downgrade.
type DeciderError struct {
	// Backend is the backend that failed (Backend() of the decider).
	Backend string
	// Err is the underlying failure.
	Err error
}

func (e *DeciderError) Error() string {
	return fmt.Sprintf("auto/decide: decider backend %q failed: %v", e.Backend, e.Err)
}

// Unwrap exposes the underlying error for errors.Is / errors.As.
func (e *DeciderError) Unwrap() error { return e.Err }

// InProcessDecider is the default backend: it decides locally with no
// network call, ranking the candidate pool with the caller's
// ModelRanker (the same 16-factor ranker the balanced pick uses) and
// taking the top-ranked model; with no ranker it takes catalog order.
type InProcessDecider struct {
	// Ranker is the pool ranker (may be nil: catalog order decides).
	Ranker ModelRanker
	// Tier is the tier passed to the ranker.
	Tier Tier
}

// Backend names the in-process backend.
func (InProcessDecider) Backend() string { return DeciderBackendInProcess }

// Decide ranks the pool in-process and returns the top model.
func (d InProcessDecider) Decide(_ context.Context, _ string, candidates []CatalogModel) (string, error) {
	if len(candidates) == 0 {
		return "", fmt.Errorf("no candidate models")
	}
	if model, ok := rankedFirst(d.Ranker, d.Tier, candidates); ok {
		return model, nil
	}
	return candidates[0].Model, nil
}

// URLDecider is the decider-URL backend: it POSTs the request's prompt
// and the candidate model ids to an operator-configured decider URL and
// uses the model id the endpoint returns.
type URLDecider struct {
	// URL is the decider endpoint (an absolute http(s) URL).
	URL string
	// Client is the HTTP client (nil uses a bounded default).
	Client *http.Client
}

// Backend names the decider-URL backend.
func (URLDecider) Backend() string { return DeciderBackendURL }

// Decide POSTs to the configured URL.
func (d URLDecider) Decide(ctx context.Context, prompt string, candidates []CatalogModel) (string, error) {
	return httpDecide(ctx, d.Client, d.URL, prompt, candidates)
}

// ServiceDecider is the local decider-service backend: it POSTs to a
// decider service running on the local host (the same wire as
// URLDecider, a distinct backend so the decision note names which
// backend answered).
type ServiceDecider struct {
	// URL is the local decider-service endpoint.
	URL string
	// Client is the HTTP client (nil uses a bounded default).
	Client *http.Client
}

// Backend names the decider-service backend.
func (ServiceDecider) Backend() string { return DeciderBackendService }

// Decide POSTs to the configured service URL.
func (d ServiceDecider) Decide(ctx context.Context, prompt string, candidates []CatalogModel) (string, error) {
	return httpDecide(ctx, d.Client, d.URL, prompt, candidates)
}

// httpDecide performs one decider POST shared by the network backends:
// body is {"prompt": ..., "models": [ids]}, the response is
// {"model": id}. A non-2xx status, a malformed body, or an empty model
// is an error (never a guessed pick).
func httpDecide(ctx context.Context, client *http.Client, url, prompt string, candidates []CatalogModel) (string, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return "", fmt.Errorf("no decider URL configured")
	}
	body, err := json.Marshal(map[string]any{
		"prompt": prompt,
		"models": modelsOf(candidates),
	})
	if err != nil {
		return "", fmt.Errorf("encode decision request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("build decision request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if client == nil {
		client = &http.Client{Timeout: deciderHTTPTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("decision request: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read decision response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("decision endpoint status %d", resp.StatusCode)
	}
	var out struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", fmt.Errorf("decode decision response: %w", err)
	}
	if strings.TrimSpace(out.Model) == "" {
		return "", fmt.Errorf("decision response named no model")
	}
	return out.Model, nil
}

// DeciderConfig selects and configures the active decider backend. The
// zero value selects the in-process backend (the default). Backend
// names the backend: "" or DeciderBackendInProcess -> in-process;
// DeciderBackendURL -> the decider-URL backend (needs URL);
// DeciderBackendService -> the local decider-service backend (needs
// URL). Ranker/Tier feed the in-process ranking; Client injects the
// HTTP client for the network backends (nil uses a bounded default).
type DeciderConfig struct {
	Backend string
	URL     string
	Ranker  ModelRanker
	Tier    Tier
	Client  *http.Client
}

// NewDecider builds the decider for cfg. An unknown backend name is an
// error — never a silent fallback to another backend.
func NewDecider(cfg DeciderConfig) (Decider, error) {
	switch strings.TrimSpace(cfg.Backend) {
	case "", DeciderBackendInProcess:
		return InProcessDecider{Ranker: cfg.Ranker, Tier: cfg.Tier}, nil
	case DeciderBackendURL:
		if strings.TrimSpace(cfg.URL) == "" {
			return nil, fmt.Errorf("decider backend %q needs a URL", DeciderBackendURL)
		}
		return URLDecider{URL: cfg.URL, Client: cfg.Client}, nil
	case DeciderBackendService:
		if strings.TrimSpace(cfg.URL) == "" {
			return nil, fmt.Errorf("decider backend %q needs a URL", DeciderBackendService)
		}
		return ServiceDecider{URL: cfg.URL, Client: cfg.Client}, nil
	default:
		return nil, fmt.Errorf("unknown decider backend %q (known: %s, %s, %s)",
			cfg.Backend, DeciderBackendInProcess, DeciderBackendURL, DeciderBackendService)
	}
}

// ResolveAutoDecide runs the per-request decider pipeline for the
// auto/decide variant: dec picks one concrete model from catalog for
// the request's prompt, and the resolution carries that model with a
// note naming the backend and the picked model. The concrete account
// (and provider) is chosen downstream by the existing account-selection
// chain — the decider only names the model.
//
// A nil dec means the entry point is OFF (the default): the resolver
// answers the same honest unknown auto-variant error as any unknown
// variant — the feature is opt-in, never a silent default. An empty
// catalog fails closed with the same honest empty-catalog error as any
// other variant. A backend error, or a decider that names a model
// outside the catalog, surfaces as a *DeciderError naming the backend —
// never a silent downgrade or an invented model.
func ResolveAutoDecide(ctx context.Context, catalog []CatalogModel, prompt string, dec Decider) (VariantResolution, error) {
	if dec == nil {
		return VariantResolution{}, unknownAutoVariantErr("auto/decide")
	}
	if len(catalog) == 0 {
		return VariantResolution{}, fmt.Errorf("auto/decide: empty catalog: no model to resolve")
	}
	model, err := dec.Decide(ctx, prompt, catalog)
	if err != nil {
		return VariantResolution{}, &DeciderError{Backend: dec.Backend(), Err: err}
	}
	if !catalogHasModel(catalog, model) {
		return VariantResolution{}, &DeciderError{
			Backend: dec.Backend(),
			Err:     fmt.Errorf("picked model %q is not in the candidate catalog", model),
		}
	}
	return VariantResolution{
		AutoID:   "auto/decide",
		Strategy: "decide",
		Model:    model,
		Ordered:  []string{model},
		Notes:    fmt.Sprintf("per-request model decision: backend %s picked %s", dec.Backend(), model),
	}, nil
}

// catalogHasModel reports whether model is an element of catalog.
func catalogHasModel(catalog []CatalogModel, model string) bool {
	for _, m := range catalog {
		if m.Model == model {
			return true
		}
	}
	return false
}
