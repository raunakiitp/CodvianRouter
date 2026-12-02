package guardrails

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// PIISettings is the persisted personal-data redaction configuration: which
// preset (or explicit category list) the gateway applies to requests and
// responses. This is the A8.4 personal-data settings surface — an operator
// picks a named preset (e.g. "GDPR") or an explicit category set, and the
// redactor targets exactly those categories.
type PIISettings struct {
	// Template is the active preset name ("" means a custom set).
	Template string `json:"template,omitempty"`
	// Categories is the active category list. When Template is set it is
	// the preset's categories; a PUT with only Template expands it here.
	Categories []string `json:"categories,omitempty"`
}

// SettingsStore persists PIISettings to a JSON file under the data dir. It
// is safe for concurrent use and refuses invalid category lists.
type SettingsStore struct {
	mu   sync.Mutex
	path string
	data PIISettings
}

// NewSettingsStore builds a settings store at the given path ("" = memory
// only, nothing persisted). Load reads the file if present.
func NewSettingsStore(path string) *SettingsStore {
	return &SettingsStore{path: path}
}

// Load reads the persisted settings, if any. A missing file is not an error
// (defaults apply); a corrupt file is returned as an error rather than
// silently reset.
func (s *SettingsStore) Load() error {
	if s == nil || s.path == "" {
		return nil
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var d PIISettings
	if err := json.Unmarshal(b, &d); err != nil {
		return err
	}
	// Validate what we loaded: an unknown template or category must not be
	// silently accepted. Templates are validated against the preset registry;
	// categories against the real built-in PII type labels (knownBuiltinType).
	if d.Template != "" {
		if !IsKnownTemplate(d.Template) {
			return &settingsErr{"saved template " + d.Template + " is not a known preset"}
		}
	}
	for _, c := range d.Categories {
		if !knownBuiltinType(c) {
			return &settingsErr{"saved category " + c + " is not a built-in PII type"}
		}
	}
	s.data = d
	return nil
}

type settingsErr struct{ msg string }

func (e *settingsErr) Error() string { return e.msg }

// Settings returns a copy of the current settings.
func (s *SettingsStore) Settings() PIISettings {
	if s == nil {
		return PIISettings{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.data
	out.Categories = append([]string(nil), s.data.Categories...)
	return out
}

// ApplyTemplate sets the active preset, expanding its categories. It returns
// an error for an unknown preset (the settings API then answers 400) so an
// operator typo never silently disables redaction.
func (s *SettingsStore) ApplyTemplate(name string) error {
	t, ok := TemplateByName(name)
	if !ok {
		return &settingsErr{"unknown template " + name}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Template = t.Name
	s.data.Categories = append([]string(nil), t.Pattern...)
	return s.persistLocked()
}

// SetCategories applies an explicit category list, clearing the preset
// selection. Unknown categories are rejected.
func (s *SettingsStore) SetCategories(cats []string) error {
	seen := map[string]bool{}
	var clean []string
	for _, c := range cats {
		if !knownBuiltinType(c) {
			return &settingsErr{"unknown category " + c}
		}
		if seen[c] {
			continue
		}
		seen[c] = true
		clean = append(clean, c)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Template = ""
	s.data.Categories = clean
	return s.persistLocked()
}

func (s *SettingsStore) persistLocked() error {
	if s == nil || s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
