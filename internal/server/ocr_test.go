package server

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/quota"
)

// TestOCRProviderSelection: /v1/ocr selects the provider from the body's
// `provider` field (default mistral) and the engine sees the chosen
// provider as the pinned routing label.
func TestOCRProviderSelection(t *testing.T) {
	cases := []struct {
		name         string
		body         string
		wantProvider string
	}{
		{"default provider", `{"model":"mistral-ocr-latest","document":{"type":"document_url","document_url":"https://example.com/d.pdf"}}`, "mistral"},
		{"named provider", `{"model":"m","document":{"type":"document_url","document_url":"https://example.com/d.pdf"},"provider":"prov-x"}`, "prov-x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := &mediaFakeEngine{fakeEngine: &fakeEngine{}, resp: &provider.MediaPassthroughResponse{Status: 200, Body: json.RawMessage(`{"pages":[{"index":0,"markdown":"# x"}],"model":"m"}`)}}
			srv := newTestServer(t, eng)
			rec := doMediaReq(t, mediaAuthed(srv, srv.handleOCR), http.MethodPost, "/v1/ocr", tc.body, mediaTestKey)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
			}
			if got := eng.lastReq.ProviderID; got != tc.wantProvider {
				t.Errorf("provider = %q, want %q", got, tc.wantProvider)
			}
			if eng.lastReq.Path != "ocr" {
				t.Errorf("path = %q, want ocr", eng.lastReq.Path)
			}
			if eng.lastReq.Endpoint != provider.EndpointOCR {
				t.Errorf("endpoint = %q, want ocr", eng.lastReq.Endpoint)
			}
		})
	}
}

// TestOCRAsyncJobPoll: async OCR returns a job id, and GET
// /v1/ocr/jobs/{id} polls until the executor's real result lands.
func TestOCRAsyncJobPoll(t *testing.T) {
	eng := &mediaFakeEngine{fakeEngine: &fakeEngine{}, resp: &provider.MediaPassthroughResponse{Status: 200, Body: json.RawMessage(`{"pages":[{"index":0,"markdown":"# async"}],"model":"m"}`)}}
	srv := newTestServer(t, eng)
	body := `{"model":"m","document":{"type":"document_url","document_url":"https://example.com/d.pdf"},"async":true}`
	rec := doMediaReq(t, mediaAuthed(srv, srv.handleOCR), http.MethodPost, "/v1/ocr", body, mediaTestKey)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
	var accepted struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &accepted); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if accepted.ID == "" || accepted.Status != "accepted" {
		t.Fatalf("accepted = %+v, want id set and status accepted", accepted)
	}
	var job struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Error  string `json:"error"`
		Result *struct {
			Pages []struct {
				Index    int    `json:"index"`
				Markdown string `json:"markdown"`
			} `json:"pages"`
		} `json:"result"`
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r2 := doMediaReq(t, mediaAuthed(srv, srv.handleOCRJob), http.MethodGet, "/v1/ocr/jobs/"+accepted.ID, "", mediaTestKey)
		if r2.Code != http.StatusOK {
			t.Fatalf("poll status = %d, want 200", r2.Code)
		}
		if err := json.Unmarshal(r2.Body.Bytes(), &job); err != nil {
			t.Fatalf("decode poll: %v", err)
		}
		if job.Status == "succeeded" || job.Status == "failed" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if job.Status != "succeeded" {
		t.Fatalf("job status = %s, want succeeded (error=%s)", job.Status, job.Error)
	}
	if job.Result == nil || len(job.Result.Pages) != 1 || job.Result.Pages[0].Markdown != "# async" {
		t.Errorf("job result = %+v, want one page '# async'", job.Result)
	}
}

// TestOCRUnknownJob: polling an unknown job id answers 404.
func TestOCRUnknownJob(t *testing.T) {
	eng := &mediaFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	rec := doMediaReq(t, mediaAuthed(srv, srv.handleOCRJob), http.MethodGet, "/v1/ocr/jobs/nope", "", mediaTestKey)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// fakePagesFetcher returns one scripted live pages reading.
type fakePagesFetcher struct {
	reading quota.Reading
	err     error
}

func (f *fakePagesFetcher) Provider() string { return f.reading.Provider }
func (f *fakePagesFetcher) Fetch(ctx context.Context) (quota.Reading, error) {
	return f.reading, f.err
}

// TestOCRSyncPayloadStripsGatewayFields: the sync OCR upstream payload
// carries {model, document} only — `provider` and `async` are gateway-only
// and never reach the upstream.
func TestOCRSyncPayloadStripsGatewayFields(t *testing.T) {
	eng := &mediaFakeEngine{fakeEngine: &fakeEngine{}, resp: &provider.MediaPassthroughResponse{Status: 200, Body: json.RawMessage(`{"pages":[{"index":0,"markdown":"# x"}],"model":"m"}`)}}
	srv := newTestServer(t, eng)
	body := `{"model":"mistral-ocr-latest","document":{"type":"document_url","document_url":"https://example.com/d.pdf"},"provider":"prov-x","async":false}`
	rec := doMediaReq(t, mediaAuthed(srv, srv.handleOCR), http.MethodPost, "/v1/ocr", body, mediaTestKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if eng.mediaCalls() != 1 {
		t.Fatalf("engine calls = %d, want 1", eng.mediaCalls())
	}
	got := string(eng.lastReq.Body)
	if strings.Contains(got, "provider") || strings.Contains(got, "async") {
		t.Fatalf("upstream body = %q, must not carry gateway-only fields", got)
	}
	if !strings.Contains(got, `"model":"mistral-ocr-latest"`) || !strings.Contains(got, `"document"`) {
		t.Fatalf("upstream body = %q, want model + document", got)
	}
	if eng.lastReq.ProviderID != "prov-x" {
		t.Errorf("provider = %q, want prov-x (body field selects the provider)", eng.lastReq.ProviderID)
	}
}

// TestOCRAsyncWithoutRunnerIs503: async OCR with no runner wired answers
// 503 honestly, never a silent synchronous 200.
func TestOCRAsyncWithoutRunnerIs503(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}) // no media capability: no runner
	rec := doMediaReq(t, mediaAuthed(srv, srv.handleOCR), http.MethodPost, "/v1/ocr",
		`{"model":"m","document":{"type":"document_url","document_url":"https://example.com/d.pdf"},"async":true}`, mediaTestKey)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
}

// TestOCRAsyncJobRoundTrip: async submission returns a job id, the job runs
// through the engine-backed executor, and polling reports running then the
// real result.
func TestOCRAsyncJobRoundTrip(t *testing.T) {
	eng := &mediaFakeEngine{fakeEngine: &fakeEngine{}, resp: &provider.MediaPassthroughResponse{Status: 200, Body: json.RawMessage(`{"pages":[{"index":0,"markdown":"# async"}],"model":"m"}`)}}
	srv := newTestServer(t, eng)
	body := `{"model":"m","document":{"type":"document_url","document_url":"https://example.com/d.pdf"},"async":true}`
	rec := doMediaReq(t, mediaAuthed(srv, srv.handleOCR), http.MethodPost, "/v1/ocr", body, mediaTestKey)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
	var accepted struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &accepted); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if accepted.ID == "" || !unguessable.MatchString(accepted.ID) {
		t.Fatalf("id = %q, want unguessable ocr-<hex>", accepted.ID)
	}
	if accepted.Status != "accepted" {
		t.Fatalf("status = %q, want accepted", accepted.Status)
	}

	var job struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Result *struct {
			Pages []struct {
				Index    int    `json:"index"`
				Markdown string `json:"markdown"`
			} `json:"pages"`
		} `json:"result"`
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r2 := doMediaReq(t, mediaAuthed(srv, srv.handleOCRJob), http.MethodGet, "/v1/ocr/jobs/"+accepted.ID, "", mediaTestKey)
		if r2.Code != http.StatusOK {
			t.Fatalf("poll status = %d, want 200", r2.Code)
		}
		if err := json.Unmarshal(r2.Body.Bytes(), &job); err != nil {
			t.Fatalf("decode poll: %v", err)
		}
		if job.Status == "succeeded" || job.Status == "failed" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if job.Status != "succeeded" {
		t.Fatalf("job status = %s, want succeeded", job.Status)
	}
	if job.Result == nil || len(job.Result.Pages) != 1 || job.Result.Pages[0].Markdown != "# async" {
		t.Errorf("job result = %+v, want one page '# async'", job.Result)
	}
	if eng.mediaCalls() != 1 {
		t.Fatalf("engine calls = %d, want exactly one upstream call", eng.mediaCalls())
	}
}

// TestOCRCrossKeyJobReadRefused: a job is readable only by the key that
// created it.
func TestOCRCrossKeyJobReadRefused(t *testing.T) {
	eng := &mediaFakeEngine{fakeEngine: &fakeEngine{}, resp: &provider.MediaPassthroughResponse{Status: 200, Body: json.RawMessage(`{"pages":[{"index":0,"markdown":"# x"}],"model":"m"}`)}}
	srv := newTestServer(t, eng, WithStaticKeys("key-a", "key-b"))
	body := `{"model":"m","document":{"type":"document_url","document_url":"https://example.com/d.pdf"},"async":true}`
	rec := doMediaReq(t, mediaAuthed(srv, srv.handleOCR), http.MethodPost, "/v1/ocr", body, "key-a")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("submit status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
	var accepted struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &accepted); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// Another key's poll is refused (the job's existence is not revealed).
	r2 := doMediaReq(t, mediaAuthed(srv, srv.handleOCRJob), http.MethodGet, "/v1/ocr/jobs/"+accepted.ID, "", "key-b")
	if r2.Code != http.StatusNotFound {
		t.Fatalf("cross-key poll status = %d, want 404", r2.Code)
	}
	// The creating key reads its own job.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r3 := doMediaReq(t, mediaAuthed(srv, srv.handleOCRJob), http.MethodGet, "/v1/ocr/jobs/"+accepted.ID, "", "key-a")
		if r3.Code != http.StatusOK {
			t.Fatalf("poll status = %d, want 200", r3.Code)
		}
		var job struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(r3.Body.Bytes(), &job); err != nil {
			t.Fatalf("decode poll: %v", err)
		}
		if job.Status == "succeeded" || job.Status == "failed" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestOCRPagesQuotaGateRefusedBeforeDial: a spent UnitPages allowance
// refuses OCR before any provider is dialled.
func TestOCRPagesQuotaGateRefusedBeforeDial(t *testing.T) {
	eng := &mediaFakeEngine{fakeEngine: &fakeEngine{}}
	svc := quota.NewService(nil, map[string]quota.Fetcher{
		"mistral": &fakePagesFetcher{reading: quota.Reading{Unit: quota.UnitPages, Remaining: 0, Limit: 10, Provider: "mistral"}},
	}, quota.NewCache(time.Minute, 0), nil)
	srv := newTestServer(t, eng, WithQuotaService(svc))
	rec := doMediaReq(t, mediaAuthed(srv, srv.handleOCR), http.MethodPost, "/v1/ocr",
		`{"model":"m","document":{"type":"document_url","document_url":"https://example.com/d.pdf"}}`, mediaTestKey)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429: %s", rec.Code, rec.Body.String())
	}
	if eng.mediaCalls() != 0 {
		t.Fatalf("engine calls = %d, want 0 (refused before dialling)", eng.mediaCalls())
	}
}

// TestOCRExtraOptionsReachUpstreamSyncAndAsync: provider-native OCR
// options beyond model/document reach the upstream in both the sync and
// async paths, and the document object is forwarded exactly once — the
// upstream body is {model, document, options...}, never the gateway
// envelope nested inside document (double-wrap), and gateway-only
// fields (provider, async) never reach the upstream.
func TestOCRExtraOptionsReachUpstreamSyncAndAsync(t *testing.T) {
	doc := `{"type":"document_url","document_url":"https://example.com/d.pdf"}`
	assertUpstream := func(t *testing.T, eng *mediaFakeEngine) {
		t.Helper()
		if eng.mediaCalls() != 1 {
			t.Fatalf("engine calls = %d, want 1", eng.mediaCalls())
		}
		var up map[string]json.RawMessage
		if err := json.Unmarshal(eng.lastReq.Body, &up); err != nil {
			t.Fatalf("upstream body %q is not a JSON object: %v", eng.lastReq.Body, err)
		}
		if got := string(up["document"]); got != doc {
			t.Errorf("upstream document = %s, want the original document object %s (no double-wrap)", got, doc)
		}
		if got := string(up["include_image_base64"]); got != "true" {
			t.Errorf("upstream include_image_base64 = %s, want true (extra options must reach the upstream)", got)
		}
		if got := string(up["model"]); got != `"m"` {
			t.Errorf("upstream model = %s, want \"m\"", got)
		}
		for _, gatewayOnly := range []string{"provider", "async"} {
			if _, ok := up[gatewayOnly]; ok {
				t.Errorf("upstream body carries gateway-only field %q: %s", gatewayOnly, eng.lastReq.Body)
			}
		}
	}
	resp := &provider.MediaPassthroughResponse{Status: 200, Body: json.RawMessage(`{"pages":[{"index":0,"markdown":"# x"}],"model":"m"}`)}

	t.Run("sync", func(t *testing.T) {
		eng := &mediaFakeEngine{fakeEngine: &fakeEngine{}, resp: resp}
		srv := newTestServer(t, eng)
		body := `{"model":"m","document":` + doc + `,"include_image_base64":true,"provider":"prov-x"}`
		rec := doMediaReq(t, mediaAuthed(srv, srv.handleOCR), http.MethodPost, "/v1/ocr", body, mediaTestKey)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		assertUpstream(t, eng)
	})

	t.Run("async", func(t *testing.T) {
		eng := &mediaFakeEngine{fakeEngine: &fakeEngine{}, resp: resp}
		srv := newTestServer(t, eng)
		body := `{"model":"m","document":` + doc + `,"include_image_base64":true,"async":true}`
		rec := doMediaReq(t, mediaAuthed(srv, srv.handleOCR), http.MethodPost, "/v1/ocr", body, mediaTestKey)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
		}
		var accepted struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &accepted); err != nil {
			t.Fatalf("decode: %v", err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			r2 := doMediaReq(t, mediaAuthed(srv, srv.handleOCRJob), http.MethodGet, "/v1/ocr/jobs/"+accepted.ID, "", mediaTestKey)
			if r2.Code != http.StatusOK {
				t.Fatalf("poll status = %d, want 200", r2.Code)
			}
			var job struct {
				Status string `json:"status"`
			}
			if err := json.Unmarshal(r2.Body.Bytes(), &job); err != nil {
				t.Fatalf("decode poll: %v", err)
			}
			if job.Status == "succeeded" {
				break
			}
			if job.Status == "failed" {
				t.Fatalf("job failed: %s", r2.Body.String())
			}
			time.Sleep(5 * time.Millisecond)
		}
		assertUpstream(t, eng)
	})
}

// unguessable matches the runner's job-id shape.
var unguessable = regexp.MustCompile(`^ocr-[0-9a-f]{48}$`)
