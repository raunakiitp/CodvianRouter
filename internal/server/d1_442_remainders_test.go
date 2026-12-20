// Lane D1 (#442) remainder guards: management-token spend cap
// (fail-closed create, pre-existing-token backfill, shipped budget
// pin), key-pool gate call-site pins, and the README count pin.
// Each test fails if the production wiring it names is removed.
package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// TestD1ManagementTokenCreateWritesDefaultBudget pins the shipped
// budget write: a token created through the API carries the default
// $10/5h fail-closed budget row under "mt:<id>". Removing the budget
// write from the create handler fails this test.
func TestD1ManagementTokenCreateWritesDefaultBudget(t *testing.T) {
	s := newMTSetup(t)
	srv := s.server(t)
	rec := mtCall(t, srv, http.MethodPost, "/admin/management-tokens",
		`{"name":"capped","scopes":["admin"]}`, s.raw)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	mtDecode(t, rec, &created)
	b, err := s.led.GetKeyBudget(context.Background(), "mt:"+created.ID)
	if err != nil {
		t.Fatalf("GetKeyBudget(mt:%s): %v (default budget row missing)", created.ID, err)
	}
	if b.LimitUSD != defaultMTBudgetUSD {
		t.Errorf("budget limit = %v, want %v", b.LimitUSD, defaultMTBudgetUSD)
	}
	if b.UnpricedPolicy != ledger.UnpricedFailClosed {
		t.Errorf("budget unpriced policy = %q, want %q", b.UnpricedPolicy, ledger.UnpricedFailClosed)
	}
}

// TestD1ManagementTokenCreateFailsClosedWithoutBudgetStore proves a
// budget-write failure refuses the token instead of issuing it
// uncapped: with the key_budgets table gone, creation answers 500
// and no token row exists afterwards.
func TestD1ManagementTokenCreateFailsClosedWithoutBudgetStore(t *testing.T) {
	s := newMTSetup(t)
	srv := s.server(t)
	raw, err := sql.Open("sqlite", s.led.Path())
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := raw.Exec(`DROP TABLE key_budgets`); err != nil {
		t.Fatalf("drop key_budgets: %v", err)
	}
	_ = raw.Close()
	s.led.InvalidateBudgetRowCache()

	rec := mtCall(t, srv, http.MethodPost, "/admin/management-tokens",
		`{"name":"must-not-issue","scopes":["admin"]}`, s.raw)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("create with broken budget store: status = %d, want 500 (fail closed): %s", rec.Code, rec.Body.String())
	}
	toks, err := s.led.ListManagementTokens(context.Background())
	if err != nil {
		t.Fatalf("ListManagementTokens: %v", err)
	}
	if len(toks) != 0 {
		t.Errorf("tokens after refused create = %d, want 0 (no uncapped token may be issued)", len(toks))
	}
}

// TestD1ManagementTokenBackfillCapsPreexistingToken proves tokens
// created before the default-budget write existed get capped: the
// startup backfill writes the row when the server is built, and the
// lazy backfill on authenticated use re-creates it if it goes
// missing afterwards.
func TestD1ManagementTokenBackfillCapsPreexistingToken(t *testing.T) {
	s := newMTSetup(t)
	ctx := context.Background()
	const rawTok = "preexisting-raw-token-value"
	tok := ledger.ManagementToken{
		ID:        "mt-preexisting",
		Name:      "legacy",
		TokenHash: ledger.HashToken(rawTok),
		Scopes:    []string{"admin"},
		CreatedAt: time.Now().UTC().Add(-24 * time.Hour),
	}
	if err := s.led.SetManagementToken(ctx, tok); err != nil {
		t.Fatalf("SetManagementToken: %v", err)
	}
	if _, err := s.led.GetKeyBudget(ctx, "mt:"+tok.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("precondition: budget lookup err = %v, want sql.ErrNoRows (uncapped legacy token)", err)
	}

	// Startup backfill: building the server caps the legacy token.
	srv := s.server(t)
	b, err := s.led.GetKeyBudget(ctx, "mt:"+tok.ID)
	if err != nil {
		t.Fatalf("after server build: GetKeyBudget: %v (startup backfill missing)", err)
	}
	if b.LimitUSD != defaultMTBudgetUSD || b.UnpricedPolicy != ledger.UnpricedFailClosed {
		t.Errorf("backfilled budget = %+v, want $%v fail-closed", b, defaultMTBudgetUSD)
	}

	// Lazy backfill: remove the row, use the token, row returns.
	if err := s.led.DeleteKeyBudget(ctx, "mt:"+tok.ID); err != nil {
		t.Fatalf("DeleteKeyBudget: %v", err)
	}
	rec := mtCall(t, srv, http.MethodGet, "/admin/management-tokens", "", rawTok)
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy token use: status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if _, err := s.led.GetKeyBudget(ctx, "mt:"+tok.ID); err != nil {
		t.Errorf("after authenticated use: GetKeyBudget: %v (lazy backfill missing)", err)
	}
}

// TestD1ManagementTokenAuthFailsClosedWithoutBudgetStore proves the
// lazy cap ensure fails closed: when the budget row cannot be
// ensured (key_budgets gone), the management token does not
// authenticate at all instead of running uncapped.
func TestD1ManagementTokenAuthFailsClosedWithoutBudgetStore(t *testing.T) {
	s := newMTSetup(t)
	ctx := context.Background()
	const rawTok = "failclosed-raw-token-value"
	tok := ledger.ManagementToken{
		ID:        "mt-failclosed",
		Name:      "legacy",
		TokenHash: ledger.HashToken(rawTok),
		Scopes:    []string{"admin"},
		CreatedAt: time.Now().UTC(),
	}
	if err := s.led.SetManagementToken(ctx, tok); err != nil {
		t.Fatalf("SetManagementToken: %v", err)
	}
	srv := s.server(t)
	// Sanity: with the store intact the token authenticates.
	if rec := mtCall(t, srv, http.MethodGet, "/admin/management-tokens", "", rawTok); rec.Code != http.StatusOK {
		t.Fatalf("precondition: token use status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	raw, err := sql.Open("sqlite", s.led.Path())
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := raw.Exec(`DROP TABLE key_budgets`); err != nil {
		t.Fatalf("drop key_budgets: %v", err)
	}
	_ = raw.Close()
	s.led.InvalidateBudgetRowCache()

	rec := mtCall(t, srv, http.MethodGet, "/admin/management-tokens", "", rawTok)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("token use with broken budget store: status = %d, want 401 (fail closed, no uncapped auth): %s", rec.Code, rec.Body.String())
	}
}

// TestD1KeyPoolGateCallSitesPinned is the shipped call-site guard
// for the Lane D1 key-pool gate: every data-plane handler that
// enforces key pools today must keep its checkKeyPools call. The
// behavioural proof lives in TestD1KeyPoolGateBlocksChat; this scan
// pins the remaining surfaces so removing a call site fails CI
// instead of silently uncapping that surface.
func TestD1KeyPoolGateCallSitesPinned(t *testing.T) {
	want := map[string]int{
		"a2a.go":                1,
		"audio.go":              1,
		"batches_api.go":        1,
		"embeddings.go":         1,
		"gemini_native.go":      1,
		"images.go":             1,
		"legacy_completions.go": 1,
		"media_verify.go":       1,
		"relay.go":              1,
		"responses.go":          1,
		"server.go":             2,
	}
	for file, min := range want {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		got := strings.Count(string(body), ".checkKeyPools(")
		if got < min {
			t.Errorf("%s: checkKeyPools call sites = %d, want >= %d (key-pool gate unwired)", file, got, min)
		}
	}
	// The management-token budget wiring is pinned the same way: the
	// create handler must route through the budget ensure/write.
	body, err := os.ReadFile("management_tokens_api.go")
	if err != nil {
		t.Fatalf("read management_tokens_api.go: %v", err)
	}
	for _, needle := range []string{"SetKeyBudgetConfig", "defaultMTBudgetUSD", "ensureManagementTokenBudget"} {
		if !strings.Contains(string(body), needle) {
			t.Errorf("management_tokens_api.go: %q missing (management-token cap unwired)", needle)
		}
	}
}

// TestReadmePackageAndTestCountsPinned recomputes the README's
// "packages with tests / packages / test functions" figures from the
// live tree and fails when the README disagrees, so the counts
// cannot rot. A package is a directory holding .go files (a
// test-only directory counts as a package); a package is "with
// tests" when it holds _test.go files, test-only packages
// included — the same quantity main's canonical go-list counter
// pins (countPackagesWithTests in
// cmd/codvian-router/a10_l6c_cli_docs_test.go), so the two pins
// measure one number and cannot drift apart.
func TestReadmePackageAndTestCountsPinned(t *testing.T) {
	root := findRepoRoot(t)
	pkgs := map[string]bool{}
	testDirs := map[string]bool{}
	testFuncs := 0
	testMains := 0
	testRe := regexp.MustCompile(`(?m)^func (Test\w+)\(t \*testing\.T\)`)
	mainRe := regexp.MustCompile(`(?m)^func TestMain\(m \*testing\.M\)`)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			name := info.Name()
			if name == ".git" || name == "node_modules" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		dir := filepath.Dir(path)
		pkgs[dir] = true
		if strings.HasSuffix(path, "_test.go") {
			testDirs[dir] = true
			body, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			testFuncs += len(testRe.FindAllSubmatch(body, -1))
			testMains += len(mainRe.FindAllSubmatch(body, -1))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk tree: %v", err)
	}
	// A package is "with tests" when it holds _test.go files;
	// every testDirs entry is already in pkgs by construction.
	pkgCount := len(pkgs)
	withCount := len(testDirs)

	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatalf("read README: %v", err)
	}
	claim := regexp.MustCompile(`\*\*(\d+) packages with tests\*\* \(of \*\*(\d+)\*\* packages\), \*\*([\d,]+) test functions\*\* \((\d+) standard-signature`).FindSubmatch(readme)
	if claim == nil {
		t.Fatalf("README testing claim not found in the pinned shape")
	}
	atoi := func(b []byte) int {
		n, _ := strconv.Atoi(strings.ReplaceAll(string(b), ",", ""))
		return n
	}
	if got := atoi(claim[1]); got != withCount {
		t.Errorf("README packages-with-tests = %d, live tree = %d", got, withCount)
	}
	if got := atoi(claim[2]); got != pkgCount {
		t.Errorf("README packages = %d, live tree = %d", got, pkgCount)
	}
	if got := atoi(claim[4]); got != testFuncs {
		t.Errorf("README standard-signature test functions = %d, live tree = %d", got, testFuncs)
	}
	if got := atoi(claim[3]); got != testFuncs {
		t.Errorf("README headline test functions = %d, want the standard-signature count %d (TestMain counted separately: %d)", got, testFuncs, testMains)
	}

	// The deliberate-501 figure is pinned the same way: it must
	// equal the number of routes the unavailable table registers.
	claim501 := regexp.MustCompile(`\*\*(\d+) routes answer`).FindSubmatch(readme)
	if claim501 == nil {
		t.Fatalf("README deliberate-501 claim not found in the pinned shape")
	}
	if got := atoi(claim501[1]); got != len(unavailableRoutes) {
		t.Errorf("README deliberate-501 routes = %d, unavailable table = %d", got, len(unavailableRoutes))
	}
}

// TestD1LogFeedsServeRecordedData proves the five log feeds and the
// timeline serve genuinely recorded data: seeded usage events (one
// with a compression record), an agent session folded from the same
// rows, and a real audit store.
func TestD1LogFeedsServeRecordedData(t *testing.T) {
	led, err := ledger.Open(filepath.Join(t.TempDir(), "feeds.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = led.Close() })
	ctx := context.Background()
	seed := ledger.Usage{
		GatewayKeyID:            "key-feed",
		Provider:                "prov-feed",
		Model:                   "model-feed",
		PromptTokens:            800,
		CompletionTokens:        200,
		TotalTokens:             1000,
		PromptBeforeCompression: 1000,
		CompressionSavedTokens:  200,
		SessionID:               "sess-feed",
		OK:                      true,
		LatencyMS:               42,
	}
	if _, err := led.RecordUsage(ctx, seed, ledger.Prices{}); err != nil {
		t.Fatalf("RecordUsage: %v", err)
	}
	events, err := led.RecentEvents(ctx, 1, ledger.LogAll)
	if err != nil || len(events) != 1 {
		t.Fatalf("seeded events = %v, %v", events, err)
	}
	eventID := events[0].ID

	auditPath := filepath.Join(t.TempDir(), "audit.db")
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"), WithLedger(led), WithAuditStore(auditPath))
	// One real request so the audit store records an event.
	if rec := d1lgCall(t, srv, http.MethodGet, "/v1/models", "", "test-key-123"); rec.Code != http.StatusOK {
		t.Fatalf("seed audit request: status %d: %s", rec.Code, rec.Body.String())
	}
	if err := srv.auditStore.Flush(); err != nil {
		t.Fatalf("audit Flush: %v", err)
	}

	get := func(path string) map[string]any {
		t.Helper()
		rec := d1lgCall(t, srv, http.MethodGet, path, "", "test-key-123")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d, want 200: %s", path, rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("GET %s decode: %v", path, err)
		}
		return out
	}
	entries := func(out map[string]any, key string) []any {
		t.Helper()
		v, ok := out[key].([]any)
		if !ok {
			t.Fatalf("response missing %q list: %v", key, out)
		}
		return v
	}

	proxy := get("/api/logs/proxy")
	if rows := entries(proxy, "entries"); len(rows) != 1 || !strings.Contains(fmt.Sprint(rows[0]), "prov-feed") {
		t.Errorf("proxy feed = %v, want the seeded attempt", proxy)
	}
	activity := get("/api/logs/activity")
	if rows := entries(activity, "entries"); len(rows) != 1 || !strings.Contains(fmt.Sprint(rows[0]), "model-feed") {
		t.Errorf("activity feed = %v, want the seeded event", activity)
	}
	compression := get("/api/logs/compression")
	if rows := entries(compression, "entries"); len(rows) != 1 || !strings.Contains(fmt.Sprint(rows[0]), "200") {
		t.Errorf("compression feed = %v, want the seeded compression record (saved 200)", compression)
	}
	conversations := get("/api/logs/conversations")
	if rows := entries(conversations, "entries"); len(rows) != 1 || !strings.Contains(fmt.Sprint(rows[0]), "sess-feed") {
		t.Errorf("conversations feed = %v, want the seeded session", conversations)
	}
	audit := get("/api/logs/audit")
	if rows := entries(audit, "entries"); len(rows) < 1 {
		t.Errorf("audit feed = %v, want >= 1 recorded audit event", audit)
	}

	timeline := get(fmt.Sprintf("/api/logs/timeline/%d", eventID))
	steps := entries(timeline, "steps")
	if len(steps) < 2 || !strings.Contains(fmt.Sprint(steps), "prov-feed") {
		t.Errorf("timeline = %v, want recorded steps naming the provider", timeline)
	}
	rec := d1lgCall(t, srv, http.MethodGet, "/api/logs/timeline/999999", "", "test-key-123")
	if rec.Code != http.StatusNotFound {
		t.Errorf("timeline unknown id: status %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

// TestD1LogFeedsHonestWhenUnrecorded proves the feeds stay honest
// with nothing recorded: ledger-backed feeds answer 200 with an
// empty recorded list and recorded:false when no ledger is wired,
// never invented rows.
func TestD1LogFeedsHonestWhenUnrecorded(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithStaticKeys("test-key-123"))
	for _, path := range []string{"/api/logs/proxy", "/api/logs/activity", "/api/logs/conversations", "/api/logs/compression", "/api/logs/audit"} {
		rec := d1lgCall(t, srv, http.MethodGet, path, "", "test-key-123")
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s (no ledger/store): status %d, want 200 honest-empty: %s", path, rec.Code, rec.Body.String())
			continue
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Errorf("GET %s decode: %v", path, err)
			continue
		}
		if out["recorded"] != false {
			t.Errorf("GET %s: recorded = %v, want false with nothing wired", path, out["recorded"])
		}
		if rows, ok := out["entries"].([]any); !ok || len(rows) != 0 {
			t.Errorf("GET %s: entries = %v, want empty list", path, out["entries"])
		}
	}
	rec := d1lgCall(t, srv, http.MethodGet, "/api/logs/timeline/1", "", "test-key-123")
	if rec.Code != http.StatusNotFound {
		t.Errorf("timeline with no ledger: status %d, want 404: %s", rec.Code, rec.Body.String())
	}
}
