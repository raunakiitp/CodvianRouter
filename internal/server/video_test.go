package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/modality"
)

// fakeVideoExtractor returns a fixed two-frame extraction for any input, so
// the drilldown test needs no real ffmpeg.
type fakeVideoExtractor struct{}

func (fakeVideoExtractor) Extract(ctx context.Context, src string, opts modality.ExtractOpts) (*modality.Extraction, error) {
	tl := &modality.Timeline{
		Start:    0,
		End:      2 * time.Second,
		Interval: 1 * time.Second,
		Frames:   []modality.Frame{{Index: 0, Offset: 0}, {Index: 1, Offset: time.Second}},
	}
	return &modality.Extraction{
		Timeline: tl,
		Frames: []modality.ExtractedFrame{
			{Index: 0, Offset: 0},
			{Index: 1, Offset: time.Second},
		},
		Sheet:    []byte("<svg>contact sheet</svg>"),
		HasAudio: false,
	}, nil
}

// TestWiredVideoBridgeDrilldownResolves proves the A8.3 production wiring of
// the drilldown store: WithVideoBridge gives the Server a PERSISTENT store, so
// a handle minted by one request resolves from a later request (it is not a
// throwaway per-request store whose handles are discarded). Removal of the
// WithVideoBridge wiring makes the second request 404.
func TestWiredVideoBridgeDrilldownResolves(t *testing.T) {
	store := modality.NewStore(time.Now)
	srv := serverForVideoTest(store)

	// Request 1: extract. The store is consulted (byte-cap allow), a handle is
	// minted into the shared store.
	rec1 := doVideoExtract(t, srv)
	if rec1.Code != http.StatusOK {
		t.Fatalf("extract status = %d, want 200 (body %s)", rec1.Code, rec1.Body.String())
	}
	var out struct {
		Handle   string             `json:"handle"`
		Timeline *modality.Timeline `json:"timeline"`
	}
	if err := json.Unmarshal(rec1.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal extract: %v", err)
	}
	if out.Handle == "" {
		t.Fatalf("extract returned no handle")
	}
	if out.Timeline == nil || len(out.Timeline.Frames) != 2 {
		t.Fatalf("extract timeline frames = %+v, want 2", out.Timeline)
	}

	// Request 2: drilldown resolves the handle from the SAME store. A
	// per-request throwaway store would not have it.
	rec2 := doVideoFrame(t, srv, out.Handle, 1)
	if rec2.Code != http.StatusOK {
		t.Fatalf("drilldown status = %d, want 200 (handle %q body %s)", rec2.Code, out.Handle, rec2.Body.String())
	}
	var frame struct {
		Frame    int   `json:"frame"`
		OffsetMS int64 `json:"offset_ms"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &frame); err != nil {
		t.Fatalf("unmarshal drilldown: %v", err)
	}
	if frame.Frame != 1 || frame.OffsetMS != 1000 {
		t.Fatalf("drilldown frame = %+v, want frame 1 at offset 1000ms", frame)
	}

	// Unknown handle still 404s.
	if rec := doVideoFrame(t, srv, "vh-no-such", 0); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown handle status = %d, want 404", rec.Code)
	}
}

func serverForVideoTest(store *modality.Store) *Server {
	return New(nil,
		WithStaticKeys("test-key-123"),
		WithLogger(log.New(io.Discard, "", 0)),
		WithVideoBridge(fakeVideoExtractor{}, store),
	)
}

func doVideoExtract(t *testing.T, srv *Server) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "clip.mp4")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := fw.Write([]byte("fake-video-bytes")); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/modality/video/extract", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	srv.handleVideoExtract(rec, req)
	return rec
}

func doVideoFrame(t *testing.T, srv *Server, handle string, n int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/v1/modality/video/handles/"+handle+"/frames/"+strconv.Itoa(n), nil)
	req.SetPathValue("id", handle)
	req.SetPathValue("n", strconv.Itoa(n))
	rec := httptest.NewRecorder()
	srv.handleVideoFrame(rec, req)
	return rec
}
