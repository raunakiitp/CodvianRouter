package server

import (
	"net/http"

	"github.com/raunakiitp/codvian-router/web"
)

// A9.5.1: serve the try-it explorer (web/tryit.html) from the router.
//
// The try-it page is a static, self-contained client embedded by the web
// package that sends every request back to the router it was served from,
// listing that router's own routes (api_reference_test.go keeps the
// page's embedded route list in lockstep with the guard table). It is a
// local-operator surface exactly like GET /dashboard: no data of its own,
// no secrets.
//
// It is mounted on the mux directly rather than through register(): the
// page is a static shell with no live data, so it needs no tier
// classification, and giving it a guard-table row would drag the
// generated docs (docs/API_REFERENCE.md, docs/llm.txt) and the checked-in
// fixture along for a page that exposes nothing. Headless mode still
// answers 404, mirroring the guard's /dashboard* behaviour.
func (s *Server) registerTryItRoute(mux *http.ServeMux) {
	mux.HandleFunc("GET /dashboard/tryit", s.handleTryIt)
}

// handleTryIt serves the embedded try-it explorer at GET /dashboard/tryit.
func (s *Server) handleTryIt(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.headless {
		writeError(w, http.StatusNotFound, "dashboard disabled in headless mode — this server serves the API only; run without --headless for the dashboard")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(web.TryItHTML)
}
