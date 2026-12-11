// Table-driven tests for the live-eval spend cap parser and the setup
// refusals of a capped run: an unparseable, zero or negative cap is an
// error (never a silently unlimited run), and a run missing any piece
// of its wiring (engine, ledger, prices, model, priced model) refuses
// before the first provider call.
package evalharness

import (
	"context"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestParseCapUSDTable pins the cap grammar: empty = the shipped
// default; any other value must parse as a positive dollar amount.
func TestParseCapUSDTable(t *testing.T) {
	cases := []struct {
		raw     string
		want    float64
		wantErr string
	}{
		{"", DefaultMaxSpendUSD, ""},
		{"2.5", 2.5, ""},
		{"10", 10, ""},
		{"0.0001", 0.0001, ""},
		{"0", 0, "must be > 0"},
		{"-1", 0, "must be > 0"},
		{"abc", 0, "is not a number"},
		{"$5", 0, "is not a number"},
	}
	for _, tc := range cases {
		got, err := ParseCapUSD(tc.raw)
		if tc.wantErr != "" {
			if err == nil {
				t.Errorf("ParseCapUSD(%q) = %v; want an error containing %q", tc.raw, got, tc.wantErr)
			} else if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("ParseCapUSD(%q) err = %q; want it to contain %q", tc.raw, err.Error(), tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseCapUSD(%q) = %v; want no error", tc.raw, err)
		}
		if got != tc.want {
			t.Errorf("ParseCapUSD(%q) = %v; want %v", tc.raw, got, tc.want)
		}
	}
}

// TestCapFromEnvTable: the env reader is the parser applied to the
// named variable — unset means the default cap, garbage means a loud
// error.
func TestCapFromEnvTable(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		want    float64
		wantErr bool
	}{
		{"unset", "", DefaultMaxSpendUSD, false},
		{"valid", "3.25", 3.25, false},
		{"negative", "-2", 0, true},
		{"garbage", "lots", 0, true},
	}
	for _, tc := range cases {
		env := map[string]string{EnvMaxSpendUSD: tc.value}
		got, err := CapFromEnv(func(key string) string { return env[key] })
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: CapFromEnv = %v; want an error", tc.name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: CapFromEnv err = %v; want no error", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s: CapFromEnv = %v; want %v", tc.name, got, tc.want)
		}
	}
}

// stubEngine satisfies the harness's engine interface; refusals must
// happen before it is ever called.
type stubEngine struct{}

func (stubEngine) Chat(context.Context, provider.ChatRequest) (*provider.ChatResponse, error) {
	panic("engine must not be called on a refused run")
}

// TestRunSetupRefusals: every missing piece of wiring is refused with
// an error naming the piece — a live run must never start half-wired.
func TestRunSetupRefusals(t *testing.T) {
	type mutation func(c *Config)
	cases := []struct {
		name    string
		mutate  mutation
		wantErr string
	}{
		{"no engine", func(c *Config) { c.Engine = nil }, "no engine"},
		{"no ledger", func(c *Config) { c.Ledger = nil }, "no ledger"},
		{"no prices", func(c *Config) { c.Prices = nil }, "no prices"},
		{"no model", func(c *Config) { c.Model = "" }, "no model"},
		{"zero cap", func(c *Config) { c.CapUSD = 0 }, "cap"},
		{"negative cap", func(c *Config) { c.CapUSD = -1 }, "cap"},
		{"unpriced model", func(c *Config) { c.Model = "unpriced-model" }, "unpriced"},
	}
	base := func(t *testing.T) *Config {
		t.Helper()
		led, err := ledger.Open(t.TempDir() + "/cap.db")
		if err != nil {
			t.Fatalf("open ledger: %v", err)
		}
		t.Cleanup(func() { _ = led.Close() })
		prices := ledger.Prices{
			ledger.PriceKey{Provider: "p", Model: "priced-model"}: ledger.ModelPrice{
				PromptPerToken: 1e-6, CompletionPerToken: 2e-6,
			},
		}
		return &Config{
			Engine:   stubEngine{},
			Ledger:   led,
			Prices:   prices,
			Model:    "priced-model",
			CapUSD:   5,
			MaxCases: 1,
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base(t)
			tc.mutate(cfg)
			_, err := cfg.Run(t.Context(), nil)
			if err == nil {
				t.Fatalf("Run accepted a %s-less config", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q; want it to contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}
