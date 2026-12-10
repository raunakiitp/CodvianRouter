# Video extract stays duration-only (recorded decision)

> **SUPERSEDED** by `g27-video-bridge` (docs/decisions/g27-video-bridge.md): the
> video bridge now extracts real, evenly spaced frames (ffmpeg), composes a
> contact sheet with per-frame timestamps, transcribes the audio track when one
> exists (STT), serves frame-carrying drilldown handles, and routes raw video
> only through the promotion allowlist (default empty: everything bridged). This
> note remains as the record of the earlier duration-only decision.

Date: 2026-12-02. Area A8.3.

## What exists

`POST /v1/modality/video/extract` (`internal/server/video.go:34`) stages an
uploaded video, probes its duration with `ffprobe`
(`internal/modality/video.go:83-105`, `FFmpegExtractor.Extract`), and returns:

- a `timeline` of frame **offsets** sampled at the requested interval
  (`TimelineFrom` — pure arithmetic on the duration, one `Frame{Index, Offset}`
  every interval, no image data),
- a `contact_sheet` **layout** (pure grid arithmetic, `ContactSheetLayout` —
  no pixels),
- a TTL'd `drilldown` handle into a per-principal store.

## The honest decision

Extraction is **duration-only**: it reports where frames *would* be and how a
contact sheet would be laid out, but it extracts **no frame image data and no
pixels**. Shelling out to ffmpeg to render real JPEG/PNG frames is not built in
this area. The route description (`internal/server/guard.go`) and the package
docs have been corrected to say exactly this: "Probes an uploaded video's
duration ... Duration-only: no pixels are extracted." No code path claims a
real frame image is produced. When `ffmpeg` is not installed, `Extract` refuses
with `ErrFFmpegMissing` (503) — it never fakes frames.

## Why not real frame extraction

Real frame rendering would need to (a) produce and cache actual image files,
(b) stream them back on the drilldown route, and (c) add an image-size byte
cap to the store — a substantial new surface. The standalone video bridge is
not on the primary chat path (the chat path refuses audio/video bridging
honestly, see `a8-4-chat-bridge-honest-refusal`); extraction is an operator
tool. Building a pixel pipeline here would be scope creep against the A7+A8
completion run. Recorded honestly, not hidden.
