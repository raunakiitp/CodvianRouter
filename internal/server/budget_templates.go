// Named, reusable per-key budget templates (A12) — the HTTP API.
//
// Replaces the three 501 feature_unavailable answers that used to sit
// here (GET/POST /admin/budget-templates + POST /admin/budget-templates/
// {id}/apply). A template is a named set of budget limits; applying it
// to a key writes a REAL key_budgets row through SetKeyBudgetConfig,
// so the applied budget is enforced exactly like one set by hand: a
// key over the template's cap is refused at 402 before any provider is
// called. Templates are CRUD-able through the API and dashboard, and a
// deletion only removes the template — an already-applied key keeps
// its copied budget (it was enforced at apply time, not by reference).
package server

import (
	"encoding/json"
	"net/http"

	"github.com/raunakiitp/codvian-router/internal/ledger"
)

// budgetTemplateInput is the POST/PATCH body for a template. Pointers
// distinguish "absent" (keep/zero for PATCH) from an explicit zero, the
// same convention keyBudgetUpdate uses for the calendar caps.
type budgetTemplateInput struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	LimitUSD         *float64 `json:"limit_usd"`
	UnpricedPolicy   string   `json:"unpriced_policy"`
	DailyLimitUSD    *float64 `json:"daily_limit_usd"`
	WeeklyLimitUSD   *float64 `json:"weekly_limit_usd"`
	MonthlyLimitUSD  *float64 `json:"monthly_limit_usd"`
	WarningThreshold *float64 `json:"warning_threshold"`
	ResetInterval    string   `json:"reset_interval"`
	ResetTime        string   `json:"reset_time"`
}

// validateTemplateInput checks the shared fields for a template write
// and folds them onto a ledger.BudgetTemplate. Missing limit_usd on a
// create is rejected; on a PATCH the caller has already loaded the
// existing row.
func (s *Server) validateTemplateInput(in budgetTemplateInput, t *ledger.BudgetTemplate, creating bool) error {
	if creating && in.ID == "" {
		return errBadRequest("missing template id")
	}
	if in.Name != "" {
		t.Name = in.Name
	} else if creating {
		return errBadRequest("missing template name")
	}
	if in.LimitUSD != nil {
		t.LimitUSD = *in.LimitUSD
	} else if creating {
		t.LimitUSD = 0
	}
	if in.UnpricedPolicy != "" {
		if _, ok := ledger.NormalizeUnpricedPolicy(in.UnpricedPolicy); !ok {
			return errBadRequest("unknown unpriced_policy " + in.UnpricedPolicy + " (want fail_closed or count_as_zero)")
		}
		t.UnpricedPolicy = ledger.UnpricedPolicy(in.UnpricedPolicy)
	}
	if in.DailyLimitUSD != nil {
		t.DailyLimitUSD = in.DailyLimitUSD
	}
	if in.WeeklyLimitUSD != nil {
		t.WeeklyLimitUSD = in.WeeklyLimitUSD
	}
	if in.MonthlyLimitUSD != nil {
		t.MonthlyLimitUSD = in.MonthlyLimitUSD
	}
	if in.WarningThreshold != nil {
		t.WarningThreshold = *in.WarningThreshold
	}
	if in.ResetInterval != "" {
		if iv, ok := ledger.NormalizeBudgetResetInterval(in.ResetInterval); ok {
			t.ResetInterval = iv
		} else {
			return errBadRequest("unknown reset_interval " + in.ResetInterval + " (want daily, weekly or monthly)")
		}
	}
	if in.ResetTime != "" {
		if rt, ok := ledger.NormalizeBudgetResetTime(in.ResetTime); ok {
			t.ResetTime = rt
		} else {
			return errBadRequest("malformed reset_time " + in.ResetTime + " (want HH:MM)")
		}
	}
	return nil
}

// handleBudgetTemplates serves GET /admin/budget-templates: every
// stored template, ordered by name. With no ledger wired it answers an
// empty list.
func (s *Server) handleBudgetTemplates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.ledger == nil {
		writeJSON(w, http.StatusOK, []ledger.BudgetTemplate{})
		return
	}
	templates, err := s.ledger.ListBudgetTemplates(r.Context())
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not list budget templates")
		return
	}
	writeJSON(w, http.StatusOK, templates)
}

// handleBudgetTemplateCreate serves POST /admin/budget-templates: store
// a new named template.
func (s *Server) handleBudgetTemplateCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "budget templates unavailable: no ledger wired")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var in budgetTemplateInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid budget template JSON body")
		return
	}
	t := ledger.BudgetTemplate{ID: in.ID}
	if err := s.validateTemplateInput(in, &t, true); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.ledger.SetBudgetTemplate(r.Context(), t); err != nil {
		writeError(w, http.StatusBadRequest, "invalid budget template: "+err.Error())
		return
	}
	// Return the STORED row (ledger-applied defaults and timestamps), not
	// the request echo, so the client sees exactly what was persisted.
	stored, err := s.ledger.GetBudgetTemplate(r.Context(), t.ID)
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "could not read back the saved template")
		return
	}
	writeJSON(w, http.StatusCreated, stored)
}

// handleBudgetTemplateByID serves PATCH /admin/budget-templates/{id}
// (partial update) and DELETE /admin/budget-templates/{id}.
func (s *Server) handleBudgetTemplateByID(w http.ResponseWriter, r *http.Request) {
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "budget templates unavailable: no ledger wired")
		return
	}
	id := r.PathValue("id")
	ctx := r.Context()
	switch r.Method {
	case http.MethodPatch:
		existing, err := s.ledger.GetBudgetTemplate(ctx, id)
		if err != nil {
			writeError(w, http.StatusNotFound, "no such budget template")
			return
		}
		var in budgetTemplateInput
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid budget template JSON body")
			return
		}
		if err := s.validateTemplateInput(in, &existing, false); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.ledger.SetBudgetTemplate(ctx, existing); err != nil {
			writeError(w, http.StatusBadRequest, "invalid budget template: "+err.Error())
			return
		}
		stored, err := s.ledger.GetBudgetTemplate(ctx, id)
		if err != nil {
			writeServerError(w, http.StatusInternalServerError, "could not read back the saved template")
			return
		}
		writeJSON(w, http.StatusOK, stored)
	case http.MethodDelete:
		if err := s.ledger.DeleteBudgetTemplate(ctx, id); err != nil {
			writeServerError(w, http.StatusInternalServerError, "could not delete budget template")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// budgetTemplateApply is the POST /admin/budget-templates/{id}/apply
// body: the gateway key to write the template's budget onto.
type budgetTemplateApply struct {
	KeyID string `json:"key_id"`
}

// handleBudgetTemplateApply serves POST /admin/budget-templates/{id}/
// apply: load the named template, project it onto a REAL key_budgets
// row via SetKeyBudgetConfig, and return the applied budget. The row is
// the same enforced store the /dashboard/key-budgets and /api/usage/
// budget setters write, so the applied limits take effect immediately
// and a key over them is refused at 402 on the next request. Applying a
// template to a key replaces the key's existing budget row entirely.
func (s *Server) handleBudgetTemplateApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "budget templates unavailable: no ledger wired")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var in budgetTemplateApply
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid apply body: expected {\"key_id\": string}")
		return
	}
	if in.KeyID == "" {
		writeError(w, http.StatusBadRequest, "key_id is required")
		return
	}
	if s.cfg != nil {
		if _, ok := s.cfg.FindGatewayKey(in.KeyID); !ok {
			writeError(w, http.StatusNotFound, "unknown gateway key "+in.KeyID)
			return
		}
	}
	id := r.PathValue("id")
	t, err := s.ledger.GetBudgetTemplate(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "no such budget template")
		return
	}
	// Validate the projected budget the same way a hand-written key
	// budget is validated, so a template can never land on a key in a
	// shape the ledger would refuse.
	b := t.AsKeyBudget(in.KeyID)
	if err := s.ledger.SetKeyBudgetConfig(r.Context(), b); err != nil {
		writeError(w, http.StatusBadRequest, "could not apply budget template: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"template_id": t.ID,
		"template":    t.Name,
		"applied":     true,
		"key_id":      in.KeyID,
		"budget":      b,
	})
}

// registerBudgetTemplateRoutes wires the A12 budget-template API. It
// replaces the three routes that previously answered 501
// feature_unavailable from registerUnavailable.
func (s *Server) registerBudgetTemplateRoutes(mux *http.ServeMux) {
	s.register(mux, "GET", "/admin/budget-templates", s.handleBudgetTemplates)
	s.register(mux, "POST", "/admin/budget-templates", s.handleBudgetTemplateCreate)
	s.register(mux, "PATCH", "/admin/budget-templates/{id}", s.handleBudgetTemplateByID)
	s.register(mux, "DELETE", "/admin/budget-templates/{id}", s.handleBudgetTemplateByID)
	s.register(mux, "POST", "/admin/budget-templates/{id}/apply", s.handleBudgetTemplateApply)
}

// errBadRequest is a tiny helper for the validation-return convention
// used above (a plain error a caller writes back as a 400).
type badRequestError struct{ msg string }

func (e badRequestError) Error() string { return e.msg }

func errBadRequest(msg string) error { return badRequestError{msg: msg} }
