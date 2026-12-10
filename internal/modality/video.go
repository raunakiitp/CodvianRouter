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
// Audio and video capability now HAS a source: the models.dev
// [modalities] table (the same table vision comes from) lists
// audio/video input, and the sync carries it into
// Model.Audio/AudioKnown and Model.Video/VideoKnown — no
// capability is guessed from a model id.
//
// The VIDEO BRIDGE (this file): when a confirmed video-incapable
// target is sent a video the promotion allowlist does not admit
// for raw native playback, the clip is routed through the
// frame-extraction bridge instead of being forwarded raw:
//
//  1. ffprobe probes the duration; ffmpeg extracts N evenly spaced
//     frames (default 8, configurable 1-32) as real images. When
//     ffmpeg/ffprobe are not installed the bridge refuses with a
//     named error — no frames are ever faked.
//  2. The frames are composed into one contact sheet (a grid image
//     with per-frame timestamps), cached by video hash, and sent to
//     a vision-capable model for description.
//  3. Drilldown handles are frame-carrying: each handle references
//     the contact sheet plus the frame indices/timestamps, so a
//     drilldown re-sends the exact frame(s).
//  4. STT: when the clip carries an audio track it is extracted and
//     transcribed through the audio transcribe path
//     (DescribePrompt(Audio)) and the transcript is attached to the
//     video description. No audio track -> has_audio: false, and no
//     transcript is invented.
//  5. The promotion allowlist lists the models/endpoints allowed
//     raw video natively; everything else is bridged through frames.
//     The allowlist defaults empty: every video is bridged.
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
// audio-capable model; real video extraction is served by
// POST /v1/modality/video/extract (ffmpeg frames + contact sheet).
// No capability is ever invented: a model without a confirmed
// capability declaration (known && capable) is never used for a
// bridge, and a partially bridgeable request stays unbridged
// rather than leaking raw media to a model that cannot take it.
package modality

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// defaultFrameCount is the number of evenly spaced frames the
	// video bridge extracts when ExtractOpts.Frames is unset.
	defaultFrameCount = 8
	// minFrameCount/maxFrameCount bound the configurable frame count.
	minFrameCount = 1
	maxFrameCount = 32
)

// ErrFFmpegMissing is returned by the video bridge when ffmpeg is not
// installed on the host: the bridge refuses honestly, it never fakes
// frames.
var ErrFFmpegMissing = errors.New("modality: video bridge requires ffmpeg; ffmpeg is not installed on this host — refusing; no frames will be faked")

// ErrFFprobeMissing is returned when ffprobe is not installed.
var ErrFFprobeMissing = errors.New("modality: video bridge requires ffprobe; ffprobe is not installed on this host — refusing; no frames will be faked")

// Extractor extracts frames from a video file. Implementations shell
// out to ffmpeg/ffprobe at runtime; the build never depends on them.
type Extractor interface {
	// Extract probes src for its duration, extracts N evenly spaced
	// frames (default 8, configurable 1-32), composes a contact
	// sheet, detects an audio track and returns the full result.
	// It refuses with ErrFFmpegMissing/ErrFFprobeMissing when the
	// binaries are absent — never falls back to a silent describe.
	Extract(ctx context.Context, src string, opts ExtractOpts) (*Extraction, error)
}

// ExtractOpts carries the parameters of one extraction.
type ExtractOpts struct {
	// Interval is the legacy sample interval (kept for the timeline
	// backbone; defaults to duration/frame count when zero).
	Interval time.Duration
	// Frames is the number of evenly spaced frames to extract.
	// Values outside 1-32 fall back to the default of 8.
	Frames int
}

func (o ExtractOpts) frameCount() int {
	if n := o.Frames; n >= minFrameCount && n <= maxFrameCount {
		return n
	}
	return defaultFrameCount
}

// ExtractedFrame is one frame extracted from a video: its index,
// offset into the source, and the path of the extracted image.
type ExtractedFrame struct {
	Index  int
	Offset time.Duration
	Path   string
}

// Extraction is the full result of extracting one video: real frame
// images, a contact sheet, and an optional audio track.
type Extraction struct {
	// VideoHash is the sha256 of the source video: it keys the
	// contact-sheet cache so the same clip is never re-sheeted.
	VideoHash string
	// Duration is the probe-reported duration of the source.
	Duration time.Duration
	// Timeline is the duration-only frame timeline (one frame per
	// sampling interval), kept for the duration-only decision path.
	Timeline *Timeline
	// Frames are the extracted frames, each with its image path.
	Frames []ExtractedFrame
	// Sheet is the composed contact sheet (SVG image) bytes.
	Sheet []byte
	// SheetPath is where the contact sheet was written on disk.
	SheetPath string
	// HasAudio reports whether the source carries an audio track.
	HasAudio bool
	// AudioPath is the extracted audio track ("" when HasAudio is
	// false), ready for the audio transcribe path.
	AudioPath string
}

// Timeline is one extraction's frame timeline: one frame every
// Interval from Start to End (duration-only backbone, no pixels).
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
// frame cells. Pure layout data — pixels are composed by
// ComposeContactSheet from this layout and the extracted frames.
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
// sheet of sheetW x sheetH with cells of cellW x cellH, filling rows
// left to right, top to bottom. Pure: testable without ffmpeg.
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

// FFmpegExtractor probes duration with ffprobe and extracts frames
// with ffmpeg (both must be installed on the host — LookPath fails
// fast with a named error otherwise).
type FFmpegExtractor struct{}

// bridgeTempRoot is the root of the per-hash extraction work dirs.
func bridgeTempRoot() string {
	root := os.Getenv("CODVIAN_VIDEO_BRIDGE_TEMP")
	if root == "" {
		root = os.TempDir()
	}
	return filepath.Join(root, "codvian-video-bridge")
}

func (FFmpegExtractor) Extract(ctx context.Context, src string, opts ExtractOpts) (*Extraction, error) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, ErrFFmpegMissing
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return nil, ErrFFprobeMissing
	}

	sum, err := sha256File(src)
	if err != nil {
		return nil, fmt.Errorf("modality: video hash failed: %w", err)
	}

	d, err := probeDuration(ctx, src)
	if err != nil {
		return nil, err
	}
	if d <= 0 {
		return nil, fmt.Errorf("modality: video duration not positive")
	}

	n := opts.frameCount()
	workDir := filepath.Join(bridgeTempRoot(), sum)
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return nil, fmt.Errorf("modality: video work dir failed: %w", err)
	}

	// Evenly spaced frame offsets: one frame every d/n, covering
	// [0, d). All offsets are strictly inside the duration so every
	// frame decodes.
	offsets := make([]time.Duration, n)
	for i := range offsets {
		offsets[i] = d * time.Duration(i) / time.Duration(n)
	}

	frames := make([]ExtractedFrame, 0, n)
	for i, off := range offsets {
		out := filepath.Join(workDir, fmt.Sprintf("frame_%03d.jpg", i))
		cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-ss",
			formatSeconds(off), "-i", src, "-frames:v", "1", "-q:v", "2", "-y", out)
		if b, err := cmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("modality: ffmpeg frame %d extraction failed: %w (%s)", i, err, strings.TrimSpace(string(b)))
		}
		if info, err := os.Stat(out); err != nil || info.Size() == 0 {
			return nil, fmt.Errorf("modality: ffmpeg frame %d produced no image", i)
		}
		frames = append(frames, ExtractedFrame{Index: i, Offset: off, Path: out})
	}

	// Audio track: detect via ffprobe, extract to wav when present.
	hasAudio, err := probeAudioStream(ctx, src)
	if err != nil {
		return nil, err
	}
	var audioPath string
	if hasAudio {
		audioPath = filepath.Join(workDir, "audio.wav")
		cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-vn", "-i", src,
			"-acodec", "pcm_s16le", "-ar", "16000", "-ac", "1", "-y", audioPath)
		if b, err := cmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("modality: ffmpeg audio extraction failed: %w (%s)", err, strings.TrimSpace(string(b)))
		}
		if info, err := os.Stat(audioPath); err != nil || info.Size() == 0 {
			return nil, fmt.Errorf("modality: ffmpeg audio extraction produced no track")
		}
	}

	// Contact sheet: grid of the extracted frames, each cell
	// stamped with its timestamp, cached by video hash.
	sheet, _ := contactSheetCache.Get(sum)
	if sheet == nil {
		sheet, err = ComposeContactSheet(frames, 1280, 720, 160, 90)
		if err != nil {
			return nil, err
		}
		contactSheetCache.Put(sum, sheet)
	}
	sheetPath := filepath.Join(workDir, "contact_sheet.svg")
	if err := os.WriteFile(sheetPath, sheet, 0o600); err != nil {
		return nil, fmt.Errorf("modality: contact sheet write failed: %w", err)
	}

	interval := opts.Interval
	if interval <= 0 {
		interval = d / time.Duration(n)
	}
	return &Extraction{
		VideoHash: sum,
		Duration:  d,
		Timeline: &Timeline{
			Start:    0,
			End:      d,
			Interval: interval,
			Frames:   framesToTimelineFrames(frames),
		},
		Frames:    frames,
		Sheet:     sheet,
		SheetPath: sheetPath,
		HasAudio:  hasAudio,
		AudioPath: audioPath,
	}, nil
}

// framesToTimelineFrames converts extracted frames to the legacy
// duration-only timeline frame list.
func framesToTimelineFrames(frames []ExtractedFrame) []Frame {
	out := make([]Frame, len(frames))
	for i, f := range frames {
		out[i] = Frame{Index: f.Index, Offset: f.Offset}
	}
	return out
}

// sha256File returns the hex sha256 of the file at path.
func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// probeDuration probes the container duration in seconds with ffprobe.
func probeDuration(ctx context.Context, src string) (time.Duration, error) {
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_entries",
		"format=duration", "-of", "csv=p=0", src).Output()
	if err != nil {
		return 0, fmt.Errorf("modality: video duration probe failed: %w", err)
	}
	secs, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil {
		return 0, fmt.Errorf("modality: video duration unparseable: %w", err)
	}
	return time.Duration(secs * 1e9), nil
}

// probeAudioStream reports whether src contains an audio stream.
func probeAudioStream(ctx context.Context, src string) (bool, error) {
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "a:0",
		"-show_entries", "stream=codec_type", "-of", "csv=p=0", src).Output()
	if err != nil {
		return false, fmt.Errorf("modality: audio stream probe failed: %w", err)
	}
	return strings.Contains(strings.TrimSpace(string(out)), "audio"), nil
}

// formatSeconds formats a duration as an ffmpeg -ss time spec (seconds,
// with fractional part).
func formatSeconds(d time.Duration) string {
	secs := float64(d) / float64(time.Second)
	return strconv.FormatFloat(secs, 'f', 3, 64)
}

// ComposeContactSheet composes one contact sheet image (SVG): a grid of
// the extracted frames, each cell stamped with its frame timestamp.
// Pure in layout: given the same frames and cell sizes it produces the
// same sheet, so it is testable without ffmpeg.
func ComposeContactSheet(frames []ExtractedFrame, sheetW, sheetH, cellW, cellH int) ([]byte, error) {
	if len(frames) == 0 {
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
	if len(frames) > cols*rows {
		return nil, errors.New("modality: contact sheet too small for the frame count")
	}

	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="`)
	b.WriteString(strconv.Itoa(sheetW))
	b.WriteString(`" height="`)
	b.WriteString(strconv.Itoa(sheetH))
	b.WriteString(`" viewBox="0 0 `)
	b.WriteString(strconv.Itoa(sheetW))
	b.WriteByte(' ')
	b.WriteString(strconv.Itoa(sheetH))
	b.WriteString(`">`)
	b.WriteString(`<rect width="100%" height="100%" fill="#0b0c10"/>`)
	for i, f := range frames {
		x := (i % cols) * cellW
		y := (i / cols) * cellH
		b.WriteString(`<image href="`)
		b.WriteString(escapeXML(filepath.Base(f.Path)))
		b.WriteString(`" x="`)
		b.WriteString(strconv.Itoa(x))
		b.WriteString(`" y="`)
		b.WriteString(strconv.Itoa(y))
		b.WriteString(`" width="`)
		b.WriteString(strconv.Itoa(cellW))
		b.WriteString(`" height="`)
		b.WriteString(strconv.Itoa(cellH))
		b.WriteString(`"/>`)
		b.WriteString(`<text x="`)
		b.WriteString(strconv.Itoa(x + 6))
		b.WriteString(`" y="`)
		b.WriteString(strconv.Itoa(y + cellH - 10))
		b.WriteString(`" fill="#ffffff" font-family="sans-serif" font-size="11">`)
		b.WriteString(escapeXML(formatOffset(f.Offset)))
		b.WriteString(`</text>`)
	}
	b.WriteString(`</svg>`)
	return []byte(b.String()), nil
}

// formatOffset formats a frame offset as M:SS.mmm (or H:MM:SS.mmm over an
// hour), stamped on each contact-sheet cell.
func formatOffset(d time.Duration) string {
	ms := d.Milliseconds()
	h := int(ms / 3_600_000)
	m := int(ms/60_000) % 60
	s := int(ms/1000) % 60
	rem := int(ms) % 1000
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d.%03d", h, m, s, rem)
	}
	return fmt.Sprintf("%d:%02d.%03d", m, s, rem)
}

// escapeXML escapes the minimal set of characters for XML text/attribute
// content so frame paths render safely in the contact sheet.
func escapeXML(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, "\"", "&quot;")
	return s
}

// ContactSheetCache is a video-hash-keyed cache of contact sheets: the
// same clip (same hash) is composed once and reused. Safe for concurrent
// use; entries are never evicted (sheets are small SVG text).
type ContactSheetCache struct {
	mu      sync.Mutex
	entries map[string][]byte
}

var contactSheetCache = ContactSheetCache{entries: map[string][]byte{}}

func (c *ContactSheetCache) Get(hash string) ([]byte, bool) {
	if c == nil || hash == "" {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	sheet, ok := c.entries[hash]
	return sheet, ok
}

func (c *ContactSheetCache) Put(hash string, sheet []byte) {
	if c == nil || hash == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string][]byte{}
	}
	c.entries[hash] = sheet
}

// ---------------------------------------------------------------------------
// Drilldown handles: frame-carrying (contact sheet + frame indices).

// Store keeps per-principal extraction caps and TTL'd drilldown
// handles for the video bridge. Handles created with CreateBridgeHandle
// are frame-carrying: they reference the contact sheet plus the frame
// indices/timestamps a drilldown re-sends. Safe for concurrent use.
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
	sheet     []byte
	frames    []int // frame indices carried by this drilldown handle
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
// video (legacy: no contact sheet or frame indices — the frameless
// form) and returns its id and expiry.
func (s *Store) CreateHandle(principal, video string, tl *Timeline, ttl time.Duration) (string, time.Time) {
	return s.CreateBridgeHandle(principal, video, tl, nil, nil, ttl)
}

// CreateBridgeHandle registers one TTL'd, frame-carrying drilldown
// handle: the contact sheet plus the frame indices/timestamps the
// drilldown re-sends. Returns its id and expiry.
func (s *Store) CreateBridgeHandle(principal, video string, tl *Timeline, sheet []byte, frames []int, ttl time.Duration) (string, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handleSeq++
	id := fmt.Sprintf("vh-%d", s.handleSeq)
	if frames == nil {
		frames = []int{}
	}
	s.handles[id] = handleEntry{principal: principal, video: video, timeline: tl, sheet: sheet, frames: frames, expires: s.now().Add(ttl)}
	return id, s.handles[id].expires
}

// GetHandle returns the drilldown video for one legacy handle, or
// ok=false when the handle is unknown or its TTL has expired.
func (s *Store) GetHandle(handle string) (video string, tl *Timeline, ok bool) {
	video, tl, _, _, ok = s.GetBridgeHandle(handle)
	return
}

// GetBridgeHandle returns the frame-carrying drilldown handle: the
// video, its timeline, the contact sheet, and the frame indices to
// re-send on drilldown. ok=false when unknown or expired.
func (s *Store) GetBridgeHandle(handle string) (video string, tl *Timeline, sheet []byte, frames []int, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.handles[handle]
	if !ok || s.now().After(e.expires) {
		return "", nil, nil, nil, false
	}
	return e.video, e.timeline, e.sheet, e.frames, true
}

// ---------------------------------------------------------------------------
// Video description: contact sheet + (optional) transcript.

// VideoDescription is the text the frame-extraction bridge produces for
// one video: the contact-sheet description, the sampled frame
// timestamps, and — when the clip carries audio — its transcript. A
// video without an audio track reports has_audio: false and no
// transcript is ever invented.
type VideoDescription struct {
	// Text is the full replacement text for the video part, including
	// the "[Video description: ...]" wrapper.
	Text string
	// HasAudio reports whether the source carried an audio track.
	HasAudio bool
	// Transcript is the audio transcript ("" when HasAudio is false
	// or transcription was not requested/failed).
	Transcript string
}

// SheetDescriber describes a contact sheet image to a vision-capable
// model. The transport (sending the sheet image upstream) is owned by
// the router, exactly like MediaDescriber's describe/transcribe
// transport.
type SheetDescriber interface {
	DescribeSheet(ctx context.Context, model Candidate, sheet []byte) (string, error)
}

// AudioTranscriber transcribes an extracted audio file. The transport
// sends the raw file to the dedicated audio transcribe endpoint
// (POST /v1/audio/transcriptions) with the DescribePrompt(Audio)
// instruction.
type AudioTranscriber interface {
	TranscribeFile(ctx context.Context, model Candidate, path string) (string, error)
}

// DescribeVideo produces one video's bridge description: it describes
// the contact sheet through d and, when the extraction carries audio,
// transcribes the extracted track through t and attaches the
// transcript. No audio track -> HasAudio: false and t is never called.
// Stats are recorded when stats is non-nil; a nil describer or (when
// audio is present) nil transcriber is an error.
func DescribeVideo(ctx context.Context, d SheetDescriber, t AudioTranscriber, stats *Stats, model Candidate, extraction *Extraction) (*VideoDescription, error) {
	if d == nil {
		return nil, fmt.Errorf("modality: no sheet describer wired")
	}
	if extraction == nil {
		return nil, fmt.Errorf("modality: no extraction to describe")
	}

	var parts []string
	sheetDesc, err := d.DescribeSheet(ctx, model, extraction.Sheet)
	if err != nil {
		if stats != nil {
			stats.RecordDescribe(false)
		}
		return nil, fmt.Errorf("modality: contact sheet describe failed: %w", err)
	}
	if strings.TrimSpace(sheetDesc) == "" {
		if stats != nil {
			stats.RecordDescribe(false)
		}
		return nil, fmt.Errorf("modality: contact sheet describe returned empty")
	}
	if stats != nil {
		stats.RecordDescribe(true)
	}

	timestamps := make([]string, len(extraction.Frames))
	for i, f := range extraction.Frames {
		timestamps[i] = formatOffset(f.Offset)
	}
	parts = append(parts, sheetDesc)
	parts = append(parts, "sampled frames: "+strings.Join(timestamps, ", "))

	var transcript string
	if extraction.HasAudio {
		if t == nil {
			return nil, fmt.Errorf("modality: video has audio but no transcriber wired")
		}
		transcript, err = t.TranscribeFile(ctx, model, extraction.AudioPath)
		if err != nil {
			if stats != nil {
				stats.RecordSTT(false)
			}
			return nil, fmt.Errorf("modality: video audio transcription failed: %w", err)
		}
		if strings.TrimSpace(transcript) == "" {
			if stats != nil {
				stats.RecordSTT(false)
			}
			return nil, fmt.Errorf("modality: video audio transcription returned empty")
		}
		if stats != nil {
			stats.RecordSTT(true)
		}
		parts = append(parts, fmt.Sprintf("[Audio transcript: %s]", transcript))
	} else {
		parts = append(parts, "no audio track")
	}

	text := "[Video description: " + strings.Join(parts, "; ") + "]"
	return &VideoDescription{
		Text:       text,
		HasAudio:   extraction.HasAudio,
		Transcript: transcript,
	}, nil
}
