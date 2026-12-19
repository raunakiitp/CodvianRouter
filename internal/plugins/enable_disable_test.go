package plugins

import (
	"context"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestRegistryEnableDisableEnabled proves the B9 registry write
// seam: Disable really stops the plugin's hooks from running
// (pre- and post-response), Enable really resumes them, Enabled
// reports the live flag, and unknown names are errors, never
// silent no-ops.
func TestRegistryEnableDisableEnabled(t *testing.T) {
	r := New()
	preCalls, postCalls := 0, 0
	p := &stubPlugin{
		name:  "toggle",
		hooks: []HookKind{HookPreRequest, HookPostResponse},
		pre: func(ctx context.Context, req *Request) (bool, string, error) {
			preCalls++
			return false, "", nil
		},
		post: func(ctx context.Context, req *Request, resp *provider.ChatResponse) error {
			postCalls++
			return nil
		},
	}
	if err := r.Register(p, false); err != nil {
		t.Fatal(err)
	}

	if en, found := r.Enabled("toggle"); !found || !en {
		t.Fatalf("Enabled(toggle) = (%v, %v), want (true, true) after register", en, found)
	}
	if en, found := r.Enabled("ghost"); found || en {
		t.Fatalf("Enabled(ghost) = (%v, %v), want (false, false)", en, found)
	}
	if err := r.Enable("ghost"); err == nil {
		t.Fatal("Enable(ghost) accepted")
	}
	if err := r.Disable("ghost"); err == nil {
		t.Fatal("Disable(ghost) accepted")
	}

	ctx := context.Background()
	resp := &provider.ChatResponse{Content: "ok", Model: "m"}
	if out := r.PreRequest(ctx, testReq()); out.Denied || out.Err != nil || out.Panic != nil {
		t.Fatalf("PreRequest while enabled = %+v", out)
	}
	if fails := r.PostResponse(ctx, testReq(), resp); len(fails) != 0 {
		t.Fatalf("PostResponse while enabled = %v", fails)
	}
	if preCalls != 1 || postCalls != 1 {
		t.Fatalf("hook calls while enabled = pre %d post %d, want 1/1", preCalls, postCalls)
	}

	if err := r.Disable("toggle"); err != nil {
		t.Fatal(err)
	}
	if en, found := r.Enabled("toggle"); !found || en {
		t.Fatalf("Enabled(toggle) after Disable = (%v, %v), want (false, true)", en, found)
	}
	if out := r.PreRequest(ctx, testReq()); out.Denied || out.Err != nil || out.Panic != nil {
		t.Fatalf("PreRequest while disabled = %+v, want a clean pass-through", out)
	}
	if fails := r.PostResponse(ctx, testReq(), resp); len(fails) != 0 {
		t.Fatalf("PostResponse while disabled = %v", fails)
	}
	if preCalls != 1 || postCalls != 1 {
		t.Fatalf("disabled plugin hooks ran: pre %d post %d, want still 1/1", preCalls, postCalls)
	}
	snap := r.Snapshot()
	if len(snap) != 1 || snap[0].Enabled {
		t.Fatalf("Snapshot after Disable = %+v, want the plugin reported disabled", snap)
	}
	if got := snap[0].Stats[HookPreRequest].Calls; got != 1 {
		t.Fatalf("snapshot pre-request calls = %d, want 1 (disabled calls are not counted)", got)
	}

	if err := r.Enable("toggle"); err != nil {
		t.Fatal(err)
	}
	if en, _ := r.Enabled("toggle"); !en {
		t.Fatal("Enabled(toggle) still false after Enable")
	}
	if out := r.PreRequest(ctx, testReq()); out.Denied || out.Err != nil || out.Panic != nil {
		t.Fatalf("PreRequest after Enable = %+v", out)
	}
	if fails := r.PostResponse(ctx, testReq(), resp); len(fails) != 0 {
		t.Fatalf("PostResponse after Enable = %v", fails)
	}
	if preCalls != 2 || postCalls != 2 {
		t.Fatalf("hook calls after Enable = pre %d post %d, want 2/2", preCalls, postCalls)
	}
}

// TestRegistryCostCapNilRegistry: a nil registry reports no cap
// instead of panicking — the server feed reads CostCap through
// possibly-nil registries.
func TestRegistryCostCapNilRegistry(t *testing.T) {
	var r *Registry
	if capUSD, present := r.CostCap(); present || capUSD != 0 {
		t.Fatalf("nil registry CostCap = (%v, %v), want (0, false)", capUSD, present)
	}
}
