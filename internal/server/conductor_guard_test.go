// G33 conductor call-site guard: the production serverMCPSource must
// keep implementing a2a.ConductorSource (FleetProfiles + FleetClient)
// so the conductor skills can dispatch over the live /a2a surface.
// The declaration below fails to compile if FleetProfiles or
// FleetClient is removed from serverMCPSource — the wiring cannot be
// removed silently. The runtime test guards the SkillDescriptorsFor
// call site: one conductor-cli-<profile> skill per configured fleet
// profile, derived from the live config's fleet block.
package server

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/a2a"
	"github.com/raunakiitp/codvian-router/internal/config"
)

var _ a2a.ConductorSource = (*serverMCPSource)(nil)

func TestServerMCPSourceConductorSource(t *testing.T) {
	srv := &Server{cfg: config.DefaultConfig(t.TempDir())}
	src := &serverMCPSource{srv: srv, st: mcpHTTPStateFor(srv)}

	// No fleet block configured: no profiles, and FleetClient nil so
	// dispatch falls through to the real HTTPFleetClient.
	if got := src.FleetProfiles(); len(got) != 0 {
		t.Errorf("FleetProfiles() = %v, want no profiles without a fleet block", got)
	}
	if src.FleetClient() != nil {
		t.Errorf("FleetClient() = %v, want nil (production uses the real HTTP client)", src.FleetClient())
	}

	srv.cfg.Fleet = []config.FleetProfile{
		{Name: "heavy", Endpoint: "https://fleet.internal/dispatch", Token: "heavy-token"},
		{Name: "light", Endpoint: "https://fleet.internal/dispatch", Token: "light-token"},
	}
	profiles := src.FleetProfiles()
	if len(profiles) != 2 || profiles[0].Name != "heavy" || profiles[1].Name != "light" {
		t.Fatalf("FleetProfiles() = %v, want [heavy light] in sorted order", profiles)
	}
	// FleetProfiles returns a copy: mutating the result must not touch the config.
	profiles[0].Name = "tampered"
	if srv.cfg.Fleet[0].Name != "heavy" {
		t.Error("FleetProfiles() returned a live reference into the config")
	}

	descs := a2a.SkillDescriptorsFor(src)
	ids := make([]string, 0, len(descs))
	for _, d := range descs {
		ids = append(ids, d.ID)
	}
	for _, want := range []string{"conductor-cli-heavy", "conductor-cli-light"} {
		found := false
		for _, id := range ids {
			if id == want {
				found = true
			}
		}
		if !found {
			t.Errorf("SkillDescriptorsFor missing %q; skills = %v", want, ids)
		}
	}
}
