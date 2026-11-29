// A5-C4: the MCP catalog compression counters, asserted on the live
// HTTP feeds. GET /dashboard/mcp and GET /api/mcp/tools must report
// the switch and the measured byte counts over exactly the tools they
// serve — a counter that disagrees with the payload it describes is
// worse than no counter, so every number here is recomputed from the
// response body rather than trusted.
package server

import (
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/mcp"
)

// a5c4FeedMCPTools re-encodes the feed's tool list AS THE MCP PAYLOAD:
// name, description and inputSchema only. The feed entry additionally
// carries `scopes`, which is dashboard/management metadata and is NOT
// part of what tools/list sends — so the compression counters (measured
// over []mcp.Tool by design) are compared against this projection, not
// against the feed envelope. Comparing the envelope would over-report
// the served bytes by the scope list and make an honest counter look
// wrong.
func a5c4FeedMCPTools(t *testing.T, tools []mcpToolFeed) (string, int) {
	t.Helper()
	payload := make([]mcp.Tool, 0, len(tools))
	for _, ft := range tools {
		payload = append(payload, mcp.Tool{Name: ft.Name, Description: ft.Description, InputSchema: ft.InputSchema})
	}
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		t.Fatalf("encode feed tools: %v", err)
	}
	return strings.TrimSuffix(buf.String(), "\n"), len(payload)
}

// TestA5C4DashboardFeedReportsCompressionCounter: with the option ON,
// GET /dashboard/mcp advertises compressed tool text and reports a
// ratio above 1.0 whose byte counts match the served payload.
func TestA5C4DashboardFeedReportsCompressionCounter(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithCompressedDescriptions(true))
	rec := doReq(t, srv, http.MethodGet, "/dashboard/mcp", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard/mcp status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var out mcpResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v (body %q)", err, rec.Body.String())
	}

	if !out.Compressed {
		t.Fatal("dashboard feed reports compressed=false with WithCompressedDescriptions(true)")
	}
	if out.RawBytes == 0 || out.CompressedBytes == 0 {
		t.Fatalf("dashboard counters are unpopulated: raw=%d compressed=%d", out.RawBytes, out.CompressedBytes)
	}
	if out.CompressedBytes >= out.RawBytes {
		t.Fatalf("dashboard reports no saving: raw=%d compressed=%d", out.RawBytes, out.CompressedBytes)
	}
	if out.SavedBytes != out.RawBytes-out.CompressedBytes {
		t.Errorf("saved_bytes = %d, want %d", out.SavedBytes, out.RawBytes-out.CompressedBytes)
	}
	wantRatio := float64(out.RawBytes) / float64(out.CompressedBytes)
	if math.Abs(out.Ratio-wantRatio) > 1e-9 {
		t.Errorf("ratio = %f, want %f (raw/compressed)", out.Ratio, wantRatio)
	}
	if out.Ratio <= 1.0 {
		t.Fatalf("dashboard ratio = %f, want > 1.0", out.Ratio)
	}

	// The counters must describe the payload actually served: the
	// served tool text re-encoded must be exactly CompressedBytes.
	served, n := a5c4FeedMCPTools(t, out.Tools)
	if n != len(out.Tools) {
		t.Fatalf("projected %d tools, feed served %d", n, len(out.Tools))
	}
	if got := len(served); got != out.CompressedBytes {
		t.Errorf("compressed_bytes = %d but the served tool definitions encode to %d bytes", out.CompressedBytes, got)
	}
	// And the served text really is the compressed text — a feed that
	// reported counters while sending the raw descriptions would pass
	// every check above.
	rawByDesc := 0
	for _, ft := range out.Tools {
		for _, rt := range mcp.Tools() {
			if rt.Name == ft.Name && rt.Description == ft.Description {
				rawByDesc++
			}
		}
	}
	if rawByDesc == len(out.Tools) {
		t.Fatal("dashboard served the raw descriptions while reporting compression counters")
	}
	t.Logf("dashboard: %d -> %d bytes, %d saved, ratio %.4f over %d tools",
		out.RawBytes, out.CompressedBytes, out.SavedBytes, out.Ratio, len(out.Tools))
}

// TestA5C4ToolsEndpointReportsCompressionCounter does the same for
// GET /api/mcp/tools, including the nested compression block.
func TestA5C4ToolsEndpointReportsCompressionCounter(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithCompressedDescriptions(true))
	rec := doReq(t, srv, http.MethodGet, "/api/mcp/tools", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/mcp/tools status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var out mcpToolsCatalog
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v (body %q)", err, rec.Body.String())
	}
	if len(out.Tools) != len(mcp.Tools()) {
		t.Fatalf("tools = %d, want %d", len(out.Tools), len(mcp.Tools()))
	}
	if !out.Compressed || !out.Compression.Enabled {
		t.Fatalf("compressed=%v compression.enabled=%v, want both true", out.Compressed, out.Compression.Enabled)
	}
	if out.Ratio <= 1.0 {
		t.Fatalf("ratio = %f, want > 1.0", out.Ratio)
	}
	// The nested block and the promoted flat fields are one source.
	if out.Compression.RawBytes != out.RawBytes || out.Compression.CompressedBytes != out.CompressedBytes ||
		out.Compression.SavedBytes != out.SavedBytes || out.Compression.Ratio != out.Ratio {
		t.Errorf("nested compression block disagrees with the flat fields: %+v vs raw=%d comp=%d saved=%d ratio=%f",
			out.Compression, out.RawBytes, out.CompressedBytes, out.SavedBytes, out.Ratio)
	}
	served, n := a5c4FeedMCPTools(t, out.Tools)
	if n != len(out.Tools) {
		t.Fatalf("projected %d tools, feed served %d", n, len(out.Tools))
	}
	if got := len(served); got != out.CompressedBytes {
		t.Errorf("compressed_bytes = %d but the served tool definitions encode to %d bytes", out.CompressedBytes, got)
	}
	t.Logf("/api/mcp/tools: %d -> %d bytes, ratio %.4f", out.RawBytes, out.CompressedBytes, out.Ratio)
}

// TestA5C4DefaultIsOff pins the default: with no option the feeds
// report the switch off and a ratio of exactly 1.0, so the "> 1.0"
// assertion in the tests above can only pass because the compressor
// ran — it cannot pass by accident on a server that never compressed.
func TestA5C4DefaultIsOff(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{})
	for _, path := range []string{"/dashboard/mcp", "/api/mcp/tools"} {
		rec := doReq(t, srv, http.MethodGet, path, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, rec.Code)
		}
		var probe struct {
			Compressed      bool    `json:"compressed"`
			RawBytes        int     `json:"raw_bytes"`
			CompressedBytes int     `json:"compressed_bytes"`
			SavedBytes      int     `json:"saved_bytes"`
			Ratio           float64 `json:"ratio"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &probe); err != nil {
			t.Fatalf("GET %s: decode: %v", path, err)
		}
		if probe.Compressed {
			t.Errorf("%s: compressed = true with no option set, want false (off by default)", path)
		}
		if probe.Ratio != 1.0 || probe.SavedBytes != 0 {
			t.Errorf("%s: off-state counters ratio=%f saved=%d, want 1.0 and 0", path, probe.Ratio, probe.SavedBytes)
		}
		if probe.RawBytes == 0 || probe.RawBytes != probe.CompressedBytes {
			t.Errorf("%s: off-state counters raw=%d compressed=%d, want equal and non-zero", path, probe.RawBytes, probe.CompressedBytes)
		}
	}
}
