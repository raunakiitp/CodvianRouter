package main

// A10.5 (§L6b2) — the honest "no gateway reachable" path for every new
// verb (non-zero, naming `codvian-router serve`) and the usage-drift
// guarantee: every new verb must appear in usage() output, so a verb
// cannot ship undocumented any more than a flag can.

import (
	"strings"
	"testing"
)

func TestL6b2VerbsNoGateway(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_GATEWAY_KEY", "")
	cfg := l6bNoGatewayConfig(t)
	cases := [][]string{
		{"orgs", "list"},
		{"orgs", "create", "o1", "Acme"},
		{"orgs", "team-create", "t1", "o1", "Core"},
		{"orgs", "bind", "t1", "gk_1"},
		{"orgs", "unbind", "t1", "gk_1"},
		{"orgs", "role-set", "t1", "alice", "admin"},
		{"orgs", "role-list", "t1"},
		{"orgs", "audit"},
		{"guardrails", "status"},
		{"guardrails", "enable", "pii"},
		{"guardrails", "disable", "secret"},
		{"webhooks", "list"},
		{"webhooks", "add", "https://hooks.example/x", "quota.exceeded"},
		{"webhooks", "remove", "wh_1"},
		{"strategies", "list"},
		{"strategies", "set", "cheapest"},
		{"provider", "login", "claude"},
		{"provider", "login", "openrouter"},
	}
	for _, c := range cases {
		args := append([]string{"--config", cfg, "--key", l6bKey}, c...)
		code, _, errOut := l6bRun(t, args...)
		if code != 1 {
			t.Errorf("%v with no gateway: exit = %d, want 1 (stderr %q)", c, code, errOut)
		}
		if !strings.Contains(errOut, "codvian-router serve") {
			t.Errorf("%v with no gateway: stderr %q does not name the command to start one", c, errOut)
		}
	}
}

// TestL6b2UsageDocumentsVerbs extends the usage-drift guarantee to the
// new verbs: each must appear in usage() output.
func TestL6b2UsageDocumentsVerbs(t *testing.T) {
	text := usageText()
	for _, want := range []string{
		"orgs list", "orgs create", "orgs team-create", "orgs bind", "orgs unbind",
		"orgs role-set", "orgs role-list", "orgs audit",
		"guardrails status", "guardrails enable", "guardrails disable",
		"webhooks list", "webhooks add", "webhooks remove",
		"strategies list", "strategies set",
		"provider login <catalog-id>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("usage() does not document %q — every verb must be listed", want)
		}
	}
}
