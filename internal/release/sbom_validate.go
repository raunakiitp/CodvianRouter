package release

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// cyclonedxShape is the subset of a CycloneDX document the release
// sweep insists on: the format marker, the spec version, the BOM
// version and the component list. Version and Components are decoded
// as `any` on purpose — the check has to tell "this field is missing"
// apart from "this field is the wrong type", and a typed field cannot
// (an absent int and an absent list look the same as a zero value).
type cyclonedxShape struct {
	BOMFormat   string `json:"bomFormat"`
	SpecVersion string `json:"specVersion"`
	Version     any    `json:"version"`
	Components  any    `json:"components"`
}

// ValidateCycloneDXSBOM checks that the file at path is a CycloneDX
// SBOM in the shape the release pipeline requires: bomFormat
// "CycloneDX", a non-empty specVersion, a numeric version and a
// components list.
//
// It is deliberately stricter than CheckSBOMShape, which only tells
// SPDX-JSON and CycloneDX apart. Valid JSON is not an SBOM: {"foo":1}
// parses, and a document without components or without a BOM version
// is not a usable CycloneDX document either.
//
// The G39 release-green sweep generates an SBOM for the current tree
// and validates it with this function, so the check is covered by
// `go test` on every push instead of living in a workflow heredoc that
// only the nightly could exercise.
func ValidateCycloneDXSBOM(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("release: reading SBOM %s: %w", filepath.Base(path), err)
	}
	if len(content) > MaxSBOMBytes {
		return fmt.Errorf("release: SBOM %s too large (%d bytes, max %d)", filepath.Base(path), len(content), MaxSBOMBytes)
	}
	var shape cyclonedxShape
	if err := json.Unmarshal(content, &shape); err != nil {
		return fmt.Errorf("release: SBOM %s is not valid JSON: %v", filepath.Base(path), err)
	}
	name := filepath.Base(path)
	if shape.BOMFormat == "" {
		return fmt.Errorf("release: SBOM %s is valid JSON but missing required field bomFormat", name)
	}
	if shape.BOMFormat != "CycloneDX" {
		return fmt.Errorf("release: SBOM %s: bomFormat is %q, want CycloneDX", name, shape.BOMFormat)
	}
	if shape.SpecVersion == "" {
		return fmt.Errorf("release: SBOM %s is valid JSON but missing required field specVersion", name)
	}
	if shape.Version == nil {
		return fmt.Errorf("release: SBOM %s is valid JSON but missing required field version", name)
	}
	if _, ok := shape.Version.(float64); !ok {
		return fmt.Errorf("release: SBOM %s: version is not a number", name)
	}
	if shape.Components == nil {
		return fmt.Errorf("release: SBOM %s is valid JSON but missing required field components", name)
	}
	if _, ok := shape.Components.([]any); !ok {
		return fmt.Errorf("release: SBOM %s: components is not a list", name)
	}
	return nil
}
