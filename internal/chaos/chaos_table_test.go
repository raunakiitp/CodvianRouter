// Table-driven tests for the chaos injector's fault semantics: the
// empty fault is a pass-through, Kill outranks FailTimes outranks
// Slow, FailTimes counts then recovers, SetFault revives mid-run, and
// the non-request surfaces (ListModels/TestKey/WireFormat) always
// delegate untouched. Complements the existing injector tests.
package chaos

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// stubClient is the wrapped provider: it records what reached it and
// plays canned responses, so tests can tell "the fault answered" from
// "the wrapped client answered".
type stubClient struct {
	mu      sync.Mutex
	chats   int
	streams int
	deltas  []string
	wire    string
}

func (s *stubClient) Chat(context.Context, provider.ChatRequest) (*provider.ChatResponse, error) {
	s.mu.Lock()
	s.chats++
	s.mu.Unlock()
	return &provider.ChatResponse{Content: "upstream"}, nil
}

func (s *stubClient) ChatStream(_ context.Context, _ provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
	s.mu.Lock()
	s.streams++
	s.mu.Unlock()
	for _, d := range s.deltas {
		if err := onDelta(d); err != nil {
			return nil, err
		}
	}
	return &provider.ChatResponse{Content: strings.Join(s.deltas, "")}, nil
}

func (s *stubClient) ListModels(context.Context) ([]string, error) {
	return []string{"m1", "m2"}, nil
}

func (s *stubClient) TestKey(context.Context) error { return nil }

func (s *stubClient) WireFormat() string { return s.wire }

// TestEmptyFaultIsPassThrough: a Fault with nothing set never fails a
// call and never delays it — the wrapped client answers.
func TestEmptyFaultIsPassThrough(t *testing.T) {
	up := &stubClient{deltas: []string{"a", "b"}}
	inj := NewInjector(up, Fault{})
	resp, err := inj.Chat(context.Background(), provider.ChatRequest{})
	if err != nil || resp == nil || resp.Content != "upstream" {
		t.Fatalf("Chat = (%v, %v); want the upstream response", resp, err)
	}
	calls, failures := inj.Stats()
	if calls != 1 || failures != 0 {
		t.Errorf("Stats = (%d, %d); want (1, 0)", calls, failures)
	}
}

// TestKillOutranksFailTimesAndSlow: Kill fails the call instantly —
// no Slow delay is applied and FailTimes counting is irrelevant while
// Kill holds.
func TestKillOutranksFailTimesAndSlow(t *testing.T) {
	up := &stubClient{}
	inj := NewInjector(up, Fault{Kill: true, FailTimes: 5, Slow: 50 * time.Millisecond})
	start := time.Now()
	_, err := inj.Chat(context.Background(), provider.ChatRequest{})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("Kill fault passed the call through")
	}
	if elapsed >= 50*time.Millisecond {
		t.Errorf("Kill took %v; the Slow delay ran despite Kill's precedence", elapsed)
	}
	_, failures := inj.Stats()
	if failures != 1 {
		t.Errorf("failures = %d; want 1", failures)
	}
}

// TestFailTimesFailsThenRecovers: exactly the first N calls fail, then
// the wrapped client answers again.
func TestFailTimesFailsThenRecovers(t *testing.T) {
	up := &stubClient{}
	inj := NewInjector(up, Fault{FailTimes: 2})
	for i := 0; i < 4; i++ {
		resp, err := inj.Chat(context.Background(), provider.ChatRequest{})
		if i < 2 {
			if err == nil {
				t.Fatalf("call %d: want the injected failure", i+1)
			}
			continue
		}
		if err != nil || resp == nil || resp.Content != "upstream" {
			t.Fatalf("call %d after recovery = (%v, %v); want the upstream response", i+1, resp, err)
		}
	}
	calls, failures := inj.Stats()
	if calls != 4 || failures != 2 {
		t.Errorf("Stats = (%d, %d); want (4, 2)", calls, failures)
	}
}

// TestSetFaultRevivesAndResetsCounting: replacing the fault mid-run
// revives the client, and a later FailTimes fault starts counting from
// zero again.
func TestSetFaultRevivesAndResetsCounting(t *testing.T) {
	up := &stubClient{}
	inj := NewInjector(up, Fault{Kill: true})
	if _, err := inj.Chat(context.Background(), provider.ChatRequest{}); err == nil {
		t.Fatal("Kill fault did not fail the first call")
	}
	inj.SetFault(Fault{})
	if resp, err := inj.Chat(context.Background(), provider.ChatRequest{}); err != nil || resp == nil {
		t.Fatalf("after SetFault(pass-through) = (%v, %v); want the upstream response", resp, err)
	}
	inj.SetFault(Fault{FailTimes: 1})
	if _, err := inj.Chat(context.Background(), provider.ChatRequest{}); err == nil {
		t.Fatal("fresh FailTimes fault did not fail its first call")
	}
	if resp, err := inj.Chat(context.Background(), provider.ChatRequest{}); err != nil || resp == nil {
		t.Fatalf("FailTimes=1 must fail exactly once: (%v, %v)", resp, err)
	}
}

// TestSlowHonoursContextDeadline: a slow provider answers after the
// caller gave up — the injector returns the context error instead of
// the response.
func TestSlowHonoursContextDeadline(t *testing.T) {
	up := &stubClient{}
	inj := NewInjector(up, Fault{Slow: 10 * time.Second})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	resp, err := inj.Chat(ctx, provider.ChatRequest{})
	if elapsed := time.Since(start); elapsed >= 10*time.Second {
		t.Fatalf("Chat waited %v; the context deadline was ignored", elapsed)
	}
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v; want context.DeadlineExceeded", err)
	}
	if resp != nil {
		t.Errorf("resp = %v; want nil", resp)
	}
}

// TestChatStreamFaultAppliesAndDelegates: the stream path fails under
// Kill and otherwise replays the wrapped client's deltas verbatim.
func TestChatStreamFaultAppliesAndDelegates(t *testing.T) {
	up := &stubClient{deltas: []string{"he", "llo"}}
	inj := NewInjector(up, Fault{Kill: true})
	if _, err := inj.ChatStream(context.Background(), provider.ChatRequest{}, func(string) error { return nil }); err == nil {
		t.Fatal("Kill fault did not fail the stream")
	}
	inj.SetFault(Fault{})
	var got []string
	resp, err := inj.ChatStream(context.Background(), provider.ChatRequest{}, func(d string) error {
		got = append(got, d)
		return nil
	})
	if err != nil || resp == nil {
		t.Fatalf("ChatStream = (%v, %v); want the upstream response", resp, err)
	}
	if strings.Join(got, "") != "hello" {
		t.Errorf("deltas = %v; want he+llo", got)
	}
}

// TestNonRequestSurfacesDelegateUntouched: fault injection is a
// request-path tool — the catalog surfaces never see the fault, even
// while Kill holds.
func TestNonRequestSurfacesDelegateUntouched(t *testing.T) {
	up := &stubClient{wire: "openai"}
	inj := NewInjector(up, Fault{Kill: true})
	models, err := inj.ListModels(context.Background())
	if err != nil || len(models) != 2 {
		t.Errorf("ListModels under Kill = (%v, %v); want the upstream list", models, err)
	}
	if err := inj.TestKey(context.Background()); err != nil {
		t.Errorf("TestKey under Kill = %v; want the upstream nil", err)
	}
	if got := inj.WireFormat(); got != "openai" {
		t.Errorf("WireFormat = %q; want the wrapped client's openai", got)
	}
}

// TestWireFormatWithoutCapability: a wrapped client that does not
// report a wire format reads as "" — never a guessed format.
type noWireClient struct{ stubClient }

func TestWireFormatWithoutCapability(t *testing.T) {
	inj := NewInjector(&noWireClient{}, Fault{})
	if got := inj.WireFormat(); got != "" {
		t.Errorf("WireFormat = %q; want empty for a client without the method", got)
	}
}
