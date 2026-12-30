package catalog

// A1 (Gap 1) pins: catalog fill progress and catalog-shape drift.
//
// These numbers are updated DELIBERATELY as each base-URL batch lands.
// They exist so that a silent regression — an entry losing its URL, a
// category growing unroutable entries, a filled entry losing its
// docs-verified status — fails the build instead of shipping.

import (
	"strings"
	"testing"
)

// filledA1Batch1 are the entries filled in the first A1 base-URL batch,
// each against the provider's own documentation (2026-11-27).
var filledA1Batch1 = map[string]string{
	"deepinfra":  "https://api.deepinfra.com/v1/openai",
	"hyperbolic": "https://api.hyperbolic.ai/inference/v1",
	"nscale":     "https://inference.api.nscale.com/v1",
	"voyage-ai":  "https://api.voyageai.com/v1",
	"llm7":       "https://api.llm7.io/v1",
	"jina-ai":    "https://api.jina.ai/v1",
}

// TestA1Batch1EntriesFilled proves every entry filled in this batch
// kept its verified shape: the documented base URL, docs verification,
// and a real documentation SourceURL (never "reference-metadata").
func TestA1Batch1EntriesFilled(t *testing.T) {
	byID := make(map[string]Provider, len(All()))
	for _, p := range All() {
		byID[p.ID] = p
	}
	for id, wantURL := range filledA1Batch1 {
		p, ok := byID[id]
		if !ok {
			t.Errorf("%s: missing from the live catalog", id)
			continue
		}
		if len(p.BaseURLs) != 1 || p.BaseURLs[0] != wantURL {
			t.Errorf("%s: BaseURLs = %v, want exactly [%s]", id, p.BaseURLs, wantURL)
		}
		if p.Verification != VerificationDocs {
			t.Errorf("%s: Verification = %q, want docs-verified", id, p.Verification)
		}
		if !strings.HasPrefix(p.SourceURL, "https://") || p.SourceURL == "reference-metadata" {
			t.Errorf("%s: SourceURL = %q, want the provider's own docs URL", id, p.SourceURL)
		}
		if len(p.Endpoints) == 0 {
			t.Errorf("%s: no endpoints declared — a filled entry must say which surfaces it serves", id)
		}
		for _, e := range p.Endpoints {
			if e.AuthKind == "" {
				t.Errorf("%s: endpoint %q has no auth kind", id, e.Endpoint)
			}
		}
	}
}

// TestCatalogShapePins pins the live catalog totals so drift is loud.
// Update these numbers in the same commit that changes the catalog,
// with the reason in the commit message.
func TestCatalogShapePins(t *testing.T) {
	const wantTotal = 648 // 607 before lane G62; +41 new registry providers (22 of the 63 registry IDs already existed and were left untouched)
	nilByCategory := map[Category]int{
		CategoryAPIKey:        0,  // Lane D5 (G1, 2026-12-15): all api-key base-less rows resolved — ospreyai carries the base URL documented on the provider's own site; llamagate, jamaibase, packycode and closeai-proxy carry provider-published base URLs; cerebrium, sap, aws-polly, amazon-nova and gitlab kept api-key / audio with per-instance / per-region template base URLs; fenayai, udio, codex-search and searxng-search stayed in honest no-API-surface categories
		CategoryWebCookie:     39, // 37 before Lane D5; +2 (udio, codex-search moved here as web-only products with no public API)
		CategoryOAuth:         15,
		CategorySearch:        0, // Lane D5: codex-search and searxng-search moved out of search (web-only product; self-hosted)
		CategoryLocal:         1, // Lane D5: searxng-search moved here (self-hosted metasearch)
		CategoryAudio:         0, // Lane D5: aws-polly kept in audio with a per-region template base URL (https://polly.{region}.amazonaws.com), so no audio entry is without a base URL
		CategoryNoAuth:        10,
		CategoryCloudAgent:    3, // back to the pre-D5 3 (cerebrium, sap, aws-polly, amazon-nova kept api-key / audio with per-instance / per-region template base URLs)
		CategoryUpstreamProxy: 3, // 2 before Lane D5; +1 (fenayai — no provider-published base URL); llamagate, gitlab, closeai-proxy, jamaibase and packycode carry provider-published base URLs now
	}
	all := All()
	if len(all) != wantTotal {
		t.Fatalf("live catalog = %d entries, want %d (a fill must overlay an existing ID, not add one)", len(all), wantTotal)
	}
	got := map[Category]int{}
	for _, p := range all {
		if len(p.BaseURLs) == 0 {
			got[p.Category]++
		}
	}
	total := 0
	for c, want := range nilByCategory {
		if got[c] != want {
			t.Errorf("category %q: %d entries without a base URL, want %d — update the pin deliberately if this is intended", c, got[c], want)
		}
		total += want
	}
	sum := 0
	for _, n := range got {
		sum += n
	}
	if sum != total {
		t.Errorf("live nil base-URL entries = %d, want %d across all categories", sum, total)
	}
}

// TestLaneD5ResolvedEntriesCiteDocsEvidence is the Lane D5 evidence guard.
// Every provider this lane resolved with a base URL must carry
// VerificationDocs and a SourceURL that points at the provider's own
// documentation — never reference-metadata, never empty — and must keep
// its base URL. Stripping SourceURL + Verification from a resolved entry
// must fail this test (the mutation/bite proof mutates one resolved entry,
// expects this test to fail, then restores and expects it to pass).
func TestLaneD5ResolvedEntriesCiteDocsEvidence(t *testing.T) {
	resolved := map[string]string{
		"llamagate":     "https://llamagate.dev/docs",
		"jamaibase":     "https://docs.jamaibase.com/developer-reference/ts-js",
		"packycode":     "https://codex.packycode.com/docs",
		"closeai-proxy": "https://doc.closeai-asia.com/tutorial/api/openai.html",
		"ospreyai":      "https://open.ospreyai.cn",
		"cerebrium":     "https://cerebrium.ai/docs/endpoints/inference-api",
		"sap":           "https://developers.sap.com/tutorials/ai-core-setup/",
		"aws-polly":     "https://docs.aws.amazon.com/general/latest/gr/pol.html",
		"amazon-nova":   "https://docs.aws.amazon.com/bedrock/latest/userguide/endpoints.html",
		"gitlab":        "https://docs.gitlab.com/api/code_suggestions/",
	}
	for id, wantSrc := range resolved {
		p, ok := ByID(id)
		if !ok {
			t.Fatalf("%s: missing from the live catalog", id)
		}
		if p.Verification != VerificationDocs {
			t.Errorf("%s: Verification = %q, want %q (docs-verified)", id, p.Verification, VerificationDocs)
		}
		src := strings.TrimSpace(p.SourceURL)
		if src == "" || src == "reference-metadata" {
			t.Errorf("%s: SourceURL = %q — resolved entries must cite provider documentation", id, src)
		}
		if src != wantSrc {
			t.Errorf("%s: SourceURL = %q, want %q (the provider's own documentation)", id, src, wantSrc)
		}
		if !strings.HasPrefix(src, "https://") {
			t.Errorf("%s: SourceURL %q is not https", id, src)
		}
		if len(p.BaseURLs) == 0 {
			t.Errorf("%s: resolved entry has no base URL", id)
		}
	}
}

// TestFilledEntriesHaveDocsSource is the general honesty rule for the
// whole catalog: any entry that claims docs verification must cite a
// source that is not the generic reference-metadata placeholder (an
// external docs URL must be https), and any entry with a base URL must
// declare at least one wire format (otherwise it cannot be dialed).
// Codvian's own preset entry legitimately cites the internal registry
// as its source — it has no third-party docs to point at.
func TestFilledEntriesHaveDocsSource(t *testing.T) {
	for _, p := range All() {
		if p.Verification == VerificationDocs {
			src := strings.TrimSpace(p.SourceURL)
			if src == "" || src == "reference-metadata" {
				t.Errorf("%s: docs-verified but SourceURL = %q", p.ID, src)
			}
			if strings.HasPrefix(src, "http://") {
				t.Errorf("%s: docs source must be https, got %q", p.ID, src)
			}
		}
		if len(p.BaseURLs) > 0 && len(p.WireFormats) == 0 {
			t.Errorf("%s: has a base URL but declares no wire format", p.ID)
		}
	}
}

// A3 item 5 (2026-11-27) pins: the no-auth mechanisms behind the ten
// CategoryNoAuth entries (internal/noauth), pinned here from the
// catalog side so the rows cannot silently drift.

// A3 item 5 (2026-11-27) pin: the ten no-auth mechanisms live in
// internal/noauth (keyless endpoints, CLI bridges, documented limits);
// the catalog rows deliberately stay base-URL-less: the five CT-4
// entry-403 providers must remain un-addable (ct4_test.go), the five
// CLI bridges own their endpoints, and three web surfaces have no
// documented anonymous endpoint. This test pins the stay-nil shape so
// a future fill must go through the CT-4 pin deliberately.
func TestNoAuthRowsStayNilMechanismsInNoauthPkg(t *testing.T) {
	for _, id := range []string{
		"aihorde", "auggie", "cloudflare-playground", "codex-app-server",
		"devin-cli-agentic", "duckduckgo-web", "minimax-code", "uncloseai",
		"veoaifree-web", "zcode",
	} {
		p, ok := ByID(id)
		if !ok {
			t.Fatalf("%s: missing from the live catalog", id)
		}
		if len(p.BaseURLs) != 0 {
			t.Errorf("%s: BaseURLs = %v, want nil — no-auth rows keep no base URL; the connection mechanism lives in internal/noauth", id, p.BaseURLs)
		}
		if p.DefaultAuthKind() != AuthNone {
			t.Errorf("%s: DefaultAuthKind = %q, want none (the empty-key allowance the router applies)", id, p.DefaultAuthKind())
		}
		if reason := p.UnroutableReason(); !strings.Contains(reason, "not documented yet") && !strings.Contains(reason, "not yet") {
			t.Errorf("%s: unroutable reason = %q, want the pending-verification statement", id, reason)
		}
	}
}

// A3 item 7 (2026-11-27) pins: the OAuth + Local base-URL fills, each
// verified against the provider's own documentation.
var filledA3OAuth = map[string]string{
	"codex":       "https://chatgpt.com/backend-api/codex",
	"kimi-coding": "https://api.kimi.com/coding/v1",
	"kilocode":    "https://ai-gateway.kilo.ai/api/v1",
	"cline":       "https://api.cline.bot/api/v1",
	"openference": "https://api.openference.com/v1",
	"qoder":       "https://api.qoder.com/api/v1/cloud",
	"devin-cli":   "https://api.devin.ai/v1",
	"amazon-q":    "https://q.us-east-1.amazonaws.com",
	"kiro":        "https://q.us-east-1.amazonaws.com",
	"cursor":      "https://api2.cursor.sh",
	"ghe-copilot": "https://api.enterprise.githubcopilot.com",
	"gitlab-duo":  "https://{gitlab-instance}/api/v4",
	"renderhour":  "https://renderhour.com/api/mcp",
}

var filledA3Local = map[string]string{
	"opencode-server": "http://127.0.0.1:4096",
	"llamafile":       "http://localhost:8080/v1",
	"triton":          "http://localhost:9000/v1",
	"sdwebui":         "http://127.0.0.1:7860",
	"comfyui":         "http://127.0.0.1:8188",
}

// TestA3FillsEntriesFilled proves every entry filled in the A3 item 7
// batch kept its verified shape: the documented base URL, docs
// verification, a real documentation SourceURL, and a declared wire
// format.
func TestA3FillsEntriesFilled(t *testing.T) {
	for _, batch := range []map[string]string{filledA3OAuth, filledA3Local} {
		for id, wantURL := range batch {
			p, ok := ByID(id)
			if !ok {
				t.Errorf("%s: missing from the live catalog", id)
				continue
			}
			if len(p.BaseURLs) == 0 || p.BaseURLs[0] != wantURL {
				t.Errorf("%s: BaseURLs = %v, want first %s", id, p.BaseURLs, wantURL)
			}
			if p.Verification != VerificationDocs {
				t.Errorf("%s: Verification = %q, want docs-verified", id, p.Verification)
			}
			if !strings.HasPrefix(p.SourceURL, "https://") {
				t.Errorf("%s: SourceURL = %q, want the provider's own docs URL", id, p.SourceURL)
			}
			if len(p.WireFormats) == 0 {
				t.Errorf("%s: has a base URL but declares no wire format", id)
			}
			if p.Category != CategoryOAuth && p.Category != CategoryLocal {
				t.Errorf("%s: category = %q, want oauth or local", id, p.Category)
			}
		}
	}
}

// TestLaneD5TemplateRowsResolveViaProductionSubstitution pins the
// template-row routability justification: cerebrium, sap, amazon-nova
// and gitlab (api-key) plus aws-polly (audio) carry docs-published
// per-instance / per-region templates, the same catalog convention as
// bedrock/watsonx (catalog.go BaseURLs, custom.go
// validateCatalogBaseURL). They are not dialable as-is — Routable()
// is false and UnroutableReason names the completion requirement —
// but production add-time substitution resolves them: the server
// accepts template_params (internal/server/providers_add.go) and the
// provider registry resolves them via ResolveBaseURLTemplate
// (internal/provider/registry.go). This test proves each row's exact
// template resolves to a concrete https base through that production
// function, and that omitting a parameter is refused by name.
func TestLaneD5TemplateRowsResolveViaProductionSubstitution(t *testing.T) {
	rows := []struct {
		id       string
		category Category
		template string
		params   map[string]string
		resolved string
	}{
		{"cerebrium", CategoryAPIKey, "https://api.cerebrium.ai/v4/{project_id}/{app_name}/{function_name}",
			map[string]string{"project_id": "p-abcd1234", "app_name": "my-app", "function_name": "predict"},
			"https://api.cerebrium.ai/v4/p-abcd1234/my-app/predict"},
		{"sap", CategoryAPIKey, "https://api.ai.{region}.aws.ml.hana.ondemand.com/v2",
			map[string]string{"region": "eu-central-1"},
			"https://api.ai.eu-central-1.aws.ml.hana.ondemand.com/v2"},
		{"amazon-nova", CategoryAPIKey, "https://bedrock-runtime.{region}.amazonaws.com",
			map[string]string{"region": "us-east-1"},
			"https://bedrock-runtime.us-east-1.amazonaws.com"},
		{"gitlab", CategoryAPIKey, "https://{instance}/api/v4",
			map[string]string{"instance": "gitlab.example.com"},
			"https://gitlab.example.com/api/v4"},
		{"aws-polly", CategoryAudio, "https://polly.{region}.amazonaws.com",
			map[string]string{"region": "eu-west-1"},
			"https://polly.eu-west-1.amazonaws.com"},
	}
	for _, row := range rows {
		p, ok := ByID(row.id)
		if !ok {
			t.Fatalf("%s: missing from the live catalog", row.id)
		}
		if p.Category != row.category {
			t.Errorf("%s: Category = %q, want %q (template fill keeps its API-capable category)", row.id, p.Category, row.category)
		}
		if len(p.BaseURLs) != 1 || p.BaseURLs[0] != row.template {
			t.Fatalf("%s: BaseURLs = %v, want exactly [%q]", row.id, p.BaseURLs, row.template)
		}
		if p.Routable() {
			t.Errorf("%s: template base must not be Routable() before substitution", row.id)
		}
		if reason := p.UnroutableReason(); !strings.Contains(reason, "template that must be completed") {
			t.Errorf("%s: UnroutableReason = %q, want the template-completion reason", row.id, reason)
		}
		if _, err := ResolveBaseURLTemplate(row.template, nil); err == nil {
			t.Errorf("%s: resolving without template parameters must be refused", row.id)
		}
		got, err := ResolveBaseURLTemplate(row.template, row.params)
		if err != nil {
			t.Fatalf("%s: ResolveBaseURLTemplate: %v", row.id, err)
		}
		if got != row.resolved {
			t.Errorf("%s: resolved = %q, want %q", row.id, got, row.resolved)
		}
		if !(Provider{BaseURLs: []string{got}}).Routable() {
			t.Errorf("%s: resolved base %q must be Routable()", row.id, got)
		}
	}
}
