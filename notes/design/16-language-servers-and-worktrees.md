# 16 — Language servers across many worktrees (gopls first)

_The raw measurement data cited as `gopls-measurements/...` (logs, scripts, patches) is not in this repository; the numbers here are its summary._

Status: investigation, 2026-11-20/21. Builds on note 04 (2026-11-18), which still holds; this note
adds kaagaz-sized numbers, a working gopls patch, and the agent front. Nothing is built in kaagaz.
Done level: measured by agents, spot-checked by the manager (one replay, below), attacked by an
independent agent (findings in §6). Phase 2 (§8–§10, 2026-11-21): the patch was fixed by class over
three review rounds, checked mechanically against stock on go.work, vendor, cgo, generated files,
rename, version-skewed deps, kaagaz and kubernetes. Phase 3 (§8a, 2026-11-21): round 3 was
reviewed, the same class reopened a fourth time, so sharing was **narrowed** (round 4, e7e5ea271);
an opus round and one scoped Fable review found nothing wrong in round 4. Done level for the
patch: independently reviewed. **But the narrowed patch keeps little of the saving (§8a), so
which version to propose upstream is Piyush's call (§10).** Not seen by Piyush.
**Same-path experiment (§13, 2026-11-21): stock gopls, with every worktree mounted at one path
(/work) in its own Linux guest, gets the full patch's saving with no patch.** Built and verified by
one agent; not independently reviewed.
**Decided by Piyush (2026-11-21, R53/R54):** bare Mac default = one stock gopls session per repo
with all worktrees as folders behind our front, idle-folder drop and a memory cap; sandboxed or
Linux harness setups = every session's worktree mounted at the same path, shared GOPLSCACHE, never
a live shared GOCACHE (clone a warm one per guest). The cache-sharing patch stays parked.

Source: x/tools @ 7594d6f (2026-11-20) in `refs/tools`. Prototype on branch `wt-share` there
(commit 083b7f01f, `gopls-measurements/wt-share-2026-11-21/wt-share.diff`). **Final head:
branch `wt-share-2` in `refs/tools-wt2`, e7e5ea271** (binary `refs/bin/gopls-wt2r4`); round 3,
the last version that shares diagnostics and analysis, is 222211b58 (`gopls-wt2r3`).
Machine: darwin/arm64, 12 cores, 24 GB, shared with other agents (load 3–40), so CPU seconds and
macOS phys_footprint are the trusted numbers, not wall time or `ps` RSS.

## TL;DR

**Goal (scope as changed 2026-11-21):** precise Go features in all N worktrees, for the editor and
for agents, at roughly the cost of one.

**Recommendation: one gopls process per repo, with one session that holds every worktree as a
workspace folder. Put a thin front of ours in front of it, and upstream a patch that makes
gopls's disk cache relocatable across worktrees.** Options (iv) "drop precision outside the active
worktree" and the stock `-remote` daemon are both out.
**Decided (R53/R54, 2026-11-21; was pending):** stock gopls, one session with all
worktrees as folders, no patch; the cache-sharing patch (§3, §8–§10) is parked as research.
Front rulings of 2026-11-21 (RULINGS.md, "Lookup front rulings") are applied in §4 and §12.

Three numbers decide it (kaagaz, 10 worktrees, cold):
1. **10 processes: 9.7 GB, 48 CPU s. One process with 10 folders: 2.3 GB, 24 s** (3.4 GB, 33 s with a
   file open in every folder). The daemon (`-remote`, one session per client) sits near 10
   processes: 7.2–7.7 GB.
2. **With the round-3 patch, one process with 10 folders: 1.0 GB, 8.5 s.** That is the cost of
   one worktree (0.97 GB, 5.8 s). **The final, narrowed patch (round 4) does not get this: 2.3 GB,
   19 s, about stock** (§8a).
3. **A new worktree whose content another worktree already loaded:** kubernetes, stock 49 s CPU /
   6.1 GB / +232 MB cache; round 3 5.8 s / 0.8 GB / +0; **round 4 38 s / 6.1 GB / +40 MB**.
   Agents create worktrees all the time, so this is the cost that grows with use.

The one-process-per-repo front stands on number 1 alone. The patch's big win needs sharing
diagnostics and analysis results, and that is exactly the part whose safety rests on a text
heuristic that broke four times (§8a, §10).

What gopls already shares in one process, stock: dependencies (GOROOT, module cache) in the disk
cache and its 100 MB in-memory front, goimports state, the runtime. Duplicated per worktree view:
the workspace packages' type-check results and cache entries (keyed by absolute path), and the
parse cache, about 77 MB live heap per extra view while cold, 13 MB once warm.

## 1. Numbers

kaagaz (~800 Go files, one module plus gioui). Query: references to `view.ItemID` (110–111 hits).
Medians of 3; footprint = phys_footprint MB after the server settled.

| Setup | Worktrees | CPU s | Footprint MB | Disk cache MB | First references, last worktree |
|---|---|---|---|---|---|
| One process per worktree, stock | 1 | 6.1 | 930–1136 | 18 | 3.2 s |
| | 3 | 15.6 | 2775 | 31 | 3.0 s |
| | 10 | 47.8 | 9658 | 72 | 7.2 s |
| Daemon `-remote`, stock (10 forwarders, 34 MB each, included) | 3 | 15.6 | 2285 | 30 | 1.6 s |
| | 10 | 45.0 | 7201 | 69 | 8.6 s |
| One process, N folders, stock | 3 | 9.2 | 1301 | 30 | 1.3 s |
| | 10 | 23.8 | 2269 | 68 | 1.9 s |
| same, a file open in every folder | 10 | 32.8 | 3414 | 70 | 2.6 s |
| **One process, N folders, patched** | 3 | 6.4 | 926 | 18 | 1.4 s |
| | **10** | **8.5** | **1022** | **18** | 2.0 s |
| same, a file open in every folder | 10 | 9.3 | 1064 | 18 | 2.5 s |
| One process, N folders, warm restart (stock / patched) | 10 | 3.0 / 2.3 | 527 / 531 | +0 | 1.4 s |
| New worktree, cache warm from another, fresh process: stock | 1 | 2.4 | 725 | +5.8 | 0.74 s |
| same, patched | 1 | **0.64** | **214** | **+0** | 0.35 s |
| References latency once settled | – | – | – | – | 0.01–0.1 s |

Other measured facts:
- **Restart after a cold load is a big free win.** One worktree: 930 MB cold, 218 MB after a warm
  restart. Ten folders: 2.3 GB cold, 0.53 GB warm. The cold peak is freed heap the Go runtime has
  not returned to macOS (HeapIdle 1.2 GB, released 93 MB). Footprint does fall after ~5 min idle
  (935 → 414 MB); `ps` RSS never does, so a governor must read footprint.
- `memoryLimit=300MiB`: −30% memory for 6× CPU. Do not use a low limit.
- A narrow folder with `expandWorkspaceToModule:false` returns incomplete references (46 of 110).
  Do not use it for precision.
- Manager spot check (CLI, fresh process per call, shared GOPLSCACHE, two clones): stock, second
  clone 1.80 user-s and +6 MB cache; patched, second clone 0.86 user-s (same as a warm restart of
  the first) and +0 MB. 110 references, all inside the queried clone, in all six runs.

Raw data: `gopls-measurements/kaagaz-2026-11-20/` (stock, a–f) and
`gopls-measurements/wt-share-2026-11-21/` (patch, heap profiles, correctness check).

## 2. How gopls holds worktrees (code, @7594d6f)

Paths are under `gopls/internal/`. Note 04 §1.1–1.3 is unchanged; four commits since, none in
cache/, filecache/, lsprpc/ or view selection.

- **Object model:** Cache (process) → Session (one per LSP connection) → View (one per folder +
  go.mod/go.work) → Snapshot. N worktrees are always N Views: `go.work` refuses duplicate module
  paths.
- **Cache keys contain the absolute path.** `file.Identity` is URI + content hash
  (`file/file.go:22-29`), hashed into `localPackageKey` (`cache/check.go:1566-1574`),
  `typerefsKey` (1448), the symbols key (`cache/symbols.go:96`), and through the package key into
  analysis (`cache/analysis.go:595`). So a byte-identical worktree misses for every workspace
  package and everything that imports one; GOROOT and module-cache packages hit.
- **Payloads contain paths too:** export data file names, method-set `Filename`s, diagnostic URIs,
  test and symbol file lists. Only xrefs and typerefs are path-free.
- **Parse cache** keyed by URI, per Session, entries live ≥1 min, last 100 always kept
  (`cache/parse_cache.go:128`, `cache/session.go:46`). **memoizedFS** keyed by inode
  (`cache/fs_memoized.go:24`). **filecache memory LRU** 100 MB per process
  (`filecache/filecache.go:73`).
- **Daemon:** one Cache, a new Session per client (`lsprpc/lsprpc.go:88-90`). So sessions share
  only the process-wide caches; each also loads its own goimports index (~19 MB each). Ten
  sessions loading at once give a higher transient peak than one session doing ten views; that,
  plus open files in each, is the 3× gap.
- **Which view answers:** references, definition and rename use only the View that owns the file
  (`server/references.go:30` → `session.FileOf` → `viewOfLocked`). Workspace symbol and
  diagnostics run over all Views (`server/workspace_symbol.go:26-37`). So one session never leaks
  references across worktrees, but workspace symbol returns one copy per worktree.
- **Folders can be added and removed live:** `workspace/didChangeWorkspaceFolders`
  (`server/workspace.go:22-45` → `session.NewView` / `RemoveView`). There is no idle eviction of
  Views and no per-View memory bound.

### Nested worktrees (`.claude/worktrees/*` inside the checkout)
- `go list ./...` skips dot-directories and nested modules, so a query from the main checkout
  never returns hits from `.claude/worktrees/*`. Measured: 0 leaked references, 0 leaked symbols.
- Opening a file inside a nested worktree creates a second View for it (zero-config,
  `session.go` `selectViewDefs` → `defineView`), +570 MB here, and then workspace symbol returns
  both copies.
- `directoryFilters: ["-**/.claude"]` (or `"-.claude"`) stops the leaked results, but the extra View
  is still created: golang/go#81641, fix CL 836465 not landed as of 7594d6f.
- With our front, the nested worktree is its own folder anyway, so the main checkout's View should
  carry the directoryFilter and the nested one is served as a sibling.

## 3. The patch: relocatable cache keys (`wt-share`)

What it does (`cache/relocate.go`, 12 files, +416/−34 including a 66-line test):
- In GoMod/GoWork views, a file under the view root is keyed by root-relative path + content hash
  instead of absolute URI. Files outside the root keep absolute keys. GOPATH and ad-hoc views are
  untouched. A fork with a different module path still misses, since the package path is in the key.
- Payloads are written with a canonical root and moved onto the reader's root when read: export
  data (a file-name hook in internal/gcimporter), diagnostics, method sets, tests, symbols,
  analysis diagnostics.

Correctness so far: for worktree 2, references (all inside it), definition across packages,
implementations, a cached type error, a cached printf finding, and an error that exists only in
worktree 2 all carry worktree 2's paths. `//line` (relative and absolute), symlinked worktrees,
printf wrappers across packages and per-worktree type errors matched stock. gopls cache,
gcimporter and integration/misc tests pass; marker tests show the same 9 failures before and after
(all need a go1.27 toolchain).

**Known bugs (from the attack, §6), to fix before sending upstream:**
1. **Critical:** the in-flight analysis table (`cache/analysis.go:559`) is process-wide and now
   keyed root-independently. A view waiting on another view's computation gets a summary with
   absolute paths; the relocation at `analysis.go:425` does nothing to it. Pull diagnostics
   (`textDocument/diagnostic`, gopls MCP `go_file_diagnostics`) then drop all analysis findings in
   N−1 worktrees when asked at the same time: wrong in 8 of 8 rounds, stock right in 8 of 8. Fix:
   relocate to canonical inside the compute closure and always relocate from canonical; add a
   concurrent pull-diagnostics test.
2. Low: messages and fix/command arguments are relocated by string replace of the root, so a
   string literal that happens to contain another worktree's path is rewritten.
3. Not handled: analysis facts are assumed path-free; no filecache version bump.

**Upstreamability:** moderately invasive (keys, every path-bearing payload, a gcimporter hook),
but it fits gopls's content-addressed design. Expect objections on canonical-path hygiene,
analysis facts and `//line`, and a request for an issue with benchmarks first. No related upstream
issue was found (the search was rate-limited, so not fully conclusive). The kubernetes numbers in
note 04 are the benchmark to lead with.

**Bigger in-process sharing** (deduping file contents, ASTs and metadata across Views by content
hash): the profile says it would save at most ~8 MB per view once the patch stops the extra
parses. Not worth it; the Session/View split would have to change, which upstream has said has
not mattered much.

## 4. The front (for the editor and for agents)

A small daemon of ours per repo and machine, owning one gopls LSP session (gopls as a child
process, so we can run the patched or stock binary):
- **Routing by path:** a request carries a cwd or file path; the front resolves the worktree root
  (nearest go.work/go.mod, or `git rev-parse --show-toplevel`). If no folder exists for it, it sends
  `didChangeWorkspaceFolders{added}` and waits for the first snapshot.
- **Lifecycle:** idle folders are removed after a timeout; the whole process restarts once after a
  cold load and when footprint passes a cap (warm restart is ~0.5 s per folder). Only the front
  starts gopls: lazily on the first Go query for the repo, stopped after idle (ruling 1, §12;
  replaces note 04's off-until-clicked). Every worktree is served.
- **Agents:** expose gopls's own MCP tools (`go_symbol_references`, `go_rename_symbol`,
  `go_file_context`, `go_diagnostics`, `go_search`, …) over HTTP on a local port, plus a tiny CLI
  (`dtgo refs <file:line:col>`) that posts to the front. File-path tools already route to the right
  View via `session.FileOf`. Gaps to fix in the front or upstream: `go_search` merges all Views
  (filter by the caller's root), `go_package_api` and `go_vulncheck` use `views[0]`, `go_diagnostics`
  without files uses `views[0]`; `go_references` by position is off by default (`mcpTools`).
- **File changes:** agents write to disk; the front must send `didChangeWatchedFiles` (gopls's own
  `filewatcher`, as `cmd/mcp.go` uses, is enough). Without it the MCP only checks mtimes.
- **Why not gopls's own pieces:** the CLI with `-remote` makes a new Session per call (a fresh load
  every call); `gopls mcp` cannot use `-remote` (golang/go#78668); attached MCP has a nil roots
  handler, so it never adds Views (TODO in `cmd/mcp.go`). Teaching attached MCP to add a View per
  client root and evict idle ones would make the front unnecessary; that is a second, smaller
  upstream patch.
- **Risk accepted:** one process means one crash takes every worktree down. The front restarts it;
  a warm restart of 10 folders costs ~2.5 s CPU. A broken go.mod in one folder did not slow
  references in another (0.13 vs 0.15 s).

## 5. Other language servers

From a web check with low confidence (few primary sources found):
- **Common to all:** one process per workspace root by default, state keyed by path or held only
  in memory, nothing shared across worktrees. Nested worktrees need excluding in each tool
  (`rust-analyzer.files.excludeDirs`, tsconfig `exclude`, pyright `exclude`; pyright already skips
  dot-directories by default, not confirmed).
- **What generalises:** the front (one process, many roots added on demand, routing by path, idle
  eviction, footprint governor, restart after cold load). rust-analyzer loads several projects in
  one process via `linkedProjects`; tsserver holds many projects per process; pyright takes
  multiple roots. Each still analyses every worktree separately in memory.
- **gopls-specific:** the persistent, content-addressed disk cache that the patch makes
  relocatable, and the `-remote` daemon. rust-analyzer has no persistent cache yet
  (rust-lang/rust-analyzer#4712); tsserver's `.tsbuildinfo` is path-local. For those, "cost of one"
  is out of reach without deep changes; the front and caps are what we can do.

## 6. Attack on this conclusion (independent opus agent, did not measure)

- Found the critical analysis race above; the patch is a prototype until it is fixed.
- Fairness: the stock one-process gain is ~1.5× in CPU with files open everywhere, not 2×; the
  "new worktree" number is best case (same commit). Agent branches that change widely imported
  packages share less. Both are reflected in §1.
- Workspace symbol duplicates per worktree; the front must filter.
- Recommendation unchanged by the attack.

## 7. Unknown / not done

- (Phase 1 list; kubernetes, go.work, vendor, cgo and rename are now measured, §9 and §8a.
  Current unknowns are at the end of §8a.)
- CPU cost in the other Views when an agent edits a widely imported file in one worktree.
- Whether upstream will take the patch.
- The front is a sketch; nothing is built.

## 8. Phase 2: the patch, fixed by class (branch `wt-share-2` in refs/tools-wt2)

Commits on top of 7594d6f: 083b7f01f (prototype) → 287547ac8 (invariant) → f2a697ce0 (opaque
fields) → 222211b58 (path-derived text). Binary refs/bin/gopls-wt2; each earlier round is kept as
gopls-wt2r1/r2.

**Invariant** (top of `cache/relocate.go`): every value reachable through a root-independent key
is either canonical (root-free) or bound to the one root it was computed for, and other roots
refuse it. Conversion to a view's root happens only in `sharedKind.forView`. The type system
enforces this: shared tables hold `shared[T]`, only relocate.go may import filecache (a test checks
this), and the process-wide in-flight analysis table is typed to hold `shared` values.

**Opaque fields are never rewritten.** Messages, command arguments, bundled fixes, facts and error
text are left alone. If they may name a file, the value is bound to its root and not shared. That
covers the root itself in raw, URI, JSON-escaped and Go-quoted forms, any `file://`, command
arguments of any kind, and path-like text. Binding costs stock behaviour for that value only.
Measured on kaagaz: 3 of 1222 diagnostics values bound, 0 in every other store.

Review rounds (each by an agent that did not write the code):

| Round | Reviewer | Found | Fix |
|---|---|---|---|
| 1 | opus | In-flight analysis table shared across roots: concurrent pull diagnostics lost analysis findings in N−1 worktrees (8/8). Blind string rewrite of messages. | Typed shared tables; `joinShared`; no free-text rewriting (287547ac8) |
| 2 | opus | A root with `&` is JSON-escaped in quick-fix arguments, escapes the scan, and the quick fix edits the **other worktree's go.mod** | Bind any value with command args or bundled fixes; scan escaped forms (f2a697ce0) |
| 2 | a second model (code reading) | Read-error and zero hashes shared a key; export-data conversion outside forView; symbol/typerefs keys missing the relocation mode; method-set string aliasing | All four fixed (f2a697ce0) |
| 3 | opus | structtag's "also at ../../dep/d.go" text is relative to the worktree depth; errors from a shared in-flight run cross roots | Bind values with path-like text; same rule for errors (222211b58) |

Each fix has a test that fails on the previous commit and passes after. The gopls suites cache,
gcimporter, integration misc/diagnostics/workspace pass. Marker tests show the same 8 failures as
stock (they need a newer toolchain).

**Lesson:** round 1's own worktree test fixtures differed by one trailing newline, so they never
shared a cache entry and could not catch sharing bugs. Differential tests must check that sharing
actually happened (a hit counter), not only that the answers match.

## 9. Phase 2: does it keep the promise, and what it costs

The promise: in one session holding N worktree folders with a shared cache, every answer for
worktree K equals a fresh single-worktree stock gopls on K. The harness
(`gopls-measurements/p2-2026-11-21/diff.py`) checks this mechanically. It picks query positions
automatically and compares definition, references, implementation, hover, document symbols,
workspace symbol, push and pull diagnostics, and rename edits. Each scenario runs in three
variants: warm then sequential, warm then concurrent, and cold with everything fired at once.

| Scenario | Queries per run | v1 (prototype) | v2 (r1/r2) |
|---|---|---|---|
| go.work 2 modules, cgo, generated + `//line`, string literal with another worktree's path | 649 | 4–5 mismatches in 4 of 4 cold runs (pull diagnostics); 4 in 2 of 5 warm runs (rewritten message) | 0 in 9+ runs |
| vendor/, dependency version differs per worktree (file:// proxy) | 129 | 0 | 0 |
| kaagaz, 3 commits | 889 | 0 | 0 |
| kubernetes, sampled | 251 | 0 | 0 |

Stock as subject also gave 0, so the harness does not flag stock's own behaviour. Two allowances,
both because stock varies the same way: workspace symbol is capped at 100 results, and stock's
rename-conflict text differs from run to run.

Cost, stock vs patched (k8s: 1 rep per cell; kaagaz: median of 3):

| Run (CPU s / footprint MB / cache +MB) | stock | patched |
|---|---|---|
| k8s 1 folder cold | 54 / 7652 / 339 | 55 / 7273 / 334 |
| k8s 3 folders cold | 162 / 14336 / 756 | 84 / 10240 / 411 |
| k8s 3 folders warm restart | 21 / 1796 | 15 / 1643 |
| **k8s new worktree, same commit** | **54 / 6610 / +231** | **5.7 / 780 / +0** |
| k8s new worktree, 30 commits back | 50 / 6387 / +251 | 29 / 4576 / +89 |
| kaagaz new worktree, same commit | 2.5 / 696 / +5.6 | 0.6 / 212 / +0 |
| kaagaz new worktree, 15 commits back | 2.6 / 693 / +6.7 | 1.8 / 504 / +3.0 |

Reading: a worktree at the same commit costs a warm start: 10× less CPU and 8× less memory on
k8s. A branch 30 commits behind still saves ~40%. A cold load of 3 folders at once on k8s peaks at
10 GB even patched: the first load is the peak, and the patch removes repeats, not the first one.
That is why the front restarts after the first cold load.

Not covered yet: edits in one worktree while others are queried; NFC/NFD and case variants of the
root on APFS; staticcheck analyzers; gopls's MCP tools through the patched binary; k8s with
repeats. **Round 3 rerun (222211b58), `results-r3/`:**
- work, vend, mod, amp and kaagaz: 0 mismatches in every variant, except kaagaz cold. There, 34
  missing analyzer quick fixes appear, the same ones stock shows.
- kubernetes was not re-run on round 3.

**Round-2 rerun (f2a697ce0), `results-r2/`:**
- The harness now also compares codeAction titles, edits and command arguments. It has a new
  `R&D/amp-a` scenario with go-get and go.mod-edit command fixes.
- Mismatches: 0 in all variants for work (660 queries), vend (131), mod (131) and amp (226).
- kaagaz (987 queries): 0 in seq and conc. Cold gives 34 missing analyzer quick fixes, but stock
  gives the same 34, so this is stock behaviour.
- kubernetes (2448 queries): 0 in seq, conc and cold. The stock control gives 0 too.
- Binding command fixes cost no measurable sharing:
  - k8s new worktree: 5.8 s / 805 MB / +0.
  - k8s 3 folders cold: 97 s / 10.2 GB.
  - kaagaz new worktree: 0.6 s / 210 MB / +0.
- Round 3 binds analysis values only when their text contains "../" or "file://". Measured on
  kaagaz: 0 of 1688 analysis stores and 5 of 2226 diagnostics stores were bound.

## 8a. Phase 3: round 3 reviewed, the class reopened, sharing narrowed (round 4)

Review history, five lines:
1. r1 (opus): in-flight analysis table shared across roots → typed shared tables (287547ac8).
2. r2 (opus + a second model): `&` in the root, JSON-escaped in a quick fix, edited the **other
   worktree's go.mod**; four key/aliasing bugs → bind values with command args (f2a697ce0).
3. r3 (opus): structtag's "../dep" text depends on worktree depth → bind "../" text (222211b58).
4. r4 (2 opus + a second model on 222211b58): a relative `//line ../gen.y` directive is resolved
   against the file's own directory, so go/types ("already declared at <A>/gen.y:3") and structtag
   ("also at wa/q.go:4") name worktree A in B; the second model: fix titles/NewText unscanned (latent).
   Same class (free text naming a file) a fourth time, so per the rule: **narrow, not patch.**
5. e7e5ea271: "diagnostics", "analysis" and the in-flight analysis table are per-root again
   (stock keys when no file under the root is involved). Shared: export, xrefs, methodsets, tests,
   symbols, typerefs, which hold no free text and only unadjusted positions. −578/+339 lines; the
   text heuristics are deleted. An opus round and one scoped Fable review found no wrong answer;
   Fable found two lost-sharing cases (Windows roots never canonical; a short root like `/app`
   matches unrelated paths) and called the narrowed invariant sound enough to propose.

Differential on e7e5ea271 (`results-r4/`, fresh stock oracles, rebuilt trees): work 660, vend 131,
mod 131, amp 226: 0 mismatches in seq, conc and cold. kaagaz 987: 0 in seq and conc; cold has the
34 missing analyzer quick fixes that stock also shows. kubernetes 2448: 0 in seq, conc and cold.

**What narrowing costs** (CPU s / footprint MB / cache +MB; 1 rep, same machine, same hour):

| Run | stock | round 3 | **round 4 (final)** |
|---|---|---|---|
| kaagaz, 1 process, 10 folders, cold | 21.1 / 2339 / 67 | 8.9 / 1195 / 18 | **19.0 / 2266 / 22** |
| same, warm restart | 2.3 / 387 | 2.0 / 392 | 2.0 / 403 |
| kaagaz new worktree, same commit | (2.5 / 696 / +5.6, §9) | 0.66 / 214 / +0 | **2.1 / 615 / +0.6** |
| kaagaz new worktree, 15 commits back | (2.6 / 693 / +6.7, §9) | 1.7 / 500 / +3.0 | 2.2 / 628 / +3.4 |
| **k8s new worktree, same commit** | 49 / 6056 / +232 | 5.8 / 802 / +0 | **38 / 6076 / +40** |
| k8s new worktree, 30 commits back | 51 / 6925 / +248 | 28 / 4328 / +90 | 41 / 6685 / +104 |

Reading: the saving was almost all in diagnostics and analysis. Without them, a new worktree
still type-checks every package under its root in full, to produce its own diagnostics and
facts, and that full check rebuilds xrefs, methodsets and tests anyway. What round 4 keeps is the
cache disk (+40 MB instead of +232 on k8s) and ~20–25% CPU; memory is stock. The cross-root wins
left are export data, typerefs and symbols.

Still unknown: whether a structural rule (not a text scan) can make diagnostics/analysis safe to
share, e.g. bind a package's values when any file in it or its in-root deps has a `//line`
directive, plus the structtag-style relative text; Fable's residual risk for round 4 is that a
future producer adds root-dependent bytes to export data and only the writer's literal root is
scanned (a byte-compare differential of each shared kind would pin it). Not tested: edits in one
worktree while others are queried, NFC/NFD and case variants of the root, staticcheck, the MCP
tools through the patched binary, Windows, more than one rep on k8s.

## 10. The upstream case (for Piyush to decide; nothing has been sent)

- **Problem:** gopls keys its cache by absolute path, so every git worktree of a module re-checks
  the whole workspace and writes a second copy of the cache, even when the content is
  byte-identical. Agent workflows create worktrees constantly (this machine has ~20).
- **The decision:** there are two patches, and the trade is safety against the saving.
  - **A. Round 4 (e7e5ea271), safe by construction.** Shares only kinds with no free text.
    Reviewed four ways, 0 mismatches. Saving on a new k8s worktree: 49 → 38 CPU s, +232 → +40 MB
    cache, memory unchanged. Honest pitch: "a smaller disk cache and some CPU", not "cost of one".
  - **B. Round 3 (222211b58) plus a `//line` rule.** Also shares diagnostics and analysis
    results. New k8s worktree: 49 → 5.8 s, 6.1 → 0.8 GB. Its safety rests on a scan of free text
    for anything that could name a file; that scan was bypassed in four successive rounds (escaped
    root, `../` text, `//line`, and the latent fix text). The gopls team would have to
    accept a heuristic, and a miss shows another worktree's path or, at worst (round 2), a fix that
    edits the other worktree.
  - **C (structural middle, not built).** Share diagnostics/analysis only for packages with no
    `//line` directive and no analyzer known to print relative paths; everything else per-root.
    Still a list to maintain; would need its own review rounds.
- **Patch A in brief:** keys use root-relative path + content hash for files under the root, in
  GoMod/GoWork views only; six shared kinds hold canonical values by type (`shared[T]`, converted
  only in `forView`); only relocate.go touches filecache (test-enforced); a file-name hook in
  internal/gcimporter. Known lost-sharing cases: Windows roots, short roots, symlinked roots.
- **Risks they will raise:** cache format (new key tag, no version bump); maintenance (every new
  path-bearing payload must go through `sharedKind`); for B, the heuristic above.
- **Suggested route:** open an issue with the k8s numbers for both A and B and ask which shape they
  would take; offer A as a CL. If they want B's saving, the natural upstream form is probably
  making diagnostics position-free (store positions, format messages at read time), which is a
  bigger change in go/types and analyzers, not in gopls's cache.
- **Second, smaller patch worth proposing:** attached MCP adds a View per MCP client root and
  evicts idle Views (the TODO in `cmd/mcp.go`). That would let gopls be the front itself.

## 11. Housekeeping

- Four gopls processes and one `find` were stuck in the kernel until reboot. They held no
  memory.
  - **Cause:** the gopls CLI was run with its working directory at the session scratchpad root,
    which is outside any module. gopls then ran `go list` over `scratchpad/...`. Something under
    that directory, left by other agents' experiments (VM shares, sockets or similar; not
    identified, because probing it hangs the prober), blocks file-system calls uninterruptibly. A
    plain `find` there hangs the same way.
  - **Rule:** never run a recursive walk, `go list ./...`, or gopls with a working directory at a
    shared scratch root. Give each experiment a fresh subdirectory, and always pass gopls a
    working directory inside the module.
- **gopls CLI note:** `gopls references` now takes a package-qualified symbol
  (`gopls references example.com/m/view.ItemID`), not `file:line:col`.

## 12. The front: interface and failure cases (sketch, not built)

`dtgo`: the server-side supervisor ("the front"), one per repo and machine, owning one gopls
child that runs a single LSP session with every live worktree as a folder. Pending Piyush
(assumed, not decided): the child is stock gopls, no patch.
- **Start (ruling 1, 2026-11-21):** only the front starts gopls, lazily on the first Go query for
  the repo from any caller, and shuts it down after 30 min idle (configurable). The editor client
  and agents never start gopls; they reach it only through the front, which listens on a short
  unix socket (keyed by a hash of the repo's git common dir) and an HTTP MCP port on 127.0.0.1.
- **Requests:**
  - `refs|def|impl|hover <abs file:line:col>`
  - `rename <pos> <new>`: returns a WorkspaceEdit and never applies it.
  - `diags <file|dir>`: pull diagnostics for one worktree.
  - `symbols <q> --cwd`: filtered to that worktree.
  - `status`: folders, footprint, binary version.
- **Routing:**
  - The path is resolved to a worktree root (`git rev-parse --show-toplevel`, cached per
    directory), then to a folder.
  - An unknown root triggers `didChangeWorkspaceFolders{added}`. Its first request waits and says
    "loading"; it never returns partial answers.
  - Roots go through EvalSymlinks, so `/tmp` and `/private/tmp` are one root.
- **Folders:**
  - Folders are dropped after 30 min idle, but never while an editor buffer is open in them.
  - The cap is on footprint, not on a count; over the cap, the least recently used folder goes.
  - The main checkout gets `directoryFilters` for `.claude` and `.worktrees`. Each nested worktree
    is its own folder.
- **Changes:**
  - One watcher per root, honouring .gitignore and not descending into nested worktrees. Changes
    are batched every 200 ms into `didChangeWatchedFiles`.
  - Dirty editor buffers of `.go`, `go.mod`, `go.sum` and `go.work` files go in as overlays:
    opened at the first unsaved change, closed on save or revert. Agents write to disk, so they go through the watcher.
- **Failures:**
  - A gopls crash or a 30 s hang restarts it with backoff. Live folders are re-added and overlays
    replayed. Requests in flight get a "retry" error, never a stale answer.
  - gopls also restarts once after the first cold load, and whenever it passes the footprint cap.
  - A broken go.mod affects only its own folder (measured).
  - A deleted worktree removes its folder.
  - A binary upgrade shows in `status` and triggers a restart.
- **Units:** input is an absolute path, a 1-based line and a byte column. The front converts to
  and from UTF-16 using the exact text it gave gopls. Output is in bytes.
- **Locations as computed (ruling 2, 2026-11-21):** never dropped and never remapped through
  later edits; v1 has no position-mapping mechanism. Every answer carries its stamp (below); a
  caller whose text is newer flags the result Stale and may ask again.
- **Freshness by sequence, not time (ruling 3, 2026-11-21):**
  - Per folder, the front numbers every file-change batch it forwards to gopls. The folder's
    first load is batch 1; the number only grows, across gopls restarts, replays and re-added
    folders (each of which is a new batch). 0 therefore means "unstamped".
  - The queue to gopls is ordered, so each answer is stamped with what gopls had been sent:
    `Seq`, the folder's last batch number sent before the request, and `Overlays`, every overlay
    in the answering folder (i.e. every dirty buffer) with the version the front sent.
  - Stale is an exact comparison of these numbers with what the caller has, never a time window:
    the caller's dirty-buffer versions against `Overlays` in both directions, and the folder's
    current batch number (`Seq` call) against the stamp.
- **Interface to callers (note 17's `Answerer`; the one definition of these names):**
  - `Definition(at)` and `References(at)` (declarations included) return
    `Answer{Locs, Build, Seq, Overlays}`. `Build` is the answering view's GOOS/GOARCH/tags plus
    any `directoryFilters` beyond `.claude`/`.worktrees`; "" when unknown.
  - `Seq(path)` returns the current batch number of the folder holding `path`, only after every
    change made before the call has been forwarded (the front flushes its watcher; how is the
    front's to build and test, and a sleep or time window does not qualify).
  - Errors are distinct:
    - `ErrOff`: the front will not run gopls for this repo (no gopls binary, or Go lookups
      turned off in settings); nothing was started.
    - `ErrLoading{folder, since}`: gopls or the folder was just started by this or an earlier
      query and its first snapshot is pending; fall back now, never a partial answer.
    - `ErrRetry{crash|restart|hang}`: ask again.
    - `ErrNoFolder`: the path is not in any module.
    - `ErrNoIdent`: gopls found no identifier at the position (its "no identifier found" error,
      classified by the front).

## 13. Same-path experiment (2026-11-21)

### TL;DR

**The hypothesis holds.** gopls's disk cache keys include the absolute path (§2), so worktrees
that sit at the *same* absolute path share entries. Stock, unpatched gopls in a second Linux guest,
with its worktree mounted at the same `/work` as the first guest's and the same `GOPLSCACHE` and
`GOCACHE`, behaves like a warm restart of the first:
- **kubernetes, same commit:** 6.0 CPU s, 753 MB, +0 MB cache.
  - The first guest, cold: 49.5 CPU s, 6764 MB, +341 MB.
  - The control at a different path (`/work2`): 46.4 CPU s, 5973 MB, +233 MB.
  - This matches the full patch (5.7 / 780 / +0, §9) with zero gopls changes, and nothing can
    leak a path, because the paths are the same.
- **30 commits apart:** about 30% saved on CPU and 35% on memory, the same as the patch.
- **Correctness:** answers equal a fresh stock gopls with an empty cache (3,854 kaagaz + 2,815
  k8s compared answers). The only differences are workspace symbols at gopls's 100-result cap,
  where stock picks an arbitrary 100 and differs from itself on an empty cache too.
- **Two catches:**
  - **`GOCACHE` must not be shared by guests that load at the same moment.** Over virtiofs, the
    go command in concurrent guests fails with "open /c/gocache/...: no such file or directory".
    gopls then silently gives partial references: 59 of 178, in 5 of 16 concurrent runs that shared both caches. The
    gopls cache itself is safe to share concurrently: there were 0 bad entries in about 100k
    checked, and every answer was complete. Fix: give each guest its own `GOCACHE`, cloned from
    a warm one (APFS `cp -c`, instant). An empty private `GOCACHE` costs about 10 CPU s of
    `go list` per guest on kaagaz.
  - **Linux without VMs works the same way.** Inside one guest, two mount namespaces
    (`unshare -m` + `mount --bind <worktree> /work`) sharing one cache give the same win:
    0.6 CPU s, 220 MB, +0 MB.

### Numbers

Stock gopls x/tools @7594d6f built with go1.27.3 (linux/arm64, `-trimpath`, one binary for every
guest, so all guests see the same exe hash and cache subdirectory). Go toolchain go1.27.3
(`GOTOOLCHAIN=go1.27.3`, in the shared `GOMODCACHE`). kaagaz 3c3f302 (30 back: fc62b52, 373 Go
files differ); kubernetes 539fda3e (30 back: b86a4b80, 293 Go files differ).

How the columns were measured:
- **CPU s:** gopls's own CPU (utime+stime), read once its CPU was stable.
- **go list s:** CPU of the `go list` children gopls spawns.
- **Peak RSS:** VmHWM.
- **Cache +MB:** growth of `GOPLSCACHE`.
- **First refs s:** from spawn to the first answer, for references and definition at
  `view.ItemID` (kaagaz) or `kubelet.Kubelet` (k8s), sent right after initialize.

kaagaz figures are medians of 3; k8s is 1 rep. Every row "g2" ran in a new guest after "g1 cold"
had filled a fresh cache.

| Run | kaagaz: CPU s / go list s / peak RSS MB / cache +MB / first refs s | k8s: same columns |
|---|---|---|
| g1 cold, /work | 5.5 / 8.4 / 1000 / +19.5 / 8.6 | 49.5 / 22.1 / 6764 / +341 / 37.6 |
| **g2 same commit, same path /work** | **1.24 / 0.66 / 206 / +0 / 1.7** | **6.0 / 17.6 / 753 / +0 / 22.7** |
| g1 warm restart (ceiling) | 1.27 / 0.65 / 227 / +0 / 1.6 | 5.5 / 17.1 / 763 / +0 / 19.5 |
| g2 30 commits apart, /work | 2.1 / 0.63 / 474 / +5.2 / 1.7 | 34.8 / 25.1 / 4154 / +91 / 29.9 |
| control: g2 same commit at /work2 | 2.45 / 1.42 / 540 / +5.9 / 2.2 | 46.4 / 23.7 / 5973 / +233 / 42.6 |
| g2 same path, own empty GOCACHE | 1.38 / 10.4 / 213 / +0 / 9.9 | – |
| g2 same path, own GOCACHE cloned from g1's | 1.36 / 0.75 / 223 / +0 / 1.9 | – |
| one guest, 2nd mount namespace, same path | 0.61 / 0.9 / 220 / +0 / 1.9 | – |

How to read the table:
- On kaagaz, the different-path control still saves a lot against cold, because the shared
  `GOCACHE` (go list) and the GOROOT and module-cache packages hit whatever the path. The
  same-path row adds the workspace packages: half the CPU, 40% of the memory, and no cache growth.
- On k8s the workspace dominates, so only the same-path row wins (8× CPU, 8× memory).
- k8s first-refs time stays at about 20 s even when warm. It is `go list` over a vendored tree
  (17 s child CPU) and it is paid by every new process, patched or not; the patch's §9 numbers
  did not include it.
- The 30-apart kaagaz row returns 111 references, not 178, because the older tree really has
  fewer.
- Guests had 4 CPUs (kaagaz) or 6 CPUs (k8s), against host load 5 to 17. Wall times are only
  indicative.

### Method

- **Guests:** Apple `container` 1.7.1, the testrig image (`doctalk-testrig:7ce380f0596b`),
  started directly with `container run --rm` plus `-v` mounts. `scripts/vm` deliberately has no
  host mounts, so it was not used as is. Every measurement was a new guest named
  `doctalk-testrig-samepath-*`.
- **Mounts:** the worktree at `/work` (or `/work2`), and host directories for
  `GOPLSCACHE=/c/gopls`, `GOCACHE=/c/gocache` and `GOMODCACHE=/c/gomod`. The module cache was
  filled once, with network, by a setup guest; every run used `GOPROXY=off`.
- **Worktrees:** throwaway local clones (not git worktrees), so the guest needs no host `.git`
  path. They are `dt-a`/`dt-b` at the same commit, `dt-c` 30 back, `dt-x` (`dt-a` plus one
  untracked file holding a type error and a printf finding), and `k8s-a`/`k8s-b`/`k8s-c` cloned
  from `refs/kubernetes`.
- **Cost:** `m.py`, in the Linux variant of kmeas. Each scenario (same / apart / diffpath) used
  its own fresh cache.
- **Correctness:** the §9 harness `diff.py`, with one new subject variant, `given`: a single
  folder, using a cache handed to it and kept afterwards.
  - Oracle: a fresh stock gopls with an empty cache, run in its own guest per tree.
  - Subjects ran in order in new guests on one shared cache:
    - kaagaz: dt-x, dt-a (same commit as dt-x minus one file), dt-c (30 apart), dt-b (same
      commit).
    - k8s: k8s-a, k8s-c, k8s-b.
  - Compared answers: definition, references, implementation, hover, rename, document symbols,
    workspace symbol, pull and push diagnostics, and codeAction for every pushed diagnostic.
    That made 985 / 1040 / 789 / 1040 answers on kaagaz and 941 / 933 / 941 on k8s.
  - Result: 0 differences outside workspace symbols.
  - Workspace symbol differed 1 to 5 times per run, always with both sides at the 100-result cap.
    The first subject in each chain (dt-x, k8s-a) started from an empty cache, so it is stock
    against stock, and it shows the same, so this is stock nondeterminism, not sharing.
  - Sharing really happened (the lesson from §8). The subject dt-b added 0 files to the cache and
    k8s-b added 56 files (1.3 MB), against 69k files for k8s-a.
  - Diagnostics at 30 apart reflected each guest's own files:
    - dt-c's 27 pushed-diagnostic files and all codeActions equal its own fresh oracle.
    - dt-x's type error ("cannot use "only-in-dt-x" ... as int value") appears only in dt-x.
    - The string `only-in-dt-x` and the file name occur nowhere in the dt-a, dt-b or dt-c
      answers, although dt-x warmed the cache they read.
- **Concurrency:** `conc.sh`, `conc2.sh` and `conc3.sh`, in 9 rounds of 4 guests starting cold at
  once (2× dt-a, dt-b, dt-c), mostly followed by a reader guest. 7 rounds shared one fresh gopls
  cache (4 of them also shared `GOCACHE`); 2 control rounds gave every guest its own caches.
  - `fccheck.py` checked every cache after every round: each CAS file hashes to its name, and each
    index file names an intact CAS file. Result: 0 bad, 0 dangling, in every cache, about 100k
    entries in all including k8s.
  - gopls logged no errors.
  - With `GOCACHE` shared too, the go command failed as described in the TL;DR. Reproduced
    without gopls: 4 concurrent `go list -compiled -deps -test` gave 3 of 4 exit 1 in one round and
    errors in another, against 0 errors alone. With a private `GOCACHE` per guest, all 20 runs
    (12 of them sharing the gopls cache) returned complete answers.
- **Mount namespaces:** `ns.sh` ran in one guest with `--cap-add ALL`:
  - `unshare -m --propagation private` with a bind mount of dt-a, then dt-b, then dt-c at `/work`,
    sharing `/c/gopls`.
  - A control on dt-b at its real path `/wt/b`: 1.7 CPU s, 601 MB, +5.9 MB, i.e. the miss.

Scripts and scenario files: `gopls-measurements/samepath-2026-11-21/`. `g.sh` starts a guest,
`dtmeas.sh` and `k8smeas.sh` run the cost table, `diffrun.sh` the differential, `conc*.sh` the
concurrency rounds and `ns.sh` the namespaces. Raw outputs were not kept, except the summary lines
in `results.txt`.

### What this does not solve

- **Memory stays per process.** Every guest runs its own gopls: about 200 MB warm on kaagaz and
  750 MB on k8s, plus the guest itself (about 0.5 GB host RSS, testrig README). Ten k8s worktrees
  is still 10 × (750 MB + guest), against about one process for the N-folder single gopls of §1.
  The same-path trick removes the *repeat* type-check and disk cost; it does not merge sessions.
- **The cold first load is unchanged** (6.8 GB peak on k8s), as with the patch.
- **macOS without guests cannot do this.** Two worktrees cannot share one absolute path at the
  same time without a VM; a chroot or firmlink needs root and is not per process. The editor on
  the Mac, with worktrees in place, still needs the patch or the N-folder single process.
- **Linux can, without VMs.** Per-agent mount namespaces (`unshare -m`, or bwrap/podman with a
  bind mount at a fixed path) are the form a Linux harness would use. It needs
  CAP_SYS_ADMIN or user namespaces. Every tool in that namespace sees `/work`, so answers name
  `/work/...` and the harness maps them back to the real path for the caller.
- **The go command's cache is not safe to share between concurrently loading guests over
  virtiofs.** Clone it per guest from a warm copy instead. A single Linux host with mount
  namespaces shares one kernel, so the go command's normal multi-process safety should apply
  there. That was not tested under concurrency (the namespace run was sequential).
- **Not tested:**
  - edits after load (overlays and didChange in guest 2);
  - go.work and cgo-heavy repos beyond kaagaz's gioui;
  - k8s concurrency;
  - more than 1 k8s rep;
  - gopls's 5-day cache GC running in two guests at once.
- **What it means for the recommendation (for Piyush):**
  - Where agents already run in per-agent Linux guests or containers, mount each worktree at one
    fixed path, share `GOPLSCACHE` and seed `GOCACHE` per guest. That gives the patch's
    new-worktree saving with stock gopls and no upstream dependency.
  - It does not replace the N-folder single process for the editor on macOS.
