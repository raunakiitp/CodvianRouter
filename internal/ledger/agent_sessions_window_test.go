package ledger

import (
	"context"
	"testing"
	"time"
)

// TestAgentSessionWindowStartMs pins the rule that keeps an idle-window
// row id unique.
//
// An idle-window row's id folds the window's start time at millisecond
// granularity, so two windows for the same gateway key + project must
// never start in the same millisecond: the second insert would collide
// with the first on the primary key, and the whole usage row would
// fail to record ("UNIQUE constraint failed: agent_sessions.id"). A
// clock that has not moved on since the previous window started — a
// clock that stepped backwards, or a test that ages a session by
// rewinding last_seen_ms — is exactly that case, so the new window
// starts one millisecond after the previous one.
func TestAgentSessionWindowStartMs(t *testing.T) {
	cases := []struct {
		name        string
		nowMs       int64
		prevStartMs int64
		want        int64
	}{
		{"clock moved on", 2000, 1000, 2000},
		{"same millisecond", 1000, 1000, 1001},
		{"clock stepped backwards", 500, 1000, 1001},
	}
	for _, tc := range cases {
		got := agentSessionWindowStartMs(tc.nowMs, tc.prevStartMs)
		if got != tc.want {
			t.Errorf("%s: window start = %d, want %d", tc.name, got, tc.want)
		}
		if got <= tc.prevStartMs {
			t.Errorf("%s: window start %d must be strictly after the previous window's start %d",
				tc.name, got, tc.prevStartMs)
		}
	}
}

// TestAgentSessionsIdleWindowStartIsMonotonic proves the rollup keeps
// window starts strictly increasing for a key + project, even when the
// previous row's start lies in the future — a clock that stepped
// backwards. The new window must start after the previous one: its
// fingerprint id folds the start, and two windows that start in the
// same millisecond share an id, which failed the whole usage insert
// with "UNIQUE constraint failed: agent_sessions.id".
func TestAgentSessionsIdleWindowStartIsMonotonic(t *testing.T) {
	ctx := context.Background()
	l := openTestLedger(t)
	prices := Prices{
		{Model: "model-a"}: {PromptPerToken: 0.001, CompletionPerToken: 0.002},
	}

	// A window that started an hour from now (the clock behind it has
	// stepped backwards), last seen 31 minutes ago: the idle window
	// has expired, so the next request has to open a new one.
	futureMs := time.Now().Add(time.Hour).UnixMilli()
	future := time.UnixMilli(futureMs)
	seenMs := time.Now().Add(-31 * time.Minute).UnixMilli()
	if _, err := l.db.Exec(`
		INSERT INTO agent_sessions
		  (id, gateway_key_id, client_session_id, client_id, project_id, git_branch,
		   model, provider, requests, errors, input_tokens, output_tokens, total_tokens,
		   cost_usd, unpriced_count, created_at_ms, last_seen_ms)
		VALUES (?, 'key-clock', '', 'cursor', 'proj-clock', '', 'model-a', 'p1',
		        1, 0, 0, 0, 0, 0, 0, ?, ?)`,
		agentSessionIDForIdle("key-clock", "proj-clock", future), futureMs, seenMs); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	if _, err := l.RecordUsage(ctx, Usage{GatewayKeyID: "key-clock", Provider: "p1", Model: "model-a",
		PromptTokens: 3, CompletionTokens: 1, SplitKnown: true, OK: true}.
		WithAttribution("", "proj-clock", "cursor"), prices); err != nil {
		t.Fatalf("RecordUsage: %v", err)
	}

	sessions, err := l.AgentSessions(ctx, "key-clock", 100)
	if err != nil {
		t.Fatalf("AgentSessions: %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("a request after an expired idle window must open a new session, got %d sessions", len(sessions))
	}
	// AgentSessions lists the most recently active session first.
	newer, older := sessions[0], sessions[1]
	if !newer.CreatedAt.After(older.CreatedAt) {
		t.Fatalf("the new window must start after the previous one: new starts %v, previous started %v",
			newer.CreatedAt, older.CreatedAt)
	}
	if newer.ID == older.ID {
		t.Fatalf("the new window must have its own row id, got %q twice", newer.ID)
	}
}
