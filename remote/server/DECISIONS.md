# remote/server DECISIONS

## 1. Zero UI/view dependencies
`remote/server` runs on remote Linux or macOS machines and imports only `view/filestore`, `wire`, `remote`, and `internal/safego` — never any UI toolkit, `ui`, or `view`. Enforced by `wire/imports_test.go`.

## 2. Canonical root confinement (macOS `/var` -> `/private/var` and symlink escapes)
At `New`, `Options.Root` is resolved once via `filepath.EvalSymlinks` to `canonRoot` while also retaining `rawRoot`. Every incoming path is confined against `canonRoot`:
- `..` segments and NUL bytes are rejected immediately with `wire.ErrOutside`.
- Both `/var/...` and `/private/var/...` spellings of paths inside `Root` resolve under `canonRoot` and succeed.
- Symlinks (both existing targets and dangling symlinks, up to 32 hops) are resolved and checked against `canonRoot`; any target outside `canonRoot` is rejected with `wire.ErrOutside`.

## 3. Per-stream watch poller (B4 / C10)
Each `ServeStream` owns its own `subs` map and stops all pollers before `ServeStream` returns, so a dropped client never leaks server goroutines. On every poll, `lookWatch`:
- Re-checks symlink resolution and target confinement (so a symlink retargeted to a different file fires `fs.note`, and a symlink retargeted outside `canonRoot` is never read).
- Hashes files `<= 1 MiB` and any file whose `ModTime` or `ChangeTime` is within the 2-second racy window (or in the future), so same-size rewrites within 2 s always fire `fs.note`.

## 4. Extensibility via `Register`
`Server.Register(op, handler)` lets Phases 2–4 attach quick-open, cross-file search, `kgz` relay, review/changeset, and lookup handlers on the same `wire.Peer` stream.

## 5. Lazy `index/workspace` and stock `cmd/kgz` relay (Phase 2)
- `Server` lazily opens `index/workspace.Workspace` (`workspace.Open`, falling back to `workspace.OpenFolder` for non-git directories) on the first `index.paths`, `index.search`, or `kgz search` call, and releases it in `Server.Close()`. Both `PathsResp` and `wire.LookupResult` are bounded to the peer's negotiated `Request.MaxFrame()` (minus framing headroom).
- `ServeDTListener` and `ServeDTConn` speak the standard `wire` protocol (`wire.ServeListener` / `wire.Serve`) with `s.ws` so stock `cmd/kgz` works unchanged and rejects mismatched `DT_WORKSPACE` at handshake.
- `kgz search` runs locally on the server; `kgz open`, `kgz show`, `kgz comment`, `kgz resolve`, and `kgz search --show` relay `ctrl.show`/`ctrl.resolve`/`ctrl.comment` over `Server.activePeer`, failing fast with `wire.ErrClosed` when disconnected.
- Active peer handoff compares pointers on exit (`if s.activePeer == p { s.activePeer = nil }`) so an older `ServeStream` exiting after an overlapping reconnect never clobbers the newer peer.
- Incoming `kgz` paths (both `Refs` and `Text` references extracted via `wire.ExtractRefs`) are confined and normalized on the server: paths inside `s.canonRoot` become workspace-relative POSIX paths (handling macOS `/var` <-> `/private/var` and APFS case-folding), and paths that escape `s.canonRoot` (including symlink+`..` escapes) are rewritten to `"/"` so client-side lexical `path.Clean` can never collapse them back inside the workspace root.

## 6. Remote review loading, subdir confinement, HEAD pin, and R61 freshness cache (Phase 3)
- `review.load` resolves `base` from `req.Base`, then `s.ws.Base`, then `"HEAD"`, runs `changeset.Load` with `Options.Confine = true` and `wsfacts.GatherSubdir` on `s.canonRoot` (so subdirectory servers never read or leak files, paths, or `Moved` results outside `s.canonRoot` and report all paths relative to `s.canonRoot`), collects `Tracked` paths for `cs.Files`, and returns `{ChangeSet, Facts, Tracked}` inline or via `Request.WriteBulk` (with SHA-256) whenever the JSON exceeds `min(BulkThreshold, req.MaxFrame()-512)`.
- `review.head` returns `changeset.HeadID` (or `NotRepo` for non-git folders) so `embed` pins remote `HEAD` at `New` when `Options.Base == ""` (R89).
- Loaded `*changeset.ChangeSet` values are kept in a bounded FIFO cache (`maxReviewCache = 4`, cleared on `Server.Close()`) keyed by `ReviewID` so `review.moved` can run `cs.Moved(ctx)` on the server. Unknown or evicted IDs return `wire.ErrNotFound`.

## 7. Lazy remote lookup service with R89 limits (Phase 4)
- `Server` lazily initializes `index/lookup` + `lookup/front.Shared` (`LockDir`, `LookupMode`, `LookupIdle`, `LookupCap`, `LookupMemLimit`) + `lookupwire.NewFedTracked` on the first lookup, search or mode call (search goes through it too, overlays fed first, so it answers as lookup/serve does), reusing `ensureIndexWorkspace`; `gopls` itself never starts until the first `Refs`/`Def`/`At` question in `ModeGopls`. `Server.Close()` releases the `front.Handle`.
- `remoteFeed` mirrors `lookup/serve.feed` without importing `ui/` or `text/buffer`; each request (search included) feeds its own overlays through its own feed (`feedOf`, no shared slot) under a shared `*lookupwire.FedTracker` used by both `lookupwire.Lookups` and `handleLookupRename` (which verifies `!tracker.Moved(gen)` after `h.Rename` so concurrent lookups/renames never corrupt `Changed` or `FedRev`, R75b). `Large: true` stubs mark `dirty[name] = -1` and increment `large` (plus any `Omitted` count) so `Stale: true` and `NoteUnfed` are never lost.
- `Omitted > 0` names no file, so the unsaved state is not known: like a request with no overlays, nothing is fed, everything fed is closed and answers carry `noteUnsavedUnknown`; every named file is Dirty -1. `omittedStale` marks every hit of an answer (Layer set; a gopls refusal, Fallback set, is left as it is) Stale and adds the omitted count to the index's unsaved count. A rename with `Omitted > 0` refuses with `noteUnsavedUnknown` (a refused close is said first). A rename with `HasOverlays` false feeds nothing and refuses whatever gopls returns (gopls's own errors come first). Limit (host lead 2026-12-08): a by-name def whose one definition sits in an omitted file asks gopls on disk; the answer is Stale and says unsaved edits are not known. Its two tests are skipped by name (`zz_skips_test.go`).
- `fitLookupWireResult` bounds the marshaled `remote.LookupWireResult` (including `GroupsMeta`) to the peer's negotiated `Request.MaxFrame()` minus headroom so small frames truncate cleanly without `ErrTooLarge`.
- Non-git folders wrap lookups in `searchOnly` (refusing `Refs`/`Def`/`At` with `wire.ErrUnsupported`). `dtBridge.Refs`/`Def` query `lookup.unsaved` from the active client peer (2 s timeout) when connected so remote `kgz def`/`kgz refs` respect unsaved client edits (R67a), and run cleanly on disk when disconnected.

## Tours over the bridge (2026-11-28)

A `ShowTour`'s stops are normalized as a `ShowRefs`'s references are (`normalizeRef`), on a copy
of the parts; the editor's own checks then refuse what is missing or outside. Not tested over a
real remote link (no remote test touches tours yet).
