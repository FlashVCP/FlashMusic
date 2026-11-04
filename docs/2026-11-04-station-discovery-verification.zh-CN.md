# FlashMusic Station discovery verification

2026-11-04. This candidate replaces the old numeric-ID theater, ladder URL builder, prefetch and automatic-next title handler. Default entry always Station. No production playback or old source fallback.

Native catalog: dark poster cards, categories/tags, server-wide search and recent/featured/title sort, detail and real episode metadata request/retry. Play button explains unavailable authorization, does not mint tickets or launch WebView. Featured is operational selection only, never fake heat/score; no acquisition or imported-file counts. UI uses existing coverPoster/artCache. New poster namespace exact allowlist open.flashvcp.org,p6-novel.byteimg.com,p3-novel.byteimg.com; HTTPS443, no redirect/credentials/proxy/private DNS, bounded image bytes/dimensions. Real public catalog established p3/p6 sources; no broader wildcard.

New API contract: Station list category/tag/search/sort; facets categories/tags/sorts + heatRankingAvailable=false. Independent list/facets/episode request generations; selection/filter resets scroll so details visible. Runes aligned with service category/tag128,search200. Missing episode provider remains clear unavailable; no synthetic episode IDs.

TDD: observed undefined new APIs/state RED, then GREEN. Independent review identified actual production cover rejection, byte/rune mismatch and offscreen detail; regression fixes passed before delivery. Real 5-poster render at .tmp/station-discovery-frames/station-discovery-real-posters.png checked for visible covers/buttons; ordinary recent list not labeled as rank.

Verified by parent again:
- GOFLAGS=-p=2 go test ./internal/app -run 'TestStation(Catalog|Discovery)' -count=5
- GOFLAGS=-p=2 go test ./internal/vcp -run TestStation -count=1
- GOFLAGS=-p=2 go build ./...
- GOFLAGS=-p=2 go vet ./...
- git diff --check

Whole internal suite still has pre-existing TestAccountMenu,TestAccountMenuOpensOwnPage,TestSearchKinds,TestSearchHistoryChoice,TestSuggestionOpensPage,TestPodcastsTabLoads,TestNotchGreetsOnce,TestNotchGreetingKeptUnderPointer,TestLastStretch,TestAddSongToPlaylist,TestRemoveSongFromPlaylist failures; TestCreatePlaylist native-window wait timed out. Full log .tmp/station-discovery-bounded-suite.log. These are reported, not reclassified as passing. No unrelated UI fixes included.

Scope excludes production audience/session/entitlement/device/publication runtime integration and auto-next. No claim that complete viewing works. Existing experiments/test fixtures outside this change are not submitted.
