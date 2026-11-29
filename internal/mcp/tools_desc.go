// Package mcp - A5-C4: lossless description compression for the tool
// catalog the server advertises.
//
// # Problem
//
// The catalog this server announces over tools/list, tool_search,
// GET /api/mcp/tools and GET /dashboard/mcp carries ~15.5 KB of
// description + schema text (compact JSON, measured over the 32
// registered tools - see the ratio test). Every byte of it is sent
// to every client that fetches the catalog, and clients re-fetch
// it. Two classes of bytes in that payload carry no decision value
// for a client deciding WHEN to call a tool and HOW to fill its
// arguments:
//
//  1. PUNCTUATION AND LAYOUT NOISE. Space before punctuation, runs
//     of repeated spaces, and the em dash standing in for a colon.
//     None of it changes a sentence's meaning, and an em dash is
//     three UTF-8 bytes on the wire.
//  2. SCHEMA BOILERPLATE THAT RESTATES THE ENVELOPE. Every tool's
//     input schema is a JSON-Schema object whose root-level
//     "properties":{} (the 14 tools that take no arguments) and
//     "type":"object" repeat a constant. "No arguments" is exactly
//     what an absent properties keyword means, and a JSON-Schema
//     properties keyword only ever applies to an object instance,
//     so "type":"object" beside a property map is implied. The same
//     duplication appears at property level: a property listed in
//     `required` whose description also says "(required)", and -
//     the biggest one - 17 properties whose description opens with
//     the word "Optional" while the property is absent from
//     `required`. In both cases the schema's own `required` array
//     already states the fact and the prose repeats it.
//
// # What this file does, and what it provably does not do
//
// CompressToolCatalog rewrites every tool definition through one
// deterministic pass and returns both the compressed list and the
// byte counts, so the saving is measured rather than asserted:
//
//   - canonical text: em/en dash to "-", non-breaking space to
//     space, runs of spaces collapsed, space before , . ; : ! ? ) ]
//     dropped, outer whitespace trimmed. Applied to tool
//     descriptions and property descriptions alike.
//   - optionality: "Optional " is dropped from a property
//     description only when the property is NOT in `required` (that
//     absence already says "optional"); "(required)" is dropped from
//     a property description only when the property IS in
//     `required` (that presence already says "required").
//   - envelope: "properties":{} is dropped (equivalent to an absent
//     properties keyword: "no properties defined"), and a root
//     "type":"object" is dropped only when the root also carries a
//     non-empty properties map - a bare {"type":"object"} is a
//     free-form object, a real constraint, and is left alone.
//
// EVERYTHING ELSE IS PRESERVED VERBATIM. This pass never drops a
// sentence, a clause, an imperative, a parameter name, a tool name
// cross-reference, a numeric bound, an enum value, an error or
// status token, or a warning prefix (DESTRUCTIVE:, Read-only:). It
// is not a summariser, it does not paraphrase, and it does not tidy
// prose: the only edits are the three classes above, each of which
// either removes bytes that carry no meaning at all (class 1) or
// removes a redundancy whose information is preserved elsewhere in
// the same payload (classes 2 and 3) - the `required` array and
// JSON-Schema's own semantics. That is what "lossless" means here,
// and the tests pin the property mechanically: the round-trip test
// re-extracts every parameter name, every numeric bound, every
// quoted token and every status word from the raw catalog and
// requires each one to still appear after compression, tool by tool.
//
// The pass is idempotent (compressing twice equals compressing
// once) and deterministic (only property descriptions are touched,
// and only in place, so map iteration order cannot affect output).
// It does not mutate the registry: the inputs are deep-copied first,
// so Tools() - and therefore every other consumer - is untouched.
//
// # Wiring
//
// Off by default, exactly like the cardinality controls in
// tools_search.go, and switched on through the same three layers:
//
//	config:  {"mcp": {"compress_descriptions": true}}
//	env:     CODVIAN_MCP_COMPRESS_DESCRIPTIONS=1 (or true/on/yes)
//	CLI:     --mcp-compress-descriptions[=true|false]
//
// Precedence is the operator's most local choice winning: the CLI
// flag, then the environment variable, then the config file (see
// CompressDescriptionsEnabled). The resolved boolean reaches the
// server as Option WithCompressedDescriptions, and the server state
// it promotes is what tools/list (mcp.go, tools/list case) and the
// two HTTP feeds (internal/server/mcp.go) read, so the switch is
// observable on the wire and the counters below are measured over
// exactly the bytes sent.
package mcp

import (
	"encoding/json"
	"strings"
)

// emDash is the em dash the catalog uses in place of a colon. It is
// three UTF-8 bytes on the wire and reads identically in prose, so
// canonical text replaces it with a hyphen rather than deleting it -
// deletion could join two words.
const emDash = "\u2014"

// enDash is the en dash (used in numeric ranges). Same reasoning: a
// hyphen is one byte and carries the same range reading.
const enDash = "\u2013"

// CatalogCompression is the measurement returned alongside the
// compressed catalog. RawBytes and CompressedBytes are the size of
// the catalog encoded exactly as the wire encoder writes it: compact
// JSON of the []Tool list, UTF-8, no HTML escaping. Ratio is
// therefore a real measurement of the payload the server advertises,
// not an estimate over description strings alone.
type CatalogCompression struct {
	// Enabled reports whether the compressed definitions are the
	// ones being announced (it mirrors the resolved option, so a
	// client reading a feed can tell which catalog it holds).
	Enabled bool `json:"enabled"`
	// RawBytes is the byte length of the uncompressed catalog.
	RawBytes int `json:"raw_bytes"`
	// CompressedBytes is the byte length of the compressed catalog.
	CompressedBytes int `json:"compressed_bytes"`
	// SavedBytes is RawBytes - CompressedBytes (never negative).
	SavedBytes int `json:"saved_bytes"`
	// Ratio is RawBytes / CompressedBytes (1.0 when nothing is
	// saved), so a caller can assert a real reduction without
	// dividing by hand.
	Ratio float64 `json:"ratio"`
	// Tools is the number of tool definitions in the catalog.
	Tools int `json:"tools"`
}

// wireJSON encodes v exactly as the HTTP and stdio encoders do:
// compact, UTF-8, no HTML escaping. Byte counts are taken from this
// encoding so the measurement matches the advertised payload. An
// encoding error (impossible for []Tool - no channels, funcs or
// NaNs) yields nil, which measures as zero rather than panicking.
func wireJSON(v any) []byte {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil
	}
	// Encode appends a newline; the wire encoders strip it, so the
	// measurement must too.
	return []byte(strings.TrimSuffix(buf.String(), "\n"))
}

// CompressToolCatalog compresses every tool definition in tools and
// returns the compressed copies plus the measured byte counts. The
// input slice and every Tool, InputSchema map and nested map in it
// are left untouched - the definitions are deep-copied first - so
// the caller's catalog (mcp.Tools() in practice) is unchanged and
// other consumers keep serving the raw text.
//
// The transformation is deterministic and idempotent; see the
// package comment for the exact rules and what they preserve.
func CompressToolCatalog(tools []Tool) ([]Tool, CatalogCompression) {
	out := make([]Tool, 0, len(tools))
	for _, t := range tools {
		out = append(out, compressTool(t))
	}
	m := MeasureCatalogCompression(tools, out)
	m.Enabled = true
	return out, m
}

// MeasureCatalogCompression reports the byte measurement of raw
// against compressed. Both lists are normally the same catalog before
// and after CompressToolCatalog; a caller that passes unrelated lists
// still gets an honest measurement of what it passed.
func MeasureCatalogCompression(raw, compressed []Tool) CatalogCompression {
	r := len(wireJSON(raw))
	c := len(wireJSON(compressed))
	m := CatalogCompression{
		RawBytes:        r,
		CompressedBytes: c,
		Tools:           len(raw),
	}
	if r > c {
		m.SavedBytes = r - c
	}
	switch {
	case c > 0:
		m.Ratio = float64(r) / float64(c)
	case r > 0:
		// Compressed to nothing: report the raw size so the field
		// stays a usable number instead of an infinity.
		m.Ratio = float64(r)
	default:
		m.Ratio = 1
	}
	return m
}

// compressTool returns a deep-copied, compressed definition of t. The
// copy is what makes the pass side-effect free: Tools() returns the
// registry's own Tool values (whose InputSchema maps are shared), so
// writing into them in place would leak the compressed text into
// every other reader.
func compressTool(t Tool) Tool {
	cp := Tool{Name: t.Name, Description: canonicalText(t.Description)}
	if t.InputSchema == nil {
		return cp
	}
	schema, ok := deepCopyJSON(t.InputSchema).(map[string]any)
	if !ok {
		// Not an object at the root (impossible for a registered
		// tool, but the copy must not invent a shape): keep the copy
		// as it is, uncompressed.
		if m, isMap := deepCopyJSON(t.InputSchema).(map[string]any); isMap {
			cp.InputSchema = m
		}
		return cp
	}
	required := requiredNames(schema)
	var props map[string]any
	if p, ok := schema["properties"].(map[string]any); ok {
		props = p
		for name, rawProp := range props {
			prop, ok := rawProp.(map[string]any)
			if !ok {
				continue
			}
			if d, ok := prop["description"].(string); ok {
				prop["description"] = compressPropertyDescription(d, required[name])
			}
		}
		// "properties":{} is equivalent to an absent properties
		// keyword ("no properties defined"), and the empty object is
		// bytes of JSON that say nothing. Drop it.
		if len(props) == 0 {
			delete(schema, "properties")
			props = nil
		}
	}
	// Root "type":"object" is implied by a non-empty properties map:
	// JSON-Schema applies the properties keyword only to object
	// instances, and every registered tool's arguments are an object
	// per the MCP spec. It is NOT dropped from a schema with no
	// properties map - a bare {"type":"object"} is a free-form
	// object, and that is a real constraint.
	if props != nil {
		if typ, _ := schema["type"].(string); typ == "object" {
			delete(schema, "type")
		}
	}
	cp.InputSchema = schema
	return cp
}

// requiredNames returns the schema's required property names as a
// set. A missing or malformed `required` yields an empty set: the
// compressor then treats every property as optional-unknown and
// leaves its "Optional " prefix in place, which is the conservative
// direction (keep the bytes, lose nothing).
func requiredNames(schema map[string]any) map[string]bool {
	req := map[string]bool{}
	list, ok := schema["required"].([]any)
	if !ok {
		return req
	}
	for _, v := range list {
		if name, ok := v.(string); ok {
			req[name] = true
		}
	}
	return req
}

// compressPropertyDescription removes the optionality word from a
// property description when the schema already states it:
//
//   - not required: drop a leading "Optional " (the property's
//     absence from `required` says it).
//   - required: drop a "(required)" marker, so "(required)." becomes
//     "." and a marker inside a sentence is removed with the space in
//     front of it, so "id (required) to use" reads "id to use".
//
// Both edits are conditional on the schema agreeing with the prose, so
// a description that CONTRADICTS the required array is left exactly
// as written: the disagreement is information, and silently picking
// one side would be the opposite of lossless.
func compressPropertyDescription(desc string, required bool) string {
	d := canonicalText(desc)
	if required {
		d = strings.ReplaceAll(d, " (required)", "")
		d = strings.ReplaceAll(d, "(required) ", "")
		d = strings.ReplaceAll(d, "(required)", "")
	} else {
		d = strings.TrimPrefix(d, "Optional ")
	}
	return canonicalText(d)
}

// canonicalText collapses the punctuation and layout noise that
// carries no meaning: em/en dashes become hyphens (three bytes to one
// on the wire), non-breaking spaces become spaces, space runs
// collapse, space before , . ; : ! ? ) ] is dropped, and the ends are
// trimmed. No word is ever removed or reordered.
func canonicalText(s string) string {
	if s == "" {
		return s
	}
	s = strings.ReplaceAll(s, emDash, "-")
	s = strings.ReplaceAll(s, enDash, "-")
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = collapseSpaces(s)
	for _, punct := range []string{",", ".", ";", ":", "!", "?", ")", "]"} {
		s = strings.ReplaceAll(s, " "+punct, punct)
	}
	return strings.TrimSpace(s)
}

// collapseSpaces replaces every run of spaces and tabs with one
// space, without regexp: this runs on every catalog read, and a byte
// loop is the cheap, allocation-light form.
func collapseSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' {
			if !space {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		space = false
		b.WriteByte(c)
	}
	return b.String()
}

// deepCopyJSON returns a deep copy of a JSON-shaped value (maps,
// slices, scalars). It is used instead of a marshal/unmarshal round
// trip so the copy preserves number types exactly as registered
// (json.Unmarshal would turn every number into float64 and could
// change a large integer's text).
func deepCopyJSON(v any) any {
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, sub := range val {
			out[k] = deepCopyJSON(sub)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, sub := range val {
			out[i] = deepCopyJSON(sub)
		}
		return out
	default:
		return val
	}
}

// --- Server option + config/env/CLI wiring -----------------------
//
// The option follows the WithToolFilter/WithMaxTools pattern in
// tools_search.go: state lives in a package-level map keyed by the
// *Server AND by its Source, so a withIdentity copy (which shares the
// Source but not the pointer) finds the same setting. See the
// sourceFilters comment in tools_search.go for why both keys exist.

// WithCompressedDescriptions turns the A5-C4 description compressor
// on (or off) for this server and returns the server, for chaining.
// Off by default: the catalog is announced exactly as registered.
// When on, tools/list announces the compressed definitions with
// byte-identical semantics (see the package comment), and the
// dashboard / GET /api/mcp/tools feeds report the measurement
// alongside the tools.
func (s *Server) WithCompressedDescriptions(on bool) *Server {
	serverFiltersMu.Lock()
	defer serverFiltersMu.Unlock()
	f := serverFilters[s]
	if f == nil {
		f = &ToolFilter{}
	}
	f.CompressDescriptions = on
	setServerFilter(s, f)
	return s
}

// compressedDescriptions reports whether this server announces the
// compressed catalog. Lookup mirrors toolFilter: the exact server
// entry first, then the Source-keyed entry a withIdentity copy falls
// back to - so tools/list on a dispatch copy sees the setting that
// was applied to the server the operator built.
func (s *Server) compressedDescriptions() bool {
	serverFiltersMu.RLock()
	defer serverFiltersMu.RUnlock()
	f := serverFilters[s]
	if f == nil {
		if key, ok := sourceFilterKey(s.src); ok {
			f = sourceFilters[key]
		}
	}
	return f != nil && f.CompressDescriptions
}

// CompressedDescriptions reports whether this server announces the
// compressed catalog (the exported form of the same lookup; the HTTP
// feeds in internal/server use it to decide which definitions to
// render and which counters describe them).
func (s *Server) CompressedDescriptions() bool {
	return s.compressedDescriptions()
}

// announcedTools returns the tools tools/list announces for id: the
// cardinality/scope-filtered manifest, with descriptions compressed
// when the server opted in. With the option off the filtered manifest
// is returned unchanged - the very slice Tools() handed out.
func (s *Server) announcedTools(id ClientIdentity) []Tool {
	tools := s.visibleToolsFor(id)
	if !s.compressedDescriptions() {
		return tools
	}
	compressed, _ := CompressToolCatalog(tools)
	return compressed
}

// CatalogCompressionFor reports the measurement for this server's
// announced catalog: the same tools tools/list sends, so a feed's
// counters always describe the bytes a client actually receives. With
// the option off, Enabled is false and both counters are the raw size
// (a ratio of 1.0 - honest: nothing was saved).
func (s *Server) CatalogCompressionFor(id ClientIdentity) CatalogCompression {
	tools := s.visibleToolsFor(id)
	if !s.compressedDescriptions() {
		raw := MeasureCatalogCompression(tools, tools)
		raw.Enabled = false
		return raw
	}
	_, m := CompressToolCatalog(tools)
	return m
}

// CompressDescriptionsEnabled resolves the A5-C4 switch from its three
// sources, most local first: the CLI flag (explicit bool), the
// environment variable CODVIAN_MCP_COMPRESS_DESCRIPTIONS, and the
// config file's mcp.compress_descriptions. cliSet reports whether the
// operator passed --mcp-compress-descriptions at all; when it is false
// the env var decides, and when that is unset the config value is
// used. An unparseable env value is treated as unset (the documented
// default: off) rather than as an error - a typo in an optional tuning
// knob must not stop the router from serving, and the CLI and config
// layers remain available.
func CompressDescriptionsEnabled(cliSet, cliValue bool, getenv func(string) string, cfgValue bool) bool {
	if cliSet {
		return cliValue
	}
	if getenv != nil {
		switch strings.ToLower(strings.TrimSpace(getenv("CODVIAN_MCP_COMPRESS_DESCRIPTIONS"))) {
		case "1", "true", "on", "yes":
			return true
		case "0", "false", "off", "no":
			return false
		}
	}
	return cfgValue
}
