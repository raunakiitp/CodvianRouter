# Dashboard Vision/Audio/Video tabs: not built (recorded decision)

Date: 2026-12-02. Area A8.3.

The master prompt offered "build the tabs (wired to a real settings endpoint)
or record an honest decision against them — a 501 is not a feature."

There is no live modality-bridge settings surface to drive such a tab: the
bridge policy is loaded once from the config file at startup (operator-edited
`bridges` block), not a runtime-settable store, and the bridge genuinely
refuses audio/video chat-path transforms (see
`a8-4-chat-bridge-honest-refusal`). Building dashboard tabs that a 501 answers
to would be a success-looking fake.

The `GET/PATCH /api/settings/modality` route answers 501 `feature_unavailable`
honestly (`internal/server/unavailable_routes.go:92-93`): it names the gap and
does nothing, exactly as before. Decision: do not build the tabs in this area.
If an operator-facing runtime bridge-settings surface is added later, the tabs
belong on that surface — not on a 501.
