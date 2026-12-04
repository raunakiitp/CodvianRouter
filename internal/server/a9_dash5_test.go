// Lane DASH-5 (§A9.5.4 + §A9.6): the final dashboard/docs pass.
//
// §A9.5.4 — the audit-script truth: scripts/audit-fake.sh §4b now fails
// the build when a .view section can never be opened (no go() dispatch
// case and no nav data-view button) or when an element id defined in the
// HTML is referenced by no documented wiring channel (script lookup,
// dynamic/composed script literal, inline on* handler, form-scoped read,
// label/aria/href target, or a wrapper of referenced ids). This file
// pins the same invariants inside the package suite (the audit script is
// bash; not every CI job runs it), so the state cannot silently drift.
//
// §A9.6 — the two fixes this lane made are pinned against the SERVED
// page and the LIVE endpoint:
//   - the Cache page's vector-source-split header meta was a permanent
//     "Loading live data…" (nothing ever wrote to it); it is now filled
//     from the same live GET /api/cache/stats feed as the split values,
//     with an honest fallback when the feed reports no split;
//   - the org/team delete buttons now carry aria-describedby pointing at
//     the delete-rule note (a pure accessibility wiring, no behaviour).
//
// The ids this lane removed (dead markup: nothing referenced them) are
// pinned ABSENT: they existed only as decorative attributes, and their
// return would reintroduce exactly the dead-markup state §4b rejects.
// A future element that genuinely needs an id should take a new,
// purposeful one and reference it.
package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/cache"
	"github.com/raunakiitp/codvian-router/internal/metrics"
)

// a9d5Split returns the served dashboard body and its single inline
// <script> block.
func a9d5Split(t *testing.T) (string, string) {
	t.Helper()
	body := m10_0DashboardBody(t)
	return body, m10_0InlineScript(t, body)
}

// a9d5Markup strips HTML comments so commented-out markup never feeds
// the structural checks.
func a9d5Markup(t *testing.T, html string) string {
	t.Helper()
	return regexp.MustCompile(`(?s)<!--.*?-->`).ReplaceAllString(html, "")
}

var (
	a9d5TagRe     = regexp.MustCompile(`(?s)<(/?)([a-zA-Z][a-zA-Z0-9-]*)((?:"[^"]*"|'[^']*'|[^>"'])*)(/?)>`)
	a9d5IdAttrRe  = regexp.MustCompile(`\bid="([^"]+)"`)
	a9d5OnAttrRe  = regexp.MustCompile(`\son(click|change|input|submit|keydown|load|focus|blur)=`)
	a9d5VoidSet   = regexp.MustCompile(`^(area|base|br|col|embed|hr|img|input|link|meta|param|source|track|wbr|path|circle|line|rect|use|stop|polyline|polygon|ellipse|image)$`)
	a9d5DynPreRe  = regexp.MustCompile(`["']#?([A-Za-z0-9_-]+-)"\s*\+`)
	a9d5ConcatRe  = regexp.MustCompile(`\+\s*"([A-Za-z][A-Za-z0-9_]*)"`)
	a9d5QuotedRe1 = regexp.MustCompile(`"([^"\\\n]{2,120})"`)
	a9d5QuotedRe2 = regexp.MustCompile("'([^'\\\n]{2,120})'")
	a9d5AttrTgtRe = regexp.MustCompile(`(?:(?:^|\s)for|aria-labelledby|aria-describedby|aria-controls)="([^"]+)"`)
	a9d5HrefTgtRe = regexp.MustCompile(`href="#([^"]+)"`)
	a9d5ViewRe    = regexp.MustCompile(`id="view-([A-Za-z0-9_-]+)"`)
	a9d5NavRe     = regexp.MustCompile(`data-view="([A-Za-z0-9_-]+)"`)
	a9d5GoCallRe  = regexp.MustCompile(`go\((["'])([A-Za-z0-9_-]+)\)`)
)

// a9d5IdTags walks the HTML with a small stack parser and returns, per
// element id: the element's own full tag text, its parent id, and its
// direct child ids. Void/self-closing elements never push a frame. This
// is a test-side parser: it only needs to be right for the dashboard's
// own markup, and a broken page fails loudly via the checks below.
func a9d5IdTags(t *testing.T, html string) (map[string]string, map[string]string, map[string][]string) {
	t.Helper()
	idTag := map[string]string{}
	parent := map[string]string{}
	kids := map[string][]string{}
	var stack []string
	var tagStack []string
	for _, m := range a9d5TagRe.FindAllStringSubmatch(html, -1) {
		closing := m[1] == "/"
		tag := strings.ToLower(m[2])
		selfClose := strings.TrimSpace(m[4]) == "/"
		if closing {
			for i := len(tagStack) - 1; i >= 0; i-- {
				if tagStack[i] == tag {
					tagStack = tagStack[:i]
					stack = stack[:i]
					break
				}
			}
			continue
		}
		// nearest id-bearing ancestor (id-less frames are skipped —
		// a card div without an id must not sever the ancestry)
		pid := ""
		for i := len(stack) - 1; i >= 0; i-- {
			if stack[i] != "" {
				pid = stack[i]
				break
			}
		}
		if im := a9d5IdAttrRe.FindStringSubmatch(m[0]); im != nil {
			id := im[1]
			if _, dup := idTag[id]; dup {
				t.Fatalf("duplicate element id %q in the served dashboard HTML", id)
			}
			idTag[id] = m[0]
			parent[id] = pid
			kids[pid] = append(kids[pid], id)
		}
		if !selfClose && !a9d5VoidSet.MatchString(tag) {
			im := a9d5IdAttrRe.FindStringSubmatch(m[0])
			fid := ""
			if im != nil {
				fid = im[1]
			}
			stack = append(stack, fid)
			tagStack = append(tagStack, tag)
		}
	}
	return idTag, parent, kids
}

// a9d5Referenced reports whether id is referenced by the inline script
// through one of the documented channels (literal lookup, quoted
// string, dynamic prefix, or composed prefix+suffix from script string
// literals).
func a9d5Referenced(script string, dynPrefixes, quoted, concatSfx map[string]bool, id string) bool {
	if strings.Contains(script, "#"+id) {
		return true
	}
	for _, q := range []string{`"` + id + `"`, "'" + id + "'", "`" + id + "`"} {
		if strings.Contains(script, q) {
			return true
		}
	}
	for p := range dynPrefixes {
		if strings.HasPrefix(id, p) && len(id) > len(p) {
			return true
		}
	}
	for b := range quoted {
		if strings.HasPrefix(id, b) && len(id) > len(b) && concatSfx[id[len(b):]] {
			return true
		}
	}
	return false
}

// TestDashboardA9Dash5EveryViewOpenable pins §4b(i): every
// <section class="view" id="view-X"> must have an inline-script dispatch
// case (if(view === "X")) — or a literal go("X") call — or a nav button
// with data-view="X". A section with neither can never be shown.
func TestDashboardA9Dash5EveryViewOpenable(t *testing.T) {
	body, script := a9d5Split(t)
	views := a9d5ViewRe.FindAllStringSubmatch(body, -1)
	if len(views) < 30 {
		t.Fatalf("served dashboard exposes only %d view sections; the page or the parser broke", len(views))
	}
	nav := map[string]bool{}
	for _, m := range a9d5NavRe.FindAllStringSubmatch(body, -1) {
		nav[m[1]] = true
	}
	for _, m := range views {
		v := m[1]
		openable := strings.Contains(script, `if(view === "`+v+`")`) || nav[v]
		if !openable {
			for _, gc := range a9d5GoCallRe.FindAllStringSubmatch(script, -1) {
				if gc[2] == v {
					openable = true
					break
				}
			}
		}
		if !openable {
			t.Errorf("view section %q has no go() dispatch case and no nav button targeting it (can never be opened)", v)
		}
	}
}

// TestDashboardA9Dash5NoUnreferencedIds pins §4b(ii): every element id
// in the served HTML is referenced through a documented channel. The
// channels mirror scripts/audit-fake.sh §4b exactly:
//   - the inline script contains "#id", a quoted id, an id composed from
//     a script string prefix + concat suffix (spendCard("costSpendDay")
//   - "Note" -> costSpendDayNote), or an id behind a dynamic prefix
//     ($("#view-" + view) -> view-overview);
//   - the element wires itself with an inline on*= handler;
//   - the element sits inside a <form> whose id the script references
//     (the fields are read by name through the form);
//   - another element targets it via label for=, aria-labelledby=,
//     aria-describedby=, aria-controls=, href="#id" or use href="#id";
//   - it is a wrapper whose descendant ids are referenced (card/chrome
//     ids that only mark static structure).
func TestDashboardA9Dash5NoUnreferencedIds(t *testing.T) {
	body, script := a9d5Split(t)
	htmlPart := a9d5Markup(t, body[:strings.Index(body, "<script>")])
	idTag, parent, kids := a9d5IdTags(t, htmlPart)
	if len(idTag) < 1000 {
		t.Fatalf("id walk found only %d ids; the test parser or the page broke", len(idTag))
	}

	dynPrefixes := map[string]bool{}
	for _, m := range a9d5DynPreRe.FindAllStringSubmatch(script, -1) {
		dynPrefixes[m[1]] = true
	}
	concatSfx := map[string]bool{}
	for _, m := range a9d5ConcatRe.FindAllStringSubmatch(script, -1) {
		concatSfx[m[1]] = true
	}
	quoted := map[string]bool{}
	for _, re := range []*regexp.Regexp{a9d5QuotedRe1, a9d5QuotedRe2} {
		for _, m := range re.FindAllStringSubmatch(script, -1) {
			quoted[m[1]] = true
		}
	}
	attrTargets := map[string]bool{}
	for _, re := range []*regexp.Regexp{a9d5AttrTgtRe, a9d5HrefTgtRe} {
		for _, m := range re.FindAllStringSubmatch(body, -1) {
			for _, id := range strings.Fields(m[1]) {
				attrTargets[id] = true
			}
		}
	}

	// form spans: a control inside a script-referenced <form> is read
	// by name; record "FORMID start end" pairs over the comment-stripped HTML.
	type span struct{ s, e int }
	formSpans := map[string]span{}
	var tagStack []string
	var idStack []string
	var startStack []int
	for _, m := range a9d5TagRe.FindAllStringSubmatchIndex(htmlPart, -1) {
		closing := htmlPart[m[2]:m[3]] == "/"
		tag := strings.ToLower(htmlPart[m[4]:m[5]])
		selfClose := strings.TrimSpace(htmlPart[m[8]:m[9]]) == "/"
		if !closing {
			if selfClose {
				continue
			}
			fid := ""
			if im := a9d5IdAttrRe.FindStringSubmatch(htmlPart[m[0]:m[1]]); im != nil {
				fid = im[1]
			}
			tagStack = append(tagStack, tag)
			idStack = append(idStack, fid)
			startStack = append(startStack, m[1])
			continue
		}
		for i := len(tagStack) - 1; i >= 0; i-- {
			if tagStack[i] == tag {
				if tag == "form" && idStack[i] != "" {
					formSpans[idStack[i]] = span{s: startStack[i], e: m[1]}
				}
				tagStack = append(tagStack[:i], tagStack[i+1:]...)
				idStack = append(idStack[:i], idStack[i+1:]...)
				startStack = append(startStack[:i], startStack[i+1:]...)
				break
			}
		}
	}

	formRead := func(id string) bool {
		for p := parent[id]; p != ""; p = parent[p] {
			if sp, ok := formSpans[p]; ok && sp.e > sp.s {
				return true
			}
		}
		return false
	}

	ref := map[string]bool{}
	for id, tag := range idTag {
		ref[id] = a9d5Referenced(script, dynPrefixes, quoted, concatSfx, id) ||
			a9d5OnAttrRe.MatchString(tag) || formRead(id) || attrTargets[id]
	}
	// wrapper closure: an id counts as referenced when any descendant is
	changed := true
	for changed {
		changed = false
		for id := range idTag {
			if ref[id] {
				continue
			}
			for _, k := range kids[id] {
				if ref[k] {
					ref[id] = true
					changed = true
					break
				}
			}
		}
	}

	var dead []string
	for id := range idTag {
		if !ref[id] {
			dead = append(dead, id)
		}
	}
	sort.Strings(dead)
	for _, id := range dead {
		t.Errorf("element id %q in the served HTML is referenced by no documented wiring channel (dead markup — wire it, target it, or delete the id)", id)
	}
}

// a9d5RemovedDeadIds lists the ids the §A9.5.4/§A9.6 sweep removed
// because nothing referenced them.
var a9d5RemovedDeadIds = []string{
	"cachePageTierNote", "costByKeyNote", "costExplorerNote",
	"donutCompletionPct", "donutPromptPct",
	"donutUnknownPct", "evalScoreRegressionsNote", "fullDocsLink",
	"grPill", "instDot", "m10_11HealthHeapNote", "m10_11HealthRSSNote",
	"m10_11HealthUptimeNote", "m10_11ResilienceModeNote", "memLiveNote",
	"sysHostVal", "usageNote",
}

// TestDashboardA9Dash5RemovedDeadIdsStayAbsent pins the de-id sweep: the
// ids below were removed because nothing referenced them (static
// explanatory notes, chrome wrappers, legend spans). They must stay out
// of the served markup.
func TestDashboardA9Dash5RemovedDeadIdsStayAbsent(t *testing.T) {
	body, _ := a9d5Split(t)
	for _, id := range a9d5RemovedDeadIds {
		if strings.Contains(body, `id="`+id+`"`) {
			t.Errorf("dead-markup id %q is back in the served dashboard; §4b of scripts/audit-fake.sh will fail the tree", id)
		}
	}
}

// TestDashboardA9Dash5CacheEmbeddingMetaLive proves the §A9.6 fix: the
// Cache page's vector-source-split header meta (a permanent "Loading
// live data…" before this lane) is wired to the same live
// GET /api/cache/stats feed as the split values, with the honest
// fallback when the feed reports no semantic_embeddings block.
func TestDashboardA9Dash5CacheEmbeddingMetaLive(t *testing.T) {
	exact := cache.NewExactCache(500)
	semantic := cache.NewLocalSemanticCache()
	mrec := metrics.NewRecorder()
	setup := newKeyBudgetSetup(t)
	for i := range setup.cfg.GatewayKeys {
		if setup.cfg.GatewayKeys[i].ID == setup.id {
			setup.cfg.GatewayKeys[i].Scopes = []string{"chat", "admin"}
		}
	}
	srv := setup.server(t, WithCaches(exact, semantic), WithMetrics(mrec))

	// The live endpoint serves the block the meta renders.
	rec := doReq(t, srv, http.MethodGet, "/api/cache/stats", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/cache/stats status = %d, want 200", rec.Code)
	}
	var out cacheStatsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode cache stats: %v", err)
	}
	if out.SemanticEmbeddings == nil {
		t.Fatalf("GET /api/cache/stats omitted semantic_embeddings; the vector-source split feed is not live")
	}

	// The served page carries the meta element and wires it to the
	// live feed — including the honest fallback for feeds without
	// the block.
	body, script := a9d5Split(t)
	if !strings.Contains(body, `id="cachePageEmbeddingMeta"`) {
		t.Fatal(`served dashboard is missing id="cachePageEmbeddingMeta" — the split header has nothing to render into`)
	}
	for _, want := range []string{
		`$("#cachePageEmbeddingMeta")`,
		`emeta.textContent = fmtNum(se.neural_embeds || 0) + " neural · "`,
		`emeta.textContent = "No vector-source split reported.";`,
		// the failure path is honest too: the placeholder can never
		// spin forever, because the catch handler replaces it
		`if(em) em.textContent = "Vector-source split unavailable — the stats feed did not answer.";`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("dashboard Cache JS missing embedding-meta wiring %q", want)
		}
	}
}

// TestDashboardA9Dash5DeleteRuleNoteDescribed pins the accessibility
// wiring: both org/team delete buttons describe themselves with the
// delete-rule note (aria-describedby), so the note's rule is announced
// with the destructive action. The note element itself must still exist.
func TestDashboardA9Dash5DeleteRuleNoteDescribed(t *testing.T) {
	body, _ := a9d5Split(t)
	if !strings.Contains(body, `id="oeDeleteRuleNote"`) {
		t.Fatal(`served dashboard is missing the delete-rule note (id="oeDeleteRuleNote")`)
	}
	for _, btn := range []string{"oeOrgDeleteBtn", "oeTeamDeleteBtn"} {
		m := regexp.MustCompile(`<button[^>]*id="` + btn + `"[^>]*>`).FindString(body)
		if m == "" {
			t.Fatalf("served dashboard is missing the %s button", btn)
		}
		if !strings.Contains(m, `aria-describedby="oeDeleteRuleNote"`) {
			t.Errorf("button %s does not describe itself with the delete-rule note (aria-describedby missing)", btn)
		}
	}
}
