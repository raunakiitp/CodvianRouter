package costbench

import (
	"context"
	"sync"

	"github.com/raunakiitp/codvian-router/internal/autorouter"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// fixtureClient is the local stand-in for a benchmark provider: it
// reports the FIXED billed usage and nothing else. It never spends
// anything — no upstream is contacted.
type fixtureClient struct {
	provider string
	mu       sync.Mutex
	chats    int
}

func (c *fixtureClient) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	c.mu.Lock()
	c.chats++
	c.mu.Unlock()
	return &provider.ChatResponse{
		Content: "cost-bench answer",
		Usage: provider.Usage{
			PromptTokens:     BilledPromptTokens,
			CompletionTokens: BilledCompletionTokens,
			TotalTokens:      BilledPromptTokens + BilledCompletionTokens,
		},
	}, nil
}

func (c *fixtureClient) ChatStream(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
	if onDelta != nil {
		if err := onDelta("cost-bench answer"); err != nil {
			return nil, err
		}
	}
	return &provider.ChatResponse{Content: "cost-bench answer"}, nil
}

func (c *fixtureClient) ListModels(ctx context.Context) ([]string, error) { return nil, nil }
func (c *fixtureClient) TestKey(ctx context.Context) error                { return nil }

// chatCalls reports how many requests this provider served.
func (c *fixtureClient) chatCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.chats
}

// AutoVirtualModel is the virtual model the benchmark's requests name:
// the auto-router resolves it to the fixture's model, exactly as the
// production auto path does.
const AutoVirtualModel = "auto"

// routerRequest builds one request of the fixed mix. The request names
// the auto virtual model, so the auto-router resolves the model and
// the engine's default ordering applies.
func routerRequest() provider.ChatRequest {
	return provider.ChatRequest{
		Model:    AutoVirtualModel,
		Messages: []provider.Message{{Role: "user", Content: "cost benchmark: one fixed chat request"}},
	}
}

// autoDecision is the auto-router's decision shape (the rig resolves
// the model itself; the decision carries no evidence).
type autoDecision = autorouter.Decision
