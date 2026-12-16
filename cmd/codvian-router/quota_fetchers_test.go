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
//   - the SOURCE guard (TestOpenStackCallsBuildQuotaFetchers): the
//     running binary's wiring still calls that builder, so the
//     fetchers reach the quota service.
//
// Bite proof (toggle evidence): with the quota.NewFetcher call inside
// buildQuotaFetchers removed, the functional guard FAILS (no fetcher
// is built for any provider). With the buildQuotaFetchers call in
// openStack removed, the source guard FAILS.

import (
	"os"
	"strings"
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
	{"cursor-api", "https://api.cursor.com"},
}

func TestBuildQuotaFetchersWiresEveryDocumentedProvider(t *testing.T) {
	providers := make([]*provider.Provider, 0, len(quotaCallSiteProviders)+2)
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
	// A catalog-added provider: registry ID is generated (prov_xxx),
	// CatalogID carries the catalog entry ID. The fetcher must be
	// built by looking up the spec via CatalogID.
	providers = append(providers, &provider.Provider{
		ID:        "prov_catalogadded",
		CatalogID: "xkiro",
		BaseURL:   "https://api.xkiro.com/v1",
		Enabled:   true,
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
	// The catalog-added provider: map key is its registry ID,
	// fetcher's Provider() is the catalog ID.
	if f, ok := fetchers["prov_catalogadded"]; !ok {
		t.Fatal("buildQuotaFetchers built no fetcher for catalog-added provider with CatalogID=xkiro")
	} else if f.Provider() != "xkiro" {
		t.Errorf("catalog-added fetcher Provider() = %q, want %q", f.Provider(), "xkiro")
	}
	if _, ok := fetchers["some-provider-without-a-documented-endpoint"]; ok {
		t.Error("buildQuotaFetchers built a fetcher for a provider with no documented usage endpoint")
	}
}

func TestOpenStackCallsBuildQuotaFetchers(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	if !strings.Contains(string(src), "quotaFetchers := buildQuotaFetchers(") {
		t.Fatal("openStack no longer calls buildQuotaFetchers: the live quota fetchers would never reach the quota service")
	}
}

// TestBuildQuotaFetchersKeyLessProviders: a provider whose usage
// endpoint needs no credential is built with a nil key, and a disabled
// provider gets no fetcher at all.
func TestBuildQuotaFetchersKeyLessProviders(t *testing.T) {
	providers := []*provider.Provider{
		{ID: "xkiro", BaseURL: "https://api.xkiro.com/v1", Enabled: true},
		{ID: "disabled-provider", BaseURL: "https://api.example.test/v1", Enabled: false},
	}
	fetchers := buildQuotaFetchers(providers, nil)
	if _, ok := fetchers["xkiro"]; !ok {
		t.Fatalf("buildQuotaFetchers with nil keyFor built no fetcher for xkiro")
	}
	if _, ok := fetchers["disabled-provider"]; ok {
		t.Errorf("buildQuotaFetchers built a fetcher for a disabled provider")
	}
}
