package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestGatewayKeyRoutingOverridesPersistAndValidate(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	key, _, err := IssueKey("routing-overrides", []string{"chat"}, 0)
	if err != nil {
		t.Fatalf("IssueKey: %v", err)
	}
	key.RoutingOverrides = map[string]string{
		"model-a": "cheapest",
		"*":       "priority",
	}
	if err := cfg.AddGatewayKey(key); err != nil {
		t.Fatalf("AddGatewayKey: %v", err)
	}

	path := filepath.Join(t.TempDir(), "config.json")
	if err := cfg.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	stored, ok := loaded.FindGatewayKey(key.ID)
	if !ok {
		t.Fatalf("loaded config has no key %s", key.ID)
	}
	if got := stored.RoutingOverrides["model-a"]; got != "cheapest" {
		t.Fatalf("persisted model-a override = %q, want cheapest", got)
	}
	if got := stored.RoutingOverrides["*"]; got != "priority" {
		t.Fatalf("persisted wildcard override = %q, want priority", got)
	}

	key.RoutingOverrides = map[string]string{"model-a": "not-a-strategy"}
	cfg.GatewayKeys[0] = key
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "routing_overrides") {
		t.Fatalf("Validate unknown strategy error = %v, want routing_overrides error", err)
	}

	key.RoutingOverrides = map[string]string{"": "cheapest"}
	cfg.GatewayKeys[0] = key
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "routing_overrides") {
		t.Fatalf("Validate empty model error = %v, want routing_overrides error", err)
	}
}
