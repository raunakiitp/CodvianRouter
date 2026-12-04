package main

// A10.1 item 10 - update: the real HOSTED release URLs are
// constructed correctly even though the repository has no published
// release yet. The default API base and download base are asserted
// character-for-character; the "no release exists" path is proven
// against a local mock that answers exactly like GitHub does for a
// repository with no releases, and through the real CLI entry.
//
// HONEST LIMITATION (recorded in the lane report): the remote update
// path has NEVER run against a real published release — no release
// exists on the repository — so everything proven here is the URL
// construction and the no-release classification, not a live update.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/release"
)

// TestUpdateHostedURLsAreReal pins the production URLs the updater
// would hit: no environment override, the real GitHub API host and
// the real release download path for the project's repository.
func TestUpdateHostedURLsAreReal(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_UPDATE_API_BASE_URL", "")
	t.Setenv("CODVIAN_ROUTER_UPDATE_DOWNLOAD_BASE_URL", "")

	if got := updateAPIBase(); got != "https://api.github.com" {
		t.Errorf("updateAPIBase() = %q, want the real GitHub API host", got)
	}
	want := "https://github.com/" + release.DefaultRepo + "/releases/download/" + "v1.2.3"
	if got := updateDownloadBase("v1.2.3"); got != want {
		t.Errorf("updateDownloadBase(v1.2.3) = %q, want %q", got, want)
	}
	// The repository is the project's own — the URL must point at it,
	// not at a placeholder.
	if !strings.Contains(want, release.DefaultRepo) || release.DefaultRepo == "" {
		t.Errorf("download URL %q does not point at the project repository %q", want, release.DefaultRepo)
	}
}

// TestUpdateHostedURLsHonourOverrides: the testing-only overrides
// replace the host and always keep the /<tag> suffix shape.
func TestUpdateHostedURLsHonourOverrides(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_UPDATE_API_BASE_URL", "http://127.0.0.1:1234/")
	if got := updateAPIBase(); got != "http://127.0.0.1:1234" {
		t.Errorf("updateAPIBase() with override = %q, want the trailing slash trimmed", got)
	}
	t.Setenv("CODVIAN_ROUTER_UPDATE_DOWNLOAD_BASE_URL", "http://127.0.0.1:1234/")
	if got := updateDownloadBase("v9.9.9"); got != "http://127.0.0.1:1234/v9.9.9" {
		t.Errorf("updateDownloadBase(v9.9.9) with override = %q, want host + /tag", got)
	}
}

// TestUpdateNoPublishedRelease: a repository that exists but has no
// release (GitHub: 404 on releases/latest, 200 on the repo) is
// classified as "no published release", never a guessed tag — proven
// both at resolveLatestTag and through the real CLI entry.
func TestUpdateNoPublishedRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/releases/latest"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		case strings.HasSuffix(r.URL.Path, "/"+release.DefaultRepo):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"full_name":"` + release.DefaultRepo + `"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	_, err := resolveLatestTag(srv.URL, srv.Client())
	if err == nil || !strings.Contains(err.Error(), "has no published release") {
		t.Fatalf("resolveLatestTag on a repo with no release = %v, want the honest no-release error", err)
	}

	// Through the real CLI entry.
	t.Setenv("CODVIAN_ROUTER_UPDATE_API_BASE_URL", srv.URL)
	var code int
	var errOut string
	_, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"update", "--check"})
	})
	if code != 1 {
		t.Fatalf("update --check with no published release exit = %d, want 1 (stderr %q)", code, errOut)
	}
	if !strings.Contains(errOut, "has no published release") {
		t.Errorf("update --check stderr %q is not the honest no-release message", errOut)
	}
}
