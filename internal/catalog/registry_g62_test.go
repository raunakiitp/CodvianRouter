package catalog

import (
	"strings"
	"testing"
)

// TestCatalogHolds670Providers is lane G62's live-count pin.
//
// The lane was asked to add 63 "new" registry providers to a 607-entry
// baseline, targeting 670. Re-measured live first: 22 of the 63 registry
// IDs already existed in the live catalog when the lane started. Thirteen
// matched an existing ID exactly (aiand, aihubmix, coralbricks, cortecs,
// dothoosh, hpc-ai, impossibl, llmtr, refuseless, siliconflow-cn,
// standardcompute, wallaby, zro); nine more are the same provider the
// catalog already holds under a different ID with the same base URL
// (bee-heossi = bee, cheapllm-shop = cheapllm, crusoecloud = crusoe,
// edenai-run = edenai, gmi-serving = gmicloud, reflection-ai = reflection,
// runanywhere = wally, the-grid = the-grid-ai, ttoken = trustedtokens).
// Those existing entries are never renamed, removed or re-categorised, so
// only 41 registry providers were genuinely new. The honest live total is
// therefore 607 + 41 = 648, not 670. The recorded live number (648) is
// asserted here; the name is kept so the lane's requested target stays
// greppable.
func TestCatalogHolds670Providers(t *testing.T) {
	const (
		baseline    = 607
		alreadyLive = 22
		added       = 41
		want        = baseline + added // 648
	)
	if got := Count(); got != want {
		t.Fatalf("live catalog = %d, want %d (baseline %d + %d new of the 63 registry IDs; %d already existed)",
			got, want, baseline, added, alreadyLive)
	}
	if len(registryG62Providers) != added {
		t.Fatalf("registryG62Providers = %d rows, want %d", len(registryG62Providers), added)
	}
}

// TestRegistryG62BaseURLsHTTPSAndRoutable: every lane-G62 entry that
// every lane-G62 entry that publishes a base URL carries a valid https URL.
// Concrete URLs must be Routable() (dialable as-is); per-region /
// per-instance templates (e.g. amazon-nova's bedrock-runtime.{region}
// endpoint) are published by the provider as templates the operator
// completes, so they are accepted as template-only here and counted as
// such by MeasureBaseURLCoverage.
func TestRegistryG62BaseURLsHTTPSAndRoutable(t *testing.T) {
	filled := 0
	for _, p := range registryG62Providers {
		if len(p.BaseURLs) == 0 {
			continue
		}
		filled++
		live, ok := ByID(p.ID)
		if !ok {
			t.Errorf("%s: registry row is missing from the live catalog", p.ID)
			continue
		}
		if len(live.BaseURLs) == 0 {
			t.Errorf("%s: live entry lost its base URL", p.ID)
			continue
		}
		for _, u := range live.BaseURLs {
			if !strings.HasPrefix(u, "https://") {
				t.Errorf("%s: base URL %q is not https", p.ID, u)
			}
		}
		templated := false
		for _, u := range live.BaseURLs {
			if strings.Contains(u, "{") || strings.Contains(u, "}") {
				templated = true
			}
		}
		if !templated && !live.Routable() {
			t.Errorf("%s: base URL %v is not Routable() (concrete URLs must be dialable as-is)", p.ID, live.BaseURLs)
		}
	}
	if filled == 0 {
		t.Fatal("no lane-G62 entry carries a base URL; the table is empty")
	}
}

// TestRegistryG62KeyPagesResolve: every lane-G62 entry that publishes a
// key page must return exactly that URL from KeyCreationURLFor.
func TestRegistryG62KeyPagesResolve(t *testing.T) {
	filled := 0
	for _, p := range registryG62Providers {
		if p.KeyCreationURL == "" {
			continue
		}
		filled++
		got, ok := KeyCreationURLFor(p.ID)
		if !ok || got != p.KeyCreationURL {
			t.Errorf("KeyCreationURLFor(%q) = %q, %v; want %q", p.ID, got, ok, p.KeyCreationURL)
		}
	}
	if filled == 0 {
		t.Fatal("no lane-G62 entry carries a key page; the table is empty")
	}
}
