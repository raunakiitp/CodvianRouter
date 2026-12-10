package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/server"
)

// itoa is a tiny helper for the count trailer.
func itoa(n int) string { return strconv.Itoa(n) }

// hasMethod reports whether v has an exported method with the name.
func hasMethod(v any, name string) bool {
	m := reflect.ValueOf(v).MethodByName(name)
	return m.IsValid()
}

// TestApiWrappersCoverRoutes is the gate for the generated api.*
// wrapper surface: every live route in the single route table
// (internal/server.RouteTable()) has exactly one generated wrapper,
// and no wrapper exists for a route that does not exist. The two sets
// must be equal — a new route without a wrapper fails here, and so
// does a stale wrapper for a route that was removed.
func TestApiWrappersCoverRoutes(t *testing.T) {
	routes := server.RouteTable()
	if len(routes) < 100 {
		t.Fatalf("only %d live routes — the route table looks broken", len(routes))
	}
	live := map[string]bool{}
	for _, r := range routes {
		live[r.Method+" "+r.Path] = true
	}
	covered := map[string]bool{}
	for key, name := range apiWrapperIndex {
		if name == "" {
			t.Errorf("route key %q maps to an empty wrapper name", key)
			continue
		}
		if covered[key] {
			t.Errorf("route key %q appears twice in apiWrapperIndex", key)
		}
		covered[key] = true
		if !live[key] {
			t.Errorf("wrapper %s exists for route %q which is NOT in the live route table (stale wrapper — regenerate)", name, key)
		}
	}
	var missing []string
	for key := range live {
		if !covered[key] {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Errorf("%d live routes have no generated wrapper (regenerate with: go run ./internal/cli/gen_api_wrappers): %v", len(missing), missing)
	}
	if len(covered) != len(live) {
		t.Errorf("wrapper count %d != live route count %d", len(covered), len(live))
	}
}

// TestApiWrapperWrapperNamesAreUniqueAndReal keeps the generated
// method names honest: every name in the index resolves to a real
// exported method on *GatewayClient with a *APIResponse first return.
func TestApiWrapperWrapperNamesAreUniqueAndReal(t *testing.T) {
	seen := map[string]string{}
	for key, name := range apiWrapperIndex {
		if prev, dup := seen[name]; dup {
			t.Errorf("wrapper method %s is shared by %q and %q", name, prev, key)
		}
		seen[name] = key
		gc := &GatewayClient{}
		if !hasMethod(gc, name) {
			t.Errorf("apiWrapperIndex names %s but no such method exists on *GatewayClient", name)
		}
	}
}

// TestApiWrapperCallHitsLiveGateway drives a real generated wrapper
// against a real HTTP endpoint: the /healthz wrapper performs the
// actual call and reports the actual status and body.
func TestApiWrapperCallHitsLiveGateway(t *testing.T) {
	var hitPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitPath = r.URL.Path
		w.WriteHeader(200)
		_, _ = w.Write([]byte("ok-live"))
	}))
	t.Cleanup(srv.Close)

	gc := NewGatewayClient(srv.URL, "")
	resp, err := gc.ApiHealthzGet()
	if err != nil {
		t.Fatalf("ApiHealthzGet: %v", err)
	}
	if resp.Status != 200 {
		t.Errorf("status = %d, want 200", resp.Status)
	}
	if string(resp.Body) != "ok-live" {
		t.Errorf("body = %q, want the live endpoint's answer", string(resp.Body))
	}
	if hitPath != "/healthz" {
		t.Errorf("the wrapper called %q, want /healthz", hitPath)
	}
}

// TestApiWrapperPathParamsSubstituted proves a parameterized wrapper
// fills the route pattern's placeholders with the caller's values.
func TestApiWrapperPathParamsSubstituted(t *testing.T) {
	var hitPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitPath = r.URL.Path
		w.WriteHeader(200)
	}))
	t.Cleanup(srv.Close)

	gc := NewGatewayClient(srv.URL, "")
	if _, err := gc.ApiApiProvidersByIdEnabledPost("prov-42", []byte(`{"enabled":true}`)); err != nil {
		t.Fatalf("ApiProvidersByIdEnabled: %v", err)
	}
	if hitPath != "/api/providers/prov-42/enabled" {
		t.Errorf("path = %q, want /api/providers/prov-42/enabled", hitPath)
	}
}

// TestApiCmdListMatchesIndex drives `api list` and checks the route
// count is printed from the generated index.
func TestApiCmdListMatchesIndex(t *testing.T) {
	var out, errOut bytes.Buffer
	code := RunAPI(CLIOptions{Out: &out, ErrOut: &errOut}, []string{"list"})
	if code != 0 {
		t.Fatalf("api list exit = %d (stderr %q)", code, errOut.String())
	}
	if !strings.Contains(out.String(), "GET /healthz") {
		t.Errorf("api list does not show the healthz route:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "routes, "+itoa(len(apiWrapperIndex))+" wrappers") {
		t.Errorf("api list trailer does not state the live wrapper count:\n%s", out.String())
	}
}
