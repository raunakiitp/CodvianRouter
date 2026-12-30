// G33 — A2A conductor fleet delegation (internal/a2a/conductor.go).
//
// The conductor skill accepts a coding task, selects a fleet
// profile, dispatches the task to the external fleet through a
// REAL fleet client (HTTP, authenticated with a bearer token,
// with a per-profile timeout), and returns the fleet's own
// result: its status, the files it changed, and its cost. A fleet
// failure is surfaced as a typed skill error (FleetDispatchError,
// errors.Is-able through ErrFleetDispatch) — never a fabricated
// success, never a zero-filled cost: a fleet that reported no
// cost reports cost_known=false, never $0.
//
// Fleet profiles come from the SkillSource via the OPTIONAL
// ConductorSource capability (the same pattern as TransportSource
// and KeyScopedComboMetricsSource in skills.go): a source that
// cannot name any fleet profile yields no conductor-cli-<profile>
// skills at all, and the conductor skill itself fails with an
// honest "no fleet profiles configured" error instead of
// inventing an endpoint. The fleet client is likewise injectable:
// ConductorSource.FleetClient may return nil, in which case the
// real HTTP client below (HTTPFleetClient) is used.
//
// One bound skill is exposed per CONFIGURED fleet profile: a
// profile named "heavy" yields a skill literally named
// "conductor-cli-heavy", bound to exactly that profile — invoking
// it cannot reach any other profile. These bound skills are
// dynamic (they exist only for profiles the source reports), so
// they are dispatched through the conductor-cli- prefix branch of
// InvokeSkill and listed by SkillDescriptorsFor — never added to
// the static registry, which has no source to read profiles from.
package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// conductorSkillPrefix prefixes every bound per-profile conductor
// skill: the profile "heavy" yields the skill "conductor-cli-heavy".
const conductorSkillPrefix = "conductor-cli-"

// defaultFleetTimeoutMS is the dispatch timeout used when a fleet
// profile sets no explicit timeout_ms. A profile with a timeout of
// 0 gets this default; a NEGATIVE timeout is invalid input
// (Validate rejects it), never "infinite".
const defaultFleetTimeoutMS = 120000

// maxFleetErrorBodyBytes bounds how much of a failed fleet
// response body is carried in the error detail — enough to name
// the failure, never a whole page of HTML.
const maxFleetErrorBodyBytes = 512

// FleetProfile is one configured external fleet endpoint: the
// profile the conductor dispatches a coding task through. Token is
// the bearer credential the fleet client authenticates with — it
// is NEVER echoed into any skill result, descriptor or error.
type FleetProfile struct {
	Name      string `json:"name"`
	Endpoint  string `json:"endpoint"`
	Token     string `json:"token"`
	TimeoutMS int    `json:"timeout_ms"`
}

// Validate reports whether the profile is usable: a non-empty name
// usable inside a skill id (no whitespace, no slash), an http(s)
// endpoint, a token (the fleet client authenticates — a profile
// without one is rejected, never dispatched keyless), and a
// non-negative timeout.
func (p FleetProfile) Validate() error {
	if p.Name == "" {
		return errors.New("a2a: fleet profile: name is required")
	}
	if strings.ContainsAny(p.Name, " \t\r\n/") {
		return fmt.Errorf("a2a: fleet profile %q: name must not contain whitespace or slashes", p.Name)
	}
	if p.Endpoint == "" {
		return fmt.Errorf("a2a: fleet profile %q: endpoint is required", p.Name)
	}
	u, err := url.Parse(p.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("a2a: fleet profile %q: endpoint %q must be an absolute http(s) URL", p.Name, p.Endpoint)
	}
	if p.Token == "" {
		return fmt.Errorf("a2a: fleet profile %q: token is required — the fleet client authenticates every dispatch", p.Name)
	}
	if p.TimeoutMS < 0 {
		return fmt.Errorf("a2a: fleet profile %q: timeout_ms must be >= 0 (0 = the %d ms default)", p.Name, defaultFleetTimeoutMS)
	}
	return nil
}

// timeout returns the profile's dispatch timeout: its own
// timeout_ms, or the documented default when it set none.
func (p FleetProfile) timeout() time.Duration {
	if p.TimeoutMS <= 0 {
		return defaultFleetTimeoutMS * time.Millisecond
	}
	return time.Duration(p.TimeoutMS) * time.Millisecond
}

// FleetDispatchResult is the fleet's OWN result for one dispatched
// coding task: its status, the files it changed, and its cost.
// CostUSD is nil when the fleet did not report a cost — unknown,
// never $0.
type FleetDispatchResult struct {
	Status       string   `json:"status"`
	FilesChanged []string `json:"files_changed,omitempty"`
	CostUSD      *float64 `json:"cost_usd,omitempty"`
}

// FleetClient dispatches one coding task to the external fleet
// through one fleet profile. Implementations authenticate (from
// the profile), bound the call with a timeout, and report failure
// as a *FleetDispatchError — the conductor never invents a result.
type FleetClient interface {
	DispatchFleetTask(ctx context.Context, p FleetProfile, task string) (FleetDispatchResult, error)
}

// ErrFleetDispatch is the sentinel every fleet failure unwraps to:
// errors.Is(err, ErrFleetDispatch) must hold for any dispatch
// failure, so a caller can tell a fleet failure from a bad input
// without parsing the message.
var ErrFleetDispatch = errors.New("a2a: fleet dispatch failed")

// FleetDispatchError is the typed skill error a fleet failure
// surfaces as. Op names the failing step (request, status, decode),
// StatusCode carries the fleet's HTTP status when one was received,
// and Detail carries the fleet's own words about the failure (or
// the transport's). The Error string carries the "unavailable: "
// prefix, so the A2A transport maps it to -32603 (a backing/external
// failure, not bad input) exactly like the other source failures.
type FleetDispatchError struct {
	Profile    string
	Op         string
	StatusCode int
	Detail     string
}

// Error implements error, prefixed "unavailable: " like the other
// external-failure skill errors (see skillErr in skills.go).
func (e *FleetDispatchError) Error() string {
	msg := fmt.Sprintf("unavailable: fleet dispatch to profile %q failed (%s)", e.Profile, e.Op)
	if e.StatusCode != 0 {
		msg += fmt.Sprintf(": fleet answered HTTP %d", e.StatusCode)
	}
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	return msg
}

// Unwrap ties every fleet failure to ErrFleetDispatch.
func (e *FleetDispatchError) Unwrap() error { return ErrFleetDispatch }

// HTTPFleetClient is the REAL fleet client: it POSTs the coding
// task to the profile's endpoint as JSON, authenticates with the
// profile's bearer token, bounds the call with the profile's
// timeout (defaultFleetTimeoutMS when the profile set none), and
// decodes the fleet's result. Every failure mode — transport
// error, timeout, non-2xx status, unparsable body, a body without
// a status — is a *FleetDispatchError. It never retries (the
// caller's timeout governs) and never synthesises a result.
type HTTPFleetClient struct{}

// DispatchFleetTask implements FleetClient against the fleet's
// HTTP contract:
//
//	POST <endpoint>
//	Authorization: Bearer <token>
//	{"task": "<the coding task>", "profile": "<the profile name>"}
//
// The fleet answers JSON:
//
//	{"status": "<its status>", "files_changed": ["..."], "cost_usd": 1.5 | null}
//
// A missing/empty "status" in a 2xx body is a typed error, never
// an invented "completed".
func (HTTPFleetClient) DispatchFleetTask(ctx context.Context, p FleetProfile, task string) (FleetDispatchResult, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout())
	defer cancel()

	payload, err := json.Marshal(map[string]any{"task": task, "profile": p.Name})
	if err != nil {
		return FleetDispatchResult{}, &FleetDispatchError{Profile: p.Name, Op: "request", Detail: "encode request: " + err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.Endpoint, strings.NewReader(string(payload)))
	if err != nil {
		return FleetDispatchResult{}, &FleetDispatchError{Profile: p.Name, Op: "request", Detail: "build request: " + err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.Token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		detail := err.Error()
		if errors.Is(err, context.DeadlineExceeded) {
			detail = fmt.Sprintf("timed out after %s", p.timeout())
		}
		return FleetDispatchResult{}, &FleetDispatchError{Profile: p.Name, Op: "request", Detail: detail}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxFleetErrorBodyBytes))
		return FleetDispatchResult{}, &FleetDispatchError{
			Profile:    p.Name,
			Op:         "status",
			StatusCode: resp.StatusCode,
			Detail:     strings.TrimSpace(string(body)),
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return FleetDispatchResult{}, &FleetDispatchError{Profile: p.Name, Op: "decode", Detail: "read body: " + err.Error()}
	}
	var fleet FleetDispatchResult
	if err := json.Unmarshal(body, &fleet); err != nil {
		return FleetDispatchResult{}, &FleetDispatchError{Profile: p.Name, Op: "decode", Detail: "response is not the fleet result JSON: " + err.Error()}
	}
	if strings.TrimSpace(fleet.Status) == "" {
		return FleetDispatchResult{}, &FleetDispatchError{Profile: p.Name, Op: "decode", Detail: "fleet result carries no status — not reporting one for it"}
	}
	return fleet, nil
}

// ConductorSource is the OPTIONAL SkillSource capability behind
// the conductor skills: a source that knows the configured fleet
// profiles (and, optionally, a fleet client to dispatch through —
// nil means the real HTTPFleetClient) implements it. The
// production serverMCPSource implements it (G33): it serves the
// live config's fleet block, so a configured profile is
// dispatchable and advertised on the agent card; with no fleet
// block the conductor fails with an honest "no fleet profiles
// configured" and the card carries no conductor-cli-* skill.
type ConductorSource interface {
	FleetProfiles() []FleetProfile
	FleetClient() FleetClient
}

// conductorProfiles returns the source's configured fleet profiles
// sorted by name (deterministic selection order), failing closed:
// a source without ConductorSource has no profiles at all.
func conductorProfiles(src SkillSource) ([]FleetProfile, error) {
	cs, ok := src.(ConductorSource)
	if !ok {
		return nil, errors.New("unavailable: conductor needs a SkillSource implementing ConductorSource (FleetProfiles + FleetClient) — this source exposes no fleet state")
	}
	profiles := cs.FleetProfiles()
	out := make([]FleetProfile, len(profiles))
	copy(out, profiles)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// conductorFleetClient returns the source's injected fleet client,
// or the real HTTP client when the source injected none.
func conductorFleetClient(src SkillSource) FleetClient {
	if cs, ok := src.(ConductorSource); ok {
		if c := cs.FleetClient(); c != nil {
			return c
		}
	}
	return HTTPFleetClient{}
}

// selectFleetProfile resolves the profile one dispatch goes
// through: the profile named in args["profile"] (a foreign name is
// rejected loudly, never remapped), or the first configured
// profile in sorted-name order when the caller named none (the
// result reports which rule selected it).
func selectFleetProfile(profiles []FleetProfile, supplied string) (FleetProfile, string, error) {
	if supplied != "" {
		for _, p := range profiles {
			if p.Name == supplied {
				return p, "request", nil
			}
		}
		names := make([]string, 0, len(profiles))
		for _, p := range profiles {
			names = append(names, p.Name)
		}
		return FleetProfile{}, "", fmt.Errorf("profile: unknown fleet profile %q (configured: %s)", supplied, strings.Join(names, ", "))
	}
	if len(profiles) == 0 {
		return FleetProfile{}, "", errors.New("unavailable: conductor: no fleet profiles configured — nothing to dispatch to")
	}
	return profiles[0], "default-first-configured", nil
}

// dispatchFleetTask runs one dispatch and shapes the skill result.
// A fleet failure is returned as the typed error as-is — the
// caller of InvokeSkill sees FleetDispatchError, never a success.
func dispatchFleetTask(ctx context.Context, src SkillSource, p FleetProfile, selectedBy, task string) (json.RawMessage, error) {
	res, err := conductorFleetClient(src).DispatchFleetTask(ctx, p, task)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"profile":             p.Name,
		"profile_selected_by": selectedBy,
		"status":              res.Status,
		"files_changed":       res.FilesChanged,
		"cost_known":          res.CostUSD != nil,
		"scope":               "gateway-key",
	}
	if res.CostUSD != nil {
		payload["cost_usd"] = *res.CostUSD
	} else {
		payload["cost_usd"] = nil
		payload["cost_note"] = "the fleet did not report a cost — it is unknown, never $0"
	}
	if res.FilesChanged == nil {
		payload["files_changed"] = []string{}
	}
	caller, ok := CallerFromContext(ctx)
	if ok && caller.Kind == CallerLocalOperator {
		payload["scope"] = "local-operator"
	} else if ok {
		payload["scoped_to_key"] = caller.KeyID
	}
	return marshalSkill(payload)
}

// skillConductor is the conductor skill: it accepts a coding task
// (args.task, required), selects a fleet profile (args.profile,
// optional — named, or the first configured profile), dispatches
// the task to the external fleet through the real fleet client,
// and returns the fleet's own status, files changed and cost. It
// fails closed without a caller, like every other skill.
func skillConductor(ctx context.Context, src SkillSource, args json.RawMessage) (json.RawMessage, error) {
	argv, err := skillArgsObject(args)
	if err != nil {
		return nil, err
	}
	if _, ok := CallerFromContext(ctx); !ok {
		return nil, errors.New("a2a: caller identity required — skills run only for an authenticated caller")
	}
	task, errMsg := reqSkillStringArg(argv, "task")
	if errMsg != "" {
		return nil, errors.New(errMsg)
	}
	supplied, errMsg := optSkillStringArg(argv, "profile")
	if errMsg != "" {
		return nil, errors.New(errMsg)
	}
	profiles, err := conductorProfiles(src)
	if err != nil {
		return nil, err
	}
	p, selectedBy, err := selectFleetProfile(profiles, supplied)
	if err != nil {
		return nil, err
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("unavailable: %w", err)
	}
	return dispatchFleetTask(ctx, src, p, selectedBy, task)
}

// skillConductorProfileBound is the per-profile bound dispatch: it
// exists ONLY for configured profiles (the profile name is the
// skill id's suffix), so invoking "conductor-cli-heavy" cannot
// reach any profile but "heavy". A suffix naming no configured
// profile is an unknown-skill error, exactly like the static
// registry's misses.
func skillConductorProfileBound(ctx context.Context, src SkillSource, name string, args json.RawMessage) (json.RawMessage, error) {
	profiles, err := conductorProfiles(src)
	if err != nil {
		return nil, err
	}
	bound := strings.TrimPrefix(name, conductorSkillPrefix)
	if bound == "" {
		return nil, fmt.Errorf("a2a: unknown skill %q", name)
	}
	for _, p := range profiles {
		if p.Name == bound {
			argv, err := skillArgsObject(args)
			if err != nil {
				return nil, err
			}
			if _, ok := CallerFromContext(ctx); !ok {
				return nil, errors.New("a2a: caller identity required — skills run only for an authenticated caller")
			}
			task, errMsg := reqSkillStringArg(argv, "task")
			if errMsg != "" {
				return nil, errors.New(errMsg)
			}
			if err := p.Validate(); err != nil {
				return nil, fmt.Errorf("unavailable: %w", err)
			}
			return dispatchFleetTask(ctx, src, p, "bound-profile", task)
		}
	}
	return nil, fmt.Errorf("a2a: unknown skill %q — no fleet profile named %q is configured", name, bound)
}

// conductorProfileDescriptor is the agent-card descriptor for one
// bound per-profile skill. It names the profile and nothing else:
// no endpoint and never the token.
func conductorProfileDescriptor(p FleetProfile) SkillDescriptor {
	return SkillDescriptor{
		ID:          conductorSkillPrefix + p.Name,
		Name:        "Conductor CLI (" + p.Name + ")",
		Description: fmt.Sprintf("Dispatch a coding task to the external fleet through the %q fleet profile ONLY — this skill is bound to exactly one profile. Reports the fleet's own status, files changed and cost; a fleet failure is reported as an error, never a fabricated success.", p.Name),
		Tags:        []string{"conductor", "fleet"},
	}
}

// conductorProfileDescriptors lists one bound skill descriptor per
// configured profile, in sorted-name order.
func conductorProfileDescriptors(profiles []FleetProfile) []SkillDescriptor {
	out := make([]SkillDescriptor, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, conductorProfileDescriptor(p))
	}
	return out
}

// SkillDescriptorsFor returns the agent-card skill list for a
// source: the static registry (the twelve baseline skills plus the
// conductor) plus ONE conductor-cli-<profile> skill per fleet
// profile the source configures. The agent card must be built from
// this (not the bare SkillDescriptors) whenever the source carries
// fleet profiles, so a configured profile is always invokable. The
// slice is a fresh copy; callers cannot mutate the registry.
func SkillDescriptorsFor(src SkillSource) []SkillDescriptor {
	out := SkillDescriptors()
	if cs, ok := src.(ConductorSource); ok {
		out = append(out, conductorProfileDescriptors(cs.FleetProfiles())...)
	}
	return out
}
