# lookup/front decisions

The front (note 16 §12, R49, R53): the `lookup.Answerer` over stock gopls, in the editor's server
process. It talks to gopls only through `lookup/goplsclient`.

## Shape
- One gopls per repository, keyed by `workspace.ID.Common`; one folder per worktree root
  (`workspace.Open` from the file's directory). A query needs a go.mod or go.work between the
  file's directory and the root, else `ErrNoFolder`.
- gopls starts with no folders (`initialize` with an empty list); each folder is added with
  `didChangeWorkspaceFolders` by the first query that reaches that gopls for it, so the first
  folder and later ones take one path. Checked with gopls v0.24.0 (TestRealGopls).
- Only `Definition`/`References` start gopls (R49(1)); `Open` never does. `Open` sets or
  replaces an overlay; paths that are not Go or module files are ignored. Overlay versions are
  not stamped on answers (R49b); the Service flags hits in the caller's dirty paths. `Close`
  drops an overlay (didClose if sent), so gopls reads the file from disk again; it is not
  replayed. `Close` finds the overlay by the path `Open` was given (or its real path) among the
  known folders, not by routing: the file or its directory may be gone (rev-feed: a directory
  away for a moment made the close fail and the overlay live on).
- The caller is lookup/serve's feed (b-feed), for the standalone window and an embedded editor
  alike: before every request it lists the editor's unsaved buffers (`ui.Control.Unsaved`, no
  frame needed), `Open`s each Go one whose text changed since the last request (full text, a
  feed-wide increasing version) and `Close`s each one fed before but no longer unsaved (saved or
  closed). Pulled at request time: typing sends nothing, and many edits between two requests
  are one send. Overlays go no other time (gopls's diagnostics are not used). A close the
  front refuses stays pending: tried again before each request, and said in one note while it
  fails. Buffers are named by internal/fileid (a symlink's buffer is its target, the name hits
  come back with); one over workspace.MaxFile is not fed (gopls reads disk) but is Dirty at -1
  (changed, not fed: its hits are Stale), with R49b's note for a Go one.
- After a crash or an idle stop, the next query restarts gopls and re-adds its own folder with
  its overlays replayed; other folders are re-added by their own next query (lazily, R49b).

## A query waits for gopls; no warm-up (R49b)
- Reversed for a person's own open of a Go file only (R124): lookup/serve's openFunc asks the
  click's own Definition at 1:1, answer dropped, when the worktree's status is "", "stopped: idle"
  or the "stopped" SetMode leaves on a return to ModeGopls with no gopls holding the worktree. It
  is a click's question (same start, claim, statuses, failure words). Handle.ModeStopped tells that
  "stopped" from the others: SetMode's own push marks it (pushAs, under h.mu), every later push
  clears it, a repeated "stopped" too (before push's early return on the same status), and
  StopNow clears it with its stopGen raise. pushAs marks before its released check, so a released handle
  (status "off") can read ModeStopped true; nothing starts from it, as serve's life ends first
  (round-4 review SMALL, named, not mended). A file gopls's build leaves out is asked too: its "no
  package metadata" counts as ready (lookup/serve/DECISIONS.md).
- The query that finds no gopls starts it in the background and waits for the start within its
  own context; queries meanwhile wait on the same start. The Service's budget cuts the wait and
  says "gopls slow (>budget)"; `ErrLoading` and the `workspace/symbol` warm-up were deleted.
- The folder add and build reading (`go env`) run in the query, under the folder lock, right before the request. gopls then answers only after its load: in v0.24.0
  `Snapshot.MetadataForFile` (Definition) and `Snapshot.ReverseDependencies` (References) call
  `awaitLoaded`, which waits for the view's initial workspace load. TestRealGopls asks
  References first, right after the add, and gets every reference.
- A failed start is reported once as `RetryError{"crashed"}`; a query after `failBackoff` starts
  again ("A gopls that crashes again and again" below).

## Feeding gopls from the index snapshot (R49b; replaces R49(3)'s sequence stamps)
- The Service takes one `workspace.Refresh` snapshot per query and passes it with the
  position. The front keeps `sent`, the Go-relevant files (.go, go.mod, go.sum, go.work,
  go.work.sum) of the last snapshot it forwarded, by content hash. A query diffs the new
  snapshot against `sent` and forwards created/changed/deleted as one `didChangeWatchedFiles`
  before asking. One walk per query (the index's), no stat, no time window. The front's own
  tree walk (`scan`), `Seq`, the sequence stamp and the untrackable-file error are deleted.
- The Service checks the answer against the same snapshot (guard, classes, the name at each
  hit). gopls may have read a file after the snapshot (newer bytes): positions that no longer
  hold the asked name in the snapshot are Stale; nothing is mapped (R49(2)).
- A snapshot of another worktree than the file's is `ErrBadRequest`.
- **Narrowed promise:** the snapshot skips gitignored files, files over `workspace.MaxFile`
  and symlinks, so their edits never reach gopls (gopls reads them from disk). Every query
  counts the Go-relevant ones gopls may load (`unfed`), as of that query's snapshot: the files
  the snapshot's walk skipped (`IgnoredPaths`, `Skipped.TooLarge`, `Skipped.Symlinks`, kept as
  paths for this). The collapsed untracked folders (index/workspace) are counted as folders
  (`Answer.UnfedDirs`). Gitignored folders are neither walked nor counted (manager's ruling,
  2026-11-26: ignoring them is the person's choice and gopls skipping them is expected; the
  walk cost 219 ms per query with a 200k-file `dist/`, 19 ms -> 0.75 µs with a 20k-file one). Nothing under `.x`, `_x`, `testdata`, `node_modules` (gopls skips
  them) is counted. The Service then says, once per answer, "Go files that are gitignored or
  over the size limit are not fed to gopls; answers may miss edits to them (N here; K
  untracked folders not looked in)". None counted, nothing said. (rev-cut:
  counted at the load only, a file that became unfed later was silent until restart.)
- Go files inside a gitignored folder are no longer said (before, the walk counted them).
- **Doubt (the load holds the folder lock):** `go env` and the folder add run
  under `f.mu`, which a concurrent query of the same folder waits for without its context: on a
  large tree it may overrun its budget by that much (once per load).
- A batch cut by the query's context, or failed, may still be written whole (goplsclient finishes
  a write once begun): each of its files is marked `resend`, so the batch goes again and asIs
  refuses until it has (gopls takes a repeated change as a change). Keeping the old entries was
  wrong: an undo to the old bytes then never went (review round 1, TestZZResendCtxCutMidBatchWrite).
- `sent` holds the bytes the walk read; gopls reads the disk itself, later. A change in between
  that later returns to the walk's bytes (an edit undone, a branch switched and back) would leave
  gopls on bytes `sent` does not name, never sent again (front ruling 2026-12-10). So `recheck`,
  once the question after a send is over (on every return; "no identifier found" counts as an
  answer): (a) hashes the batch's files again and marks each that differs (or the whole batch, if
  the question was not answered) `resend`, a hash no file has, so it goes again; (b) after a load,
  at the first answer (asIs says "gopls loading" until then), stats every file of the load's table
  and marks each whose mtime is not before the walk's start. recheck never takes `f.mu` (a feed or
  Open may hold it across a stuck pipe write): marks queue under their own lock and the next send
  or asIs applies them first, only if gopls is still the one checked and the entry still the one
  checked. On R64: mtime here only ever sends more, never vouches a file fresh; a change that
  leaves its mtime before the walk's start (a coarse or restored mtime) is missed. recheck's reads
  and stats run on a helper the question waits for until its ctx ends or 2 s pass (a stalled
  mount); a file not checked in time goes again, and a helper stuck in a read is left behind.
- Accepted limit (host lead, 2026-12-10): a file created and deleted inside a load (a branch
  switched during it and back, a file only the other branch has) is unknown to the table, so gopls
  is never told it is gone. Skipped: TestZZResendLoadSweepCreatedThenDeletedFile,
  TestZZResendLoadFileOnlyOnOtherBranch.
- Accepted (host lead, 2026-12-10): a mark queued while a question is in gopls is not applied by
  that question's own second asIs check; a "no identifier found" answer then comes back, never a
  wrong jump (the class exists on editor). Skipped: TestZZResendR3NoIdentAnswerSkipsMarkQueuedDuringCall.

## One gopls per repo across editors (R49a)
- With `Options.LockDir`, starting gopls first takes `flock(LOCK_EX|LOCK_NB)` on
  `LockDir/lookup-<first 8 bytes of sha256(ID.Common), hex>.lock` and writes "pid Owner". The
  lock is held while gopls runs and released once it is gone (idle stop, crash, Shutdown, failed
  start). Held elsewhere: `ErrElsewhere`, nothing started; the next query tries again (the
  service lists the name's definitions from the index for def and refs meanwhile: index/lookup elsewhere). The kernel
  drops an flock when its process dies, so a stale file never blocks.
- Routing a second editor's lookups to the owner over the wire is not built here (the brief
  chose the ErrElsewhere sentence).

## Errors
- `ErrOff`: `Off`, no gopls binary (`Binary`, else PATH, else `$(go env GOPATH)/bin/gopls`), or
  after `Shutdown`. Nothing is started and no record kept.
- `goplsclient.ErrExited` → `RetryError{"crashed"}`; the dead client is dropped and reaped; the
  next query restarts. `ErrClosed` (an idle stop or Shutdown under a query) →
  `RetryError{"restarting"}`.
- gopls's "no identifier found" RPC error → `ErrNoIdent`. gopls v0.24.0 returns it for
  References at a comment; Definition at a comment or keyword answers no locations, no error.
- Locations as computed: lines and byte columns +1; `ColumnsUnconverted` → `Loc.Unconverted`
  (the column is then UTF-16, R64a). Nothing dropped or remapped.
- `Answer.Build`: `go env GOOS GOARCH GOFLAGS` in the folder at each load, plus ` tags=...`
  from a `-tags=` entry in GOFLAGS; "" if go env fails. The same one `go env` (`goEnvIn`, with
  `Options.Env` as gopls gets it) gives GOROOT, GOMODCACHE (real paths) and GOVERSION, kept in
  `folder.env` until the next load: the External roots (R75 #6 amended). `go` is found on this
  process's PATH, as gopls finds it (Env is nil in every caller today), in the folder gopls runs in.
- An outside position (`Loc.Outside`, an External file asked from) is routed by the snapshot's root
  and asked only if its real path is a regular file under that gopls's roots (`outsideFile`); else
  `lookup.ErrOutside`.

## Lifecycle and limits (h4, 2026-11-24; replaces the 30-minute whole-process idle stop)
- One Front per process and lock dir (`Shared`); lookup/serve gives each editor a `Handle` on it
  (mode, `StopNow`, status, `Release`). Two editors of one repo in one process share its gopls;
  before, each editor had its own Front and the second got ErrElsewhere. `New` stays: a Front of
  its own, which counts as another process for the locks (tests use that).
- Idle is per worktree (default 15 min): a folder with no question for Idle is removed
  (`didChangeWorkspaceFolders`, its overlays didClosed, replayed at its next load); gopls exits
  when it holds no folder and no question is in flight. A gopls started for a question that
  never added its folder goes after Idle too. One tick loop per Front (period Idle/4, 5 ms to
  1 s) runs only while a gopls runs or starts: no wake-ups when none does.
- A handle's folders are counted (`users`). A mode other than gopls drops those no other handle
  uses at once (in the background); a gopls whose editors all left during its start goes when
  the start ends. `Release` (Close, Sleep) drops nothing: the folder stays in gopls, and gopls
  runs on, until the idle tick (gopls-keep, 2026-12-01: coming back to a worktree cost 6-8 s
  on kubernetes, every time, to reload its view). The cost is gopls held up to Idle after the
  last editor of a repo closes (1-5 GB on kubernetes); dropping a view never lowered gopls's
  RSS while gopls ran for other worktrees, so keeping it costs nothing then. A record gopls
  never loaded is forgotten at Release; one it held, when the tick drops it. `Release` never
  blocks: embed's Close path is not slowed.
- A stopped gopls holds its lock until reaped; a question meanwhile waits for that (within its
  context) before starting another, so one repo never has two (before, a question right after
  an idle stop could start a second one, or get ErrElsewhere from its own front).
- **Cap** (`Cap`, default 3, across processes, lock.go): the held R49a locks are the live slots
  (flock dies with its process, kill -9 included; stale files count for nothing). A start
  counts them under `LockDir/lookup.slots` (a blocking flock held for the count only). A lock's
  mtime is its last question. At the cap the start is refused (`RetryError` "waiting for a free
  slot (n of K running)" → index answers, status "stopped: cap") and the least recently asked
  holder is asked to stop by `lookup-<hash>.stop`; its front sees it at the next tick (≤ 1 s,
  at once in-process) and stops it. The request stays until that lock is released, so a slot
  on its way out is not asked twice. A request not taken in 10 s (an older front that does not
  tick) leaves that slot counted and never asked again. Chosen over asking through the holder's
  socket: no new wire op, works for dt/dtreview fronts that serve no lookups, bounded by the tick.
- **Memory** (`MemLimit`, off by default): every 5 s, a gopls with no question in flight whose
  macOS phys_footprint (proc_pid_rusage; note 16: footprint, not ps RSS) passes the limit is
  stopped ("stopped: memory"); the next question restarts it warm (~1.3 s CPU, ~227 MB, note 16).
  Not GOMEMLIMIT/`memoryLimit`: below the transient peak that costs 6-9x CPU (note 04). Lazy
  restart: no CPU on worktrees nobody asks about, and promise 1 holds. The gopls that follows a
  memory stop is not checked (no restart loop when the steady state is above the limit).
  Elsewhere than macOS it does nothing.
- Status per editor (its worktree): off, starting, loading (added to gopls, no answer there
  yet: gopls loads the worktree's packages at the add, 6-40 s on kubernetes), ready, stopped (stop-now; or gopls mode came
  back), stopped: idle, stopped: cap, stopped: memory, elsewhere, failed. Set under the repo's
  lock, so statuses follow the state they say; sent once per change, in order, by one goroutine
  per handle that holds no lock (the callback may block or call the handle).
- A start is a record (`startRec`): every question waiting on it gets its outcome. Stopped by
  stop-now: all get "gopls stopped" and status stays "stopped"; the next question is a new,
  explicit start. Failed: all get "gopls crashed", and questions for the next 3 s
  (`failBackoff`) get index answers without a start; one after that starts again. A crash
  under a question is reported to that question; the next restarts, bounded by the restart
  guard below. No timer restarts; a stalled write is goplsclient's watchdog's (a crash).
  (rev-h4: the outcome was read once and cleared, so a second waiter started again.)

## A gopls that crashes again and again (the front's ruling, 2026-12-15 late)
- Promise: the next question after a first crash starts a fresh gopls at once. From the second
  crash with no answered question between, gopls questions hear "crashed" (as-is and hover:
  "gopls crashed"; Search and by-name answers come from the index) for `failBackoff` (3 s),
  doubled for each further crash, to 64 times (192 s; the shift is capped at 6, so no
  overflow). An answer resets the count. Before: a gopls dying at each start was started again
  by every question (19 starts in 20 s at a click a second, a fake gopls on editor).
- A crash is `stopRepo(StatusFailed)` of a running gopls: `ErrExited` under a question or
  outside one, the watchdog's kill of a stalled write included (it is heard as `ErrExited`).
  Counted once per gopls: a second report of the same dead client finds `r.cl` gone. Not
  counted: stop-now, a mode change's drop, idle, the cap's and the memory cap's stops, Close
  and Shutdown (`ErrClosed`, "restarting"), and a failed start.
- The count (`crashes`, `crashedAt`) is kept apart from the failed start's `failedAt`: a start
  that fails is not a crash and a crash is not a failed start. A shared `failedAt` would make
  the first crash wait 3 s, which the promise forbids, and a failed start's 3 s would grow
  with crashes or be reset by them; apart, a failed start always waits 3 s and leaves the
  count as it was, and a question waits while either says so.
- The count lives on the repo record, shared by every editor on the repo (one count; all hear
  "crashed"). Kept across stop-now (embed's StopLookups): a stop is not an answer, and a gopls
  that dies at each start stays bounded whatever is pressed between; the wait is at most
  192 s and the status already says "failed". Gone with the record when the last editor
  leaves gopls mode or is released and the idle tick forgets it (as `failedAt` is).
- Nothing rechecks when the wait ends: no timer or goroutine is added. The status stays
  "failed" (a rest's HoverReady says "gopls not running", as after a failed start) until the
  next question, which starts gopls (`r.up`: one start for every question at that moment).
  `time.Since` reads the monotonic clock.
- No file lock is taken under `r.mu` or on a host call: the start goroutine claims the lock;
  the question waits for the start within its own context. `lookup.slots` is taken by polling
  `LOCK_NB` for at most 2 s (`slotsWait`), cut by stop-now; a peer stopped while holding it
  (Ctrl-Z, a hung disk) makes the start give up as the cap's retry. Releasing a lock takes no
  shared lock. (rev-h4: a blocking flock under `r.mu` hung questions and StopNow.)
- `lookup.slots` lists the locks claimed (base names); a start probes only those, drops the
  ones no longer held and adds its own, so its cost is O(live + released since the last start),
  not O(lock files in the directory). (rev-h4: with 1200 stale files a claim cost 35 ms, 84-148
  ms under -race, probing each.) A holder of an editor built before this list is not counted.
- Lock files are removed by their holder on release (unlinked while held) and `takeLock`
  checks the file it locked is still the one at the path, else takes again. The lock files
  nobody holds (a crashed holder's) are removed by the tick, 32 per tick, under `lookup.slots`
  taken only if free: never on a question's path, as an unlink cost ~4 ms at load 50 (1200 took
  4.8 s; probing them, which a claim does, 32 ms). (rev-h4: 1157 files had gathered.)
- A stop request is removed by the claim that takes its lock, cap or none, so any request a
  holder sees is new: no wall time is compared (rev2-h4: a clock stepped back made a holder
  ignore requests and starve the cap). An asker calls a request deaf after 10 s by its own
  monotonic clock from when it first saw it (`stopSeen`).
- A question checks its editor again under the repo lock each time before it waits or starts
  (`asker`, `Handle.gate`): a mode change, Release or StopNow made after the question began
  wins over it; registering a worktree as the editor's (`use`) and dropping it (`unuse`) are
  under one lock, so neither misses the other. Stop-now also raises the repo's stop generation:
  every question waiting then (on a start, a claim or a reap) is cut, its editor's or another's.
  (rev2-h4: a question routed before index mode started gopls for an editor in index mode; one
  waiting on a reap restarted gopls after stop-now.)
- Status on coming back to gopls mode is what serves the editor now: ready if a running gopls
  holds its worktree (another editor's), else stopped. `Status` is kept without a callback too.
- Records are forgotten: a worktree no editor holds (`Open` counts as holding) and no gopls
  serves loses its folder record and buffer texts; a repo with no folder and nothing running
  loses its record. A question that routed to a record forgotten meanwhile routes again. A
  Front asked directly (no handles) keeps its records.
- Index mode answers "index only in this editor" (lookup.ErrIndexOnly); off mode says
  lookup.NoteLookupsOff. Both sentences live in index/lookup with the other fallbacks.
- Off is gated in lookup/serve on `lookup.Service.Lookup`, the one call every lookup reaches
  (cmd-click, references and implementations at a position, cmd-shift-F, and dt's search, refs
  and def over the control socket), not on the five-method wire interface, which missed `At`
  (h9). An answer still running when the mode turns off does not land either.
- Off feeds nothing and index only feeds no gopls (rev-h9): the serve feed reads no buffer
  when off; in index mode it reads them only for the request's Dirty (the index's unsaved
  labels) and opens nothing. The front keeps a text only from an editor in gopls mode (checked
  under the folder lock: `ErrNotFed` otherwise), marks each text with the editor that fed it,
  and when that editor leaves gopls mode or is released takes its texts out of the gopls at
  once (didClose, in the background), even one another editor keeps running. Only an editor in
  gopls mode is a user of a folder (idle, cap, records). The feed resends everything after any
  mode change (`Handle.ModeNow`'s count). **Doubt:** two editors in gopls mode with the same
  file unsaved share one text in gopls; the last feeder owns it, and its leaving takes it out.
- **Not closed (rev-h9, small):** an answer that passed the off gate's second check lands in
  the UI one post later (the next turn of the UI goroutine, normally under a frame, ~16 ms). A
  flip to off inside that window shows it. Closing it needs the UI to ask the mode where the
  answer lands (ui/definition.go), outside these packages.
- `binary()` is resolved again when PATH, GOPATH or HOME change (a shared Front outlives one
  editor's environment; tests change PATH).
- **Doubt (old fronts):** an editor built before h4 takes its lock without the slots lock, does
  not tick and does not re-check the file it locked: it is counted but never stopped, a probe at
  the moment it takes its lock may give it one ErrElsewhere, and a prune or release racing its
  take may let it and a new front both hold a repo once. Rebuild every editor together.
- **Doubt (two editors, one worktree):** they share the folder and its overlays; their unsaved
  texts of one file overwrite each other in gopls.
- **Doubt (limits per process):** Idle, Cap and MemLimit are the process's, the last editor's
  nonzero values; Cap is per user and machine only as far as every editor passes the same.

- **A folder's repo pointer and drops (t3/lookup-rename-nil, 2026-11-27).** `folder.r` is set
  once, when route makes the record under Front.mu, and never written again: a drop (idle,
  Release, stop-now, forget) changes `in`, `loaded`, `users`, `orphan` and the records maps, never
  `r`. So any holder of a `*folder` (a question between routing and release, the tick, a
  background drop) may read `f.r` with no lock, before or after the drop; the repo's own fields
  stay under `r.mu`. A question whose folder was dropped meanwhile reloads it (acquire, then
  load) or is refused plainly by its handle's gate (released, mode changed, stop-now); a record
  forgotten meanwhile is routed again only before `use` (routeUse). The "nil pointer in
  acquire, Handle.Rename (lookups stopped)" line in -v runs is TestZZNeonR100RenamePanicMarksLookupsDead,
  which sets `f.r = nil` on purpose to check that a rename panic marks the service dead; it is
  not a race. The H4 flakes it was printed beside ("wt removed true, 1 alive"; "the other
  editor's folder or gopls went too") were the test helper `removed`, which matched a root's
  base name ("003") as a substring of the whole didChangeWorkspaceFolders record, where another
  root's parent directory (`TestName<random digits>`) can hold it; `hasFolder` compares whole
  URIs. The `onRouted` test seam holds a question between its folder lookup and acquire:
  zz_folderdrop_race_test.go runs each kind (definition, references, implementations, rename)
  against an idle drop, another editor's release and forget, its own release and forget, and a
  release during the gopls start.

## Doubts (pre-existing, listed by rev2-h4, not fixed)
- `Front.Open` (and the overlay sends of a load) write to gopls under the folder lock with no
  timeout (`fr.ctx`): a gopls that stops reading its stdin blocks the feed, and the questions of
  that folder behind it, until it exits.

## Not built
- Hang detection (a hung gopls leaves its folders loading or
  its queries waiting for the caller's context), `directoryFilters`, MCP, a
  separate daemon process or socket, binary-upgrade restarts, removing a deleted worktree's
  folder. The front lives in the editor's server process.

## Doubts
- **Doubt (cost of the snapshot):** the per-query walk is now the index's `Refresh` (warm
  15-16 ms on this repo; ~450 ms on kubernetes, measured 2026-11-22).
- **Doubt (skipped directories):** files under `.x`, `_x`, `testdata` and `node_modules` are
  forwarded if the snapshot has them but not counted as unfed; a go.work `use` of such a
  gitignored directory would be missed silently.
- **Doubt (nested modules):** the folder is the worktree root. A module below the root (no
  go.mod or go.work at the root) is not a view of its own in gopls unless a file in it is open;
  queries there may answer from a wrong or ad-hoc view. Untested.
- **Doubt (case):** paths are spelled under the root as `workspace` spells it; a file path whose
  case differs below the root is passed to gopls as given.
- The waiting line (gopls-keep): `Handle.Doing` says what a waiting question waits on:
  starting (or restarting after a memory stop), what gopls's latest unended `$/progress` begin
  says (gopls sends one per workspace load, "Loading packages..."; the client keeps that one
  value), "loading packages" before the add, else "type-checking" (gopls says nothing while it
  type-checks or after file changes; inferred). The UI asks it once a second while a Go lookup
  waits.
- **The as-is check's reasons** (DefinitionAsIs, t3/def-byname-loading): another process holds the
  lock (ErrElsewhere); "gopls crashed" within failBackoff of a failed start, as acquire says (LookupFast words it "gopls not running", the host's set);
  "gopls not running"; "gopls loading" until a question in the folder is answered. Accepted limit
  (host lead 2026-12-10, round 3), skipped by name in zz_skips_test.go:
  TestZZByNameReview2LoadedAfterATimedOutQuestionIsNotLoading. A load longer than the warm's budget
  reads as loading until a question is answered, so the first click after it is answered by name.
- **Two walk-word-small review tests skipped** (host lead 2026-12-11, t3/walk-word-small round 1,
  Gemini Neon 45d93decf): TestZZWalkWordSmallNeonStopNowInFlightSaysStopped (a StopNow during a
  walk-first reads "gopls crashed" or "restarting") and TestZZWalkWordSmallNeonNestedRepoNotGoplsError
  (a click in a nested repo is refused as "gopls error: bad lookup request" before gopls starts) fail
  identically on editor and are out of this piece's scope; the Host lead's KNOWN-LIMITS lines hold them.
- **Hover is the as-is question** (Handle.Hover, t3/hover-plumbing round 2, host lead 2026-12-12,
  form A): DefinitionAsIs's pre-check, acquire and re-check asking textDocument/hover instead of
  the definition; it sends nothing and starts nothing. Since then acquireStep refuses any as-is
  question "gopls not running" when gopls went between the pre-check and acquire (it started or
  waited for one before), so DefinitionAsIs in that window is refused, walks first, and that
  starts gopls. Skipped by name: TestZZHoverOtherEditorOverlayShownAsCurrent (refused before the
  call as "unsaved buffer", not "other") and TestZZHoverDiskChangeDuringCallShownAsCurrent (the
  hovered file's disk check is index/lookup's; with no send its batch case is void).
  Round 2 (host lead 2026-12-12): an answer carrying Others (another editor's unsaved text
  opened and closed during the call) is refused "other", as DefinitionAsIs's hits there are
  FedMoved. Cost: no file system, git or gopls work that grows with the tree; the as-is check
  allocated in memory with the number of Go files (accepted, front 2026-12-12) until hover 2a
  below.
- **The as-is check compares in place** (hover 2a, t3/hover-asis-remembered, front's form "the
  folder remembers the snapshot it last sent"): that memory already is `f.sent`, kept by send,
  applyMarks, unsend, a half-failed send's `resend` and a new gopls (`loaded`); asIs compares
  snap's Go-relevant files with it (`asSent`, no map built) instead of building one and diffing.
  No new field: a remembered snapshot pointer would differ after every walk (and need clearing at
  each of those places). Allocations flat in Go files (3 at 2 files and at 20k; before, 147 at
  20k); time still reads every Go-relevant entry, twice a hover (6.5 to 9 ms, 2 to 50k files).
  TestZZHover2CostScalesWithTreeSize passes and is no longer skipped (front's ruling, 2026-12-13).
- **HoverSend and HoverReady: a stale hover sends only into a loaded gopls** (t3/hover-hash-send,
  host lead 2026-12-13): HoverReady reads the worktree's folder (its status, live client, load not
  yet swept), not the handle's last status, so an editor opened after the load is ready at once.
  It says "" when loaded and answered in with no overlay open, else the as-is word: "gopls
  loading" (starting, loading, load not swept), "gopls not running" (no folder, stopped, idle,
  cap, memory, failed, elsewhere, a closed or dead front: a ready status with no live client),
  ErrIndexOnly's text (mode not gopls), "unsaved buffer" (any overlay open: refused before a walk).
  Locks: Front.mu alone to find the folder; then f.mu, and under it Front.mu (status), let go,
  then r.mu (live). f.mu comes first as in send (f.mu, r.mu, Front.mu); r.mu and Front.mu are never
  held together here; nothing that holds Front.mu takes f.mu. So HoverReady can wait behind a send
  in progress, which holds f.mu across its writes to gopls (a folder add, a file-change batch,
  overlay opens), not across gopls's answers: the caller's duty is to ask a hover off the UI
  goroutine (the popup must). A panic inside it is caught and counts as ready (known limit).
  HoverSend is Hover's body without asIs; the asker's
  `hover` flag makes acquireStep refuse "gopls not running" instead of starting or joining a
  start, and send refuse "unsaved buffer" while any overlay is open and "gopls loading" when the
  folder is not loaded on this gopls or its load is not swept (both under `f.mu`, before any
  write). After the call it checks what a click checks (Others), not the as-is re-check.
- **SetLoaded: each handle on a root is told when its load is swept** (host, 2026-12-15; Neon
  round 1): after recheck's CAS clears `f.load`, it tells only while `cl` is still the folder's live
  gopls (`r.cl == cl && f.in`, under r.mu). A dead or stopped gopls's sweep still clears its own load:
  harmless, since the next gopls's first send stores its own load (`f.loaded != cl`), the dead one's
  marks are dropped (applyMarks) and HoverReady answers by status first. Under fr.mu it sets the status
  ready (answered's, so a Rename, which answers after its recheck, cannot tell while HoverReady still
  says loading), then gathers each handle
  on the root with a func set at that moment; each func runs on its own goroutine (as a status is told,
  never blocking the query) and only if its handle still feeds then (ModeGopls, not released). A CAS
  that fails (a later load replaced it) tells no one; the later sweep will. The status is not the tell:
  gopls's first answer marks ready before the sweep. A load never swept tells nothing.
- **Two StopNow-without-folder review tests skipped** (Host lead 2026-12-17, t3/open-two-editors
  round 3, Gemini Neon 21911e567; both fail on 4d86cbb32, without the mend, too; KNOWN-LIMITS rows):
  TestZZStopNowNoFolderNeonRacingForgetLeavesEditorNotStopped ([rare] a forget between StopNow's
  folder read and stopRepo's clone of r.folders: no editor hears "stopped", the "gopls after a
  stop" family) and TestZZStopNowNoFolderNeonDoesNotCutStartAfterOrphanForget (forget drops an
  orphan folder while r.up runs; a StopNow then finds no folder and does not cut the start).
