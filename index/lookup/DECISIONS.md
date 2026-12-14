# index/lookup decisions

Builds note 17 (one lookup interface). Rulings: R41, R49, R53, R54, R64a, R67a, R68.

## Shape
- `lookup.Service` per workspace: `Lookup` (Search, Refs, Def). `Fetch` was deleted (R49b: no
  caller); an External hit carries its line, read from disk. `Answerer` is the gopls
  side, implemented by `lookup/front` (the supervisor) and by `fakels` in tests. Placement is note
  17's (`index/lookup`, so tests use `index/internal/fixture`); the front sits next to its client
  in `lookup/front`.
- One layer answers (2026-12-01, the gopls-wait measurement): Refs, Def and implementations are
  gopls's alone, waited for up to `Request.Budget` (0: `wire.DefaultBudget`, 30 s, for positions
  and names alike; then `TimedOut`, "gopls not ready", no hits), or until ctx ends (cmd-click: the
  person moving on, R72). Any gopls
  failure is a refusal (no hits, the reason as `Fallback`), never an index answer. The index
  answers Search, and by name the names gopls is not asked: none, several, or one definition in
  an unsaved file (R67a's case); it lists those definitions (Refs adds `NoteCandidates`).
- Order for Refs/Def (R49b): one `ws.Refresh` snapshot; by name, `index.Definitions` on it
  (exactly one goes to gopls by its disk position); gopls is asked with the snapshot, which the
  front feeds it from; the finish pass reads the same snapshot. One
  walk per query (before R49b: three).

## Finish pass
- Paths: request and answer paths are named as ui names files (`internal/fileid`: one name per
  file, symlinks inside the root resolved; a symlinked spelling of the root, such as /var for
  /private/var, through `fileid.Real`). The root spelled in another case is outside. A request
  position in any `.git` component is outside (R48) and never reaches gopls.
- Guard: a location is kept only if its root-relative name is a key of the snapshot. A hit in a
  gitignored path (`Snapshot.Ignored`) is dropped and counted with the reason "in a gitignored
  file (or another worktree under one)" (R49b: the listing, `--ignored` and the per-path chain
  check were deleted; a count is the floor). A gitignored definition is therefore not shown.
- Freshness (R49b narrows R49(2,3)): no sequence stamp and no overlay versions (`Seq`,
  `Answer.Seq`, `Answer.Overlays`, `overlayDiff` deleted). Whenever `Dirty` names Go files,
  one note: "N unsaved Go files: gopls answered from their unsaved text; hits in them are not
  checked against disk". `Dirty` comes from the editor's buffer feed (lookup/serve), which gives
  gopls the latest text of each unsaved Go buffer right before the request (b-feed; rev-cut
  found the earlier note's case, text gopls never saw, silent). R68: a position is a buffer position, always: only cmd-click sends one (in-process,
  `lookupwire.DefAt`), in the editor's text of the file, which gopls reads (the feed); dt asks by
  name only (R67's disk positions and their refusal were deleted). The editor sends the name there
  with it (`Name` beside `Pos`), for the editor's own checks; a position is never answered by the
  index (2026-12-01). By name, when the index's one definition (a disk position) lies in a dirty
  file, gopls is not asked (it would read the position in other text): that definition is listed
  as saved, with the fallback "<file> is edited and unsaved in the editor: gopls is not asked
  there; its saved definition is listed by name". Per hit: in a dirty path, columns unconverted (goplsclient R64a flag, carried as
  `Hit.Unconverted`), or the identifier starting exactly at the column in the snapshot is not
  the asked name in code: Stale. `Answer.Unfed` > 0 adds `NoteUnfed` once ("Go files that are
  gitignored or over the size limit are not fed to gopls; answers may miss edits to them"). Stale hits keep the snapshot's line text, class code, `Classified` false.
- `Hit.Disk` is the hit's file's bytes in that one snapshot (R49b), given to cmd-click in-process
  (`wire.LookupHit.Disk`, `json:"-"`): it lands only in that text (ui/DECISIONS.md, calib 2).
  `Hit.Fed` is, the same way, the buffer revision gopls was fed for that file (`Request.Dirty`).
- R75, in-process only (`json:"-"` on the wire): `Result.Asked` is the revision fed of the file
  asked in (0: gopls read the disk), `Result.Outside` how many of `Dropped` were outside the
  worktree.
- Whose text gopls answers in (R75 b): gopls holds one overlay per file, the last fed. The feed
  returns a generation that it raises at every send and close gopls took, and never otherwise (a
  snapshot of the same text, as a marker or a scroll publishes, is not sent; a refused send or close
  moved nothing);
  a gopls answer is dropped (`Changed`, the reason as `Fallback`, no layer) when the generation
  last fed is not the one its request fed. Revisions cannot tell: a file reopened counts its own
  again. The generation is `lookupwire.fedText`'s; a request's copy ends at its return (answer,
  error or cancel). The requests are not serialised: search never waits for gopls.
  A send the front refused leaves the path in `Dirty` at -1, no buffer's revision: the index still
  marks it unsaved, and no position is taken to count in that buffer.
  `lookupwire.New` takes a feed without a generation and counts every feed as a move (it can only
  refuse); the editor uses `NewFed` (lookup/serve).
  **Doubt:** a feed that lands after gopls answered and before the request returns refuses it,
  though it was right: ask again.
- External (every kind since R75 #6's amendment, 2026-12-02): realpath under the GOROOT or
  GOMODCACHE that the answering gopls's own `go env` gave at its start (`Answer.GoRoot`, `ModCache`:
  lookup/front runs it with gopls's environment in gopls's folder, so a version manager's shim picks
  the same Go), by whole components, a regular file. No `go env` at `New` any more; `SetGoEnv` is
  the tests' roots when an answer names none. `Hit.Lib` says where it is from ("net/http · go1.25.1",
  "github.com/x/y@v1.2.3/sub"); GOROOT's words first, as a toolchain's GOROOT lies inside the
  module cache. A position in such a file may be asked (`Loc.Outside`): the asked name is read in its
  line on disk, and the front refuses it unless it is under that gopls's roots. (The check that it is not in a registered worktree, and the
  GOCACHE drop reason, were deleted under R49b: a worktree under GOROOT/GOMODCACHE is not a
  case we serve.)
- Drop reasons are honest about what we know: "outside the worktree" (cgo-generated
  GOCACHE files included), "in a gitignored file", "not in the worktree's files now (deleted, or new and unsaved?)", "in a file the
  index skips (another worktree, a symlink, too large or unreadable)". Note 17's "(generated)"
  reason is not used: the index skips no file for being generated.
- Coverage (Refs): build constraints by `go/build/constraint` and file-name suffixes against
  `Answer.Build` (tags: GOOS, GOARCH, unix, gc, cgo, go1.*, and `tags=`); `testdata`, `_`, `.`
  directories; with no `go.work`, every nested module; with a root `go.work`, every module its
  `use` lines do not name (a ~25-line reader; rev-cut: without it every refs answer in a go.work
  repo was Partial, so Partial meant nothing). `NotCovered` is a count with one note per rule,
  never a path list.
- Cut: per group, counts before the cut.

## Not built (note 17 §9)
Merging/racing layers, mapping positions, retries, caches, searching buffers, hover and the
rest. No hang detector: a hung gopls is bounded by the one budget (30 s), or by the person moving on.

## Refresh cost (note 17 §4, measured 2026-11-21)
A warm `ws.Refresh` on this repo (1756 files, M-series Mac): 15-16 ms (cold 188 ms). Under the
100 ms bar. **Doubt:** kubernetes-size trees not measured; a
refresh scales with file count (roughly 10x here would cross the bar).

## Doubts
- **Doubt:** `Changed` from the fence can only arise in a race (the snapshot is taken right
  before the fence); no test drives it here. The index's own tests cover Changed for Search.
- **Doubt:** `cgo` is assumed true for coverage; a `CGO_ENABLED=0` view would read differently.
  `android`/`ios`/`illumos` do not imply `linux`/`darwin`/`solaris` here.
- **Doubt:** the index layer's own cut for Refs/Def is the index's (total `DefaultLimit`), then
  `Request.Limit` per group on top.

## Built (2026-11-21, b-lookup) and where it departs from the notes
- Positions are bounded before arithmetic: a huge column is "no identifier", never a panic
  (`index.Offset`).
- Steps: types (b9a8a83), Service and finish pass (3c83362), wire ops + `kgz search|refs|def`
  (f4c7a7f; by name only since R68), gopls front `lookup/front` (ea72b01), the editor's control socket serves lookups
  (c5419e2; since served by the command's own lookup server, today the package `lookup/serve`, as the control plus `wire.Lookups`, not
  through `ui`). `kgz` callers are agents: `Agent` true, no `Dirty`; the editor's buffer feed to
  `front.Open/Change/CloseBuffer` and the ui's own cmd-click caller are not wired yet.
- Note 17 §7/§10.4 gave the `kgz` wire ops to stream A; this brief gave them to B. Built by B.
- Note 16 §4/§12 describe the front as a per-repo daemon with a socket and an MCP port. R49(1)
  only requires a server-side supervisor: it lives in the editor's server process, so two editor
  processes on one repo run two gopls. No MCP.
- R41 says one language server per worktree root; R53 (newer) says one stock gopls session with
  all worktrees as folders. Built per R53; the guard here is R41's second guard.
- §11's `fetch` is not built (deleted under R49b); large refs answers are cut to fit a 1 MiB
  frame and flagged truncated (wire/DECISIONS.md).
- §10.1 item 3 "the front flushes its watcher": there is no OS watcher. The front diffs the
  query's snapshot (`workspace.Refresh`) by content hash, no time window; gitignored and
  oversized Go files are never forwarded, and the answer says so (R49b's narrowed promise).
- **Implementations (KindImpl, nav-impl 2026-11-24):** at a position only, gopls alone: an
  `Answerer` that is also an `Implementer` (the front) answers; any other, or no gopls, gives a
  Result with no layer and the reason as its Fallback, never an index answer (by name there is
  none). An implementation has its own name, so its freshness check (`wholeIdent`) and the
  client's column conversion (`goplsclient` `anyIdent`) take whatever one whole identifier stands
  at the range. That alone is weaker than R64a's "the asked name", and the earlier claim here that
  the editor's `sameText` catches a moved file was false (rev-nav-impl BIG 1): a clean tab not yet
  reloaded still shows the snapshot's bytes, so sameText passes and the jump lands on another type.
- **A location in a file whose disk bytes moved during the lookup is a stale hit with Fed
  `FedMoved`**, for every kind: the editor refuses it as "not shown: changed" at the landing and at
  an excerpt's bind, and counts it (`finish`, `onDisk`: the file's bytes hashed
  against the snapshot's blob, once per file; R64, by content, never by time). gopls reads the disk
  itself; its line then may hold another identifier, or the same name of another thing, so
  references and definitions had the same gap with a same-name identifier. Fed (unsaved) files are
  not read: gopls answers in their fed text.
- **Implementations, gopls answered with an error** (no identifier, "x is a var"): a Result with the
  language-server layer, no hits, the reason as Fallback; the editor says it, not "needs gopls".
- **Definition by name while gopls loads** (LookupFast, host lead 2026-12-10): with gopls not
  holding the worktree, a click answers with the index's definitions of the name from a walk made at
  the click (R64: never an older Last), Fallback "by name · " and the as-is check's reason (gopls
  not running, a crash too, or loading; the walk word the same), and no confirm; the next
  click asks gopls (lookup/serve starts it). Skipped by name in zz_skips_test.go, superseded:
  fallback, no confirm: TestZZByNameReviewAskedFileChangedDuringLoadConfirmNotSame and
  TestZZByNameReviewSavedAskFileWhileGoplsNotRunning (its by-name answer holds; it wanted a confirm).
  Left as is (host lead, round 3), skipped by name: TestZZByNameReview2ChangedAskedFileAsksGoplsOnce
  (a click after a save asks gopls as is for its refusal, up to 1 s, then again walk-first).
- **By name, the proven package first** (host lead 2026-12-10, t3/byname-narrow; fallback after
  round 1's five wrong narrowed jumps): byName keeps the index's whole list and only moves first
  what the clicked file's bytes point to (proven, narrow.go), saying so after the Fallback's reason
  ("by name · gopls loading · 2 first: imported here"); a wrong proof costs an order, never a jump.
  Skipped by name in zz_skips_test.go: TestZZByNarrowReviewIgnoreTagSamePackageIncluded
  (superseded: fallback, never narrowed) and TestZZByNarrowReviewRecvTypeParamMethodExpr (premise:
  its expected list omits the interface method New in pkg/own/a.go, which editor lists too; the
  wrong order it guards is accepted, order only). After round 2, hits move only within the group
  shown first (the wire shows code, then tests), and the text appears only when the shown order
  changed. Skipped by name: TestZZByOrderReview2ShownOrderMatchesFirst (premise: a proven test hit
  behind code hits is not moved (the wire shows code first); its false label is fixed: no text when
  nothing shown moved).
- **A cold click on a standard-library import waits for gopls** (front 2026-12-11, t3/cold-outside,
  the strict form after round 3): pkg.Name where an import that may bind pkg (its alias, else the
  name its path suggests) is a standard-library path (first element without a dot; cgo's "C" too)
  is not answered by name; every other import stays by name. Skipped by name in zz_skips_test.go,
  superseded (they want a non-standard import the index does not hold to wait):
  TestZZColdOutsideR2GitignoredGeneratedPackage (example.com/m/gen/pb, gitignored, listed by name)
  and TestZZColdOutsideR2V1ImportsOwnV2 (example.com/m/v2/json, listed by name).
- **An answer by name carries no gopls word** (front 2026-12-11, t3/walk-word-small; the larger
  t3/walk-word-true parked): its Fallback is NoteByName ("by name", the moved first after " · "),
  no walk word, whatever the as-is check said (not running, starting, loading, crashed, the cap):
  whether this click's warm starts gopls is not known when shown. gopls's own answer to a walk-first
  drops "gopls not running" and "gopls loading". Skipped by name in zz_skips_test.go, premise
  ("walked: gopls loading" after gopls's answer): TestZZColdOutsideR2ModuleNamedLikeStdRoot,
  TestZZColdOutsideR2ModuleNamedFmt and the four TestZZColdOutsideNeon* tests; their fixtures' waits
  stay in TestWalkWordSmallColdWaits.
- **A hover answers only for the text the tab shows** (t3/hover-hash-send, host lead 2026-12-13,
  front's S1): Request.Seen is the sha256 of the disk bytes the clean tab last read (a Blob).
  Seen zero: "not the text shown", nothing walked or sent. Leg 1, no walk: held = Last's Blob for
  the path is Seen, same = Last.Unchanged(path); both: as is; exactly one: "not the text shown";
  neither (the tab saved or reloaded past the walk): leg 2. Leg 1 says yes or no to leg 2 itself
  (hover's again flag): yes only for "neither" and for an as-is refusal (a NotAsIs); never read
  from a refusal's text, never on a plain error or a disk change during its call ("changed since
  walked", nothing walked). Leg 2 needs Last and a file Last read ("changed since walked"
  otherwise), asks the Hoverer's HoverReady first (a non-empty word, such as "gopls loading" or
  "unsaved buffer": refused with it, no walk, no send), walks once (a cancel during the walk sends
  nothing), and refuses
  "not the text shown" before any send when the walk's Blob is not Seen; else HoverSend on that
  walk, once. No name check: the hash ties the answer to the text. The send and its call run on a
  context a cancel does not cut (within wire.DefaultBudget); the answer is dropped. Limits: with
  Last nil a hover never walks; a hover's call may keep gopls up to the budget after lookups are
  turned off or the editor is released.
