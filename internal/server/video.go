// Package server implements the HTTP gateway.
package server

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/modality"
)

// videoMaxUploadBytes caps one video upload staged for extraction at
// 1 GiB. Extracts are streamed to a temp file so a large upload does
// not live in handler memory; ffmpeg then reads the file directly.
const videoMaxUploadBytes = 1 << 30

// videoBridgeTTL is how long a drilldown handle survives after
// extraction.
const videoBridgeTTL = 10 * time.Minute

// handleVideoExtract serves POST /v1/modality/video/extract: an
// uploaded video is probed for its duration (ffprobe) and a frame
// timeline is reported at the requested interval, plus a contact
// sheet layout and a TTL'd drilldown handle. ffmpeg must be
// installed on the host: when it is not, the extractor answers
// ErrFFmpegMissing and this handler answers 503 naming it — no
// frames are ever faked. Per-principal caps (frames per video,
// cumulative bytes) are enforced before and after extraction.
func (s *Server) handleVideoExtract(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		writeError(w, http.StatusBadRequest, "video extract request must be multipart/form-data")
		return
	}
	// Read the interval and the uploaded file from the STREAMING multipart
	// reader — never r.FormValue, which would parse the whole multipart
	// body into memory and drain r.Body, leaving this reader with nothing
	// (the previous code drained the body and then saw an empty stream,
	// so every request answered "multipart body is malformed").
	interval := 10 * time.Second
	mr := multipart.NewReader(r.Body, params["boundary"])
	var tmp *os.File
	var size int64
	var fileName string
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "video extract request multipart body is malformed")
			return
		}
		switch part.FormName() {
		case "interval":
			b, _ := io.ReadAll(io.LimitReader(part, 64))
			if d, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && d > 0 {
				interval = time.Duration(d) * time.Second
			}
			continue
		case "file":
			// fall through to the file staging below
		default:
			io.Copy(io.Discard, part)
			continue
		}
		fileName = part.FileName()
		tmp, err = os.CreateTemp("", "codvian-video-*.part")
		if err != nil {
			writeServerError(w, http.StatusInternalServerError, "video extract could not stage upload")
			return
		}
		defer os.Remove(tmp.Name())
		defer tmp.Close()
		written, err := io.CopyN(tmp, part, videoMaxUploadBytes+1)
		size = written
		if err == nil {
			writeError(w, http.StatusRequestEntityTooLarge, "video upload too large")
			return
		}
		break
	}
	if tmp == nil {
		writeError(w, http.StatusBadRequest, "video extract request file is required")
		return
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		writeServerError(w, http.StatusInternalServerError, "video extract could not re-stage upload")
		return
	}
	principal := s.callerKeyID(r)
	store := s.VideoStore
	if store == nil {
		store = modality.NewStore(time.Now)
	}
	ext := s.VideoExtractor
	if ext == nil {
		ext = modality.FFmpegExtractor{}
	}
	if !store.AllowExtraction(principal, 0, size) {
		writeError(w, http.StatusPaymentRequired, "video extract exceeds the principal's byte cap")
		return
	}
	extraction, err := ext.Extract(r.Context(), tmp.Name(), modality.ExtractOpts{Interval: interval})
	if err != nil {
		if errors.Is(err, modality.ErrFFmpegMissing) || errors.Is(err, modality.ErrFFprobeMissing) {
			writeError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		writeError(w, http.StatusBadGateway, "video extract failed: "+err.Error())
		return
	}
	tl := extraction.Timeline
	if !store.AllowExtraction(principal, len(extraction.Frames), size) {
		writeError(w, http.StatusPaymentRequired, "video extract exceeds the principal's frame cap")
		return
	}
	store.RecordExtraction(principal, len(extraction.Frames), size)
	indices := make([]int, len(extraction.Frames))
	for i := range indices {
		indices[i] = i
	}
	handle, expires := store.CreateBridgeHandle(principal, fileName, tl, extraction.Sheet, indices, videoBridgeTTL)
	type frameInfo struct {
		Index    int
		OffsetMS int64
		Path     string
	}
	frames := make([]frameInfo, len(extraction.Frames))
	for i, f := range extraction.Frames {
		frames[i] = frameInfo{Index: f.Index, OffsetMS: f.Offset.Milliseconds(), Path: f.Path}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"handle":        handle,
		"expires_at":    expires,
		"timeline":      tl,
		"frames":        frames,
		"contact_sheet": extraction.SheetPath,
		"has_audio":     extraction.HasAudio,
		"audio_path":    extraction.AudioPath,
	})
}

// handleVideoFrame serves GET
// /v1/modality/video/handles/{id}/frames/{n}: drilldown metadata for
// one extracted frame — its offset in the source video, resolved from
// the TTL'd handle. Unknown or expired handles answer 404.
func (s *Server) handleVideoFrame(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("id")
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 {
		writeError(w, http.StatusBadRequest, "invalid frame index")
		return
	}
	store := s.VideoStore
	if store == nil {
		store = modality.NewStore(time.Now)
	}
	video, tl, sheet, frameIndices, ok := store.GetBridgeHandle(id)
	if !ok {
		// Legacy (frameless) handles minted before the
		// frame-carrying handles: still resolve offset metadata.
		video, tl, ok = store.GetHandle(id)
	}
	if !ok {
		writeError(w, http.StatusNotFound, "video handle unknown or expired")
		return
	}
	if tl == nil || n >= len(tl.Frames) {
		writeError(w, http.StatusNotFound, "video frame unknown")
		return
	}
	frame := map[string]any{
		"handle":    id,
		"frame":     n,
		"video":     video,
		"offset_ms": tl.Frames[n].Offset.Milliseconds(),
	}
	if sheet != nil {
		frame["contact_sheet"] = true
		frame["frames"] = frameIndices
	}
	writeJSON(w, http.StatusOK, frame)
}
