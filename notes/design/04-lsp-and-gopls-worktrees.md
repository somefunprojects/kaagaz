# 04 — LSP lifecycle, and gopls across many git worktrees

Status: design study with measurements, 2026-11-18. Nothing here is implemented yet.
Owner requirements, verbatim:
- "LSP should be click to enable or it'll burn my machine down"
- "maybe we will need to make changes to the gopls because it doesnt account for the new worktree kind of flow well, makes big caches for files that havent even been edited; daemon mode is slightly better, but still not as good"

Source pins: gopls source = `refs/golang_tools` @ 8967817 (2026-11-17, master, after v0.24.0). Measurements used the released **gopls v0.24.0**, Go 1.26.5 (x/tools) / 1.27.4 (kubernetes), on darwin/arm64 with 12 cores and 24 GB RAM.

## Summary (read this first)

1. **His diagnosis is right, and the code shows why.** gopls's on-disk cache is content-addressed, but each file's identity in the key is **URI + content hash** (`file.Identity.String()`, `gopls/internal/file/file.go:27`). A worktree at another path is therefore a different key for every workspace package, and for every package that imports one. gopls type-checks **all** workspace packages for diagnostics, even ones you never opened (`server/diagnostics.go:463`). So each new worktree redoes the whole workspace and writes a second copy of the cache.
2. **Measured cost of each added worktree with identical content, kubernetes, gopls v0.24.0:**
   - **CPU:** 59–131 s, about the same as a cold start.
   - **Disk:** +230 MB.
   - **Transient heap:** +2.2–2.5 GB (it includes a parse cache that expires after 1 minute).
   - **Steady live heap:** **+0.42 GB** in a shared process, 0.67 GB as its own process.
   - A warm restart of the *same* path costs 13.7 s.
   - x/tools has the same shape at ~1/20 the scale.
   - The duplicate CPU and disk come from the absolute path in the cache key. The duplicate heap is per-View state.
3. **Daemon mode (`-remote`) shares only the process.** That means the binary, the Go runtime, the 100 MB in-memory LRU and goimports state. Each client still gets its own Session → View → Snapshot: metadata graph, parse cache, package handles. That is why it is "slightly better, but still not as good". With 3 worktrees, daemon and one-process-with-3-folders measured the same (551 vs 545 MB live heap).
4. **RSS is the real killer.**
   - After a cold load on k8s, a gopls process stays at **6–7 GB RSS for 5+ minutes** while live heap falls to 0.85 GB. macOS and the Go scavenger did not hand the pages back in that window.
   - So N separate per-worktree processes cost N × (peak).
   - The daemon is "slightly better" because a later worktree's peak reuses the freed pages (+0.39 GB RSS when loaded 5 min after A, against +3.0 GB when loaded right after it).
   - A **warm restart drops k8s from 7.2 GB to 1.57 GB RSS** for 14 s of CPU. "Restart once after the first cold load" is the cheapest big win.
5. **The one configuration change that cuts the cost a lot is running fewer gopls Views.** The best config levers are:
   - one gopls on the worktree the human is actually looking at;
   - `memoryLimit` (new in v0.24) as a peak-shaver. It must sit above the transient peak: at 2 GB on k8s it held RSS to 3.9 GB but cost 549 s of CPU instead of 62 s;
   - `maxFileCacheBytes`, `directoryFilters`, and a narrow folder with `expandWorkspaceToModule:false`.
6. **Best payoff:** an **editor-side multiplexer**. One gopls runs on a hidden, editor-owned **shadow checkout** at the base commit. The active worktree's differences go in as LSP overlays, and URIs are rewritten both ways. Switching worktrees re-checks only the changed packages and their dependents. Memory stays at about one View no matter how many worktrees exist.
7. **Best gopls patch (upstreamable, medium effort): "relocatable cache keys".**
   - Hash *module-relative path + content* instead of the absolute URI for files under a module root.
   - Store positions in the cached payloads (export data, diagnostics, method sets) relative to that root.
   - This removes the duplicate disk cache and most per-worktree CPU (a new worktree would cost about a warm start, ~14 s instead of ~60–130 s on k8s), but **not** the per-View heap.
   - Sharing metadata/heap across Views is a large, unlikely-to-land change.
   - Separately, the small open fix golang/go#81641 (honour `directoryFilters` in view selection) is worth supporting.
8. **Editor LSP lifecycle:** off by default. A click enables a (language, workspace) pair, which then starts lazily.
   - A **governor** samples RSS/CPU per server every 5 s and enforces a soft cap (gopls `memoryLimit`), a hard cap (kill + "over budget" badge), idle shutdown (a warm restart is cheap), and pause on battery or when ≥N agents are busy. One-click kill.
9. **Protocol core done right**, where the old client got it wrong:
   - one ordered outbound queue per server;
   - incremental `didChange` computed from our rope against the exact pre-edit snapshot;
   - a ring of the last 16 versions, so every server result is mapped through the edits since its version (or dropped);
   - `$/cancelRequest` on supersede;
   - a separate 120 s initialize timeout;
   - crash detection with bounded backoff restart.
   - gopls speaks **UTF-16 only** (it does not negotiate `positionEncoding`), so the rope needs fast UTF-16 ↔ byte conversion.
10. **Without LSP the editor stays fully usable.** Tree-sitter highlighting, outline and folding, a per-repo **shared** syntax symbol index (content-hash keyed, so worktrees share it), and ripgrep-style search are always on. Build order: rope+UTF-16 → syntax layer → JSON-RPC core → manager+governor UI → gopls features → multiplexer prototype → gopls patch.

---

# Part 1 — gopls and worktrees

## 1.1 The object model, and what each layer holds

The hierarchy is `Cache` (process) → `Session` (one per LSP client connection) → `View` (one per build configuration: folder + go.mod/go.work + env) → `Snapshot` (an immutable state of a View at one moment). See `gopls/doc/design/implementation.md` and `gopls/internal/cache/*.go`.

| Layer | Lifetime / count | What it holds | Keyed by | Shared across 2 worktrees with identical content? |
|---|---|---|---|---|
| **Disk filecache** `$GOPLSCACHE` or `os.UserCacheDir()/gopls/<exe-hash>/` (`filecache/filecache.go:422-470`) | Machine-wide, across processes and versions | Per package kinds: `export` (shallow export data), `xrefs`, `methodsets`, `tests`, `diagnostics` (`check.go:430-450`), `typerefs` (`check.go:1413`), `symbols` (`symbols.go:50`), `analysis` (`analysis.go:549`) | `sha256(recipe)`, where the recipe includes each file's `Identity` = **URI + content hash** (`check.go:1545-1590 localPackageKey`, `check.go:1435 typerefsKey`, `symbols.go:77`). The package key also hashes the local keys of all *reachable* deps (`check.go:1346-1356`) | **Only for packages whose files sit at the same absolute path**: GOROOT std and GOMODCACHE deps. Every workspace package, and everything that transitively imports one, misses. |
| **In-memory LRU in front of filecache** (`filecache.go:73-78`, 100 MB) | Per process | Decoded filecache values | (kind, key) | Shared inside one process (daemon or multi-folder), but keys differ per worktree, as above |
| **`Cache`** (`cache/cache.go`) | Per process; one per daemon | `memoizedFS`: file reads keyed by **inode** (`fs_memoized.go:24-27`). `sharedModCache`: goimports state per GOMODCACHE dir. A legacy `memoize.Store`, which the code itself says is "unlikely" to give shared value (`cache.go:45-51`). A 100 MB GC ballast (`cache.go:17-41`) | inode / dir | Worktree files are different inodes, so this is not shared. Modcache state is shared. |
| **`Session`** (`session.go:39-67`) | Per LSP connection (per forwarder in daemon mode) | Overlays (open, unsaved buffers), `viewMap` file→view, go-command runner, and the **parse cache**: ASTs keyed by **URI** (`parse_cache.go:128`). Entries expire after **1 minute** (`session.go:46`), with the last 100 files always kept | URI | No |
| **`View`** (`view.go:98-160`) | Per (folder, go.mod/go.work, GOOS/GOARCH/env); zero-config adds Views for opened files not covered (`session.go:526-612`) | A pointer to the session's parse cache (`session.go:248`), `typerefs.PackageIndex`, imports state, ignore filter, current Snapshot | URI / package ID | No |
| **`Snapshot`** (`snapshot.go:63-183`) | Per View per change (persistent maps, cheap to clone) | **Metadata graph** (the result of `go list` for all workspace packages + deps, file URIs), `files` map, `packages` (package handles with keys), workspace package set, analysis keys, go.mod parse/tidy/why/vuln promises | Package ID / URI | No. This is the per-worktree heap. |

What the key recipe looks like (abridged from `check.go:1545`):
```
package: <id> <name> <pkgPath>   go <version>   import <path> <depID>...
compiledGoFiles: N   file:///abs/path/to/worktreeB/foo.go<sha256(content)>   ...   ← absolute URI
sizes, relatedInformation, linkTarget, viewType
key = sha256(localKey ‖ localKey of every reachable dep)                        (check.go:1346)
```

**The payloads are path-bearing too**, not only the keys:
- method-set indexes store `Filename` strings (`methodsets/methodsets.go:100,255`);
- diagnostics store `protocol.Location` URIs;
- shallow export data carries `token.Position` file names.

Only `xrefs` is path-free: it stores a file *index* into `CompiledGoFiles` (`xrefs/xrefs.go:232-242`). So a "content-only key" patch must also *relocate* payloads (see §1.8).

**Why unopened files fill the cache.** `server.diagnose` walks `snapshot.WorkspaceMetadata` and puts **every** non-ignored workspace package in `toDiagnose` (`server/diagnostics.go:455-487`). Analysis runs only for packages with an open file. Type-checking a package writes export, xrefs, method sets, tests and diagnostics for it (`storePackageResults`, `check.go:430`). Opening one file in a fresh worktree therefore type-checks and caches the whole workspace under that worktree's paths. That is the owner's "big caches for files that haven't even been edited".

**Disk cache policy** (`filecache.go:334-352, 517-620`):
- Soft budget is 1 GB by default, set via the `maxFileCacheBytes` setting (`settings.go:706`; `server/general.go:284`).
- GC runs every 5 min while active and up to every 6 h while idle. It deletes the oldest files over budget and anything not accessed for 5 days.
- `du` can read up to ~50% higher than the budget.
- When several processes have different budgets, the lowest budget wins.

## 1.2 Views: go.work, multiple folders, zero-config

- **One View per workspace folder**, defined by the nearest go.work/go.mod (`defineView`, `session.go:526-540`).
- **Zero-config gopls** (v0.15+, golang/go#57979): an open file inside a folder that no existing View covers gets an extra View (`session.go:560-610`). Files with other GOOS/GOARCH constraints can get their own Views too.
- **go.work cannot unify worktrees.** Every worktree has the same module paths, and `go work` rejects duplicate module paths. That is why N worktrees always means N Views.
- **Nested worktrees** (`.worktrees/`, `.claude/worktrees/` inside the main checkout) have one more trap. Opening a file in one creates an extra View *even if* `directoryFilters` excludes it. This is golang/go#81641 (open, filed 2026-09-22; fix CL 836465, "honor directoryFilters in view selection", not yet reviewed when last checked).
- `expandWorkspaceToModule:false` (`settings.go:173-181`) narrows "workspace packages" to the folder you opened. With a sub-directory folder in a monorepo, this is the biggest built-in lever on cold-start work.
- `memoryMode` is deprecated and has no effect (`settings.go:171, 1512`).
- New in v0.24: `memoryLimit` sets `runtime/debug.SetMemoryLimit` (`settings.go:714-731`, `server/general.go:286`). It is a soft limit aimed at post-edit and post-load heap spikes.

## 1.3 What daemon mode actually shares

How it works:
- `gopls -remote=auto` starts (or finds) one daemon. Each editor connection is a thin forwarder.
- The daemon builds **one `Cache`** and a **new `Session` per connection** (`lsprpc/lsprpc.go:67-95`, `cache.NewSession(ctx, s.cache)`).
- The docs say savings equal "the amount of cache overlap across sessions". They also say moving more state from session/view into the cache "hasn't mattered much in the past" (`gopls/doc/daemon.md:177-191`).

| Shared by the daemon | Not shared (per client → per View) |
|---|---|
| Process: binary text, Go runtime, GC ballast, telemetry sidecar | Session overlays, Views, Snapshots |
| `memoizedFS` (but worktree files are distinct inodes) | Metadata graph (`go list` output) |
| 100 MB filecache memory LRU | Parse cache, typerefs index, package handles |
| goimports modcache state | Type-checked packages for open files |
| Disk filecache (also shared by separate processes) | Diagnostics / analysis results |

Known issues:
- Daemon discovery is fragile: TMPDIR changes cause multiple daemons (golang/go#41998, closed 2020).
- MCP over the daemon is per-project (golang/go#75270, golang/go#78668, both open).
- macOS unix-socket paths over 104 bytes fail with `connect: invalid argument`. I hit this in the measurement and switched to TCP.

## 1.4 GOCACHE and GOMODCACHE sharing

- **GOMODCACHE shared (the default):** dependencies live at identical absolute paths, so their filecache keys match. Std and modcache packages are computed once per machine. The goimports modcache index is shared too (v0.20 made the persistent index the default).
- **GOCACHE shared (the default):** only `go list` uses it (cgo preprocessing, `-compiled`). It speeds up each View's `go list`. It does nothing for workspace-package type checking, which is gopls's own work.
- **Do not give worktrees separate GOMODCACHE or GOCACHE.** Agent sandboxes sometimes do. That would also duplicate the dependency half of the cache.

## 1.5 Upstream status (as of 2026-11-18)

| Item | Status | Takeaway |
|---|---|---|
| golang/go#81641 filtered nested module creates an extra view | open, 2026-09 | Worktree-specific. The fix (CL 836465) is small and worth supporting. |
| golang/go#56736 "Language server doesn't work with git worktree" | closed 2022 | Old; about a path setup problem, not memory |
| golang/go#40295 bad performance with multiple workspace folders | closed 2020 | The advice was "open the module root" |
| golang/go#36943 reduce memory usage (tracking) | closed | gopls auto-writes heap dumps above 1 GB |
| golang/go#78668 single shared MCP daemon across projects; golang/go#75270 MCP port management | open 2026 | Agent workflows are pushing on multi-project daemons, but only for MCP |
| golang/go#41998 multiple gopls instances / memory (vim) | closed 2020 | Daemon discovery is fragile |
| Blog: "Scaling gopls for the growing Go ecosystem" (https://go.dev/blog/gopls-scalability, v0.12, 2023) | — | Separate compilation plus the on-disk cache cut memory ~75%. Memory now scales with open packages and their imports. "Two gopls instances can share this cache", but only for identical paths. |
| Releases v0.20 → v0.24 (`gopls/doc/release/`) | — | v0.20: persistent modcache index. v0.22: `fileWatcher` setting. v0.24: `memoryLimit`. v0.25 (unreleased): debounces bursts of `didChangeWatchedFiles`, which matters for `git checkout` storms in worktrees. **None addresses per-worktree duplication.** |

I found no upstream design or issue proposing path-independent (relocatable) cache keys or cross-View sharing of metadata. The GitHub search for "gopls worktree", "shared cache views" and "daemon memory" turned up only the items above.

## 1.6 Measurements

**Method.**
- Scripts are in `scratchpad/gopls-check/scripts/`:
  - `lspdrive.py`: a minimal stdio LSP client. It initializes with workspace folders, sends `didOpen` for one file plus a `documentSymbol` request, waits for no outstanding progress and 4 s of silence, then idles.
  - `settle.py`: waits until summed process CPU time grows by under 0.05 s over 3×1 s, then reads `ps rss,time`.
  - `heap.py`: hits gopls's `-debug` `/gc` endpoint (3× `runtime.GC`) and reads `HeapAlloc`/`HeapSys`.
  - `run2.sh`: the scenario runner.
- Isolation: everything ran with `HOME`, `GOPATH`, `GOCACHE`, `GOMODCACHE`, `GOPLSCACHE` and `XDG_*` pointed at scratch subfolders, plus `GOPROXY=off` and `GOTELEMETRY=off`. The user's caches were not touched.
- Daemon: `gopls serve -listen=127.0.0.1:7200`, with forwarders `gopls -remote=127.0.0.1:7200`.
- Worktrees: `git worktree add ../X-wtB -b wtB` on a `--depth 1` clone, so all contents are identical.

```
bash run2.sh xtools3 go/ssa/builder.go  repos/xtools-main repos/xtools-wtB repos/xtools-wtC
XTC=go1.27.4 XGOFLAGS= bash run2.sh k8s2 pkg/kubelet/kubelet.go repos/k8s-main repos/k8s-wtB
bash run3.sh   # k8s config levers: narrow folder + expandWorkspaceToModule=false; memoryLimit=2e9
bash run4.sh   # k8s steady state: samples at settle, +90 s, +300 s (daemon A, daemon +B, separate C)
```
The scripts and raw logs are in the session scratchpad (`.../scratchpad/gopls-check/{scripts,logs}`), which is not durable. Copy them if this needs re-running.

Scenarios:
1. Cold cache, worktree A alone.
2. Warm restart of A.
3. One more separate process per extra worktree, with A running.
4. One process with all worktrees as folders, cold cache.
5. One daemon, one forwarder per worktree added one at a time, cold cache.

"Live heap" means heap after forced GC. RSS means what Activity Monitor shows.

### x/tools @ 8967817 (module golang.org/x/tools: 219 packages, 1,310 non-gopls .go files; opened `go/ssa/builder.go`)

| Scenario | RSS MB | Live heap MB | CPU s | Disk cache MB (files) |
|---|---:|---:|---:|---:|
| 1 cold A alone | 820 | 346 | 4.43 | 24.6 (5,320) |
| 2 warm restart A | 128 | 137 | 0.87 | 24.6 (no growth) |
| 3 + worktree B, own process | +448 | +230 | +2.38 | 37.4 (+12.8, +3,116 files) |
| 3 + worktree C, own process | +514 | +231 | +2.31 | 50.2 (+12.8, +3,104 files) |
| 3 total, 3 processes (A warm) | 1,093 | — | 7.0 | 50.2 |
| 4 one process, 3 folders, cold | 1,001 | 545 | 9.22 | 50.2 |
| 5 daemon, A | 862 (+34 forwarder) | 345 | 4.30 | 24.6 |
| 5 daemon, + B | 972 (+109) | 449 (+104) | 7.82 (+3.5) | 37.5 |
| 5 daemon, + C | 1,088 (+116) | 551 (+101) | 13.04 (+5.2) | 50.2 |
| 5 total, daemon + 3 forwarders | 1,190 | 551 | 14.06 | 50.2 |

(Forwarders measure about 34 MB RSS each, mostly shared binary pages.)

### kubernetes @ b86a4b80 (go.work + 35 staging modules, vendored; 1,474 packages under the root, 3,606 with deps; 13,909 non-vendor .go files; opened `pkg/kubelet/kubelet.go`; Go 1.27.4)

| Scenario | RSS MB | Live heap MB | CPU s | Disk cache MB (files) |
|---|---:|---:|---:|---:|
| 1 cold A alone | 7,197 | 2,517 | 62.4 | 335 (55,120) |
| 2 warm restart A | **1,566** | **656** | 13.7 | 346 |
| 3 + worktree B, own process (A warm and running) | **+6,517** | +2,325 | **+59.0** | 575 (**+230**, +45.6k files) |
| 4 one process, A+B folders, cold | 9,924 | 4,509 | 214 | 569 |
| 5 daemon, A | 6,641 (+35 forwarder) | 2,506 | 88.4 | 335 |
| 5 daemon, + B | 9,636 (**+2,994**) | 4,564 (**+2,058**) | 226.7 (+138) | 565 (+230) |
| 6 narrow folder `pkg/kubelet` + `expandWorkspaceToModule:false`, cold | **3,963** | 1,569 | **28.3** | 120 |
| 6b same narrow folder in worktree B, own process (cache warm from 6) | 3,760 | 1,382 | 26.4 | 208 (+88) |
| 7 cold A, `memoryLimit: 2e9` (below the 2.5 GB live set) | 3,946 | 871 (read ~10 min in) | **549** (8.8×) | 336 |

**Steady-state follow-up** (`run4.sh`).
- Scenarios 1–7 sample at "CPU quiet". At that point the Session parse cache still holds the ASTs of every workspace file: entries expire after 1 minute (`session.go:46`).
- So I re-ran with samples at settle, +90 s and +300 s. The daemon got A cold, then B 5 minutes later; then a separate process on worktree C (cache warm from A and B).

| k8s steady state | RSS MB (settle → +90 s → +300 s) | Live heap MB (settle → +90 s → +300 s) | CPU s | Disk MB |
|---|---|---|---:|---:|
| 8 daemon, A cold | 6,146 → 6,205 → 6,205 | 2,510 → **848** → 848 | 126 | 335 |
| 8 daemon, + B (5 min after A) | 6,571 → 6,580 → 6,592 (**+387**) | 2,818 → **1,270** → 1,269 (**+422**) | +131 | 565 (+230) |
| 9 separate process, worktree C | 5,687 → 5,688 | 2,220 → **670** | 106 | 796 (+231) |

CPU in rows 8–9 includes the forced GCs from the sampling.

### What the numbers say

- **The steady per-worktree heap is moderate. The peak is what burns the machine.**
  - On k8s, each extra worktree's View holds **~0.42 GB live heap** inside a shared process, or ~0.67 GB as its own process, once the 1-minute parse cache expires.
  - Loading it costs a transient **~2.2–2.5 GB of heap**, **59–131 s of CPU** and **+230 MB disk**.
  - The run-to-run CPU spread is large: 59 s for B in run 3, 106 s for C in run 9. I did not pin down why. Likely candidates are GC pressure and memory contention on a machine already holding 6+ GB of gopls.
- **macOS does not get the peak back.** RSS stayed at 6.2 GB for over 5 minutes with 0.85 GB live, and Go's scavenger did not return it in that window.
  - So **each separate gopls process costs about its cold-load peak in RSS** (5.7–7.2 GB on k8s) until it is restarted.
  - Ten worktrees as ten processes means tens of GB. **That is the "burns my machine" mechanism.**
- **Why the daemon is "slightly better":** inside one process, a later worktree's load peak reuses pages freed by the earlier one.
  - B loaded 5 minutes after A added only +387 MB RSS.
  - In scenario 5, B was loaded while A's parse cache was still live, and it added +3.0 GB.
  - The daemon saves RSS (pages) and nothing else: CPU, disk and steady heap per View are unchanged.
- **Warm restart = the cheapest fix for RSS.** Restarting on the same path with a warm disk cache gives **1.57 GB RSS / 0.66 GB heap** for 13.7 s CPU, against the 7.2 GB RSS left behind by a cold load.
  - **"Restart once after the first cold load"** (and restart on idle) is a cheap, large win for a governor.
- **`memoryLimit` set below the transient peak (scenario 7, 2 GB)** held RSS to 3.9 GB, but **cost 549 s of CPU instead of 62 s** from GC thrash. Use it only well above the transient peak. It is not a cap.
- **Narrow folder + `expandWorkspaceToModule:false` halves everything on k8s** (3.96 GB RSS, 28 s CPU, 120 MB disk).
  - It does not help across worktrees: the narrow folder in worktree B cost the same again (26 s CPU, +88 MB disk). That is because `pkg/kubelet`'s dependencies are mostly workspace (staging) packages at B's paths.
- **x/tools shows the same shape at small scale.**
  - About +100 MB of heap per worktree at settle, including that worktree's parse cache. I did not re-sample x/tools at steady state.
  - The daemon (551 MB) and one-process-many-folders (545 MB) measured the same, which confirms §1.3.
  - Separate processes cost ~450 MB RSS each, against +110 MB in the daemon.
- **Disk grows linearly**, at +52% of the cold cache per worktree, despite identical content. That matches the URI-in-key analysis. The extra files are workspace packages only; deps and std are hits.
- **CPU per new worktree is roughly the cold cost.**
  - x/tools: 2.3–5 s per new worktree, against 0.87 s for a warm restart of the same path.
  - k8s: 59–131 s per new worktree, against 13.7 s warm.
  - So ~75–80% of per-worktree CPU is the cost of path-keyed caching.
- **RSS right after a cold load stays well above live heap** (x/tools 820 vs 346 MB; k8s 6.2 GB vs 0.85 GB after 5 min). A warm restart fixes it: 128 MB RSS on x/tools, 1.57 GB on k8s.

Not measured:
- Steady-state memory while *editing* (type-check churn).
- Behaviour with `staticcheck` on.
- More than 3 worktrees (x/tools) or 3 (k8s). I extrapolate linearly from the per-View cost, which the 2–3-worktree points support.
- Steady-state heap on x/tools (only sampled at settle).
- Linux: RSS reclaim may differ; all numbers are from macOS.
- Time-to-first-diagnostic per worktree: I recorded only LSP-quiet time, ~6 s for x/tools.

## 1.7 Options, ranked by payoff ÷ effort

| # | Option | Kind | Payoff | Effort | Notes |
|---|---|---|---|---|---|
| 1 | **LSP off by default; at most one gopls View per repo, on the worktree the human is focused on; idle-stop the rest** | editor policy | Very high: N worktrees cost 1 View | Low | Only for the *same path*: a warm restart is 0.9 s CPU on x/tools and 14 s on k8s. A **different** worktree is a full cold load (59 s on k8s). So "move the one View between worktrees" is expensive without option 5 or 6. This alone meets "won't burn my machine". |
| 1b | **Post-load restart**: restart gopls once after its first cold load settles | editor policy | High: k8s 7.2 → 1.6 GB RSS | Very low | Cause: the cold-load peak (all-workspace parse cache plus type-checking) is not returned to macOS for 5+ minutes (§1.6). Re-check on each gopls upgrade. |
| 2 | **Config pack** for every gopls we start: `memoryLimit` comfortably **above** the live set (e.g. 1.5× the observed warm heap); `maxFileCacheBytes` (e.g. 4 GB for big monorepos so worktrees don't evict each other); `directoryFilters` excluding nested worktree dirs, `node_modules`, `bazel-*`; shared GOMODCACHE/GOCACHE; no staticcheck | config | Medium | Very low | `memoryLimit` needs v0.24+. **Below the live set it thrashes the GC** (scenario 7), so it is a peak-shaver, not a cap. The governor enforces the real cap. |
| 3 | **Narrow folder**: open the package directory the user works in as the workspace folder, with `expandWorkspaceToModule:false` | config | High on monorepos: k8s 62 → 28 s CPU, 7.2 → 4.0 GB RSS, 335 → 120 MB disk | Low | Doesn't reduce per-worktree duplication (6b). Workspace-wide references and rename then cover only the subtree. Show that as a scope chip in the UI. |
| 4 | **Single shared daemon** for all our gopls clients | config | Low–medium: only the per-process fixed cost (~100 MB RSS each); per-View heap and CPU unchanged | Low | We are the only client, so one process with several workspace folders gives the same result without daemon discovery problems. Prefer that over `-remote=auto`. |
| 5 | **Editor multiplexer + shadow checkout + overlays** (§1.9) | editor code | **Very high**: one View for all worktrees; switching costs only the diff's reverse deps; cache entries stay valid | Medium–high (URI rewriting, overlay bookkeeping) | Can't serve two worktrees *simultaneously* from one View. Use K shadows (K=1–2) if needed. No gopls patch. |
| 6 | **gopls patch: relocatable cache keys + payloads** (§1.8) | gopls fork, upstream later | High for CPU and disk (≈80% of per-worktree CPU, all duplicate disk); nothing for heap | Medium (≈ 300–600 LOC + tests) | Upstreamable if done carefully. Fits the existing content-addressing philosophy. |
| 7 | gopls patch: honour `directoryFilters` in view selection (#81641 / CL 836465) | upstream | Avoids stray Views for nested worktrees | Tiny | Already proposed. Review it and +1 it. |
| 8 | gopls patch: share metadata / package handles across Views with equal relative layout | gopls fork | High for heap | Large; touches metadata graph identity (URIs everywhere) | Unlikely to be upstreamed. Not recommended before 5 is tried. |

## 1.8 What a gopls patch would change

Goal: worktree B's unchanged packages hit A's cache entries.

1. **Keys.** In `localPackageKey`, `typerefsKey` and `symbolKey`:
   - replace `fh.Identity()` (URI+hash) with `(rel(fileURI, moduleRoot), hash)` when the file is inside the package's module root;
   - also hash the module path and `go.mod` content hash;
   - keep absolute URIs for files outside a module root (GOROOT and modcache are already stable) and for cgo-generated files, whose `CompiledGoFiles` live in GOCACHE.
2. **Payloads.** Make the cached outputs relative, and rebase them on read:
   - **export data**: shallow export encodes `token.Position` file names. Write module-relative names, then rebase while decoding (the importer already builds a `FileSet`);
   - **diagnostics**: store URIs relative to the root;
   - **method sets**: `Filename` relative;
   - xrefs is already index-based.
   - Alternative: keep payloads absolute but add a relocation step on cache hit that rewrites the prefix. This is simpler, but needs care with `//line` directives.
3. **Hazards:**
   - `//line` directives;
   - `embed` patterns (they hash content, not path, but check);
   - packages whose identity depends on directory, i.e. GOPATH-mode;
   - test variants (`[foo.test]` IDs are path-independent);
   - vendored packages (relative to the module root is fine).
   - Add a `filecache` kind-version bump.
4. **Upstreamability: medium–good.** The maintainers chose content addressing on purpose (blog, `check.go` comments) and accepted "two instances can share this cache". A patch with a clear benchmark is a credible proposal; this doc's numbers can be its evidence. File an issue first ("gopls: cache keys should not include absolute paths of workspace files (git worktrees)").
5. **What it does not fix:** per-View steady heap (~0.42 GB on k8s), the transient load peak of re-checking only *changed* packages (small), and `go list` per View. Only the multiplexer (option 5) or option 8 fixes those.

## 1.9 Multiplexer design sketch (prototype first)

```
 worktrees (agents)                editor (lspmux)                         gopls (1 process)
 ┌──────────────┐  fs events  ┌────────────────────────────────────┐  LSP  ┌───────────────────┐
 │ repo/wt-a    │────────────>│ active = wt-b                      │──────>│ View: shadow/     │
 │ repo/wt-b ●  │             │ overlaySet(wt-b) = diff(shadow,wt-b)│       │ (base commit,     │
 │ repo/wt-c    │             │ URI map  shadow/<rel> <-> wt-b/<rel>│<──────│  never edited)    │
 └──────────────┘             └────────────────────────────────────┘       └───────────────────┘
```

1. **Shadow checkout.**
   - The editor owns `git worktree add --detach <cache>/shadow/<repo> <merge-base>`.
   - Never point it at a checkout the human or an agent edits: overlays from two sources would collide.
   - Move it forward with `git checkout --detach <new base>` when main moves far. That costs one incremental reload.
2. **Activation.**
   - For the focused worktree W, compute changed paths with `git diff --name-status <shadow-HEAD>` in W, plus untracked `*.go`, `go.mod`, `go.sum` and `go.work` files.
   - For each modified or added file, send `didOpen(shadow/<rel>, W's text)`.
   - For each deleted file, send an overlay containing only `package <name>`. This is a hack; a gopls-side "deleted overlay" would be cleaner.
   - Switching W→W′ sends `didClose` for files only in W's set and `didChange` for files in both.
   - gopls passes overlays to `go list -overlay` (`cache/load.go:369`), so new files and go.mod changes reload correctly.
3. **Live updates.**
   - Watch W with fsnotify. Agent writes become `didChange` on the overlay.
   - The human's buffer edits in W become `didChange` with versions straight from our rope.
4. **URI rewriting.**
   - Outbound: replace `file://W/` with `file://shadow/` in params.
   - Inbound: rewrite every `uri`, `targetUri` and `documentChanges[].textDocument.uri` back.
   - Files outside the repo (GOROOT, modcache) pass through unchanged.
   - Positions do not need mapping: the overlay *is* W's content.
5. **Limits.**
   - Only the active worktree gets diagnostics, so the others show "LSP: inactive".
   - Workspace-wide results (references, rename) are correct for W.
   - A worktree with a huge diff (a big rebase) behaves like a fresh View. Fall back to a real per-worktree View when the diff exceeds ~X% of packages.
6. **Prototype.** A Go binary `lspmux` between our client and gopls.
   - Measure switch cost (CPU and time to diagnostics) for small and large diffs on k8s.
   - Check correctness: go-to-def, references and rename across the URI map.
   - Expected: switch CPU is proportional to the changed packages' reverse deps, typically under 1 s, versus a full cold workspace for a new View.

---

# Part 2 — LSP lifecycle in the editor

## 2.1 How the references do it

Full survey (subagent, verified spot checks): Zed `crates/lsp/src/lsp.rs`, `crates/project/src/lsp_store.rs`, `crates/language_tools/src/lsp_button.rs`; Helix `helix-lsp/src/{lib,client,transport}.rs`; the old client of an earlier prototype.

| Aspect | Zed | Helix | Old client (an earlier prototype) | **Ours** |
|---|---|---|---|---|
| Server key | `LanguageServerSeed{worktree_id, name, toolchain, settings}` (`lsp_store.rs:284`) | name → `Vec<Client>` (`lib.rs:581`) | `{serverID, rootPath}` | `{spec, repoID, viewRoot}`; one View per repo via multiplexer |
| Start trigger | Lazy on buffer register, gated by `auto_start` plus per-server `Explicit` override (`lsp_store.rs:440-468`) | Lazy on doc open | Lazy on first `didOpen`, no gate | **Never automatic.** A click enables (lang, workspace); then lazy |
| Across roots/worktrees | Per Zed-worktree server; sub-roots via `workspace/didChangeWorkspaceFolders` | Adds workspace folders if the server supports it | One process per git worktree | One per repo (shadow), not per worktree |
| Sync | Honours capability; incremental from buffer edits; per-server snapshot ring, keeps 10 (`lsp_store.rs:3507`) | Incremental via `changeset_to_changes` | **Full text every keystroke**, capabilities never read | Incremental; ring of 16 |
| Encoding | UTF-16 only (`PointUtf16`) | Negotiates utf-8/16/32 | Implicit UTF-16 | Offer utf-8+utf-16 and use what the server picks; gopls = UTF-16 |
| Cancellation | Drop guard sends `$/cancelRequest` (`lsp.rs:1590`) | None | None; abandons the pending entry | ctx-driven `$/cancelRequest`; supersede per (doc, kind) |
| Timeouts | 120 s default (`lsp.rs:50`) | 20 s | 10 s requests; **2 s ctx also bounds `initialize`**, so a cold gopls never starts | Init 120 s; requests 10 s (interactive) / 60 s (rename/refs) |
| Crash | No auto-restart; failure status shown | Removed; restarted lazily on next open | Dead client kept forever; `cmd.Wait` ignored | Detect, fail pending, backoff restart ×3 / 5 min, then "Crashed" + button |
| Stop UI | Stop/restart per server and all; memory display (sysinfo, 5 s cache, `lsp_button.rs:71-110`) | `:lsp-stop`, `:lsp-restart`; tombstone prevents restart | None; stderr discarded | Status strip: RSS, CPU%, state, kill, restart, logs |
| Stale results | Map server version → retained snapshot, transform forward | — | **Edits applied blindly to the newest text after `ErrStaleRevision`** | Version-tagged results; map through edits or drop |

**Old-client bugs to avoid** (from the survey):
1. Workspace edits drop `documentChanges[].textDocument.version`, and re-apply at the newest revision after a stale error, so text silently corrupts.
2. `didChange` is sent after unlock from concurrent goroutines, so versions can go out of order. Requests are not ordered after their `didChange`.
3. `initialize` is bound to the caller's 2 s ctx and kills slow starts.
4. A spawn race starts duplicate servers.
5. `processId: nil` orphans servers. No shutdown on exit.
6. Data race on `workspaceEditHandler`.
7. Diagnostics are not cleared on close or exit.
8. `workspace/configuration` returns `[]`.

## 2.2 Design principles

1. **Off is a first-class state.** The editor must be complete without LSP (§2.4). LSP only *enriches*. No feature may block on LSP.
2. **Explicit consent per (language, workspace).** The click is remembered per workspace. A new worktree of an enabled repo inherits "enabled", but starts only when focused.
3. **Every server is visible and killable.** No hidden processes. Kill always works (SIGTERM, then SIGKILL after 2 s, process group).
4. **Budgets, not hope.** Memory and CPU caps are enforced by the editor. The server's own knobs (`memoryLimit`) are a first line, not the guarantee.
5. **Correctness over latency.** Never apply a result computed on another version without mapping it.

## 2.3 Resource governance

| Mechanism | Default | How |
|---|---|---|
| Visible usage | Always | Every 5 s, sample RSS and CPU% of the server process group (`proc_pidinfo` via cgo, or `ps -o rss,time -g`). Show them in a status strip; click opens the panel: state, uptime, open docs, restarts, last error, stderr tail, RPC log |
| Soft memory cap | gopls: `memoryLimit` = 0.8 × hard cap | Set in initialization options; needs gopls ≥ v0.24 |
| Hard memory cap | Per server 4 GB (configurable); global LSP total 25% of RAM | Over cap for 3 samples in a row → graceful shutdown, then kill. Mark "Stopped: over budget (5.1 GB)". **No auto-restart.** One click restarts |
| Post-load restart | On, for gopls | After the first cold load settles (CPU quiet for 10 s), restart once. The filecache is warm by then. On k8s this took 7.2 GB RSS down to 1.6 GB for 14 s of CPU. Re-open the open docs afterwards |
| Max concurrent servers | 2 per language, 4 total | LRU stop of the least recently focused |
| Idle shutdown | 10 min with no focused doc of that server | Shutdown. A warm restart is cheap (filecache), and it also drops post-load RSS bloat (820 → 128 MB on x/tools) |
| Battery | Pause when on battery and below 30% (configurable "pause on battery") | macOS: IOKit `IOPSCopyPowerSourcesInfo`, or poll `pmset -g batt` every 60 s. Pause = stop servers, show "Paused (battery)"; resume on AC |
| Agent pressure | Pause when ≥ N agents are actively running (default N = 6, from the harness session list), or when system load > cores × 0.9 for 30 s | Pause means `SIGSTOP` for short pauses (< 2 min, memory kept) and stop for longer ones. While paused, requests resolve immediately with "LSP paused", and features fall back to syntax |
| Kill | One click, plus "Stop all LSP" | Process group kill. Pending requests fail with `ErrServerStopped` |
| Debug | Always on | Start gopls with `-debug=127.0.0.1:0` and read the port from logs. Exposes heap, a GC button and pprof for bug reports |

## 2.4 Fully usable with LSP off

| Feature | LSP-off provider | Notes |
|---|---|---|
| Highlighting, folding, indentation, bracket matching | tree-sitter (Go grammar + queries) | Incremental reparse on rope edits; see `00-go-ui-foundations.md` |
| Outline / breadcrumbs | tree-sitter `tags.scm`-style queries | Per file, instant |
| Go to definition (local) | Syntax symbol index: per-file definitions from tree-sitter, keyed by **content hash** in a per-repo SQLite or flat-file store, so all worktrees share entries for identical files. Resolve by name + package dir + import alias | Badged "syntax" (may be ambiguous; shows a picker) |
| Find references (approx.) | Index identifiers + ripgrep-style search over the worktree | Badged "text search" |
| Workspace symbol search | The same index | Fast across worktrees |
| Search / replace | ripgrep-like Go implementation (or shell out to `rg` if present), respecting `.gitignore` | |
| Format | `gofmt` via `go/format` in-process (no server) | Cheap and always on for Go |
| Diagnostics | `go/parser` syntax errors in-process; optional `go vet` on save as a job | Type errors need LSP or a build |

Each feature has a `Source` field (`LSP`, `Syntax`, `Text`). When LSP comes up, results upgrade in place.

## 2.5 Protocol core

- **Transport.**
  - Standard `Content-Length` framing.
  - One writer goroutine reads from an **ordered outbound queue**, and one reader goroutine.
  - Server→client requests are handled on a separate worker, never on the reader. That avoids the old deadlock.
  - Unknown server requests return `MethodNotFound`. `workspace/configuration` returns one item per requested section.
- **Ordering.**
  - The document version is assigned, the change encoded and the message enqueued **under the document lock**, in one step.
  - Requests that depend on the document are enqueued after it. The single queue then guarantees `didChange(vN)` reaches the server before any request made at vN.
- **Incremental sync.**
  - Each rope edit becomes a `TextDocumentContentChangeEvent{range, text}`, with the range computed against the *pre-edit* snapshot in the negotiated encoding.
  - Multi-cursor edits are sent in reverse document order within one notification.
  - Coalesce edits within a 30 ms window into one `didChange`, but flush right away before any request.
  - Full-text resync on line-ending change, on mismatch suspicion, or when the server only supports Full.
- **Version ring.**
  - Keep the last 16 `(version, rope snapshot, edits-since)` per (doc, server). This is cheap with a persistent rope.
  - Every result is tagged with the version it was requested at: edits, code actions, diagnostics (`publishDiagnostics.version`), hover ranges, completion edits, inlay hints.
  - Apply means map through the edits since; if the range was touched, drop the result (or re-request).
  - `WorkspaceEdit.documentChanges[].textDocument.version` must match a ring entry, or the edit is rejected with a toast.
- **Cancellation and debouncing.**
  - Every request takes a `context.Context`. On done, send `$/cancelRequest` and drop the late response.
  - **Supersede per (doc, kind)**: a new completion, hover or signature-help request cancels the previous one.
  - Debounce: hover 250 ms dwell. Completion fires immediately on trigger characters, otherwise 50 ms after typing stops. Inlay hints, semantic tokens and code lens wait 400 ms idle and only for the visible range. Document highlights wait 150 ms.
- **Timeouts.**
  - `initialize`: 120 s, separate from any UI ctx.
  - Interactive requests: 10 s. References and rename: 60 s.
  - Shutdown: 2 s, then `exit`, then kill.
- **Crash and restart.**
  - Reader EOF or process exit → fail pending requests (`ErrServerExited`), clear that server's diagnostics, and set state `Crashed`.
  - Restart automatically with backoff 1 s, 5 s, 25 s, at most 3 times in 5 min. After that, stay `Crashed` until clicked.
  - On restart, re-`initialize`, re-open all docs that are still open (version reset to the current rope version, full text), and re-add workspace folders.
  - Never auto-restart after a *governor* kill.
- **Init params.**
  - Real `processId` (gopls exits when the parent dies).
  - `general.positionEncodings: ["utf-8","utf-16"]`.
  - `workspaceFolders`, `workDoneProgress`, `didChangeWatchedFiles.dynamicRegistration` (we watch; gopls's `fileWatcher` stays "off", which is client-driven).
  - `textDocument.publishDiagnostics.versionSupport`.
- **UTF-16.**
  - Our rope stores bytes, and each chunk caches `(bytes, utf16Units, newlines)`.
  - `Position{line, character}` → byte offset: find the line start (newline index), then walk that line's chunks by UTF-16 units, scanning runes only within the final chunk. Reverse similarly.
  - Surrogate pairs: a position inside a pair snaps to the rune start.
  - Fuzz against a naive implementation.

## 2.6 Go interface sketches (signatures only)

```go
package lsp

type LanguageID string
type ServerSpecID string
type Encoding uint8 // EncUTF8, EncUTF16, EncUTF32

type ServerSpec struct {
	ID          ServerSpecID
	Languages   []LanguageID
	Command     string
	Args        []string
	Env         []string
	InitOptions map[string]any        // e.g. gopls memoryLimit, directoryFilters
	RootMarkers []string              // "go.work", "go.mod"
	Settings    map[string]any        // answers workspace/configuration
}

type ServerKey struct {
	Spec     ServerSpecID
	Repo     RepoID   // git common dir identity, shared by all worktrees
	ViewRoot string   // shadow checkout path (multiplexed) or worktree path
}

type State uint8 // Disabled, Stopped, Starting, Running, Idle, Paused, Crashed, OverBudget

type ServerStatus struct {
	Key        ServerKey
	State      State
	PID        int
	RSSBytes   uint64
	CPUPercent float64
	StartedAt  time.Time
	LastUsed   time.Time
	Restarts   int
	LastError  string
	OpenDocs   int
	ActiveTree WorktreeID // which worktree the shadow currently mirrors
}

// Manager owns lifecycle. It never starts a server unless Enable was called for (lang, workspace).
type Manager interface {
	Enable(ctx context.Context, ws WorkspaceID, lang LanguageID) error
	Disable(ws WorkspaceID, lang LanguageID)
	Kill(key ServerKey) error
	Restart(ctx context.Context, key ServerKey) error
	StopAll()
	Focus(ws WorkspaceID, tree WorktreeID) // drives multiplexer activation and idle timers
	ClientFor(doc DocID) (Client, bool)     // false when disabled/paused: caller uses syntax fallback
	Status() []ServerStatus
	Subscribe(fn func(Event)) (cancel func())
}

type Policy struct {
	SoftMemFraction   float64       // memoryLimit = fraction * HardMemBytes
	HardMemBytes      uint64
	TotalMemBytes     uint64
	MaxServers        int
	IdleTimeout       time.Duration
	PauseOnBattery    bool
	BatteryThreshold  int
	PauseAtAgents     int
	SampleEvery       time.Duration
}

type Governor interface {
	SetPolicy(Policy)
	Observe(samples []ProcSample, env EnvSignals) []Action // pure: easy to test
}
type ProcSample struct{ Key ServerKey; PID int; RSS uint64; CPUTime time.Duration; At time.Time }
type EnvSignals struct{ OnBattery bool; BatteryPct int; RunningAgents int; LoadAvg float64; Cores int }
type Action struct{ Key ServerKey; Kind ActionKind; Reason string } // Stop, Kill, Pause, Resume

// Client is one JSON-RPC connection. All methods are safe for concurrent use; ordering is by call order.
type Client interface {
	Capabilities() ServerCapabilities
	Encoding() Encoding
	Notify(method string, params any) error
	Call(ctx context.Context, method string, params, result any) error // ctx done => $/cancelRequest
	OnNotification(method string, fn func(json.RawMessage))
	OnRequest(method string, fn func(ctx context.Context, params json.RawMessage) (any, error))
	Done() <-chan struct{}
	Err() error
}

// DocSync turns rope edits into protocol traffic and keeps the version ring.
type DocSync interface {
	Open(doc DocID, snap rope.Snapshot, version int32) error
	Change(doc DocID, before rope.Snapshot, edits []rope.Edit, after rope.Snapshot, version int32) error
	Save(doc DocID) error
	Close(doc DocID) error
	Snapshot(doc DocID, version int32) (rope.Snapshot, bool) // ring lookup
}

// Versioned results are mapped to the current text or dropped.
type Versioned[T any] struct {
	Doc     DocID
	Version int32
	Value   T
}
func MapForward[T Rangeable](r Versioned[T], cur rope.Snapshot, ring DocSync) (T, bool)

// Position conversion against our rope.
type PosConv interface {
	ToLSP(s rope.Snapshot, byteOff int, enc Encoding) protocol.Position
	FromLSP(s rope.Snapshot, p protocol.Position, enc Encoding) (byteOff int, ok bool)
}

// Multiplexer (Part 1 §1.9): one gopls View serving the focused worktree via overlays.
type Mux interface {
	Activate(ctx context.Context, tree WorktreeID) error // compute diff vs shadow, send overlay set
	Deactivate(ctx context.Context) error
	RewriteOut(msg json.RawMessage, tree WorktreeID) json.RawMessage // worktree URIs -> shadow
	RewriteIn(msg json.RawMessage, tree WorktreeID) json.RawMessage  // shadow URIs -> worktree
	OnWorktreeFSChange(tree WorktreeID, paths []string)
}

// Features ask providers in order; LSP is optional.
type Navigator interface {
	Definition(ctx context.Context, doc DocID, off int) ([]Location, Source, error)
	References(ctx context.Context, doc DocID, off int) ([]Location, Source, error)
}
type Source uint8 // SourceLSP, SourceSyntax, SourceText
```

## 2.7 Build order

| Step | Deliverable | Done when |
|---|---|---|
| 1 | Rope UTF-16/UTF-8 position conversion + fuzz tests | Matches a naive converter on 1M random edits, including astral characters |
| 2 | Syntax layer: tree-sitter highlight, outline, shared content-hash symbol index, text search | Navigation works on k8s with LSP off; index shared across worktrees |
| 3 | JSON-RPC core: ordered queue, cancellation, timeouts, crash detection, stderr ring | Tests against a fake server (reorder, crash, slow init, server→client requests) |
| 4 | DocSync with incremental changes + version ring + `MapForward` | Property test: random edits interleaved with delayed results never corrupt text |
| 5 | Manager + Governor (pure, table-tested) + status strip UI with kill/restart | Off by default; click enables; over-cap kill and idle stop observed with gopls |
| 6 | gopls features: diagnostics, hover, definition, references, completion, rename, code actions, formatting | Results badge `LSP`; fallback is seamless when paused |
| 7 | **`lspmux` prototype** (shadow + overlays + URI rewrite), measured on k8s with 5 worktrees | Memory ≈ 1 View; switch cost and correctness tables written to this doc |
| 8 | Decide on the gopls patch (§1.8): issue upstream with numbers; prototype in a fork if mux has gaps | Benchmark: worktree B cold-start CPU drops ≥ 70% |

**Recommendation.**
- Ship steps 1–6 with policy option 1 plus the config pack (option 2). That already meets "click to enable, won't burn my machine".
- Prototype `lspmux` (option 5) next. It is the only option that removes the per-worktree heap without a gopls fork.
- Open the upstream issue for relocatable keys (option 6) with these measurements attached, and support CL 836465.
- Do not bet on daemon mode: we are the only client, so one process with folders gives the same result.
