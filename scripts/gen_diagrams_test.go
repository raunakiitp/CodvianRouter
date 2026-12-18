package main

import (
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// expectedDiagrams is the fixed set of fifteen diagrams the demo ships.
var expectedDiagrams = []string{
	"01-dashboard-home.svg",
	"02-providers.svg",
	"03-add-key-flow.svg",
	"04-routing-flow.svg",
	"05-failover-flow.svg",
	"06-strategies.svg",
	"07-usage.svg",
	"08-cost.svg",
	"09-evals.svg",
	"10-webhooks.svg",
	"11-guardrails.svg",
	"12-org.svg",
	"13-routing-trace.svg",
	"14-eval-scorecard.svg",
	"15-strategy-weights.svg",
}

func hasAnimation(svg string) bool {
	return strings.Contains(svg, "<animate") || strings.Contains(svg, "@keyframes")
}

func wellFormed(t *testing.T, name, svg string) {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(svg))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Errorf("%s: not well-formed XML: %v", name, err)
			return
		}
	}
}

// TestGeneratedDiagramsOnDisk pins the committed artifacts: all fifteen
// diagrams exist, are well-formed XML, and carry real animation. This is
// the Go mirror of scripts/check-diagrams.sh — without the generator
// producing real, animated SVGs, it fails.
func TestGeneratedDiagramsOnDisk(t *testing.T) {
	dir := filepath.Join("..", "docs", "diagrams")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	svgs := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".svg") {
			svgs++
		}
	}
	if svgs != len(expectedDiagrams) {
		t.Errorf("expected %d SVGs in %s, found %d", len(expectedDiagrams), dir, svgs)
	}
	for _, name := range expectedDiagrams {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("missing diagram %s: %v", name, err)
			continue
		}
		svg := string(b)
		if !strings.Contains(svg, "<svg") {
			t.Errorf("%s: not an SVG", name)
		}
		wellFormed(t, name, svg)
		if !hasAnimation(svg) {
			t.Errorf("%s: contains no animation element or @keyframes", name)
		}
	}
}

// TestRenderHelpersProduceAnimatedSVG proves every render function emits a
// real SVG document with animation, even on empty input — so an empty
// store yields an honest empty-state diagram, never a blank or animated-less
// one.
func TestRenderHelpersProduceAnimatedSVG(t *testing.T) {
	cases := map[string]string{
		"dashboardHome":   dashboardHome(Overview{Range: "24h"}),
		"providersView":   providersView(providersFeed{}),
		"addKeyFlow":      addKeyFlow(addProvider{Name: "mock-a", Models: []string{"bench-model"}, Enabled: true, RoutingLive: true}),
		"routingFlow":     routingFlow(traceFeed{}, modelsFeed{}),
		"failoverFlow":    failoverFlow(traceFeed{}, cooldownFeed{}),
		"strategiesView":  strategiesView(strategiesFeed{}),
		"usageView":       usageView(usageFeed{}),
		"costView":        costView(costsFeed{}),
		"evalsView":       evalsView(evalsFeed{}),
		"webhooksView":    webhooksView(webhooksFeed{}),
		"guardrailsView":  guardrailsView(guardrailsFeed{}),
		"orgView":         orgView(orgFeed{}),
		"traceTimeline":   traceTimeline(traceFeed{}),
		"evalScorecard":   evalScorecard(evalsFeed{}),
		"strategyWeights": strategyWeights(strategiesFeed{}),
	}
	for name, svg := range cases {
		if !strings.HasPrefix(svg, "<?xml") || !strings.Contains(svg, "<svg") {
			t.Errorf("%s: did not render an SVG document", name)
		}
		if !hasAnimation(svg) {
			t.Errorf("%s: render output has no animation", name)
		}
		wellFormed(t, name, svg)
	}
}
