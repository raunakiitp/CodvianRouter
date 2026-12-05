package main

// Tests for the setup registry seam (setup_registry.go): extra agent
// managers register from their own files, the supported list grows in
// registration order, and refused agents exit non-zero with the reason.

import (
	"bytes"
	"strings"
	"testing"
)

func TestSetupRegistryRegisterAndLookup(t *testing.T) {
	m := &CodvianConfigManager{}
	registerAgentManager(m, "regtest", "regtest-alias")
	defer func() {
		delete(extraAgentManagers, "regtest")
		delete(extraAgentManagers, "regtest-alias")
		extraAgentAliases = extraAgentAliases[:0]
	}()
	got, ok := lookupExtraAgentManager("RegTest-Alias")
	if !ok || got != m {
		t.Fatalf("lookupExtraAgentManager(alias) = %v, %v; want registered manager, true", got, ok)
	}
	list := supportedAgentList()
	found := 0
	for _, a := range list {
		if a == "regtest" || a == "regtest-alias" {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("supportedAgentList() missing registered aliases (found %d): %v", found, list)
	}
	if list[0] != "codvian" {
		t.Fatalf("supportedAgentList()[0] = %q, want codvian first", list[0])
	}
}

func TestSetupRegistryRefusalExitsNonZero(t *testing.T) {
	registerSetupRefusal("refusetest", "no configuration path exists for this tool")
	defer delete(setupRefusals, "refusetest")
	var out, errOut bytes.Buffer
	code := runSetupIO(options{}, []string{"refusetest"}, &out, &errOut)
	if code == 0 {
		t.Fatalf("runSetupIO(refused agent) exit = 0, want non-zero")
	}
	if !strings.Contains(errOut.String(), "no configuration path exists for this tool") {
		t.Fatalf("refusal reason not printed: %q", errOut.String())
	}
}
