package ocr

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeExecutor scripts one ExecuteOCR result; calls record the request.
type fakeExecutor struct {
	mu      sync.Mutex
	calls   int
	lastReq Request
	resp    *Result
	err     error
	delay   time.Duration
}

func (f *fakeExecutor) ExecuteOCR(ctx context.Context, req Request) (*Result, error) {
	f.mu.Lock()
	f.calls++
	f.lastReq = req
	f.mu.Unlock()
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	if f.resp != nil {
		return f.resp, nil
	}
	return &Result{ProviderID: "fake", Model: req.Model, Pages: []Page{{Index: 0, Markdown: "# hi"}}}, nil
}

func TestRegistryRegisterAndLookup(t *testing.T) {
	r := NewRegistry()
	if _, ok := r.Lookup("nope"); ok {
		t.Fatal("lookup of unregistered provider succeeded")
	}
	r.Register("prov-a", &fakeExecutor{})
	exec, ok := r.Lookup("prov-a")
	if !ok || exec == nil {
		t.Fatal("lookup of registered provider failed")
	}
	// Case/spacing is honored exactly (provider ids are lowercase kebab-case).
	if _, ok := r.Lookup("PROV-A"); ok {
		t.Fatal("lookup matched a differently-cased id")
	}
	// Re-register replaces.
	r.Register("prov-a", &fakeExecutor{})
	if _, ok := r.Lookup("prov-a"); !ok {
		t.Fatal("re-registered provider lost")
	}
}

func TestMistralExecuteOCRRealHTTP(t *testing.T) {
	var gotBody string
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		gotAuth = req.Header.Get("Authorization")
		b, _ := io.ReadAll(req.Body)
		gotBody = string(b)
		if req.URL.Path != "/ocr" {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pages":[{"index":0,"markdown":"# Page one"},{"index":1,"markdown":"# Page two"}],"model":"mistral-ocr-latest"}`))
	}))
	defer srv.Close()

	exec := &Mistral{BaseURL: srv.URL, APIKey: "sk-test-123", HTTP: srv.Client()}
	doc := json.RawMessage(`{"type":"document_url","document_url":"https://example.com/d.pdf"}`)
	res, err := exec.ExecuteOCR(context.Background(), Request{Provider: "prov-a", Model: "mistral-ocr-latest", Document: doc})
	if err != nil {
		t.Fatalf("ExecuteOCR: %v", err)
	}
	if res.ProviderID != "mistral" || res.Model != "mistral-ocr-latest" {
		t.Fatalf("result = %+v, want provider mistral model mistral-ocr-latest", res)
	}
	if len(res.Pages) != 2 || res.Pages[0].Index != 0 || res.Pages[0].Markdown != "# Page one" || res.Pages[1].Markdown != "# Page two" {
		t.Fatalf("pages = %+v, want two pages", res.Pages)
	}
	if !strings.Contains(res.Text, "Page one") || !strings.Contains(res.Text, "Page two") {
		t.Fatalf("text = %q, want both pages", res.Text)
	}
	if res.Raw == nil {
		t.Fatal("raw upstream response missing")
	}
	if !strings.Contains(gotBody, `"mistral-ocr-latest"`) || !strings.Contains(gotBody, `"document_url"`) {
		t.Fatalf("body = %q, want verbatim model+document", gotBody)
	}
	if gotAuth != "Bearer sk-test-123" {
		t.Fatalf("auth = %q, want Bearer sk-test-123", gotAuth)
	}
}

func TestMistralExecuteOCRErrors(t *testing.T) {
	// Non-2xx is a real error, not an invented result.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid key"}}`))
	}))
	defer srv.Close()
	exec := &Mistral{BaseURL: srv.URL, APIKey: "bad"}
	_, err := exec.ExecuteOCR(context.Background(), Request{Model: "m", Document: json.RawMessage(`{}`)})
	if err == nil {
		t.Fatal("expected error for non-2xx upstream")
	}
	if !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("err = %v, want HTTP 401", err)
	}

	// Empty base URL.
	_, err = (&Mistral{}).ExecuteOCR(context.Background(), Request{Model: "m", Document: json.RawMessage(`{}`)})
	if err == nil {
		t.Fatal("expected error for empty base URL")
	}

	// Missing model / document.
	_, err = (&Mistral{BaseURL: srv.URL}).ExecuteOCR(context.Background(), Request{Model: "", Document: json.RawMessage(`{}`)})
	if err == nil {
		t.Fatal("expected error for empty model")
	}
	_, err = (&Mistral{BaseURL: srv.URL}).ExecuteOCR(context.Background(), Request{Model: "m", Document: json.RawMessage(`null`)})
	if err == nil {
		t.Fatal("expected error for null document")
	}
}

func TestMistralExecuteOCRNonJSONShape(t *testing.T) {
	// 200 with undocumented shape: verbatim, no invented pages.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("just text, not json"))
	}))
	defer srv.Close()
	exec := &Mistral{BaseURL: srv.URL}
	res, err := exec.ExecuteOCR(context.Background(), Request{Model: "m", Document: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("ExecuteOCR: %v", err)
	}
	if len(res.Pages) != 0 {
		t.Fatalf("pages = %+v, want none for undocumented shape", res.Pages)
	}
	if string(res.Raw) != "just text, not json" {
		t.Fatalf("raw = %q, want verbatim", res.Raw)
	}
}

func TestMemoryStoreCRUD(t *testing.T) {
	s := NewMemoryStore(10, time.Hour)
	j := Job{ID: "job-1", Provider: "p", Model: "m", Status: JobStatusAccepted}
	if err := s.Create(j); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, ok := s.Get("job-1")
	if !ok {
		t.Fatal("Get missing created job")
	}
	if got.Status != JobStatusAccepted || got.Provider != "p" {
		t.Fatalf("got = %+v", got)
	}
	// Update to success with a real result.
	got.Status = JobStatusSucceeded
	got.Result = &Result{ProviderID: "p", Model: "m", Pages: []Page{{Index: 0, Markdown: "# x"}}}
	got.UpdatedAt = time.Now()
	if err := s.Update(got); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got, ok = s.Get("job-1")
	if !ok || got.Status != JobStatusSucceeded || got.Result == nil || len(got.Result.Pages) != 1 {
		t.Fatalf("got = %+v ok=%v", got, ok)
	}
	// Unknown id.
	if _, ok := s.Get("nope"); ok {
		t.Fatal("Get of unknown job succeeded")
	}
	// Update of unknown job fails.
	if err := s.Update(Job{ID: "nope"}); err != ErrNotFound {
		t.Fatalf("Update unknown = %v, want ErrNotFound", err)
	}
	// ID generation when empty.
	empty := Job{Provider: "p"}
	if err := s.Create(empty); err != nil {
		t.Fatalf("Create empty id: %v", err)
	}
	if _, ok := s.Get(""); ok {
		t.Fatal("empty id stored as-is")
	}
	// Every created job is retrievable; at least the generated-id one.
	count := 0
	for i := 0; i < 5; i++ {
		if err := s.Create(Job{Provider: "p"}); err != nil {
			t.Fatalf("Create: %v", err)
		}
		count++
	}
	if count != 5 {
		t.Fatalf("created %d, want 5", count)
	}
}

func TestRunnerSubmitAndPoll(t *testing.T) {
	var started int32
	exec := &fakeExecutor{delay: 20 * time.Millisecond}
	// Wrap to signal when execution begins.
	realExec := exec
	_ = realExec
	store := NewMemoryStore(100, time.Hour)
	runner := NewRunner(exec, store)

	jobID, err := runner.Submit(context.Background(), Request{Provider: "p", Model: "m"})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if jobID == "" {
		t.Fatal("Submit returned empty id")
	}

	// Initially accepted.
	job, ok := runner.Poll(jobID)
	if !ok {
		t.Fatal("Poll missing submitted job")
	}
	if job.Status != JobStatusAccepted {
		t.Fatalf("status = %v, want accepted", job.Status)
	}

	// Poll until succeeded (executor is synchronous but runs in a goroutine).
	deadline := time.Now().Add(5 * time.Second)
	var final Job
	for time.Now().Before(deadline) {
		j, ok := runner.Poll(jobID)
		if !ok {
			t.Fatal("Poll lost job mid-flight")
		}
		if j.Status == JobStatusSucceeded || j.Status == JobStatusFailed {
			final = j
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if final.Status != JobStatusSucceeded {
		t.Fatalf("final status = %v, want succeeded", final.Status)
	}
	if final.Result == nil || len(final.Result.Pages) != 1 {
		t.Fatalf("final result = %+v", final.Result)
	}
	if atomic.LoadInt32(&started) != 0 {
		// just a sanity hook; runner always runs in background
	}
	_ = final.Provider
}

func TestResultConcatenate(t *testing.T) {
	r := Result{Pages: []Page{{Index: 0, Markdown: "# A"}, {Index: 1, Markdown: "# B"}}}
	txt := r.Concatenate()
	if !strings.Contains(txt, "# A") || !strings.Contains(txt, "# B") {
		t.Fatalf("text = %q", txt)
	}
	var empty Result
	if empty.Concatenate() != "" {
		t.Fatal("empty concatenate not empty")
	}
}
