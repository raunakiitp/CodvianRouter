// A5-C8 — RTK family: the tool-output compression surface.
//
// What this family is, and what it is NOT. The backing capability
// already exists in this repo: internal/compress/rtk.go implements
// the RTK tool-output filter (18 packs, 3 levels, failure and
// summary lines always kept, whole lines only). These tools expose
// that implementation as three read-only MCP tools:
//
//   - rtk_packs     — the real implemented pack catalog
//     (compress.RTKPackIDs + RTKPackCount).
//   - rtk_detect    — which pack the real detector picks for a
//     given text/command (compress.DetectRTKPack),
//     plus whether the text reads as tool output
//     at all (compress.IsToolOutput).
//   - rtk_filter    — runs the real filter
//     (compress.FilterRTKText) and reports what it
//     actually changed: lines in/out, dropped
//     lines, omitted lines, the matched pack, and
//     the filtered text.
//
// Every number in a reply comes from a live call into
// internal/compress at request time. Nothing is cached, nothing
// is pre-computed, and no savings percentage is advertised: the
// filter returns line counts and the caller can compute whatever
// ratio it wants, but this package never states a headline number
// the code did not measure (rtk.go makes the same refusal in its
// own header — no "60-90%" claim).
//
// The master scope names an "RTK discover/learn" family. DISCOVER
// is buildable and is what these tools do. LEARN is NOT, and no
// tool here pretends otherwise: internal/compress/rtk.go has no
// learned state at all — no per-pack statistics, no hit counters,
// no adaptation between calls. `grep -rn learn internal/compress/`
// is empty. A "learn" tool would have to read counters that do not
// exist, so it is refused in docs/decisions/a5-c8-tool-families.md
// rather than stubbed with a fake payload.
//
// Scopes: all three are pure reads (a filter run mutates nothing
// and spends no quota), so the whole family takes the existing
// mcp:read:compression scope — the same scope compression_analytics
// already requires. Adding no new scope keeps the set at 21 and
// avoids inventing an authorization category for a read.
package mcp

import (
	"sort"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/compress"
)

// rtkMaxInputBytes caps the text a caller may submit to rtk_filter
// / rtk_detect. The filter is pure CPU over the submitted text, so
// the only real risk is a caller forcing an expensive run through
// a long string: 256 KiB is far beyond any real tool output (the
// stdio transport caps a whole JSON-RPC line at 1 MiB, so this
// leaves room for the envelope) and still bounds the work. Over
// the cap is an invalid-params refusal, never a silent truncation
// — truncating would report line counts for text the caller never
// submitted.
const rtkMaxInputBytes = 256 * 1024

func init() {
	RegisterToolScopes("rtk_packs", ScopeReadCompression)
	RegisterTool(Tool{
		Name: "rtk_packs",
		Description: "The RTK tool-output filter's real implemented pack catalog: pack ids in detection-priority order, their count, and the available intensity levels. " +
			"The count is the real one reported by internal/compress at call time (18 today) — not the number published upstream, and no savings percentage is claimed anywhere in this reply.",
		InputSchema: emptySchema(),
	}, toolRTKPacks)

	RegisterToolScopes("rtk_detect", ScopeReadCompression)
	RegisterTool(Tool{
		Name: "rtk_detect",
		Description: "Classify command/tool output with the real RTK detector: which pack matches (id and score; empty when none does), whether the text reads as tool output at all, and the text's line count. " +
			"Pure detection — the text is not returned and nothing is filtered or stored.",
		InputSchema: schemaProps(map[string]any{
			"text":    strProp("The command/tool output to classify (required, at most 256 KiB)."),
			"command": strProp("Optional shell command that produced the text, e.g. \"go test ./...\". A command-prefix match scores 10; content signals score 1 each."),
		}, []string{"text"}),
	}, toolRTKDetect)

	RegisterToolScopes("rtk_filter", ScopeReadCompression)
	RegisterTool(Tool{
		Name: "rtk_filter",
		Description: "Filter command/tool output with the real RTK implementation and report what it actually changed: lines in/out, dropped and omitted line counts, whether output differs, and the matched pack id. " +
			"Failure and summary lines are always kept and whole lines are never cut mid-string (properties of the underlying filter). Level \"\" (the default) returns the text unchanged. No provider is called and no quota is spent.",
		InputSchema: schemaProps(map[string]any{
			"text":    strProp("The command/tool output to filter (required, at most 256 KiB)."),
			"level":   strProp("Intensity level: \"minimal\", \"standard\", \"aggressive\", or \"\" for disabled (returns the text unchanged). Omitted means the standard level."),
			"command": strProp("Optional shell command that produced the text; used for pack detection."),
		}, []string{"text"}),
	}, toolRTKFilter)
}

// rtkLevelNames returns the three real levels, in ascending
// intensity. It is derived from compress.ParseRTKLevel, so a level
// that stopped parsing would disappear from the reply instead of
// being advertised by a hardcoded list that had drifted.
func rtkLevelNames() []string {
	var out []string
	for _, name := range []string{"minimal", "standard", "aggressive"} {
		if _, ok := compress.ParseRTKLevel(name); ok {
			out = append(out, name)
		}
	}
	return out
}

func toolRTKPacks(s *Server, args map[string]any) (map[string]any, string) {
	ids := compress.RTKPackIDs()
	// The catalog order IS detection priority (DetectRTKPack tries
	// packs in catalog order and the first best score wins), so the
	// ids are reported as-is rather than sorted: sorting would
	// throw away the one fact the order carries.
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	return toolResult(map[string]any{
		"count":               compress.RTKPackCount(),
		"pack_ids":            ids,
		"pack_ids_sorted":     sorted,
		"levels":              rtkLevelNames(),
		"order":               "detection-priority: DetectRTKPack tries packs in this order and keeps the first best score, so an earlier pack wins a tie",
		"savings_claimed":     false,
		"savings_note":        "no savings percentage is reported: the filter returns line counts only, and this server states none it did not measure",
		"packs_documented_as": "the implemented set only; packs the upstream reference defines but this implementation does not ship are absent rather than listed",
	}), ""
}

// rtkTextArg validates the shared "text" argument: present, a
// string, non-empty after trimming, and within the size cap. The
// refusals name the argument and never echo the text back.
func rtkTextArg(tool string, args map[string]any) (string, string) {
	raw, ok := args["text"]
	if !ok {
		return "", tool + `: a string argument "text" is required`
	}
	text, ok := raw.(string)
	if !ok {
		return "", tool + `: argument "text" must be a string`
	}
	if strings.TrimSpace(text) == "" {
		return "", tool + `: argument "text" must not be empty`
	}
	if len(text) > rtkMaxInputBytes {
		return "", tool + ": argument \"text\" exceeds the 256 KiB cap; split the output or raise the cap in internal/mcp/tools_rtk.go"
	}
	return text, ""
}

func rtkCommandArg(args map[string]any) (string, string) {
	raw, ok := args["command"]
	if !ok || raw == nil {
		return "", ""
	}
	cmd, ok := raw.(string)
	if !ok {
		return "", `argument "command" must be a string`
	}
	return cmd, ""
}

func toolRTKDetect(s *Server, args map[string]any) (map[string]any, string) {
	text, errMsg := rtkTextArg("rtk_detect", args)
	if errMsg != "" {
		return nil, errMsg
	}
	command, errMsg := rtkCommandArg(args)
	if errMsg != "" {
		return nil, "rtk_detect: " + errMsg
	}
	pack, score := compress.DetectRTKPack(text, command)
	out := map[string]any{
		"command":         command,
		"is_tool_output":  compress.IsToolOutput(text),
		"matched":         score > 0,
		"score":           score,
		"line_count":      len(strings.Split(text, "\n")),
		"byte_count":      len(text),
		"detection_notes": "score is a command-prefix match (10) plus one point per matching content signal; 0 means no pack matched",
	}
	if score > 0 {
		out["pack_id"] = pack.ID
		out["pack_category"] = pack.Category
	}
	return toolResult(out), ""
}

func toolRTKFilter(s *Server, args map[string]any) (map[string]any, string) {
	text, errMsg := rtkTextArg("rtk_filter", args)
	if errMsg != "" {
		return nil, errMsg
	}
	command, errMsg := rtkCommandArg(args)
	if errMsg != "" {
		return nil, "rtk_filter: " + errMsg
	}
	// Omitted level means standard, matching the filter's own
	// documented default; an explicitly empty string means
	// disabled and must round-trip as disabled, so the two cases
	// are distinguished here rather than collapsed by a zero value.
	levelName := "standard"
	if raw, ok := args["level"]; ok && raw != nil {
		s, ok := raw.(string)
		if !ok {
			return nil, `rtk_filter: argument "level" must be a string`
		}
		levelName = s
	}
	level, ok := compress.ParseRTKLevel(levelName)
	if !ok {
		return nil, `rtk_filter: unknown level "` + levelName + `" (want "minimal", "standard", "aggressive", or "" for disabled)`
	}
	filtered, res := compress.FilterRTKText(text, level, command)
	out := map[string]any{
		"level":              string(res.Level),
		"disabled":           level == "",
		"command":            command,
		"applied":            res.Applied,
		"lines_in":           res.LinesIn,
		"lines_out":          res.LinesOut,
		"dropped_lines":      res.DroppedLines,
		"omitted_lines":      res.OmittedLines,
		"filtered_text":      filtered,
		"filtered_bytes":     len(filtered),
		"original_bytes":     len(text),
		"failure_lines_kept": true,
		"whole_lines_only":   true,
		"savings_pct":        nil,
		"savings_pct_note":   "deliberately null: line counts are reported, a savings percentage is not, because the filter measures no token count",
	}
	if res.PackID != "" {
		out["pack_id"] = res.PackID
	}
	return toolResult(out), ""
}
