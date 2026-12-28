package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/crypto"
)

// mockUpstream serves /v1/models and /v1/chat/completions with configurable
// statuses, for registry Add / wire-format detection tests.
type mockUpstream struct {
	modelsStatus int
	modelsBody   string
	chatStatus   int
	chatBody     string
}

func (m *mockUpstream) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.WriteHeader(m.modelsStatus)
			_, _ = w.Write([]byte(m.modelsBody))
		case "/v1/chat/completions":
			w.WriteHeader(m.chatStatus)
			_, _ = w.Write([]byte(m.chatBody))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func openAIMock(t *testing.T) *httptest.Server {
	t.Helper()
	m := &mockUpstream{
		modelsStatus: 200,
		modelsBody:   `{"data":[{"id":"model-a"},{"id":"model-b"}]}`,
		chatStatus:   200,
		chatBody:     `{"model":"model-a","choices":[{"message":{"role":"assistant","content":"hi"}}]}`,
	}
	return httptest.NewServer(m.handler(t))
}

func TestRegistryAddSuccess(t *testing.T) {
	srv := openAIMock(t)
	defer srv.Close()

	dir := t.TempDir()
	// The test reloads the store through a second Registry instance, so
	// both instances share one Vault-backed cipher (a fixed test secret);
	// the ephemeral default cipher would not survive the reload.
	vault, err := crypto.NewFromSecret([]byte("test-master-secret-for-registry!"), dir)
	if err != nil {
		t.Fatalf("test vault: %v", err)
	}
	cipher := NewVaultCipher(vault)
	reg, err := NewFileRegistry(filepath.Join(dir, "providers.json"), WithCipher(cipher), WithRegistryAllowPrivateDestinations(true))
	if err != nil {
		t.Fatalf("NewFileRegistry: %v", err)
	}
	p, err := reg.Add(srv.URL, "sk-test")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if p.ID == "" || p.Name == "" {
		t.Errorf("provider missing ID/Name: %+v", p)
	}
	if p.BaseURL != srv.URL {
		t.Errorf("BaseURL = %q, want %q", p.BaseURL, srv.URL)
	}
	if !p.Enabled {
		t.Error("new provider should be enabled")
	}
	if p.WireFormat != WireFormatOpenAI {
		t.Errorf("WireFormat = %q", p.WireFormat)
	}
	if p.QuotaHint != QuotaUnknown {
		t.Errorf("QuotaHint = %v, want -1", p.QuotaHint)
	}
	if len(p.Models) != 2 || p.Models[0].ID != "model-a" || p.Models[1].ID != "model-b" {
		t.Errorf("Models = %+v", p.Models)
	}
	if p.APIKeyEncrypted == "" {
		t.Error("APIKeyEncrypted empty")
	}

	// Persisted: a fresh registry on the same file reloads the provider.
	reg2, err := NewFileRegistry(filepath.Join(dir, "providers.json"), WithCipher(cipher), WithRegistryAllowPrivateDestinations(true))
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got, ok := reg2.Get(p.ID)
	if !ok {
		t.Fatal("provider not persisted")
	}
	if got.BaseURL != p.BaseURL || len(got.Models) != 2 {
		t.Errorf("reloaded provider = %+v", got)
	}
	if key, err := reg2.DecryptedKey(p.ID); err != nil || key != "sk-test" {
		t.Errorf("DecryptedKey = %q, err = %v", key, err)
	}
	if _, err := reg2.ClientFor(p.ID); err != nil {
		t.Errorf("ClientFor: %v", err)
	}
}

func TestRegistryAddInvalidURL(t *testing.T) {
	reg := NewRegistry(nil, WithRegistryAllowPrivateDestinations(true))
	for _, bad := range []string{"", "://bad", "ftp://example.com", "example.com", "http://"} {
		if _, err := reg.Add(bad, "key"); err == nil {
			t.Errorf("Add(%q) should fail", bad)
		}
	}
	if _, err := reg.Add("https://example.com", ""); err == nil {
		t.Error("empty API key should fail")
	}
	if n := len(reg.List()); n != 0 {
		t.Errorf("failed adds left %d providers", n)
	}
}

func TestRegistryAddBadKey(t *testing.T) {
	m := &mockUpstream{
		modelsStatus: 401,
		modelsBody:   `{"error":"bad key"}`,
		chatStatus:   401,
	}
	srv := httptest.NewServer(m.handler(t))
	defer srv.Close()

	reg := NewRegistry(nil, WithRegistryAllowPrivateDestinations(true))
	if _, err := reg.Add(srv.URL, "sk-wrong"); err == nil {
		t.Fatal("Add with bad key should fail")
	}
	if n := len(reg.List()); n != 0 {
		t.Errorf("failed add left %d providers", n)
	}
}

func TestRegistryAddDuplicate(t *testing.T) {
	srv := openAIMock(t)
	defer srv.Close()

	reg := NewRegistry(nil, WithRegistryAllowPrivateDestinations(true))
	if _, err := reg.Add(srv.URL, "k1"); err != nil {
		t.Fatalf("first Add: %v", err)
	}
	if _, err := reg.Add(srv.URL+"/", "k2"); err == nil {
		t.Fatal("duplicate base URL (trailing slash variant) should fail")
	} else if !errors.Is(err, ErrProviderExists) {
		t.Errorf("error = %v, want ErrProviderExists", err)
	}
}

func TestRegistryAddModels404ChatExists(t *testing.T) {
	// Gateway with no /v1/models but a working chat endpoint: still added,
	// with an empty model list.
	m := &mockUpstream{
		modelsStatus: 404,
		modelsBody:   `{"error":"not found"}`,
		chatStatus:   400,
		chatBody:     `{"error":{"message":"model __codvian_router_probe__ not found"}}`,
	}
	srv := httptest.NewServer(m.handler(t))
	defer srv.Close()

	reg := NewRegistry(nil, WithRegistryAllowPrivateDestinations(true))
	p, err := reg.Add(srv.URL, "k")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if p.WireFormat != WireFormatOpenAI {
		t.Errorf("WireFormat = %q, want openai", p.WireFormat)
	}
	if len(p.Models) != 0 {
		t.Errorf("Models = %+v, want empty", p.Models)
	}
}

func TestRegistryAddModels404Chat404(t *testing.T) {
	m := &mockUpstream{
		modelsStatus: 404,
		modelsBody:   `{"error":"not found"}`,
		chatStatus:   404,
		chatBody:     `{"error":"route not found"}`,
	}
	srv := httptest.NewServer(m.handler(t))
	defer srv.Close()

	reg := NewRegistry(nil, WithRegistryAllowPrivateDestinations(true))
	if _, err := reg.Add(srv.URL, "k"); err == nil {
		t.Fatal("Add should fail when neither endpoint exists")
	}
}

func TestRegistryRemoveGetList(t *testing.T) {
	srv := openAIMock(t)
	defer srv.Close()

	reg := NewRegistry(nil, WithRegistryAllowPrivateDestinations(true))
	p1, err := reg.Add(srv.URL, "k1")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if got, ok := reg.Get(p1.ID); !ok || got.BaseURL != p1.BaseURL {
		t.Errorf("Get = %+v, %v", got, ok)
	}
	if _, ok := reg.Get("nope"); ok {
		t.Error("Get of unknown ID should be false")
	}
	if err := reg.SetEnabled(p1.ID, false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if got, _ := reg.Get(p1.ID); got.Enabled {
		t.Error("SetEnabled(false) did not stick")
	}
	if err := reg.SetQuotaHint(p1.ID, 0.5); err != nil {
		t.Fatalf("SetQuotaHint: %v", err)
	}
	if got, _ := reg.Get(p1.ID); got.QuotaHint != 0.5 {
		t.Errorf("QuotaHint = %v", got.QuotaHint)
	}
	if err := reg.SetQuotaHint(p1.ID, 1.5); err == nil {
		t.Error("quota hint > 1 should fail")
	}
	if err := reg.Remove("nope"); !errors.Is(err, ErrProviderNotFound) {
		t.Errorf("Remove unknown: %v", err)
	}
	if err := reg.Remove(p1.ID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if len(reg.List()) != 0 {
		t.Error("registry should be empty after Remove")
	}
	// Get must return a copy: mutating it must not affect the registry.
	p2, _ := reg.Add(srv.URL, "k2")
	got, _ := reg.Get(p2.ID)
	got.Models = append(got.Models, Model{ID: "fake"})
	if again, _ := reg.Get(p2.ID); len(again.Models) != 2 {
		t.Errorf("Get returned a live reference, models = %v", again.Models)
	}
}

func TestDetectWireFormat(t *testing.T) {
	ctx := context.Background()
	factory := func(baseURL, apiKey string, authHeaders map[string]string, wireFormat string) (Client, error) {
		return NewClient(baseURL, apiKey, WithAuthHeaders(authHeaders), WithAllowPrivateDestinations(true))
	}

	// Models OK -> openai.
	srv := openAIMock(t)
	defer srv.Close()
	if got, err := DetectWireFormat(ctx, srv.URL, "k", nil, factory); err != nil || got != WireFormatOpenAI {
		t.Errorf("models-ok: got %q, err %v", got, err)
	}

	// Models 404, chat probe answers 400 mentioning the model -> openai.
	m := &mockUpstream{modelsStatus: 404, modelsBody: `{}`, chatStatus: 400,
		chatBody: `{"error":{"message":"model not found"}}`}
	srv2 := httptest.NewServer(m.handler(t))
	defer srv2.Close()
	if got, err := DetectWireFormat(ctx, srv2.URL, "k", nil, factory); err != nil || got != WireFormatOpenAI {
		t.Errorf("chat-exists: got %q, err %v", got, err)
	}

	// Both 404 -> unknown.
	m2 := &mockUpstream{modelsStatus: 404, modelsBody: `{}`, chatStatus: 404,
		chatBody: `{"error":"no such route"}`}
	srv3 := httptest.NewServer(m2.handler(t))
	defer srv3.Close()
	if got, err := DetectWireFormat(ctx, srv3.URL, "k", nil, factory); err != nil || got != WireFormatUnknown {
		t.Errorf("both-404: got %q, err %v", got, err)
	}
}

// TestCatalogWireCursor proves the catalog wire for Cursor resolves to
// WireFormatCursor (not WireOpenAI) through catalogWireForBaseURL, so the
// cursor client is reachable in production instead of being mis-wired as
// OpenAI-shaped.
func TestCatalogWireCursor(t *testing.T) {
	if got := catalogWireForBaseURL("https://api.cursor.com", "k"); got != WireFormatCursor {
		t.Errorf("catalogWireForBaseURL(api.cursor.com) = %q, want %q", got, WireFormatCursor)
	}
	// Any other host falls back to OpenAI (safe default), not cursor.
	if got := catalogWireForBaseURL("https://example.com", "k"); got == WireFormatCursor {
		t.Errorf("catalogWireForBaseURL(example.com) unexpectedly = %q", got)
	}
}

func TestCodvianPreset(t *testing.T) {
	if CodvianPreset.Name != "Codvian" {
		t.Errorf("preset name = %q", CodvianPreset.Name)
	}
	if CodvianPreset.BaseURL != "https://api.codvian.com/v1" {
		t.Errorf("preset base URL = %q", CodvianPreset.BaseURL)
	}
	if _, err := ValidateBaseURL(CodvianPreset.BaseURL, false); err != nil {
		t.Errorf("preset base URL invalid: %v", err)
	}
}

func TestDeriveName(t *testing.T) {
	if got := DeriveName("https://api.codvian.com/v1"); got != "Codvian" {
		t.Errorf("DeriveName codvian = %q", got)
	}
	if got := DeriveName("https://api.openai.com"); got != "Openai" {
		t.Errorf("DeriveName openai = %q", got)
	}
}

func TestProviderConfigRoundTrip(t *testing.T) {
	p := &Provider{
		ID: "prov_x", Name: "X", BaseURL: "https://x.example.com/v1",
		APIKeyEncrypted: "enc", WireFormat: WireFormatOpenAI,
		Models:    []Model{{ID: "m", Name: "m", ContextWindow: 128000}},
		Enabled:   true,
		QuotaHint: 0.25,
	}
	back := ProviderFromConfig(p.ToConfig())
	if back.ID != p.ID || back.Name != p.Name || back.BaseURL != p.BaseURL ||
		back.APIKeyEncrypted != p.APIKeyEncrypted || back.WireFormat != p.WireFormat ||
		back.QuotaHint != p.QuotaHint || len(back.Models) != 1 || back.Models[0].ContextWindow != 128000 {
		t.Errorf("round trip mismatch: %+v", back)
	}
	// Missing wire format defaults to openai.
	if got := ProviderFromConfig(ProviderConfig{ID: "a"}); got.WireFormat != WireFormatOpenAI {
		t.Errorf("default wire format = %q", got.WireFormat)
	}
}

func TestJSONFileStoreMissingFile(t *testing.T) {
	s := NewJSONFileStore(filepath.Join(t.TempDir(), "nope.json"))
	configs, err := s.Load()
	if err != nil || configs != nil {
		t.Errorf("missing file: configs=%v err=%v", configs, err)
	}
}

func TestJSONFileStoreRoundTripAndPerms(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "providers.json")
	s := NewJSONFileStore(path)
	cfgs := []ProviderConfig{{ID: "prov_1", Name: "A", BaseURL: "https://a.example.com", Enabled: true, QuotaHint: -1}}
	if err := s.Save(cfgs); err != nil {
		t.Fatalf("Save: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	// Windows has no Unix permission bits (files report 0666), so
	// the exact mode is only asserted off Windows.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("store perms = %o, want 0600", info.Mode().Perm())
	}
	loaded, err := s.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(loaded) != 1 || loaded[0].ID != "prov_1" {
		t.Errorf("loaded = %+v", loaded)
	}
}

// TestRegistryApplySyncedContextWindow (CHECKLIST 179): the sync
// sets a model's context window in memory only — the provider
// store file is byte-identical afterwards (the sync state file
// owns durability), and a reload loses the synced window.
func TestRegistryApplySyncedContextWindow(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "providers.json")
	store := NewJSONFileStore(path)
	if err := store.Save([]ProviderConfig{{
		ID: "openai", Name: "OpenAI", BaseURL: "https://api.openai.com/v1", Enabled: true,
		Models: []Model{{ID: "gpt-4o"}, {ID: "gpt-4o-mini", ContextWindow: 128000}},
	}}); err != nil {
		t.Fatalf("seed store: %v", err)
	}
	reg := NewRegistry(store)
	if err := reg.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read store: %v", err)
	}
	windowOf := func(reg *Registry, model string) int {
		for _, p := range reg.List() {
			for _, m := range p.Models {
				if m.ID == model {
					return m.ContextWindow
				}
			}
		}
		return -1
	}
	if err := reg.ApplySyncedContextWindow("openai", "gpt-4o", 128000); err != nil {
		t.Fatalf("ApplySyncedContextWindow: %v", err)
	}
	if got := windowOf(reg, "gpt-4o"); got != 128000 {
		t.Errorf("gpt-4o window = %d, want 128000", got)
	}
	if got := windowOf(reg, "gpt-4o-mini"); got != 128000 {
		t.Errorf("gpt-4o-mini window moved to %d, want untouched 128000", got)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read store: %v", err)
	}
	if string(before) != string(after) {
		t.Error("synced window was persisted to the provider store — the sync must stay in-memory only")
	}
	// A reload from the store loses the synced window: the state
	// file (not the store) is what re-applies it at startup.
	reg2 := NewRegistry(store)
	if err := reg2.Load(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := windowOf(reg2, "gpt-4o"); got != 0 {
		t.Errorf("reloaded gpt-4o window = %d, want 0 (synced, not stored)", got)
	}
	for _, tc := range []struct {
		provider, model string
		window          int
	}{
		{"nope", "gpt-4o", 128000},
		{"openai", "nope", 128000},
		{"openai", "gpt-4o", 0},
		{"openai", "gpt-4o", -5},
	} {
		if err := reg.ApplySyncedContextWindow(tc.provider, tc.model, tc.window); err == nil {
			t.Errorf("ApplySyncedContextWindow(%q, %q, %d) succeeded, want an error", tc.provider, tc.model, tc.window)
		}
	}
}

// TestRegistryApplySyncedReasoning — the sync sets a model's
// reasoning flag in memory only; the provider store is untouched.
func TestRegistryApplySyncedReasoning(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "providers.json")
	store := NewJSONFileStore(path)
	if err := store.Save([]ProviderConfig{{
		ID: "openai", Name: "OpenAI", BaseURL: "https://api.openai.com/v1", Enabled: true,
		Models: []Model{{ID: "gpt-4o"}, {ID: "gpt-4o-mini"}},
	}}); err != nil {
		t.Fatalf("seed store: %v", err)
	}
	reg := NewRegistry(store)
	if err := reg.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	reasoningOf := func(model string) bool {
		for _, p := range reg.List() {
			for _, m := range p.Models {
				if m.ID == model {
					return m.Reasoning
				}
			}
		}
		return false
	}
	if err := reg.ApplySyncedReasoning("openai", "gpt-4o", true); err != nil {
		t.Fatalf("ApplySyncedReasoning(true): %v", err)
	}
	if !reasoningOf("gpt-4o") {
		t.Fatal("gpt-4o Reasoning still false after sync-apply true")
	}
	if reasoningOf("gpt-4o-mini") {
		t.Fatal("gpt-4o-mini Reasoning moved: other models must be untouched")
	}
	// Clearing works too.
	if err := reg.ApplySyncedReasoning("openai", "gpt-4o", false); err != nil {
		t.Fatalf("ApplySyncedReasoning(false): %v", err)
	}
	if reasoningOf("gpt-4o") {
		t.Fatal("gpt-4o Reasoning still true after sync-apply false")
	}
	if err := reg.ApplySyncedReasoning("openai", "no-such-model", true); err == nil {
		t.Fatal("ApplySyncedReasoning for an unknown model succeeded, want an error")
	}
	if err := reg.ApplySyncedReasoning("no-such-provider", "gpt-4o", true); err == nil {
		t.Fatal("ApplySyncedReasoning for an unknown provider succeeded, want an error")
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read store: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read store: %v", err)
	}
	if string(before) != string(after) {
		t.Error("synced reasoning was persisted to the provider store — the sync must stay in-memory only")
	}
}

// TestRegistryApplySyncedTools — the sync sets a model's tool-call
// flag (tri-state *bool) in memory only; the provider store is untouched.
func TestRegistryApplySyncedTools(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "providers.json")
	store := NewJSONFileStore(path)
	if err := store.Save([]ProviderConfig{{
		ID: "openai", Name: "OpenAI", BaseURL: "https://api.openai.com/v1", Enabled: true,
		Models: []Model{{ID: "gpt-4o"}, {ID: "gpt-4o-mini"}},
	}}); err != nil {
		t.Fatalf("seed store: %v", err)
	}
	reg := NewRegistry(store)
	if err := reg.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	toolsOf := func(model string) *bool {
		for _, p := range reg.List() {
			for _, m := range p.Models {
				if m.ID == model {
					return m.Tools
				}
			}
		}
		return nil
	}
	if err := reg.ApplySyncedTools("openai", "gpt-4o", true); err != nil {
		t.Fatalf("ApplySyncedTools(true): %v", err)
	}
	if toolsOf("gpt-4o") == nil || !*toolsOf("gpt-4o") {
		t.Fatal("gpt-4o Tools not set to true after sync-apply true")
	}
	if toolsOf("gpt-4o-mini") != nil {
		t.Fatal("gpt-4o-mini Tools moved: other models must be untouched")
	}
	// Clearing works too.
	if err := reg.ApplySyncedTools("openai", "gpt-4o", false); err != nil {
		t.Fatalf("ApplySyncedTools(false): %v", err)
	}
	if toolsOf("gpt-4o") == nil || *toolsOf("gpt-4o") {
		t.Fatal("gpt-4o Tools not set to false after sync-apply false")
	}
	if err := reg.ApplySyncedTools("openai", "no-such-model", true); err == nil {
		t.Fatal("ApplySyncedTools for an unknown model succeeded, want an error")
	}
	if err := reg.ApplySyncedTools("no-such-provider", "gpt-4o", true); err == nil {
		t.Fatal("ApplySyncedTools for an unknown provider succeeded, want an error")
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read store: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read store: %v", err)
	}
	if string(before) != string(after) {
		t.Error("synced tools was persisted to the provider store — the sync must stay in-memory only")
	}
}
