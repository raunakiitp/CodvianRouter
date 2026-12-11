// G45 dashboard surface: the per-provider comparison view is SERVED — its
// nav entry, section, suite + run selectors, the endpoint it reads, and the
// honest empty state — and its loader is dispatched from go().
//
// Asserted against the served artifact (never a copy), like the other
// dashboard tests: stripping the section or the loader fails here.
package server

import (
	"strings"
	"testing"
)

func TestG45DashboardServesProviderComparisonView(t *testing.T) {
	body := m10_0DashboardBody(t)
	script := m10_0InlineScript(t, body)

	for _, want := range []string{
		`data-view="eval-compare"`,
		`id="view-eval-compare"`,
		"<h1>Per-provider comparison</h1>",
		`id="evalCompareSuite"`,
		`id="evalCompareRun"`,
		`id="evalCompareBody"`,
		`id="evalCompareProvMeta"`,
		`id="evalCompareProvEmpty"`,
		`id="evalCompareModelBody"`,
		// The honest empty state, verbatim.
		"no multi-engine run recorded yet",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("served dashboard is missing %q", want)
		}
	}
	for _, want := range []string{
		`function evalCompareLoad(useKey)`,
		`function evalCompareRender(pc)`,
		`"/api/eval/compare/providers"`,
		// The view opens through the one go() dispatch, like every view.
		`if(view === "eval-compare"){ evalCompareLoad(false); }`,
		// An absent measurement renders an em dash, never 0.
		`if(v === null || v === undefined || isNaN(Number(v))) return "—";`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("served dashboard script is missing %q", want)
		}
	}
	// The suite + run selectors must both feed the request.
	if !strings.Contains(script, `"suite=" + encodeURIComponent(suite)`) || !strings.Contains(script, `"run=" + encodeURIComponent(run)`) {
		t.Error("the comparison loader does not send both the suite and run selectors")
	}
}
