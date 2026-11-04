# Restore the existing theater, not redesign it

User rejected the replacement detail panel and huge green buttons. Restore visual baseline3245d57 ui_dramas.go414-861: theater toolbar,16:9 stage,42px control strip,350px episode drawer,aspect/expand controls,50-item ranges and five-column episode selection. Keep Station stable string IDs and current request generation. No old ladder,prefetch,App source,numeric-ID fallback.

Original WebView code remains, but Station session issuance is not implemented in deployed Go Cloud Hub. Current Station GetStationDramaEpisodes/CreatePlayIntent are explicitly unavailable; public episodes503 reproduced. This is not a client UI malfunction. Restored shell must not claim actual playback or manufacture episode IDs. It shows availability in the original stage/drawer instead of a new detail design.

TDD implementer observed prior directory behind theater and missing default widescreen failures; parent repeated TestStation(Theater|Discovery|Catalog) count5,build ./...,vet ./...,diff check passed. Independent review found low-height overflow; scroll reachability fix required before delivery. Visual PNG for real poster/503 stage checked by parent; old fixture tags shown in that PNG are not current fixed server tags.

Separate server tag fix now merged and deployed932ab2f: shared strict JSON array/simpleCSV decoder across DTO/facets/query. Public malformed tag count55→0, unique clean tags49. No DB rewrite/DDL. Backup /opt/vcp-station/backups/20261104-tagfix-932ab2f; deployed SHA1c9014de0a072da5a08c300f14dad8e79a9d862caa6934c171c739e7f38165c2.

Whole-suite legacy UI/Cloud test failures were recorded in prior verification. Not rerun green. Do not equate restored appearance with successful viewing/auto-next.
