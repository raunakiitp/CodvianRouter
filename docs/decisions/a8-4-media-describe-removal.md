# A8.4 — dead media-describe code removal (internal/router/describer.go)

## What was removed

`internal/router/describer.go` — the `Engine.Describer()` method and its
`engineDescriber` adapter that implements `modality.MediaDescriber` by running
`DescribeMedia` over `ChatWithChain` (B3-24, :795 follow-up).

## Why it is dead

`Engine.Describer()` is not called by any production code path: no route,
handler, engine entry point, or the modality bridge invokes it. It exists only
in its own test (`TestEngineDescriberDescribe/Transcribe/Error/Nil` in
`internal/router/describer_test.go`), so it is dead code that looks like a
feature. Per the A8.4 scope ("never leave dead code that looks like a feature")
it is removed rather than left unwired.

## What was removed with it

The four `TestEngineDescriber*` test functions in
`internal/router/describer_test.go` that exercised only `Engine.Describer()`.
The live modality code in that file — `ModalityCapabilityFunc`,
`ModalityPoolFunc`, `maybeBridgeModality`, and `Engine.Chat` bridging
(`TestModalityCapabilityFunc`, `TestModalityPoolFunc`,
`TestMaybeBridgeModalityAudioVideo`, `TestEngineChatBridgesAudio`) — is
untouched and still passes. `internal/modality/modality.go` (the `MediaDescriber`
interface + `DescribeMedia`) is not touched (off-limits to this stream) and its
own tests remain green.

## Verified

- `go build ./...` — exit 0.
- `go vet ./...` — clean.
- `go test ./internal/router/...` — green (modality hook + bridge tests pass;
  the four dead `TestEngineDescriber*` tests removed with the dead code).

## Decision

Remove. The modality stream wiring the live bridge can re-add a real
`Engine.Describer()` caller when it connects `DescribeMedia` to a route; until
then an unwired, uncalled implementation with only self-tests is dead code and
does not belong in the tree.
