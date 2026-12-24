package main

// The call-site guard for the live quota fetchers.
//
// The quota service is only as broad as the wiring that builds its
// fetchers: a provider whose fetcher is never built has an UNKNOWN
// quota, and unknown is never read as headroom. This file is the
// guard on that call site.
//
// Two halves:
//   - the FUNCTIONAL guard (TestBuildQuotaFetchersWiresEveryDocumentedProvider):
//     the production builder really does build a fetcher for every
//     provider this lane added, with that provider's id, and builds
//     NONE for a provider with no documented endpoint.
//   - the CALL-SITE guard (TestOpenStackCallsBuildQuotaFetchers): an
//     AST walk of openStack (not a substring match, so a comment or a
//     dead string cannot satisfy it) proving the builder's result is
//     assigned and handed to quota.NewService.
//
// Bite proof (toggle evidence): with the quota.NewFetcher call inside
// buildQuotaFetchers removed, the functional guard FAILS (no fetcher
// is built for any provider). With the buildQuotaFetchers call in
// openStack removed, the source guard FAILS.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// quotaCallSiteProviders are the providers this lane added, with the
// base URL the router registers them under. The base URL matters:
// a provider whose usage endpoint lives on the same host is derived
// from it, so a wrong base URL would read the wrong endpoint.
var quotaCallSiteProviders = []struct {
	id      string
	baseURL string
}{
	{"xkiro", "https://api.xkiro.com/v1"},
	{"kie", "https://api.kie.ai/openai/v1"},
	{"moonshotai", "https://api.moonshot.ai/v1"},
	{"moonshotai-cn", "https://api.moonshot.cn/v1"},
	{"featherless-ai", "https://api.featherless.ai/v1"},
	{"hyperbolic", "https://api.hyperbolic.ai/inference/v1"},
	{"atlascloud", "https://api.atlascloud.ai/v1"},
	{"aihubmix", "https://aihubmix.com/v1"},
	{"novita-ai", "https://api.novita.ai/openai"},
}

func TestBuildQuotaFetchersWiresEveryDocumentedProvider(t *testing.T) {
	providers := make([]*provider.Provider, 0, len(quotaCallSiteProviders)+1)
	for _, tc := range quotaCallSiteProviders {
		providers = append(providers, &provider.Provider{
			ID:      tc.id,
			BaseURL: tc.baseURL,
			Enabled: true,
		})
	}
	// A provider with no documented usage endpoint gets NO fetcher:
	// its quota stays unknown, never read as headroom.
	providers = append(providers, &provider.Provider{
		ID:      "some-provider-without-a-documented-endpoint",
		BaseURL: "https://example.test/v1",
		Enabled: true,
	})

	fetchers := buildQuotaFetchers(providers, func(*provider.Provider) string { return "sk-test" })
	for _, tc := range quotaCallSiteProviders {
		tc := tc
		t.Run(tc.id, func(t *testing.T) {
			f, ok := fetchers[tc.id]
			if !ok {
				t.Fatalf("buildQuotaFetchers built no fetcher for %q: the provider's live quota would stay UNKNOWN", tc.id)
			}
			if f.Provider() != tc.id {
				t.Errorf("fetcher provider = %q, want %q", f.Provider(), tc.id)
			}
		})
	}
	if _, ok := fetchers["some-provider-without-a-documented-endpoint"]; ok {
		t.Error("buildQuotaFetchers built a fetcher for a provider with no documented usage endpoint")
	}
}

func TestOpenStackCallsBuildQuotaFetchers(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}
	var openStack *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "openStack" && fn.Recv == nil {
			openStack = fn
		}
	}
	if openStack == nil {
		t.Fatal("openStack not found in main.go")
	}
	builtVar := ""
	handedToService := false
	ast.Inspect(openStack.Body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, rhs := range assign.Rhs {
			call, ok := rhs.(*ast.CallExpr)
			if !ok || i >= len(assign.Lhs) {
				continue
			}
			lhs, ok := assign.Lhs[i].(*ast.Ident)
			if !ok {
				continue
			}
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				if fun.Name == "buildQuotaFetchers" {
					builtVar = lhs.Name
				}
			case *ast.SelectorExpr:
				if pkg, ok := fun.X.(*ast.Ident); ok && pkg.Name == "quota" && fun.Sel.Name == "NewService" && builtVar != "" {
					for _, arg := range call.Args {
						if id, ok := arg.(*ast.Ident); ok && id.Name == builtVar {
							handedToService = true
						}
					}
				}
			}
		}
		return true
	})
	if builtVar == "" {
		t.Fatal("openStack no longer calls buildQuotaFetchers: the live quota fetchers would never reach the quota service")
	}
	if !handedToService {
		t.Fatalf("openStack builds %s via buildQuotaFetchers but never hands it to quota.NewService", builtVar)
	}
}

// TestBuildQuotaFetchersKeyLessProviders: a nil keyFor still builds
// fetchers (the credential check fails closed at Fetch time, see
// internal/quota), and a disabled provider with a documented
// endpoint (CatalogID xkiro) gets no fetcher at all.
func TestBuildQuotaFetchersKeyLessProviders(t *testing.T) {
	providers := []*provider.Provider{
		{ID: "xkiro", BaseURL: "https://api.xkiro.com/v1", Enabled: true},
		{ID: "disabled-xkiro", CatalogID: "xkiro", BaseURL: "https://api.xkiro.com/v1", Enabled: false},
	}
	fetchers := buildQuotaFetchers(providers, nil)
	if _, ok := fetchers["xkiro"]; !ok {
		t.Fatalf("buildQuotaFetchers with nil keyFor built no fetcher for xkiro")
	}
	if _, ok := fetchers["disabled-xkiro"]; ok {
		t.Errorf("buildQuotaFetchers built a fetcher for a disabled provider")
	}
}

// TestBuildQuotaFetchersKeysSpecByCatalogID is the call-site guard
// for the CatalogID keying: a provider registered under an
// operator-chosen instance id gets the fetcher of its catalog
// entry, keyed and reported under the instance id; a provider
// whose catalog entry has no documented endpoint (cursor-api: its
// Origin route needs a credential kind this router does not store)
// gets none, whatever its instance id.
//
// Bite: keying the spec lookup by p.ID alone (the pre-fix wiring)
// builds no fetcher for "my-kie" and fails this test.
func TestBuildQuotaFetchersKeysSpecByCatalogID(t *testing.T) {
	providers := []*provider.Provider{
		{ID: "my-kie", CatalogID: "kie", BaseURL: "https://api.kie.ai/openai/v1", Enabled: true},
		{ID: "kie", CatalogID: "kie", BaseURL: "https://api.kie.ai/openai/v1", Enabled: true},
		{ID: "my-cursor", CatalogID: "cursor-api", BaseURL: "https://api.cursor.com", Enabled: true},
		{ID: "cursor-api", CatalogID: "cursor-api", BaseURL: "https://api.cursor.com", Enabled: true},
		{ID: "disabled-kie", CatalogID: "kie", BaseURL: "https://api.kie.ai/openai/v1", Enabled: false},
	}
	fetchers := buildQuotaFetchers(providers, func(*provider.Provider) string { return "sk-test" })

	f, ok := fetchers["my-kie"]
	if !ok {
		t.Fatal("buildQuotaFetchers built no fetcher for instance my-kie (CatalogID kie): the spec lookup must use CatalogID")
	}
	if f.Provider() != "my-kie" {
		t.Errorf("fetcher provider = %q, want the instance id %q", f.Provider(), "my-kie")
	}
	if _, ok := fetchers["kie"]; !ok {
		t.Error("buildQuotaFetchers built no fetcher for the plain kie instance")
	}
	if _, ok := fetchers["my-cursor"]; ok {
		t.Error("buildQuotaFetchers built a fetcher for cursor-api: the Origin route needs a credential kind this router does not store")
	}
	if _, ok := fetchers["cursor-api"]; ok {
		t.Error("buildQuotaFetchers built a fetcher for cursor-api under its catalog id")
	}
	if _, ok := fetchers["disabled-kie"]; ok {
		t.Error("buildQuotaFetchers built a fetcher for a disabled provider")
	}
}
