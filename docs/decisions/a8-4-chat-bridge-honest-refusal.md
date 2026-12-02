# Chat-path audio/video bridging refuses honestly (recorded decision)

Date: 2026-12-02. Area A8.3.

## The wire can't carry audio/video payloads

`wire.ContentPart` (`internal/wire/anthropic.go:51-72`) carries a data payload
only for `image_url` parts (`ImageURL.URL`). `input_audio` and
`video_url`/`video` parts decode with their `Type` but **no media bytes**. A
"transcribe" or "describe" of such a part through the chat path would send a
capable model an instruction with no media — the reply would be invented text,
not a real transcript or description.

## The honest gate (implemented)

`Engine.maybeBridgeModality` (`internal/router/autodispatch.go`) now REFUSES
any Describe/Transcribe decision when the request requires Audio or Video,
with a clear error directing the caller to the dedicated endpoints. Pinned by
`TestEngineChatAudioVideoRefuseHonestly` (removal-proven). This replaces the
previous behaviour where a video describe silently passed the raw media
through to the confirmed-incapable target while claiming `"describe"` with
`parts=0` (the A8.3 miswire).

- **Real audio transcription** is served by `POST /v1/audio/transcriptions`
  (`internal/server/audio.go:114-121,477`), which forwards the raw multipart
  upload through `provider.AudioPoster` to a confirmed audio-capable model.
- **Real video extraction** is served by `POST /v1/modality/video/extract`
  (duration probe + timeline, see `a8-4-video-extract-duration-only`).

Vision describe **genuinely executes on the chat path** because an image part
carries a real URL the capable model fetches — pinned by
`TestEngineChatDescribeVision` (removal-proven).
