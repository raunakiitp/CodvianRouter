package main

// Call-site guard for the D14 production wiring: the provider label on
// GET /v1/models and the host load shedder must be opted into by the
// production server construction in main.go, not only exercised from
// tests. If either option is dropped from the server.New call, the
// feature is built but unwired in production and this test fails.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/loadshed"
)

func TestProductionMainWiresProviderLabelAndLoadShedder(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate this test file")
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(thisFile), "main.go"))
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}

	var label, shedder, prober bool
	for _, ln := range strings.Split(string(data), "\n") {
		code := strings.TrimSpace(ln)
		if code == "" || strings.HasPrefix(code, "//") {
			continue
		}
		if strings.Contains(code, "server.WithModelProviderLabel()") {
			label = true
		}
		if strings.Contains(code, "server.WithLoadShedder(productionLoadShedder())") {
			shedder = true
		}
		if strings.Contains(code, "loadshed.NewShedder(&loadshed.HostProber{}") {
			prober = true
		}
	}
	if !label {
		t.Fatal("production main.go never passes server.WithModelProviderLabel() — the /v1/models provider label is not wired into production")
	}
	if !shedder {
		t.Fatal("production main.go never passes server.WithLoadShedder(productionLoadShedder()) — host load shedding is not wired into production")
	}
	if !prober {
		t.Fatal("productionLoadShedder never constructs loadshed.NewShedder(&loadshed.HostProber{}, ...) — the production shedder has no real host signal")
	}
}

// TestProductionLoadShedderEnvOptOut pins the operator opt-out:
// CODVIAN_ROUTER_DISABLE_LOADSHED builds a fail-open shedder that
// admits every priority, and unset/anything-else keeps shedding on.
func TestProductionLoadShedderEnvOptOut(t *testing.T) {
	for _, v := range []string{"1", "true", "YES", " on "} {
		t.Setenv("CODVIAN_ROUTER_DISABLE_LOADSHED", v)
		if !loadShedDisabled() {
			t.Fatalf("loadShedDisabled() = false for %q, want true", v)
		}
		if !productionLoadShedder().MayAdmit(loadshed.PriorityLow) {
			t.Fatalf("opted-out shedder shed PriorityLow for %q, want fail-open admit", v)
		}
	}
	for _, v := range []string{"", "0", "false", "off"} {
		t.Setenv("CODVIAN_ROUTER_DISABLE_LOADSHED", v)
		if loadShedDisabled() {
			t.Fatalf("loadShedDisabled() = true for %q, want false (shedding stays on)", v)
		}
	}
}
