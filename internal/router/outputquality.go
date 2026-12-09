package router

import (
	"encoding/json"
	"strings"
)

// Output quality (Lane G9): a completed attempt can be a "success" by
// HTTP status and still be useless to the caller — empty content, a
// refusal, a truncated answer, a malformed tool call, or invalid JSON
// when JSON was requested. Success rate (NoteAttemptStats) cannot see
// any of that; this file measures the *output*, keyed per
// (provider, model), beside the success-rate loop.
//
// The five defective classes are defined here (and re-exported by the
// scoring package, which already imports router) so both the live
// collector and the 16-factor scorer share one definition:
//
//	empty_success        success status, no text, no tool calls
//	refusal              the model refused the request
//	truncated            the answer was cut off (finish reason length / max_tokens)
//	malformed_tool_call  a tool call with no name or non-JSON arguments
//	invalid_json         JSON was requested and the content is not JSON
//
// OutputQuality = 1 - defective/outputs, in [0, 1]. Fewer than
// OutputQualityMinSamples observed outputs means the signal is unknown
// and reads the package's neutral (UnknownOutputQuality, 0.45 — the
// same convention as scoring.QualityScore's unknown).

// DefectiveClass names why one completed output is unusable, or
// DefectNone when it is clean.
type DefectiveClass string

// The defective classes. DefectNone ("") means the output is usable.
const (
	DefectNone              DefectiveClass = ""
	DefectEmptySuccess      DefectiveClass = "empty_success"
	DefectRefusal           DefectiveClass = "refusal"
	DefectTruncated         DefectiveClass = "truncated"
	DefectMalformedToolCall DefectiveClass = "malformed_tool_call"
	DefectInvalidJSON       DefectiveClass = "invalid_json"
)

// OutputObservation is everything the router can see about one
// completed output. It is a plain struct (no provider dependency) so
// the classifier stays pure and unit-testable; the live extractor
// (outputObservationFrom) fills it from a real provider.ChatResponse.
type OutputObservation struct {
	// Content is the assistant text of the output.
	Content string
	// SuccessStatus is true when the attempt completed as a success
	// (a 2xx / a completed stream). It is what makes empty content a
	// defect: an empty body on a failed call is a failure, not an
	// empty-success defect.
	SuccessStatus bool
	// HasToolCalls is true when the output carries a well-formed tool
	// call, so empty text is legitimate (the tool call is the payload)
	// and is not an empty-success defect.
	HasToolCalls bool
	// Refused is true when the output is a content refusal.
	Refused bool
	// Truncated is true when the output was cut off (finish reason
	// "length" / "max_tokens").
	Truncated bool
	// MalformedToolCall is true when a tool call is malformed (no
	// name, or arguments that are not valid JSON).
	MalformedToolCall bool
	// JSONRequested is true when the caller asked for JSON output.
	JSONRequested bool
	// ValidJSON is true when the content parses as JSON (only read
	// when JSONRequested).
	ValidJSON bool
}

// ClassifyOutput returns the first defect o shows, in a fixed
// precedence (refusal, truncated, malformed tool call, empty success,
// invalid JSON), or DefectNone when o is clean. The explicit defect
// flags win over the empty-success heuristic: an empty refusal is a
// refusal, not an empty success.
func ClassifyOutput(o OutputObservation) DefectiveClass {
	switch {
	case o.Refused:
		return DefectRefusal
	case o.Truncated:
		return DefectTruncated
	case o.MalformedToolCall:
		return DefectMalformedToolCall
	case o.SuccessStatus && !o.HasToolCalls && strings.TrimSpace(o.Content) == "":
		return DefectEmptySuccess
	case o.JSONRequested && !o.ValidJSON:
		return DefectInvalidJSON
	}
	return DefectNone
}

// Defective reports whether the output carries any defect.
func (o OutputObservation) Defective() bool { return ClassifyOutput(o) != DefectNone }

// OutputQualityMinSamples is the evidence floor: fewer observed
// outputs than this means the output-quality signal is unknown. It
// matches the live quality loop's qualityMinSamples (12), the largest
// per-profile breaker threshold, so output quality never demotes a
// provider the breaker would still tolerate.
const OutputQualityMinSamples = 12

// UnknownOutputQuality is the neutral value an unknown output-quality
// signal reads as: neutral 0.5 minus the package's small penalty, the
// same convention as scoring.UnknownQualityScore (0.45).
const UnknownOutputQuality = 0.45

// OutputQualityFromCounts returns 1 - defective/outputs in [0, 1] and
// known=true once at least OutputQualityMinSamples outputs have been
// observed; otherwise it returns (UnknownOutputQuality, false) —
// unknown unless there is enough evidence to count.
func OutputQualityFromCounts(outputs, defective int) (float64, bool) {
	if outputs < OutputQualityMinSamples {
		return UnknownOutputQuality, false
	}
	if defective < 0 {
		defective = 0
	}
	if defective > outputs {
		defective = outputs
	}
	return 1 - float64(defective)/float64(outputs), true
}

// outputQualityStat is the running output-quality observation for one
// (provider, model) pair. Guarded by e.mu.
type outputQualityStat struct {
	outputs   int
	defective int
}

// noteOutputQuality records one completed live output for the
// (provider, model) pair. It sits beside the success-rate loop
// (noteAttemptStats): the success loop asks "did the call succeed?",
// this asks "was the output usable?".
func (e *Engine) noteOutputQuality(providerID, model string, o OutputObservation) {
	if providerID == "" {
		return
	}
	key := pairKey(providerID, model)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.outputQuality == nil {
		e.outputQuality = make(map[string]*outputQualityStat)
	}
	st := e.outputQuality[key]
	if st == nil {
		st = &outputQualityStat{}
		e.outputQuality[key] = st
	}
	st.outputs++
	if o.Defective() {
		st.defective++
	}
}

// OutputQualityFor returns the measured output quality for one
// (provider, model) pair and the number of outputs behind it. known is
// false — and quality is UnknownOutputQuality — until the pair has
// OutputQualityMinSamples observed outputs, so a new provider is never
// ranked on noise.
func (e *Engine) OutputQualityFor(providerID, model string) (quality float64, samples int, known bool) {
	e.mu.Lock()
	st := e.outputQuality[pairKey(providerID, model)]
	var outputs, defective int
	if st != nil {
		outputs, defective = st.outputs, st.defective
	}
	e.mu.Unlock()
	if outputs == 0 {
		return UnknownOutputQuality, 0, false
	}
	q, ok := OutputQualityFromCounts(outputs, defective)
	return q, outputs, ok
}

// ModelOutputQuality aggregates output quality across every provider
// serving one model. It is the per-chain figure the dashboard shows:
// 1 - defective/outputs over all observed outputs for that model, with
// the combined sample count, or unknown (neutral) below the floor.
func (e *Engine) ModelOutputQuality(model string) (quality float64, samples int, known bool) {
	suffix := "|" + model
	e.mu.Lock()
	outputs, defective := 0, 0
	for k, st := range e.outputQuality {
		if strings.HasSuffix(k, suffix) {
			outputs += st.outputs
			defective += st.defective
		}
	}
	e.mu.Unlock()
	if outputs == 0 {
		return UnknownOutputQuality, 0, false
	}
	q, ok := OutputQualityFromCounts(outputs, defective)
	return q, outputs, ok
}

// outputObservationFrom extracts an OutputObservation from one
// completed attempt's response. ok is false when there is no response
// to inspect (the attempt never produced one), so a call that failed
// before a body is never counted as an output.
//
// JSON mode is not carried by provider.ChatRequest today (there is no
// response_format field on the wire), so JSONRequested stays false here
// and the invalid-JSON class never fires live; the class is still
// defined and unit-tested (scoring.TestOutputQualityDefectiveClasses),
// and a wire that adds response_format can set it without changing the
// classifier.
func outputObservationFrom(res attemptResult) (OutputObservation, bool) {
	if res.resp == nil {
		return OutputObservation{}, false
	}
	resp := res.resp
	o := OutputObservation{
		Content:       resp.Content,
		SuccessStatus: true,
		HasToolCalls:  len(resp.ToolCalls) > 0,
	}
	switch strings.ToLower(strings.TrimSpace(resp.FinishReason)) {
	case "length", "max_tokens":
		o.Truncated = true
	case "content_filter":
		o.Refused = true
	}
	for _, tc := range resp.ToolCalls {
		name := strings.TrimSpace(tc.Function.Name)
		args := strings.TrimSpace(tc.Function.Arguments)
		if name == "" || (args != "" && !json.Valid([]byte(args))) {
			o.MalformedToolCall = true
			break
		}
	}
	return o, true
}
