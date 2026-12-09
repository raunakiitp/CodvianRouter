package server

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
)

func TestDebugToggle(t *testing.T) {
	cfg := config.DefaultConfig(t.TempDir())
	cfg.Bridges = &config.BridgesConfig{Enable: true, Describe: &config.BridgeModel{Enabled: false}}
	_, adminKey := issueScopedKey(t, cfg, "bridge-admin", []string{"chat", "models", "admin"})
	srv := newTestServer(t, &mbEngine{fakeEngine: &fakeEngine{}}, WithConfig(cfg),
		WithConfigPersist(func() error { return nil }))
	rec := doReq(t, srv, http.MethodPatch, "/api/settings/modality", `{"describe":{"enabled":true}}`, adminKey)
	fmt.Printf("RESULT code=%d body=%.500s\n", rec.Code, rec.Body.String())
	fmt.Printf("RESULT cfg.Enabled=%v\n", cfg.Bridges.Describe.Enabled)
}
