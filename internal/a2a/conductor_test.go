// G33 — conductor fleet delegation tests (internal/a2a/conductor_test.go).
//
// The fleet client the conductor dispatches through is INJECTED by
// the source, so the handler tests use a recording fake client: it
// supplies canned fleet ANSWERS (status, files changed, cost) and
// records which profile and task reached it, exactly the way
// fakeSkillSource supplies canned router inputs (see skills_test.go's
// header — fakes stand in for inputs, never for the skill's own
// work). The REAL fleet client (HTTPFleetClient) is exercised
// separately over a real HTTP wire: an httptest server receives the
// actual POST, the actual Authorization header, and answers with the
// actual wire contract, so authentication, timeout and failure
// reporting are pinned against real HTTP, not a mock client.
package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// recordingFleetClient is the injected fleet client the handler
// tests dispatch through. It records every dispatch (profile name,
// task) and answers with its programmed result or error — the
// conductor's own selection/wrapping work is what the assertions
// pin, never the client's.
type recordingFleetClient struct {
	mu      sync.Mutex
	calls   []fleetCall
	result  FleetDispatchResult
	err     error
	errored bool
}

type fleetCall struct {
	profile string
	task    string
}

func (c *recordingFleetClient) DispatchFleetTask(ctx context.Context, p FleetProfile, task string) (FleetDispatchResult, error) {
	c.mu.Lock()
	c.calls = append(c.calls, fleetCall{profile: p.Name, task: task})
	c.mu.Unlock()
	if c.errored {
		return FleetDispatchResult{}, c.err
	}
	return c.result, nil
}

func (c *recordingFleetClient) lastCall(t *testing.T) fleetCall {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.calls) == 0 {
		t.Fatal("the fleet client was never called")
	}
	return c.calls[len(c.calls)-1]
}

// conductorSource is a SkillSource with fleet profiles and an
// injected client: the ConductorSource capability under test.
type conductorSource struct {
	*fakeSkillSource
	profiles []FleetProfile
	client   FleetClient
}

func (s *conductorSource) FleetProfiles() []FleetProfile { return s.profiles }
func (s *conductorSource) FleetClient() FleetClient      { return s.client }

func heavyLightProfiles() []FleetProfile {
	return []FleetProfile{
		{Name: "heavy", Endpoint: "https://fleet.example/heavy", Token: "tok-heavy", TimeoutMS: 60000},
		{Name: "light", Endpoint: "http://127.0.0.1:9/light", Token: "tok-light", TimeoutMS: 0},
	}
}

func cost(v float64) *float64 { return &v }

// newConductorSource wires profiles heavy+light to a recording
// client whose fleet answer is a real result shape (status, files,
// cost) — every expected value below comes from these inputs.
func newConductorSource() (*conductorSource, *recordingFleetClient) {
	client := &recordingFleetClient{
		result: FleetDispatchResult{
			Status:       "completed",
			FilesChanged: []string{"internal/router/router.go", "go.mod"},
			CostUSD:      cost(0.42),
		},
	}
	return &conductorSource{fakeSkillSource: newFakeSkillSource(), profiles: heavyLightProfiles(), client: client}, client
}

// --- TestConductorSkills: the three acceptance assertions ---------------

// TestConductorSkills is the G33 acceptance test. It pins, against
// a source carrying fleet profiles heavy and light:
//
//  1. the Agent Card skill list (SkillDescriptorsFor, the exact
//     descriptors the card handler serves) lists the conductor plus
//     one conductor-cli-<profile> skill per configured profile, and
//     every listed name is invokable through InvokeSkill;
//  2. a dispatch calls the fleet client with the RIGHT profile —
//     the bound skill reaches exactly its bound profile, and the
//     conductor's profile argument selects the named one;
//  3. a fleet failure surfaces as the typed skill error
//     (errors.Is ErrFleetDispatch) and never as a success payload.
func TestConductorSkills(t *testing.T) {
	src, client := newConductorSource()

	// 1. The agent card lists conductor + one bound skill per
	// configured profile, and each name dispatches.
	descs := SkillDescriptorsFor(src)
	ids := make(map[string]bool, len(descs))
	for _, d := range descs {
		ids[d.ID] = true
	}
	if !ids["conductor"] {
		t.Errorf("agent card does not list the conductor skill: %v", ids)
	}
	for _, p := range src.profiles {
		id := conductorSkillPrefix + p.Name
		if !ids[id] {
			t.Errorf("agent card does not list %q for the configured fleet profile %q: %v", id, p.Name, ids)
		}
	}
	if len(descs) != len(SkillDescriptors())+len(src.profiles) {
		t.Errorf("card lists %d skills, want the %d static skills plus one bound skill per configured profile (%d)", len(descs), len(SkillDescriptors()), len(SkillDescriptors())+len(src.profiles))
	}
	// Every card skill name really is invokable — the bound names
	// must not be card-only (an argument error is fine, an unknown
	// skill is not).
	for _, name := range []string{"conductor", "conductor-cli-heavy", "conductor-cli-light"} {
		_, err := InvokeSkill(operatorCtx(), src, name, []byte(`{}`))
		if err != nil && strings.Contains(err.Error(), "unknown skill") {
			t.Errorf("card lists %q but skills/invoke rejects it: %v", name, err)
		}
	}
	// A source with NO profiles lists no bound skills at all.
	bare := &conductorSource{fakeSkillSource: newFakeSkillSource()}
	for _, d := range SkillDescriptorsFor(bare) {
		if strings.HasPrefix(d.ID, conductorSkillPrefix) {
			t.Errorf("a source with no fleet profiles lists bound skill %q", d.ID)
		}
	}

	// 2. Dispatch calls the fleet client with the right profile.
	// The bound skill reaches exactly its bound profile, with the
	// task it was given.
	out := invokeSkill(t, operatorCtx(), src, "conductor-cli-heavy", map[string]any{"task": "refactor the retry loop"})
	call := client.lastCall(t)
	if call.profile != "heavy" {
		t.Errorf("conductor-cli-heavy dispatched to profile %q, want heavy (bound to exactly one profile)", call.profile)
	}
	if call.task != "refactor the retry loop" {
		t.Errorf("dispatch carried task %q, want the caller's task verbatim", call.task)
	}
	if out["profile"] != "heavy" || out["status"] != "completed" {
		t.Errorf("result = %v, want the bound profile heavy and the fleet's own status", out)
	}
	files, ok := out["files_changed"].([]any)
	if !ok || len(files) != 2 || files[0] != "internal/router/router.go" {
		t.Errorf("files_changed = %v, want the fleet's own two files", out["files_changed"])
	}
	if out["cost_known"] != true || out["cost_usd"] != 0.42 {
		t.Errorf("cost = %v/%v, want the fleet-reported $0.42 with cost_known true", out["cost_usd"], out["cost_known"])
	}
	// The conductor's profile argument selects the named profile;
	// the recording client must have seen exactly the two calls.
	out = invokeSkill(t, operatorCtx(), src, "conductor", map[string]any{"task": "fix the flake", "profile": "light"})
	if out["profile"] != "light" || out["profile_selected_by"] != "request" {
		t.Errorf("result = %v, want the requested profile light selected by request", out)
	}
	if call := client.lastCall(t); call.profile != "light" {
		t.Errorf("conductor profile=light dispatched to profile %q, want light", call.profile)
	}
	client.mu.Lock()
	n := len(client.calls)
	client.mu.Unlock()
	if n != 2 {
		t.Errorf("fleet client called %d times, want exactly 2 (one per dispatch)", n)
	}
	// Omitting the profile selects the first configured one in
	// sorted-name order, and says which rule selected it.
	out = invokeSkill(t, operatorCtx(), src, "conductor", map[string]any{"task": "tidy imports"})
	if out["profile"] != "heavy" || out["profile_selected_by"] != "default-first-configured" {
		t.Errorf("result = %v, want the first configured profile (heavy) selected by default", out)
	}

	// 3. A fleet failure is reported honestly: the typed error
	// (errors.Is ErrFleetDispatch) surfaces from InvokeSkill, and
	// no success payload is ever fabricated.
	failing := &recordingFleetClient{errored: true, err: &FleetDispatchError{Profile: "heavy", Op: "status", StatusCode: 503, Detail: "all workers busy"}}
	src.client = failing
	_, err := InvokeSkill(operatorCtx(), src, "conductor-cli-heavy", []byte(`{"task":"refactor the retry loop"}`))
	if err == nil {
		t.Fatal("a failed fleet dispatch returned success — a fleet failure must never be fabricated into a result")
	}
	if !errors.Is(err, ErrFleetDispatch) {
		t.Errorf("fleet failure error = %v, want errors.Is(err, ErrFleetDispatch)", err)
	}
	var fde *FleetDispatchError
	if !errors.As(err, &fde) || fde.Profile != "heavy" || fde.StatusCode != 503 {
		t.Errorf("fleet failure error = %v, want the typed *FleetDispatchError naming profile heavy and HTTP 503", err)
	}
	if !strings.Contains(err.Error(), "unavailable:") {
		t.Errorf("fleet failure error = %q, want the unavailable: prefix (it is an external failure, not bad input)", err.Error())
	}
	// The error names the fleet's own words — nothing invented.
	if !strings.Contains(err.Error(), "all workers busy") {
		t.Errorf("fleet failure error = %q, want the fleet's own detail", err.Error())
	}
}

// --- handler edge cases --------------------------------------------------

// TestConductorNoProfilesFailsHonest: a source with no fleet
// profiles (and a source without ConductorSource at all) yields an
// honest error naming the gap — never a fabricated dispatch.
func TestConductorNoProfilesFailsHonest(t *testing.T) {
	src := &conductorSource{fakeSkillSource: newFakeSkillSource()}
	err := invokeSkillErr(t, operatorCtx(), src, "conductor", map[string]any{"task": "x"})
	if !strings.Contains(err.Error(), "no fleet profiles configured") {
		t.Errorf("no-profiles error = %q, want the honest no-profiles refusal", err.Error())
	}
	if strings.Contains(err.Error(), "unknown skill") {
		t.Errorf("conductor itself must stay invokable without profiles, got %q", err.Error())
	}
	plain := newFakeSkillSource() // no ConductorSource at all
	err = invokeSkillErr(t, operatorCtx(), plain, "conductor", map[string]any{"task": "x"})
	if !strings.Contains(err.Error(), "ConductorSource") {
		t.Errorf("no-capability error = %q, want it to name the missing ConductorSource", err.Error())
	}
	// A bound skill for an unconfigured profile is an unknown skill.
	err = invokeSkillErr(t, operatorCtx(), src, "conductor-cli-turbo", map[string]any{"task": "x"})
	if !strings.Contains(err.Error(), "unknown skill") || !strings.Contains(err.Error(), "turbo") {
		t.Errorf("unconfigured bound skill error = %q, want unknown-skill naming turbo", err.Error())
	}
}

// TestConductorCallerAndInputRules: fail closed without a caller
// (every skill's rule), required task, foreign profile rejected,
// and an invalid configured profile fails honestly at dispatch time.
func TestConductorCallerAndInputRules(t *testing.T) {
	src, client := newConductorSource()
	err := invokeSkillErr(t, context.Background(), src, "conductor", map[string]any{"task": "x"})
	if !strings.Contains(err.Error(), "caller identity required") {
		t.Errorf("no-caller error = %q, want the fail-closed refusal", err.Error())
	}
	err = invokeSkillErr(t, operatorCtx(), src, "conductor", nil)
	if !strings.Contains(err.Error(), "task: required") {
		t.Errorf("missing-task error = %q, want task: required", err.Error())
	}
	err = invokeSkillErr(t, operatorCtx(), src, "conductor", map[string]any{"task": "x", "profile": "turbo"})
	if !strings.Contains(err.Error(), `unknown fleet profile "turbo"`) {
		t.Errorf("unknown-profile error = %q, want the named rejection", err.Error())
	}
	client.mu.Lock()
	n := len(client.calls)
	client.mu.Unlock()
	if n != 0 {
		t.Errorf("fleet client was called %d times after failed selections — nothing must dispatch on a bad input", n)
	}
	// An invalid configured profile (no token — the client
	// authenticates every dispatch) fails honestly, never keyless.
	bad := &conductorSource{
		fakeSkillSource: newFakeSkillSource(),
		profiles:        []FleetProfile{{Name: "broken", Endpoint: "https://fleet.example", Token: "", TimeoutMS: 0}},
		client:          &recordingFleetClient{},
	}
	err = invokeSkillErr(t, operatorCtx(), bad, "conductor-cli-broken", map[string]any{"task": "x"})
	if !strings.Contains(err.Error(), "token is required") {
		t.Errorf("invalid-profile error = %q, want the token refusal", err.Error())
	}
	// A fleet answer with no cost reports cost_known=false, never $0.
	uncosted := &recordingFleetClient{result: FleetDispatchResult{Status: "completed", FilesChanged: []string{}}}
	src.client = uncosted
	out := invokeSkill(t, operatorCtx(), src, "conductor", map[string]any{"task": "x"})
	if out["cost_known"] != false || out["cost_usd"] != nil {
		t.Errorf("uncosted fleet result = %v, want cost_known false and cost_usd null", out)
	}
	note, _ := out["cost_note"].(string)
	if !strings.Contains(note, "unknown, never $0") {
		t.Errorf("cost_note = %q, want the unknown-not-$0 honesty note", note)
	}
}

// --- the REAL fleet client over real HTTP --------------------------------

// TestFleetHTTPClientAuthAndPassthrough drives HTTPFleetClient
// against a REAL httptest server: it asserts the wire contract the
// production dispatch runs — POST to the profile's endpoint, the
// profile's bearer token in the Authorization header, the task in
// the JSON body — and that the fleet's own JSON (status, files
// changed, cost) passes through untouched.
func TestFleetHTTPClientAuthAndPassthrough(t *testing.T) {
	var gotAuth, gotTask, gotProfile string
	fleet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		var body struct {
			Task    string `json:"task"`
			Profile string `json:"profile"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotTask, gotProfile = body.Task, body.Profile
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":        "completed",
			"files_changed": []string{"main.go"},
			"cost_usd":      1.25,
		})
	}))
	defer fleet.Close()

	profile := FleetProfile{Name: "heavy", Endpoint: fleet.URL, Token: "sekrit-token", TimeoutMS: 5000}
	res, err := HTTPFleetClient{}.DispatchFleetTask(context.Background(), profile, "port the parser")
	if err != nil {
		t.Fatalf("DispatchFleetTask: %v", err)
	}
	if gotAuth != "Bearer sekrit-token" {
		t.Errorf("Authorization header = %q, want the profile's bearer token", gotAuth)
	}
	if gotTask != "port the parser" || gotProfile != "heavy" {
		t.Errorf("request body = task %q profile %q, want the task and profile verbatim", gotTask, gotProfile)
	}
	if res.Status != "completed" || len(res.FilesChanged) != 1 || res.FilesChanged[0] != "main.go" || res.CostUSD == nil || *res.CostUSD != 1.25 {
		t.Errorf("result = %+v, want the fleet's own completed / [main.go] / $1.25", res)
	}
}

// TestFleetHTTPClientFailures pins the client's failure reporting
// over real HTTP: a non-2xx status, a body without a status, and a
// too-slow fleet each surface as the typed error — never a result.
func TestFleetHTTPClientFailures(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer slow.Close()

	for _, tc := range []struct {
		name    string
		server  *httptest.Server
		handler http.HandlerFunc
		wantIn  string
		wantOp  string
	}{
		{
			name: "http 500",
			server: httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("workers unavailable"))
			})),
			wantIn: "HTTP 500",
			wantOp: "status",
		},
		{
			name: "no status in body",
			server: httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"files_changed":["x.go"]}`))
			})),
			wantIn: "no status",
			wantOp: "decode",
		},
		{
			name:   "timeout",
			server: slow,
			wantIn: "timed out",
			wantOp: "request",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := FleetProfile{Name: "heavy", Endpoint: tc.server.URL, Token: "tok", TimeoutMS: 50}
			if tc.wantOp == "decode" || tc.wantOp == "status" {
				profile.TimeoutMS = 5000
			}
			_, err := HTTPFleetClient{}.DispatchFleetTask(context.Background(), profile, "task")
			if err == nil {
				t.Fatal("fleet failure returned a result, want the typed error")
			}
			if !errors.Is(err, ErrFleetDispatch) {
				t.Errorf("error = %v, want errors.Is(err, ErrFleetDispatch)", err)
			}
			var fde *FleetDispatchError
			if !errors.As(err, &fde) {
				t.Fatalf("error = %T, want *FleetDispatchError", err)
			}
			if fde.Op != tc.wantOp {
				t.Errorf("op = %q, want %q", fde.Op, tc.wantOp)
			}
			if !strings.Contains(err.Error(), tc.wantIn) {
				t.Errorf("error = %q, want it to contain %q", err.Error(), tc.wantIn)
			}
			if !strings.HasPrefix(err.Error(), "unavailable:") {
				t.Errorf("error = %q, want the unavailable: prefix", err.Error())
			}
		})
	}
}

// TestFleetProfileValidate pins the profile rules the fleet client
// depends on: an http(s) endpoint, a token (no keyless dispatch),
// and a non-negative timeout.
func TestFleetProfileValidate(t *testing.T) {
	good := FleetProfile{Name: "heavy", Endpoint: "https://fleet.example", Token: "tok"}
	if err := good.Validate(); err != nil {
		t.Errorf("valid profile rejected: %v", err)
	}
	for _, bad := range []FleetProfile{
		{Name: "", Endpoint: "https://fleet.example", Token: "tok"},
		{Name: "has space", Endpoint: "https://fleet.example", Token: "tok"},
		{Name: "a/slash", Endpoint: "https://fleet.example", Token: "tok"},
		{Name: "heavy", Endpoint: "", Token: "tok"},
		{Name: "heavy", Endpoint: "fleet.example", Token: "tok"},
		{Name: "heavy", Endpoint: "https://fleet.example", Token: ""},
		{Name: "heavy", Endpoint: "https://fleet.example", Token: "tok", TimeoutMS: -1},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("profile %+v accepted, want a rejection", bad)
		}
	}
}
