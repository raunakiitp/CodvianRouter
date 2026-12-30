// Package handoff holds the single canonical rendering of a
// <context_handoff> context-relay block, used by both the strategy
// package (internal/strategy/affinity.go, BuildHandoffText) and the
// router (internal/router/relay.go, buildHandoffText). It is a leaf
// package (stdlib only) so neither side needs to import the other — the
// router cannot import internal/strategy (strategy imports router,
// which would be a cycle).
//
// One implementation keeps the two render sites from drifting: the block
// shape, the transfer reason, the optional unsummarised transfer note,
// the XML escaping and the closing continuation note are all defined here.
package handoff

import "strings"

// HandoffBlock is the field set needed to render a context-handoff block.
// Summarised selects whether the block was produced by a summariser; when
// false an explicit transfer note is emitted so the next attempt never
// mistakes a verbatim transcript for a summary.
type HandoffBlock struct {
	Summary        string
	TaskProgress   string
	KeyDecisions   []string
	ActiveEntities []string
	MessageCount   int
	Summarised     bool
}

// Render renders the <context_handoff> block. The output is stable for a
// given block so the two call sites stay in lockstep.
func Render(b HandoffBlock) string {
	esc := strings.NewReplacer(
		`&`, "&amp;",
		`<`, "&lt;",
		`>`, "&gt;",
		`"`, "&quot;",
		`'`, "&apos;",
	)
	decisions := make([]string, len(b.KeyDecisions))
	for i, d := range b.KeyDecisions {
		decisions[i] = "  - " + esc.Replace(d)
	}
	var sb strings.Builder
	sb.WriteString("<context_handoff>\n")
	sb.WriteString("<transfer_reason>Account quota transfer - continuing from previous session</transfer_reason>\n")
	if !b.Summarised {
		sb.WriteString("<transfer_note>Unsummarised transcript - no summariser configured; raw messages carried verbatim, not a summary.</transfer_note>\n")
	}
	sb.WriteString("<session_summary>" + esc.Replace(b.Summary) + "</session_summary>\n")
	sb.WriteString("<task_progress>" + esc.Replace(b.TaskProgress) + "</task_progress>\n")
	sb.WriteString("<key_decisions>\n" + strings.Join(decisions, "\n") + "\n</key_decisions>\n")
	sb.WriteString("<active_context>" + esc.Replace(strings.Join(b.ActiveEntities, ", ")) + "</active_context>\n")
	sb.WriteString("<messages_processed>" + itoa(b.MessageCount) + "</messages_processed>\n")
	sb.WriteString("</context_handoff>\n\n")
	sb.WriteString("You are continuing a conversation that was transferred from another account due to quota limits.\n")
	sb.WriteString("The context above contains a concise summary of the prior work. Continue seamlessly from where the session left off.")
	return sb.String()
}

// itoa is a small dependency-free integer formatter (mirrors the one that
// used to live in each call site).
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
