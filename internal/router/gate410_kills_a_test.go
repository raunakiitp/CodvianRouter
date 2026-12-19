package router

// Gate-410 lane A: boundary-value tests that kill surviving mutants in
// contextfit.go, embeddings.go, nadir.go, qualityloop.go,
// account_fallback.go, autodispatch.go, deadline_budget.go,
// effort_forwarding.go, failover_243.go, failover_policy.go, groups.go,
// hedge.go and qtSd.go. Every case asserts the exact behaviour at the
// boundary the mutant flips (equality points included), so the mutated
// code fails these tests while the real code passes.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/routetrace"
)

// gate410Attempts renders attempts as "provider/model/key" strings for
// exact-order assertions.
func gate410Attempts(atts []Attempt) []string {
	out := make([]string, len(atts))
	for i, a := range atts {
		out[i] = a.ProviderID + "/" + a.Model + "/" + a.KeyID
	}
	return out
}

func gate410WantAttempts(t *testing.T, got []Attempt, want []string) {
	t.Helper()
	gs := gate410Attempts(got)
	if len(gs) != len(want) {
		t.Fatalf("attempts = %v, want %v", gs, want)
	}
	for i := range want {
		if gs[i] != want[i] {
			t.Fatalf("attempts = %v, want %v", gs, want)
		}
	}
}

// ---------------------------------------------------------------------------
// contextfit.go
// ---------------------------------------------------------------------------

// TestGate410AErrContextTooLargeErrorBranches pins the LargestWindow > 0
// boundary in ErrContextTooLarge.Error: a zero (or negative) largest
// window takes the "no configured model reports a context window"
// branch, a positive one names the window. A >= mutant sends the zero
// case down the wrong branch.
func TestGate410AErrContextTooLargeErrorBranches(t *testing.T) {
	zero := (&ErrContextTooLarge{Model: "m", PromptTokens: 10, ReserveTokens: 5, Required: 15, LargestWindow: 0}).Error()
	if !strings.Contains(zero, "no configured model reports a context window") {
		t.Fatalf("LargestWindow=0 error = %q, want the no-window branch", zero)
	}
	if strings.Contains(zero, "largest available context window is 0") {
		t.Fatalf("LargestWindow=0 error = %q, must not claim a 0-token window", zero)
	}
	neg := (&ErrContextTooLarge{Model: "m", PromptTokens: 10, ReserveTokens: 5, Required: 15, LargestWindow: -3}).Error()
	if !strings.Contains(neg, "no configured model reports a context window") {
		t.Fatalf("LargestWindow=-3 error = %q, want the no-window branch", neg)
	}
	one := (&ErrContextTooLarge{Model: "m", PromptTokens: 10, ReserveTokens: 5, Required: 15, LargestWindow: 1}).Error()
	if !strings.Contains(one, "largest available context window is 1 tokens") {
		t.Fatalf("LargestWindow=1 error = %q, want the window named", one)
	}
	big := (&ErrContextTooLarge{Model: "gpt-x", PromptTokens: 9000, ReserveTokens: 100, Required: 9100, LargestWindow: 8192}).Error()
	want := `router: prompt needs ~9100 tokens (9000 prompt tokens, local estimate, + 100 reserved for the response) but the largest available context window is 8192 tokens for model "gpt-x" — shorten the prompt or add a longer-context model; no provider was called`
	if big != want {
		t.Fatalf("error = %q, want %q", big, want)
	}
}

// TestGate410AEvaluateContextFitBoundaries pins evaluateContextFit:
// required == window fits, required == window+1 does not, the largest
// known window is tracked exactly (equal windows included), and an
// unknown window always fits without moving the largest.
func TestGate410AEvaluateContextFitBoundaries(t *testing.T) {
	cfg := testConfig()
	cfg.ContextWindow = windowMap(map[string]int{
		"a\x00m": 100,
		"b\x00m": 100,
		"c\x00m": 50,
		"z\x00m": 0,
	})
	eng := NewEngine(map[string]provider.Client{
		"a": okClient("a"), "b": okClient("b"), "c": okClient("c"), "z": okClient("z"), "u": okClient("u"),
	}, nil, cfg)
	chain := []Attempt{
		{ProviderID: "a", Model: "m"},
		{ProviderID: "b", Model: "m"},
		{ProviderID: "c", Model: "m"},
		{ProviderID: "u", Model: "m"}, // unknown window
	}

	fits, entries, largest := eng.evaluateContextFit(chain, 100)
	if largest != 100 {
		t.Fatalf("largest = %d, want 100", largest)
	}
	gate410WantAttempts(t, fits, []string{"a/m/", "b/m/", "u/m/"})
	wantFits := []bool{true, true, false, true}
	if len(entries) != len(wantFits) {
		t.Fatalf("entries = %+v, want %d entries", entries, len(wantFits))
	}
	for i, wf := range wantFits {
		if entries[i].Fits != wf {
			t.Fatalf("entries[%d].Fits = %v, want %v (entries=%+v)", i, entries[i].Fits, wf, entries)
		}
	}
	if entries[3].Known || entries[3].ContextWindow != 0 {
		t.Fatalf("unknown entry = %+v, want Known=false window=0", entries[3])
	}

	// One token over the largest window: only the unknown attempt fits.
	fits, _, largest = eng.evaluateContextFit(chain, 101)
	if largest != 100 {
		t.Fatalf("largest = %d, want 100", largest)
	}
	gate410WantAttempts(t, fits, []string{"u/m/"})

	// Exactly the small window: c fits too.
	fits, _, _ = eng.evaluateContextFit(chain, 50)
	gate410WantAttempts(t, fits, []string{"a/m/", "b/m/", "c/m/", "u/m/"})

	// A known zero window fits a zero requirement and nothing above it,
	// and never raises the largest above 0.
	fits, entries, largest = eng.evaluateContextFit([]Attempt{{ProviderID: "z", Model: "m"}}, 0)
	if largest != 0 || len(fits) != 1 || !entries[0].Fits || !entries[0].Known {
		t.Fatalf("zero-window required=0: fits=%v entries=%+v largest=%d, want one fit, largest 0", fits, entries, largest)
	}
	fits, entries, largest = eng.evaluateContextFit([]Attempt{{ProviderID: "z", Model: "m"}}, 1)
	if largest != 0 || len(fits) != 0 || entries[0].Fits {
		t.Fatalf("zero-window required=1: fits=%v entries=%+v largest=%d, want no fit, largest 0", fits, entries, largest)
	}

	// Largest tracks the maximum regardless of position, including when
	// a later window merely equals the current largest.
	_, _, largest = eng.evaluateContextFit([]Attempt{
		{ProviderID: "c", Model: "m"}, {ProviderID: "a", Model: "m"}, {ProviderID: "b", Model: "m"},
	}, 10)
	if largest != 100 {
		t.Fatalf("largest = %d, want 100", largest)
	}
}

// TestGate410AApplyContextFitLargestWindow pins applyContextFit's
// fallback largest-window merge: a fallback largest equal to the
// primary's leaves the recorded largest at that value, a smaller one
// never lowers it, a larger one raises it and serves the request.
func TestGate410AApplyContextFitLargestWindow(t *testing.T) {
	req := provider.ChatRequest{Model: "m", Messages: []provider.Message{{Role: RoleUser, Content: "hi"}}, MaxTokens: 10}
	required := promptTokens(t, req) + 10

	build := func(primaryWindow, fallbackWindow int, fallbackConsulted *bool) *Engine {
		cfg := testConfig()
		cfg.ContextWindow = windowMap(map[string]int{
			"small\x00m": primaryWindow,
			"fb\x00m":    fallbackWindow,
		})
		cfg.ContextFallbackChain = func(model string) []Attempt {
			*fallbackConsulted = true
			return []Attempt{{ProviderID: "fb", Model: "m"}}
		}
		return NewEngine(map[string]provider.Client{"small": okClient("s"), "fb": okClient("f")}, nil, cfg)
	}
	chain := []Attempt{{ProviderID: "small", Model: "m"}}

	// Fallback largest EQUALS the primary largest, neither fits: the
	// recorded largest stays exactly that shared value.
	consulted := false
	eng := build(required-1, required-1, &consulted)
	got, err := eng.applyContextFit(&routetrace.RouteTrace{}, chain, req)
	if got != nil {
		t.Fatalf("fits = %v, want nil on no-fit", got)
	}
	var tooLarge *ErrContextTooLarge
	if !errors.As(err, &tooLarge) {
		t.Fatalf("err = %v, want *ErrContextTooLarge", err)
	}
	if tooLarge.LargestWindow != required-1 || tooLarge.Required != required {
		t.Fatalf("tooLarge = %+v, want LargestWindow=%d Required=%d", tooLarge, required-1, required)
	}
	if dec, ok := eng.LastContextFit(); !ok || dec.LargestWindow != required-1 || dec.ChainUsed != "none" {
		t.Fatalf("decision = %+v ok=%v, want largest=%d chain=none", dec, ok, required-1)
	}
	if !consulted {
		t.Fatal("fallback chain was not consulted on primary no-fit")
	}

	// Fallback largest SMALLER than the primary's: the recorded largest
	// stays the primary's, never lowered.
	consulted = false
	eng = build(required-1, required-5, &consulted)
	_, err = eng.applyContextFit(&routetrace.RouteTrace{}, chain, req)
	if !errors.As(err, &tooLarge) || tooLarge.LargestWindow != required-1 {
		t.Fatalf("err = %v tooLarge=%+v, want LargestWindow=%d", err, tooLarge, required-1)
	}

	// Fallback largest exactly the requirement: it fits and serves.
	consulted = false
	eng = build(required-1, required, &consulted)
	got, err = eng.applyContextFit(&routetrace.RouteTrace{}, chain, req)
	if err != nil {
		t.Fatalf("applyContextFit: %v", err)
	}
	gate410WantAttempts(t, got, []string{"fb/m/"})
	if dec, ok := eng.LastContextFit(); !ok || dec.LargestWindow != required || dec.ChainUsed != "context_fallback" {
		t.Fatalf("decision = %+v ok=%v, want largest=%d chain=context_fallback", dec, ok, required)
	}

	// Primary fits exactly: fallback never consulted.
	consulted = false
	eng = build(required, required, &consulted)
	got, err = eng.applyContextFit(&routetrace.RouteTrace{}, chain, req)
	if err != nil {
		t.Fatalf("applyContextFit: %v", err)
	}
	gate410WantAttempts(t, got, []string{"small/m/"})
	if consulted {
		t.Fatal("fallback chain consulted even though the primary chain fits")
	}
	if dec, ok := eng.LastContextFit(); !ok || dec.ChainUsed != "primary" || dec.LargestWindow != required {
		t.Fatalf("decision = %+v ok=%v, want chain=primary largest=%d", dec, ok, required)
	}
}

// TestGate410AApplyContextFitCountFailureCounts pins the counting-
// failure path of applyContextFit: the check is skipped, the full
// chain is returned untouched, and the engine's token-count error
// counter INCREMENTS by exactly one per failed count. A decrement
// mutant drives the counter to a wrapped huge value instead.
func TestGate410AApplyContextFitCountFailureCounts(t *testing.T) {
	eng := NewEngine(map[string]provider.Client{"a": okClient("a")}, nil, testConfig())
	// A tool whose Parameters are not valid JSON makes the local count
	// fail (the tools JSON cannot be marshalled), which is the
	// counting-failure path.
	badTool := provider.ToolDefinition{Type: "function"}
	badTool.Function.Name = "f"
	badTool.Function.Parameters = json.RawMessage("{not-json")
	req := provider.ChatRequest{
		Model:    "m",
		Messages: []provider.Message{{Role: RoleUser, Content: "hi"}},
		Tools:    []provider.ToolDefinition{badTool},
	}
	chain := []Attempt{{ProviderID: "a", Model: "m"}}

	countErrs := func() uint64 {
		eng.tokMu.Lock()
		defer eng.tokMu.Unlock()
		return eng.tokCountErrs
	}
	if got := countErrs(); got != 0 {
		t.Fatalf("tokCountErrs = %d before any count, want 0", got)
	}
	for want := uint64(1); want <= 3; want++ {
		got, err := eng.applyContextFit(&routetrace.RouteTrace{}, chain, req)
		if err != nil {
			t.Fatalf("call %d: applyContextFit err = %v, want nil (counting failure never fails the request)", want, err)
		}
		if len(got) != 1 || &got[0] != &chain[0] {
			t.Fatalf("call %d: returned chain = %v, want the untouched input chain", want, got)
		}
		if n := countErrs(); n != want {
			t.Fatalf("call %d: tokCountErrs = %d, want %d (incremented by one per failed count)", want, n, want)
		}
		if dec, ok := eng.LastContextFit(); !ok || dec.Checked || dec.CheckSkippedReason == "" {
			t.Fatalf("call %d: decision = %+v ok=%v, want Checked=false with a reason", want, dec, ok)
		}
	}
}

// ---------------------------------------------------------------------------
// embeddings.go
// ---------------------------------------------------------------------------

// TestGate410AEmbeddingContextTooLargeErrorBranches pins both the
// boundary (> 0) and the negation of EmbeddingContextTooLarge.Error:
// zero takes the no-window branch, positive names the window.
func TestGate410AEmbeddingContextTooLargeErrorBranches(t *testing.T) {
	zero := (&EmbeddingContextTooLarge{Model: "emb", PromptTokens: 42, Endpoint: provider.EndpointEmbeddings, LargestWindow: 0}).Error()
	if !strings.Contains(zero, "no configured model reports a context window") {
		t.Fatalf("LargestWindow=0 error = %q, want the no-window branch", zero)
	}
	if strings.Contains(zero, "largest known context window is 0") {
		t.Fatalf("LargestWindow=0 error = %q, must not claim a 0-token window", zero)
	}
	neg := (&EmbeddingContextTooLarge{Model: "emb", PromptTokens: 42, Endpoint: provider.EndpointEmbeddings, LargestWindow: -1}).Error()
	if !strings.Contains(neg, "no configured model reports a context window") {
		t.Fatalf("LargestWindow=-1 error = %q, want the no-window branch", neg)
	}
	pos := (&EmbeddingContextTooLarge{Model: "emb", PromptTokens: 42, Endpoint: provider.EndpointEmbeddings, LargestWindow: 41}).Error()
	want := `router: embeddings input needs ~42 tokens for model "emb" but the largest known context window is 41 tokens — shorten the input or add a longer-context model; no provider was called`
	if pos != want {
		t.Fatalf("error = %q, want %q", pos, want)
	}
	one := (&EmbeddingContextTooLarge{Model: "emb", PromptTokens: 2, Endpoint: provider.EndpointRerank, LargestWindow: 1}).Error()
	if !strings.Contains(one, "largest known context window is 1 tokens") {
		t.Fatalf("LargestWindow=1 error = %q, want the window named", one)
	}
}

// TestGate410AFilterEmbeddingFitBoundaries pins filterEmbeddingFit:
// required == window is KEPT (the drop rule is required > window),
// required == window+1 is dropped, unknown windows are kept, and the
// largest/anyKnown bookkeeping is exact.
func TestGate410AFilterEmbeddingFitBoundaries(t *testing.T) {
	cfg := testConfig()
	cfg.ContextWindow = windowMap(map[string]int{
		"a\x00m": 100,
		"b\x00m": 100,
		"c\x00m": 50,
	})
	eng := NewEngine(map[string]provider.Client{
		"a": okClient("a"), "b": okClient("b"), "c": okClient("c"), "u": okClient("u"),
	}, nil, cfg)
	chain := []Attempt{
		{ProviderID: "a", Model: "m"},
		{ProviderID: "b", Model: "m"},
		{ProviderID: "c", Model: "m"},
		{ProviderID: "u", Model: "m"},
	}

	// required == window: a and b stay.
	fits, largest, anyKnown := eng.filterEmbeddingFit(chain, 100)
	if largest != 100 || !anyKnown {
		t.Fatalf("largest=%d anyKnown=%v, want 100/true", largest, anyKnown)
	}
	gate410WantAttempts(t, fits, []string{"a/m/", "b/m/", "u/m/"})

	// required == window+1: a and b drop too.
	fits, largest, anyKnown = eng.filterEmbeddingFit(chain, 101)
	if largest != 100 || !anyKnown {
		t.Fatalf("largest=%d anyKnown=%v, want 100/true", largest, anyKnown)
	}
	gate410WantAttempts(t, fits, []string{"u/m/"})

	// required == the small window: everything stays.
	fits, _, _ = eng.filterEmbeddingFit(chain, 50)
	gate410WantAttempts(t, fits, []string{"a/m/", "b/m/", "c/m/", "u/m/"})

	// required == small window+1: only c drops.
	fits, _, _ = eng.filterEmbeddingFit(chain, 51)
	gate410WantAttempts(t, fits, []string{"a/m/", "b/m/", "u/m/"})

	// No known window anywhere: whole chain kept, largest 0, anyKnown false.
	fits, largest, anyKnown = eng.filterEmbeddingFit([]Attempt{{ProviderID: "u", Model: "m"}}, 999999)
	if largest != 0 || anyKnown {
		t.Fatalf("largest=%d anyKnown=%v, want 0/false", largest, anyKnown)
	}
	gate410WantAttempts(t, fits, []string{"u/m/"})

	// Largest is the max even when it appears twice / last.
	_, largest, _ = eng.filterEmbeddingFit([]Attempt{
		{ProviderID: "c", Model: "m"}, {ProviderID: "b", Model: "m"}, {ProviderID: "a", Model: "m"},
	}, 10)
	if largest != 100 {
		t.Fatalf("largest = %d, want 100", largest)
	}
}

// TestGate410ABookkeepingRequestSkipsEmpty pins bookkeepingRequest:
// empty texts are skipped, non-empty texts become user messages in
// order, and the bookkeeping fields pass through exactly. A negated
// empty-check keeps the empties and drops the real texts.
func TestGate410ABookkeepingRequestSkipsEmpty(t *testing.T) {
	budget := 1.25
	req := bookkeepingRequest("emb", []string{"hello", "", "world", ""}, provider.EndpointEmbeddings, "caller-1", &budget, true)
	if req.Model != "emb" || req.Endpoint != provider.EndpointEmbeddings || req.CallerID != "caller-1" || !req.BudgetStrict {
		t.Fatalf("bookkeeping fields = %+v, want model/endpoint/caller/strict passed through", req)
	}
	if req.BudgetUSD != &budget {
		t.Fatalf("BudgetUSD = %v, want the exact budget pointer passed in", req.BudgetUSD)
	}
	if len(req.Messages) != 2 {
		t.Fatalf("messages = %+v, want exactly the 2 non-empty texts", req.Messages)
	}
	if req.Messages[0].Role != RoleUser || req.Messages[0].Content != "hello" ||
		req.Messages[1].Role != RoleUser || req.Messages[1].Content != "world" {
		t.Fatalf("messages = %+v, want [hello world] as user messages", req.Messages)
	}

	empty := bookkeepingRequest("emb", []string{"", ""}, provider.EndpointRerank, "", nil, false)
	if len(empty.Messages) != 0 {
		t.Fatalf("all-empty messages = %+v, want none", empty.Messages)
	}
	none := bookkeepingRequest("emb", nil, provider.EndpointEmbeddings, "", nil, false)
	if len(none.Messages) != 0 {
		t.Fatalf("nil-text messages = %+v, want none", none.Messages)
	}
	single := bookkeepingRequest("emb", []string{"only"}, provider.EndpointEmbeddings, "", nil, false)
	if len(single.Messages) != 1 || single.Messages[0].Content != "only" {
		t.Fatalf("single messages = %+v, want [only]", single.Messages)
	}
}

// TestGate410ASingleAttemptCooldownGate pins the hard-cooldown skip in
// singleAttempt: in hard mode a cooling target is skipped (never
// called) and the next target serves; in soft-demote mode the same
// cooling target IS called; with no cooldown the target is called.
// Negating the mode comparison flips both the hard and soft outcomes.
func TestGate410ASingleAttemptCooldownGate(t *testing.T) {
	run := func(t *testing.T, mode string, coolFirst bool, chain []Attempt) ([]string, *routetrace.RouteTrace, error) {
		t.Helper()
		cfg := testConfig()
		cfg.CooldownMode = mode
		eng := NewEngine(map[string]provider.Client{"a": okClient("a"), "b": okClient("b")}, nil, cfg)
		if coolFirst {
			eng.setCooldown(ClientKey("a", ""), time.Minute)
		}
		var calls []string
		call := func(ctx context.Context, att Attempt) attemptResult {
			calls = append(calls, att.ProviderID)
			return attemptResult{
				att:    att,
				resp:   &provider.ChatResponse{Content: "ok", Model: att.Model},
				called: true,
			}
		}
		bookReq := bookkeepingRequest("emb-model", []string{"hi"}, provider.EndpointEmbeddings, "", nil, false)
		_, trace, err := eng.singleAttempt(context.Background(), chain, provider.EndpointEmbeddings, bookReq,
			func(provider.Client) bool { return true }, call, true)
		return calls, trace, err
	}
	chainAB := []Attempt{{ProviderID: "a", Model: "emb-model"}, {ProviderID: "b", Model: "emb-model"}}
	chainA := []Attempt{{ProviderID: "a", Model: "emb-model"}}

	// Hard mode, a cooling: a is skipped without a call, b serves.
	calls, trace, err := run(t, CooldownHard, true, chainAB)
	if err != nil {
		t.Fatalf("hard+cooling: err = %v, want nil", err)
	}
	if len(calls) != 1 || calls[0] != "b" {
		t.Fatalf("hard+cooling: calls = %v, want [b] only", calls)
	}
	if len(trace.Attempts) != 2 || trace.Attempts[0].Provider != "a" || trace.Attempts[0].Outcome != "skipped_cooldown" ||
		trace.Attempts[1].Provider != "b" || trace.Attempts[1].Outcome != "success" {
		t.Fatalf("hard+cooling: trace = %+v, want a skipped_cooldown then b success", trace.Attempts)
	}

	// Soft-demote mode, a cooling: a is still called (demoted, not skipped).
	calls, _, err = run(t, CooldownSoftDemote, true, chainA)
	if err != nil {
		t.Fatalf("soft+cooling: err = %v, want nil", err)
	}
	if len(calls) != 1 || calls[0] != "a" {
		t.Fatalf("soft+cooling: calls = %v, want [a]", calls)
	}

	// Hard mode, nothing cooling: a is called at once.
	calls, _, err = run(t, CooldownHard, false, chainA)
	if err != nil {
		t.Fatalf("hard+no-cooling: err = %v, want nil", err)
	}
	if len(calls) != 1 || calls[0] != "a" {
		t.Fatalf("hard+no-cooling: calls = %v, want [a]", calls)
	}

	// Hard mode, the only target cooling: nothing is called and the
	// request fails. The cooldown skip happens before the capability
	// check, so no target was ever seen capable and the error is the
	// no-capable-provider error.
	calls, trace, err = run(t, CooldownHard, true, chainA)
	var noCapable *NoCapableProviderError
	if !errors.As(err, &noCapable) {
		t.Fatalf("hard+only-cooling: err = %v, want *NoCapableProviderError", err)
	}
	if len(calls) != 0 {
		t.Fatalf("hard+only-cooling: calls = %v, want none", calls)
	}
	if len(trace.Attempts) != 1 || trace.Attempts[0].Outcome != "skipped_cooldown" {
		t.Fatalf("hard+only-cooling: trace = %+v, want one skipped_cooldown", trace.Attempts)
	}
}

// ---------------------------------------------------------------------------
// nadir.go
// ---------------------------------------------------------------------------

// TestGate410ANadirTransportSizing pins the shared Nadir transport
// sizing: MaxIdleConnsPerHost is the Little's-Law pool size (20 for
// the default rate/latency), MaxIdleConns is floored at exactly 100,
// and the idle timeout is exactly 90s. The 90*Second arithmetic
// mutant collapses the timeout to 0 and the negated floor check
// leaves MaxIdleConns at 80.
func TestGate410ANadirTransportSizing(t *testing.T) {
	wantSize := provider.PoolSizeForRate(
		provider.DefaultPoolExpectedRPS,
		time.Duration(provider.DefaultPoolExpectedLatencyMs)*time.Millisecond,
		provider.DefaultPoolMinConns,
		provider.DefaultPoolMaxConns,
	)
	if wantSize != 20 {
		t.Fatalf("pool size derivation = %d, want 20 (test premise)", wantSize)
	}
	if nadirHTTPTransport.MaxIdleConnsPerHost != wantSize {
		t.Fatalf("MaxIdleConnsPerHost = %d, want %d", nadirHTTPTransport.MaxIdleConnsPerHost, wantSize)
	}
	// size*4 = 80 is below the 100 floor, so the floor wins exactly.
	if nadirHTTPTransport.MaxIdleConns != 100 {
		t.Fatalf("MaxIdleConns = %d, want exactly 100 (the floor over %d)", nadirHTTPTransport.MaxIdleConns, wantSize*4)
	}
	if nadirHTTPTransport.IdleConnTimeout != 90*time.Second {
		t.Fatalf("IdleConnTimeout = %v, want 90s", nadirHTTPTransport.IdleConnTimeout)
	}
}

// ---------------------------------------------------------------------------
// qualityloop.go
// ---------------------------------------------------------------------------

// TestGate410AQualityRateOfBoundary pins qualityRateOf: a recent rate
// of exactly 0 is a real signal and wins over the cumulative rate;
// only a negative recent rate (not enough samples) falls back.
func TestGate410AQualityRateOfBoundary(t *testing.T) {
	cases := []struct {
		name string
		st   ProviderStats
		want float64
	}{
		{"recent zero wins", ProviderStats{RecentSuccessRate: 0, SuccessRate: 0.7}, 0},
		{"recent negative falls back", ProviderStats{RecentSuccessRate: -1, SuccessRate: 0.7}, 0.7},
		{"recent just below zero falls back", ProviderStats{RecentSuccessRate: -0.001, SuccessRate: 0.3}, 0.3},
		{"recent positive wins", ProviderStats{RecentSuccessRate: 0.5, SuccessRate: 0.7}, 0.5},
		{"recent perfect wins", ProviderStats{RecentSuccessRate: 1, SuccessRate: 0}, 1},
		{"both zero", ProviderStats{RecentSuccessRate: 0, SuccessRate: 0}, 0},
	}
	for _, tc := range cases {
		if got := qualityRateOf(tc.st); got != tc.want {
			t.Fatalf("%s: qualityRateOf(%+v) = %v, want %v", tc.name, tc.st, got, tc.want)
		}
	}
}

// gate410SeedPair records n attempts for one (provider, model) pair,
// the first okCount of them successes.
func gate410SeedPair(eng *Engine, providerID, model string, attempts, okCount int) {
	for i := 0; i < attempts; i++ {
		eng.noteAttemptStats(providerID, model, "", i < okCount, 10)
	}
}

// TestGate410APreferMeasuredQualitySampleBoundary pins the
// qualityMinSamples boundary in preferMeasuredQuality: a candidate
// with exactly 12 attempts and a clearly better measured rate IS
// promoted; 11 attempts is not enough, however good the rate. A
// <= mutant skips the exactly-12 candidate.
func TestGate410APreferMeasuredQualitySampleBoundary(t *testing.T) {
	newEng := func() *Engine {
		return NewEngine(map[string]provider.Client{
			"front": okClient("f"), "cand": okClient("c"), "cand2": okClient("c2"),
		}, nil, testConfig())
	}
	chain := []Attempt{
		{ProviderID: "front", Model: "m"},
		{ProviderID: "cand", Model: "m"},
	}

	// Exactly 12 attempts, all successful: promoted to the front.
	eng := newEng()
	gate410SeedPair(eng, "cand", "m", qualityMinSamples, qualityMinSamples)
	got := eng.preferMeasuredQuality(chain)
	gate410WantAttempts(t, got, []string{"cand/m/", "front/m/"})

	// 11 attempts, all successful: not enough samples, order stands.
	eng = newEng()
	gate410SeedPair(eng, "cand", "m", qualityMinSamples-1, qualityMinSamples-1)
	got = eng.preferMeasuredQuality(chain)
	gate410WantAttempts(t, got, []string{"front/m/", "cand/m/"})

	// 13 attempts, all successful: promoted.
	eng = newEng()
	gate410SeedPair(eng, "cand", "m", qualityMinSamples+1, qualityMinSamples+1)
	got = eng.preferMeasuredQuality(chain)
	gate410WantAttempts(t, got, []string{"cand/m/", "front/m/"})

	// Exactly 12 attempts but a poor rate: no promotion.
	eng = newEng()
	gate410SeedPair(eng, "cand", "m", qualityMinSamples, 1)
	got = eng.preferMeasuredQuality(chain)
	gate410WantAttempts(t, got, []string{"front/m/", "cand/m/"})

	// Front itself is perfect: an equally perfect candidate does not
	// displace it (the gap must be meaningful).
	eng = newEng()
	gate410SeedPair(eng, "front", "m", 20, 20)
	gate410SeedPair(eng, "cand", "m", 20, 20)
	got = eng.preferMeasuredQuality(chain)
	gate410WantAttempts(t, got, []string{"front/m/", "cand/m/"})

	// Two candidates: the best measured rate wins the front and the
	// remaining order is preserved behind it.
	eng = newEng()
	gate410SeedPair(eng, "cand", "m", 12, 6)   // recent rate 0.5
	gate410SeedPair(eng, "cand2", "m", 12, 12) // recent rate 1.0
	chain3 := []Attempt{
		{ProviderID: "front", Model: "m"},
		{ProviderID: "cand", Model: "m"},
		{ProviderID: "cand2", Model: "m"},
	}
	got = eng.preferMeasuredQuality(chain3)
	gate410WantAttempts(t, got, []string{"cand2/m/", "front/m/", "cand/m/"})

	// A one-element chain is returned untouched.
	got = eng.preferMeasuredQuality(chain[:1])
	gate410WantAttempts(t, got, []string{"front/m/"})
}

// ---------------------------------------------------------------------------
// account_fallback.go
// ---------------------------------------------------------------------------

// TestGate410AOrderAccountAttemptsBoundaries pins orderAccountAttempts:
// a chain of length <= 1 is returned as-is (the very same slice), a
// two-account group is reordered by the least-used strategy, groups
// keep their chain slots, single-account groups are untouched, and
// the input chain is never mutated.
func TestGate410AOrderAccountAttemptsBoundaries(t *testing.T) {
	cfg := testConfig()
	cfg.AccountFallbackStrategy = string(AccountFallbackLeastUsed)
	eng := NewEngine(map[string]provider.Client{"p": okClient("p"), "q": okClient("q")}, nil, cfg)

	// Length 1: returned untouched — the same backing array, not a copy.
	one := []Attempt{{ProviderID: "p", Model: "m", KeyID: "k1"}}
	got := eng.orderAccountAttempts(one)
	if len(got) != 1 || &got[0] != &one[0] {
		t.Fatalf("len-1 chain = %v, want the input slice returned as-is", got)
	}
	// Length 0: returned as-is.
	if got := eng.orderAccountAttempts(nil); len(got) != 0 {
		t.Fatalf("empty chain = %v, want empty", got)
	}

	// Two accounts in one group: least-used first.
	for i := 0; i < 5; i++ {
		eng.noteAttemptStats("p", "m", "k1", true, 10)
	}
	eng.noteAttemptStats("p", "m", "k2", true, 10)
	two := []Attempt{
		{ProviderID: "p", Model: "m", KeyID: "k1"},
		{ProviderID: "p", Model: "m", KeyID: "k2"},
	}
	got = eng.orderAccountAttempts(two)
	gate410WantAttempts(t, got, []string{"p/m/k2", "p/m/k1"})
	if two[0].KeyID != "k1" || two[1].KeyID != "k2" {
		t.Fatalf("input chain mutated: %v", two)
	}

	// Equal usage: declared order stands (stable).
	eng2 := NewEngine(map[string]provider.Client{"p": okClient("p")}, nil, cfg)
	eng2.noteAttemptStats("p", "m", "k1", true, 10)
	eng2.noteAttemptStats("p", "m", "k2", true, 10)
	got = eng2.orderAccountAttempts(two)
	gate410WantAttempts(t, got, []string{"p/m/k1", "p/m/k2"})

	// Interleaved groups keep their slots: only the accounts inside
	// each (provider, model) group move.
	eng3 := NewEngine(map[string]provider.Client{"p": okClient("p"), "q": okClient("q")}, nil, cfg)
	for i := 0; i < 3; i++ {
		eng3.noteAttemptStats("p", "m", "k1", true, 10)
	}
	eng3.noteAttemptStats("p", "m", "k2", true, 10)
	mixed := []Attempt{
		{ProviderID: "p", Model: "m", KeyID: "k1"},
		{ProviderID: "q", Model: "m", KeyID: "q1"},
		{ProviderID: "p", Model: "m", KeyID: "k2"},
	}
	got = eng3.orderAccountAttempts(mixed)
	gate410WantAttempts(t, got, []string{"p/m/k2", "q/m/q1", "p/m/k1"})

	// Two single-account groups: nothing moves.
	singles := []Attempt{
		{ProviderID: "p", Model: "m", KeyID: "k1"},
		{ProviderID: "q", Model: "m", KeyID: "q1"},
	}
	got = eng3.orderAccountAttempts(singles)
	gate410WantAttempts(t, got, []string{"p/m/k1", "q/m/q1"})
}

// ---------------------------------------------------------------------------
// autodispatch.go
// ---------------------------------------------------------------------------

// TestGate410AChainForDispatchBoundaries pins chainForDispatch: a
// one-element ordered list with a named model stays on the
// single-model path, the same list with an empty model takes the
// multi-model path, and two or more ordered models always take the
// multi-model path. The >=1 boundary mutant and the model!="" negation
// mutant both reroute the one-element cases.
func TestGate410AChainForDispatchBoundaries(t *testing.T) {
	cfg := testConfig()
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: "p-" + model, Model: model}}
	}
	eng := NewEngine(map[string]provider.Client{}, nil, cfg)

	cases := []struct {
		name    string
		model   string
		ordered []string
		want    []string
	}{
		{"one ordered, named model: single path", "m", []string{"x"}, []string{"p-m/m/"}},
		{"one ordered, empty model: multi path", "", []string{"x"}, []string{"p-x/x/"}},
		{"two ordered, named model: multi path", "m", []string{"x", "y"}, []string{"p-x/x/", "p-y/y/"}},
		{"two ordered, empty model: multi path", "", []string{"x", "y"}, []string{"p-x/x/", "p-y/y/"}},
		{"no ordered, named model: single path", "m", nil, []string{"p-m/m/"}},
		{"empty ordered, named model: single path", "m", []string{}, []string{"p-m/m/"}},
		{"no ordered, empty model: single path", "", nil, []string{"p-//"}},
		{"three ordered: multi path in order", "m", []string{"a", "b", "c"}, []string{"p-a/a/", "p-b/b/", "p-c/c/"}},
	}
	for _, tc := range cases {
		got := eng.chainForDispatch(tc.model, tc.ordered)
		gs := gate410Attempts(got)
		if len(gs) != len(tc.want) {
			t.Fatalf("%s: chain = %v, want %v", tc.name, gs, tc.want)
		}
		for i := range tc.want {
			if gs[i] != tc.want[i] {
				t.Fatalf("%s: chain = %v, want %v", tc.name, gs, tc.want)
			}
		}
	}

	// The preferred/reserve partition rides along on both paths:
	// reserve attempts sink behind preferred ones.
	cfg2 := testConfig()
	cfg2.ChainFor = func(model string) []Attempt {
		return []Attempt{
			{ProviderID: "res", Model: model, Reserve: true},
			{ProviderID: "pref", Model: model},
		}
	}
	eng2 := NewEngine(map[string]provider.Client{}, nil, cfg2)
	gate410WantAttempts(t, eng2.chainForDispatch("m", nil), []string{"pref/m/", "res/m/"})
	gate410WantAttempts(t, eng2.chainForDispatch("", []string{"x"}), []string{"pref/x/", "res/x/"})
}

// ---------------------------------------------------------------------------
// deadline_budget.go
// ---------------------------------------------------------------------------

// TestGate410ADeadlineSubBudgetBoundaries pins deadlineSubBudgetHit:
// a max of exactly 0 disables the sub-budget (no counting, never
// exhausted), a negative max disables it too, and with a positive
// max only readiness-deadline failures count toward exhaustion. A
// <0 boundary mutant counts (and exhausts) at max==0.
func TestGate410ADeadlineSubBudgetBoundaries(t *testing.T) {
	eng := NewEngine(map[string]provider.Client{"a": okClient("a")}, nil, testConfig())
	deadlineErr := fmt.Errorf("upstream: %w", context.DeadlineExceeded)

	// max == 0: disabled — no increment, never hit.
	eng.cfg.DeadlineFailureMax = 0
	failures := 0
	if eng.deadlineSubBudgetHit(deadlineErr, &failures) {
		t.Fatal("max=0: hit = true, want false (sub-budget disabled)")
	}
	if failures != 0 {
		t.Fatalf("max=0: failures = %d, want 0 (disabled budget never counts)", failures)
	}

	// max < 0: disabled too.
	eng.cfg.DeadlineFailureMax = -2
	failures = 0
	if eng.deadlineSubBudgetHit(context.DeadlineExceeded, &failures) || failures != 0 {
		t.Fatalf("max=-2: failures = %d, want 0 and no hit", failures)
	}

	// max == 1: the first deadline failure exhausts it.
	eng.cfg.DeadlineFailureMax = 1
	failures = 0
	if !eng.deadlineSubBudgetHit(context.DeadlineExceeded, &failures) || failures != 1 {
		t.Fatalf("max=1 first hit: failures = %d, want hit with failures=1", failures)
	}

	// max == 2: first counts without exhausting, second exhausts.
	eng.cfg.DeadlineFailureMax = 2
	failures = 0
	if eng.deadlineSubBudgetHit(context.DeadlineExceeded, &failures) || failures != 1 {
		t.Fatalf("max=2 first hit: failures = %d, want no hit with failures=1", failures)
	}
	if !eng.deadlineSubBudgetHit(deadlineErr, &failures) || failures != 2 {
		t.Fatalf("max=2 second hit: failures = %d, want hit with failures=2", failures)
	}

	// Non-deadline failures never count, whatever the max.
	eng.cfg.DeadlineFailureMax = 1
	failures = 0
	if eng.deadlineSubBudgetHit(errors.New("boom"), &failures) || failures != 0 {
		t.Fatalf("non-deadline error: failures = %d, want 0 and no hit", failures)
	}
	if eng.deadlineSubBudgetHit(nil, &failures) || failures != 0 {
		t.Fatalf("nil error: failures = %d, want 0 and no hit", failures)
	}
}

// ---------------------------------------------------------------------------
// effort_forwarding.go
// ---------------------------------------------------------------------------

// TestGate410AWithEffortForwardingBudgetBoundary pins the budget > 0
// boundary in withEffortForwarding: a resolved budget of exactly 0
// leaves a preset ThinkingBudget untouched, a positive budget
// replaces it, and the forwarding label is always stamped.
func TestGate410AWithEffortForwardingBudgetBoundary(t *testing.T) {
	openAI := &fakeClient{wireFormat: provider.WireFormatOpenAI}
	anthropic := &fakeClient{wireFormat: provider.WireFormatAnthropic}
	cohere := &fakeClient{wireFormat: provider.WireFormatCohere}
	att := Attempt{ProviderID: "p", Model: "m"}

	// OpenAI wire resolves budget 0: preset ThinkingBudget survives.
	eng := NewEngine(map[string]provider.Client{"p": openAI}, nil, testConfig())
	req, gotAtt := eng.withEffortForwarding(
		provider.ChatRequest{Model: "m", ReasoningEffort: "high", ThinkingBudget: 777}, att, openAI)
	if req.ThinkingBudget != 777 {
		t.Fatalf("openai budget=0: ThinkingBudget = %d, want preset 777 untouched", req.ThinkingBudget)
	}
	if gotAtt.EffortForwarding != "forwarded:reasoning_effort=high" {
		t.Fatalf("openai label = %q, want forwarded:reasoning_effort=high", gotAtt.EffortForwarding)
	}

	// Anthropic wire with an operator budget of exactly 0: still untouched.
	cfg := testConfig()
	cfg.EffortBudgetFor = func(wire, effort string) (int, bool) { return 0, true }
	eng = NewEngine(map[string]provider.Client{"p": anthropic}, nil, cfg)
	req, gotAtt = eng.withEffortForwarding(
		provider.ChatRequest{Model: "m", ReasoningEffort: "high", ThinkingBudget: 777}, att, anthropic)
	if req.ThinkingBudget != 777 {
		t.Fatalf("anthropic budget=0: ThinkingBudget = %d, want preset 777 untouched", req.ThinkingBudget)
	}
	if gotAtt.EffortForwarding != "forwarded:thinking.budget_tokens=0" {
		t.Fatalf("anthropic label = %q, want forwarded:thinking.budget_tokens=0", gotAtt.EffortForwarding)
	}

	// Positive budget replaces the preset.
	cfg.EffortBudgetFor = func(wire, effort string) (int, bool) { return 500, true }
	eng = NewEngine(map[string]provider.Client{"p": anthropic}, nil, cfg)
	req, gotAtt = eng.withEffortForwarding(
		provider.ChatRequest{Model: "m", ReasoningEffort: "high", ThinkingBudget: 777}, att, anthropic)
	if req.ThinkingBudget != 500 {
		t.Fatalf("anthropic budget=500: ThinkingBudget = %d, want 500", req.ThinkingBudget)
	}
	if gotAtt.EffortForwarding != "forwarded:thinking.budget_tokens=500" {
		t.Fatalf("anthropic label = %q, want forwarded:thinking.budget_tokens=500", gotAtt.EffortForwarding)
	}

	// Negative budget: not applied (only > 0 applies).
	cfg.EffortBudgetFor = func(wire, effort string) (int, bool) { return -5, true }
	eng = NewEngine(map[string]provider.Client{"p": anthropic}, nil, cfg)
	req, _ = eng.withEffortForwarding(
		provider.ChatRequest{Model: "m", ReasoningEffort: "high", ThinkingBudget: 777}, att, anthropic)
	if req.ThinkingBudget != 777 {
		t.Fatalf("anthropic budget=-5: ThinkingBudget = %d, want preset 777 untouched", req.ThinkingBudget)
	}

	// No operator table on Anthropic: label says not forwarded, budget untouched.
	eng = NewEngine(map[string]provider.Client{"p": anthropic}, nil, testConfig())
	req, gotAtt = eng.withEffortForwarding(
		provider.ChatRequest{Model: "m", ReasoningEffort: "low", ThinkingBudget: 777}, att, anthropic)
	if req.ThinkingBudget != 777 || gotAtt.EffortForwarding != "not-forwarded:no-operator-budget-table" {
		t.Fatalf("anthropic no table: budget=%d label=%q, want 777/not-forwarded:no-operator-budget-table", req.ThinkingBudget, gotAtt.EffortForwarding)
	}

	// Cohere has no effort control.
	eng = NewEngine(map[string]provider.Client{"p": cohere}, nil, testConfig())
	req, gotAtt = eng.withEffortForwarding(
		provider.ChatRequest{Model: "m", ReasoningEffort: "high", ThinkingBudget: 777}, att, cohere)
	if req.ThinkingBudget != 777 || gotAtt.EffortForwarding != "not-forwarded:no-effort-control" {
		t.Fatalf("cohere: budget=%d label=%q, want 777/not-forwarded:no-effort-control", req.ThinkingBudget, gotAtt.EffortForwarding)
	}

	// No effort at all: both values returned unchanged, no label.
	req, gotAtt = eng.withEffortForwarding(
		provider.ChatRequest{Model: "m", ThinkingBudget: 777}, att, openAI)
	if req.ThinkingBudget != 777 || gotAtt.EffortForwarding != "" {
		t.Fatalf("no effort: budget=%d label=%q, want 777 and no label", req.ThinkingBudget, gotAtt.EffortForwarding)
	}
}

// ---------------------------------------------------------------------------
// failover_243.go
// ---------------------------------------------------------------------------

// TestGate410APinFirstArithmetic pins pinFirst's slice arithmetic: the
// pinned attempt moves to the front exactly once and every other
// attempt keeps its relative order — the result always has the same
// length and membership as the input. The i-1 mutant duplicates
// attempts and grows the slice.
func TestGate410APinFirstArithmetic(t *testing.T) {
	chain := []Attempt{
		{ProviderID: "a", Model: "m"},
		{ProviderID: "b", Model: "m"},
		{ProviderID: "c", Model: "m"},
		{ProviderID: "d", Model: "m"},
	}
	gate410WantAttempts(t, pinFirst(chain, "c"), []string{"c/m/", "a/m/", "b/m/", "d/m/"})
	gate410WantAttempts(t, pinFirst(chain, "b"), []string{"b/m/", "a/m/", "c/m/", "d/m/"})
	gate410WantAttempts(t, pinFirst(chain, "d"), []string{"d/m/", "a/m/", "b/m/", "c/m/"})
	gate410WantAttempts(t, pinFirst(chain, "a"), []string{"a/m/", "b/m/", "c/m/", "d/m/"})
	gate410WantAttempts(t, pinFirst(chain, "z"), []string{"a/m/", "b/m/", "c/m/", "d/m/"})
	gate410WantAttempts(t, pinFirst(chain, ""), []string{"a/m/", "b/m/", "c/m/", "d/m/"})
	gate410WantAttempts(t, pinFirst(chain[:2], "b"), []string{"b/m/", "a/m/"})
	if got := pinFirst(nil, "a"); len(got) != 0 {
		t.Fatalf("pinFirst(nil) = %v, want empty", got)
	}
	// The input chain is never mutated.
	gate410WantAttempts(t, chain, []string{"a/m/", "b/m/", "c/m/", "d/m/"})
}

// TestGate410ANoteToolReplaysSuppressedBoundaries pins
// noteToolReplaysSuppressed: positive counts accumulate exactly;
// zero and negative counts add nothing.
func TestGate410ANoteToolReplaysSuppressedBoundaries(t *testing.T) {
	eng := NewEngine(map[string]provider.Client{"a": okClient("a")}, nil, testConfig())
	eng.noteToolReplaysSuppressed(3)
	if got := eng.Failover243Stats().ToolReplaysSuppressed; got != 3 {
		t.Fatalf("after +3: ToolReplaysSuppressed = %d, want 3", got)
	}
	eng.noteToolReplaysSuppressed(0)
	if got := eng.Failover243Stats().ToolReplaysSuppressed; got != 3 {
		t.Fatalf("after +0: ToolReplaysSuppressed = %d, want 3", got)
	}
	eng.noteToolReplaysSuppressed(-5)
	if got := eng.Failover243Stats().ToolReplaysSuppressed; got != 3 {
		t.Fatalf("after -5: ToolReplaysSuppressed = %d, want 3", got)
	}
	eng.noteToolReplaysSuppressed(2)
	if got := eng.Failover243Stats().ToolReplaysSuppressed; got != 5 {
		t.Fatalf("after +2: ToolReplaysSuppressed = %d, want 5", got)
	}
	eng.noteToolReplaysSuppressed(1)
	if got := eng.Failover243Stats().ToolReplaysSuppressed; got != 6 {
		t.Fatalf("after +1: ToolReplaysSuppressed = %d, want 6", got)
	}
}

// ---------------------------------------------------------------------------
// failover_policy.go
// ---------------------------------------------------------------------------

// TestGate410AMaxProvidersPerRequestBoundary pins
// maxProvidersPerRequest: a configured 1 means exactly 1 (not the
// default), while 0 and negatives fall back to the default. A <=1
// boundary mutant replaces the configured 1 with the default 3.
func TestGate410AMaxProvidersPerRequestBoundary(t *testing.T) {
	eng := NewEngine(map[string]provider.Client{"a": okClient("a")}, nil, testConfig())
	cases := []struct{ cfg, want int }{
		{1, 1},
		{2, 2},
		{7, 7},
		{0, DefaultMaxProvidersPerRequest},
		{-1, DefaultMaxProvidersPerRequest},
		{-100, DefaultMaxProvidersPerRequest},
	}
	for _, tc := range cases {
		eng.cfg.MaxProvidersPerRequest = tc.cfg
		if got := eng.maxProvidersPerRequest(); got != tc.want {
			t.Fatalf("cfg=%d: maxProvidersPerRequest = %d, want %d", tc.cfg, got, tc.want)
		}
	}
	if DefaultMaxProvidersPerRequest != 3 {
		t.Fatalf("DefaultMaxProvidersPerRequest = %d, want 3 (test premise)", DefaultMaxProvidersPerRequest)
	}
}

// ---------------------------------------------------------------------------
// groups.go
// ---------------------------------------------------------------------------

// TestGate410AParseGroupAliasBoundary pins parseGroupAlias at the
// prefix-length boundary: the bare "group:" (exactly 6 chars) is NOT
// an alias, while "group:x" (7 chars) is a malformed alias. A <6
// boundary mutant treats the bare prefix as an alias.
func TestGate410AParseGroupAliasBoundary(t *testing.T) {
	cases := []struct {
		model                string
		wantGroup, wantModel string
		wantOK               bool
	}{
		{"group:", "", "", false},
		{"group", "", "", false},
		{"grou", "", "", false},
		{"", "", "", false},
		{"group:x", "", "", true},
		{"group:fast/gpt-4o", "fast", "gpt-4o", true},
		{"group:/m", "", "m", true},
		{"group:g/", "g", "", true},
		{"group:a/b/c", "a", "b/c", true},
		{"GROUP:Fast/Model", "Fast", "Model", true},
		{"group: a / b ", "a", "b", true},
		{"groupx/a", "", "", false},
		{"gpt-4o", "", "", false},
	}
	for _, tc := range cases {
		g, m, ok := parseGroupAlias(tc.model)
		if g != tc.wantGroup || m != tc.wantModel || ok != tc.wantOK {
			t.Fatalf("parseGroupAlias(%q) = (%q, %q, %v), want (%q, %q, %v)", tc.model, g, m, ok, tc.wantGroup, tc.wantModel, tc.wantOK)
		}
	}
}

// ---------------------------------------------------------------------------
// hedge.go
// ---------------------------------------------------------------------------

// TestGate410AHedgeAllowedBoundaries pins hedgeAllowed at both
// boundaries: a HedgeDelay of exactly 0 disables hedging (only > 0
// hedges), a body of exactly hedgeMaxBodyBytes may be hedged, and
// one byte more may not.
func TestGate410AHedgeAllowedBoundaries(t *testing.T) {
	eng := NewEngine(map[string]provider.Client{"a": okClient("a")}, nil, testConfig())
	body := func(n int) provider.ChatRequest {
		return provider.ChatRequest{Model: "m", Messages: []provider.Message{{Role: RoleUser, Content: strings.Repeat("x", n)}}}
	}

	eng.cfg.HedgeDelay = 150 * time.Millisecond
	if !eng.hedgeAllowed(body(0)) {
		t.Fatal("delay>0, empty body: hedgeAllowed = false, want true")
	}
	if !eng.hedgeAllowed(body(hedgeMaxBodyBytes)) {
		t.Fatalf("delay>0, body==%d: hedgeAllowed = false, want true (boundary is inclusive)", hedgeMaxBodyBytes)
	}
	if eng.hedgeAllowed(body(hedgeMaxBodyBytes + 1)) {
		t.Fatalf("delay>0, body==%d: hedgeAllowed = true, want false", hedgeMaxBodyBytes+1)
	}
	if !eng.hedgeAllowed(body(hedgeMaxBodyBytes - 1)) {
		t.Fatal("delay>0, body==max-1: hedgeAllowed = false, want true")
	}

	eng.cfg.HedgeDelay = 0
	if eng.hedgeAllowed(body(0)) {
		t.Fatal("delay==0: hedgeAllowed = true, want false (0 disables hedging)")
	}
	if eng.hedgeAllowed(body(hedgeMaxBodyBytes)) {
		t.Fatal("delay==0, body==max: hedgeAllowed = true, want false")
	}

	eng.cfg.HedgeDelay = -time.Millisecond
	if eng.hedgeAllowed(body(0)) {
		t.Fatal("delay<0: hedgeAllowed = true, want false")
	}

	eng.cfg.HedgeDelay = time.Nanosecond
	if !eng.hedgeAllowed(body(hedgeMaxBodyBytes)) {
		t.Fatal("delay=1ns, body==max: hedgeAllowed = false, want true")
	}
}

// ---------------------------------------------------------------------------
// qtSd.go
// ---------------------------------------------------------------------------

// TestGate410AParseQtSdAliasBoundary pins parseQtSdAlias at the
// prefix-length boundary: the bare "qtSd/" (exactly the prefix
// length) is NOT an alias, while one more character makes it a
// malformed alias. A <len boundary mutant treats the bare prefix as
// an alias.
func TestGate410AParseQtSdAliasBoundary(t *testing.T) {
	cases := []struct {
		model                          string
		wantGroup, wantProv, wantModel string
		wantOK                         bool
	}{
		{"qtSd/", "", "", "", false},
		{"qtSd", "", "", "", false},
		{"qtS", "", "", "", false},
		{"", "", "", "", false},
		{"qtSd/g", "", "", "", true},
		{"qtSd/g/p", "g", "", "", true},
		{"qtSd/g/p/m", "g", "p", "m", true},
		{"qtSd/g/p/meta-llama/llama-3", "g", "p", "meta-llama/llama-3", true},
		{"QTSD/g/p/m", "g", "p", "m", true},
		{"qtSd//p/m", "", "p", "m", true},
		{"qtSd/g//m", "g", "", "m", true},
		{"qtSd/g/p/", "g", "p", "", true},
		{"qtSdX/g/p/m", "", "", "", false},
		{"gpt-4o", "", "", "", false},
	}
	for _, tc := range cases {
		g, p, m, ok := parseQtSdAlias(tc.model)
		if g != tc.wantGroup || p != tc.wantProv || m != tc.wantModel || ok != tc.wantOK {
			t.Fatalf("parseQtSdAlias(%q) = (%q, %q, %q, %v), want (%q, %q, %q, %v)",
				tc.model, g, p, m, ok, tc.wantGroup, tc.wantProv, tc.wantModel, tc.wantOK)
		}
	}
}
