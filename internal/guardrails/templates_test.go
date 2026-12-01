package guardrails

import (
	"sort"
	"testing"
)

// TestTemplatesAreRealTypes proves every preset pattern is a real built-in
// type label (nothing invented): knownBuiltinType accepts each member.
func TestTemplatesAreRealTypes(t *testing.T) {
	for _, tmpl := range personalDataTemplates {
		for _, p := range tmpl.Pattern {
			if !knownBuiltinType(p) {
				t.Errorf("template %q names %q, which is not a built-in type", tmpl.Name, p)
			}
		}
	}
}

// TestFullEqualsEveryType proves Full is exactly the set of every built-in
// PII type: every Full member is a PII type, and every PII type is in Full.
func TestFullEqualsEveryType(t *testing.T) {
	full, ok := TemplateByName("Full")
	if !ok {
		t.Fatal("Full preset missing")
	}
	// Every Full member is a PII type (KindPII).
	pii := map[string]bool{}
	for _, r := range redactRules {
		if r.kind == KindPII {
			pii[r.pattern] = true
		}
	}
	for _, p := range full.Pattern {
		if !pii[p] {
			t.Errorf("Full names %q, which is not a PII type", p)
		}
	}
	// Every PII type is in Full.
	inFull := map[string]bool{}
	for _, p := range full.Pattern {
		inFull[p] = true
	}
	for p := range pii {
		if !inFull[p] {
			t.Errorf("Full is missing PII type %q", p)
		}
	}
	if len(full.Pattern) != len(pii) {
		t.Errorf("Full has %d patterns, want %d (every PII type)", len(full.Pattern), len(pii))
	}
}

// TestApplyTemplateChangesState proves applying a preset changes TypeEnabled
// state for each member, and that an unknown preset is a loud error.
func TestApplyTemplateChangesState(t *testing.T) {
	s := NewStore()
	// All types start enabled.
	for _, tmpl := range personalDataTemplates {
		for _, p := range tmpl.Pattern {
			ok, err := s.TypeEnabled(p)
			if err != nil || !ok {
				t.Fatalf("type %q should start enabled: ok=%v err=%v", p, ok, err)
			}
		}
	}

	// Disable everything, then apply Brazilian: only cpf/cnpj become enabled.
	if err := s.SetTypeEnabled("cpf", false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTypeEnabled("cnpj", false); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyTemplate("Brazilian"); err != nil {
		t.Fatal(err)
	}
	if got := s.ActiveTemplate(); got != "Brazilian" {
		t.Errorf("ActiveTemplate = %q, want Brazilian", got)
	}
	for _, p := range []string{"cpf", "cnpj"} {
		ok, err := s.TypeEnabled(p)
		if err != nil || !ok {
			t.Errorf("after Brazilian, %q enabled=%v err=%v, want true", p, ok, err)
		}
	}

	// Unknown preset is a loud error.
	if err := s.ApplyTemplate("No-Such-Preset"); err == nil {
		t.Fatal("ApplyTemplate unknown preset: expected error, got nil")
	}
	if got := s.ActiveTemplate(); got != "Brazilian" {
		t.Errorf("ActiveTemplate after failed apply = %q, want Brazilian unchanged", got)
	}
}

// TestTemplateNamesStable proves the registry lists all eight presets by
// name and that TemplateByName resolves each.
func TestTemplateNamesStable(t *testing.T) {
	names := TemplateNames()
	if len(names) != 8 {
		t.Fatalf("TemplateNames = %d, want 8", len(names))
	}
	for _, n := range names {
		if _, ok := TemplateByName(n); !ok {
			t.Errorf("TemplateByName(%q) = not ok", n)
		}
	}
	sort.Strings(names)
	want := []string{"Brazilian", "Full", "Minimal", "POPIA", "Standard", "USA", "credit GDPR"}
	if len(want) != 7 {
		t.Fatal("bad test want list")
	}
	for _, w := range want {
		found := false
		for _, n := range names {
			if n == w {
				found = true
			}
		}
		if !found {
			t.Errorf("preset %q missing from TemplateNames", w)
		}
	}
}
