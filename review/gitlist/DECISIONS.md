# review/gitlist decisions

Stage 1 of the boring-first review (R99, R103, R104; design in
notes/experiments/review-boring-first-advice-2026-11-26.md §2-§3). Built 2026-11-26, fixed after
three independent review rounds the same day. Not wired into the UI; review/changeset's load path
is untouched (R103: the old path stays until Stage 2 passes).

## What it promises

- `New(ctx, root, opts)` finds git, checks its version, asks git for the top and the root's
  prefix. `List(ctx, base)` returns every path the working tree differs in from base (HEAD by
  default) as `Row`s, each once; `Blob(ctx, id, max)` returns a base blob's bytes; `Close` ends
  the cat-file process and stops a List in flight (it returns Closed).
- The package reads no file of the tree itself (TestNoFilesystemReads scans its source): every
  byte comes from git. It looks at the disk in one place: one Lstat per base path out of the
  index, through internal/diskguard (ruling S, below). The other filesystem calls are temporary
  folders of our own for temporary indexes (below), and reading .git/index whole to copy it into
  one, unparsed (index.go, also through diskguard).
- The promise about .git (R118): "a list never creates, writes or replaces the index, index.lock or sharedindex files, and takes no lock an agent's git could collide with; in a sparse-index repository git may add or freshen tree objects under .git/objects, as its own status does." Tests:
  TestSparseIndexNoLockNoIndexWrite, TestListGitDirNamesUnchanged, TestListLeavesIndexAlone. git
  itself sets a sharedindex file's mtime to now whenever it reads a split index (plain
  `git ls-files` does too); its name, inode and bytes stay.

## Tracked (2026-11-26)

- `Tracked(ctx)`: `ls-files -z --cached` from the top, sorted and deduplicated (an unmerged
  path's stages are one). Output over `MaxOutput` is an error, never a partial list. Used by
  index/workspace to tell a big untracked folder from a tracked one; not by the review.

## The question: working tree against base

The review compares the files on disk with the base commit. The index only tells git which paths
to look at; where the index and the disk disagree, the disk wins:

- **Manager's ruling (1): a staged change whose working file equals the base is not shown.**
  `git diff <base>` already behaves so (it compares the base with the working files); a staged
  change reverted on disk is in no row.
- **A file the base has, on disk, not in the index**, however it got there (`git rm --cached
  f`, `git rm f` then made again, deleted on the branch and made again against an older base,
  `git mv a b` then `a` made again: the rename's source): git diff says `D` (or names it as a
  rename's old path), git status says `?? f`. It is listed **Untracked, never Deleted** (manager's ruling, class A), with
  BaseID kept, `NoLongerTracked()` true (a commit would delete it from the repository), and line
  counts against the base. An ignored file on disk counts too (`Ignored` set). Inside a folder that
  is now wholly untracked it is one of that folder's files, and the folder row's `BaseFiles` counts
  such files (a folder row is never walked). This gives up git diff's `D` for those paths; the two
  reviewer subtests that ask for both `D` and Untracked on one row are superseded.
- **A file that became a folder.** git's folder listing (and `git status`) hides an untracked
  folder `keep/` while the index has a file `keep`. Files the full untracked listing names under
  no listed folder are grouped under their shortest leading path that is an index entry, asked of
  git with `cat-file --batch-check` on `:0:path`, as one row `keep/`. This holds whether the
  file was deleted, renamed without `git rm`, compared with an older base where it does not
  exist, or the root is inside the folder (the row is then the root, Rel "./").

## The calls

| phase | call | gives |
|---|---|---|
| 0 | `rev-parse --verify --end-of-options <base>^{commit}` | base oid (a name never becomes an option) |
| 1 | `diff --raw --numstat --diff-filter=d -z -M --no-abbrev --no-ext-diff --no-textconv --no-relative --ignore-submodules=dirty <oid> --` | every change but deletions: status, modes, ids, renames, counts |
| 1 | the same with `--diff-filter=D` and no `--numstat` | deletions, uncounted (run beside the first) |
| 1 | `ls-files -z --others --exclude-standard --directory --no-empty-directory` | untracked rows, as git status without -uall |
| 1 | `ls-files -z --others --exclude-standard` | every untracked file: folder counts, hidden folders, files no longer tracked |
| 1 | `ls-files -z --unmerged --sparse` | unmerged stages (--sparse: a sparse index is not expanded) |
| 1 | `config -z --get-regexp ^filter\.\|^core\.autocrlf$` | filter drivers, autocrlf |
| 2 (only if needed) | one Lstat per deleted path and rename source (ours, 8 workers), then `check-ignore -z --stdin --no-index` on those found | which base paths out of the index are on disk, and which of those are ignored |
| 2 (only if needed) | `cat-file --batch-check` on `:0:<ancestor>` | which leading paths of stray untracked files are index entries |
| 3 | `check-attr -z --stdin filter text eol crlf working-tree-encoding` | filter use and the converts bit, for every listed path and old path |
| 3 (if at most 1000) | `update-index -z --index-info` then `diff --numstat -z --no-renames` with `GIT_INDEX_FILE` in a temp folder | line counts of files no longer tracked against their base blobs |
| 3 (if at most 1000 in all) | `diff --numstat -z --no-renames <oid> <empty tree> -- <deleted paths>` | line counts of files gone from disk, tree to tree (no index read) |

- **Not `git status`** (the brief's guess): it also computes HEAD-vs-index with rename detection
  (490-590 ms on bun) that we do not use; its untracked listing equals `ls-files --directory
  --no-empty-directory`.
- **`git diff`, not `diff-index`:** diff-index does not refresh stat data, so a touched but
  unchanged file would be listed.
- **A fresh copy of the index for each List** (index.go). `git diff` refreshes stat-dirty entries
  and writes the index it read under index.lock, whatever `--no-optional-locks` says (Apple git
  2.54: ~140 ms on 3.9k touched files; an agent's `git commit` then failed). Every call of a List
  runs with `GIT_INDEX_FILE` on its own copy, which keeps the real index's mtime (racy entries stay
  racy: TestListRacySameInstantSameSize), and `core.splitIndex=false` (no new shared index in
  .git). One function, `guards` (run.go), builds every call's arguments and environment, the only
  place that sets `GIT_INDEX_FILE` or `GIT_CONFIG_*` (a filter retry once overwrote the split-index
  setting). No cache: a kept refreshed copy was tried and dropped (review round 1: after a filter
  retry or a filter change its key lied). The accepted cost: while files are stat-dirty, every list
  hashes them again (3.9k touched: ~480 ms a list, where the old write of .git/index made the next
  list ~55 ms), until the person's own next `git status` (or any git that writes the index) ends
  it. Tracked reads a copy too (ls-files --cached expands a sparse index). A temp object folder
  for every call (GIT_OBJECT_DIRECTORY with the real one as an alternate) was tried and dropped
  (front, 2026-12-04): git still freshened the repository's trees through the alternate, and it
  cost bun ~30-45 ms a list. Tests: TestListLeavesIndexAlone, TestNoIndexLock,
  TestListGitDirNamesUnchanged.
- **-M only; -C is `Options.FindCopies`.** With -C on bun Zig→Rust git skipped rename detection
  ("exhaustive rename detection was skipped"). git's warnings become `Result.Notes`.
- **Whole-tree diff, filtered after**, so a file moved across the root's edge stays a rename
  (OldRel "" outside). ls-files calls are limited to the root by pathspec.
- **Partial clones.** git fetches the blobs of every pair in the queue before `--diff-filter`
  applies, so with one base blob missing (a blobless clone, a deleted file never checked out)
  any `--numstat` dies, whatever the filter. When the counted call dies on a missing blob, it
  runs again without counts; when a call still dies (rename detection needs the blobs it
  compares), both halves run once more with `--no-renames`, so they agree (a rename is then a
  deletion and an addition, and a Note says renames were not looked for). Then one `cat-file
  --batch-check` asks which base blobs of the rows to count are local, and only those rows are
  counted (modified and added ones by path-limited numstat, deletions tree to tree, files no
  longer tracked through the temp index), so one missing blob costs no other file its counts
  and no call dies of it. Bound: at most 3 extra diff calls for the fallbacks, 1 cat-file, and
  one numstat per 256 KiB of paths. Renamed and copied rows are counted too, both paths in the
  call with -M so git pairs them again. A cut `cat-file --batch-check` answer is an error (no
  count is made on it), never "the rest are missing". 2000 changed files with half their base blobs missing: 11
  git calls, 307 ms, the 1000 local ones counted (TestPartialCloneHalfMissing2k). A clone that
  has fetched blobs one at a time holds a pack per fetch, and every object lookup then scans
  them: git itself is slow there (the same test with fetched blobs: about 10 s), until git's own
  maintenance repacks. `BlobsMissing` adds claim.BlobsMissing. Never a fetch.
  TestPartialCloneMissingBlobs runs all 8 combinations of a deleted file's, a modified file's and
  a rename source's base blob being local.
- **A list read while files change (manager's ruling T).** The calls of one List do not see one
  instant: a file changed while List runs may be listed in its old or new state, or (between
  the two diff halves) not at all, until the next reload; the review reloads on a disk change
  anyway. Not a promise to fix.
- **Unmerged:** `git diff <commit>` shows a conflicted file as modified; the row takes Unmerged
  and the stage bits; one not in the diff (working file equals base) is added with BaseID "".
- **Submodules** are one row (mode 160000); `--ignore-submodules=dirty`, git does not run inside.
- **Is a base path out of the index on disk? (manager's ruling S.)** A deleted row or a
  rename's source that git did not list as untracked may be on disk all the same (ignored, or
  made after git's listing). Decided from folder listings (internal/diskguard ReadDir, each
  folder once; List runs off the UI thread and each call passes the guard's Touch), never by
  looking the name up: a disk that ignores case or normalization finds "Foo.txt" when only
  "foo.txt" is there, and with core.ignorecase false git holds those as two paths. Every part of
  the path must be in its folder's listing under its own spelling (NFC on a normalizing disk,
  never case-folded), each folder a real one. The work runs on a fixed pool of 8 goroutines, bounded by the
  call's time limit and context; it returns once every worker has ended (each looks at the
  context before each path, so within one Lstat of a cancel; a stat caught in a stalled mount
  holds it as long). 20k paths take 10 ms and 1.8 allocations each, flat from 5k
  (TestOnDiskDoubling). A folder at the path does not count (the file became a folder), nor does
  a path under a folder that is a symbolic link (git does not follow it; bun's Zig→Rust change
  has such paths, and check-ignore refuses them: "beyond a symbolic link"); each folder is looked
  at once. Only a regular file or a symbolic link (dangling or not) counts: a FIFO, socket or
  device at the path is not a file git can track, and a commit deletes the file, so the row is
  Deleted, counted from its base blob, and the thing is never opened (a FIFO's open blocks;
  manager's ruling, round 4).
- **Name identity.** The disk may not tell two names apart: it ignores case (core.ignorecase,
  which git sets from the disk when it makes the repository) or Unicode normalization
  (core.precomposeunicode, or any Mac disk: APFS and HFS+ find a name in either form). One key
  (full Unicode case folding where core.ignorecase says the disk folds, then NFC: İ U+0130 folds
  to i + U+0307 as APFS does; a plain lower-casing gives a bare i) compares each deleted path and rename source with
  the working side's paths, listed rows and every untracked file alike: a path whose key is
  another listed path's is that path's file on disk, so the base's file is gone and is not
  looked for (bun's `Ast.zig` → `ast.zig`; `git rm Dir/a.txt` beside an untracked `dir/a.txt`;
  an NFD → NFC rename).
  Only for paths found does one `git check-ignore --no-index` say which are ignored; it refuses
  --literal-pathspecs, so each path goes in as `./path` (a name like `:(glob)x` stays a name).
  This replaced a chunked `ls-files --others --ignored` (fix round 2), whose pathspec matching
  was quadratic (20k ignored files: 1.2 s at load 16, up to 14 s at load 35; now the whole List
  is 182 ms), with its goroutine accounting and its constants.
- **Deletions apart.** Counting a deletion reads its base blob. With 19,800 files out of the
  index but on disk (a generated folder untracked), `--numstat` on them cost about 1 s of git's
  time (`--raw` alone 36 ms) for counts we throw away, since those files are no longer tracked,
  not deleted. So deletions come from a call of their own without counts, and only files gone
  from disk are counted, after. The split also runs the two halves in parallel: apiv2 went from
  639 ms to 366 ms.
- **Rows first (manager's ruling, item 6).** More than 1000 files to count, no longer tracked and
  deleted together, are left uncounted: `CountsPending` says how many, `Uncounted` includes them, and
  `CountPending(ctx, res)` counts them in a second call, returning counts by path without
  touching `res` (the caller applies them on its own goroutine). A few are counted inside List.
- **Temporary index.** Counting a file no longer tracked against its base needs git to compare
  a blob with a file on disk; only an index entry does that. The temp folder is ours
  (`os.MkdirTemp`), removed after (also on timeout and Close); git writes and reads the index
  there. **Nothing may land in .git:** with `core.splitIndex=true` git put the temp index's
  shared part in `.git/sharedindex.*`. Calls on the temp index carry `-c core.splitIndex=false
  -c core.untrackedCache=false -c index.sparse=false -c index.skipHash=false -c index.version=2
  -c feature.manyFiles=false -c core.sparseCheckout=false`; TestTempIndexWritesNothingInGit
  walks .git before and after under each of splitIndex, manyFiles, skipHash, untrackedCache,
  index.version=4 and index.sparse. **Accepted (NIT):** with a split index, git freshens the
  shared index's mtime whenever it reads it (same bytes); TestZZHyd3NothingWritesInGit's
  splitIndex case fails on that line only.
- **Sparse index.** A read that changes the index's in-memory form (expanding a sparse index, or
  making a full one sparse) runs git's cache-tree update, which writes or freshens tree objects
  in .git/objects. With the repository's own `index.sparse` left alone, our calls do neither:
  `ls-files --unmerged` takes `--sparse`, and deletions are counted tree to tree. Forcing either
  value makes every call write whenever the index on disk has the other form. **Known gap
  (manager's ruling, a later landing):** the index on disk in one form while the config says the
  other (index.sparse just flipped, the index not yet rewritten by git) writes tree objects on
  any read; telling the forms apart needs parsing .git/index's sparse-directory extension.

## Guards (promise 4)

Every call: `exec.CommandContext` with arguments (no shell), its own process group, killed as a
group on timeout (by the pid we started, only if not yet waited for), output pipe closed on
timeout (a stray child holding it cannot keep the call waiting), `WaitDelay` 2 s. Global args
`--no-pager --no-optional-locks --literal-pathspecs --no-replace-objects -c core.fsmonitor=false
-c core.quotepath=off`. Environment: the caller's GIT_* dropped except
GIT_CONFIG_{NOSYSTEM,GLOBAL,SYSTEM} and GIT_EXEC_PATH; added GIT_OPTIONAL_LOCKS=0,
GIT_TERMINAL_PROMPT=0, GIT_PAGER=cat, GIT_LITERAL_PATHSPECS=1, GIT_NO_REPLACE_OBJECTS=1,
LC_ALL=C, and against the network GIT_NO_LAZY_FETCH=1 (read from git 2.44) with `-c
protocol.allow=never` (any version): a blob missing from a partial clone is an error ("lazy
fetching disabled"), never a fetch; TestPartialCloneNeverFetches has a promisor remote whose
upload-pack leaves a mark, which plain git leaves and List does not. TestEveryCallIsGuarded checks
every call with a logging fake git.

- **Output that ends part way through an entry** (git exited 0 mid-token) is BadOutput, never a
  shorter list: the tokenizer tells a clean end from a cut one. When git ended its output and then
  failed (an exit outside the call's okExit, or a signal: SIGBUS on a file truncated under its
  mmap), the error is git's failure (Failed, with its exit), so gitsource can tell a file changed
  under the list. Once its output has ended git is not killed (it is exiting by itself), so a kill
  of ours never passes for its death; a parse error before the end still kills git and is BadOutput.
- **A cancelled context** says "… was stopped: its caller cancelled it." (Kind Timeout, so
  callers that test the kind keep working), never "did not finish within 0s" nor "git was not
  found" (exec refuses to start a program on a done context; that path once said NoGit). One
  helper, ctxError, words every context error: a call's wait, a start refused, the stat pool,
  Blob.

## Minimum git: 2.36

Below 2.36, `-c core.fsmonitor=false` names a hook program `false` instead of turning the
monitor off. 2.36 also brought `cat-file --batch-command`. Checked once per git program path per
process; a timeout or failed start is not kept (TestVersionTimeoutNotKept).

## Filters (promise 6) and the converts bit (manager's ruling (2))

- A driver counts when its **last** clean or process value (git reads system, user, repository,
  command line in that order) is not empty: `filter.lfs.clean=""` turns it off. A smudge-only
  driver plays no part in a diff.
- `Filters.Used` counts **tracked** listed files whose filter attribute (working path, or for a
  rename the base path too) names a counted driver. Untracked files never count (git ran no
  filter on them). When check-attr is cut or fails, Used is -1 and the sentence says it is not
  known, never "no listed file uses one"; `AttrsCut` adds claim.AttrsCut.
- git **does** run the clean command during List for a modified file that uses a driver.
- A failing diff while drivers are configured is retried once with every driver
  `required=false` (through GIT_CONFIG_COUNT). `FiltersOptional` (and the one combined sentence
  claim.GitFiltersFailed, replacing GitFilters) only when git's first error names a filter and a
  listed file uses one. A retry for another reason leaves a Note naming the first error.
- `Row.Converts`: git may change the file's bytes on the way into the object store, in
  convert.c's order: a counted filter driver, `ident`, a working-tree-encoding, or line endings,
  where `text` decides when given (set or auto: yes; -text: no), else the old `crlf` (-crlf: no),
  else `eol` (yes), else core.autocrlf read as git reads it ("input", or a boolean: a bare key,
  true/yes/on, any non-zero integer). A symlink or submodule never. TestConvertsOracle checks 21
  settings both ways against `git hash-object --path` versus `--no-filters`. "May": text=auto
  on a binary file, or ident on a file without $Id$, is marked though its bytes would not change.
  Stage 2 needs it: Blob returns stored bytes while disk may hold CRLF or another encoding.

## Caps (R16/R104)

Every source is read whole, up to `MaxOutput` (64 MiB a call, which bounds memory: roughly 1.5
times the output), and merged with full knowledge (folded deletions, rename sources, folder
counts); only then are the rows sorted and cut at `MaxRows` (200k). So the rows are a prefix of
the full sorted list, `More` is exact, and a kept folder's `Files`/`BaseFiles` do not shrink
(TestZZRev2CutOracle, TestCutOracleBelowRoot). A source cut by MaxOutput makes it "at least"
(`MoreAtLeast`; a cut in the counts section gives `Uncounted`). An earlier version cut each
source while streaming; that over-counted rows that merge (a deletion folded into a folder) and
shrank BaseFiles.

## Blobs (promise 3)

One `git cat-file --batch-command` per Lister, started at the first Blob; requests take turns.
Each read is `info` then `contents`. An answer naming another object is BadOutput (the process
is dropped), never another object's bytes. A call whose context is already done never reaches
the process (it would otherwise end it for the next caller). A read that times out or fails part
way kills the process; the next Blob starts another. **Idle end: 2 minutes.** Bytes are the
object store's (no smudge, no eol conversion; see Converts).

## Name rules (manager's ruling (3))

`review/pathkind` is the one Code/Tests/Docs rule set; reviewdoc/rank.go reads it, and
ui/results.go switches to it when the list is wired in (not now).

- Tests: Go only `_test.go`, exactly (test_util.go and x.test.go are Code); test_*.py and
  *_test.py; *_spec.rb; `.test.` or `.spec.` in a non-Go name, any case; anything under a folder
  test, tests, spec (any case), and __tests__ or testdata anywhere in the path.
- Docs: .md .markdown .rst .adoc .txt in any case, except CMakeLists.txt and requirements*.txt;
  README, LICENSE, LICENCE, CHANGELOG with any extension or suffix, any case; anything under a
  top-level docs/ (any case) except a .go file.
- Generated: `.pb.`, `_pb2.py`, `_pb2_grpc.py`, `_gen.go`, `zz_generated`, `.min.js` in any
  case; lock files by exact name; vendor/ and node_modules/ anywhere.

What changes for rank.go against its old rules (the reviewer's TestZZRevSameAsOldRank pins the
old ones; superseded by the ruling): becoming Docs: README/LICENSE/LICENCE/CHANGELOG names,
.markdown/.adoc, upper-case extensions (notes.MD), a top-level Docs/ or DOCS/; no longer Docs:
CMakeLists.txt, requirements*.txt, .go files under docs/; becoming Tests: anything under a
test/, tests/ or spec/ folder, *_spec.rb, case-insensitive .test./.spec. and test_*.py; no longer
Tests: test_* names that are not .py, and .test./.spec. names ending in .go. In this repository
only the top-level `LICENSE` changes group (Code to Docs).

**Still apart:** ui/results.go classes `scripts/tidy_test.sh` as Tests (any `_test.*`) and
CMakeLists.txt/requirements.txt as Docs; pathkind says Code for all three (TestZZRevResultsVsPathkind
logs them).

## Timings (warm, best of 4, git 2.54.0, owner's config with lfs)

| fixture | rows | List | diff (both halves) |
|---|---|---|---|
| bun-restructure | 2367 | 786 ms | 729 ms |
| bun-zig2rust | 4293 | 631 ms | 564 ms |
| genproto-regen | 1571 | 312 ms | 290 ms |
| genproto-apiv2 | 2327 | 366 ms | 343 ms |

(Load 22-24 for this table, after the diff split; the earlier one at load 9-14 had apiv2 639 ms.)

`KAAGAZ_GITLIST_FIXTURES=1 go test -count=1 -run TestFixtures -v ./review/gitlist`. No cache or
watcher.

## Nested repositories (Stage 1 L1, 2026-11-26)

A folder holding its own repository is one row with `Row.Nested`, `Files` 0, never walked or
counted (R107's "a directory with its own .git is one row"). The test is git's own: the full
untracked listing (`ls-files --others`, no `--directory`) names a folder, with its slash, only
where git accepted a repository (a `.git` folder with HEAD, or a `gitdir:` file naming one); a
`.git` file naming nothing is an ordinary folder. No file is read for it. A nested repository
inside an untracked folder row counts in that row's `NestedRepos`, not its `Files`. A gitlink
(a submodule the index holds) is unchanged: a tracked row with mode 160000, not Nested.
`scripts/gitlist-bench` times New + List on the fixtures and prints only its own numbers.

## The list keeps git's numstat (front, 2026-12-05, ruling B)

- The review, tab marks, blame and replace use the one binary predicate (a NUL in the first 8000
  raw bytes, git's rule); `blameBinary` uses it too. The list's `Row.Binary` and line counts stay
  git's `diff --numstat`, which honours `.gitattributes`.
- Written limits, as a person meets them: for files marked `-diff` in `.gitattributes`, the list
  shows no line counts while the review shows the diff; for a file with a `working-tree-encoding`
  (UTF-16 in the working tree), the list shows git's line counts while the review, reading the raw
  bytes with their NULs, shows one binary row. Files such as lockfiles that people mark `-diff`
  are what the Generated group is for.
- Making the list agree cost ~260 lines (raw head samples, a batched cat-file, a `git diff --text
  -U0` re-count with its own hunk parser) and +145 to +355 ms per list on 2000 attributed files;
  parked on `t3/r117a-gitlist-attrs-parked`.
