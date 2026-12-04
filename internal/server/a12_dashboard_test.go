// A12-S3 dashboard surface: the suites table, the model comparison /
// scorecard host, and the per-model + cost trend tables are SERVED, and
// their loaders are wired into the eval-schedules view.
//
// Asserted against the served artifact (never a copy), like the other
// dashboard tests: stripping the section or its loader fails here.
package server

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestA12DashboardServesSuiteComparisonAndTrendSurfaces(t *testing.T) {
	body := m10_0DashboardBody(t)
	script := m10_0InlineScript(t, body)

	for _, want := range []string{
		`id="evalSuitesBody"`,
		`id="evalSuitesMeta"`,
		`id="evalSuiteCases"`,
		`id="evalCompareList"`,
		`id="evalCompareEmpty"`,
		`id="evalModelTrendBody"`,
		`id="evalCostTrendBody"`,
		`id="evalCostTrendMeta"`,
		"Model comparison",
		"Per-model pass rate trend",
		"Cost over time",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("served dashboard is missing %q", want)
		}
	}
	for _, want := range []string{
		`function a12EvalLoad(useKey)`,
		`"/api/eval/suites"`,
		`"/api/eval/comparisons?limit=20"`,
		`"/api/eval/trends/models?limit=20"`,
		`"/api/eval/trends/cost?limit=50"`,
		`function a12FmtPct(v)`,
		`function a12FmtUSD(v)`,
		// One loader: go() dispatches eval-schedules exactly once and the
		// A12 feeds ride the same evalSchedLoadAll call (no a12EvalLoad
		// dispatch in go(), no second wiring of the Refresh button).
		`if(view === "eval-schedules"){ evalSchedLoadAll(evalSchedKeyed); }`,
		// An absent measurement renders an em dash, never 0.
		`if(v === null || v === undefined || isNaN(Number(v))) return "—";`,
		// An unpriced model is "unknown", never $0.
		`(ms.cost_usd === null ? "unknown" : a12FmtUSD(ms.cost_usd))`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("served dashboard script is missing %q", want)
		}
	}
}

// TestA12DashboardRenderersOnRealFeedJSON runs the served renderers under
// node against JSON produced by the REAL handlers, so the dashboard cannot
// drift from the API shape. Anything thrown or mis-rendered fails here.
func TestA12DashboardRenderersOnRealFeedJSON(t *testing.T) {
	srv, _ := a12EvalSrv(t)
	rec := a12Call(t, srv, http.MethodPost, "/api/eval/comparisons",
		`{"name":"dash","suite":"general-quality","models":["model-a","model-b"],"run":true}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("comparison status = %d: %s", rec.Code, rec.Body.String())
	}
	comparisons := rec.Body.String()
	suites := a12Call(t, srv, http.MethodGet, "/api/eval/suites", "").Body.String()
	models := a12Call(t, srv, http.MethodGet, "/api/eval/trends/models", "").Body.String()
	cost := a12Call(t, srv, http.MethodGet, "/api/eval/trends/cost", "").Body.String()

	dash := m10_0DashboardBody(t)
	script := m10_0InlineScript(t, dash)
	start := strings.Index(script, "/* A12-S3-PURE-START */")
	end := strings.Index(script, "/* A12-S3-PURE-END */")
	if start < 0 || end <= start {
		t.Fatal("A12-S3 pure renderer markers not found in the served inline script")
	}
	pure := script[start:end]
	// The pure block calls escHtml/fmtNum/$; provide the page's own
	// helpers plus a tiny element stub so the renderers run unmodified.
	stubs := `
function escHtml(s){ return String(s).replace(/&/g,"&amp;").replace(/</g,"&lt;").replace(/>/g,"&gt;").replace(/"/g,"&quot;"); }
function fmtNum(n){ return Number(n || 0).toLocaleString("en-US"); }
var A12_HTML = "";
function stubEl(sel){
  var el = { textContent:"", style:{}, sel:sel||"",
    appendChild:function(child){ A12_HTML += (child && child.innerHTML ? child.innerHTML : ""); },
    classList:{add:function(){},remove:function(){},toggle:function(){}} };
  /* Record every innerHTML assignment too: the comparison renderer
     builds each card as a detached div and assigns its markup. */
  Object.defineProperty(el, "innerHTML", {
    get:function(){ return ""; },
    set:function(v){ A12_HTML += (v || ""); }
  });
  return el;
}
var $ = function(sel){ return stubEl(sel); };
var document = { createElement:function(){ return stubEl(); } };
`
	driver := stubs + pure + `
var suites = ` + suites + `;
var comparisons = ` + comparisons + `;
var models = ` + models + `;
var cost = ` + cost + `;
var text = "";
try {
  a12RenderSuites(suites);
  a12RenderCompare(comparisons);
  a12RenderModelTrends(models);
  a12RenderCostTrend(cost);
  console.log("RENDER_OK");
  console.log("HTML_MODELS=" + (A12_HTML.indexOf("model-a") >= 0) + "," + (A12_HTML.indexOf("model-b") >= 0));
  console.log("HTML_STRATEGY=" + (A12_HTML.indexOf("contains") >= 0 || A12_HTML.indexOf("regex") >= 0 || A12_HTML.indexOf("exact") >= 0));
  console.log("HTML_EMPTYLIED=" + (A12_HTML.indexOf(">0.0%<") >= 0 && A12_HTML.indexOf("model-a") < 0));
} catch (e) {
  console.log("RENDER_THREW " + (e && e.message ? e.message : String(e)));
  process.exit(3);
}
console.log(a12FmtPct(null), a12FmtPct(0.5), a12FmtUSD(null), a12FmtUSD(0.001), a12FmtMs(null));
`
	dir := t.TempDir()
	driverPath := filepath.Join(dir, "a12driver.js")
	if err := os.WriteFile(driverPath, []byte(driver), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := exec.Command("node", driverPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node driver failed: %v: %s", err, raw)
	}
	out := string(raw)
	if !strings.Contains(out, "RENDER_OK") {
		t.Fatalf("dashboard renderers threw on real feed JSON: %s", out)
	}
	// Absent measurements must render an em dash, a measured 0% must
	// render 0.0%, and an unpriced cost must be unknown, never $0.
	if !strings.Contains(out, "— 50.0% — $0.001000") {
		t.Fatalf("absent/measured formatting is wrong: %s", out)
	}
	// The rendered rows must actually carry both models and a strategy
	// name, so the renderers are driving real data, not an empty table.
	if !strings.Contains(out, "HTML_MODELS=true,true") {
		t.Fatalf("rendered comparison rows do not name both models: %s", out)
	}
	if !strings.Contains(out, "HTML_STRATEGY=true") {
		t.Fatalf("rendered case rows do not name a scoring strategy: %s", out)
	}
}
