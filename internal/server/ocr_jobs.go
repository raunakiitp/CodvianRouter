package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/ocr"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// engineOCRExecutor adapts the engine's media passthrough (the real
// provider client, real key, real upstream) to the ocr.Executor interface.
// It sends the provider-native OCR body verbatim and returns the real
// response — never an invented transcript.
type engineOCRExecutor struct {
	ee mediaVerifyEngine
}

func (e engineOCRExecutor) ExecuteOCR(ctx context.Context, req ocr.Request) (*ocr.Result, error) {
	resp, err := e.ee.MediaPassthrough(ctx, provider.MediaPassthroughRequest{
		ProviderID: req.Provider,
		Model:      req.Model,
		Endpoint:   provider.EndpointOCR,
		Method:     http.MethodPost,
		Path:       "ocr",
		Body:       req.Document,
	})
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("ocr: engine returned no response")
	}
	out := &ocr.Result{ProviderID: req.Provider, Model: req.Model, Raw: resp.Body}
	// Many OCR providers (Mistral among them) return {pages, model}.
	// Parse the common shape into the gateway's common result so poll
	// results are useful; anything else stays verbatim in Raw.
	var parsed struct {
		Pages []struct {
			Index    int    `json:"index"`
			Markdown string `json:"markdown"`
		} `json:"pages"`
		Model string `json:"model"`
	}
	if err := json.Unmarshal(resp.Body, &parsed); err == nil && len(parsed.Pages) > 0 {
		out.Pages = make([]ocr.Page, 0, len(parsed.Pages))
		for _, p := range parsed.Pages {
			out.Pages = append(out.Pages, ocr.Page{Index: p.Index, Markdown: p.Markdown})
		}
		out.Text = out.Concatenate()
	}
	return out, nil
}

// handleOCRJob serves GET /v1/ocr/jobs/{id}: polls an async OCR job.
// Terminal jobs carry their real result (or real error); in-flight jobs
// report accepted/running. Unknown ids answer 404.
func (s *Server) handleOCRJob(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/v1/ocr/jobs/")
	if id == "" || strings.Contains(id, "/") {
		writeError(w, http.StatusNotFound, "unknown ocr job")
		return
	}
	if s.ocrRunner == nil {
		writeError(w, http.StatusServiceUnavailable, "ocr async jobs are not available on this server")
		return
	}
	job, ok := s.ocrRunner.Poll(id)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown ocr job")
		return
	}
	writeJSON(w, http.StatusOK, job)
}
