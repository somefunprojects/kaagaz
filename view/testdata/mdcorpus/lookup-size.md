# Lookup size account (2026-11-21, counts checked)

Non-test lines at 8047748: **4,578** (an earlier count of 3,075 omitted goplsclient).
After R49b cuts (editor b48dbf5): **4,017** (from 4,707 incl. lookup/serve; -690 net after the freshness fixes).

| Group | Lines | Buys | Ruling |
|---|---|---|---|
| lookup/front | 957 | one gopls per repo, start on first query, idle stop, per-repo lock, file-change feed | R49, R49a, R53 |
| lookup/goplsclient | 1,659 | LSP client, process group, cancel, name-checked columns | R53, R64a |
| index/lookup (service, finish, types, fakels) | ~850 | one grouped answer, worktree guard, layer named, stale flags | R41, R49(2,3) |
| index/lookup cover.go | ~200 | "N files not searched" (build tags, go.work) | note 17 §5.5 |
| index/lookup ext.go | ~147 | defs in GOROOT / module cache | note 17 §11 |
| lookupwire + wire/lookup.go | ~440 | wire ops fitted to a frame | R41, R65 |
| cmd/kgz lookup, lookup_serve | ~325 | text/JSON output, --show | R65 |

Cut list (R49b: take all, ~760 lines):
- front/scan.go scan + query.go Seq + seq stamp -> index-snapshot hash diff (~145; refs query walks the tree once, not 3x; ~0.9 s/query less on kubernetes). Narrowed promise below.
- Fetch wire op (wire, lookupwire, interface): delete (~75; no dt command calls it).
- Gitignored hit listing (finish.go ignoredHere, staleHit disk read, --ignored, IgnoredHits) -> a count (~90).
- cover.go path list, not_covered_count, workUses, fitLookup branch, footer -> a count (~150).
- wire/lookup.go fitLookup binary search + capHits -> fixed caps (~45).
- overlay version stamps + finish.go overlayDiff (~55; hits in unsaved files still flagged).
- pgroup_* waitMembersGone: kill, do not wait (~75).
- warm-up Symbols + ErrLoading (~80; message "slow" not "loading").
- ext.go GOCACHE reason, registered-worktree check (~40).
- fileSync map (~5).
Kept: index fallback by name (R41), lock (R49a), idle stop (R49), hand-written LSP framing (116 lines).
Pending after cuts: buffer feed ~60-80, cmd-click ~100-150 (generated defs in gitignored files will not be found).
