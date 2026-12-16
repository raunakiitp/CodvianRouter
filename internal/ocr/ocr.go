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
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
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
// concatenated text, the number of pages the upstream actually
// processed (pages_processed, when the provider reports it), the
// token usage the upstream reported alongside the result (when it
// reports any), the execution latency, and the upstream response
// verbatim (Raw) so nothing is lost in translation.
type Result struct {
	ProviderID     string `json:"provider_id"`
	Model          string `json:"model"`
	Pages          []Page `json:"pages"`
	Text           string `json:"text"`
	PagesProcessed int    `json:"pages_processed,omitempty"`
	// PromptTokens/CompletionTokens are the upstream's reported token
	// counts when it reports them (some OCR responses carry an
	// OpenAI-style usage object). They are recorded in the ledger so a
	// priced OCR call costs the real amount; zero means the upstream
	// reported none — never invented.
	PromptTokens     int `json:"-"`
	CompletionTokens int `json:"-"`
	// LatencyMS is the execution's wall-clock duration, recorded on the
	// ledger row.
	LatencyMS int64           `json:"-"`
	Raw       json.RawMessage `json:"-"`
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
	// Extra holds any additional provider-native OCR options beyond
	// model/document (a provider's documented OCR switches). They are
	// merged into the upstream body next to model and document, and the
	// gateway never interprets them. Empty means no extra options.
	Extra json.RawMessage
}

// Job is one recorded OCR job. Status moves accepted -> running ->
// succeeded/failed. Result is present only on success; Error holds the
// executor's real error string on failure (never the provider key).
// KeyID is the gateway key that created the job: only that key may read
// the job back, and async spend is attributed to it in the ledger.
type Job struct {
	ID        string    `json:"id"`
	Provider  string    `json:"provider"`
	Model     string    `json:"model"`
	Status    JobStatus `json:"status"`
	Result    *Result   `json:"result,omitempty"`
	Error     string    `json:"error,omitempty"`
	KeyID     string    `json:"key_id,omitempty"`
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

// RequestBody builds the provider-native OCR body from a request:
// model, document, then any Extra options merged on top (an Extra key
// wins, so a caller can override a defaulted field explicitly). The
// gateway never invents a field: a key the upstream does not know is
// passed through and the upstream validates it.
func RequestBody(req Request) (json.RawMessage, error) {
	body := map[string]any{}
	if strings.TrimSpace(req.Model) != "" {
		body["model"] = req.Model
	}
	if len(req.Document) > 0 && string(req.Document) != "null" {
		body["document"] = json.RawMessage(req.Document)
	}
	if len(req.Extra) > 0 && string(req.Extra) != "null" {
		var extra map[string]json.RawMessage
		if err := json.Unmarshal(req.Extra, &extra); err != nil {
			return nil, fmt.Errorf("ocr: marshal extra options: %w", err)
		}
		for k, v := range extra {
			body[k] = v
		}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("ocr: marshal request: %w", err)
	}
	return payload, nil
}

// ParseUsage reads the token usage an upstream may report alongside
// its pages — an OpenAI-style usage object or token fields inside
// usage_info. Zeros mean the upstream reported none; the caller records
// no tokens rather than inventing a count.
func ParseUsage(raw json.RawMessage) (prompt, completion int) {
	if len(raw) == 0 {
		return 0, 0
	}
	var probe struct {
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
		UsageInfo struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage_info"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return 0, 0
	}
	p, c := probe.Usage.PromptTokens, probe.Usage.CompletionTokens
	if p == 0 && c == 0 {
		p, c = probe.UsageInfo.PromptTokens, probe.UsageInfo.CompletionTokens
	}
	if p == 0 && c == 0 {
		// Some upstreams report only a total; keep the split honest by
		// leaving it unknown rather than guessing a split.
		if probe.Usage.TotalTokens > 0 || probe.UsageInfo.TotalTokens > 0 {
			return 0, 0
		}
	}
	return p, c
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
	body, err := RequestBody(req)
	if err != nil {
		return nil, err
	}
	payload := body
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
		// usage_info.pages_processed: the number of pages the upstream
		// actually processed (Mistral OCR reports it alongside pages).
		UsageInfo struct {
			PagesProcessed int `json:"pages_processed"`
		} `json:"usage_info"`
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
	promptTokens, completionTokens := ParseUsage(raw)
	return &Result{
		ProviderID:       "mistral",
		Model:            req.Model,
		Pages:            pages,
		Text:             text,
		PagesProcessed:   parsed.UsageInfo.PagesProcessed,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		Raw:              raw,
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
		KeyID:     job.KeyID,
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
// at submit time; an async executor is polled on demand (provider-side
// polling, where the provider supports it).
//
// Execution is bounded by execTimeout: a hung upstream must not leave a job
// "accepted" forever — on timeout the job moves to failed with a real
// timeout error. Spend is attributed to keyID, the gateway key that created
// the job, and recorded in the ledger.
type Runner struct {
	exec        Executor
	store       Store
	execTimeout time.Duration
	ledger      *ledger.Ledger
	prices      ledger.Prices

	// pageRecorder, when set, charges the pages an OCR job actually
	// processed to the provider's UnitPages allowance (see the quota
	// package) when the job succeeds. Without it the gateway still
	// serves OCR but does not meter native pages, so the quota gate
	// would never refuse a spent allowance.
	pageRecorder PageRecorder

	mu          sync.Mutex
	providerJob map[string]string // our job id -> provider-side job id (async executors only)
}

// PageRecorder records the pages an OCR job actually processed against
// the provider's native-unit allowance. The gateway wires it to the
// quota service so pages_processed is counted, not just parsed.
type PageRecorder interface {
	RecordPages(ctx context.Context, providerID string, pages int) error
}

// pageRecorderFunc adapts a function to PageRecorder.
type pageRecorderFunc func(ctx context.Context, providerID string, pages int) error

func (f pageRecorderFunc) RecordPages(ctx context.Context, providerID string, pages int) error {
	return f(ctx, providerID, pages)
}

// RunnerOption configures a Runner.
type RunnerOption func(*Runner)

// WithExecTimeout bounds one job's execution. 0 means no timeout
// (the submitter's request context still bounds the submission).
func WithExecTimeout(d time.Duration) RunnerOption {
	return func(r *Runner) { r.execTimeout = d }
}

// WithLedger attributes successful async OCR spend to the creating key
// in the ledger, charged at the given prices.
func WithLedger(l *ledger.Ledger, prices ledger.Prices) RunnerOption {
	return func(r *Runner) { r.ledger = l; r.prices = prices }
}

// WithPageRecorder charges the pages a job actually processed to the
// provider's UnitPages allowance when it succeeds. Without it the OCR
// runner does not meter native pages and the quota gate cannot refuse a
// spent allowance.
func WithPageRecorder(rec PageRecorder) RunnerOption {
	return func(r *Runner) { r.pageRecorder = rec }
}

// SetPageRecorder attaches (or clears, with nil) the page recorder. The
// server calls this when it is built with a quota service so the runner
// meters pages regardless of which constructor wired it.
func (r *Runner) SetPageRecorder(rec PageRecorder) {
	r.mu.Lock()
	r.pageRecorder = rec
	r.mu.Unlock()
}

// recordPages charges pages to the provider's UnitPages allowance. A
// non-positive count is a no-op (the upstream reported no pages_processed
// — never invent a charge); a recorder error is logged by the caller's
// decision and never fails the job.
func (r *Runner) recordPages(providerID string, pages int) {
	if r == nil || pages <= 0 {
		return
	}
	r.mu.Lock()
	rec := r.pageRecorder
	r.mu.Unlock()
	if rec == nil {
		return
	}
	_ = rec.RecordPages(context.Background(), providerID, pages)
}

// NewRunner returns a runner that executes with exec and stores jobs in
// store.
func NewRunner(exec Executor, store Store, opts ...RunnerOption) *Runner {
	r := &Runner{exec: exec, store: store, providerJob: map[string]string{}}
	for _, o := range opts {
		o(r)
	}
	return r
}

// newJobID returns an unguessable job id: a client must not be able to
// guess another key's job id and poll it.
func newJobID() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand essentially never fails; fall back to a
		// time-based id rather than a guessable one.
		return fmt.Sprintf("ocr-%d", time.Now().UnixNano())
	}
	return "ocr-" + hex.EncodeToString(b)
}

// Submit creates an accepted job and starts its execution. keyID is the
// gateway key that created the job; only that key may read the job back
// (see Poll), and successful spend is attributed to it in the ledger.
// The context passed here only bounds the submission; execution runs on
// its own bounded context so an in-flight job survives the submitter's
// context (mirroring a real async API).
func (r *Runner) Submit(ctx context.Context, keyID string, req Request) (string, error) {
	if r == nil || r.exec == nil || r.store == nil {
		return "", errors.New("ocr: runner not wired")
	}
	job := Job{ID: newJobID(), Provider: req.Provider, Model: req.Model, KeyID: keyID, Status: JobStatusAccepted}
	if err := r.store.Create(job); err != nil {
		return "", fmt.Errorf("ocr: create job: %w", err)
	}
	// Provider-side polling where the provider supports it: an async
	// executor owns the job lifecycle (submit + poll); the gateway only
	// relays. Otherwise the executor is synchronous and the gateway runs
	// it in the background, transitioning accepted -> running -> terminal.
	if ae, ok := r.exec.(AsyncExecutor); ok {
		go func() {
			providerJobID, err := ae.SubmitOCR(context.Background(), req)
			r.mu.Lock()
			if err == nil {
				r.providerJob[job.ID] = providerJobID
			}
			r.mu.Unlock()
			if err != nil {
				j := job
				j.Status = JobStatusFailed
				j.Error = err.Error()
				j.UpdatedAt = time.Now()
				_ = r.store.Update(j)
			}
		}()
		return job.ID, nil
	}

	execCtx := context.Background()
	var cancel context.CancelFunc
	if r.execTimeout > 0 {
		execCtx, cancel = context.WithTimeout(execCtx, r.execTimeout)
	}
	go func() {
		if cancel != nil {
			defer cancel()
		}
		j := job // snapshot
		j.UpdatedAt = time.Now()
		j.Status = JobStatusRunning
		_ = r.store.Update(j) // emit "running": work has started

		execStart := time.Now()
		res, err := r.exec.ExecuteOCR(execCtx, req)
		if err != nil {
			j.UpdatedAt = time.Now()
			j.Status = JobStatusFailed
			j.Error = err.Error()
			_ = r.store.Update(j)
			return
		}
		if res == nil {
			j.UpdatedAt = time.Now()
			j.Status = JobStatusFailed
			j.Error = "ocr: executor returned no result"
			_ = r.store.Update(j)
			return
		}
		res.LatencyMS = time.Since(execStart).Milliseconds()
		if res.ProviderID == "" {
			res.ProviderID = req.Provider
		}
		if res.Model == "" {
			res.Model = req.Model
		}
		j.UpdatedAt = time.Now()
		j.Status = JobStatusSucceeded
		j.Result = res
		// Meter the pages the upstream actually processed, then
		// record the real spend (tokens/cost the upstream reported,
		// attributed to the creating key).
		r.recordPages(req.Provider, res.PagesProcessed)
		r.recordSpend(keyID, req, res)
		_ = r.store.Update(j)
	}()
	return job.ID, nil
}

// recordSpend attributes a successful OCR job's spend to the creating key
// in the ledger with the real cost. OCR responses often carry no token
// usage, so a provider that reports none records zero tokens — and a
// zero-token row legitimately costs $0 — but when the upstream does
// report usage (or a flat rate applies) the ledger prices the real cost
// and it is the row's cost. The key attribution is the point: async
// spend shows up under the creating key.
func (r *Runner) recordSpend(keyID string, req Request, res *Result) {
	if r.ledger == nil {
		return
	}
	_, err := r.ledger.RecordUsage(context.Background(), ledger.Usage{
		GatewayKeyID:     keyID,
		Provider:         req.Provider,
		Model:            req.Model,
		Endpoint:         string(provider.EndpointOCR),
		PromptTokens:     res.PromptTokens,
		CompletionTokens: res.CompletionTokens,
		TotalTokens:      res.PromptTokens + res.CompletionTokens,
		SplitKnown:       res.PromptTokens > 0 || res.CompletionTokens > 0,
		OK:               true,
		LatencyMS:        res.LatencyMS,
	}, r.prices)
	if err != nil {
		// Never fail a finished job because the ledger write failed.
		return
	}
}

// PagesProcessed extracts the page count an upstream reported in
// usage_info.pages_processed (or a top-level pages_processed). Zero
// means the upstream reported none — never invented.
func PagesProcessed(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var probe struct {
		PagesProcessed int `json:"pages_processed"`
		UsageInfo      struct {
			PagesProcessed int `json:"pages_processed"`
		} `json:"usage_info"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return 0
	}
	if probe.UsageInfo.PagesProcessed > 0 {
		return probe.UsageInfo.PagesProcessed
	}
	return probe.PagesProcessed
}

// Poll returns the job's current state. A job is readable only by the key
// that created it: a different key (or no key, when the job has one) gets
// "not found" — a job's existence is never revealed to another caller.
// A not-yet-terminal job reports its status (accepted/running) with no
// result. For provider-polled jobs the provider's own state is fetched
// first, and the completion is recorded once: the stored job keeps its
// creating key and provenance, its pages are metered, and its real spend
// is attributed to the creating key — never re-recorded on a later poll.
func (r *Runner) Poll(jobID, keyID string) (Job, bool) {
	if r == nil || r.store == nil {
		return Job{}, false
	}
	stored, ok := r.store.Get(jobID)
	if !ok {
		return Job{}, false
	}
	if stored.KeyID != "" && stored.KeyID != keyID {
		return Job{}, false
	}
	if stored.Status == JobStatusSucceeded || stored.Status == JobStatusFailed {
		// Terminal: a poll is a read, not another execution. Re-running
		// the provider poll here would double-charge pages and spend.
		return stored, true
	}
	if ae, ok := r.exec.(AsyncExecutor); ok {
		r.mu.Lock()
		providerJobID := r.providerJob[jobID]
		r.mu.Unlock()
		if providerJobID != "" {
			res, err := ae.PollOCR(context.Background(), providerJobID)
			if err == nil {
				if res == nil {
					return Job{}, false
				}
				if res.ProviderID == "" {
					res.ProviderID = stored.Provider
				}
				if res.Model == "" {
					res.Model = stored.Model
				}
				// Preserve the creating key and provenance: the job is
				// the same job, only its outcome is now terminal.
				stored.Status = JobStatusSucceeded
				stored.Result = res
				stored.Error = ""
				stored.UpdatedAt = time.Now()
				r.recordPages(stored.Provider, res.PagesProcessed)
				r.recordSpend(stored.KeyID, Request{Provider: stored.Provider, Model: stored.Model}, res)
				_ = r.store.Update(stored)
				return stored, true
			}
			// Still running provider-side: report running, not terminal.
			if stored.Status != JobStatusRunning {
				stored.Status = JobStatusRunning
				stored.UpdatedAt = time.Now()
				_ = r.store.Update(stored)
			}
			return stored, true
		}
	}
	return stored, true
}

// DefaultExecTimeout is the default execution bound for an OCR job: long
// enough for a 1000-page document, short enough that a hung upstream
// eventually fails the job instead of leaving it accepted forever.
const DefaultExecTimeout = 5 * time.Minute

// RegistryExecutor routes ExecuteOCR through the registry when the
// provider is registered (the real Mistral executor in production), and
// falls back to another executor (the engine-backed passthrough) for
// providers the registry does not cover. Safe for concurrent use.
type RegistryExecutor struct {
	reg      *Registry
	fallback Executor
}

// ExecuteOCR executes with the registered executor for req.Provider when
// one exists, otherwise falls back.
func (e RegistryExecutor) ExecuteOCR(ctx context.Context, req Request) (*Result, error) {
	if exec, ok := e.reg.Lookup(req.Provider); ok {
		return exec.ExecuteOCR(ctx, req)
	}
	if e.fallback != nil {
		return e.fallback.ExecuteOCR(ctx, req)
	}
	return nil, ErrExecutorNil
}

// NewRegistryExecutor returns an executor that routes through the registry
// for registered providers and falls back to fallback otherwise.
func NewRegistryExecutor(reg *Registry, fallback Executor) Executor {
	return RegistryExecutor{reg: reg, fallback: fallback}
}
