// Package modality implements the modality bridges (B3-24,
// PARITY "Modality bridges (vision/audio/video reroute)"): when a
// request carries content in a modality its target model cannot
// serve, the request is rerouted to a model that can — the same
// shape as the sector-typical Vision/Audio/VideoBridge guardrails
// (registry.ts:308-310), which reroute image-bearing requests to
// the fastest available vision-capable model and describe media
// via a capable model for combos.
//
// What this slice builds: request-modality detection, the
// capability check, and the reroute decision + pool pick — plus
// the describe/transcribe machinery (the sector-typical combo
// behaviour): building the describe/transcribe request for a
// capable model, replacing media parts with the returned text,
// a result cache for descriptions, and bridge stats. The
// describe/transcribe TRANSPORT lives behind the MediaDescriber
// interface: this package owns the request shape, the cache and
// the stats; the router owns the upstream call and wires a real
// describer (Engine.Describer, backed by its upstream chat path).
// The live request path is modality-aware too: the router's
// ModalityCapability/ModalityPool hooks report the full
// Vision/Audio/Video record, so audio/video reroute live and
// fail open when unknown, exactly as vision does.
//
// Bridge outcomes (Decision): Direct, Reroute, Describe,
// Transcribe, Unbridged. Reroute retargets the whole request at a
// capable pool model. Describe keeps the serving target and
// converts vision/video media to text first (the text-only request
// then goes to the original target). Transcribe is the audio form
// of Describe. Unbridged leaves the request untouched so the
// upstream refuses honestly, exactly as before the bridge existed.
//
// Wire limitation (honest, recorded here): this repo's wire
// ContentPart carries a payload only for image_url parts
// (ImageURL.URL). input_audio and video_url/video parts decode
// but carry no data payload, so a chat-path transcribe/describe of
// audio or video input has no media bytes to send upstream. The
// router's maybeBridgeModality REFUSES such a transform with a
// clear error before it ever reaches the describer (the A8.3 gate,
// pinned by TestEngineChatAudioVideoRefuseHonestly): a chat
// request never claims a "describe"/"transcribe" it did not do and
// never forwards raw audio/video to a confirmed-incapable model.
// Real audio transcription is served by the self-loop
// POST /v1/audio/transcriptions endpoint, which forwards the raw
// upload through router.AudioPassthrough to a confirmed
// audio-capable model.
// No capability is ever invented: a model without a confirmed
// capability declaration (known && capable) is never used for a
// bridge, and a partially bridgeable request stays unbridged
// rather than leaking raw media to a model that cannot take it.
//
// Audio and video capability now HAS a source: the models.dev
// [modalities] table (the same table vision comes from) lists
// audio/video input, and the sync carries it into
// Model.Audio/AudioKnown and Model.Video/VideoKnown — no
// capability is guessed from a model id.
package modality

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrFFmpegMissing is returned by the video bridge when ffmpeg is not
// installed on the host: the bridge refuses honestly, it never fakes
// frames.
var ErrFFmpegMissing = errors.New("modality: video bridge requires ffmpeg; ffmpeg is not installed on this host — refusing; no frames will be faked")

// Extractor extracts frames from a video file. Implementations shell
// out to ffmpeg at runtime; the build never depends on ffmpeg.
type Extractor interface {
	Extract(ctx context.Context, src string, opts ExtractOpts) (*Timeline, error)
}

// FFmpegExtractor probes the video duration with ffprobe (ffmpeg must
// be installed on the host — LookPath fails fast with
// ErrFFmpegMissing otherwise) and reports a frame timeline at the
// requested interval.
type FFmpegExtractor struct{}

func (FFmpegExtractor) Extract(ctx context.Context, src string, opts ExtractOpts) (*Timeline, error) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, ErrFFmpegMissing
	}
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", src).Output()
	if err != nil {
		return nil, fmt.Errorf("modality: video duration probe failed: %w", err)
	}
	d, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil {
		return nil, fmt.Errorf("modality: video duration unparseable: %w", err)
	}
	if d <= 0 {
		return nil, fmt.Errorf("modality: video duration not positive")
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = 10 * time.Second
	}
	return TimelineFrom(time.Duration(d*1e9), interval)
}

// ExtractOpts carries the parameters of one extraction.
type ExtractOpts struct {
	Interval time.Duration
}

// Timeline is one extraction's frame timeline: one frame every
// Interval from Start to End.
type Timeline struct {
	Start    time.Duration
	End      time.Duration
	Interval time.Duration
	Frames   []Frame
}

// Frame is one extracted frame: its index and offset into the source.
type Frame struct {
	Index  int
	Offset time.Duration
}

// TimelineFrom builds a timeline for a video of the given duration,
// sampling one frame every interval. Pure: testable without ffmpeg.
func TimelineFrom(duration, interval time.Duration) (*Timeline, error) {
	if duration <= 0 {
		return nil, errors.New("modality: video duration must be positive")
	}
	if interval <= 0 {
		return nil, errors.New("modality: sample interval must be positive")
	}
	out := &Timeline{Start: 0, End: duration, Interval: interval}
	for offset := time.Duration(0); offset < duration; offset += interval {
		out.Frames = append(out.Frames, Frame{Index: len(out.Frames), Offset: offset})
	}
	return out, nil
}

// ContactSheet is the computed layout of a contact sheet: a grid of
// frame cells. Pure layout data — no pixels are produced here; the
// operator renders the sheet from this layout and the drilldown
// frames.
type ContactSheet struct {
	Cols  int
	Rows  int
	CellW int
	CellH int
	Cells []SheetCell
}

// SheetCell is one cell of a contact sheet: which frame it shows and
// where it is placed.
type SheetCell struct {
	Frame int
	X     int
	Y     int
	W     int
	H     int
}

// ContactSheetLayout computes the grid for frameCount frames onto a
// sheet of sheetW x sheetH with cells of cellW x cellH, filling
// rows left to right, top to bottom. Pure: testable without ffmpeg.
func ContactSheetLayout(frameCount int, sheetW, sheetH, cellW, cellH int) (*ContactSheet, error) {
	if frameCount <= 0 {
		return nil, errors.New("modality: contact sheet needs at least one frame")
	}
	if cellW <= 0 || cellH <= 0 {
		return nil, errors.New("modality: contact sheet cell size must be positive")
	}
	if sheetW <= 0 || sheetH <= 0 {
		return nil, errors.New("modality: contact sheet size must be positive")
	}
	cols := sheetW / cellW
	rows := sheetH / cellH
	if cols == 0 || rows == 0 {
		return nil, errors.New("modality: contact sheet too small for one cell")
	}
	if frameCount > cols*rows {
		return nil, errors.New("modality: contact sheet too small for the frame count")
	}
	out := &ContactSheet{Cols: cols, Rows: rows, CellW: cellW, CellH: cellH}
	for i := 0; i < frameCount; i++ {
		out.Cells = append(out.Cells, SheetCell{Frame: i, X: (i % cols) * cellW, Y: (i / cols) * cellH, W: cellW, H: cellH})
	}
	return out, nil
}

// Store keeps per-principal extraction caps and TTL'd drilldown
// handles for the video bridge. Safe for concurrent use.
type Store struct {
	mu                 sync.Mutex
	now                func() time.Time
	maxFramesPerVideo  int
	maxBytesPrincipal  int64
	usedBytesPrincipal map[string]int64
	handles            map[string]handleEntry
	handleSeq          uint64
}

type handleEntry struct {
	principal string
	video     string
	timeline  *Timeline
	expires   time.Time
}

func NewStore(now func() time.Time, opts ...StoreOption) *Store {
	s := &Store{
		now:                now,
		maxFramesPerVideo:  0, // unlimited unless configured
		maxBytesPrincipal:  0, // unlimited unless configured
		usedBytesPrincipal: map[string]int64{},
		handles:            map[string]handleEntry{},
	}
	if s.now == nil {
		s.now = time.Now
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// StoreOption configures one Store cap.
type StoreOption func(*Store)

// WithFrameCap caps the frames one extracted video may contain.
func WithFrameCap(n int) StoreOption {
	return func(s *Store) { s.maxFramesPerVideo = n }
}

// WithByteCap caps the cumulative extracted bytes per principal.
func WithByteCap(n int64) StoreOption {
	return func(s *Store) { s.maxBytesPrincipal = n }
}

// AllowExtraction reports whether one extraction of frames frames and
// size bytes is within the principal's caps.
func (s *Store) AllowExtraction(principal string, frames int, size int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.maxFramesPerVideo > 0 && frames > s.maxFramesPerVideo {
		return false
	}
	if s.maxBytesPrincipal > 0 {
		if s.usedBytesPrincipal[principal]+size > s.maxBytesPrincipal {
			return false
		}
	}
	return true
}

// RecordExtraction records one extraction's bytes against the
// principal's cumulative cap.
func (s *Store) RecordExtraction(principal string, frames int, size int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usedBytesPrincipal[principal] += size
}

// CreateHandle registers one TTL'd drilldown handle for the extracted
// video and returns its id and expiry.
func (s *Store) CreateHandle(principal, video string, tl *Timeline, ttl time.Duration) (string, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handleSeq++
	id := fmt.Sprintf("vh-%d", s.handleSeq)
	s.handles[id] = handleEntry{principal: principal, video: video, timeline: tl, expires: s.now().Add(ttl)}
	return id, s.handles[id].expires
}

// GetHandle returns the drilldown video for one handle, or ok=false
// when the handle is unknown or its TTL has expired.
func (s *Store) GetHandle(handle string) (video string, tl *Timeline, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.handles[handle]
	if !ok || s.now().After(e.expires) {
		return "", nil, false
	}
	return e.video, e.timeline, true
}
