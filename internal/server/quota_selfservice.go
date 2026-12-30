// Self-service quota surface (G6).
//
// The operator-facing complement to the live quota fetchers: every
// value below is read from the SAME live quota service the zero-spend
// verifier uses, never from a static table. A provider with no live
// usage endpoint answers "unavailable" — the surface never invents a
// balance, and a failed live fetch is an error, never a zero.
//
// Routes:
//
//	GET   /v1/me/quota/{provider}      one provider's live reading
//	GET   /v1/me/usage                 every measurable provider's reading
//	PATCH /api/v1/me/quota/{provider}  consent to LEND unused quota
//	GET   /dashboard/quota/{provider}  operator page for one provider
//
// "Consented lending" is explicit: lend defaults to false, and the
// router never offers a provider's unused remainder to the shared pool
// until the operator turns it on. reserve is the amount the operator
// keeps back from lending.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/quota"
)

// quotaSurface is the live quota source the self-service routes read.
// *quota.Service satisfies it; a test may supply any implementation.
type quotaSurface interface {
	ReadingFor(ctx context.Context, providerID string) (quota.Reading, error)
	HasFetcher(providerID string) bool
	ProviderIDs() []string
	PagesRemaining(ctx context.Context, providerID string) (float64, bool)
}

// quotaConsent is one provider's lending consent.
type quotaConsent struct {
	// Lend reports that the operator consents to unused quota being
	// offered to the shared pool.
	Lend bool `json:"lend"`
	// Reserve is the amount (in the reading's unit) kept back and
	// never offered for lending.
	Reserve float64 `json:"reserve"`
	// UpdatedAt / UpdatedBy name the last change; zero / empty means
	// the provider has never been consented.
	UpdatedAt time.Time `json:"updated_at,omitempty"`
	UpdatedBy string    `json:"updated_by,omitempty"`
}

// WithQuotaService wires the live quota service the self-service
// surface reads. Without it the surface answers 503 — an unwired
// server must never report a quota it did not fetch.
func WithQuotaService(svc *quota.Service) Option {
	return func(s *Server) { s.quotaService = svc }
}

// quotaReadingJSON is the wire shape of one live reading.
type quotaReadingJSON struct {
	Unit      string  `json:"unit"`
	Remaining float64 `json:"remaining"`
	Limit     float64 `json:"limit"`
	Fraction  float64 `json:"fraction"`
	Free      bool    `json:"free"`
	ResetAt   string  `json:"reset_at,omitempty"`
	FetchedAt string  `json:"fetched_at,omitempty"`
	Source    string  `json:"source"`
	Banked    float64 `json:"banked,omitempty"`
	Rollover  bool    `json:"rollover,omitempty"`
}

func quotaReadingToJSON(r quota.Reading) quotaReadingJSON {
	out := quotaReadingJSON{
		Unit:      string(r.Unit),
		Remaining: r.Remaining,
		Limit:     r.Limit,
		Fraction:  r.Fraction,
		Free:      r.Free,
		Source:    r.Source,
		Banked:    r.Banked,
		Rollover:  r.Rollover,
	}
	if !r.ResetAt.IsZero() {
		out.ResetAt = r.ResetAt.UTC().Format(time.RFC3339)
	}
	if !r.FetchedAt.IsZero() {
		out.FetchedAt = r.FetchedAt.UTC().Format(time.RFC3339)
	}
	return out
}

// meQuotaResponse is GET /v1/me/quota/{provider}.
type meQuotaResponse struct {
	Provider string           `json:"provider"`
	Reading  quotaReadingJSON `json:"reading"`
	Consent  quotaConsent     `json:"consent"`
}

// meUsageProvider is one row of GET /v1/me/usage.
type meUsageProvider struct {
	Provider string            `json:"provider"`
	Status   string            `json:"status"` // "live" | "unavailable"
	Reading  *quotaReadingJSON `json:"reading,omitempty"`
	Error    string            `json:"error,omitempty"`
	Consent  quotaConsent      `json:"consent"`
}

// meUsageResponse is GET /v1/me/usage.
type meUsageResponse struct {
	Providers []meUsageProvider `json:"providers"`
	Summary   struct {
		Providers       int `json:"providers"`
		Live            int `json:"live"`
		Unavailable     int `json:"unavailable"`
		ConsentedToLend int `json:"consented_to_lend"`
	} `json:"summary"`
}

// handleMyQuotaProvider serves GET /v1/me/quota/{provider}: the live
// reading for one provider plus the operator's lending consent.
func (s *Server) handleMyQuotaProvider(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	provider := strings.TrimSpace(r.PathValue("provider"))
	if provider == "" {
		writeError(w, http.StatusBadRequest, "provider is required")
		return
	}
	if s.quotaService == nil {
		writeError(w, http.StatusServiceUnavailable, "live quota service is not wired on this server")
		return
	}
	reading, err := s.quotaService.ReadingFor(r.Context(), provider)
	if err != nil {
		if errors.Is(err, quota.ErrNoFetcher) {
			writeError(w, http.StatusNotFound, "provider "+provider+" publishes no live usage endpoint, so its quota is unknown")
			return
		}
		writeError(w, http.StatusBadGateway, "live quota fetch failed for "+provider+": "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, meQuotaResponse{
		Provider: provider,
		Reading:  quotaReadingToJSON(reading),
		Consent:  s.quotaConsentFor(provider),
	})
}

// handleMyUsage serves GET /v1/me/usage: one row per provider with a
// live fetcher, each carrying the live reading or an explicit
// "unavailable" state. Unknown providers are listed nowhere — the
// list is always the live set, never a static registry.
func (s *Server) handleMyUsage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.quotaService == nil {
		writeError(w, http.StatusServiceUnavailable, "live quota service is not wired on this server")
		return
	}
	ids := append([]string(nil), s.quotaService.ProviderIDs()...)
	sort.Strings(ids)
	out := meUsageResponse{Providers: make([]meUsageProvider, 0, len(ids))}
	for _, id := range ids {
		row := meUsageProvider{Provider: id, Consent: s.quotaConsentFor(id)}
		reading, err := s.quotaService.ReadingFor(r.Context(), id)
		if err != nil {
			row.Status = "unavailable"
			row.Error = err.Error()
			out.Summary.Unavailable++
		} else {
			js := quotaReadingToJSON(reading)
			row.Status = "live"
			row.Reading = &js
			out.Summary.Live++
		}
		if row.Consent.Lend {
			out.Summary.ConsentedToLend++
		}
		out.Providers = append(out.Providers, row)
	}
	out.Summary.Providers = len(out.Providers)
	writeJSON(w, http.StatusOK, out)
}

// handleMyQuotaConsent serves PATCH /api/v1/me/quota/{provider}: the
// operator records (or clears) consent to lend this provider's unused
// quota, with an optional reserve. The live reading is returned beside
// the consent so the caller sees exactly what would be lent.
func (s *Server) handleMyQuotaConsent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	provider := strings.TrimSpace(r.PathValue("provider"))
	if provider == "" {
		writeError(w, http.StatusBadRequest, "provider is required")
		return
	}
	if s.quotaService == nil {
		writeError(w, http.StatusServiceUnavailable, "live quota service is not wired on this server")
		return
	}
	if !s.quotaService.HasFetcher(provider) {
		writeError(w, http.StatusNotFound, "provider "+provider+" publishes no live usage endpoint, so there is nothing to lend")
		return
	}
	var body struct {
		Lend    *bool    `json:"lend"`
		Reserve *float64 `json:"reserve"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid consent body: expected {\"lend\": bool, \"reserve\": number}")
		return
	}
	if body.Lend == nil && body.Reserve == nil {
		writeError(w, http.StatusBadRequest, "nothing to update: set lend and/or reserve")
		return
	}
	consent := s.quotaConsentFor(provider)
	if body.Lend != nil {
		consent.Lend = *body.Lend
	}
	if body.Reserve != nil {
		if *body.Reserve < 0 {
			writeError(w, http.StatusBadRequest, "reserve must be zero or greater")
			return
		}
		consent.Reserve = *body.Reserve
	}
	consent.UpdatedAt = time.Now().UTC()
	consent.UpdatedBy = s.callerKeyID(r)
	s.setQuotaConsent(provider, consent)

	reading, err := s.quotaService.ReadingFor(r.Context(), provider)
	if err != nil {
		writeError(w, http.StatusBadGateway, "consent recorded, but the live quota fetch failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, meQuotaResponse{
		Provider: provider,
		Reading:  quotaReadingToJSON(reading),
		Consent:  consent,
	})
}

// handleQuotaProviderPage serves GET /dashboard/quota/{provider}: a
// self-contained operator page rendering the live reading and the
// lending consent form. The page carries no key and stores nothing;
// the PATCH call takes the operator key typed into the page.
func (s *Server) handleQuotaProviderPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	provider := strings.TrimSpace(r.PathValue("provider"))
	if provider == "" {
		writeError(w, http.StatusBadRequest, "provider is required")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if s.quotaService == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(quotaPageShell(provider, "Live quota service is not wired on this server.", nil, quotaConsent{})))
		return
	}
	reading, err := s.quotaService.ReadingFor(r.Context(), provider)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, quota.ErrNoFetcher) {
			status = http.StatusNotFound
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(quotaPageShell(provider, err.Error(), nil, s.quotaConsentFor(provider))))
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(quotaPageShell(provider, "", &reading, s.quotaConsentFor(provider))))
}

// quotaPageShell renders the standalone page. Only the provider id and
// the live reading are interpolated; everything is HTML-escaped.
func quotaPageShell(provider, problem string, reading *quota.Reading, consent quotaConsent) string {
	var b strings.Builder
	esc := html.EscapeString
	b.WriteString("<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">")
	b.WriteString("<title>Codvian — quota · " + esc(provider) + "</title>")
	b.WriteString("<style>body{font-family:system-ui,Segoe UI,sans-serif;background:#0b0d10;color:#e6e8eb;margin:0;padding:32px}")
	b.WriteString("main{max-width:720px;margin:0 auto}h1{font-size:20px;margin:0 0 4px}.muted{color:#8b929c;font-size:13px}")
	b.WriteString(".card{background:#14181d;border:1px solid #232a31;border-radius:10px;padding:18px;margin:18px 0}")
	b.WriteString("dl{display:grid;grid-template-columns:180px 1fr;gap:8px 12px;margin:0}dt{color:#8b929c}dd{margin:0;font-variant-numeric:tabular-nums}")
	b.WriteString("code{background:#0b0d10;padding:1px 5px;border-radius:4px;font-size:12px}")
	b.WriteString("input{background:#0b0d10;color:#e6e8eb;border:1px solid #2b333c;border-radius:6px;padding:6px 8px}")
	b.WriteString("button{background:#2d6cdf;color:#fff;border:0;border-radius:6px;padding:6px 12px;cursor:pointer}")
	b.WriteString(".err{color:#ff8f8f}#out{white-space:pre-wrap;font-size:12px;color:#8b929c;margin-top:10px}</style></head><body><main>")
	b.WriteString("<h1>Codvian quota · " + esc(provider) + "</h1>")
	b.WriteString("<div class=\"muted\">Every value on this page is the live reading from the provider's own usage endpoint. A provider with no such endpoint shows unavailable, never a made-up balance.</div>")
	b.WriteString("<div class=\"card\">")
	if problem != "" {
		b.WriteString("<div class=\"err\">" + esc(problem) + "</div>")
	} else if reading != nil {
		frac := "unknown (the provider publishes no limit)"
		if reading.Fraction >= 0 {
			frac = fmt.Sprintf("%.1f%%", reading.Fraction*100)
		}
		reset := "not published"
		if !reading.ResetAt.IsZero() {
			reset = reading.ResetAt.UTC().Format(time.RFC3339)
		}
		b.WriteString("<dl>")
		b.WriteString("<dt>unit</dt><dd>" + esc(orDash(string(reading.Unit))) + "</dd>")
		b.WriteString("<dt>remaining</dt><dd>" + fmt.Sprintf("%g", reading.Remaining) + "</dd>")
		b.WriteString("<dt>limit</dt><dd>" + fmt.Sprintf("%g", reading.Limit) + "</dd>")
		b.WriteString("<dt>fraction</dt><dd>" + esc(frac) + "</dd>")
		b.WriteString("<dt>free allowance</dt><dd>" + fmt.Sprintf("%t", reading.Free) + "</dd>")
		b.WriteString("<dt>reset at</dt><dd>" + esc(reset) + "</dd>")
		b.WriteString("<dt>source</dt><dd><code>" + esc(reading.Source) + "</code></dd>")
		b.WriteString("</dl>")
	}
	b.WriteString("</div>")
	b.WriteString("<div class=\"card\"><h1 style=\"font-size:16px\">Consented lending</h1>")
	b.WriteString("<div class=\"muted\">Off by default. When on, the router may offer the remaining quota above the reserve to the shared pool.</div>")
	lendChecked := ""
	if consent.Lend {
		lendChecked = " checked"
	}
	b.WriteString("<p><label><input id=\"lend\" type=\"checkbox\"" + lendChecked + "> lend unused quota</label></p>")
	b.WriteString("<p><label>reserve <input id=\"reserve\" type=\"number\" min=\"0\" step=\"any\" value=\"" + fmt.Sprintf("%g", consent.Reserve) + "\"></label></p>")
	b.WriteString("<p><input id=\"key\" type=\"password\" placeholder=\"operator key (admin scope)\" size=\"38\"> <button id=\"save\" type=\"button\">Save consent</button></p>")
	b.WriteString("<div id=\"out\"></div></div>")
	b.WriteString("<script>(function(){var p=" + jsString(provider) + ";")
	b.WriteString("document.getElementById('save').onclick=function(){")
	b.WriteString("var body={lend:document.getElementById('lend').checked,reserve:Number(document.getElementById('reserve').value||0)};")
	b.WriteString("fetch('/api/v1/me/quota/'+encodeURIComponent(p),{method:'PATCH',headers:{'Content-Type':'application/json','Authorization':'Bearer '+document.getElementById('key').value},body:JSON.stringify(body)})")
	b.WriteString(".then(function(r){return r.text().then(function(t){document.getElementById('out').textContent=r.status+' '+t;});})")
	b.WriteString(".catch(function(e){document.getElementById('out').textContent=String(e);});};})();</script>")
	b.WriteString("</main></body></html>")
	return b.String()
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// jsString quotes a string for safe embedding in a script literal.
func jsString(s string) string {
	r := strings.NewReplacer("\\", "\\\\", "'", "\\'", "\n", "\\n", "\r", "\\r", "</", "<\\/")
	return "'" + r.Replace(s) + "'"
}

// quotaConsentFor returns the recorded consent for a provider.
func (s *Server) quotaConsentFor(provider string) quotaConsent {
	s.quotaConsentMu.Lock()
	defer s.quotaConsentMu.Unlock()
	return s.quotaConsent[provider]
}

// setQuotaConsent records consent for a provider.
func (s *Server) setQuotaConsent(provider string, c quotaConsent) {
	s.quotaConsentMu.Lock()
	defer s.quotaConsentMu.Unlock()
	if s.quotaConsent == nil {
		s.quotaConsent = map[string]quotaConsent{}
	}
	s.quotaConsent[provider] = c
}
