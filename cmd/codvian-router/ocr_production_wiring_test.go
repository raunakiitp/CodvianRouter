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

	var label, shedder bool
	for _, ln := range strings.Split(string(data), "\n") {
		code := strings.TrimSpace(ln)
		if code == "" || strings.HasPrefix(code, "//") {
			continue
		}
		if strings.Contains(code, "server.WithModelProviderLabel()") {
			label = true
		}
		if strings.Contains(code, "server.WithLoadShedder(loadshed.NewShedder(&loadshed.HostProber{}") {
			shedder = true
		}
	}
	if !label {
		t.Fatal("production main.go never passes server.WithModelProviderLabel() — the /v1/models provider label is not wired into production")
	}
	if !shedder {
		t.Fatal("production main.go never passes server.WithLoadShedder(loadshed.NewShedder(&loadshed.HostProber{}, ...) — host load shedding is not wired into production")
	}
}
