# index: decisions

Product search layer of stream B (note 11, "Search and references (2026-11-20, R38)").
Built 2026-11-20.

## Placement

- The tree-sitter prototype lived in `index/proto/`, its own module
  (`github.com/somefunprojects/kaagaz/index/proto`, cgo), "prototype, not product"
  (tag-archived at `archive/index-proto-2026-11-27` and removed from the tree). The
  product is in the main module, no cgo, standard library plus `review/changeset` and
  `review/gitobj`.
- The design names `search/workspace`, `search/classify`, `search/blobfacts`, `search`. The
  brief put the product under `index`: `index/workspace`, `index/classify`, and `index`
  (queries, results, and the per-blob store, which the design calls `blobfacts`; it is two
  files' worth and has one user, so it is not a package of its own).
- `index/internal/fixture` writes test trees with our own writers; `.git` directories and
  `gitdir:` files are synthesized, no git process (R9; product code never runs git).

## Workspace (index/workspace)

- `Open(dir)` takes the nearest directory at or above `dir` holding a `.git` entry as the root.
  A `.git` directory is the git dir; a `.git` file's `gitdir:` line points at it; the git dir's
  `commondir` names the repository (`ID.Common`, added to the design's ID: it keys the store).
- Identity: `Root` is the realpath spelled as each directory lists its entries, so case
  spellings on a case-insensitive file system give one ID; a moved worktree is a new ID.
- Boundary: never follow a symlink; never enter a non-root directory with an entry named `.git`
  in any case and of any type (listed in `Skipped.NestedRoots`); skip what the tree's
  `.gitignore` files ignore (`changeset.IgnoreRules`, the change set's matcher, exported for
  this; a directory's own `.gitignore` is read before its entries). `.git/info/exclude` and
  `core.excludesFile` are read too (this line said "not read" until 2026-11-26; the code has
  read them since the ignore-rules landing).
- Symlinks are listed in `Skipped.Symlinks` and are not manifest entries. Attack point 9 said
  "one entry, its content the target string"; the API section and proof obligation 1 say
  `Skipped` names them. Chose the latter: a link's target is no source text worth a hit.
- Manifest: path -> (stat key, blob). Stat key = size, mtime, ctime, dev, inode
  (`changeset.SysStat`). A changed key re-reads and re-hashes; a file modified within 2 s of
  (or after) the sweep's start is "racy" and re-read next time (git's rule), so a write in the
  same clock tick as the read is never missed. A key that moved during the read is marked
  unusable.
- The snapshot keeps the bytes it hashed (content by blob) so a query's hits come from exactly
  the bytes in the manifest; `Snapshot.Recheck` / `index.Recheck` read the file now for
  "same", "moved" (new line) or "gone".
- Reads stay inside the root (fix of the R41 review, 2026-11-21). Every read the walk and
  `Recheck` do goes through a directory descriptor: the root is opened by its realpath and its
  device and inode are compared with `ID.Dev/Ino`; then each component is opened relative to
  its parent with `openat(O_NOFOLLOW|O_NONBLOCK)` and stat'ed with `fstatat(NOFOLLOW)`
  (`fsys_unix.go`, `golang.org/x/sys/unix`), so a directory swapped for a symlink (into a
  sibling worktree or anywhere) is refused, not followed, and a replaced root is
  `ErrWorkspaceChanged`. `Refresh` returns that error; `Snapshot.Verify` checks it; the index
  queries answer `Result.Changed` with `NoteChanged` and no hits (a visible "workspace changed",
  never hits); `Recheck` says "gone" (the reviewer's test asks for gone). `Recheck` also does
  not enter a directory on the path that now holds a `.git` (another worktree), and does not
  follow an in-root symlink either (the walk never does). The stat key is taken from `fstatat`
  before the read and from `fstat` on the open descriptor before and after it; any difference
  marks the key unusable (re-read next time). Reads stay under one `gitobj.Budget` per
  refresh and never open a FIFO or device. Files over 16 MB are skipped and counted.
- `Skipped.Ignored` counts entries: an ignored directory counts once, not its files.
- A Snapshot is immutable after `Refresh` returns it (search2 fix, 2026-11-21). Each refresh
  builds new `Files`, content and directory maps; content read by the refresh goes into its own
  map, and the previous content map (shared with the previous snapshot) is only read. So old
  snapshots are read with no lock while refreshes run. `TestOldSnapshotsStableDuringRefreshes`
  (-race) reads every snapshot taken so far during 20 refreshes that add, rewrite and delete.
  The per-repository `Store` is append-only behind its mutex and `sync.Once` per fact.
- The boundary is re-validated per answer (`Snapshot.Fence`, search2 fix). The walk records
  each directory's stat key, taken on its descriptor before listing it. A query, before it
  answers from a file (Text: the file's first match; Definitions: its first matching
  definition), asks the fence about each directory on the
  file's chain, parents first, once per query: `fstatat` it from the root; a key equal to the
  walk's (and not racy, 2 s rule) means the same entries; otherwise the directory is listed
  again and an entry `.git` in any case makes it another worktree. The fence also checks that
  each nested root the walk stopped at still holds a `.git`. Either moving answers
  `Result.Changed`, no hits, one note starting `NoteBoundary` naming the directory ("now holds
  a .git or is a registered worktree" / "no longer holds a .git and is not a registered
  worktree"); refresh. A directory gone or no longer a directory is not a move (its bytes in
  the snapshot were this worktree's; `Recheck` says gone).
- The repository's worktree registry is part of the boundary (ruling B-c, iso3 fix,
  2026-11-21). A directory under the root is another worktree if it holds a `.git` at walk time
  OR `<common>/worktrees/*/gitdir` names `<it>/.git` (`registry.go`: plain reads, at most 4096
  entries of 4 KiB; the entry's place under the root is found by going up from it to the
  directory with the root's device and inode, then each existing component spelled as its
  directory lists it, so `git worktree add WT` over a listed `wt` matches). An entry naming the root itself is ours. Why:
  `git worktree remove` and `rm -rf` delete a worktree's `.git` first and its files after, while
  the registry entry stays; without it a refresh in that window took the dying worktree's files
  as ours. The fence reads the registry per query: a directory with hits that is registered now
  is crossed; a nested root the walk stopped at for its registry entry alone that is no longer
  registered (and holds no `.git`) moved. Limit: a nested clone (no registry entry) being
  deleted loses its `.git` first too, and its remaining files may be taken as ours (and
  answered) until the next refresh after it is gone.
- A root that lost its own `.git` is no longer a worktree root: `openRoot` checks `.git` is
  there (one `fstatat`) as well as device and inode, so `Refresh`, `Verify` and `Fence` return
  `ErrWorkspaceChanged` and a stale snapshot's answers carry `Changed` with no hits.

## File contents are held once per process (2026-12-01)

- `workspace/blobstore.go`: a package-level `map[Blob]weak.Pointer[blob]`. A file the walk reads
  is first matched in its own workspace's content, then in the store (bytes compared, outside the
  lock); snapshots hold `*blob`, so an entry lives while any open index's snapshot refers to it
  and a cleanup removes it after. Dropping an editor's index (Sleep, Close) frees what only it held.
  Blobs are never written, so a file changed in one worktree is a new blob and the others keep theirs.
- Measured (harness of `notes/experiments/gopls-wait-2026-12-01.md`, gopls off, 5 worktrees of
  kaagaz at one commit): index heap 55/147/241 MB for 1/3/5 worktrees before, 56/59/61 MB after.
  Worktrees on different commits pay for the files that differ. No disk cache, no base branch.

## Ignored folders cost nothing; a big untracked folder is one entry (2026-11-26)

- A folder git ignores is never listed, opened or stat'ed by any walk: the workspace walk (it
  always pruned before opening; now tested with a call counter, every ignore source) and the
  gopls feed's `unfed` (it walked them; now it counts them as folders, see lookup/front).
- `CollapseOver` = 2000. A worktree's folder (never the root, never in a folder workspace)
  with more than 2000 untracked files *and* more untracked than tracked files is collapsed:
  `Skipped.Collapsed` holds it (`Folder{Dir, Files, Tracked}`), its untracked files are not
  in `Files` (not listed, read or searched), its tracked files are, at any depth. The Short
  line names each folder and its count ("untracked gen/ (2100 files) not listed or searched
  until opened (over 2000 files each)"; three names, then "N more"). Bottom-up:
  the deepest folders over the line collapse and stop counting for the folders above, so a
  tracked `src/` keeps its files and only its untracked `src/out/` collapses. "More
  untracked than tracked" keeps a mostly tracked folder with many new files listed (new work
  is findable). `Skipped.Short()` says it in one line; search puts that line first.
- Tracked = `git ls-files --cached` (`gitlist.Tracked`, R104 guards, 10 s timeout), asked
  only once a refresh has found a folder over 2000 files, and again only when the index
  file's stat changes (or was racy, 2 s). Small repos never run git. Any git failure
  (`gitlist.New`, `Tracked`, `NameKey`, a timeout too): nothing collapses, one line says why
  (`Skipped.CollapseNote`), and git is not asked again for a minute, so a hung git costs one
  refresh its 10 s timeout, not every query's (fix round 1, review).
- The walk: one pass as before, except that once tracked paths are known it stats and reads
  only tracked files during the listing; untracked files wait. Then the decision; then a
  second pass reopens only directories with waiting untracked files outside collapsed
  folders. (A first version listed everything then reopened every directory for the reads:
  `openat` on directories was 39% of CPU on kubernetes; this shape keeps normal repos at one
  open per directory.) The first refresh to see a big folder has no tracked list yet: it
  reads everything, then drops the collapsed folders' untracked files (once).
- Opening: `Workspace.OpenCollapsed(dir)`; the choice lives in the workspace (not the
  snapshot) until a refresh finds the folder gone or no longer over the line, so a folder
  that shrinks and grows again collapses again. A folder opened inside a collapsed one is
  read in full. Tracked names are matched by their bytes, else by gitlist's name key
  (`Lister.NameKey`, the review's one rule: full Unicode case folding where core.ignorecase,
  then NFC where core.precomposeunicode or a Mac's disk), so NFD on disk against NFC in the
  index, and case-only differences, still count as tracked (fix round 1, both reviewers: the
  first version lower-cased only and hid an NFD tracked file).
- The folder the workspace was opened on (an editor opened below the repository's top) and
  every folder above it never collapse: the editor lists only what is below its own folder,
  so a collapsed folder holding it would have no row to open (fix round 1, review).
- **Known gap (manager's ruling, 2026-11-26; its own later landing): a tracked file inside a
  gitignored folder** (force-added, `git add -f`) is not listed or searched. Cause: the walk
  never enters an ignored folder (that is the promise), and before this landing it never knew
  what git tracks. Fix: take such files from git's index (`gitlist.Tracked`, already asked
  when a folder is big; it would be asked whenever an ignored folder exists), stat and read
  each by its path through `openDirAt` from the root, never by walking the folder.
- **Known gap (manager's ruling, 2026-11-26; its own later landing): remote go-to-file has no
  folder row.** remote/server sends `Snapshot.Paths()` and `Skipped.Short()` only: the
  collapsed files are missing there and the Short line names each folder and its count, but
  nothing opens one. Fix: carry `Skipped.Collapsed` in the paths reply as "dir/" rows, and an
  open-folder request that calls `Workspace.OpenCollapsed` and refreshes on the server.
- Walk time, fix round 1 (second refresh, best of 7 alternating old cce9ad45 / new):
  kubernetes 593 / 585 ms, vscode 370 / 377 ms; no collapse there, but both have top-level
  folders over 2000 files, so the tracked path runs. CPU profile: decide, isTracked and the
  tracked set do not appear; walker code is under 2% of samples, syscalls dominate. The
  reviewer's +8% is noise.
- Measured (warm best of 5, this machine under load, noisy): kubernetes 32k files 817 ms
  old / 941 ms new min of 5 rounds (medians 1.12 s / 1.00 s); vscode 21.6k files 294 / 293 ms.
  A repo with a 20k-file untracked `gen/`: 96 ms -> 15 ms.

## The parallel worktree walk (walk-parallel, 2026-12-10)

- A worktree's first pass runs on 8 workers (`workspace/pwalk.go`); a folder's walk (its caps
  cut a prefix in walk order) and the second pass stay serial. Workers make only the guarded
  calls, each under its own guard as before. One planner at a time applies the ignore rules as
  listings land, in any order: a path's verdict depends only on the ignore files above it.
  Then a serial commit runs `list`'s own loop in walk order over the results, so the snapshot,
  `Skipped` (slice order too), the stats counts and the error are the serial walk's. The
  first give-up in walk order wins; jobs after it are not started, and jobs after it already
  running are abandoned (round 2): the walk does not wait for them, their worker drops what
  they made and ends, and their stat runs start no step past the give-up. Pool and
  descriptors live inside one walk: at most 64 directories open, waiting for their plan
  included. Workers take jobs in walk order (walk-pick): the first listing or the first stat
  job, whichever comes first, so no job waits behind later work hung on a dead mount and the
  walk gives up after one limit, as the serial walk does. A stat job's reads come at their
  files' own places in walk order (after the directory's earlier subdirectories): before a
  read, the job goes back on the queue, ranked at that read, when an earlier job waits for a
  worker, so reads hung on a dead mount (online-only cloud files, offline) hold no worker an
  earlier listing needs (walk-pick round 3). A listing passes the bound only
  when no job running, waiting for its plan or being planned comes before it, so what is
  open past it is one chain, the serial walk's own bound; a listing held by the bound lets
  the first stat job go, which lets go of a directory.
- Kubernetes copy (32k files): warm 365 -> 137 ms, first refresh in a fresh process 1.6 ->
  0.7 s. The planner's own work is about 13 ms; the first version held it while waiting on the
  job queue's lock and took 110 ms of the walk.

## A folder outside any git worktree (h12, 2026-11-24)

- `OpenFolder(dir, Limits)` opens `dir` itself (`ID.Folder`, no `GitDir`/`Common`): the
  project's notes folder, shown as an Editor with quick open and search. Used only when `Open`
  says `ErrNotWorktree`; a worktree's walk is byte-for-byte the old one.
- Same walk, same boundary rules (no symlink followed, a directory holding a `.git` not
  entered, files over `MaxFile` skipped). Different: no `.gitignore` read (without git there is
  no ignore contract, and reading one would make a notes folder's list depend on a file the
  person may not know is there); no registry; names starting with "." (files and directories:
  `.git`, `.DS_Store`, `.obsidian`, `.trash`) and directories named `node_modules` skipped and
  counted (`Skipped.Hidden`).
- Caps (`FolderLimits`): 50,000 files, 256 MiB of file bytes held for search, 5 s per walk,
  64 directory levels (a deeper directory is not opened: no descriptor chain). The file and
  byte caps are bounds checked before a file is listed (and again after its read, in case it
  grew), so the cut is said only when a file was left out (rev-h12); time is checked before
  each entry. A cap ends the walk in name order and `Skipped.Cut` says which; depth is `Skipped.TooDeep`; `Skipped.Short()`
  is the one line both quick open and search show (index puts it first in `Result.Notes`).
  100k files measured: cut at 50,000, 3.9 s cold, 0.5 s warm (the walk runs off the UI
  goroutine; search waits on the workspace lock meanwhile, as in a worktree).
- A removed or replaced folder is `ErrWorkspaceChanged` with its own text; search says
  `NoteFolderChanged`.
- index/lookup answers a folder's search only: no Answerer is asked, no `go env` runs, refs,
  definitions and implementations say `NoteFolder`.

## Classify (index/classify)

- Languages are rows of `Langs` (name, extensions, test-path rule, token rule). Only Go today.
  Go test paths: `*_test.go`, or any directory segment `testdata` (any file under it, Go or
  not, when its language is Go; an unknown language under testdata has no rules, so not test).
- Go tokens from `go/scanner` with comments; STRING and CHAR are strings, COMMENT comments.
  Boundaries are the scanner's own (R41 fix): a span starts at the token's position and ends
  where the walk over the source has consumed every non-`\r` byte of the scanner's literal
  (the scanner drops some `\r` from comments and raw strings and changes nothing else); a line
  comment then runs over the `\r` it dropped before its newline. No hand scanning for `*/` or
  `` ` `` (that found the `*/` inside `/*/` and ended line comments early at inner CRs), and no
  copy of the rest of the file per token: linear. `TestTokensMatchScanner` proves the spans
  against `go/scanner` over 20k random sources rich in `/ * \` quotes CR LF NUL BOM and bad
  UTF-8 (each span: starts at the token, holds the literal's bytes apart from CR, only
  whitespace before the next token). Scanner errors are ignored: a broken file keeps the spans
  found.
- Unknown language: `Lang.Name` is the extension (or base name), every byte code,
  `Hit.Classified` false, listed in `Result.Unclassified` and a note "no classifier for .xyz".

## Queries (index)

- Grouping rule (`GroupOf`): string/comment token -> strings and comments; else test path ->
  tests; else code. `Counts` are of all hits before the cut (`Limit`, default 2000). Order:
  group, path, line, column.
- The test bit comes from the path at query time; token spans are cached per (language,
  blob). So one blob at a test and a non-test path is tokenized once and gets two classes.
- Store: one per repository (git common dir), in memory, per process, never holding paths.
  Counters (`StoreStats`) let tests count work instead of timing it.
- Text (R41 fix): a literal is bytes, matched as bytes (`bytes.Index`), whatever the file's
  or the pattern's encoding: a Latin-1 "caf\xe9" finds "caf\xe9". Ignoring case, a UTF-8
  literal folds Unicode case (by `regexp` `(?i)` over `QuoteMeta`); a non-UTF-8 one folds ASCII
  letters only. A regular expression is Go RE2 syntax over the whole file (`(?m)`) and must be
  UTF-8 (an invalid one is an error). Zero-width matches are not hits. `Hit.Col` is in bytes,
  1-based.
- Bounded output (R41 fix): the cut is applied while scanning. Every match is counted
  (`Counts`), but each group keeps at most `Limit` hits (hits arrive in their order: paths
  sorted, offsets ascending), and only a kept hit gets a line, column and text. A line cursor
  walks each file forward once (line bounds and the long line's hash found once per line), so
  work is linear in the file plus the output. `Hit.Text` is the line without `\r\n` when it
  is at most `MaxExcerpt` (400) bytes; a longer line gives an excerpt around the match (80
  bytes before it, cut on UTF-8 boundaries where there are some), each cut side marked with
  `Elision` ("…"), `Hit.Excerpt` set and `Hit.LineSum` the SHA-256 of the whole line, by
  which `index.Recheck` compares (`Snapshot.RecheckFunc`). Definitions use the same
  collector and cursor. Tests count allocated bytes, not time.
- Streaming (search2 fix): every mode reports one match at a time to the collector and holds
  no list of a file's matches. Literal: `bytes.Index`. Non-UTF-8 literal ignoring case: one
  reused lowered buffer. UTF-8 literal ignoring case: our own matcher (`foldMatcher`), not
  regexp: a rune matches when it is in the pattern rune's `unicode.SimpleFold` orbit, input
  decoded as regexp decodes it; candidates from `bytes.Index` of each orbit member's UTF-8
  (forward only: linear); a literal holding U+FFFD goes to regexp (regexp matches it against
  invalid bytes). Regular expression: `FindIndex` from the previous match's end; for a
  pattern holding `^`, `\A`, `\b` or `\B` (found by `regexp/syntax`), the search starts one
  rune earlier with `\A(?s:.)(?s:.*?)(P)` so the assertion sees the real preceding rune.
  `TestMatchersEqualFindAll` checks both against `FindAllIndex` over 3000 random inputs
  (fold orbits, boundaries, invalid UTF-8). Allocation counted: 256 Ki matches with Limit 10
  allocate under 1 MB for literals (`TestTextAllocBoundedAllModes`).
- Definitions: the prototype's Go extraction (funcs, methods by receiver, types, struct fields,
  interface methods, consts, vars) and its forms `Name`, `pkg.Name`, `Type.Method` (last
  qualifier matches container or package name). Go files only, said in `Notes`.
- References by name were deleted 2026-12-01 (gopls-wait): references are gopls's alone.
- Every result has `Layer: "index"`. No language server code here (note 16 decides).

## Doubts

- **Doubt**: regular-expression search holds no match list, but each `FindIndex` returns a
  fresh 2- or 4-int slice (16-32 bytes of garbage per match, freed at once; live memory is
  constant). Go's `regexp` exports no find that reuses a result slice. Under `-race`
  `sync.Pool` drops items at random and regexp then allocates a machine per call, so the
  regexp allocation bound is checked in normal builds only.
- **Doubt**: the fence checks directories with hits and nested roots, not every directory:
  a `.git` added to a directory without hits does not change the answer and is not reported
  until a refresh. Between the fence's check and the read of the snapshot nothing is read from
  disk (hits come from the snapshot's bytes), so there is no read to race.
- **Doubt**: `Recheck` refuses a path directory holding `.git` by `fstatat(".git")`: on a
  case-sensitive file system a `.GIT` is missed (the walk lists and folds case). Git itself
  only makes `.git`.
- **Doubt**: on non-unix builds (`fsys_other.go`) reads go by path: an intermediate component
  swapped for a symlink between calls is followed. Kaagaz ships on darwin and linux.
- **Doubt**: a non-UTF-8 literal ignoring case copies each file lowered (one reused buffer).

- **Doubt**: queries run on one goroutine. This repository (~1k files) searches in well under
  a second; a vscode-sized tree may want a worker pool (`internal/safego`). Not measured.
- **Doubt**: no load budget on queries themselves; a pathological regexp is linear (RE2) but
  a huge tree is not cut off by time, only by `ctx`.
- **Doubt**: `Refresh` walks every directory each time (no directory-mtime shortcut). The
  attack measured 0.74 ms per worktree for a stat pass; the full walk here adds ReadDir per
  directory. Not measured in this build.
- **Doubt**: on platforms without ctime (not darwin/linux) the stat key is size+mtime+inode
  only; a same-size write that keeps mtime is missed until the next idle re-hash, which is not
  built yet.
- Not built: disk store, GC, flock for manifests, FSEvents, ignored-on-request, generated/vendor
  labels, case-differs path resolution from an agent's message, the lookup form port (step 4).
