# FlashMusic selector-only origin adapter report

## Scope and baseline

- Worktree: `D:/vcp-wt/gpt-flashmusic-remediation-20261103`, branch `wt/gpt-flashmusic-remediation-20261103`, HEAD/base `ea7cf98`.
- Read `D:/vcp/.superpowers/sdd/plan-session_51ccedd59f07808db0ca29ef15f101a8/task-origin-http-seam-brief.md` and the current VCP contracts at `D:/vcp` HEAD `00f0607`, notably `backend/internal/handlers/origin_http.go`, `backend/internal/cloud/viewer/origin_session.go`, `backend/internal/services/origin_authority_loader.go`, and `backend/pkg/edgemedia/origin_session_proof.go`.
- The referenced older HTTP seam brief described complete intents; current handlers accept selectors. The current selector-only wire contract and this task's scope take precedence. No VCP/server files changed.
- Existing untracked `.tmp`, docs and `internal/app` acceptance files were present before this task and left untouched.

## Files delivered

1. `internal/vcp/station_origin.go`: bounded DTOs, Station origin HTTP adapter, and fail-closed device proof interface.
2. `internal/vcp/station_origin_test.go`: controlled TLS HTTP integration and negative tests.
3. `internal/vcp/station_origin_i1_test.go`: independent I1 envelope/message/Unicode TLS regressions.
4. This requested report.

No `internal/app`, UI/layout, `D:/vcp/ui`, WebView/player code, dependencies, settings, configuration or production assembly changes. No commit, merge, push, packaging or live endpoint requests.

## Client APIs and wire contract

- `(*StationAdapter).BeginOrigin(ctx, token, selector, nonce)` POSTs `/v1/origin/challenge` with exactly `{selector, nonce}`. The selector has only `operatorId`, `cloudDramaId`, `episodeId`, `actionId`, `deviceId`. It accepts the server's **raw** `OriginChallengeResponse`, not a generic API envelope.
- `(*StationAdapter).CreateOriginSession(ctx, token, selector, challenge, provider)` obtains a proof through `OriginDeviceProofProvider`, then POSTs `/v1/origin/session` with exactly `{challengeId, proof, selector}`. It parses the server's `{code, data, message}` envelope into opaque session identity/window/asset/profile/route only.
- Server-supplied complete intent fields are response-only DTOs and cannot enter either request body. `contentKeyId` is accepted as an identifier; raw CK, key envelopes and media URLs are not part of the response contract.
- Both calls reuse the Station adapter's configured trusted origin/client. They additionally require HTTPS even when Station's HTTP-loopback test option is enabled. They use bearer authentication and operator header, no query parameters, no redirects/retries/fallback, bounded timeouts/body reads, exact success status, JSON content type, exact no-store, and no Content-Range.
- Parsing reuses Station's recursive duplicate/canonical-name/unknown/trailing JSON checks with concrete DTOs, followed by bounded origin protocol/reference/hash/base64/counter/time/selector/currentness validation. Birth now requires the exact `code`, `data`, and `message` envelope fields, with non-null `code`, `data`, and `message`. Before any DTO conversion, origin responses run a local Unicode scalar-escape validator pinned to VCP's audited `sessionJSONUnicodeValid` implementation at backend commit `00f06079ed3f618fbdbb803ec7fec6529f57c2d5`; invalid UTF-8 and unpaired high/low surrogates fail closed, paired surrogates and literal escaped text remain accepted. Invalid responses return no partial values or remote response/error bodies.
- Credentials, proof, challenge and session are caller-owned memory only; there is no persistence/cache/logging or player capability. The serialized proof buffer is cleared after use. Go strings/HTTP internals do not provide a general secure-erasure guarantee.

## Crypto/provider boundary

FlashMusic's module has no dependency on VCP's reviewed `edgemedia` origin crypto implementation. No crypto was handwritten and no dependency was added. `OriginDeviceProofProvider` is an interface only; absent and typed-nil providers return `ErrOriginDeviceProofUnavailable` before any HTTP request. Provider errors, malformed/mismatched proofs and canceled contexts also fail closed without dispatch.

A future production provider must use the reviewed VCP helper and independently authenticated expected authority, principal/device metadata and the initiated nonce, not derive expected authority by copying the challenge response. Structural DTO parsing here does not perform HPKE/signature verification or grant playback authorization. Test-only proof providers do not claim cryptographic validity. There is no production proof provider, session resource integration, key retrieval, playback enablement or route mounting in this task.

## Contract discrepancy found and corrected

The first client draft incorrectly required the born session ID to equal `intent.sessionId`. Coordinator review identified the mismatch; inspection confirmed VCP `ConsumeOriginProofAndCreateSession` allocates `uuid.NewString()` for the born session (`origin_session.go:334`), independently of the intent ID.

The TLS success fixture now uses `intent.sessionId = session-1` and returned `sessionId = born-session-2`. This regression was observed RED before correction and then GREEN. The client requires a strict opaque returned reference rather than equality with the pre-birth intent. The authenticated POST response is checked against the initiated asset/profile/origin route and a current nonempty window whose start is not before the intent start and whose expiry cannot exceed the original challenge, principal or intent expiry. Invalid opaque IDs, asset/profile drift, expired/future windows and out-of-bounds windows remain rejected.

## TDD evidence

Baseline:

- `go -C D:/vcp-wt/gpt-flashmusic-remediation-20261103 test -p 2 ./internal/vcp` — PASS before changes.

Initial RED:

- `go -C D:/vcp-wt/gpt-flashmusic-remediation-20261103 test -p 2 ./internal/vcp -run '^TestStationOrigin' -count=1` — exit 1, missing origin API/DTO symbols.
- After adding DTO/API stubs, the same command — exit 1 with behavioral failures: valid contentKeyId challenge rejected, expected HTTP calls absent, missing-provider sentinel absent, and cancellation lost. No production HTTP implementation existed at that stage.

GREEN:

- The same origin command — PASS after implementation, and PASS again after the session-ID correction.
- Fresh-ID correction RED: `go -C D:/vcp-wt/gpt-flashmusic-remediation-20261103 test -p 2 ./internal/vcp -run '^TestStationOrigin(SelectorChallengeAndBirth|SessionRejectsUnsafeResponses)$' -count=1` — exit 1, `TestStationOriginSelectorChallengeAndBirth` rejected valid fresh born ID. After correction the origin suite passed.
- I1 RED: `go -C D:/vcp-wt/gpt-flashmusic-remediation-20261103 test -p 2 ./internal/vcp -run '^TestStationOrigin(BirthEnvelopeStrictMessageAndUnicode|ChallengeRejectsUnsafeResponses|SessionRejectsUnsafeResponses)$' -count=1` — exit 1; missing/null message and unpaired high/low surrogate cases were accepted before the strict envelope/Unicode fix.
- I1 GREEN: the same focused command — PASS after the fix. Independent regressions cover missing/null message, null/missing data/code, unknown/duplicate fields, invalid UTF-8, unpaired high/low surrogates, paired valid surrogate acceptance, and literal escaped `\\ud800` text acceptance. Missing/null codec/profile challenge cases are isolated from unknown-field checks.

Coverage includes exact selector-only outbound bodies and auth headers, legitimate contentKeyId acceptance, missing/null key IDs, duplicate/alias/unknown/trailing/oversized responses, wrong selector/nonce/route/protocol, invalid counters/digests/encryption envelope shapes, non-2xx and redirects, missing/duplicate unsafe response headers, missing/typed-nil/error device providers, malformed/mismatched proofs, canceled/invalid inputs, and cancellation during live response body reads. Controlled TLS servers are sequential; no external network is used by the new tests.

## Verification

All Go commands used package concurrency `-p 2`; no module/dependency changes were required. Read the machine resource guidance: its named fixed recipes cover other products/tasks, not this FlashMusic Go adapter. No wrapper enforcement is claimed.

- `go test -p 2 ./internal/vcp -count=5` — PASS after I1 correction (11.017s).
- `go build -p 2 ./...` — PASS after final implementation; no root binary or package artifact produced.
- `go vet -p 2 ./...` — PASS after final implementation.
- New Go files formatted with gofmt; whitespace checks passed (Git warns LF will become CRLF according to the checkout's normal configuration).
- Full `go test -p 2 ./... -timeout=120s` — FAIL in existing `internal/app` tests, matching the previously documented baseline in `docs/evidence/2026-11-05-station-play-controller.zh-CN.md`: `TestAccountMenu`, `TestAccountMenuOpensOwnPage`, `TestSearchKinds`, `TestSearchHistoryChoice`, `TestSuggestionOpensPage`, `TestPodcastsTabLoads`, `TestNotchGreetsOnce`, `TestNotchGreetingKeptUnderPointer`, `TestLastStretch`, `TestAddSongToPlaylist`, `TestRemoveSongFromPlaylist`; `TestCreatePlaylist` timed out at the two-minute package timeout. Other tested packages, including `internal/vcp`, passed. Final log: `.tmp/flashmusic-origin-full-tests-final.log`. This is not a claim of a green whole-repository suite.

Final review: parent-coordinator independent C0/I1 review was applied. C0 caught the fresh born-session ID contract mismatch; the regression was run RED→GREEN. I1 caught non-exact birth envelope fields and pre-DTO Unicode repair; focused regressions were run RED→GREEN. Production playback/crypto integration is deliberately unavailable, not deferred implementation within this bounded task. No UI cleanup or unrelated baseline test repair was attempted.
