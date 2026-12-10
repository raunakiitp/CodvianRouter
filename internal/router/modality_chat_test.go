package router

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/modality"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// sttFake is a fake provider.Client that also implements AudioPoster for
// the transcription engine (POST /v1/audio/transcriptions).
type sttFake struct {
	mu         sync.Mutex
	chatCalls_ int
	postCalls_ int
	content    string
	transcript string
	lastReq    provider.AudioRequest
	chatReqs   []provider.ChatRequest
}

func (f *sttFake) WireFormat() string { return provider.WireFormatOpenAI }

func (f *sttFake) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.chatCalls_++
	f.chatReqs = append(f.chatReqs, req)
	return &provider.ChatResponse{Content: f.content}, nil
}

func (f *sttFake) ChatStream(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.chatCalls_++
	return &provider.ChatResponse{Content: f.content}, nil
}

func (f *sttFake) ListModels(ctx context.Context) ([]string, error) { return nil, nil }

func (f *sttFake) TestKey(ctx context.Context) error { return nil }

func (f *sttFake) PostAudio(ctx context.Context, req provider.AudioRequest) (*provider.AudioResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.postCalls_++
	f.lastReq = req
	body := `{"text": "` + f.transcript + `"}`
	return &provider.AudioResponse{
		StatusCode:  200,
		ContentType: "application/json",
		Body:        []byte(body),
		Model:       req.Model,
	}, nil
}

func (f *sttFake) chatCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.chatCalls_
}

func (f *sttFake) postCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.postCalls_
}

func (f *sttFake) lastChatReq() (provider.ChatRequest, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.chatReqs) == 0 {
		return provider.ChatRequest{}, false
	}
	return f.chatReqs[len(f.chatReqs)-1], true
}

// fakeExtractor implements modality.Extractor for tests.
type fakeExtractor struct {
	mu       sync.Mutex
	timeline *modality.Timeline
	err      error
}

func (f *fakeExtractor) Extract(ctx context.Context, src string, opts modality.ExtractOpts) (*modality.Extraction, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	frames := make([]modality.ExtractedFrame, 0, len(f.timeline.Frames))
	for _, fr := range f.timeline.Frames {
		frames = append(frames, modality.ExtractedFrame{Index: fr.Index, Offset: fr.Offset})
	}
	return &modality.Extraction{Timeline: f.timeline, Frames: frames}, nil
}

// TestChatPathAudioTranscribedInPipeline proves that a chat request
// carrying an input_audio part with a base64 payload is transcribed
// in-pipeline through the same engine as POST /v1/audio/transcriptions
// and the part is replaced with "[Audio transcript: ...]" before the
// request reaches the text target. The transcribe is booked under the
// same gateway key as the chat request and recorded as a real attempt.
func TestChatPathAudioTranscribedInPipeline(t *testing.T) {
	hook, pool := testModalityHooks()
	text := okClient("served")
	stt := &sttFake{content: "ignored", transcript: "hello world"}
	cfg := testConfig()
	cfg.ModalityCapability = hook
	cfg.ModalityPool = pool
	cfg.BridgePolicy = &modality.BridgePolicy{Transcribe: true}
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: strings.TrimSuffix(model, "-model"), Model: model}}
	}
	eng := NewEngine(map[string]provider.Client{"text": text, "audio": stt}, nil, cfg)

	audioPart := provider.ContentPart{Type: "input_audio"}
	req := mediaReq("text-model", audioPart)
	req.Messages[0].MediaPayload = []provider.MediaPayloadEntry{
		{PartIdx: 0, Kind: "input_audio", Data: "UklGRiAAAABXQVZFZm10IBAAAAABAAEAQB8AAEAfAAABAAgAZGF0YQAAAA==", Format: "wav"},
	}
	req.CallerID = "key-1"

	resp, err := eng.Chat(context.Background(), req)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "served" {
		t.Fatalf("content = %q, want %q", resp.Content, "served")
	}
	if stt.postCalls() != 1 {
		t.Fatalf("stt postCalls = %d, want 1", stt.postCalls())
	}
	if stt.chatCalls() != 0 {
		t.Fatalf("text target chatCalls = %d, want 0 (must never dial the incapable head)", stt.chatCalls())
	}
	lastPost := stt.lastReq
	if lastPost.CallerID != "key-1" {
		t.Fatalf("transcribe CallerID = %q, want key-1 (same gateway key as chat)", lastPost.CallerID)
	}
	if lastPost.Model != "audio-model" {
		t.Fatalf("transcribe Model = %q, want audio-model", lastPost.Model)
	}
	// Verify the multipart body contains the audio file and model field.
	if !strings.Contains(string(lastPost.Body), "model") || !strings.Contains(string(lastPost.Body), "file") {
		t.Fatalf("transcribe body does not look like multipart with model+file: %s", string(lastPost.Body))
	}
	// The text target saw the replaced transcript part.
	got, ok := text.lastChatReq()
	if !ok {
		t.Fatalf("text target saw no request")
	}
	found := false
	for _, m := range got.Messages {
		for _, pp := range m.Parts {
			if strings.Contains(pp.Text, "[Audio transcript: hello world]") {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("text target messages do not contain the transcript; got %+v", got.Messages)
	}
	// The trace shows the chat attempt (the transcribe attempt is recorded
	// separately in the ledger via AudioPassthrough's singleAttempt).
	tr := eng.LastTrace()
	if tr == nil || len(tr.Attempts) != 1 {
		t.Fatalf("trace attempts = %v, want 1 (the text target)", tr.Attempts)
	}
	if tr.Attempts[0].Model != "text-model" {
		t.Fatalf("trace model = %q, want text-model", tr.Attempts[0].Model)
	}
}

// TestChatPathVideoTranscribedInPipeline proves that a chat request
// carrying a video part is transcribed (audio track) and the video's
// frame description from the G27 video bridge is kept alongside the
// transcript, before the request is routed.
func TestChatPathVideoTranscribedInPipeline(t *testing.T) {
	hook, pool := testModalityHooks()
	// Need a video-capable pool candidate that is also audio- and
	// vision-capable for the transcribe and frame description steps.
	poolWithVision := func() []modality.Candidate {
		var out []modality.Candidate
		for _, c := range pool() {
			if c.ModelID == "video-model" {
				c.Model.Audio = true
				c.Model.AudioKnown = true
				c.Model.Vision = true
				c.Model.VisionKnown = true
			}
			out = append(out, c)
		}
		return out
	}
	text := okClient("served")
	// sttFake implements both AudioPoster (for transcribe) and Chat
	// (for frame description via the describer).
	stt := &sttFake{content: "a cat walking on a roof", transcript: "the audio track"}
	cfg := testConfig()
	cfg.ModalityCapability = hook
	cfg.ModalityPool = poolWithVision
	cfg.BridgePolicy = &modality.BridgePolicy{Transcribe: true, Video: true}
	cfg.VideoExtractor = &fakeExtractor{timeline: &modality.Timeline{Frames: []modality.Frame{{Index: 0, Offset: 0}}}}
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: strings.TrimSuffix(model, "-model"), Model: model}}
	}
	// The video-model is both audio-capable (for transcribe) and
	// vision-capable (for frame description). The same fake client
	// implements both AudioPoster and Chat.
	eng := NewEngine(map[string]provider.Client{"text": text, "video": stt}, nil, cfg)

	videoPart := provider.ContentPart{Type: "video_url"}
	req := mediaReq("text-model", videoPart)
	req.Messages[0].MediaPayload = []provider.MediaPayloadEntry{
		{PartIdx: 0, Kind: "video_url", Data: "", URL: "video.mp4"},
	}
	req.CallerID = "key-1"

	resp, err := eng.Chat(context.Background(), req)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "served" {
		t.Fatalf("content = %q, want %q", resp.Content, "served")
	}
	if stt.postCalls() != 1 {
		t.Fatalf("stt postCalls = %d, want 1", stt.postCalls())
	}
	if stt.chatCalls() != 1 {
		t.Fatalf("vid chatCalls = %d, want 1 (frame description via describer)", stt.chatCalls())
	}
	// The text target saw the replaced transcript + frame description.
	got, ok := text.lastChatReq()
	if !ok {
		t.Fatalf("text target saw no request")
	}
	foundTranscript := false
	foundFrameDesc := false
	for _, m := range got.Messages {
		for _, pp := range m.Parts {
			if strings.Contains(pp.Text, "[Audio transcript: the audio track]") {
				foundTranscript = true
			}
			if strings.Contains(pp.Text, "[Video description: a cat walking on a roof]") {
				foundFrameDesc = true
			}
		}
	}
	if !foundTranscript {
		t.Fatalf("text target messages missing audio transcript; got %+v", got.Messages)
	}
	if !foundFrameDesc {
		t.Fatalf("text target messages missing video frame description; got %+v", got.Messages)
	}
	tr := eng.LastTrace()
	if tr == nil || len(tr.Attempts) != 1 {
		t.Fatalf("trace attempts = %v, want 1 (the text target)", tr.Attempts)
	}
}

// TestChatPathNoAudioUnchanged proves that a text-only chat request
// is not affected by the transcribe bridge — it proceeds unchanged.
func TestChatPathNoAudioUnchanged(t *testing.T) {
	hook, pool := testModalityHooks()
	text := okClient("served")
	cfg := testConfig()
	cfg.ModalityCapability = hook
	cfg.ModalityPool = pool
	cfg.BridgePolicy = &modality.BridgePolicy{Transcribe: true}
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: strings.TrimSuffix(model, "-model"), Model: model}}
	}
	eng := NewEngine(map[string]provider.Client{"text": text}, nil, cfg)

	req := provider.ChatRequest{
		Model: "text-model",
		Messages: []provider.Message{
			{Role: RoleUser, Parts: []provider.ContentPart{{Type: "text", Text: "hello"}}},
		},
	}
	resp, err := eng.Chat(context.Background(), req)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "served" {
		t.Fatalf("content = %q, want %q", resp.Content, "served")
	}
	if text.chatCalls() != 1 {
		t.Fatalf("text client calls = %d, want 1", text.chatCalls())
	}
}

// TestChatPathTranscribe is the lane-acceptance test: a chat request
// carrying an input_audio part is transcribed in-pipeline through the
// same engine as POST /v1/audio/transcriptions, the part is replaced
// with "[Audio transcript: ...]" before reaching the text target, the
// transcribe is booked under the same gateway key as the chat request,
// and the incapable audio head is never dialed for chat.
func TestChatPathTranscribe(t *testing.T) {
	hook, pool := testModalityHooks()
	text := okClient("served")
	stt := &sttFake{content: "ignored", transcript: "hello world"}
	cfg := testConfig()
	cfg.ModalityCapability = hook
	cfg.ModalityPool = pool
	cfg.BridgePolicy = &modality.BridgePolicy{Transcribe: true}
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: strings.TrimSuffix(model, "-model"), Model: model}}
	}
	eng := NewEngine(map[string]provider.Client{"text": text, "audio": stt}, nil, cfg)

	audioPart := provider.ContentPart{Type: "input_audio"}
	req := mediaReq("text-model", audioPart)
	req.Messages[0].MediaPayload = []provider.MediaPayloadEntry{
		{PartIdx: 0, Kind: "input_audio", Data: "UklGRiAAAABXQVZFZm10IBAAAAABAAEAQB8AAEAfAAABAAgAZGF0YQAAAA==", Format: "wav"},
	}
	req.CallerID = "key-1"

	resp, err := eng.Chat(context.Background(), req)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "served" {
		t.Fatalf("content = %q, want %q", resp.Content, "served")
	}
	if stt.postCalls() != 1 {
		t.Fatalf("stt postCalls = %d, want 1 (audio transcribed in-pipeline)", stt.postCalls())
	}
	if stt.chatCalls() != 0 {
		t.Fatalf("text target chatCalls = %d, want 0 (incapable head never dialed for chat)", stt.chatCalls())
	}
	lastPost := stt.lastReq
	if lastPost.CallerID != "key-1" {
		t.Fatalf("transcribe CallerID = %q, want key-1 (same gateway key as chat)", lastPost.CallerID)
	}
	if lastPost.Model != "audio-model" {
		t.Fatalf("transcribe Model = %q, want audio-model", lastPost.Model)
	}
	if !strings.Contains(string(lastPost.Body), "model") || !strings.Contains(string(lastPost.Body), "file") {
		t.Fatalf("transcribe body does not look like multipart with model+file: %s", string(lastPost.Body))
	}
	got, ok := text.lastChatReq()
	if !ok {
		t.Fatalf("text target saw no request")
	}
	found := false
	for _, m := range got.Messages {
		for _, pp := range m.Parts {
			if strings.Contains(pp.Text, "[Audio transcript: hello world]") {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("text target messages do not contain the transcript; got %+v", got.Messages)
	}
	tr := eng.LastTrace()
	if tr == nil || len(tr.Attempts) != 1 {
		t.Fatalf("trace attempts = %v, want 1 (the text target)", tr.Attempts)
	}
	if tr.Attempts[0].Model != "text-model" {
		t.Fatalf("trace model = %q, want text-model", tr.Attempts[0].Model)
	}
}
