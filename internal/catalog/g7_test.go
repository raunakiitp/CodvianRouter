package catalog

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// G7 — Area 3 catalog gaps (parity tracker Area 3). One test per row.
// Exact counts below are the catalog as measured 2026-11-19; a
// deliberate catalog change (triage round, new provider) must
// update them here, never silently.

// TestVerifiedOverlayPreservesReferenceFreeTier — parity tracker:518,
// WRONG row: All() replaced the whole entry with the verified one,
// dropping HasFreeTier for 11 providers. The overlay now merges:
// verified facts win, reference-only facts (free tier, notes)
// survive. cloudflare-ai is checked under its post-move ID
// cloudflare-workers-ai (triage round 3); novita-ai is a control
// (reference-only, renamed in round 4, never overlaid).
func TestVerifiedOverlayPreservesReferenceFreeTier(t *testing.T) {
	// merged ID -> reference ID (two entries were renamed by
	// triage ID moves after the overlay).
	refID := map[string]string{
		"cerebras": "cerebras", "cloudflare-workers-ai": "cloudflare-ai",
		"deepseek": "deepseek", "fireworks": "fireworks",
		"gemini": "gemini", "groq": "groq", "mistral": "mistral",
		"nvidia": "nvidia", "ollama-cloud": "ollama-cloud",
		"openrouter": "openrouter", "vertex": "vertex",
		"novita-ai": "novita",
	}
	for id, rid := range refID {
		p, ok := ByID(id)
		if !ok {
			t.Fatalf("%q not in catalog", id)
		}
		if !p.HasFreeTier {
			t.Fatalf("%q lost HasFreeTier in the verified overlay (WRONG-row regression)", id)
		}
		// The note survives verbatim — including an empty note
		// (ollama-cloud, vertex record a free tier with no note).
		var refNote string
		for _, rp := range referenceProviders {
			if rp.ID == rid {
				refNote = rp.FreeTierNote
			}
		}
		if p.FreeTierNote != refNote {
			t.Fatalf("%q FreeTierNote = %q, want the reference note %q", id, p.FreeTierNote, refNote)
		}
	}
	// The notes survive verbatim, not just the flag.
	if got, _ := ByID("groq"); !strings.Contains(got.FreeTierNote, "Free plan") {
		t.Fatalf("groq FreeTierNote = %q, want the reference note", got.FreeTierNote)
	}
	if got, _ := ByID("openrouter"); !strings.Contains(got.FreeTierNote, ":free") {
		t.Fatalf("openrouter FreeTierNote = %q, want the reference note", got.FreeTierNote)
	}
	// …and the verified facts still win where the verified entry
	// states them (the merge is not a revert to reference data).
	if got, _ := ByID("groq"); len(got.BaseURLs) == 0 || got.BaseURLs[0] != "https://api.groq.com/openai/v1" {
		t.Fatalf("groq base URLs = %v, want the verified base", got.BaseURLs)
	}
	if got, _ := ByID("openai"); got.Verification != VerificationDocs {
		t.Fatalf("openai verification = %q, want verified-from-docs", got.Verification)
	}
}

// TestBaseURLCoverage — parity tracker:500, PARTIAL row: 380/614 entries
// have a base URL. The coverage API is the honest measurement:
// routable (concrete) vs template-only vs absent, with the real
// gap isolated as API-capable providers without a base URL.
func TestBaseURLCoverage(t *testing.T) {
	cov := MeasureBaseURLCoverage()
	if cov.Total != Count() {
		t.Fatalf("coverage total = %d, catalog count = %d", cov.Total, Count())
	}
	// CT-8: the headline total is pinned so README/docs cannot drift
	// silently again — 614 at triage round 5 minus 4 CT-3 retirements.
	if cov.Total != 648 {
		t.Fatalf("catalog total = %d, want 648 (607 before lane G62, +41 new registry providers; 22 of the 63 registry IDs already existed)", cov.Total)
	}
	// A1 batches 1-16 (2026-11-27): seventy-eight API-key entries gained a
	// docs-verified base URL (deepinfra, hyperbolic, nscale, lambda-ai, featherless-ai, moonshot, yi, qianfan, heroku,
	// voyage-ai, llm7, jina-ai, oneminai, charm-hyper, dahl, freetheai, freemodel-dev,
	// naga-ac, openference-api, openvecta, glm-cn, glmt, gitlawb, gitlawb-gmi,
	// xiaomi-mimo-token-plan, volcengine-agent-plan, hcnsec, agnes-cn, apmix, kie,
	// baidu, 360ai, kimi-coding-apikey, sparkdesk, qwen-cloud-token-plan, vertex-partner),
	// all concrete except vertex-partner's documented {LOCATION} template — with
	// 457 / routable 444 / template-only 13; batch 16 added fourteen Item-2
	// rows (two audio, four search, eight local), all loopback/concrete — with
	// 471 / routable 458 / template-only 13 (the 609 total was unchanged because
	// each fill overlays an existing reference ID) — Item 6 then retired
	// anyscale and kluster, both of which had bases, so coverage is
	// 531 / routable 517 / template-only 14 against a 607 catalog.
	if cov.WithBaseURL+cov.WithoutByCategory[CategoryAPIKey]+cov.WithoutByCategory[CategoryAudio]+
		cov.WithoutByCategory[CategoryCloudAgent]+cov.WithoutByCategory[CategoryLocal]+
		cov.WithoutByCategory[CategoryNoAuth]+cov.WithoutByCategory[CategoryOAuth]+
		cov.WithoutByCategory[CategorySearch]+cov.WithoutByCategory[CategoryUpstreamProxy]+
		cov.WithoutByCategory[CategoryWebCookie] != cov.Total {
		t.Fatalf("coverage parts do not sum to total: %+v", cov)
	}
	if cov.Routable+cov.TemplateOnly != cov.WithBaseURL {
		t.Fatalf("routable %d + template-only %d != with-base-URL %d", cov.Routable, cov.TemplateOnly, cov.WithBaseURL)
	}
	// Lane G1 (provider base URLs, 2026-12-09) researched and filled a
	// concrete base URL on 44 of the 53 API-capable-without rows — 20 of
	// the 26 api-key, 9 of the 10 audio and all 15 filled search rows
	// that own a single published HTTPS base. The 9 that remain have no
	// single provider-owned base URL: per-instance/per-region/
	// per-deployment templates (sap, cerebrium, aws-polly), self-hosted
	// (searxng-search), a web-only product (codex-search, udio), a
	// per-instance gateway (gitlab) or no published API base at all
	// (llamagate, fenayai). So the gap drops 53 -> 9
	// (api-key 6 + audio 1 + search 2).
	if cov.APICapableWithout != 14 {
		t.Fatalf("API-capable without base URL = %d, want 14 (api-key 11 + audio 1 + search 2; 9 before lane G62, +5 base-less registry rows)", cov.APICapableWithout)
	}
	if cov.WithoutByCategory[CategoryAPIKey] != 11 {
		t.Fatalf("api-key without base URL = %d, want 11 (6 after lane G1: llamagate, fenayai, cerebrium, sap, udio, gitlab; +5 lane G62: amazon-nova, closeai-proxy, jamaibase, ospreyai, packycode)", cov.WithoutByCategory[CategoryAPIKey])
	}
}

// TestBaseURLsHTTPSAndRoutable (lane G1) pins every base URL this lane
// added: each of the 44 API-capable providers that own a single
// published HTTPS base must carry exactly that base, and it must be
// https and Routable() (concrete, no template placeholder) so a key is
// the only thing left before the router can call it. The nine entries
// still without a base are the ones with no single provider-owned base
// URL (see TestBaseURLCoverage) and are deliberately absent here.
func TestBaseURLsHTTPSAndRoutable(t *testing.T) {
	filled := map[string]string{
		// api-key
		"crof":             "https://crof.ai/v1",
		"g4f-groq":         "https://g4f.space/api/groq",
		"g4f-gemini":       "https://g4f.space/api/gemini",
		"g4f-pollinations": "https://g4f.space/api/pollinations",
		"g4f-ollama":       "https://g4f.space/api/ollama",
		"g4f-nvidia":       "https://g4f.space/api/nvidia",
		"getgoapi":         "https://getgoapi.com/v1",
		"thebai":           "https://api.theb.ai/v1",
		"tabitoken":        "https://tabitoken.com/v1",
		"pioneer":          "https://api.pioneer.ai/v1",
		"codestral":        "https://codestral.mistral.ai/v1",
		"nube":             "https://ai.nube-api.com/v1",
		"replicate":        "https://api.replicate.com/v1",
		"monsterapi":       "https://api.monsterapi.ai",
		"datarobot":        "https://app.datarobot.com/api/v2",
		"baichuan":         "https://api.baichuan-ai.com/v1",
		"coze":             "https://api.coze.com",
		"v0-vercel":        "https://api.v0.dev/v1",
		"typesafe":         "https://api.typesafe.ai",
		"tinyfish":         "https://api.fetch.tinyfish.ai",
		// audio
		"deepgram":     "https://api.deepgram.com/v1",
		"assemblyai":   "https://api.assemblyai.com/v2",
		"soniox":       "https://api.soniox.com/v1",
		"elevenlabs":   "https://api.elevenlabs.io/v1",
		"cartesia":     "https://api.cartesia.ai",
		"playht":       "https://api.play.ht",
		"gladia":       "https://api.gladia.io",
		"rev-ai":       "https://api.rev.ai",
		"speechmatics": "https://eu1.asr.api.speechmatics.com/v2",
		// search
		"serper-search":     "https://google.serper.dev",
		"brave-search":      "https://api.search.brave.com/res/v1",
		"tavily-search":     "https://api.tavily.com",
		"anysearch-search":  "https://api.anysearch.com",
		"firecrawl":         "https://api.firecrawl.dev/v2",
		"google-pse-search": "https://www.googleapis.com/customsearch/v1",
		"nimble-search":     "https://sdk.nimbleway.com/v2",
		"parallel-search":   "https://api.parallel.ai",
		"keenable-search":   "https://api.keenable.ai",
		"linkup-search":     "https://api.linkup.so/v1",
		"searchapi-search":  "https://www.searchapi.io/api/v1",
		"youcom-search":     "https://api.you.com/v1",
		"xquik-search":      "https://xquik.com/api/v1",
		"ollama-search":     "https://ollama.com/v1",
		"context7":          "https://context7.com/api",
	}
	if len(filled) != 44 {
		t.Fatalf("lane-G1 filled table has %d entries, want 44", len(filled))
	}
	for id, wantURL := range filled {
		p, ok := ByID(id)
		if !ok {
			t.Fatalf("%q not in catalog", id)
		}
		if len(p.BaseURLs) != 1 || p.BaseURLs[0] != wantURL {
			t.Fatalf("%q base URLs = %v, want [%q]", id, p.BaseURLs, wantURL)
		}
		if !strings.HasPrefix(wantURL, "https://") {
			t.Fatalf("%q base URL %q is not https", id, wantURL)
		}
		if !p.Routable() {
			t.Fatalf("%q base URL %v is not Routable()", id, p.BaseURLs)
		}
	}
}

func TestProviderRoutable(t *testing.T) {
	cases := []struct {
		urls []string
		want bool
	}{
		{[]string{"https://api.example.com/v1"}, true},
		{[]string{"http://localhost:11434"}, true}, // loopback serves locally
		{[]string{"https://{resource}.openai.azure.com/openai/v1/"}, false},
		{[]string{"https://{LOCATION}-aiplatform.googleapis.com/v1"}, false},
		{[]string{"https://{resource}.example.com", "https://api.example.com/v1"}, true}, // one concrete base suffices
		{[]string{}, false},
		{[]string{"not a url"}, false},
	}
	for _, tc := range cases {
		if got := (Provider{BaseURLs: tc.urls}).Routable(); got != tc.want {
			t.Fatalf("Routable(%v) = %v, want %v", tc.urls, got, tc.want)
		}
	}
}

// TestStaticModelsField — parity tracker:503, PARTIAL row: no static
// per-provider model list existed. The field, accessor and
// deep-copy now exist; the seed data itself is still empty
// (populating it needs a models.dev snapshot import — a data
// task, not invented IDs), so this test proves the mechanism.
func TestStaticModelsField(t *testing.T) {
	p := Provider{ID: "x", Name: "X", Models: []string{"a-1", "b-2"}}
	if got := p.StaticModels(); len(got) != 2 || got[0] != "a-1" {
		t.Fatalf("StaticModels = %v", got)
	}
	// StaticModels returns a copy, and Clone deep-copies the list.
	got := p.StaticModels()
	got[0] = "tampered"
	if p.Models[0] != "a-1" {
		t.Fatal("StaticModels shares the list with the provider")
	}
	c := p.Clone()
	c.Models[0] = "tampered"
	if p.Models[0] != "a-1" {
		t.Fatal("Clone shares the Models list with the original")
	}
	// Validation rejects an empty model ID.
	if err := (Provider{ID: "x", Name: "X", Models: []string{"ok", ""}}).Validate(); err == nil {
		t.Fatal("empty static model ID validated without error")
	}
}

// TestFreeTierProviders — parity tracker:511, PARTIAL row: HasFreeTier
// existed but was surfaced nowhere. The catalog side now exposes
// the free-tier set; server/dashboard surfacing is a follow-up
// (server files are another builder's, dashboard is M10).
func TestFreeTierProviders(t *testing.T) {
	if got := FreeTierCount(); got != 162 {
		t.Fatalf("FreeTierCount = %d, want 162 (157 reference + 4 additional + 1 verified-only; CT-3 retired blackbox, ai21, bytez out of the 165)", got)
	}
	for _, p := range FreeTierProviders() {
		if !p.HasFreeTier {
			t.Fatalf("FreeTierProviders returned %q without HasFreeTier", p.ID)
		}
	}
}

// TestFreeTierPoolsAndRanking — parity tracker:512, MISSING row: no
// pools, no budget aggregation, no rankings. Pools group the
// verified free-tier set by category and the ranking orders it by
// evidence strength (docs-verified first). No token budget is
// aggregated: no verified per-provider free budget exists to
// aggregate, and inventing one would breach the honesty rules.
func TestFreeTierPoolsAndRanking(t *testing.T) {
	pools := FreeTierPools()
	if len(pools) != 7 {
		t.Fatalf("free-tier pools = %d, want 7", len(pools))
	}
	sum := 0
	for _, pool := range pools {
		if len(pool.Providers) == 0 {
			t.Fatalf("pool %q is empty", pool.Name)
		}
		for _, p := range pool.Providers {
			if string(p.Category) != pool.Name || !p.HasFreeTier {
				t.Fatalf("pool %q contains %q (category %q, free=%v)", pool.Name, p.ID, p.Category, p.HasFreeTier)
			}
		}
		sum += len(pool.Providers)
	}
	if sum != FreeTierCount() {
		t.Fatalf("pools hold %d providers, free-tier count is %d", sum, FreeTierCount())
	}
	s := SummarizeFreeTier()
	// VerifiedDocs moved 18 -> 51 with the A1 batch fills (33
	// free-tier entries became docs-verified across batches 1-16; their
	// free-tier notes were already present and unchanged).
	if s.Total != 162 || s.Pools != 7 || s.VerifiedDocs != 57 || s.WithNote != 145 {
		t.Fatalf("free-tier summary = %+v, want {Total 162, VerifiedDocs 51, WithNote 145, Pools 7} (CT-3 retired 3 free-tier entries, all with notes; A1 batches added 33 docs-verified; the A3 item 7 batch docs-verified 6 more free-tier entries)", s)
	}
	ranked := FreeTierRanking()
	if len(ranked) != FreeTierCount() {
		t.Fatalf("ranking holds %d, want %d", len(ranked), FreeTierCount())
	}
	if ranked[0].Verification != VerificationDocs {
		t.Fatalf("ranking starts with %q (%s), want a docs-verified entry first", ranked[0].ID, ranked[0].Verification)
	}
	again := FreeTierRanking()
	for i := range ranked {
		if ranked[i].ID != again[i].ID {
			t.Fatal("FreeTierRanking is not deterministic across calls")
		}
	}
}

// TestKeyCreationURLs — Lane G4 fills KeyCreationURL
// for every api-key provider: a specific key-management/console/signup
// URL where one is recorded, and the provider's docs root (Website)
// as fallback guidance where no direct key page is recorded. closeai-proxy and ospreyai publish no
// provider-owned documentation at all, so they record no URL (see noKeyPage
// in keycreation_test.go).
//
// Honest counts (executed against the live catalog):
//   - 514 total api-key providers
//   - 512 carry a KeyCreationURL (514 minus 2 documented exceptions)
//   - 2 documented exceptions with no URL: closeai-proxy, ospreyai
//   - Of the 512 with a URL, 63 record a specific key-management,
//     console or signup URL (KeyCreationFallback=false) and 449 are
//     website/docs-root fallbacks (KeyCreationFallback=true). The
//     false bucket means only "specific URL recorded", not
//     "re-verified against the provider's docs" — entry-level
//     Verification carries that status. The per-entry flag is the
//     source of truth, not a free-text note.
func TestKeyCreationURLs(t *testing.T) {
	n := 0
	var specific int
	var fallback int
	for _, p := range All() {
		if p.Category != CategoryAPIKey || p.Retired {
			continue
		}
		if noKeyPage[p.ID] {
			continue
		}
		if p.KeyCreationURL == "" {
			t.Fatalf("%q: api-key provider has no KeyCreationURL", p.ID)
		}
		n++
		if !strings.HasPrefix(p.KeyCreationURL, "https://") {
			t.Fatalf("%q key URL = %q, want https", p.ID, p.KeyCreationURL)
		}
		if p.KeyCreationFallback {
			fallback++
		} else {
			specific++
		}
		// A fallback flag means the URL is the docs root; a specific
		// flag means it is not. Cross-check consistency (trailing slashes
		// normalized on both sides; keyCreationFallbackManual exceptions aside).
		website := strings.TrimSuffix(p.Website, "/")
		url := strings.TrimSuffix(p.KeyCreationURL, "/")
		if p.KeyCreationFallback && url != website && !keyCreationFallbackManual[p.ID] {
			t.Fatalf("%q marked fallback but key URL %q != Website %q", p.ID, p.KeyCreationURL, website)
		}
		if !p.KeyCreationFallback && url == website {
			t.Fatalf("%q marked specific but key URL %q == Website %q", p.ID, p.KeyCreationURL, website)
		}
	}
	// 514 api-key providers minus the 2 undocumented placeholders.
	if n != 512 {
		t.Fatalf("entries with a key-creation URL = %d, want 512 (55 seeded + 457 lane G4 fills)", n)
	}
	// Pin the honest split: 63 specific recorded key pages, 449
	// website/docs-root fallbacks. Changing any entry's URL between
	// its website and a specific page moves these counts and fails
	// here, so the README/PR-body figures cannot drift silently.
	if specific != 63 || fallback != 449 {
		t.Fatalf("key-creation split = %d specific / %d fallback, want 63 / 449", specific, fallback)
	}
	// The README states the same figures; bind its prose to the
	// executed counts so the documentation cannot drift from the
	// catalog (editing either side alone fails here).
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatalf("read README for key-creation figures: %v", err)
	}
	for _, want := range []string{
		fmt.Sprintf("%d of those\nURLs are specific", specific),
		fmt.Sprintf("%d are the provider's website/docs root", fallback),
		fmt.Sprintf("The %d/%d split is pinned", specific, fallback),
	} {
		if !strings.Contains(string(readme), want) {
			t.Fatalf("README key-creation figures drifted: missing %q", want)
		}
	}
	t.Logf("key-creation URLs: %d specific key pages, %d docs-root fallbacks, 2 documented exceptions (closeai-proxy, ospreyai)", specific, fallback)
	for id, want := range map[string]string{
		"beatapi":               "https://beatapi.io/dashboard/apikeys",
		"magnific":              "https://magnific.com/user/api-keys",
		"oneminai":              "https://docs.1min.ai/docs/api/create-api-key",
		"cloudflare-workers-ai": "https://dash.cloudflare.com",
		// Lane G4 specific key pages (recorded URLs, not Website fallback).
		"charm-hyper": "https://console.charm.land/",
		"opper":       "https://platform.opper.ai",
		"requesty":    "https://app.requesty.ai/api-keys",
		"zylo-api":    "https://console.zyloai.net",
		"fastrouter":  "https://dashboard.fastrouter.ai/",
		"anyapi":      "https://dash.anyapi.ai/?page=api-keys",
		"electronhub": "https://app.electronhub.ai/",
		"lyceum":      "https://dashboard.lyceum.technology",
	} {
		got, ok := KeyCreationURLFor(id)
		if !ok || got != want {
			t.Fatalf("KeyCreationURLFor(%q) = %q, %v; want %q", id, got, ok, want)
		}
	}
	if _, ok := KeyCreationURLFor("no-such-provider"); ok {
		t.Fatal("KeyCreationURLFor returned a URL for an unknown provider")
	}
	// agentrouter was reclassified as a fallback (its own notes admit the
	// key page was not verified against the provider's own docs).
	if got, _ := KeyCreationURLFor("agentrouter"); got != "https://pro.agentrouter.org/" {
		t.Fatalf("KeyCreationURLFor(agentrouter) = %q, want https://pro.agentrouter.org/", got)
	}
	p, _ := ByID("agentrouter")
	if !p.KeyCreationFallback {
		t.Fatal("agentrouter KeyCreationFallback = false, want true (reclassified as fallback)")
	}
	// KeyCreationLinkFor must carry the same fallback status the
	// entry flag holds, for both buckets, so link consumers label
	// fallbacks as provider-site links instead of key pages.
	if u, fb, ok := KeyCreationLinkFor("agentrouter"); !ok || !fb || u != "https://pro.agentrouter.org/" {
		t.Fatalf("KeyCreationLinkFor(agentrouter) = %q, %v, %v; want pro.agentrouter.org fallback", u, fb, ok)
	}
	if u, fb, ok := KeyCreationLinkFor("openrouter"); !ok || fb || u != "https://openrouter.ai/settings/keys" {
		t.Fatalf("KeyCreationLinkFor(openrouter) = %q, %v, %v; want specific key page", u, fb, ok)
	}
	if _, _, ok := KeyCreationLinkFor("closeai-proxy"); ok {
		t.Fatal("KeyCreationLinkFor(closeai-proxy) ok = true, want false (documented no-URL exception)")
	}
}
