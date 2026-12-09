// Package modality implements the modality bridges (B3-24,
// PARITY "Modality bridges (vision/audio/video reroute)"): when a
// request carries content in a modality its target model cannot
// serve, the request is rerouted to a model that can — the same
// shape as the sector-typical Vision/Audio/VideoBridge guardrails
// (registry.ts:308-310), which reroute image-bearing requests to
// the fastest available vision-capable model and describe media
// via a capable model for combos.
//
// What this slice builds: request-modality detection, the
// capability check, and the reroute decision + pool pick — plus
// the describe/transcribe machinery (the sector-typical combo
// behaviour): building the describe/transcribe request for a
// capable model, replacing media parts with the returned text,
// a result cache for descriptions, and bridge stats. The
// describe/transcribe TRANSPORT lives behind the MediaDescriber
// interface: this package owns the request shape, the cache and
// the stats; the router owns the upstream call and wires a real
// describer (Engine.Describer, backed by its upstream chat path).
// The live request path is modality-aware too: the router's
// ModalityCapability/ModalityPool hooks report the full
// Vision/Audio/Video record, so audio/video reroute live and
// fail open when unknown, exactly as vision does.
// Audio and video capability now HAS a source: the models.dev
// [modalities] table (the same table vision comes from) lists
// audio/video input, and the sync carries it into
// Model.Audio/AudioKnown and Model.Video/VideoKnown — no
// capability is guessed from a model id.
package modality

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// Modality is one input modality a request can require.
type Modality int

const (
	// Vision is image input (image_url content parts).
	Vision Modality = iota
	// Audio is audio input (input_audio content parts).
	Audio
	// Video is video input (video_url / video content parts).
	Video
)

// Candidate is one pool model the bridge may reroute to.
type Candidate struct {
	ProviderID string
	ModelID    string
	Model      provider.Model
}

// Detect scans message parts for media and returns the required
// modalities, deduped, in Vision/Audio/Video order. Text-only
// requests return nil. Parts the wire layer does not understand
// yet still decode (ContentPart carries the raw type), so a
// client-sent input_audio or video part is detected even though
// no wire converter forwards it today.
func Detect(msgs []provider.Message) []Modality {
	var seen [3]bool
	for _, m := range msgs {
		for _, p := range m.Parts {
			switch p.Type {
			case "image_url":
				seen[Vision] = true
			case "input_audio":
				seen[Audio] = true
			case "video_url", "video":
				seen[Video] = true
			}
		}
	}
	var out []Modality
	for i, s := range seen {
		if s {
			out = append(out, Modality(i))
		}
	}
	return out
}

// Supports reports whether a model serves a modality:
// (supported, known). Vision reads Model.Vision/VisionKnown,
// audio reads Model.Audio/AudioKnown, video reads
// Model.Video/VideoKnown — false with known=false means "never
// reported", never a claim of incapability.
func Supports(m provider.Model, mod Modality) (supported, known bool) {
	switch mod {
	case Vision:
		return m.Vision, m.VisionKnown
	case Audio:
		return m.Audio, m.AudioKnown
	case Video:
		return m.Video, m.VideoKnown
	default:
		return false, false
	}
}

// Decision is the bridge outcome for one request.
type Decision int

const (
	// Direct: the target serves everything required, or nothing
	// required is known to block it — proceed as requested.
	Direct Decision = iota
	// Reroute: the target is confirmed incapable of a required
	// modality and a capable alternative exists in the pool — the
	// whole request (media included) is retargeted at the
	// alternative.
	Reroute
	// Unbridged: the target is confirmed incapable but no pool
	// model serves the blocking modality — proceed unbridged;
	// the upstream refuses honestly, exactly as before.
	Unbridged
	// Describe: the target is confirmed incapable of a required
	// vision/video modality, a pool model confirmed capable of it
	// exists, and operator config enables bridging — the media
	// parts are described or transcribed to text by the capable
	// model and the resulting text-only request is served by the
	// original target. Raw media is never sent to a model without
	// a confirmed capability declaration.
	Describe
	// Transcribe: the audio form of Describe — an input_audio part
	// is transcribed to text by a confirmed audio-capable pool
	// model and the text-only request is served by the original
	// target.
	Transcribe
)

// Decide resolves the bridge for one request: the target model,
// the modalities the request requires, and the candidate pool.
// A target is only ever rerouted away from on a CONFIRMED
// incapability (known && !supported); unknown capability fails
// open. A reroute candidate must be confirmed capable of every
// modality that blocked the target, and confirmed incapable of
// none of the required modalities. The first qualifying pool
// candidate wins — pool order is the ranking.
func Decide(target provider.Model, required []Modality, pool []Candidate) (Decision, Candidate) {
	if len(required) == 0 {
		return Direct, Candidate{}
	}
	var blocked []Modality
	for _, mod := range required {
		ok, known := Supports(target, mod)
		if known && !ok {
			blocked = append(blocked, mod)
		}
	}
	if len(blocked) == 0 {
		return Direct, Candidate{}
	}
	for _, c := range pool {
		if servesAll(c.Model, blocked) && incapableOfNone(c.Model, required) {
			return Reroute, c
		}
	}
	return Unbridged, Candidate{}
}

// Bridge resolves one request's media through the bridge: it
// returns the decision, the candidate model to bridge through,
// and reason strings for the route trace.
//
// When operator config enables bridging for a blocked modality
// and a pool model is confirmed capable of it, the decision is
// Describe or Transcribe: the serving target is kept, the media is
// converted to text first, and only text reaches the target.
// Otherwise the legacy reroute applies: the first pool model
// confirmed capable of every blocked modality (and incapable of
// none required) wins. When neither applies the request stays
// Unbridged — raw media is never forwarded to a model that cannot
// take it, and a partially bridgeable request is not split: it
// stays unbridged rather than bridging some media and sending the
// rest raw.
//
// A forced model (policy.ForcedDescribeCandidate /
// ForcedTranscribeCandidate) is used when set: it must already be
// resolved against the capability hook and confirmed capable of
// the modality, otherwise it is ignored — a pinned model without
// a capability declaration never silently becomes a describer.
func Bridge(target provider.Model, required []Modality, pool []Candidate, policy BridgePolicy) (Decision, Candidate, []string) {
	if len(required) == 0 {
		return Direct, Candidate{}, nil
	}
	var blocked []Modality
	for _, mod := range required {
		if ok, known := Supports(target, mod); known && !ok {
			blocked = append(blocked, mod)
		}
	}
	if len(blocked) == 0 {
		return Direct, Candidate{}, nil
	}

	reasons := make([]string, 0, len(blocked))
	transformed := 0
	var chosen Candidate
	var decision Decision

	for _, mod := range blocked {
		if !modalityEnabled(policy, mod) {
			reasons = append(reasons, mod.String()+": bridging not enabled")
			continue
		}

		// Video: native raw video only to a promotion-allowlisted,
		// confirmed video-capable pool model. Everything else goes
		// through the frame-extraction bridge (frames + contact
		// sheet + audio transcript -> text), decided Describe.
		if mod == Video {
			if native := nativeVideoCandidate(target, required, pool, policy); native != nil {
				chosen = *native
				decision = Reroute
				transformed++
				reasons = append(reasons, "video: native raw video via promotion allowlist")
				continue
			}
			cand := transformCandidate(target, required, mod, pool, policy)
			if cand == nil {
				reasons = append(reasons, "video: no capable model in pool for frame-extraction bridge")
				continue
			}
			chosen = *cand
			decision = Describe
			transformed++
			reasons = append(reasons, "video: frame-extraction bridge (frames + contact sheet + transcript)")
			continue
		}

		cand := transformCandidate(target, required, mod, pool, policy)
		if cand == nil {
			reasons = append(reasons, mod.String()+": no capable model in pool")
			continue
		}
		chosen = *cand
		transformed++
		decision = modDecision(mod)
	}

	if transformed == 0 || transformed != len(blocked) {
		// Fail closed: either nothing can be bridged, or some
		// blocked modality has no capable model — do not leak raw
		// media for the unbridgeable remainder. Fall back to a
		// full reroute when one candidate serves every blocked
		// modality, otherwise stay unbridged.
		for _, c := range pool {
			if servesAll(c.Model, blocked) && incapableOfNone(c.Model, required) {
				return Reroute, c, reasons
			}
		}
		return Unbridged, Candidate{}, reasons
	}

	return decision, chosen, reasons
}

func modalityEnabled(policy BridgePolicy, mod Modality) bool {
	switch mod {
	case Vision:
		return policy.Describe
	case Video:
		return policy.Video
	case Audio:
		return policy.Transcribe
	default:
		return false
	}
}

func modDecision(mod Modality) Decision {
	switch mod {
	case Audio:
		return Transcribe
	default:
		return Describe
	}
}

func transformCandidate(target provider.Model, required []Modality, mod Modality, pool []Candidate, policy BridgePolicy) *Candidate {
	var forced *Candidate
	switch mod {
	case Vision, Video:
		forced = policy.ForcedDescribeCandidate
	case Audio:
		forced = policy.ForcedTranscribeCandidate
	}
	if forced != nil {
		if ok, known := Supports(forced.Model, mod); known && ok {
			return forced
		}
		// Pinned model lacks a confirmed capability declaration:
		// ignore it, never invent the capability.
		return nil
	}
	for _, c := range pool {
		if ok, known := Supports(c.Model, mod); known && ok && incapableOfNone(c.Model, required) {
			return &c
		}
	}
	return nil
}

// videoAllowed reports whether one candidate is on the promotion
// allowlist for raw video playback: a bare model id or a
// "provider/model" entry matches.
func (p BridgePolicy) videoAllowed(c Candidate) bool {
	if len(p.VideoAllowlist) == 0 {
		return false
	}
	for _, entry := range p.VideoAllowlist {
		if entry == c.ModelID || entry == c.ProviderID+"/"+c.ModelID {
			return true
		}
	}
	return false
}

// nativeVideoCandidate returns the first pool model confirmed
// video-capable, incapable of none of the required modalities, and on
// the promotion allowlist: it may receive the clip raw.
func nativeVideoCandidate(target provider.Model, required []Modality, pool []Candidate, policy BridgePolicy) *Candidate {
	for _, c := range pool {
		if !policy.videoAllowed(c) {
			continue
		}
		if ok, known := Supports(c.Model, Video); !known || !ok {
			continue
		}
		if incapableOfNone(c.Model, required) {
			return &c
		}
	}
	return nil
}

// BridgePolicy is the operator's modality bridge configuration:
// which media-to-text transformations are allowed, which models
// are forced for them, and which gateway-key scope a caller must
// hold to use the bridge.
type BridgePolicy struct {
	// Describe enables picture/video -> text bridging (Describe
	// outcome). Disabled means picture/video input to a confirmed
	// incapable target stays unbridged or reroutes as before.
	Describe bool
	// Transcribe enables audio -> text bridging (Transcribe
	// outcome).
	Transcribe bool
	// Video enables the video bridge (extraction, contact sheet,
	// drilldown) outcome for video input.
	Video bool
	// VideoAllowlist lists the models/endpoints promoted to receive
	// raw video natively, as bare model ids or "provider/model"
	// entries. Empty (default): nothing is promoted, so every video
	// the target cannot serve natively is routed through the
	// frame-extraction bridge — bridge for everything.
	VideoAllowlist []string
	// ForcedDescribeCandidate pins the model used for describe:
	// resolved by the router from the operator-configured model +
	// provider and checked against the capability declaration.
	ForcedDescribeCandidate *Candidate
	// ForcedTranscribeCandidate pins the model used for
	// transcription, same discipline.
	ForcedTranscribeCandidate *Candidate
	// Scope is the gateway-key scope required to use the bridge
	// ("bridge"). Empty means no scope gate. The router enforces
	// it per request; a key without the scope gets the unbridged
	// path instead of a silent bridge.
	Scope string
}

// servesAll reports whether a model is confirmed capable of every
// listed modality.
func servesAll(m provider.Model, mods []Modality) bool {
	for _, mod := range mods {
		ok, known := Supports(m, mod)
		if !known || !ok {
			return false
		}
	}
	return true
}

// incapableOfNone reports whether a model is confirmed incapable
// of none of the listed modalities (unknown never disqualifies).
func incapableOfNone(m provider.Model, mods []Modality) bool {
	for _, mod := range mods {
		ok, known := Supports(m, mod)
		if known && !ok {
			return false
		}
	}
	return true
}

// String names the modality for cache keys, stats labels and traces.
func (m Modality) String() string {
	switch m {
	case Vision:
		return "vision"
	case Audio:
		return "audio"
	case Video:
		return "video"
	default:
		return "unknown"
	}
}

// mediaNoun is the label used when a media part is replaced by
// text: "[Image description: ...]", "[Audio transcript: ...]",
// "[Video description: ...]".
func (m Modality) mediaNoun() string {
	switch m {
	case Vision:
		return "Image description"
	case Audio:
		return "Audio transcript"
	case Video:
		return "Video description"
	default:
		return "Media description"
	}
}

// isMediaPart reports whether part carries media of the given modality.
func isMediaPart(p provider.ContentPart, mod Modality) bool {
	switch mod {
	case Vision:
		return p.Type == "image_url"
	case Audio:
		return p.Type == "input_audio"
	case Video:
		return p.Type == "video_url" || p.Type == "video"
	default:
		return false
	}
}

// IsMediaPart is the exported form of isMediaPart: the router uses it to
// locate the media parts of one modality in a request.
func IsMediaPart(p provider.ContentPart, mod Modality) bool {
	return isMediaPart(p, mod)
}

// DescribePrompt is the instruction sent to a capable model with
// the media parts: describe what the media shows (vision/video)
// or transcribe it exactly (audio). The reply is text only — the
// caller replaces the media parts with it.
func DescribePrompt(mod Modality) string {
	switch mod {
	case Audio:
		return "Transcribe the audio exactly, word for word. Reply with the transcript only, no preamble."
	case Video:
		return "Describe this video in detail: what it shows, any text or speech in it, and anything else a reader of the conversation would need. Reply with the description only, no preamble."
	default:
		return "Describe this image in detail: what it shows, any text visible in it, and anything else a reader of the conversation would need. Reply with the description only, no preamble."
	}
}

// describeMaxTokens bounds one describe/transcribe reply: a
// description is short by construction; a transcript may run long.
func describeMaxTokens(mod Modality) int {
	if mod == Audio {
		return 4096
	}
	return 1024
}

// BuildDescribeRequest builds the chat request that asks modelID
// (a model confirmed capable of mod) to describe/transcribe the
// given media parts: the parts verbatim, plus the instruction as
// a trailing text part. Temperature 0 keeps the text as
// deterministic as the model allows.
func BuildDescribeRequest(modelID string, parts []provider.ContentPart, mod Modality) provider.ChatRequest {
	parts = append(append([]provider.ContentPart{}, parts...), provider.ContentPart{Type: "text", Text: DescribePrompt(mod)})
	return provider.ChatRequest{
		Model:       modelID,
		Messages:    []provider.Message{{Role: "user", Parts: parts}},
		MaxTokens:   describeMaxTokens(mod),
		Temperature: 0,
	}
}

// Description is one media part's text replacement: the part at
// (MsgIdx, PartIdx) becomes a text part carrying Text.
type Description struct {
	MsgIdx  int
	PartIdx int
	Text    string
}

// ReplaceMedia swaps each described media part for a text part
// carrying its description ("[Image description: ...]",
// "[Audio transcript: ...]"). The input messages are never
// mutated: the returned slice is a copy. Descriptions naming a
// part that is not a media part of mod, or an out-of-range
// position, are ignored.
func ReplaceMedia(msgs []provider.Message, mod Modality, descs []Description) []provider.Message {
	out := make([]provider.Message, len(msgs))
	for i, m := range msgs {
		out[i] = m
		out[i].Parts = append([]provider.ContentPart{}, m.Parts...)
	}
	byPos := make(map[[2]int]string, len(descs))
	for _, d := range descs {
		byPos[[2]int{d.MsgIdx, d.PartIdx}] = d.Text
	}
	for i := range out {
		for j := range out[i].Parts {
			text, ok := byPos[[2]int{i, j}]
			if !ok || !isMediaPart(out[i].Parts[j], mod) {
				continue
			}
			out[i].Parts[j] = provider.ContentPart{Type: "text", Text: fmt.Sprintf("[%s: %s]", mod.mediaNoun(), text)}
		}
	}
	return out
}

// DefaultCacheMaxEntries and DefaultCacheTTL bound a bridge
// description cache: descriptions are small text, so a few
// hundred entries cover a session; entries older than the TTL
// are re-described (a model upgrade may describe better).
const (
	DefaultCacheMaxEntries = 512
	DefaultCacheTTL        = time.Hour
)

// Cache is a content-hash-keyed store of describe/transcribe
// results: the same image described twice costs one upstream
// call. Keys come from CacheKey; entries expire after the TTL
// and the oldest entry is evicted past the cap. Safe for
// concurrent use.
type Cache struct {
	mu         sync.Mutex
	entries    map[string]cacheEntry
	seq        uint64
	maxEntries int
	ttl        time.Duration
}

type cacheEntry struct {
	text    string
	modelID string
	at      time.Time
	seq     uint64
}

// NewCache builds a bridge cache; non-positive maxEntries/TTL
// take the defaults.
func NewCache(maxEntries int, ttl time.Duration) *Cache {
	if maxEntries <= 0 {
		maxEntries = DefaultCacheMaxEntries
	}
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	return &Cache{entries: make(map[string]cacheEntry), maxEntries: maxEntries, ttl: ttl}
}

// Get returns a cached description, or false on a miss or an
// expired entry (expired entries are dropped).
func (c *Cache) Get(key string) (string, bool) {
	if c == nil || key == "" {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || time.Since(e.at) > c.ttl {
		delete(c.entries, key)
		return "", false
	}
	return e.text, true
}

// Put stores a description under key, evicting the oldest entry
// past the cap.
func (c *Cache) Put(key, text, modelID string) {
	if c == nil || key == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= c.maxEntries {
		var oldest string
		oldestSeq := ^uint64(0)
		for k, e := range c.entries {
			if e.seq < oldestSeq {
				oldestSeq, oldest = e.seq, k
			}
		}
		delete(c.entries, oldest)
	}
	c.seq++
	c.entries[key] = cacheEntry{text: text, modelID: modelID, at: time.Now(), seq: c.seq}
}

// Len reports the live entry count.
func (c *Cache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// CacheKey derives the cache key for one media part: the modality
// plus a hash of the part's distinguishing payload. Only image
// parts carry a payload today (ImageURL.URL); audio and video
// parts have no payload field in wire.ContentPart, so they return
// no key — two different clips must never share one. Callers
// skip the cache for such parts (always describe, never store).
func CacheKey(mod Modality, part provider.ContentPart) (string, bool) {
	if mod != Vision || part.Type != "image_url" || part.ImageURL == nil || part.ImageURL.URL == "" {
		return "", false
	}
	sum := sha256.Sum256([]byte(mod.String() + "\x00" + part.ImageURL.URL))
	return hex.EncodeToString(sum[:]), true
}

// Stats counts bridge outcomes for the dashboard: describe and
// transcribe attempts, cache hits and misses, and the reroute
// decisions the bridge made. Safe for concurrent use; Snapshot
// is the read shape.
type Stats struct {
	mu       sync.Mutex
	snapshot Snapshot
}

// Snapshot is one read of the bridge stats.
type Snapshot struct {
	DescribesAttempted   int
	DescribesSucceeded   int
	DescribesFailed      int
	TranscribesAttempted int
	TranscribesSucceeded int
	TranscribesFailed    int
	CacheHits            int
	CacheMisses          int
	Direct               int
	Reroute              int
	Unbridged            int
	Describe             int
	Transcribe           int
	VideosExtracted      int
	VideosBridged        int
	VideosNative         int
	STTAttempted         int
	STSucceeded          int
	STFailed             int
}

// RecordDescribe records one describe attempt (vision/video).
func (s *Stats) RecordDescribe(ok bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.DescribesAttempted++
	if ok {
		s.snapshot.DescribesSucceeded++
	} else {
		s.snapshot.DescribesFailed++
	}
}

// RecordTranscribe records one transcribe attempt (audio).
func (s *Stats) RecordTranscribe(ok bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.TranscribesAttempted++
	if ok {
		s.snapshot.TranscribesSucceeded++
	} else {
		s.snapshot.TranscribesFailed++
	}
}

// RecordVideosExtracted records one extraction's frame count.
func (s *Stats) RecordVideosExtracted(n int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.VideosExtracted += n
}

// RecordVideoBridge records one video bridge decision: native=true when
// the clip was granted raw video through the promotion allowlist,
// native=false when it went through the frame-extraction bridge.
func (s *Stats) RecordVideoBridge(native bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if native {
		s.snapshot.VideosNative++
	} else {
		s.snapshot.VideosBridged++
	}
}

// RecordSTT records one audio-track transcription attempt for a video.
func (s *Stats) RecordSTT(ok bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.STTAttempted++
	if ok {
		s.snapshot.STSucceeded++
	} else {
		s.snapshot.STFailed++
	}
}

// RecordCacheHit records one description served from the cache.
func (s *Stats) RecordCacheHit() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.CacheHits++
}

// RecordCacheMiss records one description that missed the cache.
func (s *Stats) RecordCacheMiss() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.CacheMisses++
}

// RecordDecision records one bridge decision.
func (s *Stats) RecordDecision(d Decision) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch d {
	case Direct:
		s.snapshot.Direct++
	case Reroute:
		s.snapshot.Reroute++
	case Unbridged:
		s.snapshot.Unbridged++
	case Describe:
		s.snapshot.Describe++
	case Transcribe:
		s.snapshot.Transcribe++
	}
}

// Snapshot returns the current counts.
func (s *Stats) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshot
}

// MediaDescriber executes one describe/transcribe call against a
// capable model: it sends req (built by BuildDescribeRequest) and
// returns the model's reply text. The modality package owns the
// request shape, the cache and the stats; the implementation owns
// the transport (the router wires a real describer backed by its
// upstream chat path).
type MediaDescriber interface {
	// Describe asks model to describe the media in req.
	Describe(ctx context.Context, model Candidate, req provider.ChatRequest) (string, error)
	// Transcribe asks model to transcribe the audio in req.
	Transcribe(ctx context.Context, model Candidate, req provider.ChatRequest) (string, error)
}

// mediaPart is one media part's location in a message list.
type mediaPart struct {
	msgIdx  int
	partIdx int
	part    provider.ContentPart
}

// collectMediaParts lists the parts of one modality across all messages.
func collectMediaParts(msgs []provider.Message, mod Modality) []mediaPart {
	var out []mediaPart
	for i, m := range msgs {
		for j, p := range m.Parts {
			if isMediaPart(p, mod) {
				out = append(out, mediaPart{msgIdx: i, partIdx: j, part: p})
			}
		}
	}
	return out
}

// DescribeMedia replaces the media parts of one modality in msgs
// with text produced by a capable model: each part is described
// (vision/video) or transcribed (audio) by model, consulting the
// cache first and recording stats. Parts already cached are never
// re-sent. On any describer error it returns the original
// messages and the error — the caller keeps the request unbridged
// rather than sending a half-described one. A nil cache disables
// caching; a nil stats disables recording; a nil describer is an
// error.
func DescribeMedia(ctx context.Context, d MediaDescriber, cache *Cache, stats *Stats, model Candidate, mod Modality, msgs []provider.Message) ([]provider.Message, int, error) {
	if d == nil {
		return msgs, 0, fmt.Errorf("modality: no describer wired")
	}
	parts := collectMediaParts(msgs, mod)
	if len(parts) == 0 {
		return msgs, 0, nil
	}
	verb := "describe"
	if mod == Audio {
		verb = "transcribe"
	}
	descs := make([]Description, 0, len(parts))
	for _, mp := range parts {
		key, keyed := CacheKey(mod, mp.part)
		if keyed && cache != nil {
			if text, ok := cache.Get(key); ok {
				stats.RecordCacheHit()
				descs = append(descs, Description{MsgIdx: mp.msgIdx, PartIdx: mp.partIdx, Text: text})
				continue
			}
		}
		stats.RecordCacheMiss()
		req := BuildDescribeRequest(model.ModelID, []provider.ContentPart{mp.part}, mod)
		var text string
		var err error
		if mod == Audio {
			text, err = d.Transcribe(ctx, model, req)
		} else {
			text, err = d.Describe(ctx, model, req)
		}
		if err != nil {
			if mod == Audio {
				stats.RecordTranscribe(false)
			} else {
				stats.RecordDescribe(false)
			}
			return msgs, 0, fmt.Errorf("modality: %s %s: %w", verb, mod, err)
		}
		if strings.TrimSpace(text) == "" {
			if mod == Audio {
				stats.RecordTranscribe(false)
			} else {
				stats.RecordDescribe(false)
			}
			return msgs, 0, fmt.Errorf("modality: %s %s: empty reply", verb, mod)
		}
		if mod == Audio {
			stats.RecordTranscribe(true)
		} else {
			stats.RecordDescribe(true)
		}
		if keyed && cache != nil {
			cache.Put(key, text, model.ModelID)
		}
		descs = append(descs, Description{MsgIdx: mp.msgIdx, PartIdx: mp.partIdx, Text: text})
	}
	return ReplaceMedia(msgs, mod, descs), len(descs), nil
}

// TranscribeFunc transcribes one media part's payload through the same
// engine as POST /v1/audio/transcriptions and returns the transcript text.
type TranscribeFunc func(ctx context.Context, part provider.ContentPart, payload MediaPayloadEntry) (string, error)

// DescribeFramesFunc returns one video part's frame description from the
// G27 video bridge: frame extraction plus vision describe of the frames.
type DescribeFramesFunc func(ctx context.Context, part provider.ContentPart, payload MediaPayloadEntry) (string, error)

// MediaPayloadEntry is one media part's payload the wire does not carry:
// input_audio base64 data (+ format) or a video_url/video URL.
type MediaPayloadEntry = provider.MediaPayloadEntry

// TranscribeMedia is the chat-path in-pipeline transcribe step: each media
// part of mod in msgs that carries a payload is transcribed and replaced
// with a text part carrying the transcript ("[Audio transcript: ...]");
// video parts additionally keep the frame description from the G27 video
// bridge alongside the transcript
// ("[Audio transcript: ...] [Video description: ...]").
// msgs is never mutated: the returned slice is a copy. The caller must have
// verified every transformed part carries a payload; parts without one are
// left untouched, so a transform is only ever applied to genuine media
// bytes — never an invented transcript. On any transcribe or describe error
// it returns the original messages and the error: fail closed, never
// half-bridged.
func TranscribeMedia(ctx context.Context, stats *Stats, mod Modality, msgs []provider.Message, payloads map[[2]int]MediaPayloadEntry,
	transcribe TranscribeFunc, describeFrames DescribeFramesFunc) ([]provider.Message, int, error) {
	if len(msgs) == 0 {
		return msgs, 0, nil
	}
	out := make([]provider.Message, len(msgs))
	for i, m := range msgs {
		out[i] = m
		out[i].Parts = append([]provider.ContentPart{}, m.Parts...)
	}
	n := 0
	for i := range out {
		for j := range out[i].Parts {
			p := out[i].Parts[j]
			if !isMediaPart(p, mod) {
				continue
			}
			payload, ok := payloads[[2]int{i, j}]
			if !ok {
				continue
			}
			tr, err := transcribe(ctx, p, payload)
			if err != nil {
				stats.RecordTranscribe(false)
				return msgs, 0, fmt.Errorf("modality: transcribe %s: %w", mod, err)
			}
			if strings.TrimSpace(tr) == "" {
				stats.RecordTranscribe(false)
				return msgs, 0, fmt.Errorf("modality: transcribe %s: empty reply", mod)
			}
			stats.RecordTranscribe(true)
			text := fmt.Sprintf("[%s: %s]", Audio.mediaNoun(), tr)
			if mod == Video {
				fd, err := describeFrames(ctx, p, payload)
				if err != nil {
					stats.RecordDescribe(false)
					return msgs, 0, fmt.Errorf("modality: transcribe %s: %w", mod, err)
				}
				stats.RecordDescribe(true)
				if fd != "" {
					text += " " + fmt.Sprintf("[%s: %s]", mod.mediaNoun(), fd)
				}
			}
			out[i].Parts[j] = provider.ContentPart{Type: "text", Text: text}
			n++
		}
	}
	return out, n, nil
}
