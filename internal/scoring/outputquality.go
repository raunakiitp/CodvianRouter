package scoring

import "github.com/raunakiitp/codvian-router/internal/router"

// Output quality (Lane G9). The five defective classes, the evidence
// floor and the (1 - defective/outputs) computation live in the router
// package, which owns the live collector (router.noteOutputQuality)
// and the response extractor. scoring re-exports them here so the
// 16-factor scorer's OutputQuality factor and its unit tests share ONE
// definition instead of a second copy. scoring already imports router
// (hook.go), so this is not a new dependency edge — and the router
// cannot import scoring (that would be a cycle).

type (
	// OutputObservation is one completed output's observable defects,
	// as extracted from a provider response (see
	// router.outputObservationFrom for the live extraction).
	OutputObservation = router.OutputObservation
	// DefectiveClass names why an output is unusable, or DefectNone
	// when it is clean.
	DefectiveClass = router.DefectiveClass
)

// The five defective classes, re-exported from the router package.
const (
	DefectNone              = router.DefectNone
	DefectEmptySuccess      = router.DefectEmptySuccess
	DefectRefusal           = router.DefectRefusal
	DefectTruncated         = router.DefectTruncated
	DefectMalformedToolCall = router.DefectMalformedToolCall
	DefectInvalidJSON       = router.DefectInvalidJSON
)

// OutputQualityMinSamples is the evidence floor: fewer observed
// outputs than this means the signal is unknown (re-exported from the
// router package).
const OutputQualityMinSamples = router.OutputQualityMinSamples

// UnknownOutputQuality is the value an unknown output-quality signal
// reads as: the package's existing unknown-quality convention
// (UnknownQualityScore, 0.45), never a fabricated 0.
const UnknownOutputQuality = UnknownQualityScore

// ClassifyOutput names the defect o shows, or DefectNone when clean.
func ClassifyOutput(o OutputObservation) DefectiveClass { return router.ClassifyOutput(o) }

// OutputQualityFromCounts returns 1 - defective/outputs in [0, 1] and
// known=true once at least OutputQualityMinSamples outputs have been
// observed; otherwise it returns (UnknownOutputQuality, false).
func OutputQualityFromCounts(outputs, defective int) (float64, bool) {
	return router.OutputQualityFromCounts(outputs, defective)
}
