package guardrails

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSettingsApplyTemplatePersistsAndLoads proves applying the GDPR preset
// expands its categories and survives a reload (the settings API reads back
// what it wrote). Removing the ApplyTemplate wiring fails this.
func TestSettingsApplyTemplatePersistsAndLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pii_settings.json")
	st := NewSettingsStore(path)
	if err := st.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := st.ApplyTemplate("GDPR"); err != nil {
		t.Fatalf("ApplyTemplate(GDPR): %v", err)
	}
	got := st.Settings()
	if got.Template != "GDPR" {
		t.Fatalf("template = %q, want GDPR", got.Template)
	}
	if len(got.Categories) == 0 {
		t.Fatal("GDPR applied with no categories")
	}
	// Reload from disk and confirm the selection survived.
	st2 := NewSettingsStore(path)
	if err := st2.Load(); err != nil {
		t.Fatalf("Load v2: %v", err)
	}
	got2 := st2.Settings()
	if got2.Template != "GDPR" || len(got2.Categories) == 0 {
		t.Fatalf("reloaded settings = %+v, want GDPR with categories", got2)
	}
}

// TestSettingsRejectsUnknownPresetAndCategory proves the store refuses bad
// input (the settings API then answers 400) instead of silently applying
// nothing.
func TestSettingsRejectsUnknownPresetAndCategory(t *testing.T) {
	st := NewSettingsStore("")
	if err := st.ApplyTemplate("credit GDPR"); err == nil {
		t.Fatal(`ApplyTemplate("credit GDPR") must fail — the old, wrong name is not a preset`)
	}
	if err := st.ApplyTemplate("NoSuchPreset"); err == nil {
		t.Fatal("unknown preset must fail")
	}
	if err := st.SetCategories([]string{"email", "not-a-category"}); err == nil {
		t.Fatal("unknown category must fail")
	}
	// Valid custom set works and clears the preset selection.
	if err := st.SetCategories([]string{"email", "phone", "email"}); err != nil {
		t.Fatalf("valid SetCategories: %v", err)
	}
	got := st.Settings()
	if got.Template != "" || len(got.Categories) != 2 {
		t.Fatalf("custom settings = %+v, want empty template + 2 deduped categories", got)
	}
}

// TestSettingsCorruptFileFailsLoad proves a corrupt settings file is
// surfaced as an error, never silently reset to defaults.
func TestSettingsCorruptFileFailsLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pii_settings.json")
	if err := writeAll(path, []byte("{not json")); err != nil {
		t.Fatalf("seed corrupt file: %v", err)
	}
	st := NewSettingsStore(path)
	if err := st.Load(); err == nil {
		t.Fatal("corrupt settings file must fail Load")
	}
}

func writeAll(path string, b []byte) error {
	return os.WriteFile(path, b, 0o600)
}
