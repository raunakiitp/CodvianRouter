package router

import (
	"context"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/modality"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// videoPromoReq builds one chat request carrying a video_url part with a
// media payload, addressed to the text-only target.
func videoPromoReq() provider.ChatRequest {
	req := mediaReq("text-model", provider.ContentPart{Type: "video_url"})
	req.Messages[0].MediaPayload = []provider.MediaPayloadEntry{
		{PartIdx: 0, Kind: "video_url", Data: "", URL: "clip.mp4"},
	}
	req.CallerID = "key-1"
	return req
}

// hasVideoPart reports whether any message part is a raw video part.
func hasVideoPart(msgs []provider.Message) bool {
	for _, m := range msgs {
		for _, p := range m.Parts {
			if p.Type == "video_url" || p.Type == "video" {
				return true
			}
		}
	}
	return false
}

// hasVideoDescription reports whether any message part carries the
// frame-extraction bridge's "[Video description: ...]" replacement.
func hasVideoDescription(msgs []provider.Message) bool {
	for _, m := range msgs {
		for _, p := range m.Parts {
			if strings.Contains(p.Text, "[Video description:") {
				return true
			}
		}
	}
	return false
}

// TestVideoPromotionAllowlistE2E proves the production behaviour: an
// allowlisted video is played raw natively (reroute, skips the
// frame-extraction bridge), while a non-allowlisted video is still
// bridged through frames (describe).
func TestVideoPromotionAllowlistE2E(t *testing.T) {
	videoModel := "video/video-model" // ProviderID=video, ModelID=video-model

	t.Run("allowlisted video plays raw natively (skips the bridge)", func(t *testing.T) {
		hook, pool := testModalityHooks()
		text := okClient("served")
		video := &sttFake{content: "served-natively"}
		cfg := testConfig()
		cfg.ModalityCapability = hook
		cfg.ModalityPool = pool
		cfg.BridgePolicy = &modality.BridgePolicy{
			Video:          true,
			VideoAllowlist: []string{videoModel},
		}
		cfg.VideoExtractor = &fakeExtractor{timeline: &modality.Timeline{Frames: []modality.Frame{{Index: 0, Offset: 0}}}}
		cfg.ChainFor = func(model string) []Attempt {
			return []Attempt{{ProviderID: strings.TrimSuffix(model, "-model"), Model: model}}
		}
		eng := NewEngine(map[string]provider.Client{"text": text, "video": video}, nil, cfg)

		resp, err := eng.Chat(context.Background(), videoPromoReq())
		if err != nil {
			t.Fatalf("Chat: %v", err)
		}
		if resp.Content != "served-natively" {
			t.Fatalf("content = %q, want served-natively (raw video rerouted to the video model)", resp.Content)
		}
		// The video model received the RAW video part (not replaced by a
		// description): the bridge was skipped.
		if video.chatCalls() != 1 {
			t.Fatalf("video chatCalls = %d, want 1 (raw video rerouted natively)", video.chatCalls())
		}
		got, _ := video.lastChatReq()
		if !hasVideoPart(got.Messages) {
			t.Fatalf("video model did not receive the raw video part; got %+v", got.Messages)
		}
		// The text target was not used for bridging.
		if text.chatCalls() != 0 {
			t.Fatalf("text chatCalls = %d, want 0 (raw video bypassed the text target)", text.chatCalls())
		}
	})

	t.Run("non-allowlisted video is still bridged through frames", func(t *testing.T) {
		hook, pool := testModalityHooks()
		text := okClient("served")
		video := &sttFake{content: "a sunset over the hills", transcript: "the audio track"}
		cfg := testConfig()
		cfg.ModalityCapability = hook
		cfg.ModalityPool = pool
		cfg.BridgePolicy = &modality.BridgePolicy{Video: true} // no allowlist: everything bridges
		cfg.VideoExtractor = &fakeExtractor{timeline: &modality.Timeline{Frames: []modality.Frame{{Index: 0, Offset: 0}}}}
		cfg.ChainFor = func(model string) []Attempt {
			return []Attempt{{ProviderID: strings.TrimSuffix(model, "-model"), Model: model}}
		}
		eng := NewEngine(map[string]provider.Client{"text": text, "video": video}, nil, cfg)

		resp, err := eng.Chat(context.Background(), videoPromoReq())
		if err != nil {
			t.Fatalf("Chat: %v", err)
		}
		if resp.Content != "served" {
			t.Fatalf("content = %q, want served (text target served the bridged request)", resp.Content)
		}
		// The text target received the media replaced by a description:
		// the frame-extraction bridge ran.
		got, ok := text.lastChatReq()
		if !ok {
			t.Fatal("text target saw no request")
		}
		if !hasVideoDescription(got.Messages) {
			t.Fatalf("text target messages missing [Video description: ...]; got %+v", got.Messages)
		}
		// The video model was used as the describer (frame-extraction bridge).
		if video.chatCalls() == 0 {
			t.Fatal("video model was not called as describer; expected the frame-extraction bridge")
		}
	})
}

// TestBridgePolicyForPropagatesVideoAllowlist is the call-site guard:
// it proves the router's call site (bridgePolicyFor) hands the configured
// VideoAllowlist through to the modality Bridge call. Neutralising the
// call site (dropping VideoAllowlist between bridgePolicyFor and Bridge)
// must make this test fail — that is the bite proof.
func TestBridgePolicyForPropagatesVideoAllowlist(t *testing.T) {
	eng := &Engine{cfg: Config{
		BridgePolicy: &modality.BridgePolicy{
			Video:          true,
			VideoAllowlist: []string{"video/video-model", "google/gemini-2.5-flash-lite"},
		},
	}}
	p := eng.bridgePolicyFor(provider.ChatRequest{})
	if p == nil {
		t.Fatal("bridgePolicyFor = nil, want the operator policy")
	}
	if p.Video == false {
		t.Fatalf("p.Video = false, want true")
	}
	if len(p.VideoAllowlist) != 2 || p.VideoAllowlist[0] != "video/video-model" || p.VideoAllowlist[1] != "google/gemini-2.5-flash-lite" {
		t.Fatalf("p.VideoAllowlist = %v, want [video/video-model google/gemini-2.5-flash-lite]", p.VideoAllowlist)
	}
}
