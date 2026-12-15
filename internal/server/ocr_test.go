package server

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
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
