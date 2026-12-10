# Video bridge: frame extraction, contact sheet, drilldown, STT (decision)

Date: 2026-12-10. Lane G27, area B3-24 / A8.3. C-O-D-V-I-A-N.

## What changed

`POST /v1/modality/video/extract` (`internal/server/video.go`) now extracts real
frames instead of reporting a duration-only timeline. `internal/modality/video.go`
implements the full video bridge:

1. **Frame extraction** — `ffprobe` probes the duration; `ffmpeg` extracts N
   evenly spaced frames (default 8, configurable 1-32) as real JPEG images.
   When ffmpeg/ffprobe are not installed on the host, `Extract` refuses with a
   named error (`ErrFFmpegMissing` / `ErrFFprobeMissing`); no frames are ever
   faked and there is no silent describe fallback.
2. **Contact sheet** — the frames are composed into one grid image (SVG) with
   per-frame timestamps, cached by video hash (`ContactSheetCache`) so the same
   clip is never re-sheeted, and sent to a vision-capable model for description
   (`SheetDescriber`).
3. **Frame-carrying drilldown handles** — `Store.CreateBridgeHandle` registers a
   TTL'd handle referencing the contact sheet plus the frame indices/timestamps;
   `GetBridgeHandle` returns them so a drilldown re-sends the exact frame(s).
   Legacy frameless handles (`CreateHandle`/`GetHandle`) still resolve offset
   metadata.
4. **STT** — when the clip carries an audio track (probed via ffprobe), the track
   is extracted to wav and transcribed through the audio transcribe path
   (`DescribePrompt(Audio)`, dedicated endpoint transport via `AudioTranscriber`);
   the transcript is attached to the video description. No audio track ->
   `has_audio: false`, and no transcript is ever invented.
5. **Promotion allowlist** — `BridgePolicy.VideoAllowlist` lists the
   models/endpoints (bare ids or `provider/model`) promoted to receive raw video
   natively. A confirmed video-incapable target whose pool is not allowlisted is
   decided `Describe` through the frame-extraction bridge. The allowlist defaults
   empty: everything is bridged through frames, nothing plays raw.

`Bridge` (`internal/modality/modality.go`) wires the video branch into the
modality reroute path: native raw video only to an allowlisted, confirmed
video-capable pool model (`Reroute`), otherwise the frame-extraction bridge
(`Describe`); fail-closed when no confirmed-capable model exists.

## Per-video stats

`modality.Stats` records per-video bridge outcomes:
`VideosExtracted`, `VideosBridged`, `VideosNative`, `STTAttempted`,
`STSucceeded`, `STFailed`.

## Honest failure modes

- Missing ffmpeg/ffprobe: named error, 503 from the extract route, no fake
  frames.
- Extraction/probe failure: 502 naming the failure.
- Byte and frame caps enforced per principal before and after extraction
  (`Store.AllowExtraction` / `RecordExtraction`), 402 when exceeded.
- A describer/transcriber error fails closed: no partial or raw media leaks to
  a confirmed-incapable model.

## Supersedes

docs/decisions/a8-4-video-extract-duration-only.md (duration-only, no pixels).
