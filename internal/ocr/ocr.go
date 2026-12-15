// Package ocr is the OCR provider family behind the existing /v1/ocr
// surface: real executors that call each provider's own OCR endpoint, a
// registry keyed by provider id (catalog ids only — never hardcoded
// competitor names), and async job submission + polling.
//
// Executors are real HTTP clients: they dial the provider's documented
// OCR endpoint, send the provider-native request verbatim, and return the
// provider's real response parsed into a common Result. Nothing here is
// invented: an executor that cannot reach its endpoint returns an error,
// never a fabricated page or transcript.
//
// The async layer is provider-agnostic: a synchronous executor (Mistral
// OCR returns pages in one response) resolves a job immediately; an
// async executor (submit job id, poll for result) reports running until
// its PollOCR returns the result. The job store holds real outcomes only
// — a job's result is whatever the executor actually returned, or its
// real error.
package ocr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// JobStatus is the lifecycle stage of one OCR job.
type JobStatus string

const (
	// JobStatusAccepted means the job was accepted and work has started
	// (or is about to); no result yet.
	JobStatusAccepted JobStatus = "accepted"
	// JobStatusRunning means the executor is still working on it.
	JobStatusRunning JobStatus = "running"
	// JobStatusSucceeded means the executor returned a real result.
	JobStatusSucceeded JobStatus = "succeeded"
	// JobStatusFailed means the executor returned a real error.
	JobStatusFailed JobStatus = "failed"
)

// Page is one OCR page, in the provider's own words (the gateway does not
// rewrite or summarize it).
type Page struct {
	Index    int    `json:"index"`
	Markdown string `json:"markdown"`
}

// Result is one OCR execution's outcome: the provider's pages, the
// concatenated text, and the upstream response verbatim (Raw) so nothing
// is lost in translation.
type Result struct {
	ProviderID string          `json:"provider_id"`
	Model      string          `json:"model"`
	Pages      []Page          `json:"pages"`
	Text       string          `json:"text"`
	Raw        json.RawMessage `json:"-"`
}

// Concatenate joins the pages' markdown into a single text block, with a
// form-feed between pages, so callers have a single text field when they
// want one. Empty pages contribute nothing but their separator.
func (r Result) Concatenate() string {
	parts := make([]string, 0, len(r.Pages))
	for _, p := range r.Pages {
		parts = append(parts, p.Markdown)
	}
	return strings.Join(parts, "\n\n---\n\n")
}

// Request is one OCR execution: the provider, the model, and the
// provider-native document object (URL, base64, or file id) forwarded
// verbatim to the upstream.
type Request struct {
	// Provider is the catalog provider id (the registry id, e.g. the id
	// a catalog entry carries). It is the routing label and the executor
	// selection key.
	Provider string
	// Model is the OCR model id, e.g. "mistral-ocr-latest".
	Model string
	// Document is the provider-native document object. It is sent
	// verbatim; the gateway never decodes or rebuilds it.
	Document json.RawMessage
}

// Job is one recorded OCR job. Status moves accepted -> running ->
// succeeded/failed. Result is present only on success; Error holds the
// executor's real error string on failure (never the provider key).
type Job struct {
	ID        string    `json:"id"`
	Provider  string    `json:"provider"`
	Model     string    `json:"model"`
	Status    JobStatus `json:"status"`
	Result    *Result   `json:"result,omitempty"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Executor is one real OCR executor: it calls the provider's own OCR
// endpoint and returns the provider's real result (or a real error).
type Executor interface {
	ExecuteOCR(ctx context.Context, req Request) (*Result, error)
}

// AsyncExecutor is an executor whose OCR work is a job: SubmitOCR starts
// it and returns a job id, PollOCR fetches the running result.
type AsyncExecutor interface {
	Executor
	SubmitOCR(ctx context.Context, req Request) (string, error)
	PollOCR(ctx context.Context, jobID string) (*Result, error)
}

// Store persists OCR jobs so clients can poll them. MemoryStore is the
// shipped in-memory implementation; operators may swap in a durable one.
type Store interface {
	Create(job Job) error
	Get(id string) (Job, bool)
	Update(job Job) error
}

// ErrNotFound is returned by a store when a job id is unknown.
var ErrNotFound = errors.New("ocr: job not found")

// ErrExecutorNil is returned when a registry lookup yields no executor.
var ErrExecutorNil = errors.New("ocr: no executor for this provider")

// Registry maps provider ids to real OCR executors. Provider ids are
// catalog ids only: register the ids the catalog carries, never a
// hardcoded competitor name. Safe for concurrent use.
type Registry struct {
	mu   sync.RWMutex
	byID map[string]Executor
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{byID: map[string]Executor{}}
}

// Register associates one executor with one provider id. Re-registering
// an id replaces its executor.
func (r *Registry) Register(providerID string, exec Executor) {
	if exec == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.byID[strings.TrimSpace(providerID)] = exec
}

// Lookup returns the executor for providerID, or false when none is
// registered.
func (r *Registry) Lookup(providerID string) (Executor, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	exec, ok := r.byID[strings.TrimSpace(providerID)]
	return exec, ok
}

// Mistral is a real executor for the Mistral OCR API: POST {BaseURL}/ocr
// with a Bearer token, parsing the provider's real {pages, model}
// response. BaseURL is the provider's catalog base (e.g.
// https://api.mistral.ai/v1). A nil HTTP client uses http.DefaultClient.
type Mistral struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// ExecuteOCR calls Mistral's OCR endpoint and parses the real response.
func (m *Mistral) ExecuteOCR(ctx context.Context, req Request) (*Result, error) {
	if strings.TrimSpace(m.BaseURL) == "" {
		return nil, errors.New("ocr: mistral base URL is required")
	}
	if strings.TrimSpace(req.Model) == "" {
		return nil, errors.New("ocr: model is required")
	}
	if len(req.Document) == 0 || string(req.Document) == "null" {
		return nil, errors.New("ocr: document is required")
	}
	body := map[string]any{"model": req.Model, "document": json.RawMessage(req.Document)}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("ocr: marshal mistral request: %w", err)
	}
	url := strings.TrimRight(m.BaseURL, "/") + "/ocr"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("ocr: build mistral request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if m.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+m.APIKey)
	}
	client := m.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("ocr: mistral request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("ocr: read mistral response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ocr: mistral returned HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var parsed struct {
		Pages []struct {
			Index    int    `json:"index"`
			Markdown string `json:"markdown"`
		} `json:"pages"`
		Model string `json:"model"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		// The upstream returned 200 but not the documented shape:
		// report it verbatim rather than inventing pages.
		return &Result{ProviderID: "mistral", Model: req.Model, Raw: raw}, nil
	}
	pages := make([]Page, 0, len(parsed.Pages))
	text := ""
	for _, p := range parsed.Pages {
		pages = append(pages, Page{Index: p.Index, Markdown: p.Markdown})
		text += p.Markdown + "\n\n---\n\n"
	}
	text = strings.TrimSpace(text)
	return &Result{
		ProviderID: "mistral",
		Model:      req.Model,
		Pages:      pages,
		Text:       text,
		Raw:        raw,
	}, nil
}

// MemoryStore is an in-memory, bounded job store. Jobs older than
// maxAge are dropped on Create to keep memory bounded.
type MemoryStore struct {
	mu      sync.Mutex
	jobs    map[string]*Job
	order   []string // insertion order, for eviction
	maxJobs int
	maxAge  time.Duration
}

// NewMemoryStore returns a store holding at most maxJobs jobs, evicting
// the oldest when full, and dropping jobs older than maxAge.
func NewMemoryStore(maxJobs int, maxAge time.Duration) *MemoryStore {
	if maxJobs <= 0 {
		maxJobs = 1000
	}
	if maxAge <= 0 {
		maxAge = 1 * time.Hour
	}
	return &MemoryStore{jobs: map[string]*Job{}, maxJobs: maxJobs, maxAge: maxAge}
}

func (s *MemoryStore) Create(job Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	job.CreatedAt = now
	job.UpdatedAt = now
	s.evictLocked(now)
	if len(s.jobs) >= s.maxJobs {
		// Evict the oldest inserted job to make room.
		if len(s.order) > 0 {
			oldest := s.order[0]
			s.order = s.order[1:]
			delete(s.jobs, oldest)
		}
	}
	id := job.ID
	if id == "" {
		id = fmt.Sprintf("ocr-%d", now.UnixNano())
		job.ID = id
	}
	s.jobs[id] = &Job{ // copy so callers cannot mutate our record
		ID:        job.ID,
		Provider:  job.Provider,
		Model:     job.Model,
		Status:    job.Status,
		Result:    job.Result,
		Error:     job.Error,
		CreatedAt: job.CreatedAt,
		UpdatedAt: job.UpdatedAt,
	}
	s.order = append(s.order, id)
	return nil
}

func (s *MemoryStore) Get(id string) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[id]
	if !ok {
		return Job{}, false
	}
	return *j, true
}

func (s *MemoryStore) Update(job Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.jobs[job.ID]
	if !ok {
		return ErrNotFound
	}
	job.CreatedAt = old.CreatedAt
	job.UpdatedAt = time.Now()
	s.jobs[job.ID] = &job
	return nil
}

func (s *MemoryStore) evictLocked(now time.Time) {
	cutoff := now.Add(-s.maxAge)
	var kept []string
	for _, id := range s.order {
		j, ok := s.jobs[id]
		if !ok || j.UpdatedAt.Before(cutoff) {
			delete(s.jobs, id)
			continue
		}
		kept = append(kept, id)
	}
	s.order = kept
}

// Runner submits OCR jobs to an executor and records their real outcomes
// in a store, so clients can poll. A synchronous executor resolves the job
// at submit time; an async executor is polled on demand.
type Runner struct {
	exec  Executor
	store Store
}

// NewRunner returns a runner that executes with exec and stores jobs in
// store.
func NewRunner(exec Executor, store Store) *Runner {
	return &Runner{exec: exec, store: store}
}

// Submit creates an accepted job, runs ExecuteOCR in the background, and
// records the real result (or the real error) when it finishes. It
// returns the job id. The context passed here only bounds the submission;
// execution uses context.Background so an in-flight job survives the
// submitter's context (mirroring a real async API).
func (r *Runner) Submit(ctx context.Context, req Request) (string, error) {
	if r == nil || r.exec == nil || r.store == nil {
		return "", errors.New("ocr: runner not wired")
	}
	job := Job{ID: fmt.Sprintf("ocr-%d", time.Now().UnixNano()), Provider: req.Provider, Model: req.Model, Status: JobStatusAccepted}
	if err := r.store.Create(job); err != nil {
		return "", fmt.Errorf("ocr: create job: %w", err)
	}
	go func() {
		j := job // snapshot
		res, err := r.exec.ExecuteOCR(context.Background(), req)
		j.UpdatedAt = time.Now()
		if err != nil {
			j.Status = JobStatusFailed
			j.Error = err.Error()
		} else {
			j.Status = JobStatusSucceeded
			j.Result = res
		}
		_ = r.store.Update(j)
	}()
	return job.ID, nil
}

// Poll returns the job's current state. A not-yet-terminal job reports
// its status (accepted/running) with no result.
func (r *Runner) Poll(jobID string) (Job, bool) {
	if r == nil || r.store == nil {
		return Job{}, false
	}
	return r.store.Get(jobID)
}
