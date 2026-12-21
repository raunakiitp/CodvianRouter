package main

// Lane B5 production wiring regression: the WebExecClientFactory must
// be installed on the provider registry BEFORE any upstream client is
// built, so WebCookie catalog origins resolve to webexec-backed clients
// through the server's session store. If this call is ever removed from
// main.go, WebCookie origins fall through to the base factory and
// execute as plain HTTP instead of through the webexec harness.
//
// Bite proof: neutralizing the InstallWebExecClientFactoryFromConfig
// call makes this test fail; restoring it makes the test pass.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestProductionMainWiresWebExecClientFactory(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate this test file")
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(thisFile), "main.go"))
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}

	var installed bool
	for _, ln := range strings.Split(string(data), "\n") {
		code := strings.TrimSpace(ln)
		if code == "" || strings.HasPrefix(code, "//") {
			continue
		}
		if strings.Contains(code, "InstallWebExecClientFactoryFromConfig(") {
			installed = true
		}
	}

	if !installed {
		t.Fatal("production main.go never calls InstallWebExecClientFactoryFromConfig — the WebExecClientFactory wrapper is not installed on the provider registry before startup clients are built")
	}
}
