package main

// runEval is a short-lived CLI path, but it must not leave the SQLite
// file handles that openStack opened dangling: a leaked handle kept the
// data dir locked on Windows (and stopped an in-process eval test from
// cleaning up its temp home). The fix routes runEval through the same
// shutdown sync+close the serve path uses. The behavioural proof would
// need a live provider, so the seam is pinned against the source.

import (
	"os"
	"strings"
	"testing"
)

func TestRunEvalClosesPersistentCaches(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(string(src), "func runEval(")
	if i < 0 {
		t.Fatal("runEval not found in main.go")
	}
	body := string(src)[i:]
	if end := strings.Index(body, "\n}\n"); end > 0 {
		body = body[:end]
	}
	if !strings.Contains(body, "syncCachesOnShutdown(") {
		t.Fatal("runEval does not run the cache shutdown sync/close; the persistent cache handles openStack opened stay open (data dir stays locked)")
	}
}
