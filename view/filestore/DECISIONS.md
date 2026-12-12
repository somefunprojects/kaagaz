# view/filestore: decisions and doubts

## Stat-keyed watch with per-watch staggered slow sweep (watch-stat, 2026-12-04)

**Change:** `Local.Watch` no longer reads and SHA-256s every open small file on every poll tick.
Each `Watch` keeps its own goroutine and delivers `fn` synchronously as before (no shared poller,
so a hung folder, slow `OnPanic` report, or churn of other watches can never stall or starve
another watch):

- **Fast path:** each tick stats the file (`dev, ino, size, mtime, ctime` plus the rest of
  `Identity`'s stat hints; a single `stat(2)` call via `pathStatter` when `Root == ""` and no
  held `At` is passed). A file is read and hashed only when its stat differs from the stat it last
  hashed under (keeping the 1 MiB `smallFile` cap: files over 1 MiB are never hashed by `Watch`,
  matching the previous `look`).
- **Slow sweep:** because stat can lie (same size, mtime, ctime, and inode with different bytes,
  e.g. a live `mmap` write before unmap/flush), each watch keeps a local tick counter and a
  registration phase and re-reads/hashes in full once `liveWatches` ticks have passed since its last full look (a counter, so a change of N cannot starve it; review/watch-stat-2)
  (`liveWatches` is one process-wide atomic count). Every open small file is re-hashed within
  about `liveWatches × Poll`, and closing or opening other documents cannot starve it.
- **State added:** each watch goroutine's last observed `Identity` and tick counter, plus two
  atomic counters (`liveWatches` and `watchPhase`). Nothing else.
- **Why this is safe (and why R15's "small open files are hashed on every poll" is superseded
  here):** safety no longer rests on the watcher. Rule W (`view/DECISIONS.md`, R109 amendment)
  re-checks directory entry identity and content hash at the write, inside `Local.Replace` under
  `lockTarget`. A lying stat can delay being told about an outside change by at most about one
  sweep (`liveWatches × Poll`); it can never cause a save to write over the wrong bytes. (R16 and
  R22.5 govern the `{review}` ledger's content manifests, not this file watcher.)
- **Review fix round (`zz_wst_shared_poller_test.go`):** the initial shared-poller implementation
  failed four review tests (hung stat or slow `OnPanic` stalling other editors, churn
  starving the shared cursor, and an async `drain` reset racing `notify`). Removing the shared
  poller and async delivery closed all four by construction; one callback at a time is held by
  `watch_stat_restated_test.go`.
- **Later options (not built here):** OS file events (`FSEvents` on macOS, `inotify` on Linux)
  and slower polling while the editor is unfocused; and one poller per editor (per Local) with a
  deadline on each stat, about 28 ms CPU/s at 500 docs instead of 85, at the cost that one hung
  file delays that editor's other notices. Not queued (the front, 2026-12-04: isolation is worth
  more than the last 25 ms). Idle bar: ui/idlealloc_measure_test.go `idleBar`.
