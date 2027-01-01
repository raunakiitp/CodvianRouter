package release

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestValidateCycloneDXSBOM pins the strict shape check the G39
// release-green sweep runs on the SBOM it generates. Valid JSON is NOT
// an SBOM: the document must carry bomFormat, specVersion, version and
// components, and the format must be CycloneDX. The sweep used to
// assert this in an inline python heredoc inside the workflow file —
// untestable by `go test`, so a drift in the check could only be found
// by the nightly itself.
func TestValidateCycloneDXSBOM(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name    string
		content string
		wantErr string // substring the error must carry; "" means no error
	}{
		{"valid", `{"bomFormat":"CycloneDX","specVersion":"1.6","version":1,"components":[]}`, ""},
		{"valid-with-components", `{"bomFormat":"CycloneDX","specVersion":"1.6","version":1,` +
			`"components":[{"type":"library","name":"example.com/mod","version":"v1.0.0"}]}`, ""},
		{"not-json", `{not json`, "not valid JSON"},
		{"json-but-not-an-sbom", `{"foo":1}`, "missing required field"},
		{"missing-bom-format", `{"specVersion":"1.6","version":1,"components":[]}`, "missing required field bomFormat"},
		{"wrong-bom-format", `{"bomFormat":"SPDX","specVersion":"1.6","version":1,"components":[]}`, "bomFormat"},
		{"missing-spec-version", `{"bomFormat":"CycloneDX","version":1,"components":[]}`, "missing required field specVersion"},
		{"empty-spec-version", `{"bomFormat":"CycloneDX","specVersion":"","version":1,"components":[]}`, "specVersion"},
		{"missing-version", `{"bomFormat":"CycloneDX","specVersion":"1.6","components":[]}`, "missing required field version"},
		{"version-not-a-number", `{"bomFormat":"CycloneDX","specVersion":"1.6","version":"1","components":[]}`, "version"},
		{"missing-components", `{"bomFormat":"CycloneDX","specVersion":"1.6","version":1}`, "missing required field components"},
		{"components-not-a-list", `{"bomFormat":"CycloneDX","specVersion":"1.6","version":1,"components":{"a":1}}`, "components"},
	}
	for _, tc := range cases {
		p := filepath.Join(dir, tc.name+".json")
		if err := os.WriteFile(p, []byte(tc.content), 0o644); err != nil {
			t.Fatalf("%s: write: %v", tc.name, err)
		}
		err := ValidateCycloneDXSBOM(p)
		if tc.wantErr == "" {
			if err != nil {
				t.Errorf("%s: want a valid CycloneDX SBOM, got error: %v", tc.name, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: want an error mentioning %q, got none", tc.name, tc.wantErr)
			continue
		}
		if !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: error %q does not mention %q", tc.name, err, tc.wantErr)
		}
	}
}

// TestValidateCycloneDXSBOMMissingFile proves a missing SBOM is an
// error naming the file, not a silent pass: the sweep must not report
// a green SBOM check for a file that was never written.
func TestValidateCycloneDXSBOMMissingFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "absent.json")
	err := ValidateCycloneDXSBOM(p)
	if err == nil {
		t.Fatal("a missing SBOM file must be an error")
	}
	if !strings.Contains(err.Error(), "absent.json") {
		t.Errorf("error %q must name the missing file", err)
	}
}

// TestValidateCycloneDXSBOMAcceptsGeneratedSBOM closes the loop between
// the generator and the validator: the SBOM this package renders must
// pass the shape check the release-green sweep runs on it, so the
// nightly can never validate a document the generator cannot produce.
func TestValidateCycloneDXSBOMAcceptsGeneratedSBOM(t *testing.T) {
	raw, err := GenerateSBOM("example.com/mod", "0.0.0-test", []Module{
		{Path: "example.com/dep", Version: "v1.2.3"},
	})
	if err != nil {
		t.Fatalf("GenerateSBOM: %v", err)
	}
	p := filepath.Join(t.TempDir(), "sbom.cyclonedx.json")
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := ValidateCycloneDXSBOM(p); err != nil {
		t.Fatalf("the generated SBOM must pass the strict shape check: %v", err)
	}
}
