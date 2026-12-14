package compress

import (
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// longAssistantText returns a deterministic block of assistant text of about
// the given token count, so the context-image profitability gate can be
// exercised with real text that costs more to send as text than as an image.
func longAssistantText(approxTokens int) string {
	// gpt-4o is roughly 4 characters per token for this prose.
	const para = "The router records what happened: which provider answered, how many tokens were used, what it cost, and how long it took. That record is what makes the system debuggable instead of a black box. "
	var sb strings.Builder
	for sb.Len() < approxTokens*4 {
		sb.WriteString(para)
	}
	return sb.String()
}

// imagePartPresent reports whether m carries an image_url part.
func imagePartPresent(m provider.Message) bool {
	for _, p := range m.Parts {
		if p.Type == "image_url" && p.ImageURL != nil && p.ImageURL.URL != "" {
			return true
		}
	}
	return false
}

// contextImageEngaged is the call-site guard: it runs Apply with
// mode=context-image over a long assistant message and reports whether the
// image path was actually engaged (text replaced by a PNG image part) versus
// the old lossless-only behavior. It returns engaged=true plus a detail string
// when the image path is live.
func contextImageEngaged() (engaged bool, detail string) {
	text := longAssistantText(300)
	msgs := []provider.Message{{Role: "assistant", Content: text}}
	before, err := tokencount.CountPrompt("gpt-4o", msgs)
	if err != nil {
		return false, "count failed: " + err.Error()
	}
	out, res := Apply("gpt-4o", msgs, &provider.CompressionRequest{Mode: "context-image"}, nil, nil)
	if err != nil {
		return false, "apply failed"
	}
	_ = before
	if len(out) != 1 || !imagePartPresent(out[0]) {
		return false, "no image part emitted (steps=" + strings.Join(res.Steps, ",") + ")"
	}
	return true, "image part emitted, steps=" + strings.Join(res.Steps, ",")
}

// TestContextImageEngagesImagePath (e2e): mode=context-image measurably
// engages the image path — a long assistant turn is rendered as a PNG image
// part because the profitability gate shows the image costs fewer tokens than
// the real BPE text count.
func TestContextImageEngagesImagePath(t *testing.T) {
	text := longAssistantText(300)
	msgs := []provider.Message{{Role: "assistant", Content: text}}
	before, err := tokencount.CountPrompt("gpt-4o", msgs)
	if err != nil {
		t.Fatalf("count failed: %v", err)
	}
	out, res := Apply("gpt-4o", msgs, &provider.CompressionRequest{Mode: "context-image"}, nil, nil)
	if len(out) != 1 || !imagePartPresent(out[0]) {
		t.Fatalf("mode=context-image did not emit an image part; out=%v steps=%v", out, res.Steps)
	}
	// Profitability: the rendered image must cost fewer tokens than the text.
	after, err := tokencount.CountPrompt("gpt-4o", out)
	if err != nil {
		t.Fatalf("after count failed: %v", err)
	}
	if after.Tokens >= before.Tokens {
		t.Fatalf("image path not profitable: image %d tokens >= text %d tokens", after.Tokens, before.Tokens)
	}
	if !res.Applied {
		t.Fatalf("expected Applied=true, got %+v", res)
	}
	if !strings.Contains(res.Steps[0], "context_image") && !contains(res.Steps, StepContextImage) {
		t.Fatalf("expected %q step, got %v", StepContextImage, res.Steps)
	}
}

// TestContextImageLeavesShortTextAsText: short text is cheaper to send as
// text than as an image, so the profitability gate keeps it as text (no image
// part) — render only when it measurably wins.
func TestContextImageLeavesShortTextAsText(t *testing.T) {
	msgs := []provider.Message{{Role: "assistant", Content: "hi"}}
	out, res := Apply("gpt-4o", msgs, &provider.CompressionRequest{Mode: "context-image"}, nil, nil)
	if len(out) != 1 || len(out[0].Parts) > 0 || out[0].Content != "hi" {
		t.Fatalf("short text should be kept as text, got %v", out)
	}
	if res.Applied {
		t.Fatalf("short text: expected not applied (no profitable render), got %+v", res)
	}
}

// TestContextImageGuardEngaged is the call-site guard: with the real call
// site wired, contextImageEngaged reports engaged=true.
func TestContextImageGuardEngaged(t *testing.T) {
	engaged, detail := contextImageEngaged()
	if !engaged {
		t.Fatalf("call-site guard: context-image not engaged: %s", detail)
	}
}

// TestContextImageGuardBiteProof (bite proof): neutralising the context-image
// call site must make the guard FAIL, and restoring it must make the guard
// PASS. This proves the guard actually discriminates the live call site
// rather than always reporting engaged.
func TestContextImageGuardBiteProof(t *testing.T) {
	real := contextImageCallSite
	defer func() { contextImageCallSite = real }()

	// Neutralise: the call site no longer renders images.
	contextImageCallSite = func(in []provider.Message, _ EngineContext) []provider.Message { return in }

	// The guard must FAIL against the neutralised call site.
	if engaged, detail := contextImageEngaged(); engaged {
		t.Fatalf("bite proof: guard reported engaged with neutralised call site (%s) — guard does not bite", detail)
	}

	// Restore: the guard must PASS again.
	contextImageCallSite = real
	if engaged, _ := contextImageEngaged(); !engaged {
		t.Fatalf("bite proof: guard not engaged after restoring the real call site")
	}
}
