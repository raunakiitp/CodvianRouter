package router

import (
	"math"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestLiveOutputQualityFeed (Lane G9): the engine records one completed
// live output per attempt, keyed (provider, model), beside the
// success-rate loop; the read-back applies the 12-sample evidence floor
// (fewer -> unknown, neutral 0.45) and the 1 - defective/outputs maths,
// and the same record feeds the per-model dashboard aggregate. It also
// pins that the response extractor classifies real provider responses
// into the shared five-class vocabulary.
func TestLiveOutputQualityFeed(t *testing.T) {
	e := NewEngine(nil, nil, Config{})

	// Below the floor: the signal is unknown (neutral 0.45), never a
	// rate computed from noise.
	for i := 0; i < OutputQualityMinSamples-1; i++ {
		e.noteOutputQuality("prov-a", "ma", OutputObservation{SuccessStatus: true, Content: "usable"})
	}
	if q, n, known := e.OutputQualityFor("prov-a", "ma"); known || n != OutputQualityMinSamples-1 || q != UnknownOutputQuality {
		t.Fatalf("below floor: got (%v,%d,%v), want (%v,%d,false)",
			q, n, known, UnknownOutputQuality, OutputQualityMinSamples-1)
	}

	// At the floor: 12 outputs, half defective (empty success) => 0.5.
	for i := 0; i < OutputQualityMinSamples; i++ {
		obs := OutputObservation{SuccessStatus: true, Content: "usable answer"}
		if i%2 == 0 {
			obs = OutputObservation{SuccessStatus: true, Content: "   "}
		}
		e.noteOutputQuality("prov-b", "m", obs)
	}
	if q, n, known := e.OutputQualityFor("prov-b", "m"); !known || n != OutputQualityMinSamples || math.Abs(q-0.5) > 1e-9 {
		t.Fatalf("at floor: got (%v,%d,%v), want (0.5,%d,true)", q, n, known, OutputQualityMinSamples)
	}

	// A clean pair reads 1.0; an unknown pair reads neutral.
	for i := 0; i < OutputQualityMinSamples; i++ {
		e.noteOutputQuality("prov-c", "m", OutputObservation{SuccessStatus: true, Content: "perfect"})
	}
	if q, _, known := e.OutputQualityFor("prov-c", "m"); !known || q != 1.0 {
		t.Fatalf("clean pair: got (%v,%v), want (1,true)", q, known)
	}
	if q, n, known := e.OutputQualityFor("nobody", "m"); known || n != 0 || q != UnknownOutputQuality {
		t.Fatalf("unobserved pair: got (%v,%d,%v), want (%v,0,false)", q, n, known, UnknownOutputQuality)
	}

	// ModelOutputQuality aggregates the providers for one model:
	// prov-b (12 outputs, 6 defective) + prov-c (12 outputs, 0
	// defective) = 24 outputs, 6 defective => 0.75.
	if q, n, known := e.ModelOutputQuality("m"); !known || n != 2*OutputQualityMinSamples || math.Abs(q-0.75) > 1e-9 {
		t.Fatalf("model aggregate: got (%v,%d,%v), want (0.75,%d,true)", q, n, known, 2*OutputQualityMinSamples)
	}

	// The live extractor turns real response fields into the shared
	// classification (truncated / empty success / malformed tool call /
	// clean tool call), and never counts an attempt with no response.
	cases := []struct {
		name string
		res  attemptResult
		want DefectiveClass
	}{
		{"truncated", attemptResult{resp: &provider.ChatResponse{Content: "half an ans", FinishReason: "length"}}, DefectTruncated},
		{"empty_success", attemptResult{resp: &provider.ChatResponse{Content: "   "}}, DefectEmptySuccess},
		{"malformed_tool_call", attemptResult{resp: &provider.ChatResponse{ToolCalls: []provider.ToolCall{{Function: provider.ToolCallFunction{Name: "", Arguments: "{}"}}}}}, DefectMalformedToolCall},
		{"bad_tool_arguments", attemptResult{resp: &provider.ChatResponse{ToolCalls: []provider.ToolCall{{Function: provider.ToolCallFunction{Name: "get", Arguments: "{not json"}}}}}, DefectMalformedToolCall},
		{"clean_tool_call", attemptResult{resp: &provider.ChatResponse{ToolCalls: []provider.ToolCall{{Function: provider.ToolCallFunction{Name: "get", Arguments: "{}"}}}}}, DefectNone},
		{"clean_text", attemptResult{resp: &provider.ChatResponse{Content: "a real answer"}}, DefectNone},
	}
	for _, tc := range cases {
		obs, ok := outputObservationFrom(tc.res)
		if !ok {
			t.Fatalf("%s: extractor reported no observation, want one", tc.name)
		}
		if got := ClassifyOutput(obs); got != tc.want {
			t.Fatalf("%s: ClassifyOutput = %q, want %q", tc.name, got, tc.want)
		}
	}
	if _, ok := outputObservationFrom(attemptResult{}); ok {
		t.Fatalf("extractor counted an attempt with no response")
	}
}
