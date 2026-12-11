// G30 — gamification family (8 tools) over a real persisted event
// store.
//
// The engine (GameStore) is a JSON-file-backed event log: each
// Record appends a real event (actor, kind, timestamp) and persists
// it before replying. Points, badges, streaks, leaderboards and
// stats are computed from those recorded events with the fixed rule
// table below — no event, no points; an empty store reads as empty
// everywhere. The rule table is surfaced through gamification_rules
// so the scoring is inspectable, never implicit. This is a real
// subsystem built in this repo (previously refused in
// docs/decisions/a5-r7-families.md for lack of one), not a facade
// over canned values.
package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// gameRulePoints is the scoring table: event kind -> points. It is a
// package-level constant of the engine, surfaced verbatim by the
// gamification_rules tool.
var gameRulePoints = map[string]int{
	"request_completed": 1,
	"cache_hit":         1,
	"cost_saved":        2,
	"latency_beat":      1,
	"failover_avoided":  3,
}

// gameBadgeThresholds is the badge ladder: badge name -> lifetime
// points required. Surfaced by gamification_badges.
var gameBadgeThresholds = []struct {
	Name   string
	Points int
}{
	{"bronze", 10},
	{"silver", 50},
	{"gold", 100},
	{"platinum", 500},
}

// GameEvent is one recorded scoring event.
type GameEvent struct {
	Actor string    `json:"actor"`
	Kind  string    `json:"kind"`
	At    time.Time `json:"at"`
}

// GameRow is one actor's aggregate in a leaderboard.
type GameRow struct {
	Actor  string `json:"actor"`
	Points int    `json:"points"`
	Events int    `json:"events"`
}

// GameStore is the persisted event log behind the gamification tools.
type GameStore struct {
	mu     sync.Mutex
	path   string
	events []GameEvent
}

// NewGameStore builds a store persisted at path (created lazily on
// the first recorded event). An empty path means "memory only" and
// is wired by no production transport; tests use real temp files.
func NewGameStore(path string) *GameStore {
	return &GameStore{path: path}
}

// load reads the persisted events. A missing file is an empty store,
// not an error.
func (g *GameStore) load() error {
	if g.path == "" || len(g.events) > 0 {
		return nil
	}
	raw, err := os.ReadFile(g.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("gamification: reading store: %w", err)
	}
	var events []GameEvent
	if err := json.Unmarshal(raw, &events); err != nil {
		return fmt.Errorf("gamification: store %q is not a valid event log: %w", g.path, err)
	}
	g.events = events
	return nil
}

// save persists the events.
func (g *GameStore) save() error {
	if g.path == "" {
		return nil
	}
	if mkErr := os.MkdirAll(filepath.Dir(g.path), 0o755); mkErr != nil {
		return fmt.Errorf("gamification: creating store dir: %w", mkErr)
	}
	raw, err := json.MarshalIndent(g.events, "", "  ")
	if err != nil {
		return err
	}
	if wErr := os.WriteFile(g.path, raw, 0o644); wErr != nil {
		return fmt.Errorf("gamification: writing store: %w", wErr)
	}
	return nil
}

// Record appends and persists one event. Unknown kinds are refused.
func (g *GameStore) Record(actor, kind string) (GameEvent, error) {
	if _, ok := gameRulePoints[kind]; !ok {
		return GameEvent{}, fmt.Errorf("gamification: unknown event kind %q (see gamification_rules)", kind)
	}
	if actor == "" {
		return GameEvent{}, fmt.Errorf("gamification: actor must not be empty")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.load(); err != nil {
		return GameEvent{}, err
	}
	ev := GameEvent{Actor: actor, Kind: kind, At: time.Now().UTC()}
	g.events = append(g.events, ev)
	if err := g.save(); err != nil {
		return GameEvent{}, err
	}
	return ev, nil
}

// Points sums one actor's scored events.
func (g *GameStore) Points(actor string) (int, int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.load(); err != nil {
		return 0, 0, err
	}
	points, events := 0, 0
	for _, ev := range g.events {
		if ev.Actor == actor {
			points += gameRulePoints[ev.Kind]
			events++
		}
	}
	return points, events, nil
}

// Leaderboard aggregates every actor, highest points first.
func (g *GameStore) Leaderboard() ([]GameRow, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.load(); err != nil {
		return nil, err
	}
	agg := map[string]*GameRow{}
	for _, ev := range g.events {
		row, ok := agg[ev.Actor]
		if !ok {
			row = &GameRow{Actor: ev.Actor}
			agg[ev.Actor] = row
		}
		row.Points += gameRulePoints[ev.Kind]
		row.Events++
	}
	out := make([]GameRow, 0, len(agg))
	for _, row := range agg {
		out = append(out, *row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Points != out[j].Points {
			return out[i].Points > out[j].Points
		}
		return out[i].Actor < out[j].Actor
	})
	return out, nil
}

// Badges returns the ladder badges an actor has reached.
func (g *GameStore) Badges(actor string) ([]string, int, error) {
	points, _, err := g.Points(actor)
	if err != nil {
		return nil, 0, err
	}
	badges := []string{}
	for _, b := range gameBadgeThresholds {
		if points >= b.Points {
			badges = append(badges, b.Name)
		}
	}
	return badges, points, nil
}

// Streak counts the actor's consecutive event days ending today (or
// yesterday, so a streak is not broken before the day is over).
func (g *GameStore) Streak(actor string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.load(); err != nil {
		return 0, err
	}
	days := map[string]bool{}
	for _, ev := range g.events {
		if ev.Actor == actor {
			days[ev.At.Format("2006-01-02")] = true
		}
	}
	streak := 0
	day := time.Now().UTC()
	if !days[day.Format("2006-01-02")] {
		day = day.AddDate(0, 0, -1)
	}
	for ; days[day.Format("2006-01-02")]; day = day.AddDate(0, 0, -1) {
		streak++
	}
	return streak, nil
}

// Stats reports store-wide totals computed from the real events.
func (g *GameStore) Stats() (map[string]any, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.load(); err != nil {
		return nil, err
	}
	actors := map[string]bool{}
	points := 0
	for _, ev := range g.events {
		actors[ev.Actor] = true
		points += gameRulePoints[ev.Kind]
	}
	kinds := map[string]int{}
	for _, ev := range g.events {
		kinds[ev.Kind]++
	}
	return map[string]any{
		"events":  len(g.events),
		"actors":  len(actors),
		"points":  points,
		"by_kind": kinds,
		"store":   g.path,
	}, nil
}

// Reset clears every recorded event and persists the empty log.
func (g *GameStore) Reset() (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.load(); err != nil {
		return 0, err
	}
	n := len(g.events)
	g.events = nil
	if err := g.save(); err != nil {
		return 0, err
	}
	return n, nil
}

// --- gamification tool handlers ------------------------------------------

func g30Game(s *Server) (*GameStore, string) {
	if s.game == nil {
		return nil, "gamification tools are not wired in this process: no event store is configured"
	}
	return s.game, ""
}

func toolGameEventRecord(s *Server, args map[string]any) (map[string]any, string) {
	g, errMsg := g30Game(s)
	if errMsg != "" {
		return nil, errMsg
	}
	actor, msg := reqStringArg(args, "actor")
	if msg != "" {
		return nil, "actor: " + msg
	}
	kind, msg := reqStringArg(args, "kind")
	if msg != "" {
		return nil, "kind: " + msg
	}
	ev, err := g.Record(actor, kind)
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"recorded": ev, "points_awarded": gameRulePoints[kind]}), ""
}

func toolGamePoints(s *Server, args map[string]any) (map[string]any, string) {
	g, errMsg := g30Game(s)
	if errMsg != "" {
		return nil, errMsg
	}
	actor, msg := reqStringArg(args, "actor")
	if msg != "" {
		return nil, "actor: " + msg
	}
	points, events, err := g.Points(actor)
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"actor": actor, "points": points, "events": events}), ""
}

func toolGameLeaderboard(s *Server, args map[string]any) (map[string]any, string) {
	g, errMsg := g30Game(s)
	if errMsg != "" {
		return nil, errMsg
	}
	rows, err := g.Leaderboard()
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"count": len(rows), "leaderboard": rows}), ""
}

func toolGameBadges(s *Server, args map[string]any) (map[string]any, string) {
	g, errMsg := g30Game(s)
	if errMsg != "" {
		return nil, errMsg
	}
	actor, msg := reqStringArg(args, "actor")
	if msg != "" {
		return nil, "actor: " + msg
	}
	badges, points, err := g.Badges(actor)
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"actor": actor, "points": points, "badges": badges}), ""
}

func toolGameStreak(s *Server, args map[string]any) (map[string]any, string) {
	g, errMsg := g30Game(s)
	if errMsg != "" {
		return nil, errMsg
	}
	actor, msg := reqStringArg(args, "actor")
	if msg != "" {
		return nil, "actor: " + msg
	}
	streak, err := g.Streak(actor)
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"actor": actor, "streak_days": streak}), ""
}

func toolGameStats(s *Server, args map[string]any) (map[string]any, string) {
	g, errMsg := g30Game(s)
	if errMsg != "" {
		return nil, errMsg
	}
	stats, err := g.Stats()
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(stats), ""
}

func toolGameRules(s *Server, args map[string]any) (map[string]any, string) {
	badges := []map[string]any{}
	for _, b := range gameBadgeThresholds {
		badges = append(badges, map[string]any{"badge": b.Name, "points": b.Points})
	}
	return toolResult(map[string]any{"event_points": gameRulePoints, "badge_thresholds": badges}), ""
}

func toolGameReset(s *Server, args map[string]any) (map[string]any, string) {
	g, errMsg := g30Game(s)
	if errMsg != "" {
		return nil, errMsg
	}
	n, err := g.Reset()
	if err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"cleared_events": n}), ""
}

func gamificationTools() []g30ToolDef {
	actorSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"actor": map[string]any{"type": "string", "description": "Actor id the events are recorded under (required)"},
		},
		"required": []string{"actor"},
	}
	return []g30ToolDef{
		{name: "gamification_event_record", desc: "Record one scoring event for an actor and persist it to the event store. Unknown event kinds are refused; see gamification_rules.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"actor": map[string]any{"type": "string", "description": "Actor id (required)"},
				"kind":  map[string]any{"type": "string", "description": "Event kind from gamification_rules (required)"},
			},
			"required": []string{"actor", "kind"},
		}, scopes: []string{ScopeManageOrg}, handler: toolGameEventRecord},
		{name: "gamification_points", desc: "An actor's total points and event count, computed from the persisted event log.", schema: actorSchema, scopes: []string{ScopeReadOrg}, handler: toolGamePoints},
		{name: "gamification_leaderboard", desc: "All actors ranked by points, aggregated from the real recorded events.", schema: emptySchema(), scopes: []string{ScopeReadOrg}, handler: toolGameLeaderboard},
		{name: "gamification_badges", desc: "The ladder badges an actor has reached at their current points total.", schema: actorSchema, scopes: []string{ScopeReadOrg}, handler: toolGameBadges},
		{name: "gamification_streak", desc: "An actor's consecutive-day event streak computed from the timestamps of their recorded events.", schema: actorSchema, scopes: []string{ScopeReadOrg}, handler: toolGameStreak},
		{name: "gamification_stats", desc: "Store-wide totals: events, actors, points and per-kind counts, computed from the persisted log.", schema: emptySchema(), scopes: []string{ScopeReadOrg}, handler: toolGameStats},
		{name: "gamification_rules", desc: "The scoring rule table the engine actually uses: event kinds with their point values, and the badge ladder.", schema: emptySchema(), scopes: []string{ScopeReadOrg}, handler: toolGameRules},
		{name: "gamification_reset", desc: "DESTRUCTIVE: clear every recorded event and persist the empty log. Requires mcp:manage:org AND mcp:destructive.", schema: emptySchema(), scopes: []string{ScopeManageOrg, ScopeDestructive}, handler: toolGameReset},
	}
}
