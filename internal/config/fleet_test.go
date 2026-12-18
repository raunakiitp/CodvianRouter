package config

import (
	"strings"
	"testing"
)

// Fleet block validation at load (G33): every configured profile is
// validated by Config.Validate, so a bad endpoint, a keyless
// profile or a duplicate profile name fails at load — never at
// first dispatch, and never as two conductor-cli-<name> skills
// bound to one id. Removing the fleet loop from Config.Validate
// fails these tests.
func TestFleetBlockValidationAtLoad(t *testing.T) {
	good := FleetProfile{Name: "heavy", Endpoint: "https://fleet.internal/dispatch", Token: "heavy-token"}

	c := DefaultConfig(t.TempDir())
	c.Fleet = []FleetProfile{good}
	if err := c.Validate(); err != nil {
		t.Fatalf("valid fleet block rejected: %v", err)
	}

	cases := []struct {
		name string
		bad  FleetProfile
	}{
		{"empty name", FleetProfile{Endpoint: "https://fleet.internal/dispatch", Token: "t"}},
		{"slash in name", FleetProfile{Name: "a/b", Endpoint: "https://fleet.internal/dispatch", Token: "t"}},
		{"relative endpoint", FleetProfile{Name: "x", Endpoint: "/dispatch", Token: "t"}},
		{"missing token", FleetProfile{Name: "x", Endpoint: "https://fleet.internal/dispatch"}},
		{"negative timeout", FleetProfile{Name: "x", Endpoint: "https://fleet.internal/dispatch", Token: "t", TimeoutMS: -1}},
	}
	for _, tc := range cases {
		c := DefaultConfig(t.TempDir())
		c.Fleet = []FleetProfile{good, tc.bad}
		err := c.Validate()
		if err == nil {
			t.Errorf("%s: Validate() = nil, want rejection", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), "fleet[1]") {
			t.Errorf("%s: error %q does not name fleet[1]", tc.name, err)
		}
	}
}

// TestFleetDuplicateProfileNamesRejected pins the duplicate-name
// rejection: two profiles sharing a name would bind two
// conductor-cli-<name> skills to one id and make profile selection
// ambiguous, so the second occurrence fails at load naming the
// first. Removing the duplicate check fails this test.
func TestFleetDuplicateProfileNamesRejected(t *testing.T) {
	c := DefaultConfig(t.TempDir())
	c.Fleet = []FleetProfile{
		{Name: "heavy", Endpoint: "https://fleet.internal/dispatch", Token: "one"},
		{Name: "heavy", Endpoint: "https://fleet.internal/other", Token: "two"},
	}
	err := c.Validate()
	if err == nil {
		t.Fatal("duplicate fleet profile names accepted; want load-time rejection")
	}
	if !strings.Contains(err.Error(), "duplicate fleet profile name") {
		t.Errorf("error %q does not name the duplicate", err)
	}
}
