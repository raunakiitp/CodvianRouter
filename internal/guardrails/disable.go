package guardrails

import (
	"strings"
)

// disable.go - A8.1 caller-controlled disable channels.
//
// A caller (the API user) may ask the router to skip some guardrails for
// one request, through five channels. Injection can NEVER be disabled by
// any channel, by anyone. The operator per-key scope stays the outer
// allowlist; these channels only subtract from it.

// disableAliases maps a caller-supplied disable name to the guardrail
// kind or bridge it controls. A name nobody knows is ignored: disabling
// an unknown rail must not break a request.
var disableAliases = map[string][]string{
	"pii":               {KindPII},
	"personal-data":     {KindPII},
	"personal_data":     {KindPII},
	"secret":            {KindSecret},
	"secrets":           {KindSecret},
	"credential":        {KindSecret},
	"credential-masker": {KindSecret},
	"injection":         {KindInjection},
	"vision":            {"vision"},
	"audio":             {"audio"},
	"video":             {"video"},
	"bridges":           {"vision", "audio", "video"},
	"all":               {KindPII, KindSecret, "vision", "audio", "video"},
}

// NormalizeDisableNames lowercases, maps underscores and spaces to dashes,
// trims and dedupes a disable list, preserving first-seen order.
func NormalizeDisableNames(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		s := strings.ToLower(strings.TrimSpace(raw))
		s = strings.ReplaceAll(s, "_", "-")
		s = strings.ReplaceAll(s, " ", "-")
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// ApplyDisables returns the effective allowlist after subtracting the
// disabled rails. allowed == nil means the global set. Injection is always
// present on the result; disabling it is ignored. The result is nil when
// nothing was actually disabled, preserving the nil-runs-global contract.
func ApplyDisables(allowed []string, disables []string) []string {
	norm := NormalizeDisableNames(disables)
	if len(norm) == 0 {
		return allowed
	}
	remove := map[string]bool{}
	for _, n := range norm {
		if n == KindInjection {
			continue
		}
		if targets, ok := disableAliases[n]; ok {
			for _, t := range targets {
				remove[t] = true
			}
			continue
		}
		remove[n] = true
	}
	var base []string
	if allowed == nil {
		base = BuiltinGuardrailNames()
	} else {
		base = append([]string(nil), allowed...)
	}
	keep := make([]string, 0, len(base)+1)
	for _, k := range base {
		if !remove[k] {
			keep = append(keep, k)
		}
	}
	if !strIn(keep, KindInjection) {
		keep = append(keep, KindInjection)
	}
	if allowed == nil && len(keep) == len(base)+1 {
		return nil
	}
	return keep
}

// DisabledBridges returns the set of bridge names the caller has
// disabled via their disable channels (vision, audio, video, or the
// "bridges" umbrella). A caller-disabled bridge must be skipped by the
// modality bridge path (A8.1) — the bridge decision reads the operator
// config, but the caller's disable list is the second, independent
// gate. Normalisation handles case/underscore/space forms, and unknown
// names never appear here (NormalizeDisableNames ignores them).
func DisabledBridges(disables []string) map[string]bool {
	norm := NormalizeDisableNames(disables)
	out := map[string]bool{}
	for _, n := range norm {
		targets, ok := disableAliases[n]
		if !ok {
			// A bare bridge name is its own target.
			switch n {
			case "vision", "audio", "video":
				out[n] = true
			}
			continue
		}
		for _, t := range targets {
			switch t {
			case "vision", "audio", "video":
				out[t] = true
			}
		}
	}
	return out
}

func strIn(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}
