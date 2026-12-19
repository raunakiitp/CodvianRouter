package router

// Boundary-exact tests for the router's pure decision helpers:
// lockout ladder, relay thresholds and selection, judge-reply
// parsers, config defaults, and the latency/recent-rate
// statistics. Each assertion pins a documented edge value.

import (
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

func TestLockoutDefaultsAndLadder(t *testing.T) {
	m := NewModelLockout(LockoutConfig{Enabled: true})
	if m.cfg.BaseCooldown != DefaultModelLockoutBase || m.cfg.MaxCooldown != DefaultModelLockoutMax || m.cfg.MaxSteps != DefaultModelLockoutSteps {
		t.Fatalf("defaults = %v/%v/%v, want %v/%v/%v", m.cfg.BaseCooldown, m.cfg.MaxCooldown, m.cfg.MaxSteps, DefaultModelLockoutBase, DefaultModelLockoutMax, DefaultModelLockoutSteps)
	}
	for _, c := range DefaultModelLockoutCodes {
		if !m.codes[c] {
			t.Fatalf("default code %d missing", c)
		}
	}
	if m.codes[500] {
		t.Fatal("500 must not be a lockout code")
	}
	for _, c := range DefaultQuotaFamilyLockoutCodes {
		if !m.famCodes[c] {
			t.Fatalf("family code %d missing", c)
		}
	}
	// Max below base is raised to base.
	m2 := NewModelLockout(LockoutConfig{Enabled: true, BaseCooldown: 10 * time.Minute, MaxCooldown: time.Minute})
	if m2.cfg.MaxCooldown != 10*time.Minute {
		t.Fatalf("MaxCooldown below base = %v, want raised to base 10m", m2.cfg.MaxCooldown)
	}
	// Explicit codes replace the default list.
	m3 := NewModelLockout(LockoutConfig{Enabled: true, ErrorCodes: []int{418}})
	if !m3.codes[418] || m3.codes[403] {
		t.Fatal("explicit ErrorCodes must replace defaults")
	}
	// Ladder: base * 2^(n-1), capped by steps and by MaxCooldown.
	ladder := NewModelLockout(LockoutConfig{Enabled: true, BaseCooldown: time.Second, MaxCooldown: 100 * time.Second, MaxSteps: 4})
	cases := []struct {
		n    int
		want time.Duration
	}{
		{0, time.Second},
		{1, time.Second},
		{2, 2 * time.Second},
		{3, 4 * time.Second},
		{4, 8 * time.Second},
		{5, 8 * time.Second},  // steps capped at MaxSteps
		{50, 8 * time.Second}, // still capped
	}
	for _, tc := range cases {
		if got := ladder.cooldownFor(tc.n); got != tc.want {
			t.Fatalf("cooldownFor(%d) = %v, want %v", tc.n, got, tc.want)
		}
	}
	// MaxCooldown caps before the step cap when tighter.
	tight := NewModelLockout(LockoutConfig{Enabled: true, BaseCooldown: 60 * time.Second, MaxCooldown: 100 * time.Second, MaxSteps: 10})
	if got := tight.cooldownFor(3); got != 100*time.Second {
		t.Fatalf("cooldownFor capped by max = %v, want 100s", got)
	}
	if got := tight.cooldownFor(2); got != 100*time.Second {
		t.Fatalf("cooldownFor(2) 120s over max = %v, want 100s", got)
	}
}

func TestFamilyOfAndAllDigits(t *testing.T) {
	cases := map[string]string{
		"gpt-x":                 "gpt-x",
		"gpt-x-latest":          "gpt-x",
		"gpt-x-preview":         "gpt-x",
		"gpt-x-beta":            "gpt-x",
		"gpt-x-rc":              "gpt-x",
		"gpt-x-exp":             "gpt-x",
		"gpt-x-20241120":        "gpt-x",
		"gpt-x-2024-11-20":      "gpt-x",
		"gpt-x-20241120-latest": "gpt-x",
		"model-1234567":         "model-1234567", // 7 digits: not a date stamp
		"model-2024-11-2x":      "model-2024-11-2x",
		"-latest":               "-latest", // bare suffix is its own family
		"a-20241120":            "a",
	}
	for in, want := range cases {
		if got := FamilyOf(in); got != want {
			t.Fatalf("FamilyOf(%q) = %q, want %q", in, got, want)
		}
	}
	if allDigits("") || allDigits("12a") || allDigits("a12") {
		t.Fatal("allDigits must reject empty and non-digit input")
	}
	if !allDigits("0123456789") {
		t.Fatal("allDigits must accept a digit run")
	}
}

func TestRelayThresholdResolution(t *testing.T) {
	r := &relayState{}
	if got := r.handoffThresholdValue(); got != defaultRelayHandoffThreshold {
		t.Fatalf("handoff default = %v, want %v", got, defaultRelayHandoffThreshold)
	}
	if got := r.exhaustionThresholdValue(); got != defaultRelayExhaustionThreshold {
		t.Fatalf("exhaustion default = %v, want %v", got, defaultRelayExhaustionThreshold)
	}
	if got := r.maxMessagesValue(); got != defaultRelayMaxMessages {
		t.Fatalf("maxMessages default = %v, want %v", got, defaultRelayMaxMessages)
	}
	if got := r.ttlValue(); got != defaultRelayTTL {
		t.Fatalf("ttl default = %v, want %v", got, defaultRelayTTL)
	}
	// Boundary values are not usable fractions: 0, 1, negative,
	// and above-1 all fall back.
	for _, v := range []float64{0, 1, -0.5, 1.5} {
		r.handoffThreshold = v
		if got := r.handoffThresholdValue(); got != defaultRelayHandoffThreshold {
			t.Fatalf("handoffThreshold %v = %v, want default", v, got)
		}
	}
	r.handoffThreshold = 0.5
	if got := r.handoffThresholdValue(); got != 0.5 {
		t.Fatalf("handoffThreshold 0.5 = %v, want 0.5", got)
	}
	// Exhaustion must be a fraction strictly above the trigger:
	// equal to the trigger falls back, 1 is usable, 0 is not.
	r.exhaustionThreshold = 0.5
	if got := r.exhaustionThresholdValue(); got != defaultRelayExhaustionThreshold {
		t.Fatalf("exhaustion == trigger = %v, want default", got)
	}
	r.exhaustionThreshold = 0.75
	if got := r.exhaustionThresholdValue(); got != 0.75 {
		t.Fatalf("exhaustion 0.75 = %v, want 0.75", got)
	}
	r.exhaustionThreshold = 1
	if got := r.exhaustionThresholdValue(); got != 1 {
		t.Fatalf("exhaustion 1 = %v, want 1", got)
	}
	r.exhaustionThreshold = 0
	if got := r.exhaustionThresholdValue(); got != defaultRelayExhaustionThreshold {
		t.Fatalf("exhaustion 0 = %v, want default", got)
	}
	r.maxMessages = 7
	if got := r.maxMessagesValue(); got != 7 {
		t.Fatalf("maxMessages 7 = %v, want 7", got)
	}
	r.maxMessages = -3
	if got := r.maxMessagesValue(); got != defaultRelayMaxMessages {
		t.Fatalf("maxMessages -3 = %v, want default", got)
	}
	r.ttl = time.Hour
	if got := r.ttlValue(); got != time.Hour {
		t.Fatalf("ttl 1h = %v, want 1h", got)
	}
}

func TestRelayEstimateAndFormat(t *testing.T) {
	if got := relayEstimateTokens(""); got != 0 {
		t.Fatalf("estimate empty = %d, want 0", got)
	}
	if got := relayEstimateTokens("abc"); got != 0 {
		t.Fatalf("estimate 3 chars = %d, want 0", got)
	}
	if got := relayEstimateTokens("abcd"); got != 1 {
		t.Fatalf("estimate 4 chars = %d, want 1", got)
	}
	if got := relayEstimateTokens(strings.Repeat("x", 41)); got != 10 {
		t.Fatalf("estimate 41 chars = %d, want 10", got)
	}
	msgs := []RelayMessage{
		{Role: "user", Content: "  hello  "},
		{Role: "assistant", Content: "   "},
		{Role: "", Content: "world"},
	}
	got := formatRelayMessagesForEstimate(msgs)
	want := "[1] USER:\nhello\n\n[3] UNKNOWN:\nworld\n\n"
	if got != want {
		t.Fatalf("format = %q, want %q", got, want)
	}
}

func TestSelectRelayMessagesSelection(t *testing.T) {
	if got := selectRelayMessages(nil, 5); got != nil {
		t.Fatalf("select nil = %v, want nil", got)
	}
	msgs := []RelayMessage{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "u1"},
		{Role: "assistant", Content: "a1"},
		{Role: "user", Content: "u2"},
		{Role: "assistant", Content: "a2"},
	}
	// Cap 2: system pinned, last 2 non-system kept.
	got := selectRelayMessages(msgs, 2)
	if len(got) != 3 || got[0].Content != "sys" || got[1].Content != "u2" || got[2].Content != "a2" {
		t.Fatalf("select cap2 = %v, want [sys u2 a2]", got)
	}
	// Cap above the count keeps everything, system first.
	got = selectRelayMessages(msgs, 30)
	if len(got) != 5 || got[0].Content != "sys" || got[4].Content != "a2" {
		t.Fatalf("select cap30 = %v, want all 5 system-first", got)
	}
	// Non-positive cap means the default cap.
	got = selectRelayMessages(msgs, 0)
	if len(got) != 5 {
		t.Fatalf("select cap0 = %v, want default-cap selection of 5", got)
	}
	// Over-budget history trims oldest non-system first, keeping
	// the system pin and the newest message.
	big := strings.Repeat("x", 4000) // ~1000 tokens each formatted
	many := []RelayMessage{{Role: "system", Content: "sys"}}
	for i := 0; i < 12; i++ {
		many = append(many, RelayMessage{Role: "user", Content: big})
	}
	got = selectRelayMessages(many, 30)
	if len(got) == 0 || got[0].Content != "sys" {
		t.Fatalf("select over-budget lost the system pin: %v", got)
	}
	if est := relayEstimateTokens(formatRelayMessagesForEstimate(got)); est > maxRelayHistoryTokens {
		t.Fatalf("select over-budget estimate = %d, want <= %d", est, maxRelayHistoryTokens)
	}
	// No system message and still over budget after trimming to
	// one: the newest message alone survives.
	noSys := []RelayMessage{
		{Role: "user", Content: strings.Repeat("y", 40000)},
		{Role: "user", Content: "newest"},
	}
	got = selectRelayMessages(noSys, 30)
	if len(got) != 1 || got[0].Content != "newest" {
		t.Fatalf("select no-system over-budget = %v, want [newest]", got)
	}
}

func TestParseJudgeWinnerBoundaries(t *testing.T) {
	if got, err := parseJudgeWinner("WINNER: 1", 3); err != nil || got != 0 {
		t.Fatalf("winner 1 = %d,%v, want 0,nil", got, err)
	}
	if got, err := parseJudgeWinner("reasoning\nwinner: 3", 3); err != nil || got != 2 {
		t.Fatalf("winner 3 = %d,%v, want 2,nil", got, err)
	}
	if got, err := parseJudgeWinner("WINNER: 2.", 3); err != nil || got != 1 {
		t.Fatalf("winner 2. = %d,%v, want 1,nil", got, err)
	}
	if _, err := parseJudgeWinner("WINNER: 0", 3); err == nil {
		t.Fatal("winner 0 must error")
	}
	if _, err := parseJudgeWinner("WINNER: 4", 3); err == nil {
		t.Fatal("winner 4 of 3 must error")
	}
	if _, err := parseJudgeWinner("no verdict here", 3); err == nil {
		t.Fatal("missing winner must error")
	}
	if _, err := parseJudgeWinner("WINNER: x\nWINNER: 2", 3); err != nil {
		t.Fatalf("unparseable first winner line must be skipped: %v", err)
	}
}

func TestParseJevJudgeBoundaries(t *testing.T) {
	cands := []PanelResult{
		{Attempt: Attempt{ProviderID: "p", Model: "a"}},
		{Attempt: Attempt{ProviderID: "p", Model: "b"}},
	}
	ans, err := parseJevJudge("WINNER: 2\nCONFIDENCE: 0.75\nPROBS: 0.25 0.75", cands)
	if err != nil {
		t.Fatalf("parseJevJudge: %v", err)
	}
	if ans.Choice != "p/b" || ans.Confidence != 0.75 || ans.Probabilities["p/a"] != 0.25 || ans.Probabilities["p/b"] != 0.75 {
		t.Fatalf("answer = %+v, want choice p/b conf 0.75 probs .25/.75", ans)
	}
	// Confidence exactly 0 and exactly 1 are in range.
	if _, err := parseJevJudge("WINNER: 1\nCONFIDENCE: 0\nPROBS: 1 0", cands); err != nil {
		t.Fatalf("confidence 0 must parse: %v", err)
	}
	if _, err := parseJevJudge("WINNER: 1\nCONFIDENCE: 1\nPROBS: 1 0", cands); err != nil {
		t.Fatalf("confidence 1 must parse: %v", err)
	}
	bad := []string{
		"WINNER: 0\nCONFIDENCE: 0.5\nPROBS: 0.5 0.5",
		"WINNER: 3\nCONFIDENCE: 0.5\nPROBS: 0.5 0.5",
		"WINNER: 1\nCONFIDENCE: 1.5\nPROBS: 0.5 0.5",
		"WINNER: 1\nCONFIDENCE: 0.5\nPROBS: 0.5",
		"WINNER: 1\nCONFIDENCE: 0.5\nPROBS: 0 0",
		"WINNER: 1\nCONFIDENCE: 0.5\nPROBS: 0.5 1.5",
		"CONFIDENCE: 0.5\nPROBS: 0.5 0.5",
		"WINNER: 1\nPROBS: 0.5 0.5",
		"WINNER: 1\nCONFIDENCE: 0.5",
	}
	for _, reply := range bad {
		if _, err := parseJevJudge(reply, cands); err == nil {
			t.Fatalf("reply %q must error", reply)
		}
	}
	if _, err := parseJevJudge("WINNER: 1\nCONFIDENCE: 0.5\nPROBS: 0.5 0.5", nil); err == nil {
		t.Fatal("no candidates must error")
	}
}

func TestComboPromptTextAndEstimate(t *testing.T) {
	req := provider.ChatRequest{Messages: []provider.Message{
		{Role: "system", Content: "sys"},
		{Role: RoleUser, Content: "first"},
		{Role: "assistant", Content: "reply"},
		{Role: RoleUser, Content: "last"},
	}}
	if got := comboPromptText(req); got != "last" {
		t.Fatalf("comboPromptText = %q, want last user message", got)
	}
	onlyFirst := provider.ChatRequest{Messages: []provider.Message{
		{Role: RoleUser, Content: "only"},
		{Role: "assistant", Content: "reply"},
	}}
	if got := comboPromptText(onlyFirst); got != "only" {
		t.Fatalf("comboPromptText user at index 0 = %q, want only", got)
	}
	noUser := provider.ChatRequest{Messages: []provider.Message{
		{Role: "system", Content: "sys"},
		{Role: "assistant", Content: "  "},
		{Role: "assistant", Content: "reply"},
	}}
	if got := comboPromptText(noUser); got != "sys\nreply" {
		t.Fatalf("comboPromptText fallback = %q, want joined non-blank", got)
	}
	if got := comboPromptText(provider.ChatRequest{}); got != "" {
		t.Fatalf("comboPromptText empty = %q, want empty", got)
	}
	if got := pipelineTokenEstimate("abcd"); got != 1 {
		t.Fatalf("pipelineTokenEstimate = %d, want 1", got)
	}
	if got := pipelineTokenEstimate("abc"); got != 0 {
		t.Fatalf("pipelineTokenEstimate 3 chars = %d, want 0", got)
	}
}

func TestConfigWithDefaultsBoundaries(t *testing.T) {
	c := Config{}.withDefaults()
	if c.MaxAttempts != 5 || c.MaxProvidersPerRequest != DefaultMaxProvidersPerRequest ||
		c.DeadlineFailureMax != DefaultDeadlineFailureMax || c.HedgeDelay != 150*time.Millisecond ||
		c.BackoffBase != 200*time.Millisecond || c.BackoffMax != 5*time.Second || c.RetryAfterCap != 30*time.Second {
		t.Fatalf("zero config defaults wrong: %+v", c)
	}
	if got := (Config{MaxAttempts: 200}).withDefaults().MaxAttempts; got != 200 {
		t.Fatalf("MaxAttempts 200 = %d, want 200 (at cap, not clamped down)", got)
	}
	if got := (Config{MaxAttempts: 201}).withDefaults().MaxAttempts; got != 200 {
		t.Fatalf("MaxAttempts 201 = %d, want clamped 200", got)
	}
	if got := (Config{MaxAttempts: 1}).withDefaults().MaxAttempts; got != 1 {
		t.Fatalf("MaxAttempts 1 = %d, want 1", got)
	}
	if got := (Config{MaxAttempts: -2}).withDefaults().MaxAttempts; got != 5 {
		t.Fatalf("MaxAttempts -2 = %d, want default 5", got)
	}
	// Explicit values survive, including a negative HedgeDelay
	// (hedge disabled outright).
	c = Config{MaxProvidersPerRequest: 7, DeadlineFailureMax: 9, HedgeDelay: -time.Second, BackoffBase: time.Second, BackoffMax: time.Minute, RetryAfterCap: time.Minute}.withDefaults()
	if c.MaxProvidersPerRequest != 7 || c.DeadlineFailureMax != 9 || c.HedgeDelay != -time.Second ||
		c.BackoffBase != time.Second || c.BackoffMax != time.Minute || c.RetryAfterCap != time.Minute {
		t.Fatalf("explicit config overwritten: %+v", c)
	}
}

func TestLatencyBucketAndP95(t *testing.T) {
	buckets := []struct {
		ms   int64
		want int
	}{
		{0, 0}, {500, 500}, {1000, 1000}, {1001, 1001}, {1010, 1001},
		{1020, 1002}, {10000, 1900}, {10001, 1900}, {99999, 1900},
	}
	for _, tc := range buckets {
		if got := latencyBucket(tc.ms); got != tc.want {
			t.Fatalf("latencyBucket(%d) = %d, want %d", tc.ms, got, tc.want)
		}
	}
	st := &providerStats{}
	if got := st.p95LatencyMs(); got != -1 {
		t.Fatalf("p95 no samples = %v, want -1", got)
	}
	// 19 samples: still insufficient.
	st.latencyHist[100] = 19
	if got := st.p95LatencyMs(); got != -1 {
		t.Fatalf("p95 19 samples = %v, want -1", got)
	}
	// 20 samples all at 100ms: target 19 -> bucket 100.
	st.latencyHist[100] = 20
	if got := st.p95LatencyMs(); got != 100 {
		t.Fatalf("p95 = %v, want 100", got)
	}
	// Wide-bucket range: 20 samples at bucket 1500 -> 1010+499*10.
	st2 := &providerStats{}
	st2.latencyHist[1500] = 20
	if got := st2.p95LatencyMs(); got != 6000 {
		t.Fatalf("p95 wide bucket = %v, want 6000", got)
	}
	// Cumulative boundary: 19 at 100ms + 1 at 200ms -> target 19
	// reached exactly at bucket 100.
	st3 := &providerStats{}
	st3.latencyHist[100] = 19
	st3.latencyHist[200] = 1
	if got := st3.p95LatencyMs(); got != 100 {
		t.Fatalf("p95 boundary = %v, want 100", got)
	}
	// 18 at 100 + 2 at 200 -> target 19 reached at bucket 200.
	st4 := &providerStats{}
	st4.latencyHist[100] = 18
	st4.latencyHist[200] = 2
	if got := st4.p95LatencyMs(); got != 200 {
		t.Fatalf("p95 past boundary = %v, want 200", got)
	}
}

func TestRecentSuccessRateOfBoundaries(t *testing.T) {
	mk := func(outcomes ...bool) *providerStats {
		st := &providerStats{}
		for i, ok := range outcomes {
			st.recent[i] = ok
		}
		st.recentLen = len(outcomes)
		return st
	}
	stats := map[string]*providerStats{
		"prov|m1":  mk(true, true, false, true),
		"prov|m2":  mk(false, false),
		"other|m1": mk(true, true, true, true),
		"prov":     mk(true, true, true, true), // no model suffix: not a pair key
	}
	// prov: 4+2 samples, 3 ok -> 0.5. Below-minimum providers
	// and unknown providers report -1.
	if got := recentSuccessRateOf(stats, "prov"); got != 0.5 {
		t.Fatalf("recentSuccessRateOf(prov) = %v, want 0.5", got)
	}
	if got := recentSuccessRateOf(stats, "other"); got != 1 {
		t.Fatalf("recentSuccessRateOf(other) = %v, want 1", got)
	}
	if got := recentSuccessRateOf(stats, "missing"); got != -1 {
		t.Fatalf("recentSuccessRateOf(missing) = %v, want -1", got)
	}
	few := map[string]*providerStats{"p|m": mk(true, false, true)}
	if got := recentSuccessRateOf(few, "p"); got != -1 {
		t.Fatalf("below min samples = %v, want -1", got)
	}
	exact := map[string]*providerStats{"p|m": mk(true, false, true, false)}
	if got := recentSuccessRateOf(exact, "p"); got != 0.5 {
		t.Fatalf("at min samples = %v, want 0.5", got)
	}
}
