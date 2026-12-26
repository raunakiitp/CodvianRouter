//go:build ignore

// Command gen-provider-visuals renders one SVG visual per live provider
// from the RUNNING Codvian Router dashboard. Every number is read from
// the live /dashboard/providers feed — provider id, name, enabled state,
// wire format, verification, model and key counts — never hard-coded.
// When no providers are registered it writes an honest empty-state note
// instead of inventing cards.
//
// Usage:
//
//	go run scripts/gen-provider-visuals.go --base http://127.0.0.1:20128 --key <gateway-key>
//
// Output: docs/provider-visuals/<safe-id>.svg per provider, plus
// docs/provider-visuals/manifest.txt recording source, provider, bytes
// and timestamp per visual. scripts/check-provider-visuals.sh verifies
// every visual exists, is well-formed SVG, and the disk count matches
// the live provider count.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type providerKey struct {
	ID          string `json:"id"`
	Role        string `json:"role"`
	Fingerprint string `json:"fingerprint"`
}

type provider struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Enabled      bool          `json:"enabled"`
	WireFormat   string        `json:"wire_format"`
	Verification string        `json:"verification"`
	AuthKind     string        `json:"auth_kind"`
	Models       int           `json:"models"`
	Keys         []providerKey `json:"keys"`
}

type providersFeed struct {
	Providers []provider `json:"providers"`
	Summary   struct {
		Total                     int `json:"total"`
		Enabled                   int `json:"enabled"`
		VerifiedFromDocs          int `json:"verified_from_docs"`
		FromReferenceMetadataOnly int `json:"from_reference_metadata_only"`
		Unverified                int `json:"unverified"`
	} `json:"summary"`
}

var (
	colPanel = "#0f172a"
	colEdge  = "#334155"
	colText  = "#e2e8f0"
	colMuted = "#94a3b8"
	colGreen = "#5bd6a0"
	colRed   = "#ff6b6b"
	colBlue  = "#6ea8fe"
	colAmber = "#f2b04a"
)

var safeName = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func esc(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, `"`, "&quot;")
	return s
}

func wrap(title, body, sourceLine string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 700 420" width="700" height="420" font-family="ui-sans-serif,Segoe UI,Roboto,Helvetica,Arial,sans-serif" role="img" aria-label="%s">
<rect width="700" height="420" fill="%s"/>
<rect x="1" y="1" width="698" height="418" rx="16" fill="none" stroke="%s"/>
<text x="32" y="52" fill="%s" font-size="24" font-weight="700">%s</text>
<text x="32" y="402" fill="%s" font-size="11">%s</text>
%s
</svg>`, esc(title+" — codvian-router provider"), colPanel, colEdge, colText, esc(title), colMuted, esc(sourceLine), body)
}

func kpi(x, y, w int, label, value, accent string) string {
	return fmt.Sprintf(`<g>
  <rect x="%d" y="%d" width="%d" height="78" rx="10" fill="#1e293b" stroke="%s"/>
  <rect x="%d" y="%d" width="5" height="78" rx="3" fill="%s"/>
  <text x="%d" y="%d" fill="%s" font-size="12">%s</text>
  <text x="%d" y="%d" fill="%s" font-size="26" font-weight="700">%s</text>
</g>`, x, y, w, colEdge, x, y, accent, x+18, y+28, colMuted, esc(label), x+18, y+60, colText, esc(value))
}

func safeID(id string) string {
	s := safeName.ReplaceAllString(id, "-")
	if s == "" {
		s = "provider"
	}
	return strings.ToLower(s)
}

func providerVisual(p provider) string {
	status := "disabled"
	accent := colRed
	if p.Enabled {
		status = "enabled"
		accent = colGreen
	}
	var keys []string
	for _, k := range p.Keys {
		fp := k.Fingerprint
		if len(fp) > 12 {
			fp = fp[:12] + "…"
		}
		keys = append(keys, fmt.Sprintf(`<text x="60" y="%d" fill="%s" font-size="11">• %s (%s)</text>`, 210+len(keys)*20, colMuted, esc(fp), esc(k.Role)))
	}
	keyList := strings.Join(keys, "")
	if len(p.Keys) == 0 {
		keyList = `<text x="60" y="210" fill="%s" font-size="12">No keys configured.</text>`
		keyList = fmt.Sprintf(keyList, colMuted)
	}
	body := fmt.Sprintf(`<text x="32" y="100" fill="%s" font-size="13">Provider</text>
<text x="32" y="122" fill="%s" font-size="20" font-weight="700">%s</text>
<text x="32" y="148" fill="%s" font-size="12">id: %s · wire format: %s · verification: %s</text>
<text x="32" y="172" fill="%s" font-size="12">auth kind: %s</text>
%s
%s
%s
%s
`, colMuted, colText, esc(p.Name), colMuted, esc(p.ID), esc(p.WireFormat), esc(p.Verification), colMuted, esc(p.AuthKind),
		kpi(32, 250, 200, "status", status, accent),
		kpi(252, 250, 200, "models", fmt.Sprintf("%d", p.Models), colBlue),
		kpi(472, 250, 200, "keys", fmt.Sprintf("%d", len(p.Keys)), colAmber),
		fmt.Sprintf(`<g class="rise"><rect x="32" y="320" width="636" height="64" rx="10" fill="#1e293b" stroke="%s"/></g>`, colEdge))
	return wrap("Provider: "+esc(p.Name), body, "Source: GET /dashboard/providers — provider record read live from the gateway.")
}

func main() {
	base := flag.String("base", "http://127.0.0.1:20128", "dashboard base URL")
	key := flag.String("key", "", "gateway key for auth")
	out := flag.String("out", "docs/provider-visuals", "output directory")
	manifest := flag.String("manifest", "docs/provider-visuals/manifest.txt", "visual manifest path")
	flag.Parse()

	if !strings.HasSuffix(*base, "/") {
		*base += "/"
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatalf("gen-provider-visuals: mkdir %s: %v", *out, err)
	}

	req, err := http.NewRequest("GET", strings.TrimRight(*base, "/")+"/dashboard/providers", nil)
	if err != nil {
		log.Fatalf("gen-provider-visuals: build request: %v", err)
	}
	if *key != "" {
		req.Header.Set("Authorization", "Bearer "+*key)
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		log.Fatalf("gen-provider-visuals: fetch /dashboard/providers: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		log.Fatalf("gen-provider-visuals: /dashboard/providers: status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var feed providersFeed
	if err := json.NewDecoder(resp.Body).Decode(&feed); err != nil {
		log.Fatalf("gen-provider-visuals: decode providers: %v", err)
	}

	var manifestLines []string
	manifestLines = append(manifestLines,
		"# Provider visuals — regenerated from the live dashboard by scripts/gen-provider-visuals.go",
		"# name\tsource\tprovider\tbytes\tsha256\tgenerated-at",
	)

	if len(feed.Providers) == 0 {
		empty := `<text x="32" y="200" fill="%s" font-size="14">No providers registered — honest empty state.</text>
<text x="32" y="224" fill="%s" font-size="12">Add one with POST /api/providers; each provider gets its own visual here.</text>`
		empty = fmt.Sprintf(empty, colMuted, colMuted)
		svg := wrap("Providers", empty, "Source: GET /dashboard/providers — zero live providers.")
		path := filepath.Join(*out, "empty.svg")
		if err := os.WriteFile(path, []byte(svg), 0o644); err != nil {
			log.Fatalf("gen-provider-visuals: write %s: %v", path, err)
		}
		sum := sha256.Sum256([]byte(svg))
		manifestLines = append(manifestLines, fmt.Sprintf("empty.svg\t%s\t(none)\t%d\t%s\t%s",
			"GET "+strings.TrimRight(*base, "/")+"/dashboard/providers", len(svg), hex.EncodeToString(sum[:]), time.Now().UTC().Format(time.RFC3339)))
		fmt.Printf("gen-provider-visuals: wrote %s (%d bytes)\n", path, len(svg))
	} else {
		for _, p := range feed.Providers {
			svg := providerVisual(p)
			name := safeID(p.ID) + ".svg"
			path := filepath.Join(*out, name)
			if err := os.WriteFile(path, []byte(svg), 0o644); err != nil {
				log.Fatalf("gen-provider-visuals: write %s: %v", path, err)
			}
			sum := sha256.Sum256([]byte(svg))
			manifestLines = append(manifestLines, fmt.Sprintf("%s\t%s\t%s\t%d\t%s\t%s",
				name, "GET "+strings.TrimRight(*base, "/")+"/dashboard/providers", p.ID, len(svg), hex.EncodeToString(sum[:]), time.Now().UTC().Format(time.RFC3339)))
			fmt.Printf("gen-provider-visuals: wrote %s (%d bytes)\n", path, len(svg))
		}
	}

	if err := os.WriteFile(*manifest, []byte(strings.Join(manifestLines, "\n")+"\n"), 0o644); err != nil {
		log.Fatalf("gen-provider-visuals: write manifest: %v", err)
	}
	fmt.Printf("gen-provider-visuals: wrote %d provider visual(s) to %s\n", len(feed.Providers), *out)
}
