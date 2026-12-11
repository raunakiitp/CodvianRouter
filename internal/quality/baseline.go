package quality

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

// Metric direction vocabulary. A metric is "worse" when it moves against
// its direction relative to the recorded baseline value.
const (
	// HigherIsBetter means a measured value BELOW the baseline is worse.
	HigherIsBetter = "higher_is_better"
	// LowerIsBetter means a measured value ABOVE the baseline is worse.
	LowerIsBetter = "lower_is_better"
)

// Metric is one recorded baseline entry. Value is nil when the metric
// could not be measured; such entries are reported as unmeasured and are
// never used to fail a comparison (an invented number is never recorded).
type Metric struct {
	Value     *float64 `json:"value"`
	Direction string   `json:"direction"`
	Unit      string   `json:"unit,omitempty"`
	Measured  bool     `json:"measured"`
	Method    string   `json:"method,omitempty"`
	Reason    string   `json:"reason,omitempty"`
}

// Baseline is the committed config/quality/quality-baseline.json document.
type Baseline struct {
	Schema       int               `json:"schema"`
	Description  string            `json:"description,omitempty"`
	Metrics      map[string]Metric `json:"metrics"`
	Unmeasured   []string          `json:"unmeasured,omitempty"`
	SeverityNote string            `json:"severity_note,omitempty"`
}

// Measured is the document a gate writes after recomputing metrics.
type Measured struct {
	Metrics map[string]float64 `json:"metrics"`
}

// Violation is one way a measurement fell short of the baseline.
type Violation struct {
	Metric    string  `json:"metric"`
	Kind      string  `json:"kind"`
	Direction string  `json:"direction"`
	Baseline  float64 `json:"baseline"`
	Measured  float64 `json:"measured"`
}

// compareEpsilon absorbs float-representation noise so an unchanged metric
// never registers as a regression.
const compareEpsilon = 1e-9

// LoadBaseline reads and validates a baseline document.
func LoadBaseline(path string) (Baseline, error) {
	var b Baseline
	raw, err := os.ReadFile(path)
	if err != nil {
		return b, err
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return b, fmt.Errorf("parse baseline %s: %w", path, err)
	}
	for name, m := range b.Metrics {
		if m.Measured {
			if m.Value == nil {
				return b, fmt.Errorf("baseline metric %q is marked measured but has no value", name)
			}
			if m.Direction != HigherIsBetter && m.Direction != LowerIsBetter {
				return b, fmt.Errorf("baseline metric %q has invalid direction %q", name, m.Direction)
			}
		}
	}
	return b, nil
}

// LoadMeasured reads a measured-values document.
func LoadMeasured(path string) (Measured, error) {
	var m Measured
	raw, err := os.ReadFile(path)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, fmt.Errorf("parse measured %s: %w", path, err)
	}
	if m.Metrics == nil {
		m.Metrics = map[string]float64{}
	}
	return m, nil
}

// Compare returns every way measured falls short of baseline. When only
// is non-empty, only the named metrics are compared (a gate compares the
// single metric it owns). Entries the baseline records as unmeasured are
// skipped (they cannot be compared); a metric the baseline DOES measure
// but measured omits is a violation, because a gate that silently stops
// measuring must not pass.
func Compare(baseline Baseline, measured Measured, only ...string) []Violation {
	var out []Violation
	names := make([]string, 0, len(baseline.Metrics))
	if len(only) > 0 {
		names = append(names, only...)
	} else {
		for name := range baseline.Metrics {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		m, ok := baseline.Metrics[name]
		if !ok {
			out = append(out, Violation{Metric: name, Kind: "missing", Direction: "unknown"})
			continue
		}
		if !m.Measured || m.Value == nil {
			continue
		}
		mv, ok := measured.Metrics[name]
		if !ok {
			out = append(out, Violation{Metric: name, Kind: "missing", Direction: m.Direction, Baseline: *m.Value})
			continue
		}
		switch m.Direction {
		case LowerIsBetter:
			if mv > *m.Value+compareEpsilon {
				out = append(out, Violation{Metric: name, Kind: "worse", Direction: m.Direction, Baseline: *m.Value, Measured: mv})
			}
		default:
			if mv < *m.Value-compareEpsilon {
				out = append(out, Violation{Metric: name, Kind: "worse", Direction: m.Direction, Baseline: *m.Value, Measured: mv})
			}
		}
	}
	return out
}
