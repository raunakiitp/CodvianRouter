// A12 §3: eval engine honesty, the seeded default schedule, and run-now —
// proven through the real server path. Every assertion names the behaviour
// that disappears when the feature code is removed (removal runs are in
// A12-STATE.md).
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/eval"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// a12CaseEngine satisfies eval.Engine (Chat(ctx, provider.ChatRequest)).
type a12CaseEngine struct{ calls int }

func (e *a12CaseEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	e.calls++
	return &provider.ChatResponse{Content: "ok"}, nil
}

// blockingEvalEngine blocks in Chat until release closes, holding a run in
// flight for the duration of the test.
type blockingEvalEngine struct {
	release chan struct{}
	calls   int
}

func (e *blockingEvalEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	e.calls++
	<-e.release
	return &provider.ChatResponse{Content: "ok"}, nil
}

// TestA12DefaultScheduleIsSeededOnFreshStore: the default schedule exists
// from first boot, disabled and mock-backed.
func TestA12DefaultScheduleIsSeededOnFreshStore(t *testing.T) {
	s := newKeyBudgetSetup(t)
	srv := s.server(t)

	rec := callEvalScheduleHandler(t, srv, "GET", "/api/eval/schedules", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}
	var list []evalScheduleView
	decodeEval(t, rec, &list)
	var seed *evalScheduleView
	for i := range list {
		if list[i].ID == "default-regression" {
			seed = &list[i]
		}
	}
	if seed == nil {
		t.Fatalf("fresh boot did not seed default-regression: %+v", list)
	}
	if seed.Enabled {
		t.Error("seed schedule is enabled; it must start disabled so nothing runs unasked")
	}
	if seed.UseRealEngine {
		t.Error("seed schedule opts into the real engine; it must be mock-backed so it never spends credits")
	}
	if seed.Suite != "permanent" {
		t.Errorf("seed suite = %q, want permanent", seed.Suite)
	}
}

// callsCounter is a goroutine-safe call counter: the scheduler runs its
// engine factory on a background goroutine, so every test that counts
// factory invocations must read the count under a lock (the -race run
// caught the unguarded read).
type callsCounter struct {
	mu    sync.Mutex
	calls int
}

func (c *callsCounter) bump() { c.mu.Lock(); c.calls++; c.mu.Unlock() }
func (c *callsCounter) get() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// TestA12MockScheduleNeverTouchesRealEngine: the flag is honest — a
// mock-backed schedule never consults the installed real engine factory.
func TestA12MockScheduleNeverTouchesRealEngine(t *testing.T) {
	st, err := eval.Open("")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	sch := eval.DefaultSchedule()
	sch.ID = "mock-proof"
	sch.Enabled = true
	if err := st.Upsert(sch); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	calls := &callsCounter{}
	sched := &eval.Scheduler{
		Store:     st,
		NewEngine: func() eval.Engine { calls.bump(); return &a12CaseEngine{} },
	}
	runID, err := sched.RunNow("mock-proof")
	if err != nil {
		t.Fatalf("RunNow: %v", err)
	}
	if runID == "" {
		t.Fatal("RunNow returned an empty run id")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(st.History("mock-proof", 10)) == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if n := calls.get(); n != 0 {
		t.Fatalf("real engine factory called %d times for a mock-backed schedule; the UseRealEngine switch is being ignored", n)
	}
	if len(st.History("mock-proof", 10)) == 0 {
		t.Fatal("the on-demand run was never recorded")
	}
}

// TestA12OptInScheduleUsesRealEngine is the mirror proof.
func TestA12OptInScheduleUsesRealEngine(t *testing.T) {
	st, err := eval.Open("")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	sch := eval.DefaultSchedule()
	sch.ID = "real-proof"
	sch.Enabled = true
	sch.UseRealEngine = true
	if err := st.Upsert(sch); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	calls := &callsCounter{}
	sched := &eval.Scheduler{
		Store:     st,
		NewEngine: func() eval.Engine { calls.bump(); return &a12CaseEngine{} },
	}
	if _, err := sched.RunNow("real-proof"); err != nil {
		t.Fatalf("RunNow: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && calls.get() == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if calls.get() == 0 {
		t.Fatal("an opt-in schedule never reached the real engine factory")
	}
}

// TestA12RunNowThroughHTTP: 202 with a run id, 404 for an unknown id.
func TestA12RunNowThroughHTTP(t *testing.T) {
	s := newKeyBudgetSetup(t)
	srv := s.server(t)

	rec := callEvalScheduleHandler(t, srv, "POST", "/api/eval/schedules/default-regression/run", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("run-now status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
	var started struct {
		ScheduleID string `json:"schedule_id"`
		RunID      string `json:"run_id"`
		Status     string `json:"status"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&started); err != nil {
		t.Fatalf("decode run-now: %v", err)
	}
	if started.RunID == "" || started.ScheduleID != "default-regression" {
		t.Fatalf("run-now response = %+v, want a run id for default-regression", started)
	}

	rec = callEvalScheduleHandler(t, srv, "POST", "/api/eval/schedules/no-such-schedule/run", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("run-now unknown id status = %d, want 404", rec.Code)
	}
}

// TestA12RunNowRefusesWhenInFlight: the honest 409, never a silent queue.
func TestA12RunNowRefusesWhenInFlight(t *testing.T) {
	st, err := eval.Open("")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	sch := eval.DefaultSchedule()
	sch.ID = "busy"
	sch.Enabled = true
	sch.UseRealEngine = true
	sch.MaxConcurrent = 1
	if err := st.Upsert(sch); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	release := make(chan struct{})
	sched := &eval.Scheduler{
		Store:     st,
		NewEngine: func() eval.Engine { return &blockingEvalEngine{release: release} },
	}
	if _, err := sched.RunNow("busy"); err != nil {
		t.Fatalf("first RunNow: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	if _, err := sched.RunNow("busy"); err == nil {
		t.Fatal("second RunNow was accepted; it must refuse while a run is in flight")
	} else if !strings.Contains(err.Error(), "already in flight") {
		t.Fatalf("second RunNow error = %v, want an in-flight refusal", err)
	}
	close(release)
}
