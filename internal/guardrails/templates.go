// Package guardrails personal-data templates: eight named presets over the
// REAL built-in PII type labels (see redactRules in guardrails.go and the
// validators in pii_types.go). No label is invented here — every pattern in
// every preset is a known built-in type, which knownBuiltinType / ListTypes
// validate. "Full" is every built-in PII type.
//
// The presets are config: the operator activates one through the settings
// API (PUT /api/settings/pii), which calls Store.ApplyTemplate. Applying a
// preset enables each of its member types; it does not touch non-members.
// The active template name is remembered and reported by GET /api/settings/pii.
//
// An unknown preset name is rejected loudly (400 from the settings handler).
package guardrails

import "fmt"

// Template is one named personal-data preset: a set of built-in PII type
// labels that the preset enables when applied.
type Template struct {
	Name    string   `json:"name"`
	Label   string   `json:"label"`
	Pattern []string `json:"pattern"`
}

// personalDataTemplates is the registry of the eight built-in presets.
// Every pattern is a real built-in PII label from guardrails.go's redactRules
// (KindPII) — nothing here is invented.
var personalDataTemplates = []Template{
	{
		Name:    "Minimal",
		Label:   "Ergonomic minimal: the most common direct identifiers",
		Pattern: []string{"email", "phone"},
	},
	{
		Name:    "Standard",
		Label:   "Standard personal data: direct identifiers plus a national ID",
		Pattern: []string{"email", "phone", "ssn"},
	},
	{
		Name:    "Financial",
		Label:   "Financial payment instruments",
		Pattern: []string{"card", "iban"},
	},
	{
		Name:    "Brazilian",
		Label:   "Brazilian taxpayer IDs (LGPD)",
		Pattern: []string{"cpf", "cnpj"},
	},
	{
		Name:    "USA",
		Label:   "USA personal data: SSN and contact identifiers",
		Pattern: []string{"ssn", "phone", "email"},
	},
	{
		Name:    "credit GDPR",
		Label:   "Credit-card and EU identifiers under the GDPR",
		Pattern: []string{"card", "iban", "eu-vat"},
	},
	{
		Name:    "POPIA",
		Label:   "South African personal data (POPIA)",
		Pattern: []string{"za-id", "za-phone", "za-vat", "za-tax-ref"},
	},
	{
		Name:    "Full",
		Label:   "Every built-in PII type",
		Pattern: allPIIPatterns(),
	},
}

// TemplateNames returns the names of every personal-data preset, in registry
// order.
func TemplateNames() []string {
	names := make([]string, 0, len(personalDataTemplates))
	for _, t := range personalDataTemplates {
		names = append(names, t.Name)
	}
	return names
}

// TemplateByName looks up one preset by name. ok is false for an unknown
// name — the settings handler turns that into a loud 400.
func TemplateByName(name string) (Template, bool) {
	for _, t := range personalDataTemplates {
		if t.Name == name {
			return t, true
		}
	}
	return Template{}, false
}

// IsKnownTemplate reports whether name is a registered preset.
func IsKnownTemplate(name string) bool {
	_, ok := TemplateByName(name)
	return ok
}

// allPIIPatterns lists every built-in PII (KindPII) pattern label, in
// redactRules table order. "Full" enables exactly this set.
func allPIIPatterns() []string {
	out := []string{}
	for _, r := range redactRules {
		if r.kind == KindPII {
			out = append(out, r.pattern)
		}
	}
	return out
}

// ApplyTemplate enables each pattern in the named preset and remembers the
// preset as the active template. An unknown name is an error. Applying a
// preset changes TypeEnabled state for each member; non-members are left as
// they were.
func (s *Store) ApplyTemplate(name string) error {
	tmpl, ok := TemplateByName(name)
	if !ok {
		return fmt.Errorf("guardrails: unknown personal-data template %q (see TemplateNames)", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range tmpl.Pattern {
		if s.disabledTypes == nil {
			s.disabledTypes = map[string]bool{}
		}
		delete(s.disabledTypes, p)
	}
	s.activeTemplate = name
	return nil
}

// ActiveTemplate returns the name of the active personal-data preset, or ""
// when no preset is active (the type selection was set explicitly).
func (s *Store) ActiveTemplate() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activeTemplate
}

// SetActiveTemplate remembers the active preset. "" clears it (explicit
// type selection). An unknown non-empty name is an error.
func (s *Store) SetActiveTemplate(name string) error {
	if name != "" && !IsKnownTemplate(name) {
		return fmt.Errorf("guardrails: unknown personal-data template %q (see TemplateNames)", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.activeTemplate = name
	return nil
}
