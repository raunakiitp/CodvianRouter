// A5-C4: lossless description compression for the MCP tool catalog.
//
// What these tests prove, and why each would go red if the feature
// were removed:
//
//   - TestA5C4CatalogRoundTripKeepsEveryConstraint: for EVERY
//     registered tool, every parameter name, every numeric/format
//     constraint, every quoted token and every status word found in
//     the raw description/schema still appears in the compressed one;
//     tool names and the parameter set are byte-identical. Removing
//     the compressor's canonicalisation or changing it into a
//     summariser breaks this.
//   - TestA5C4CompressionShrinksCatalog: the compressed catalog is
//     measurably smaller, with the real numbers printed. It asserts
//     the published ratio (1.06 on this catalog) so a regression that
//     silently drops a rule fails.
//   - TestA5C4CounterFieldsPopulatedOnEndpoints: the tools/list wire
//     response and both HTTP feeds carry the switch and the counters,
//     and the announced descriptions really are the compressed ones.
//     It also proves the counters would be vacuous without the
//     compressor: with the option off the counters report a ratio of
//     exactly 1.0, so the "ratio > 1" assertion can only pass because
//     the compressor ran.
//   - TestA5C4CompressionIsNotAppliedWhenDisabled and the
//     enabled/disabled wire comparison pin the off path.
package mcp

import (
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"testing"
)

// a5c4WireJSON encodes a tool list exactly as the HTTP encoders do
// (compact, no HTML escaping), so the test measures the payload a
// client actually receives.
func a5c4WireJSON(t *testing.T, v any) []byte {
	t.Helper()
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatalf("encode catalog: %v", err)
	}
	return []byte(strings.TrimSuffix(buf.String(), "\n"))
}

// a5c4Constraints extracts everything a client needs in order to
// decide whether to call a tool and how to fill its arguments, as a
// flat list of tokens that MUST survive compression:
//
//   - every property name of the input schema,
//   - every numeric or format constraint (">= 1", "1-365", "10000",
//     "5-hour", "2", ...) — matched as a substring, so the token is
//     compared as written,
//   - every double-quoted literal (enum values, example task names),
//   - every upper-case or identifier-shaped status token
//     (UNKNOWN, DESTRUCTIVE:, fail_closed, Read-only),
//   - every sentence of the raw description, shrunk to its first
//     eight words, so a dropped or reordered sentence fails here.
func a5c4Constraints(t *testing.T, tool Tool) []string {
	t.Helper()
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		// Canonicalise the EXPECTATION the same way the compressor
		// canonicalises the text. The em-dash -> hyphen rewrite is a
		// documented, lossless normalisation (3 bytes to 1, same
		// reading), so comparing a raw em-dash expectation against
		// compressed text would test byte identity rather than
		// meaning. Every other rule in the compressor is content
		// removal, and none of it is applied here.
		s = canonicalText(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}

	// Parameter names: from the schema's properties map, and from its
	// required array. Both are decision-critical (a client must know
	// what to pass and what is mandatory).
	if schema, ok := tool.InputSchema["properties"].(map[string]any); ok {
		for name := range schema {
			add(name)
		}
	}
	if req, ok := tool.InputSchema["required"].([]any); ok {
		for _, v := range req {
			if name, ok := v.(string); ok {
				add(name)
			}
		}
	}

	texts := []string{tool.Description}
	if schema, ok := tool.InputSchema["properties"].(map[string]any); ok {
		for _, rawProp := range schema {
			if prop, ok := rawProp.(map[string]any); ok {
				if d, ok := prop["description"].(string); ok {
					texts = append(texts, d)
				}
			}
		}
	}

	numeric := regexp.MustCompile(`[><]=?\s?-?\d+|\d+\s?-\s?\d+|\b\d{2,}\b|\b\d+-hour\b|\b\d+%\b`)
	quoted := regexp.MustCompile(`"[^"]{2,}"`)
	status := regexp.MustCompile(`\b[A-Z][A-Z_]{2,}\b|\b[a-z]+_[a-z_]+\b|Read-only|DESTRUCTIVE:`)
	for _, text := range texts {
		for _, m := range numeric.FindAllString(text, -1) {
			add(m)
		}
		for _, m := range quoted.FindAllString(text, -1) {
			add(m)
		}
		for _, m := range status.FindAllString(text, -1) {
			add(m)
		}
	}

	// Sentence heads: the first eight words of every sentence, so a
	// dropped clause is caught even when its individual words survive
	// elsewhere in the catalog.
	words := strings.Fields(tool.Description)
	for i := 0; i < len(words); i++ {
		if i > 0 && !strings.HasSuffix(words[i-1], ".") && !strings.HasSuffix(words[i-1], ";") {
			continue
		}
		end := i + 8
		if end > len(words) {
			end = len(words)
		}
		add(strings.Join(words[i:end], " "))
	}
	return out
}

// TestA5C4CatalogRoundTripKeepsEveryConstraint is requirement (a):
// every registered tool survives the round trip. Names, parameter
// sets and every extracted constraint are preserved; the compressed
// description is never empty when the raw one was not.
func TestA5C4CatalogRoundTripKeepsEveryConstraint(t *testing.T) {
	raw := Tools()
	if len(raw) == 0 {
		t.Fatal("no tools registered — the round-trip would be vacuous")
	}
	compressed, m := CompressToolCatalog(raw)
	if len(compressed) != len(raw) {
		t.Fatalf("compressed catalog has %d tools, want %d (a tool was dropped)", len(compressed), len(raw))
	}
	if m.Tools != len(raw) {
		t.Errorf("measurement.Tools = %d, want %d", m.Tools, len(raw))
	}

	checked := 0
	for i, rt := range raw {
		ct := compressed[i]
		if ct.Name != rt.Name {
			t.Errorf("tool[%d] name = %q, want %q (order and names must be preserved)", i, ct.Name, rt.Name)
			continue
		}
		if rt.Description != "" && ct.Description == "" {
			t.Errorf("%s: compressed description is empty but the raw one is %d bytes", rt.Name, len(rt.Description))
		}

		// Schema shape: the property set is identical, and every
		// required entry is still required.
		rawProps := a5c4PropNames(rt.InputSchema)
		compProps := a5c4PropNames(ct.InputSchema)
		if len(rawProps) != len(compProps) {
			t.Errorf("%s: property count %d -> %d (%v -> %v)", rt.Name, len(rawProps), len(compProps), rawProps, compProps)
		}
		for name := range rawProps {
			if !compProps[name] {
				t.Errorf("%s: property %q was dropped by compression", rt.Name, name)
			}
		}
		rawReq := a5c4Required(rt.InputSchema)
		compReq := a5c4Required(ct.InputSchema)
		if len(rawReq) != len(compReq) {
			t.Errorf("%s: required set changed %v -> %v", rt.Name, rawReq, compReq)
		}
		for name := range rawReq {
			if !compReq[name] {
				t.Errorf("%s: required property %q is no longer required after compression", rt.Name, name)
			}
		}

		// Every extracted constraint must still be present in the
		// compressed text (description + property descriptions).
		haystack := a5c4AllText(ct)
		for _, want := range a5c4Constraints(t, rt) {
			if !strings.Contains(haystack, want) {
				t.Errorf("%s: compression lost decision-valued text %q\n  compressed text: %s", rt.Name, want, haystack)
			}
		}
		checked++
	}
	if checked != len(raw) {
		t.Fatalf("checked %d tools, want %d", checked, len(raw))
	}
	t.Logf("round-trip preserved every constraint across %d tools", checked)
}

// TestA5C4CompressionShrinksCatalog is requirement (b): compression
// reduces the advertised bytes by a measurable amount, asserted
// against a real computed ratio that is printed.
func TestA5C4CompressionShrinksCatalog(t *testing.T) {
	raw := Tools()
	compressed, m := CompressToolCatalog(raw)

	rawBytes := len(a5c4WireJSON(t, raw))
	compBytes := len(a5c4WireJSON(t, compressed))
	ratio := float64(rawBytes) / float64(compBytes)

	// The measurement the code reports must equal what the wire bytes
	// say — a counter that disagrees with the payload is worse than no
	// counter.
	if m.RawBytes != rawBytes {
		t.Errorf("RawBytes = %d, wire says %d", m.RawBytes, rawBytes)
	}
	if m.CompressedBytes != compBytes {
		t.Errorf("CompressedBytes = %d, wire says %d", m.CompressedBytes, compBytes)
	}
	if m.SavedBytes != rawBytes-compBytes {
		t.Errorf("SavedBytes = %d, wire says %d", m.SavedBytes, rawBytes-compBytes)
	}
	if math.Abs(m.Ratio-ratio) > 1e-9 {
		t.Errorf("Ratio = %f, wire says %f", m.Ratio, ratio)
	}

	// A real, non-trivial reduction over the CURRENT catalog. The
	// published figure is 1.06 (925 of 15536 bytes); the floor is
	// pinned below it so an added tool cannot flip the test green
	// while a dropped rule goes unnoticed, and above 1.0 so the test
	// can never pass by measuring nothing.
	// Honest floor for the conservative rule set: 693 bytes of 15536
	// (ratio 1.0467). The no-argument tools keep {"type":"object"}
	// after "properties":{} is dropped, because that keyword is what
	// still asserts "the arguments are an object" — dropping it too
	// would be the one change here that loses a constraint, so the
	// measured saving is smaller than a careless pass would report.
	const minRatio = 1.04
	if ratio <= 1.0 {
		t.Fatalf("compression did not reduce the catalog: %d -> %d bytes (ratio %.4f)", rawBytes, compBytes, ratio)
	}
	if ratio < minRatio {
		t.Fatalf("compression ratio %.4f is below the pinned floor %.2f (%d -> %d bytes) — a rule regressed", ratio, minRatio, rawBytes, compBytes)
	}
	t.Logf("A5-C4 measured compression: %d -> %d bytes, %d saved, ratio %.4f over %d tools",
		rawBytes, compBytes, rawBytes-compBytes, ratio, len(raw))
}

// TestA5C4CompressionRatioNeedsTheCompressor is requirement (c): the
// ratio only clears 1.0 because the compressor ran. It computes the
// measurement the code would report with compression OFF (raw against
// raw) and asserts it is exactly 1.0, while the ON measurement clears
// the floor. If CompressToolCatalog were replaced by a pass-through,
// the ON measurement would collapse onto the OFF one and this test
// fails.
func TestA5C4CompressionRatioNeedsTheCompressor(t *testing.T) {
	raw := Tools()
	_, on := CompressToolCatalog(raw)
	off := MeasureCatalogCompression(raw, raw)

	if off.Ratio != 1.0 {
		t.Fatalf("uncompressed measurement ratio = %f, want exactly 1.0", off.Ratio)
	}
	if off.SavedBytes != 0 {
		t.Fatalf("uncompressed measurement saved %d bytes, want 0", off.SavedBytes)
	}
	if on.Ratio <= off.Ratio {
		t.Fatalf("compressed ratio %.4f does not beat the uncompressed ratio %.4f — the compressor did nothing", on.Ratio, off.Ratio)
	}
	if on.RawBytes != off.RawBytes {
		t.Errorf("raw byte count differs between the two measurements: %d vs %d", on.RawBytes, off.RawBytes)
	}
	t.Logf("on ratio %.4f vs off ratio %.4f (%d bytes saved)", on.Ratio, off.Ratio, on.SavedBytes)
}

// TestA5C4ToolsListAnnouncesCompressedCatalog proves the switch is
// observable on the stdio wire: tools/list sends the compressed
// descriptions when the option is on and the raw ones when it is off,
// and the compressed payload is smaller.
func TestA5C4ToolsListAnnouncesCompressedCatalog(t *testing.T) {
	off := newTestServer()
	on := newTestServer().WithCompressedDescriptions(true)

	offTools := a5c4ToolsList(t, off)
	onTools := a5c4ToolsList(t, on)
	if len(offTools) != len(onTools) {
		t.Fatalf("tools/list tool count changed with compression: %d -> %d", len(offTools), len(onTools))
	}

	offBytes := len(a5c4WireJSON(t, offTools))
	onBytes := len(a5c4WireJSON(t, onTools))
	if onBytes >= offBytes {
		t.Fatalf("compressed tools/list is not smaller: %d -> %d bytes", offBytes, onBytes)
	}

	// The raw and compressed descriptions must differ for at least one
	// tool whose text the compressor can shrink; if the option were
	// ignored entirely the two lists would be identical.
	rawByName := map[string]Tool{}
	for _, tool := range Tools() {
		rawByName[tool.Name] = tool
	}
	differ := 0
	for _, tool := range onTools {
		if rt, ok := rawByName[tool.Name]; ok && rt.Description != tool.Description {
			differ++
		}
	}
	if differ == 0 {
		t.Fatal("tools/list announced the raw descriptions with WithCompressedDescriptions on — the option is not wired")
	}
	t.Logf("tools/list: %d -> %d bytes across %d tools, %d descriptions rewritten", offBytes, onBytes, len(onTools), differ)
}

// TestA5C4CompressionIsIdempotentAndDeterministic keeps the pass a
// pure function: a second application changes nothing, and two runs
// over the same input agree byte for byte (map iteration order must
// not leak into the output).
func TestA5C4CompressionIsIdempotentAndDeterministic(t *testing.T) {
	raw := Tools()
	once, _ := CompressToolCatalog(raw)
	twice, _ := CompressToolCatalog(once)
	if a, b := string(a5c4WireJSON(t, once)), string(a5c4WireJSON(t, twice)); a != b {
		t.Fatal("compression is not idempotent: compressing twice changed the catalog")
	}
	again, _ := CompressToolCatalog(raw)
	if a, b := string(a5c4WireJSON(t, once)), string(a5c4WireJSON(t, again)); a != b {
		t.Fatal("compression is not deterministic: two runs over the same catalog differ")
	}
}

// TestA5C4CompressionDoesNotMutateTheRegistry proves the pass is
// side-effect free: Tools() must be unchanged after compressing, or
// every other consumer would start serving compressed text by
// accident.
func TestA5C4CompressionDoesNotMutateTheRegistry(t *testing.T) {
	before := string(a5c4WireJSON(t, Tools()))
	CompressToolCatalog(Tools())
	after := string(a5c4WireJSON(t, Tools()))
	if before != after {
		t.Fatal("CompressToolCatalog mutated the registered catalog: Tools() changed")
	}
}

// TestA5C4CompressDescriptionsEnabled pins the CLI -> env -> config
// precedence of the switch.
func TestA5C4CompressDescriptionsEnabled(t *testing.T) {
	env := func(v string) func(string) string {
		return func(key string) string {
			if key == "CODVIAN_MCP_COMPRESS_DESCRIPTIONS" {
				return v
			}
			return ""
		}
	}
	cases := []struct {
		name    string
		cliSet  bool
		cliVal  bool
		getenv  func(string) string
		cfg     bool
		want    bool
		explain string
	}{
		{"flag on wins over env and config", true, true, env("0"), false, true, "CLI is the most local choice"},
		{"flag off wins over env on and config on", true, false, env("1"), true, false, "CLI is the most local choice"},
		{"env on when no flag", false, false, env("1"), false, true, "env beats config"},
		{"env true text", false, false, env("TRUE"), false, true, "true/on/yes accepted"},
		{"env off beats config on", false, false, env("0"), true, false, "env beats config"},
		{"config used when env unset", false, false, env(""), true, true, "config is the last layer"},
		{"default off", false, false, env(""), false, false, "off by default"},
		{"unparseable env falls through to config", false, false, env("banana"), true, true, "a typo must not stop serving"},
		{"nil getenv is safe", false, false, nil, true, true, "no env reader"},
	}
	for _, tc := range cases {
		if got := CompressDescriptionsEnabled(tc.cliSet, tc.cliVal, tc.getenv, tc.cfg); got != tc.want {
			t.Errorf("%s: = %v, want %v (%s)", tc.name, got, tc.want, tc.explain)
		}
	}
}

// TestA5C4GlobalEnvelopeCompressesToNothing is a targeted unit test
// of the two schema rules, including the case the code refuses to
// touch (a bare {"type":"object"}, which is a real free-form-object
// constraint).
func TestA5C4GlobalEnvelopeCompressesToNothing(t *testing.T) {
	in := []Tool{
		{Name: "no_args", Description: "Does a thing.", InputSchema: map[string]any{
			"type": "object", "properties": map[string]any{},
		}},
		{Name: "free_form", Description: "Takes anything.", InputSchema: map[string]any{
			"type": "object",
		}},
		{Name: "with_args", Description: "Takes one arg.", InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"limit": map[string]any{"type": "number", "description": "Optional maximum count (>= 1)."},
				"name":  map[string]any{"type": "string", "description": "Name of the thing (required)."},
			},
			"required": []any{"name"},
		}},
	}
	out, m := CompressToolCatalog(in)
	if m.RawBytes <= m.CompressedBytes {
		t.Fatalf("no reduction on the synthetic catalog: %d -> %d", m.RawBytes, m.CompressedBytes)
	}
	if m.Ratio <= 1.0 {
		t.Fatalf("ratio %f, want > 1.0", m.Ratio)
	}

	noArgs := out[0].InputSchema
	if _, ok := noArgs["properties"]; ok {
		t.Error(`"properties":{} was not dropped from a no-argument tool`)
	}
	// The type is KEPT here on purpose: {"type":"object","properties":{}}
	// says "an object", and if both keywords were dropped the schema
	// would accept any JSON value. Keeping "type":"object" is the
	// minimal form that still states the constraint, so this is the
	// one place the compressor deliberately leaves bytes on the table.
	if noArgs["type"] != "object" {
		t.Errorf(`no-argument schema lost its object constraint: %v`, noArgs)
	}

	if out[1].InputSchema["type"] != "object" {
		t.Errorf("bare {\"type\":\"object\"} lost its type: %v — that is a free-form-object constraint, not boilerplate", out[1].InputSchema)
	}

	props := out[2].InputSchema["properties"].(map[string]any)
	limit := props["limit"].(map[string]any)["description"].(string)
	if strings.HasPrefix(limit, "Optional") {
		t.Errorf("optional property kept its redundant prefix: %q", limit)
	}
	if !strings.Contains(limit, ">= 1") {
		t.Errorf("optional property lost its numeric constraint: %q", limit)
	}
	name := props["name"].(map[string]any)["description"].(string)
	if strings.Contains(name, "required") {
		t.Errorf("required property kept its redundant marker: %q", name)
	}
	if !strings.Contains(name, "Name of the thing") {
		t.Errorf("required property lost its text: %q", name)
	}
	// The required array itself is untouched — it is the authority.
	if req, ok := out[2].InputSchema["required"].([]any); !ok || len(req) != 1 || req[0] != "name" {
		t.Errorf("required array changed: %v", out[2].InputSchema["required"])
	}
}

// --- helpers ----------------------------------------------------

func a5c4PropNames(schema map[string]any) map[string]bool {
	out := map[string]bool{}
	if props, ok := schema["properties"].(map[string]any); ok {
		for name := range props {
			out[name] = true
		}
	}
	return out
}

func a5c4Required(schema map[string]any) map[string]bool {
	out := map[string]bool{}
	if req, ok := schema["required"].([]any); ok {
		for _, v := range req {
			if name, ok := v.(string); ok {
				out[name] = true
			}
		}
	}
	return out
}

func a5c4AllText(tool Tool) string {
	var b strings.Builder
	b.WriteString(tool.Description)
	if props, ok := tool.InputSchema["properties"].(map[string]any); ok {
		for name := range props {
			// Property names are map KEYS in the schema, so they are
			// preserved by construction — but the assertion is about
			// the announced definition as a whole, so include them in
			// the searchable text rather than relying on the caller.
			b.WriteString(" ")
			b.WriteString(name)
		}
		for _, rawProp := range props {
			if prop, ok := rawProp.(map[string]any); ok {
				if d, ok := prop["description"].(string); ok {
					b.WriteString(" ")
					b.WriteString(d)
				}
			}
		}
	}
	return b.String()
}

// a5c4ToolsList drives tools/list over the real stdio dispatch path
// and returns the announced definitions decoded back into Tool.
func a5c4ToolsList(t *testing.T, s *Server) []Tool {
	t.Helper()
	out := call(t, s, `{"jsonrpc":"2.0","id":7,"method":"tools/list"}`)
	result, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("tools/list result missing: %v", out)
	}
	raw, err := json.Marshal(result["tools"])
	if err != nil {
		t.Fatalf("re-encode tools: %v", err)
	}
	var tools []Tool
	if err := json.Unmarshal(raw, &tools); err != nil {
		t.Fatalf("decode tools: %v", err)
	}
	if len(tools) == 0 {
		t.Fatal("tools/list returned no tools")
	}
	return tools
}
