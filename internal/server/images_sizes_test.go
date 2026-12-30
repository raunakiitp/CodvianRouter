package server

// Size-set coverage for the images endpoints: the full documented
// OpenAI size set, the aspect-ratio mapping, the response back-mapping
// and the honest rejection boundary on both paths.
//
// These tests are split into their own file so the size contract reads
// as one unit next to the mapping code it pins.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestImagesGenerationsDocumentedSizesReachUpstreamVerbatim sends every
// size in the documented OpenAI set (including the "auto" literal)
// through the generations path and requires a 200 with the size
// reaching the upstream verbatim and every other field intact.
// Removing any size entry from knownOpenAISizes turns this test red:
// the request would be refused 400 before dialling.
func TestImagesGenerationsDocumentedSizesReachUpstreamVerbatim(t *testing.T) {
	documented := []string{
		"1024x1024", "1792x1024", "1024x1792",
		"256x256", "512x512", "1024x1536", "1536x1024",
		"auto",
	}
	wantFields := map[string]any{
		"model":           "mock-model",
		"prompt":          "A red sailboat",
		"n":               3,
		"quality":         "high",
		"user":            "acct-42",
		"response_format": "b64_json",
	}
	for _, size := range documented {
		t.Run(size, func(t *testing.T) {
			eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
			srv := newTestServer(t, eng)
			reqBody := map[string]any{
				"model":           "mock-model",
				"prompt":          "A red sailboat",
				"size":            size,
				"n":               3,
				"quality":         "high",
				"user":            "acct-42",
				"response_format": "b64_json",
			}
			body, err := json.Marshal(reqBody)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}

			rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", body, "application/json", "test-key-123")
			if rec.Code != http.StatusOK {
				t.Fatalf("size %q: status = %d, want 200 (body: %s)", size, rec.Code, rec.Body.String())
			}
			if eng.imageCalls != 1 {
				t.Fatalf("size %q: engine calls = %d, want 1", size, eng.imageCalls)
			}
			var got map[string]json.RawMessage
			if err := json.Unmarshal(eng.lastReq.Body, &got); err != nil {
				t.Fatalf("size %q: upstream body is not JSON: %v (%s)", size, err, eng.lastReq.Body)
			}
			// Check size field verbatim.
			if string(got["size"]) != fmt.Sprintf("%q", size) {
				t.Errorf("size %q: upstream size = %s, want it forwarded verbatim", size, got["size"])
			}
			// Check other fields by unmarshaling to proper types.
			for name, wantValue := range wantFields {
				var gotValue any
				if err := json.Unmarshal(got[name], &gotValue); err != nil {
					t.Errorf("size %q: field %q unmarshal: %v", size, name, err)
					continue
				}
				if name == "n" {
					v, ok := gotValue.(float64)
					if !ok || v != 3 {
						t.Errorf("size %q: upstream field %q = %v, want 3", size, name, gotValue)
					}
					continue
				}
				if gotValue != wantValue {
					t.Errorf("size %q: upstream field %q = %v, want %v", size, name, gotValue, wantValue)
				}
			}
		})
	}
}

// TestImagesAspectRatiosMapToCanonicalSizesWithFieldsIntact checks every
// documented aspect ratio on the generations path, including the new
// 2:3 / 3:2 pair: the canonical size reaches the upstream and every
// other field travels intact.
func TestImagesAspectRatiosMapToCanonicalSizesWithFieldsIntact(t *testing.T) {
	cases := []struct{ ratio, want string }{
		{"1:1", "1024x1024"},
		{"16:9", "1792x1024"},
		{"9:16", "1024x1792"},
		{"2:3", "1024x1536"},
		{"3:2", "1536x1024"},
	}
	wantFields := map[string]any{
		"model":           "mock-model",
		"prompt":          "A red sailboat",
		"n":               3,
		"quality":         "high",
		"user":            "acct-42",
		"response_format": "b64_json",
	}
	for _, tc := range cases {
		t.Run(tc.ratio, func(t *testing.T) {
			eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
			srv := newTestServer(t, eng)
			reqBody := map[string]any{
				"model":           "mock-model",
				"prompt":          "A red sailboat",
				"size":            tc.ratio,
				"n":               3,
				"quality":         "high",
				"user":            "acct-42",
				"response_format": "b64_json",
			}
			body, err := json.Marshal(reqBody)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", body, "application/json", "test-key-123")
			if rec.Code != http.StatusOK {
				t.Fatalf("ratio %q: status = %d, want 200 (body: %s)", tc.ratio, rec.Code, rec.Body.String())
			}
			var got map[string]json.RawMessage
			if err := json.Unmarshal(eng.lastReq.Body, &got); err != nil {
				t.Fatalf("ratio %q: upstream body is not JSON: %v (%s)", tc.ratio, err, eng.lastReq.Body)
			}
			if string(got["size"]) != fmt.Sprintf("%q", tc.want) {
				t.Errorf("ratio %q: upstream size = %s, want %q", tc.ratio, got["size"], tc.want)
			}
			for name, wantValue := range wantFields {
				var gotValue any
				if err := json.Unmarshal(got[name], &gotValue); err != nil {
					t.Errorf("ratio %q: field %q unmarshal: %v", tc.ratio, name, err)
					continue
				}
				if name == "n" {
					v, ok := gotValue.(float64)
					if !ok || v != 3 {
						t.Errorf("ratio %q: upstream field %q = %v, want 3", tc.ratio, name, gotValue)
					}
					continue
				}
				if gotValue != wantValue {
					t.Errorf("ratio %q: upstream field %q = %v, want %v", tc.ratio, name, gotValue, wantValue)
				}
			}
		})
	}
}

// TestImagesResponseBackMappingCoversNewSizes checks the response-side
// mapping for every new size (and the existing ones), plus that an
// upstream "auto" is passed through rather than turned into a ratio.
func TestImagesResponseBackMappingCoversNewSizes(t *testing.T) {
	cases := []struct{ upstream, want string }{
		{"256x256", "1:1"},
		{"512x512", "1:1"},
		{"1024x1536", "2:3"},
		{"1536x1024", "3:2"},
		{"1024x1024", "1:1"},
		{"1792x1024", "16:9"},
		{"1024x1792", "9:16"},
		{"auto", "auto"},
	}
	for _, tc := range cases {
		t.Run(tc.upstream, func(t *testing.T) {
			eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
			eng.imageResp = &provider.ImageResponse{
				StatusCode: http.StatusOK,
				Model:      "mock-model",
				Body: json.RawMessage(fmt.Sprintf(
					`{"created":1794000000,"data":[{"b64_json":"AAAABBBB"}],"model":"mock-model","size":%q}`,
					tc.upstream)),
			}
			srv := newTestServer(t, eng)
			body := `{"model":"mock-model","prompt":"A red sailboat","size":"1024x1024"}`
			rec := doImageReq(t, srv, srv.handleImagesGenerations, http.MethodPost, "/v1/images/generations", []byte(body), "application/json", "test-key-123")
			if rec.Code != http.StatusOK {
				t.Fatalf("upstream size %q: status = %d, want 200 (body: %s)", tc.upstream, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"size":`+fmt.Sprintf("%q", tc.want)) {
				t.Errorf("upstream size %q: client body = %s, want size %q", tc.upstream, rec.Body.String(), tc.want)
			}
		})
	}
}

// TestImagesEdits1024x1536TravelsVerbatim proves a new canonical size
// on the edits path needs no rebuild: the multipart bytes and boundary
// reach the engine unchanged, and the image part is byte-identical.
func TestImagesEdits1024x1536TravelsVerbatim(t *testing.T) {
	eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
	srv := newTestServer(t, eng)
	imageBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x01, 0x02, 0x03}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", "mock-model")
	_ = mw.WriteField("prompt", "Add a lighthouse")
	_ = mw.WriteField("size", "1024x1536")
	_ = mw.WriteField("n", "3")
	_ = mw.WriteField("quality", "high")
	_ = mw.WriteField("user", "acct-42")
	part, err := mw.CreateFormFile("image", "in.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(imageBytes); err != nil {
		t.Fatalf("write image part: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("mw.Close: %v", err)
	}
	raw := buf.Bytes()

	rec := doImageReq(t, srv, srv.handleImagesEdits, http.MethodPost, "/v1/images/edits", raw, mw.FormDataContentType(), "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(eng.lastReq.Body, raw) {
		t.Errorf("engine body differs from the client's multipart bytes (%d vs %d bytes): an unchanged canonical size must travel verbatim", len(eng.lastReq.Body), len(raw))
	}
	if eng.lastReq.ContentType != mw.FormDataContentType() {
		t.Errorf("engine Content-Type = %q, want %q (unchanged size keeps the original boundary)", eng.lastReq.ContentType, mw.FormDataContentType())
	}
	fields, files := readMultipartFields(t, eng.lastReq.Body, eng.lastReq.ContentType)
	if got := fields["size"]; got != "1024x1536" {
		t.Errorf("upstream size field = %q, want %q", got, "1024x1536")
	}
	if got := files["image"]; !bytes.Equal(got, imageBytes) {
		t.Errorf("upstream image part = %x, want byte-identical %x", got, imageBytes)
	}
	if eng.lastReq.Operation != provider.ImageEdits || eng.lastReq.Model != "mock-model" || eng.lastReq.PromptText != "Add a lighthouse" {
		t.Errorf("engine request = %+v, want edits/mock-model with the prompt", eng.lastReq)
	}
}

// TestImages640x480RejectedOnBothPathsPreDial pins the honest rejection
// boundary on both endpoints: a well-formed but unmapped size is a 400
// before any provider is dialled, never forwarded.
func TestImages640x480RejectedOnBothPathsPreDial(t *testing.T) {
	cases := []struct {
		op   string
		path string
	}{
		{"generations", "/v1/images/generations"},
		{"edits", "/v1/images/edits"},
	}
	for _, tc := range cases {
		t.Run(tc.op, func(t *testing.T) {
			eng := &imageFakeEngine{fakeEngine: &fakeEngine{}}
			srv := newTestServer(t, eng)
			var body []byte
			contentType := "application/json"
			handler := srv.handleImagesGenerations
			if tc.op == "edits" {
				var buf bytes.Buffer
				mw := multipart.NewWriter(&buf)
				_ = mw.WriteField("model", "mock-model")
				_ = mw.WriteField("prompt", "Add a lighthouse")
				_ = mw.WriteField("size", "640x480")
				part, err := mw.CreateFormFile("image", "in.png")
				if err != nil {
					t.Fatalf("CreateFormFile: %v", err)
				}
				if _, err := part.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n'}); err != nil {
					t.Fatalf("write image part: %v", err)
				}
				if err := mw.Close(); err != nil {
					t.Fatalf("mw.Close: %v", err)
				}
				body = buf.Bytes()
				contentType = mw.FormDataContentType()
				handler = srv.handleImagesEdits
			} else {
				body = []byte(`{"model":"mock-model","prompt":"A red sailboat","size":"640x480"}`)
			}

			rec := doImageReq(t, srv, handler, http.MethodPost, tc.path, body, contentType, "test-key-123")
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("size 640x480 (%s): status = %d, want 400 (body: %s)", tc.op, rec.Code, rec.Body.String())
			}
			if eng.imageCalls != 0 {
				t.Errorf("size 640x480 (%s): engine calls = %d, want 0 (refused before dialling)", tc.op, eng.imageCalls)
			}
			if !strings.Contains(rec.Body.String(), "640x480") {
				t.Errorf("size 640x480 (%s): body = %q, want it to name the refused size", tc.op, rec.Body.String())
			}
		})
	}
}
