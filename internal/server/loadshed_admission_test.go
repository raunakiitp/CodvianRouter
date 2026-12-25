package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/loadshed"
)

// pressureProber is a scripted host signal for the admission test.
type pressureProber struct {
	sig atomic.Value // holds loadshed.Signal
}

func (p *pressureProber) Probe() (loadshed.Signal, error) {
	return p.sig.Load().(loadshed.Signal), nil
}

func (p *pressureProber) set(sig loadshed.Signal) { p.sig.Store(sig) }

// TestPreBodyAdmissionShedsUnderHostPressure: under host pressure pre-body
// admission refuses default-priority traffic with 503 before any body is
// read or provider is dialled; with no pressure it admits.
func TestPreBodyAdmissionShedsUnderHostPressure(t *testing.T) {
	prober := &pressureProber{}
	prober.set(loadshed.Signal{CPU: 0.95, Memory: 0.1}) // CPU pressure
	srv := newTestServer(t, &fakeEngine{}, WithLoadShedder(loadshed.NewShedder(prober, 0.8, 0.9, loadshed.PriorityHigh, 10*time.Millisecond)))

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+mediaTestKey)
	rec := httptest.NewRecorder()
	if refused := srv.preBodyAdmission(rec, req); !refused {
		t.Fatalf("preBodyAdmission = false, want true (refused under pressure)")
	}
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 under host pressure", rec.Code)
	}

	// Pressure lifted: shedder caches its reading for cacheTTL, so wait it
	// out, then admission must pass with nothing written.
	time.Sleep(20 * time.Millisecond)
	prober.set(loadshed.Signal{CPU: 0.2, Memory: 0.3})
	rec2 := httptest.NewRecorder()
	if refused := srv.preBodyAdmission(rec2, req); refused {
		t.Fatalf("preBodyAdmission = true, want false (admitted with no pressure)")
	}
	if rec2.Body.Len() != 0 {
		t.Fatalf("admitted request wrote %d bytes, want none", rec2.Body.Len())
	}
}

// TestPreBodyAdmissionNilShedderFailOpen: with no shedder wired, admission
// never refuses on load.
func TestPreBodyAdmissionNilShedderFailOpen(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+mediaTestKey)
	rec := httptest.NewRecorder()
	if refused := srv.preBodyAdmission(rec, req); refused {
		t.Fatalf("preBodyAdmission = true with nil shedder, want false (fail open)")
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("admitted request wrote %d bytes, want none", rec.Body.Len())
	}
}
