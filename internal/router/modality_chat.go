// Package router
//
// Chat-path modality bridging (lane G29): audio and video parts are
// transcribed in-pipeline through the same engine as POST
// /v1/audio/transcriptions (Engine.AudioPassthrough) and replaced with
// transcript text before the request is routed; video parts additionally
// keep the frame description from the G27 video bridge alongside the
// transcript. wire.ContentPart keeps its existing shape — media payloads
// ride the router-internal Message.MediaPayload carrier populated at
// decode (internal/provider).
package router

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"os"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/modality"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// videoFrameInterval is how often the G27 video bridge samples frames of
// a chat-path video part for its frame description.
const videoFrameInterval = 5 * time.Second

// transcribeMedia is the chat-path in-pipeline transcribe step:
// audio/video parts are transcribed through the same engine as POST
// /v1/audio/transcriptions and replaced with transcript text before the
// request is routed; video parts additionally keep the frame description
// from the G27 video bridge alongside the transcript.
//
// The server enforces the chat request's budget before Chat runs, so the
// existing request budget is enforced before any transcription. The
// transcription is booked under the same gateway key as the chat request
// (CallerID) and recorded as a real attempt through AudioPassthrough's
// singleAttempt path — noteSuccess writes the ledger row, so it is never
// silently free.
func (e *Engine) transcribeMedia(ctx context.Context, model modality.Candidate, mod modality.Modality, msgs []provider.Message, callerID string) ([]provider.Message, int, error) {
	payloads := map[[2]int]provider.MediaPayloadEntry{}
	for i, m := range msgs {
		for _, pl := range m.MediaPayload {
			payloads[[2]int{i, pl.PartIdx}] = pl
		}
	}
	// Fail closed: a media-to-text transform is only genuine when the
	// media bytes are present. A part without a payload cannot be
	// transcribed — refuse with the same guidance as before the bridge
	// could carry media.
	for i := range msgs {
		for j := range msgs[i].Parts {
			if !modality.IsMediaPart(msgs[i].Parts[j], mod) {
				continue
			}
			if _, ok := payloads[[2]int{i, j}]; !ok {
				return msgs, 0, fmt.Errorf("router: %s requires a media payload the chat wire does not carry; use the dedicated audio/video endpoint", mod)
			}
		}
	}
	return modality.TranscribeMedia(ctx, e.cfg.ModalityStats, mod, msgs, payloads,
		func(ctx context.Context, part provider.ContentPart, payload provider.MediaPayloadEntry) (string, error) {
			return e.transcribePart(ctx, model, callerID, part, payload)
		},
		func(ctx context.Context, part provider.ContentPart, payload provider.MediaPayloadEntry) (string, error) {
			return e.describeVideoFrames(ctx, model, part, payload)
		})
}

// transcribePart transcribes one media part's payload through the same
// engine as POST /v1/audio/transcriptions: the raw audio bytes are
// uploaded as a multipart/form-data file, exactly as the dedicated
// endpoint forwards them, and the JSON {"text": ...} reply is the
// transcript.
func (e *Engine) transcribePart(ctx context.Context, model modality.Candidate, callerID string, part provider.ContentPart, payload provider.MediaPayloadEntry) (string, error) {
	data, err := base64.StdEncoding.DecodeString(payload.Data)
	if err != nil {
		return "", fmt.Errorf("router: input_audio payload is not valid base64: %w", err)
	}
	body, contentType := transcriptionMultipartBody(model.ModelID, data, payload.Format)
	resp, err := e.AudioPassthrough(ctx, AudioRequest{
		Operation:   AudioTranscriptions,
		Model:       model.ModelID,
		Body:        body,
		ContentType: contentType,
		CallerID:    callerID,
	})
	if err != nil {
		return "", err
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return "", fmt.Errorf("router: transcribe response is not a JSON text object: %w", err)
	}
	return strings.TrimSpace(out.Text), nil
}

// transcriptionMultipartBody builds one multipart/form-data upload body
// for POST /v1/audio/transcriptions: a `model` field plus the audio
// `file`. The bytes are forwarded verbatim — never decoded and rebuilt.
func transcriptionMultipartBody(model string, data []byte, format string) ([]byte, string) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("model", model)
	ext := format
	if ext == "" {
		ext = "bin"
	}
	fw, _ := w.CreateFormFile("file", "audio."+ext)
	_, _ = fw.Write(data)
	_ = w.Close()
	return buf.Bytes(), w.FormDataContentType()
}

// describeVideoFrames returns one video part's frame description from the
// G27 video bridge: the video is extracted (frames via the wired
// extractor) and the extracted frames are described by the capable model.
// The extractor source is the part's payload URL; when the client sent the
// video inline as base64 data, it is decoded to a temp file first. When
// the bridge is not wired there are no frames and no description.
func (e *Engine) describeVideoFrames(ctx context.Context, model modality.Candidate, part provider.ContentPart, payload provider.MediaPayloadEntry) (string, error) {
	if e.cfg.VideoExtractor == nil {
		return "", nil
	}
	src := payload.URL
	if payload.Data != "" {
		data, err := base64.StdEncoding.DecodeString(payload.Data)
		if err != nil {
			return "", fmt.Errorf("router: video payload is not valid base64: %w", err)
		}
		f, err := os.CreateTemp("", "codvian-video-*")
		if err != nil {
			return "", err
		}
		defer os.Remove(f.Name())
		if _, err := f.Write(data); err != nil {
			f.Close()
			return "", err
		}
		f.Close()
		src = f.Name()
	}
	tl, err := e.cfg.VideoExtractor.Extract(ctx, src, modality.ExtractOpts{Interval: videoFrameInterval})
	if err != nil {
		return "", err
	}
	if len(tl.Frames) == 0 {
		return "", nil
	}
	desc, err := e.Describer().Describe(ctx, model, modality.BuildDescribeRequest(model.ModelID, []provider.ContentPart{part}, modality.Video))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(desc), nil
}
