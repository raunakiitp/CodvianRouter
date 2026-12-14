package main

import (
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

// G11 wiring: the shipped binary installs the subscription
// session-limit tracker on the serving engine. Before this, the
// tracker existed with no production caller, so it was nil in the
// binary and the credential filter silently no-opped.
func TestInstallSessionLimitsWiresTheTracker(t *testing.T) {
	eng := router.NewEngine(map[string]provider.Client{"p": nil}, nil, router.Config{HedgeDelay: -1})
	if eng.SessionLimitsInstalled() {
		t.Fatal("a freshly built engine already reports an installed tracker; the probe cannot distinguish the wiring")
	}
	tracker := installSessionLimits(eng)
	if tracker == nil {
		t.Fatal("installSessionLimits returned no tracker")
	}
	if !eng.SessionLimitsInstalled() {
		t.Fatal("the serving engine does not carry the tracker after installation")
	}
	// The installed instance is the one the engine records into and
	// filters with: a recorded exclusion is visible through it.
	tracker.RecordLimit("p", "k", time.Now().Add(time.Hour))
	if _, excluded := tracker.ResetTime("p", "k", time.Now()); !excluded {
		t.Fatal("the installed tracker does not report the exclusion it recorded")
	}
	if installSessionLimits(nil) != nil {
		t.Fatal("installSessionLimits(nil) must return nil")
	}
}
