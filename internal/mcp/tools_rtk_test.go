package mcp

import (
	"strings"
	"testing"
)

// A5-C8 RTK family: the three tools must answer from the real
// filter in internal/compress, not from canned data. These tests
// drive the registered tools through tools/call on a live server,
// so a registration or handler regression fails here.

func TestA5C8RTKPacksIsTheRealCatalog(t *testing.T) {
	sc := callTool(t, newTestServer(), "rtk_packs", map[string]any{})

	count, ok := sc["count"].(float64)
	if !ok || count <= 0 {
		t.Fatalf("count = %v, want a positive real pack count", sc["count"])
	}
	ids, _ := sc["pack_ids"].([]any)
	if len(ids) != int(count) {
		t.Errorf("pack_ids has %d entries but count says %v", len(ids), count)
	}
	levels, _ := sc["levels"].([]any)
	if len(levels) == 0 {
		t.Error("levels is empty; the filter has real intensity levels")
	}
	if claimed, ok := sc["savings_claimed"].(bool); !ok || claimed {
		t.Errorf("savings_claimed = %v, want false (this family never states a headline saving)", sc["savings_claimed"])
	}
}

func TestA5C8RTKDetectClassifiesRealOutput(t *testing.T) {
	text := "=== RUN   TestThing\n--- FAIL: TestThing (0.01s)\n    thing_test.go:42: boom\nFAIL\nFAIL\tgithub.com/x/y\n"
	sc := callTool(t, newTestServer(), "rtk_detect", map[string]any{"text": text, "command": "go test ./..."})

	if isOut, _ := sc["is_tool_output"].(bool); !isOut {
		t.Error("is_tool_output = false for a go test failure block")
	}
	if matched, _ := sc["matched"].(bool); !matched {
		t.Errorf("matched = false for a go test block (score %v)", sc["score"])
	}
	if score, _ := sc["score"].(float64); score <= 0 {
		t.Errorf("score = %v, want > 0 when matched", sc["score"])
	}
	if id, _ := sc["pack_id"].(string); id == "" {
		t.Error("pack_id is empty on a match; the detector must name the pack")
	}
	if lc, _ := sc["line_count"].(float64); int(lc) != 6 {
		t.Errorf("line_count = %v, want 6", sc["line_count"])
	}
	if _, leaked := sc["text"]; leaked {
		t.Error("rtk_detect echoed the input text; it is pure detection")
	}
}

func TestA5C8RTKFilterDropsLinesAndReportsRealCounts(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 40; i++ {
		sb.WriteString("ok  package/number")
		sb.WriteByte(byte('a' + i%26))
		sb.WriteString("\t0.01s\n")
	}
	text := sb.String() + "--- FAIL: TestBoom (0.00s)\n    boom_test.go:7: real failure\n"

	sc := callTool(t, newTestServer(), "rtk_filter",
		map[string]any{"text": text, "level": "aggressive", "command": "go test ./..."})

	linesIn, ok1 := sc["lines_in"].(float64)
	linesOut, ok2 := sc["lines_out"].(float64)
	if !ok1 || !ok2 {
		t.Fatalf("lines_in/lines_out missing: %v", sc)
	}
	if int(linesIn) == 0 {
		t.Error("lines_in = 0; the filter must count what it was given")
	}
	if int(linesOut) >= int(linesIn) {
		t.Errorf("lines_out (%v) >= lines_in (%v): aggressive filtering dropped nothing", linesOut, linesIn)
	}
	if dropped, _ := sc["dropped_lines"].(float64); int(dropped) == 0 {
		t.Error("dropped_lines = 0 but lines_out < lines_in")
	}
	filtered, _ := sc["filtered_text"].(string)
	if filtered == "" {
		t.Error("filtered_text is empty")
	}
	if !strings.Contains(filtered, "real failure") {
		t.Error("the failure line was dropped; failure lines are always kept")
	}
}

func TestA5C8RTKFilterRejectsOversizeInput(t *testing.T) {
	big := strings.Repeat("a", rtkMaxInputBytes+1)
	if code := callToolErr(t, newTestServer(), "rtk_filter", map[string]any{"text": big}); code == 0 {
		t.Fatalf("oversize input was accepted; want an invalid-params refusal")
	}
}

func TestA5C8RTKFilterRejectsUnknownLevel(t *testing.T) {
	if code := callToolErr(t, newTestServer(), "rtk_filter", map[string]any{"text": "x", "level": "ultra"}); code == 0 {
		t.Fatalf("unknown level accepted; want invalid-params")
	}
}
