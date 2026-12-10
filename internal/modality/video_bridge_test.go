package modality

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// ---------------------------------------------------------------------------
// TestVideoBridgeFrameExtraction

func TestVideoBridgeExtractOptsFrameCount(t *testing.T) {
	cases := []struct {
		opts ExtractOpts
		want int
	}{
		{ExtractOpts{}, defaultFrameCount},
		{ExtractOpts{Frames: 0}, defaultFrameCount},
		{ExtractOpts{Frames: -5}, defaultFrameCount},
		{ExtractOpts{Frames: 33}, defaultFrameCount},
		{ExtractOpts{Frames: 1}, 1},
		{ExtractOpts{Frames: 3}, 3},
		{ExtractOpts{Frames: 32}, 32},
	}
	for _, c := range cases {
		if got := c.opts.frameCount(); got != c.want {
			t.Fatalf("ExtractOpts{Frames: %d}.frameCount() = %d, want %d", c.opts.Frames, got, c.want)
		}
	}
}

func TestVideoBridgeFrameExtraction(t *testing.T) {
	// ffmpeg/ffprobe may not be installed on every host: the extractor
	// refuses with a named error in that case, and exercises the real
	// pixel pipeline here when they are.
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		_, err := FFmpegExtractor{}.Extract(context.Background(), "no-such-file.mp4", ExtractOpts{})
		if !errors.Is(err, ErrFFmpegMissing) {
			t.Fatalf("missing ffmpeg must return ErrFFmpegMissing, got %v", err)
		}
		t.Skip("ffmpeg not installed: skipping real frame extraction")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed: skipping real frame extraction")
	}

	dir := t.TempDir()
	withAudio := filepath.Join(dir, "with-audio.mp4")
	// Generate a 4s clip with an audio track so the extraction exercises
	// frames, contact sheet and the no-audio/has_audio branches.
	if out, err := exec.Command("ffmpeg", "-y", "-f", "lavfi", "-i",
		"testsrc=duration=4:size=160x90:rate=30", "-f", "lavfi", "-i",
		"sine=frequency=440:duration=4", "-c:v", "libx264", "-preset", "veryfast",
		"-pix_fmt", "yuv420p", "-c:a", "pcm_s16le", "-shortest", withAudio).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg setup failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	withoutAudio := filepath.Join(dir, "no-audio.mp4")
	if out, err := exec.Command("ffmpeg", "-y", "-f", "lavfi", "-i",
		"testsrc=duration=4:size=160x90:rate=30", "-c:v", "libx264", "-preset", "veryfast",
		"-pix_fmt", "yuv420p", "-an", withoutAudio).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg setup failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}

	extract := func(src string, opts ExtractOpts) *Extraction {
		t.Helper()
		ex, err := FFmpegExtractor{}.Extract(context.Background(), src, opts)
		if err != nil {
			t.Fatalf("Extract(%q, %+v) failed: %v", src, opts, err)
		}
		return ex
	}

	// Default frame count is 8, evenly spaced over [0, duration).
	ex := extract(withAudio, ExtractOpts{})
	if ex.Duration < 3*time.Second || ex.Duration > 5*time.Second {
		t.Fatalf("duration = %v, want ~4s", ex.Duration)
	}
	if len(ex.Frames) != defaultFrameCount {
		t.Fatalf("frames = %d, want %d", len(ex.Frames), defaultFrameCount)
	}
	wantOffset := ex.Duration / time.Duration(defaultFrameCount)
	for i, f := range ex.Frames {
		want := wantOffset * time.Duration(i)
		if f.Offset != want {
			t.Fatalf("frame %d offset = %v, want %v", i, f.Offset, want)
		}
		if f.Path == "" {
			t.Fatalf("frame %d has no path", i)
		}
		if info, err := os.Stat(f.Path); err != nil || info.Size() == 0 {
			t.Fatalf("frame %d image missing or empty: %v", i, err)
		}
	}
	if ex.VideoHash == "" {
		t.Fatal("video hash is empty")
	}
	if ex.Sheet == nil || len(ex.Sheet) == 0 {
		t.Fatal("contact sheet is empty")
	}
	if !strings.HasPrefix(string(ex.Sheet), "<svg") {
		t.Fatalf("contact sheet is not SVG: %q", string(ex.Sheet)[:80])
	}
	if info, err := os.Stat(ex.SheetPath); err != nil || info.Size() == 0 {
		t.Fatalf("contact sheet file missing or empty: %v", err)
	}
	if !ex.HasAudio {
		t.Fatal("expected the clip to carry an audio track")
	}
	if ex.AudioPath == "" {
		t.Fatal("expected an extracted audio track path")
	}
	if info, err := os.Stat(ex.AudioPath); err != nil || info.Size() == 0 {
		t.Fatalf("audio track missing or empty: %v", err)
	}

	// Configurable count: 4 frames, evenly spaced.
	ex4 := extract(withAudio, ExtractOpts{Frames: 4})
	if len(ex4.Frames) != 4 {
		t.Fatalf("frames = %d, want 4", len(ex4.Frames))
	}
	if ex4.Frames[3].Offset != ex.Duration*3/4 {
		t.Fatalf("last offset = %v, want 3/4 duration", ex4.Frames[3].Offset)
	}

	// Out-of-range counts fall back to the default; they never silently
	// describe instead of extracting.
	exBad := extract(withAudio, ExtractOpts{Frames: 100})
	if len(exBad.Frames) != defaultFrameCount {
		t.Fatalf("out-of-range frames = %d, want %d", len(exBad.Frames), defaultFrameCount)
	}

	// No-audio clip: has_audio false, no track, nothing invented.
	exNA := extract(withoutAudio, ExtractOpts{})
	if exNA.HasAudio {
		t.Fatal("expected has_audio false for the silent clip")
	}
	if exNA.AudioPath != "" {
		t.Fatalf("audio path = %q, want empty", exNA.AudioPath)
	}
	if len(exNA.Frames) != defaultFrameCount {
		t.Fatalf("silent clip frames = %d, want %d", len(exNA.Frames), defaultFrameCount)
	}
}

// ---------------------------------------------------------------------------
// TestVideoBridgeContactSheet

func TestVideoBridgeContactSheet(t *testing.T) {
	frames := []ExtractedFrame{
		{Index: 0, Offset: 0, Path: filepath.Join("frames", "frame_000.jpg")},
		{Index: 1, Offset: time.Second, Path: filepath.Join("frames", "frame_001.jpg")},
		{Index: 2, Offset: 2 * time.Second, Path: filepath.Join("frames", "frame_002.jpg")},
	}

	sheet, err := ComposeContactSheet(frames, 320, 180, 160, 90)
	if err != nil {
		t.Fatalf("ComposeContactSheet: %v", err)
	}
	text := string(sheet)
	if !strings.HasPrefix(text, "<svg") {
		t.Fatalf("sheet does not start with <svg: %q", text[:60])
	}
	if !strings.Contains(text, `width="320" height="180"`) {
		t.Fatalf("sheet size missing: %q", text[:120])
	}
	if !strings.Contains(text, `viewBox="0 0 320 180"`) {
		t.Fatalf("sheet viewBox missing: %q", text[:120])
	}
	if strings.Count(text, `<image`) != len(frames) {
		t.Fatalf("sheet image count = %d, want %d", strings.Count(text, `<image`), len(frames))
	}
	if strings.Count(text, `<text`) != len(frames) {
		t.Fatalf("sheet timestamp count = %d, want %d", strings.Count(text, `<text`), len(frames))
	}
	if !strings.Contains(text, `href="frame_000.jpg"`) || !strings.Contains(text, `href="frame_002.jpg"`) {
		t.Fatalf("sheet missing frame references: %q", text[:200])
	}
	if !strings.Contains(text, "0:00.000") || !strings.Contains(text, "0:02.000") {
		t.Fatalf("sheet missing frame timestamps: %q", text[:200])
	}

	// Layout guards.
	if _, err := ComposeContactSheet(nil, 320, 180, 160, 90); err == nil {
		t.Fatal("empty frame set must error")
	}
	if _, err := ComposeContactSheet(frames, 320, 180, 200, 100); err == nil {
		t.Fatal("cells larger than sheet must error")
	}
	if _, err := ComposeContactSheet(frames, 160, 90, 160, 90); err == nil {
		t.Fatal("three frames into one cell must error")
	}

	// Pure layout arithmetic matches the legacy layout helper.
	cs, err := ContactSheetLayout(len(frames), 320, 180, 160, 90)
	if err != nil || cs.Cols != 2 || cs.Rows != 2 || len(cs.Cells) != 3 {
		t.Fatalf("ContactSheetLayout = %+v, err %v", cs, err)
	}

	// Contact sheet cache keyed by video hash.
	var cache ContactSheetCache
	if _, ok := cache.Get("hash-a"); ok {
		t.Fatal("cache miss must not be ok")
	}
	cache.Put("hash-a", sheet)
	if sheet2, ok := cache.Get("hash-a"); !ok || string(sheet2) != text {
		t.Fatal("cache must return the sheet stored under the same video hash")
	}
	if _, ok := cache.Get("hash-b"); ok {
		t.Fatal("different video hash must be a cache miss")
	}
}

// ---------------------------------------------------------------------------
// TestVideoBridgeDrilldownHandles

func TestVideoBridgeDrilldownHandles(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	store := NewStore(func() time.Time { return now })
	tl := &Timeline{Start: 0, End: 4 * time.Second, Interval: 500 * time.Millisecond,
		Frames: []Frame{{Index: 0, Offset: 0}, {Index: 1, Offset: time.Second}}}
	sheet := []byte("<svg>contact sheet</svg>")

	id, expires := store.CreateBridgeHandle("principal-1", "clip.mp4", tl, sheet, []int{0, 1}, time.Minute)
	if id != "vh-1" {
		t.Fatalf("handle id = %q, want vh-1", id)
	}
	if !expires.Equal(now.Add(time.Minute)) {
		t.Fatalf("expires = %v, want %v", expires, now.Add(time.Minute))
	}

	video, gotTL, gotSheet, gotFrames, ok := store.GetBridgeHandle(id)
	if !ok {
		t.Fatal("GetBridgeHandle = ok false, want true")
	}
	if video != "clip.mp4" {
		t.Fatalf("video = %q, want clip.mp4", video)
	}
	if gotTL != tl {
		t.Fatal("timeline mismatch")
	}
	if string(gotSheet) != string(sheet) {
		t.Fatal("contact sheet mismatch")
	}
	if len(gotFrames) != 2 || gotFrames[0] != 0 || gotFrames[1] != 1 {
		t.Fatalf("frames = %v, want [0 1]", gotFrames)
	}

	// Legacy frameless handles still resolve (offset metadata only).
	legacyID, _ := store.CreateHandle("principal-1", "legacy.mp4", tl, time.Minute)
	if _, tl2, ok := store.GetHandle(legacyID); !ok || tl2 != tl {
		t.Fatal("legacy GetHandle must still resolve")
	}

	// Unknown handle misses.
	if _, _, _, _, ok := store.GetBridgeHandle("vh-no-such"); ok {
		t.Fatal("unknown handle must miss")
	}

	// Expired handle misses: mint with one clock, advance the clock,
	// the same handle must now miss.
	fakeNow := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	expiring := NewStore(func() time.Time { return fakeNow })
	expiredID, _ := expiring.CreateBridgeHandle("p", "v.mp4", tl, nil, nil, time.Minute)
	fakeNow = fakeNow.Add(2 * time.Minute)
	if _, _, _, _, ok := expiring.GetBridgeHandle(expiredID); ok {
		t.Fatal("expired handle must miss")
	}

	// Nil frame indices are stored as an empty slice, never nil-leaked.
	nilID, _ := store.CreateBridgeHandle("p", "v.mp4", tl, sheet, nil, time.Minute)
	if _, _, _, frames, ok := store.GetBridgeHandle(nilID); !ok || frames == nil {
		t.Fatalf("nil indices must normalize to empty: frames=%v ok=%v", frames, ok)
	}
}

// ---------------------------------------------------------------------------
// TestVideoBridgeSTT

type fakeSheetDescriber struct {
	calls int
	text  string
	err   error
}

func (f *fakeSheetDescriber) DescribeSheet(ctx context.Context, model Candidate, sheet []byte) (string, error) {
	f.calls++
	return f.text, f.err
}

type fakeAudioTranscriber struct {
	calls int
	path  string
	text  string
	err   error
}

func (f *fakeAudioTranscriber) TranscribeFile(ctx context.Context, model Candidate, path string) (string, error) {
	f.calls++
	f.path = path
	return f.text, f.err
}

func TestVideoBridgeSTT(t *testing.T) {
	ctx := context.Background()
	model := Candidate{ProviderID: "p", ModelID: "vis", Model: provider.Model{ID: "vis", Vision: true, VisionKnown: true}}
	frames := []ExtractedFrame{{Index: 0, Offset: 0, Path: "f0.jpg"}, {Index: 1, Offset: time.Second, Path: "f1.jpg"}}

	// Clip with an audio track: sheet described, audio transcribed, transcript
	// attached to the video description.
	extraction := &Extraction{
		Frames:    frames,
		Sheet:     []byte("<svg>sheet</svg>"),
		HasAudio:  true,
		AudioPath: "clip-audio.wav",
	}
	d := &fakeSheetDescriber{text: "a sunset over the hills"}
	tr := &fakeAudioTranscriber{text: "hello world"}
	stats := &Stats{}

	vd, err := DescribeVideo(ctx, d, tr, stats, model, extraction)
	if err != nil {
		t.Fatalf("DescribeVideo: %v", err)
	}
	if d.calls != 1 {
		t.Fatalf("sheet describer calls = %d, want 1", d.calls)
	}
	if tr.calls != 1 || tr.path != "clip-audio.wav" {
		t.Fatalf("transcriber calls = %d path = %q, want 1 clip-audio.wav", tr.calls, tr.path)
	}
	for _, want := range []string{"[Video description:", "a sunset over the hills", "sampled frames: 0:00.000, 0:01.000", "[Audio transcript: hello world]"} {
		if !strings.Contains(vd.Text, want) {
			t.Fatalf("video text %q missing %q", vd.Text, want)
		}
	}
	if !vd.HasAudio {
		t.Fatal("HasAudio = false, want true")
	}
	if vd.Transcript != "hello world" {
		t.Fatalf("transcript = %q, want hello world", vd.Transcript)
	}
	snap := stats.Snapshot()
	if snap.DescribesSucceeded != 1 || snap.STTAttempted != 1 || snap.STSucceeded != 1 {
		t.Fatalf("stats = %+v", snap)
	}

	// No audio track: has_audio false, the transcriber is never called,
	// and no transcript is invented.
	tr.calls = 0
	silent := &Extraction{Frames: frames, Sheet: []byte("<svg>sheet</svg>"), HasAudio: false}
	vd, err = DescribeVideo(ctx, d, tr, stats, model, silent)
	if err != nil {
		t.Fatalf("DescribeVideo silent: %v", err)
	}
	if tr.calls != 0 {
		t.Fatalf("transcriber calls = %d, want 0 for a clip without audio", tr.calls)
	}
	if vd.HasAudio {
		t.Fatal("HasAudio = true, want false")
	}
	if vd.Transcript != "" {
		t.Fatalf("transcript = %q, want empty", vd.Transcript)
	}
	if strings.Contains(vd.Text, "[Audio transcript:") {
		t.Fatal("transcript invented for a clip without an audio track")
	}
	if !strings.Contains(vd.Text, "no audio track") {
		t.Fatalf("video text %q missing no-audio marker", vd.Text)
	}

	// Nil describer is an error.
	if _, err := DescribeVideo(ctx, nil, tr, stats, model, extraction); err == nil {
		t.Fatal("nil sheet describer must error")
	}
}

// ---------------------------------------------------------------------------
// TestVideoBridgePromotionAllowlist

func TestVideoBridgePromotionAllowlist(t *testing.T) {
	target := provider.Model{ID: "text-only", Video: false, VideoKnown: true}
	pool := []Candidate{
		{ProviderID: "p", ModelID: "vid-native", Model: provider.Model{ID: "vid-native", Video: true, VideoKnown: true}},
	}
	notVideo := []Candidate{
		{ProviderID: "p", ModelID: "claims-vis", Model: provider.Model{ID: "claims-vis", Video: true}},
	}

	// Empty allowlist (default): everything is bridged through frames,
	// never played raw.
	d, alt, reasons := Bridge(target, []Modality{Video}, pool, BridgePolicy{Video: true})
	if d != Describe || alt.ModelID != "vid-native" {
		t.Fatalf("Bridge = %v %q, want Describe vid-native", d, alt.ModelID)
	}
	joined := strings.Join(reasons, ";")
	if !strings.Contains(joined, "frame-extraction bridge") {
		t.Fatalf("reasons = %q, want frame-extraction bridge", joined)
	}

	// Promoted model: raw video natively (reroute).
	d, alt, reasons = Bridge(target, []Modality{Video}, pool, BridgePolicy{
		Video:          true,
		VideoAllowlist: []string{"vid-native"},
	})
	if d != Reroute || alt.ModelID != "vid-native" {
		t.Fatalf("Bridge allowlisted = %v %q, want Reroute vid-native", d, alt.ModelID)
	}
	joined = strings.Join(reasons, ";")
	if !strings.Contains(joined, "promotion allowlist") {
		t.Fatalf("reasons = %q, want promotion allowlist", joined)
	}

	// Allowlist entry as "provider/model".
	d, alt, _ = Bridge(target, []Modality{Video}, pool, BridgePolicy{
		Video:          true,
		VideoAllowlist: []string{"p/vid-native"},
	})
	if d != Reroute || alt.ModelID != "vid-native" {
		t.Fatalf("Bridge provider/model allowlist = %v %q, want Reroute vid-native", d, alt.ModelID)
	}

	// Listed model absent from the pool: nothing plays raw, bridge anyway.
	d, _, _ = Bridge(target, []Modality{Video}, pool, BridgePolicy{
		Video:          true,
		VideoAllowlist: []string{"ghost"},
	})
	if d != Describe {
		t.Fatalf("Bridge ghost allowlist = %v, want Describe", d)
	}

	// Listed model not confirmed video-capable and nothing else in the
	// pool can describe the sheet: fail closed, unbridged (no raw video,
	// no bridge).
	d, _, _ = Bridge(target, []Modality{Video}, notVideo, BridgePolicy{
		Video:          true,
		VideoAllowlist: []string{"claims-vis"},
	})
	if d != Unbridged {
		t.Fatalf("Bridge unproven allowlist = %v, want Unbridged", d)
	}

	// Listed but unproven model is skipped for native raw video; a
	// confirmed video-capable pool model still gets the frame-extraction
	// bridge (Describe).
	mixed := []Candidate{
		{ProviderID: "p", ModelID: "claims-vis", Model: provider.Model{ID: "claims-vis", Video: true}},
		{ProviderID: "p", ModelID: "vid-bridge", Model: provider.Model{ID: "vid-bridge", Video: true, VideoKnown: true}},
	}
	d, alt, _ = Bridge(target, []Modality{Video}, mixed, BridgePolicy{
		Video:          true,
		VideoAllowlist: []string{"claims-vis"},
	})
	if d != Describe || alt.ModelID != "vid-bridge" {
		t.Fatalf("Bridge mixed pool = %v %q, want Describe vid-bridge", d, alt.ModelID)
	}

	// Target itself confirmed video-capable: Direct, raw video natively.
	d, _, _ = Bridge(provider.Model{ID: "vid-cap", Video: true, VideoKnown: true},
		[]Modality{Video}, pool, BridgePolicy{Video: true})
	if d != Direct {
		t.Fatalf("Bridge capable target = %v, want Direct", d)
	}

	// Video bridging disabled: legacy reroute behaviour is untouched.
	d, alt, _ = Bridge(target, []Modality{Video}, pool, BridgePolicy{})
	if d != Reroute || alt.ModelID != "vid-native" {
		t.Fatalf("Bridge disabled = %v %q, want Reroute vid-native", d, alt.ModelID)
	}

	// Per-video bridge stats.
	stats := &Stats{}
	stats.RecordVideosExtracted(8)
	stats.RecordVideoBridge(false) // frame-extraction bridge
	stats.RecordVideoBridge(true)  // native via allowlist
	snap := stats.Snapshot()
	if snap.VideosExtracted != 8 || snap.VideosBridged != 1 || snap.VideosNative != 1 {
		t.Fatalf("video stats = %+v", snap)
	}

	// Partially bridgeable (video + audio, only video resolvable) stays
	// unbridged: no raw video leak.
	d, _, reasons = Bridge(provider.Model{ID: "t", Video: false, VideoKnown: true, Audio: false, AudioKnown: true},
		[]Modality{Video, Audio}, pool, BridgePolicy{Video: true, Transcribe: true})
	if d != Unbridged {
		t.Fatalf("Bridge partial = %v, want Unbridged; reasons %v", d, reasons)
	}
}
