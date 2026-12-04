package main

// A10.1 item 2 - eval, through the REAL CLI entry (run()):
// `eval --model MODEL` smoke-evaluates the live engine (health probe,
// then the built-in smoke cases) and exits 1 when any case fails.
// The upstream is a local httptest mock provider - no real provider
// is ever contacted and no real spend happens.
//
// The eval runs in a helper SUBPROCESS (the test binary re-invoking
// itself) because runEval builds the full openStack and the reasoning
// cache's SQLite handle stays open for the process lifetime; an
// in-process test on Windows could then never clean its temp HOME.
// The subprocess exits, releasing the handle, and the parent asserts
// on the recorded exit code and output — the exit codes are thus
// proven through a real process exit, which is exactly what the CLI
// operator sees.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// a10MockProvider is a minimal OpenAI-wire upstream: a model list and
// a chat completions endpoint that always answers with the given
// content, whatever the prompt (including the empty-prompt smoke
// case, which the mock accepts so all three smoke cases can pass).
func a10MockProvider(content string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"mock-model"}]}`))
		case "/v1/chat/completions":
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"` + content + `"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

// Env vars the parent uses to drive the helper subprocess.
const (
	a10EnvMockURL   = "CODVIAN_ROUTER_A10_EVAL_MOCK_URL"
	a10EnvResult    = "CODVIAN_ROUTER_A10_EVAL_RESULT"
	a10EnvEvalModel = "CODVIAN_ROUTER_A10_EVAL_MODEL"
)

// a10EvalResult is what the helper records for the parent.
type a10EvalResult struct {
	Code   int    `json:"code"`
	Stdout string `json:"stdout"`
}

// TestA10EvalHelperProcess is only run as a subprocess (its parent
// filters it with -test.run=TestA10EvalHelperProcess$); it performs
// the full real CLI sequence: init, provider add-catalog against the
// mock, then `eval --model MODEL` through run().
func TestA10EvalHelperProcess(t *testing.T) {
	mockURL := os.Getenv(a10EnvMockURL)
	if mockURL == "" {
		t.Skip("eval helper: only run as a subprocess of the eval tests")
	}
	// Manual temp HOME (not t.TempDir): the helper leaks the reasoning
	// cache handle until process exit, so the parent removes the dir
	// after the subprocess has exited.
	home, err := os.MkdirTemp("", "a10-eval-home-*")
	if err != nil {
		t.Fatalf("MkdirTemp home: %v", err)
	}
	resultPath := os.Getenv(a10EnvResult)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AppData", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	var code int
	var out string
	out, _ = a10CaptureOutput(t, func() {
		if c := run([]string{"init"}); c != 0 {
			code = 90 + c
			return
		}
		if c := run([]string{"provider", "add-catalog", "fireworks", "fw-test-key",
			"--endpoint", "chat", "--variant", "alt-header", "--base-url", mockURL}); c != 0 {
			code = 80 + c
			return
		}
		code = run([]string{"--model", os.Getenv(a10EnvEvalModel), "eval"})
	})
	res := a10EvalResult{Code: code, Stdout: out}
	data, _ := json.Marshal(res)
	if err := os.WriteFile(resultPath, data, 0o600); err != nil {
		t.Fatalf("WriteFile result: %v", err)
	}
}

// a10RunEvalSubprocess re-invokes the test binary as the eval helper
// and returns the recorded exit code and stdout of the eval run.
func a10RunEvalSubprocess(t *testing.T, mockURL, model string) a10EvalResult {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	resultPath := filepath.Join(t.TempDir(), "eval-result.json")
	home, err := os.MkdirTemp("", "a10-eval-home-*")
	if err != nil {
		t.Fatalf("MkdirTemp home: %v", err)
	}
	// The subprocess holds the reasoning cache SQLite handle until it
	// exits; only after Wait may the home dir be removed.
	defer os.RemoveAll(home)
	cmd := exec.Command(self, "-test.run=TestA10EvalHelperProcess$", "-test.timeout=120s")
	cmd.Env = append(os.Environ(),
		a10EnvMockURL+"="+mockURL,
		a10EnvResult+"="+resultPath,
		a10EnvEvalModel+"="+model,
		"CODVIAN_ROUTER_ALLOW_PRIVATE_ENDPOINTS=1",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("eval helper subprocess failed: %v\n%s", err, output)
	}
	data, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatalf("helper wrote no result file: %v\nhelper output:\n%s", err, output)
	}
	var res a10EvalResult
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatalf("bad result file %q: %v", data, err)
	}
	return res
}

// TestRunEvalHappyPathExitsZero: every smoke case passes against a
// mock that answers "hello Paris", so eval exits 0 and reports the
// full pass count.
func TestRunEvalHappyPathExitsZero(t *testing.T) {
	mock := a10MockProvider("hello Paris")
	defer mock.Close()
	res := a10RunEvalSubprocess(t, mock.URL, "mock-model")
	if res.Code != 0 {
		t.Fatalf("eval happy path exit = %d, want 0 (stdout %q)", res.Code, res.Stdout)
	}
	if !strings.Contains(res.Stdout, "3/3 passed") {
		t.Errorf("eval stdout %q does not report 3/3 passed", res.Stdout)
	}
	if strings.Contains(res.Stdout, "[FAIL]") {
		t.Errorf("eval happy path stdout %q contains a FAIL line", res.Stdout)
	}
}

// TestRunEvalAnyFailureExitsOne: a mock that never says "hello" or
// "Paris" fails the greeting and capital cases (the empty-prompt case
// still passes - no expectation), and eval exits 1 naming the failed
// cases.
func TestRunEvalAnyFailureExitsOne(t *testing.T) {
	mock := a10MockProvider("utterly unrelated reply")
	defer mock.Close()
	res := a10RunEvalSubprocess(t, mock.URL, "mock-model")
	if res.Code != 1 {
		t.Fatalf("eval with failing cases exit = %d, want 1 (stdout %q)", res.Code, res.Stdout)
	}
	if !strings.Contains(res.Stdout, "[FAIL] smoke-greeting") || !strings.Contains(res.Stdout, "[FAIL] smoke-capital") {
		t.Errorf("eval stdout %q does not name the failed smoke cases", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "1/3 passed") {
		t.Errorf("eval stdout %q does not report 1/3 passed", res.Stdout)
	}
}

// TestRunEvalRequiresModel: the usage gate is enforced through the
// real entry too (exit 2 before any engine is built).
func TestRunEvalRequiresModel(t *testing.T) {
	isolateUserDirs(t)
	var code int
	_, errOut := a10CaptureOutput(t, func() {
		code = run([]string{"eval"})
	})
	if code != 2 {
		t.Fatalf("eval without --model exit = %d, want 2", code)
	}
	if !strings.Contains(errOut, "--model") {
		t.Errorf("eval without --model stderr does not name --model: %q", errOut)
	}
}
