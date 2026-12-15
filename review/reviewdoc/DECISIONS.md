# review/reviewdoc: decisions, departures, doubts

> **dtreview is gone.** The `dtreview` command, `review/view` and the ledger's marks were retired
> on 2026-11-24 (see "dtreview retired" at the end of `review/DECISIONS.md`). Passages below that name them
> describe code that no longer exists; they are kept as the record of why things are as they are.
<!-- retired-ok: dtreview -->

Written 2026-11-19, revised the same day after review 1 (nine failing tests, twenty mutants) and
ruling R14. The model for "a review view of a change set from the ledger: every change shown in
full, most important first, each item markable as reviewed, rendered through the same text view".
The promises are in `doc.go`; this file says what was chosen and why. Doubts are marked
**Doubt**.

## Call order matches calls by name (front's ruling, 2026-12-02, call-order review round 1)

`CallOrder` has no types: `x.M()` makes an edge only when exactly one changed declaration is named
`M` (so `err.Error()`, `f.Close()` pull in nothing), `pkg.F()` (pkg an import of the file) goes to
every changed `F` in another folder, a bare `F()` to the changed `F` in the same folder.

## R115: a tick is a tick (2026-12-01)

A mark is the person's statement and always a plain tick: `Mark(ContentID)` and
`MarkAll([]ContentID) (n int, err error)`, no check against what was painted. Deleted: `Shown`,
`PartShown`, `Doc.CheckShown`, `Session.MarkShown`, `Mark.Unread`, `Session.MarkUnread`,
`MarkedUnread`, `Item.Held`, `Item.ReviewedMark`, `Progress.MarkedUnread`, `claim.MarkedUnread`,
`claim.MarkedAs`. A lapsed mark's line is `claim.ChangedSinceTick`. Old store: version 2 files with
`"unread": true` still read, the flag ignored (a plain tick); the file is always written as version 1.

## Stage 2 L1 (2026-11-27): the build takes the load's Go analyses

`Options.Analyses` (and `Session.ReloadShared`) hand `study` the analyses gounits.SplitWith made
in the same load, so a Go file is not parsed a second time (review/gounits/DECISIONS.md 13).
They are one load's: `study` ends them (`Done`) and `derive`'s callers clear the field before the
Options reach the document's frame or the session, so no later build (SetOptions, Reload) and no
document keeps them. Output is unchanged; `parseonce_test.go` keeps the old path as the oracle.
## Stage 0 part 3 (R103; 2026-11-26): what a mark changed, for the pane

- Every document has a number (`Doc.Gen`, from a package counter; 0 for a `Doc` made by hand).
  `local` records, for the document it makes, the rows that differ from its parent at the same
  index (the items it settled anew, the lane headers whose count changed) and from where the rows
  at the end may differ (the lapsed marks' row). `Doc.Since(gen)` unions them back to that
  ancestor, at most `sinceMax` (64) marks back, without keeping the ancestors alive (numbers, not
  pointers). A reload, `rebuilt` and a lens have no such step: `Since` says no.
- `SameRow` / `SameItem`: every field a view reads (reflect, with the ledger position and the file
  change pointer left out) and the file's bytes on both sides. Run off the UI goroutine (the
  loader's `PlanReload`).

## Stage 0 (R99, R102, R103; 2026-11-26): a mark is local, the store writes behind

- **A mark settles only the items its marks decide** (`local.go`). A build (`assemble`) leaves a
  `frame`: each item's place in Items and Rows by ledger position, each lane header's row, the
  item of each content id. A mark (Mark, MarkAll, Unmark, Dismiss, a
  superseded lapsed mark's removal) changes the sorted `Doc.Marks` and settles the item of each
  changed content id and the items near the changed marks' places (resolve's rules, `settle`);
  the other items, rows and indexes are the earlier document's, shared. Lane counts, the lapsed
  row, Orphans and Progress (now counted at build and kept) follow. Work: the changed files'
  items, plus copies of the pointer slices (Items, Rows, bySeq) and of the marks (memory moves,
  one allocation each). Nothing is derived again and the store is never read at a mark.
  `TestZZLocalMarksEqualAFullBuild` holds the result to a full `Build` of the store's marks.
- **Falls back** to assembling again from the build's items (no derive) when the frame is not
  local: a Lens or Collapse (they may read the marks; nothing sets them today), two items with one
  content id, an item in no row or two.
- **Builds run outside `Session.mu`** (Open, Reload, ReloadWith, SetOptions take `Session.build`):
  Doc is an atomic load and never waits; a mark during a build is made on the document shown,
  logged, and carried into the new document when it is in (the store was read before; putting
  and removing again is the same). `TestZZLocalMarksDuringAReloadAreCarriedIn` hung before.
- **Removed `Doc.Stored`** (the store's marks, untouched): nothing read it.
- **The FileStore writes behind** (`filestore.go`): Put/PutAll/Delete queue the change and return;
  one writer per path in the process (`storeWriters`, shared by every FileStore of that path, so a
  store made again after Sleep queues behind the old one's changes) reads the file, applies the
  queued changes in order and replaces it once. A failed write keeps its changes first in the
  queue (the file is always a prefix of the changes made) and is said once per run of failures
  (`Failure`). `Marks` reads the file and applies the changes not yet in it; it never waits for a
  write under way (R105: a write stuck on the disk holds no lock anyone waits for) and reads again
  when a write began during its read (`TestZZStoreBehindMarksAcrossAWriteLanding`). `Flush(wait)` is called by `ui.Loop.Close` and embed's close before StateDir is let
  go, bounded by `FlushWait` (1 s); past it the error names the count, and the writer goes on.
- **Doubt:** two marking Sessions on one store in one process do not see each other's marks until
  a reload (before, each mark re-read the store). None exists: the embed's second session (review
  as text) only reads. A New after Sleep while a write is stuck does not wait for it; its own read
  of marks.json in `openMarks` is on New's thread as before (bounded by gitobj.ReadRegular).
- **Doubt:** a write that keeps failing is retried at each change and at Flush, not on a timer.
- **Fix round 1 (independent reviews of 8511225b):**
  - `pathMarks` is an interval index per path (marks with hunks by Start, running maximum End;
    marks without hunks apart), built again once at the first query after the path's marks change:
    a bulk mark of one file of K items was K² log K (9.7 s at 4000 items), now K log K.
    `MemStore`'s put of up to 4 marks scans instead of building a map of every mark.
  - `record` never removes a content id the same call puts: a stored pre-R37 fold mark (Repeat set,
    same content id) is replaced by the new mark, not superseded after it (the bug was there before
    Stage 0 too: the old record read the pre-mark document the same way).
  - Writers are keyed by the directory's canonical spelling (`comments.Canonical`: symlinks, case,
    NFC/NFD), resolved in `NewFileStore`, which is called off the UI thread (OpenLoop, embed's
    load). The test hooks see that canonical path.
  - `OnFailure` (Behind): the writer calls the UI's wake when a run of failing writes begins, so
    the strip says it without a key press; ui registers in New and stops in Close.
  - embed: when Close's waiter gives up at CloseWait before Close's work flushed, it looks
    (`Flush(0)`) and records ErrMarksNotWritten, so Err at Done is never silent about marks not on
    disk (any CloseWait). **Doubt:** if the write lands after Done, Err still says it was not
    written (true when Done closed).
- **Manager's ruling (Stage 0, round 3): a store follows the file it resolved.** A symbolic link
  re-pointed or removed while the editor runs is not followed: the writer goes on writing the file
  it resolved, and `Marks` reads that same file (the final writer's path), never the store's own
  spelling through the live link (`TestZZStoreBehindMarksReadsTheFileTheWriterWrites`). The
  reviewer's two subtests that expect the new target are superseded by this ruling.
- **Folder handle (StateDir owner, round 6):** a writer reads and writes through an `os.Root` of
  its folder, opened when it is made (embed gives its owner's, `OpenRootFileStore`): a folder
  removed and made again at that path is another folder with another writer, and the old
  writer's late write never lands in it. The key is `rootKey` (the handle's fstat); a writer whose
  folder is gone (removed, or no longer the folder at its path: an inode number may be reused) is replaced at the next lookup. One folder = one
  device and inode, a link, and on darwin one birth time (`sameFolder`). A following writer
  looks before each write and again after a failed one (the folder made again while the write
  ran), trying once more if it moved. `MoveAside` renames the
  file through the same handle. A writer made from a path (OpenFileStore, NewFileStore,
  OpenResolvedFileStore) follows that path: before a write, if the folder there is another one
  and has no writer of its own, it moves there (`refollow`; TestZZRevStage0DirectoryDeletedUnderIt:
  a folder removed and made again under a live store gets its queued marks). A writer given a
  folder handle (embed's owner) is pinned and never follows; a pinned store joining a writer pins
  it.
- **Round 5:** a writer is keyed by its folder's identity (`storeKey`: device and inode, one Stat,
  nothing listed), so every spelling and every mode reaches one writer (embed non-local
  `Options.Store` with a symlinked StateDir now resolves it with `changeset.RealPath` too, as
  the local case does, on New's thread with nothing listed). A panic inside a write is reported
  once through `safego.Unowned` and the write fails (its changes stay queued).
- **Round 4 (manager's ruling): the join is deleted.** `OpenFileStore` makes the marks folder if
  it is missing, spells the path once (`comments.Canonical`) and takes that file's one writer; no
  later re-resolve, no alias, no hand-over. A folder that cannot be made: the caller keeps marks
  in memory and says so in one line (ui's OpenLoop, embed's openMarks). `NewFileStore` is
  `OpenFileStore` without the error (tests). Removed: `storeWriter.unresolved`, `.alias`,
  `storeChange.seq`, `changeSeq`, `storeJoinHook`, `resolve`, the nearest-parent walk, every
  alias-following loop (queueChange, Flush, OnFailure, Marks), and the only place two writers'
  locks were held together. `final()` stays as `return w` for a reviewer test. Superseded with it:
  the reviewer tests that make a store before its folder or symlink exists. The entries on the join
  below (rounds 2 and 3) are history.
  - Where a store is made: ui's OpenLoop (before the window) with `OpenFileStore`; embed's
    loadState (on New's thread when StateDir is free) with `OpenResolvedFileStore`: StateDir is
    made and resolved already (changeset.StateOutside, no directory listed), so the store makes
    and lists nothing there (R102 `TestR102NewListsNoDirectory`, after the rebase on 88c37507).
  - The writer goroutine reports a panic to every live editor (`safego.Unowned`, R100's
    `TestEveryGoroutineHandlerReports`).
  - embed's Close waiter, when load is not done yet, looks at StateDir's marks writer by path
    (`marksAt`, set in New): an earlier Editor's changes stuck on the disk still make Err say
    ErrMarksNotWritten at Done.
- **Round 3: the join has no window.** A writer joining another hands its queue over holding the
  target's lock and then its own (no code holds one writer's lock while taking another's), so a
  change made during the hand-over waits and follows the alias, behind the queue handed over; the
  two queues merge by `storeChange.seq` (one counter for the process, taken under the writer's
  lock). `TestZZStoreBehindPutDuringAJoinKeepsTheOrder` forces a Put inside the hand-over
  (`storeJoinHook`); the old windowed hand-over fails it.
- **Fix round 2 (independent review of b8638a95):**
  - Places are found with `spans` (spans.go), an implicit interval tree over the ranges sorted by
    start (each middle element holds its subtree's largest end): a query costs O((k+1) log n) for
    k answers whatever the ranges (one wide lapsed mark over the file made the running-maximum scan
    read every earlier mark per item: 213× for 8× items). Both the items' `placeIndex` and the
    marks' `pathMarks` use it. `zz_spans_test.go` counts nodes for one wide, nested and identical
    ranges.
  - A store made on a directory not there yet is keyed from its nearest existing parent and its
    writer is unresolved: each write resolves it again, and once it is another writer's file it
    joins that writer (queue, names, wakes handed over in order; later changes and Flush follow).
  - The write hook (tests) sees every name of the file (each store's spelling and the key): a
    disk stuck under one name is stuck under all. **Reviewer test in conflict:**
    `TestZZRevStage0OneFileTwoNamesKeepsTheOrder` blocks the write under one name and requires the
    other name's Flush to succeed meanwhile, which one ordered writer cannot do; it passed at
    b8638a95 only because the hook saw /private/var where the test named /var (with a canonical
    temp directory, as on Linux, it fails there too). Left failing for the manager's ruling, not
    edited.

## Ruling R81, option N (2026-11-23): sort, show every change in full, one run-time test

Read this first: entries below that speak of `Check`, `check.go`, `check_go.go`,
`check_repeat.go`, proofs, "proved", the Mechanical lane, "format only" / "comments only" /
"line endings only" classes, repetition (`repeat.go`, `REPETITION.md`, "same text / same edit as
N", "mark all N") or a refused mark are history. That code is deleted, not switched off; it is
kept readable on the branches `review-proof-archive` and `review-grouping`.

- **What is left at run time**: `coverage.go`. Every change of the change set is in exactly one
  item that a row holds, with its own bytes, and no item holds anything else. Nothing else
  (manager's ruling on review rev-r81-n: `ledger.Verify` and `Options.VerifyLedger` are gone
  from the editor's path; `dtreview verify` still runs it). A file that cannot be read is its
  own item ("cannot be marked"), never a failure. A failure is a `BannerRow` whose first line is
  `claim.NotCovered` ("Check failed: this review may be missing or misstating changes."), the problems
  behind it. (The old second sentence, "Marks count as not read", went with R115.)
- **A failure blocks nothing** (R55). The banner is the whole effect: marks, counts, glyphs and
  folds are as they were (R115: a tick is a tick; before it, a failed check showed marks as "not
  read").
- **Nothing is demoted or labelled mechanical; the one grouping is R114's sections.** A change of
  line endings or of the byte order mark is a plain change whose reason names it (`signalEOL`,
  `signalBOM`); the Go line-ending suspicion is gone with the token proofs. The order is a hint
  and is not checked.
- **Sections (R114)**: rank's first key is `Item.Section()`: Code, Tests, Generated. Computed,
  never stored, from the side the file is now (`itemPath`: target, or base for a deletion):
  generated if that path is generated by name (`pathkind.IsGenerated`, lock files included) or
  that side of a Go file has Go's header as go.dev/s/generatedcode defines it
  (`gounits.HasGeneratedHeader`, before the package clause; study's label reason, one rule for
  both), else tests, else code (docs are code, unlike gitlist's Docs group). A rename out of
  vendor/ or a removed header is code; `gounits.IsGenerated` (any line) stays promote-only.
  File heads are keyed by title and run within the section, not by lane.
- **File heads say +N -M (R114 landing 2)**: `Doc.FileLines` (the frame's, counted at assemble
  from `Item.ChangedLines`, bytetext's line ends) is every file head's count, the same on each
  run of a file. Landing 2's merge of a generated or very large file into one item was withdrawn
  after its first review (single hunks bypassed it, a merged item broke the frame budget, a
  threshold crossing lapsed untouched ticks); `gounits.Whole` and `Item.StartsFolded` stay as
  the rule landing 3 will fold files by, at the file level, and nothing acts on them now. A file's items share
  one section, so a file split across lanes stays inside it. `SectionHeader` rows replace the
  lane headers (the lane strip, "mark section", counts and lapsed counts are per section);
  lanes order items inside a section and have no row. The generated-file and lock-file
  reasons are labels (no lane, no points): the section, not a score, places those files.
  `claim.NotCovered` ("Check failed: this review may be missing or misstating changes."), the problems behind it.
- **A failure blocks nothing** (R55, R115). Marks are made and shown as usual while it holds.
  The failed state changes no mark and never what is folded: no fold opens or closes when the
  warning starts or clears.
- **Nothing is demoted, labelled mechanical or grouped.** A change of line endings or of the byte
  order mark is a plain change whose reason names it (`signalEOL`, `signalBOM`); the Go
  line-ending suspicion is gone with the token proofs. The order is a hint and is not checked.
- **Held by tests, not at run time**: the text's escaping and read-back (package `readback`, the
  old checker's decoder, used only by tests; `zz_r81n_bytes_test.go`), the content id over
  bytes, mode and place (`TestR81NMarkLapsesOnBytesModeOrPlace`, `TestContentIDCoversEveryShownFact`),
  what the pane draws (ui `TestR81NPaneRowsReadBackAndMarksLapse`).
- **Kept on purpose**: `Mark.Repeat` / `FromFold` is how marks stored before ruling R37 (made
  on a folded member) are read: they never apply. It is a store format, not repetition.
- **Lost** (the note's "what a person loses"): "same edit" groups and their "mark all N" button;
  "format only" and "comments only" labels; a gofmt over many test files now ranks each
  reformatted test file as a suspicion ("old test lines changed"), which can bury a real change
  (two reviewer tests that held the old quieting are deleted); order mistakes go unwarned.

## Repository internals are not reviewed content (ruling B-a, 2026-11-21, stream B)

Review hide3 (5cb502c): a `.git` unit (`changeset.KindNested`) was shown as two digests
(`oldblob=`, `newblob=`), yet could be marked (a hook added was "reviewed"), and dtreview exited
0. Ruling B-a narrows the promise instead of adding a mechanism: "nothing is hidden" covers the
worktree's files; `.git` is not reviewed content.

- **Never markable.** `unmarkable` gives `claim.Internals` ("repository internals (.git) are not
  reviewed here: never marked, not counted") for an item with a `KindNested` excerpt, so `Mark`
  fails with `ErrUnmarkable` and that reason;
  `ledger.SetReview`/`Ack` refuse it (`Ledger.Internals`), and a restored mark of it drops to seen.
  The item's "cannot be marked" line is the one line that states it.
- **Not counted.** `Proof.Internals`/`Progress.Internals` count these items apart; they are not
  in `Progress.Total`, so they never keep a review from done. `ledger.Coverage` skips the unit
  (its `Verify` counts the units outside `.git`). Check re-derives it (`ckInternals`).
- **Does not make commands exit 1.** dtreview's `unexamined` no longer lists `.git` units. The
  former path (a `.git` below the top under a repository base counted as not examined until the
  reviewer marked it reviewed, "accepting it as it is") is removed, with
  `ChangeSet.Uncompared`. Nothing parallel was added.
- **A hint, names only.** (Removed in R117 B with the session snapshot store,
  2026-12-06: `wsfacts.Facts.Internals`, `ChangeSet.BaseTaken`, and the workspace
  row's snapshot-mtime `.git` line are gone; see `notes/KNOWN-LIMITS.md`.) Originally,
  `wsfacts.Facts.Internals` named paths under `.git/hooks`, `.git/config` and
  `.git/info` modified after `ChangeSet.BaseTaken`.
- **Reviewer tests in conflict**: `TestZZReviewHide3GitHookIsADigestMarkedReviewedExitZero`
  (requires exit 1 from show/status/list) and `TestZZReview6_RepositoryBaseMarkOnDotGitUnitSurvivesItsContent`
  (its fixture marks a `.git` unit; it then requires status/verify not to read complete) assert
  the old letter. Left failing for the manager's ruling, not edited.

## Ruling B-d (2026-11-21, stream B): narrowed, mechanism removed

- **A tab stays the file's byte; every drawer marks it** (clause 2 as corrected by the manager).
  `encode` keeps a tab inside a line as itself (a tab or space ending a line stays `\t`/`\x20`), so
  lines with tabs are `Exact`. Requirement on every drawer, unconditional: draw each tab as a
  visible tab mark. `dtreview` does (`markTabs`: `\u{9}` in esc, reasons and its safeWriter); the
  pane's renderer must draw a tab glyph (stream A's work, not built here). Removed:
  `Line.ExactTabs`, `EncodeLine`, `TabsAlike`, Check's `ckTabExact`/`ckBlanksAlike`.
- **No byte inside any `.git` is read.** `changeset.metaEntry` sums the unit's type and the
  names, sizes and times of `changeset.Internals` (hooks/, info/, config, config.worktree, the same
  under modules/); wsfacts' hint reads the same listing by time. Best-effort: a `.git` that cannot
  be listed gives no hint and no error; a repointed `.git` file is not a change. `countTree` skips
  `.git`. Removed: `metaSum`, its error-text stand-in sum, `maxMetaEntries`.

## Review hide4 fixes (2026-11-21, stream B)

- **Tabs** and **.git**: superseded by ruling B-d above.
- **show and status.** show heads a `.git` unit `[#] claim.Internals`; status's signals do not
  count or list it.
- **Hint.** Also names `config.worktree` and, under `modules/`, each submodule's `config`,
  `config.worktree`, `hooks/` and `info/`.

## One escaper for dtreview (ruling B-b, 2026-11-21, stream B)

`dtreview show` printed with term.go's own escape, which left raw a trailing space or tab, a
space other than U+0020, the blank braille pattern and a tab inside a line: a removed and an
added line could draw alike (`TestZZReviewHide3ShowPrintsOldAndNewLineAlike`). term.go's escape
is deleted; `esc` is `reviewdoc.Encode` (this package's `encode`, exported). dtreview's spelling
is now this package's (`\u{1B}`, `\xFF`, uppercase). **Reviewer tests in conflict**:
`TestZZReview2Claim_SessionBaseErrorIsEscapedTwice` and `..._WorkspaceLineEscapesPathsTwice`
look for the old lowercase `\u{202e}`; they get `\u{202E}`, escaped once. Left failing, not
edited.

## Nothing is hidden, narrowed: no digest for held bytes, content not held named (2026-11-21, stream B, second reopening)

The class "held text shown only as a digest" reopened twice (`zz_review_hidden_text_test.go`,
then `zz_review_hidden2_*`: one NUL in a colour log or a form-feed file, every UTF-16 file, a
digest taken for the bytes, a 21 MiB file not held marked, `status`/`verify` exiting 0). The manager's rule for a class that reopens twice:
narrow the promise instead of tuning the rule.

- **Every byte the ledger holds is shown. No digest replaces held content, ever.** A side of
  whole content that is valid UTF-8 is escaped lines (`encode`, R16: every non-printing byte
  escaped); any other side is a hex dump, `display.HexLine` (offset, hex, printable column;
  `Line.Hex`), the one hex dump of the repository, also printed by `dtreview show`. The choice
  is exact (`utf8.Valid`), not a heuristic, and hides nothing either way. No encoding is
  guessed: UTF-16 is its bytes (a hex dump with its byte order mark, escaped lines without).
  `changeset.NotText` and `ckNotText` are deleted; `LineDigest` is never made (the constant
  stays for its value and the ui's switches). `Item.Lines` holds every line; paging a very
  large side is the display's job and never drops a line.
- **Content not held** (over the size bound, `changeset.Change.Unheld`: a side with a SHA-256
  and no bytes) is named on the item's "cannot be marked" line, `content not held: N bytes,
  SHA-256 H` (`over the size bound` when the size is not known: a file of an ignored group).
  It is `Unmarkable`, so `Mark` refuses it; `ledger.SetReview`/`Ack` refuse it and a restored
  mark of it drops to seen; `Coverage` counts it unseen. dtreview's `unexamined` lists it, so
  every command that reports coverage (`show`, `status`, `verify`, `list`, `mark`) exits 1 and
  says what was not held (R16).
- **Check re-derives both** with its own code: `ckValidUTF8` for the form, `ckHexLine` reads a
  dump back to bytes, `ckUnheld` finds content not held, which must be unmarkable and named by
  its SHA-256. Mutants N13, N21, HX1-2, NH1-3.
- The promise's words (`claim.NothingHidden`) now say "every changed byte the review holds"
  and that content it does not hold is named and cannot be marked.
- **Doubt**: a Latin-1 or other non-UTF-8 text file added whole is a hex dump, not escaped
  lines (its line hunks stay escaped lines); readable, but less so. Escaped lines would also
  show every byte; the brief asked for hex where the bytes are not text, and UTF-8 validity is
  the only exact line.

## Labels say only what is true (review of R37, 2026-11-20, stream B)

`zz_review_nodemote_label_test.go` found three labels that stated something false.

- **A repeat label names exactly the kind of difference** (`claim.Repeated(others, sameText,
  onlySpace)`): equal bytes; "differing only in spaces, tabs or line breaks" when every hole
  value is the lead's (one key, so every other byte is white space, CR LF included); else "with
  other names or values". `RepeatLink.OnlySpace` is new; Check derives it again from its own
  hole values. A space inside a string is a value, so such places say "other names or values".
- **No ordering words on a proved class.** The label was `<class>, not demoted: shown in full,
  ordered after unproved changes`; `covered` orders a proved item after the unproved ones of
  its lane only when its suspicions are all about the file or the task, and Decisions comes
  before Logic, so the clause was false of some items (a format-only change of a line with an
  invisible character is ranked first). Dropped: the label is `<class>, not demoted: shown in
  full`. The order itself is unchanged (a hint, R36).
- **Old fold marks lapse** (manager's ruling: marks only from shown bytes). A mark with
  `Mark.Repeat` set was recorded on a folded member, whose bytes the reader never saw; it now
  applies to nothing (`Mark.FromFold`): its item is unreviewed again (Lapsed), and the mark is
  said once on it, `lapsed: marked reviewed <time> while folded under another item's text, not
  from this item's bytes (<title>)`, like other lapsed marks. The exemplar's own mark (taken
  on its row, `Repeat` zero) stands. The "reviewed as a repeat" note is gone. Check applies the
  same rule and holds each lapse line to its reason. `TestRepeatMarkRecordedWhileFoldedIsKept`
  (builder test; the mark is still kept by the store) now asks for the lapse.
- **Doubt:** a reader who marked many members while they folded sees them all return to
  unreviewed after updating; that is the ruling's intent (nothing marked but from bytes shown),
  and each says why once, but it is work handed back.

## No demotion (ruling R37, 2026-11-20, stream B)

The final review of the demotion proofs (`zz_review_fold3_*_test.go`) reopened two classes a
fourth time, so R37's stop rule applied: **v1 has no demotion.** Supersedes the sections
"Demotion proofs after the review of R36" and "Demotion classes narrowed" below, and the folds
of "M3: repetition", which are kept as history.

- **Nothing is folded, collapsed or moved out of view by a proof.** The Mechanical lane holds
  nothing (`Mechanical` is kept, deprecated, so the value keeps its name; `Lanes` is Decisions
  and Logic). A proved class ("format only", "line endings only", "comments only") is a label,
  `<class>, not demoted: ...` with its proof, on an item shown in full in Logic or Decisions;
  Check still proves every stated proof again (`ckGoMechanical`) and fails any reason or item
  that asks for the Mechanical lane. A proof orders: `covered` puts a proved item after the
  unproved ones of its lane (a hint, R36).
- **Repetition is a label** (REPETITION.md, "Repetition labels"): every place of a group is
  shown in full and says `repeat: same text as N other places: ...` (byte-equal changed lines),
  `repeat: same edit as N other places, differing only in spaces, tabs or line breaks: ...`
  (same names and values) or `repeat: same edit as N other places, with other names or
  values: ...`, in
  `claim.Repeated`'s words, listing the first 8 places. Removed: `RepeatRow`, `Doc.Folded`,
  `Options.Unfold`, `Session.MarkRepeat`, `ErrExemplarUnreviewed`,
  `Line.Member`, `LineRepeat`/`LineMember`/`LineBinding`, `RepeatLink.Folded/Bindings/In`,
  `docview.Snapshot.RepeatReceipt`, and the fold proofs in builder and checker (place of a
  file, file-name tags, build constraints, dot and blank imports, printed headers, line-for-line
  text, the declaration walk as a proof: `ckRepInstance`, `ckRepLines`, `ckRepNamed`,
  `ckRepElsewhere`, `repWritten`, `repPlaceKey`, `repNameTags`) with their mutants. Kept: the
  groups, the near-misses (the declaration digest now only feeds `SignalRepeatContext`) and
  the work budget. `Doc.MemberText` is kept, deprecated, returning `"", false` (a reviewer test
  calls it). No public field the editor (`ui/`) uses was removed.
- **"Nothing is hidden" is plain** (`claim.NothingHidden`): every item is in an item row with
  all its bytes, or in a placeholder the reader asked for (`Options.Collapse`); Check verifies
  it independently of the builder, and holds every label to its own groups.
- **Marks only of items shown**: an item row, its content id. A stored `Mark.Repeat` from before is still read; nothing sets it. See "Labels say only what
  is true" for what it now means.
- **Reviewer tests rejected by R37** (their fixture needs a fold; they fail on that line,
  unedited, and `TestMutants` skips them): `TestZZReviewFold2PackageDecidesWhatTheFoldedLineCalls`, `TestZZReviewFold2TypeOfTheReceiverIsAnUnprintedHole`, `TestZZReviewFold2ValueTheFoldedLineUsesIsAnUnprintedHole`, `TestZZReviewFold3BuildConstraintIsReadByItsPlace`, `TestZZReviewFold3FileNameIsReadUpToItsFirstDot`, `TestZZReviewFold3CarriageReturnInARawStringIsCutOutWithItsHole`, `TestZZReviewFold3BlankLineOfTheContextDecidesTheCommentGroup`, `TestZZReviewFold3GuardBytesTheTokensDoNotHold`, `TestZZReviewFoldImportDecidesWhatTheFoldedLineCalls`, `TestZZReviewFoldGenericCallInTheContextIsAHole`, `TestZZReviewFoldExactTierFoldsUnderAnotherBlockHeader`, `TestZZReviewFoldGuardSiblingsDoNotFold`, `TestZZReviewFoldGuardNoFoldSurvivesAShortBudget`, `TestZZReviewM3bDeferBeforeTheErrorCheckFolds`, `TestZZReviewM3cStatementOnTheWrongSideOfItsNeighbourFolds`.
- **Builder tests changed:** the fold tests were deleted (demotion_test.go's fold section:
  imports, dot and blank imports, nothing outside Go, place, name tags, headers, blank lines,
  line for line; `TestAttack9ValuesArePrintedWhole`, `TestAttack9MarkRepeat`,
  `TestRepeatMarkFoldedMember`, `TestRepeatQ2ShownDeterminesTheMember`,
  `TestRepeatQ3NoSuspicionFolds`, `TestRepeatQ5UnfoldChangesNothingElse`,
  `TestCheckRefusesAFoldedMinority`, `TestCheckRefusesAFoldInAnotherDeclaration`); the others were rewritten to the label form (folded counts
  became "every item shown, these labelled"; Mechanical expectations became the label in
  Logic; `TestRepeatFoldIsProved` → `TestRepeatGroupIsLabelled`,
  `TestAttack7FoldsStayInTheirLane` → `TestAttack7LabelsStayInTheirLane`,
  `TestRepeatDeclarationFoldsUnderOneBinding` → `TestRepeatDeclarationUnderOneBinding`); new: `repeat_label_test.go`.

## Layout

| Path | What |
|---|---|
| `reviewdoc/` | The model: items, lanes and reasons, marks, stores, `Session`, row text. Imports only `review/{ledger,changeset,diffcore,bytetext,gitobj}` (gitobj for ReadRegular). |
| `reviewdoc/check.go` | The checker: a second implementation, sharing only types (below). |
| `reviewdoc/docview/` | The document as one flat text with a line map (`NewFlat`): `kgz review text`, the pane's probes and `ReviewItems`. No frame paints it (R69). |

Why `review/reviewdoc` and not `composite/`: note 06 section 8.1 makes the review document a
*projection* of the ledger with no state of its own, and the composite document (item tree,
fractional order keys, marker windows, owned blocks) does not exist yet. When `composite/`
exists, `Doc.Rows` is what its `Review` profile is generated from.

## Review 1: what was wrong as a class, and the fix for the class

**1. Ranking could demote without proof (R14).** Four tests, one cause: lanes below Logic were
reachable by a path (`Tests & docs`), by a content kind (`Opaque`), by a proof that ignored
suspicions, and text rules compared added with removed counts. Fix, in `rank.go`:
- Lanes are now Decisions, Logic, Mechanical. `Tests & docs` and `Opaque` are gone; tests, docs,
  binary and huge are `Item.Tags`, shown on a `tags:` line and usable in `Options.Collapse`.
- The lane is a function of the reasons: Decisions if any reason is a suspicion; else Mechanical
  if the class is proved; else Logic. A proof on a suspicious item is recorded ("not demoted")
  and changes nothing. No reason has negative points.
- Every rule is add-only. Path rules and kind rules add a suspicion or points. Text rules fire on
  any occurrence in the added bytes, whatever the content kind, and never read the removed side.
  One rule reads the removed side and only adds: old lines of a test changed or removed.
- Added bytes that do not show as text (invisible or look-alike characters, invalid UTF-8,
  binary data) are a suspicion, whether the change set calls the file text or binary. So every
  changed binary is in Decisions; a text file that becomes binary gets a second reason.
- Property test `TestRankNeverDemotesWithoutProof` (1,000 random items by default): no path or
  name lowers an item below an unknown path; no content kind or unknown content lowers it below
  the same bytes as text lines; adding a suspicious line never lowers it and always gives
  Decisions, whatever is on the removed side; Mechanical only with the test's own proof.
  `TestEveryRuleFires` pins every rule and every needle.

**2. `Check` shared code with what it checks (R14).** Hand mutants survived because the proof
called the mutated function. Fix: `check.go` is written apart. It has its own content hash (the
preimage written out, one SHA-256), its own line-ending and BOM proofs (normalise and compare),
its own rule for what can be marked and which mark applies, its own search for the items near a
lapsed mark, its own decoder of the display encoding and its own list, by code point, of what
must not appear raw. It calls one function of the package, `RowLines`, to get the text it then
decodes. `TestCheckSharesNoCode` parses the package and fails if `check.go` calls anything else,
or if anything else calls a `ck` helper. New in what Check covers: the stored marks as the store
returned them (`Doc.Stored`) against what is shown; the text of every row (every fact, every
byte, counts); ranked order; lane against reasons. `docview.Check` does the same for the
display: every row in the buffers, whole and in order, positions on the right side.
`TestMutants` applies 44 mutants through `go test -overlay` (the tree is not touched): review
1's twenty, ported, and 24 more. Result: 30 noticed by Check on the probe documents, 14 by the
suite only, 0 survive. Of review 1's twenty, 17 are now noticed by Check itself; the three that
are not (M10, M14, M15) change what a `Session` does, which no check of a document can see.
The other suite-only ones are rule changes (what counts as suspicious, what is escaped beyond
the checker's own list), `Session` and store behaviour, and `docview` receipts.

**3. A lapsed mark could be stuck and uncounted.** The state of a (mark, item) pair was defined
by two loops that disagreed. Fix: one state machine (comment in `mark.go`, P4): a stored mark
applies, or is lapsed and then *flagging* (on every unreviewed item at its place) or *listed* (in
the lapsed row, when nothing unreviewed is at its place). Never on a reviewed item. `Session.Mark`
of an item, reviewed already or not, removes the lapsed marks at its place that flag nothing
else. `Progress` counts items and marks apart and both add up
(`Total = Reviewed + Unreviewed + LapsedItems + Unmarkable`;
`Lapsed = LapsedOnItems + LapsedListed`; stored = `Reviewed + Lapsed`), and prints both units:
"24 of 392 items reviewed; 5 lapsed marks (5 on 5 unreviewed items, 0 listed)". A placeholder
says how many of its items show a lapsed mark. `TestLapsedMarksAreCountedShownAndClearable`
checks the sums, one text line per shown mark, and that marking everything and dismissing the
list always reaches zero.

**4. A collapsed item could be marked.** Fix: `Mark` needs the item expanded in the current,
proved document (`Doc.Shown`), else `ErrNotShown`.

**5. Different bytes could read alike.** Fix: one display encoding (`escape.go`, P7). Everything
that is not a visible character is `\u{...}` (controls, all format characters, every space but
U+0020 and tab, separators, private use, unassigned, default-ignorables such as Hangul fillers
and the grapheme joiner, variation selectors, blank braille); invalid bytes are `\xHH`; the
backslash is doubled, so no content can spell an escape; CR LF, lone CR and a missing final
newline are `\r\n`, `\r`, `\ (no newline)`; trailing spaces and tabs are escaped. Facts are
`name=value` words, quoted when they hold anything but plain path characters. Injectivity is
tested by decoding (`TestTextIsInjective`, 8,000 random byte strings built from the hard cases,
with Check's decoder) and by comparing texts; `TestHiddenCharactersAreEscaped` lists code points
by number and checks that the builder's rule and the checker's list agree on all of Unicode.
(Superseded by review 2, item 4 below: mixed-script look-alikes are now escaped.)

**6. The end of an item mapped onto its last newline.** Fix: `SourceOffset` maps every column
through the encoding; the position after the last newline is the end of the last line;
`Position` is the inverse. `TestPositionsRoundTrip` covers every kind of row in both sources,
every display position and every source byte.

**7. Lapsed marks were compared with every item.** Fix: an index by path with hunks sorted by
start and a running maximum of ends (`placeIndex`); the checker has its own. Budget, stated and
tested (`TestResolveBudget`, `TestBuildBudget`, `BenchmarkResolve20k`,
`BenchmarkBuildAndCheck20k`): 20,000 lapsed marks against 20,000 items resolve in under 0.1 s
(measured 21 ms over 400 files, 27 ms in one file; review 1 measured 2.8 s); a whole `Build`
with `Check` at that size takes about 0.2 s, one `Session.Mark` about 0.2 s.
`TestPlaceIndexMatchesEveryPair` compares both indexes with the pairwise definition.

**Disputed tests:** none. All nine `TestReview1_*` pass unmodified.

**Own tests changed, and why (none weakened):** `TestLanesAndReasons` expected `README.md` and a
new test file in `Tests & docs` and an image in `Opaque`; R14 removes those lanes, so it now
expects Logic or Decisions plus the tag. Tests that mark a random item now expect `ErrNotShown`
when it is collapsed. Expected texts follow the new encoding. `TestCheckDetectsDamage` has seven
more kinds of damage.

## Review 2: what was wrong as a class, and the fix for the class

Five reviewer tests (`zz_review2_*_test.go`, copied unchanged, all pass) and three hand mutants
that survived.

**1. Bytes not read were read as harmless (R14).** A file over `HugeBytes` reaches us with no
bytes (`changeset.Entry.Data == nil`), so no rule ran and the item fell to Logic with "nothing
suspicious". Class rule, in `classify`: any excerpt whose bytes were not all read is a suspicion
labelled "not read": `Content == Huge` gives "content not read (over the size limit)" with its
blob ids; `KindUnreadable`/`KindUnexamined` (read error, limit, budget, timeout, too large to
walk) give "content unknown (not read)". Never demoted, whatever the path. Huge items stay
markable (the mark binds to the two SHA-256 ids; the existing "kept by blob id" doubt applies).
Test: `TestUnreadBytesArePromotedAndSaySo`.

**2. The document never said what its base was (R22.2, R23).** New `*BaseRow`, always the first
row after any banner: `base: source=A snapshot=…` (only this says "proved complete"),
`source=B commit=… tree=… spec=…` "complete only as far as the repository is honest; not
hostile-proof", plus `spec=HEAD was resolved through refs …` when `Rev.ByName`, and the
"outside the claim" lines (top `.git`, count of `cs.Unclaimed`); `source=none` for a change set
with no stated source (test literals). Everything comes from `cs.Base`/`cs.Target`
(`Rev.Source`, `ByName`, `Spec`, `ID`, `Tree`); nothing is inferred. The words follow
`cmd/dtreview` `session.claim`; they could not be shared because that lives in `package main`
(see doubts). `Doc.ProvedComplete()` = `Complete()` and source A. `Complete()` keeps meaning
"proved against the change set": the reviewer's own source test requires it true for a
repository base, and `ui/` reads it that way. Check holds the base row with its own reading
(`ckBaseText`): one row, first, the change set's Revs, the source's words, the ref name, and
no "proved complete" for B. Tests: `TestBaseRowNamesTheSourceAndCheckHoldsIt` (five damages).

**3. `FileStore` blocked on a FIFO with its lock held.** `read` now uses
`gitobj.ReadRegular(nil, path, 1 GiB, follow=true)`: non-blocking open, type checked on the
descriptor (a FIFO, device, socket or directory, also behind a symlink, is an error), guarded
by `IOTimeout`. It was the only file read in the package. Test:
`TestFileStoreRefusesNonRegularFiles`. New import: `review/gitobj`.

**4. Look-alike letters were shown raw (R14).** `lookAlikes` (escape.go): in a word (letters,
marks, digits, `_`) whose letters come from two or more look-alike scripts (Latin, Cyrillic,
Greek, Armenian, Cherokee, Coptic, Georgian, Lisu, Canadian Aboriginal, Tifinagh, Glagolitic,
Old Italic), every letter not of the word's majority script is `\u{…}` (tie: Latin wins).
`аdmin` → `\u{430}dmin`; `Мoсква` escapes the Latin o. One-script words, and other scripts
(Han with kana or Latin), stay raw. The same function makes a suspicion ("added bytes that do
not show as text", evidence "in a word of mixed scripts"). Decoding is unchanged, so
injectivity holds. Test: `TestMixedScriptWords`.

**5. Evidence cut the match off.** `window` keeps at most about 80 bytes around the first match,
on rune boundaries, `…` at each cut end. Test: `TestEvidenceIsAWindowAroundTheMatch`.

**Mutants.** The three survivors are R01 to R03 in `TestMutants`, killed by
`TestByteOrderMarkOutsideTheStartIsHidden`, `TestPathSegmentsIgnoreCase`,
`TestInvalidUTF8IsSuspicious`. R04 to R09 pin the fixes. 53 mutants: 31 noticed by Check, 22 by
the suite only, 0 survive.

**Own tests changed (none weakened):** `TestProgressDone` expects the base row first and the
notice second; `docview` round-trip premise counts 8 row kinds (it now covers the base row).
N14's pattern follows the renamed signal.

**Doubts (review 2):**
- (Settled in the consolidation round: the claim's words are made once, in `review/claim`;
  `baseLines` is its long form with `token` as the escaper, `BaseRow.Claim` gives the fields.
  Mutant R07 now drops `ByName` in `BaseRow.Claim`; Check still kills it. The base row's line
  is now `session snapshot ID of DIR, held by the reviewer (source=A snapshot=ID): proved
  complete ...` and `commit=ID tree=T from the repository at DIR (source=B) ...`; the tokens
  Check reads are the same.)
- **Doubt:** a whole word in one script that reads as another (Cyrillic `рау`) is not escaped;
  that needs Unicode's confusables table.
- **Doubt:** a source-A document says "proved complete" in its base row even with `VerifyLedger`
  off, i.e. proved against the change set, not re-verified against the tree.

## M3: careless agents and Go declarations (rulings R25 and R36; rewritten 2026-11-20 for R36)

The bar is an honest but careless agent. Three review rounds reopened four classes a third
time, because each fix was a list or a narrower count. Ruling R36 ended that. This section is
what is built now; the history of the earlier fixes is in git.

**Two promises, never one (R36.1).** The words are `review/claim`'s (`NothingHidden`,
`Ordered`, `NotProved`, `OrderUnconfirmed`, `Promises`); the base row ends with both
(`promise: ...`, `order: ...`), `dtreview` prints both, and Check requires both lines.
- *Nothing is hidden* is proved: every changed byte is shown, or is inside a fold or a
  mechanical class proved by the builder and again by the checker. Its failure is Check's
  error, the `NOT PROVED COMPLETE` banner, `Complete() == false`, no marks.
- *Ordered important-first* is hints: suspicions and the order within a lane. They may miss.
  Check still reads every hint again with its own code, but what it finds goes to
  `Proof.Order` (`Proof.OrderErr()`), never into its error. A document with differences gets a
  `BannerRow{Order}` headed `ORDER NOT CONFIRMED (nothing is hidden by this; ...)`; it stays
  complete and marks are recorded. A lane out of order (Decisions after Logic) is still a
  failure: lanes are structure, and Mechanical is a demotion.
- What moved from "failure" to `Proof.Order`: every signal `ckCareless` demands, the task
  links, the order within a lane, the near-miss reasons of repetition.
- On this repository's history (`TestRepositoryHistorySplit`, `...Repeat`: about 9,000 items)
  `Proof.Order` is empty: the two readings agree. The tests now require that.

**Demotion is the only thing that can hide a change, and it is a proof (R36.2).**
- *Format only*: the token stream of the **whole file** is equal with the item's hunks alone
  applied to the base, comments included, and every comment is in its place (see "Demotion
  proofs after the review of R36" below, which also says why *comments only* is a label and no
  longer a class). The builder (`gounits.FormatOnly`) and the checker (`ckGoMechanical`) each
  do it with their own code.
  The declarations' own tokens are only the cheap first test. So a declaration moved past
  another (two `func init`, `var _ = register(..)`: Go runs them in the order written) is never
  a mechanical class, whatever key it pairs with: the deletion alone changes the file. This is
  how repeated keys are "compared in a proved way"; `pairRepeated`/`ckRekey` still pair them by
  content, but only signals (hints) rest on that.
- Check proves again every proof a reason states, also one that did not demote ("format only,
  not demoted", "comments only, not demoted"): `states a proof ... that does not hold`. The
  builder never claims what the checker refuses. (No list of tool comments gates a class any
  more; see below.)
- *A proof covers the whole item* (`rank.go`, `formatOnly`): an item proved format only has,
  token for token, what the base had. Every rule that reads the item's text (needles in the
  added side, changed test lines) then adds points only. One rule for all of them, not a list
  of rules that are quieted. Not for comments only: tools read comments.
- *Line endings only, byte order mark only*: by the file's tokens for Go, by strict bytes for
  everything else (see below).
- Repetition folds: REPETITION.md (the whole declaration must be the exemplar's).

**Promotion rules, coarse by class (R36.3). All are hints.**

| Signal | Fires when | Lane, points, about |
|---|---|---|
| error handling changed (`gounits.SigErrHandling`; `SigErrRemoved` is the same constant) | a statement of an error path of a declaration both sides have changed or is gone, or the new side gained a blank assignment of a call | Decisions 80, change |
| error handling added | such statements gained, none lost | points 20 |
| exported API change; declaration removed; new exported symbol | per declaration key: signature tokens differ / key only in base / exported key only in target | Decisions 80 / 60 / 40, change |
| control flow, concurrency, panic | counts of the declarations differ | points 30/40/30 |
| test weakened: assertions removed | `_test.go`, fewer assertion calls | Decisions 80, change |
| comment read by a tool changed | tool-read comments of the declarations differ | Decisions 70, change |
| Go file does not parse | new side fails `go/parser` | Decisions 60, change |
| generated file hand-edited / changed | generated header; no other non-generated file of its directory changed / one did | label (R114: the section places it), file |
| created and never added to git | new path, index known and not holding it, not named in task or summary | Decisions 70, file |
| ignored file changed | a `KindIgnored` excerpt | Decisions 60, file |
| path rules, file deleted, mode, symlink, submodule, outside git | `rank.go` | Decisions, file |
| outside the stated task (approximate) | below | Decisions 40, task |

- *Error handling* (`gounits/errpath.go`, `ckErrChange`/`ckErrPath`): no count. A
  declaration's tokens are cut into statements; a statement is on the error path when it names
  an error (`err`, `errX`, `xErr`, so also `error`, `errors`), calls `fmt.Errorf`, or assigns a
  call to `_`; so is every statement of a block whose `if`/`for`/`switch` header is one, of the
  `else` after it, and of blocks inside. The base's error-path statements must be among the new
  side's, in order. Closed by it: a branch that returns nil, an inverted comparison, a
  narrowed check, a discarded result, a changed wrap verb, a check dropped while another of
  the same callee is added. A local renamed throughout the declaration is not a change (the
  k-th plain name that vanished is read as the k-th that appeared, when as many did); a
  function's header is not an error path.
- *Burial* (`rank`, the checker's `keyOf`): within a lane, in this order: suspicions on
  unproved code before items whose content a proof covers and whose suspicions are only about
  the file or the task; the strongest suspicion's points; **what that suspicion is about**
  (`Reason.About`: change, then file, then task: the documented severity order of signal
  kinds); existing before new paths; file-group score; title; ledger order. So thirty
  regenerated files (80, file) do not bury a removed error check (80, change), and sixty
  reformatted files whose re-spaced line holds `os.Remove(` are Mechanical.
- *Task linking* (`linkTask`, the checker's `ckUses`): an item is in the task when the text
  names it (path names, declared names, `T.M`, `pkg.T.M`, `pkg.F`), or when it uses a
  declaration of the change set that the text names. A use is Go's spelling: the bare name
  (no `.` before it) in the declaration's own directory, `pkg.Name` elsewhere. A method links
  nothing by its name. One step, not two. Everything else is outside.
- Workspace facts: `review/wsfacts` (DECISIONS there). Known facts of work only this clone
  holds (`Facts.OnlyHere`) are `workspace: ONLY HERE: ...` lines; gaps stay `not known:`.

**No model ranks anything (R36.4).** Every rule above is a token or path rule.

**Lists removed.** `commonMethods` / `ckCommonMethods` and the "one receiver type" rule
(task linking); the per-source count of error-nil comparisons (`errSites`, `ckErrSource`,
`bySource`) and the total count before it; the two-step name index over bare identifiers; the
single-rule exception "test lines changed, format only" (now the class rule above); in
repetition the `around` neighbours (REPETITION.md).

**Earlier builder tests changed for R36** (none of the reviewers' `zz_*` files): tests that
dropped a hint and expected `Check` to fail now ask `checkAll` (error plus `Proof.Order`):
`TestCheckRederivesTheNewRules`, m3bfix_test.go's `wantCheckSays`, `TestCheckSeesToolComments`,
`TestCheckDetectsDamage`, `TestCheckRederivesRepeat`, `TestRepeatQ6EveryNearMissIsDemanded`,
`TestProbeCheck`. `TestCheckTaskNamesAndCommonMethods` became
`TestCheckTaskLinksAndQualifiedNames` (the list is gone).
`TestCheckOrdersByTheStrongestSuspicion` moves the item inside its lane and requires that the
order is not said as a failure. `errSite` (repeat_test.go) no longer names an error: an edit of
error handling is a suspicion and never folds. gounits `TestSignals`: unchanged in meaning.

**Public shape for the review pane (additive).** `Item.Decls`, `Item.Task *TaskLink`
(`Outside`, or `Word` with `Hops` 0, or `Via`+`From` with `Hops` 1), `Options.Task`,
`Options.Summary`, `Options.Facts`, `Session.ReloadWith`, `*WorkspaceRow`, signal constants
(`Signal*`, `gounits.Sig*`, `gounits.Class*`). New with R36: `Reason.About`,
`BannerRow.Order`, `Proof.Order`, `Proof.OrderErr`, `gounits.SigErrHandling`,
`wsfacts.Facts.OnlyHere`, the two `promise:`/`order:` lines of the base row, the
`workspace: ONLY HERE:` line. `gounits.SigErrAdded` is now "error handling added".
**For stream A:** a `BannerRow` with `Problems` empty and `Order` set is not "not proved";
a pane that shows every banner as a failed proof must head it with `claim.OrderUnconfirmed`.

Units, workspace facts without git, the default base: unchanged (`gounits.Split`; no
`os/exec`, `TestNoExec`; `-session-base`).

**Tests.** `r36_test.go` (both promises in the base row; a missed hint is not a failed proof,
and the two banners; a stated proof must hold; a proof covers the whole item and ranks below
unproved code; equal points by what they are about; task links by Go's spelling; builder and
checker agree on error paths; a moved declaration is no class; work only here said as known),
gounits `errpath_test.go`, the reviewers' `zz_review_m3*`, `TestCarelessAgentSignals`,
`TestLargeChangeKeepsTheImportantPartOnTheFirstScreen`, `TestRepositoryHistorySplit`.
`TestMutants`: G01, G08, G09, G13, G23, G30, G31, G37, G38, G43, G48 re-pointed (G36 withdrawn: equivalent) at the new
code, H01 to H22 added for R36 (every demotion rule has one in the builder and, where a test
can damage a document to show it, in the checker).

**Doubts (M3 after R36).**
- **Doubt:** "error handling changed" reads names, not types: an error held in `e` or `res`
  is not on an error path, and a variable named `errand` is. A changed log line inside an
  `if err != nil` block is a suspicion (it is on the path); that is the coarse rule R36 asks
  for, and it makes Decisions larger than before.
- **Doubt:** the renaming rule pairs vanished and appeared names by order of first
  occurrence; two locals renamed and swapped in order read as a change (promotes).
- **Doubt:** "error handling added" is points only. A new check that swallows the error
  (`if err != nil { return nil }` added whole) is read as new code, not as a suspicion.
- **Doubt:** the checker cannot be shown to refuse a wrong `promise:` line or a wrong
  `ONLY HERE` line through a damaged document, because both texts come from `RowLines`; those
  two checker rules have no mutant.
- **Doubt:** builder and checker each find tool comments (a hint only, since the review of
  R36), comment places and declarations their own way;
  where they differ on a mechanical class the proof fails (banner), where they differ on a
  hint the order is "not confirmed". Neither hides an item. None occurs on this repository.
- **Doubt:** task linking under-links by design: a helper the task does not name, used by the
  function it does name, is "outside the stated task" (40 points, about the task, so it ranks
  last among suspicions). A vague task floods Decisions with that one reason.
- **Doubt:** `About` is set by the rule that makes the reason; the checker orders by the
  field as shown and cannot tell a rule that labels itself wrongly.
- **Doubt (closed 2026-12-14, "An added Go file has one head, its creation row first" below):** a new
  file was three items, all "never added to git". Noisy, honest.
- **Doubt:** a generator input in another directory makes a regenerated file "hand-edited";
  since R114 that is only a word on it, in the Generated section.
- **Doubt:** an exported var's value change is not an API change; an exported const's is.
- **Doubt:** uniqueness of a base name (untracked-file excuse) is within the change set.
- **Doubt:** `ui/` was not touched: it compiles and its tests pass, but its pane has no
  rendering of `BannerRow.Order` yet.

## Decisions

1. **One item per ledger unit.** A unit is one atom today (or all atoms of a grouped file change).
2. **Marks are not ledger state.** The ledger's own review state (`SetReview`, `Save`, `Restore`)
   is not read or written. Marks go through `Store`, which the client owns. Departure from note 06
   section 8.1 and from `review/DECISIONS.md` ("Review state"), on the coordinator's instruction.
   Consequence: `dtreview mark` and this document do not see each other's marks.
3. **A mark binds to a `ContentID` plus two digests** (P3): this package's own SHA-256 over the
   scope and every identity fact and byte of the item, including the base byte offset and both
   paths. Nothing is looked up by path.
4. **Scope = base tree id** (plus a snapshot's extra tree). Not the target, so marks carry from
   a working-tree review to the review of the commit made from it.
5. **Annotations are shown but not hashed**: status, labels, note, similarity, coarse flag, tags,
   lane, reasons. Target line numbers are neither shown nor hashed; the base line is both.
6. **`Mark` takes the content id the reader saw**, never an index.
7. **A document whose proof failed records no marks**, shows a banner first, and reports
   progress as not proved. A `docview` snapshot that fails its own check does the same.
8. **Unreadable and unexamined items cannot be marked** and keep `Done` false. No waiver.
9. **A torn change set** can be read and marked, but `Done` is false and a notice is first.
10. **Binary content is shown as far as it can be**: a side of non-line content is shown whole as
    escaped lines when at most about one byte in sixteen is a control or invalid byte (a script
    with a NUL appended), else by size, full SHA-256 and its first 32 bytes.
11. **Order within a lane**: file groups by `10 × best item score + sum of scores`, then title,
    then ledger order inside a file. A file stands in for note 02's Group.

## Assumptions re-checked against the rebuilt ledger (commit 9d51a80)

- Missing, damaged or unreadable objects are `KindUnreadable` atoms: here they are unmarkable
  and in Decisions ("content unknown"). With `Options.VerifyLedger`, `ledger.Verify` returns
  `ErrUnverifiable` and the document is not proved (see doubts).
- `KindName`, `Change.Rule`, `FileChange.Note` are never set: the code that shows them stays
  (they are hashed if present) and costs nothing.
- An autocrlf checkout shows one whole-file `KindEOL` change per file. Each is Mechanical only if
  its added side, which is the whole file, trips no suspicion. Under R14 that is intended; in
  practice most source files hold some needle and stay in Decisions. **Doubt:** on a Windows
  checkout the Decisions lane fills with conversions. The answer is in the ledger (compare after
  conversion, as a labelled view), not in a weaker rule here.
- `review/DECISIONS.md` says `rank.go` imports `os/exec`. It never did: the needle was a string.
  It is now written `"os/" + "exec"` so that a source scan cannot take it for an import.
- `reviewdoc` tests build `changeset.ChangeSet` literals; `ledger.Build` and `CheckPartition`
  still read only exported fields.

## Missing from note 02

Symbol units (B2); groups by def→use, test→subject, template (B8); every tier-1 signal (API
change, control flow, deleted behaviour by AST, fan-in); the verifiers for whitespace-only,
comment-only, import-only, format-only, rename-only, moved-only, generated, lockfile delta,
vendored, repetition members (B3, B7); near-miss detection; novelty against the stated task (B9);
agent self-report and tours (B10); bulk-ack with spot checks (B6); the tail check before "done";
weights calibrated on a corpus.

## Doubts

- **Doubt:** substring rules are crude and, reading the added side alone, fire more than before
  (an `os.Remove(` in a new test's cleanup, `secret` in a comment). Safe by R14, noisy: in the
  demonstration 18 of 85 items are in Decisions.
- **Doubt:** every changed binary is in Decisions. Honest (it cannot be read), but a commit of
  fifty images puts fifty items on top. A proof for "image decodes to the same pixels" does not
  exist; a tag filter (`Collapse` on `TagBinary`) is the tool for now.
- **Doubt:** the checker cannot check the rules. It checks that the lane follows from the
  reasons shown and that a mechanical class is proved; whether a rule should have fired is the
  suite's (`TestEveryRuleFires`, the property test). A rule deleted from the table together with
  its test sample would go unnoticed.
- **Doubt:** the checker has to agree with the builder on formats (hash preimage, encoding, line
  layout). Two descriptions of one format can drift; they drift loudly (the proof fails), which
  is the point, but it is maintenance.
- **Doubt:** an item kept by blob id only can be marked though the reader saw only ids.
- **Doubt:** `Options.VerifyLedger` fails the whole proof when the change set holds an unreadable
  file or is torn, because `ledger.Verify` returns one error for "could not verify" and
  "verified and wrong". Off by default (API request 1).
- **Doubt:** every mark rebuilds and re-proves the whole document, rendering and decoding every
  row. 0.2 s at 20,000 one-line items; a change set of hundreds of megabytes needs incremental
  proof. `docview` renders every row again per snapshot as well.
- **Doubt:** `FileStore` serializes one process; two processes can lose one another's write (last
  rename wins), never corrupt the file. No checksum, no signature (R13: local mode is escalated).
- **Doubt:** `Doc` has exported fields so that tests can damage it; `Complete` reports the proof
  of the document as built. Call `Check` again when in doubt.
- **Doubt:** tab is shown raw except at the end of a line, so a tab and spaces inside a line can
  look alike in a proportional font. Escaping every tab would make Go source unreadable.

## What the view must gain (nothing in `view/` was edited)

Today `view.Item` is `{ID, Kind: TextWindow, Buffer *buffer.Snapshot}` and the editor paints and
edits only `Snapshot().Item(0)` (view DECISIONS D1). `docview.New` gives one read-only text block
per row; `docview.NewFlat` puts every row in one buffer so that today's view can show the
document at all (a stopgap that flattens; nothing but showing should rest on it). Both are
tested headlessly; neither was run in a window.
(2026-11-24: the per-row source, `Locate`, `Position` and `Receipt` were deleted unused; the
pane paints the composite in `ui/reviewcomp` instead. Only `NewFlat`'s text and line map are
left. The list below is history.)

1. **Paint every item**, not item 0: a list of items with per-item heights, scroll anchor
   `(item, offset)`, hit testing to `DocPos{Item, Off}`, selection confined to one item.
2. **Report what was painted**: which items were on screen, with which text, so that a mark's
   proof of display is the view's statement and not the caller's.
3. **Read-only items.**
4. **Line classes and a gutter per item**, supplied by the source, so that added and removed
   lines are backgrounds and gutter marks instead of `+`/`-` characters, and escapes can be
   drawn as distinct glyphs.
5. **Non-text rows**: lane header, placeholder, banner, mark box, with a click target.
6. **Windows on real buffers** (note 06 section 4.3), so that `DocPos.Off` is a byte offset in the
   real file. Until then old and new bytes are copies, and `Locate`/`Position` do the mapping.

Sketch (for the view's owner to shape, not a patch):

```go
type ItemKind uint8 // TextWindow, Block, Header, Gap

type LineClass uint8 // Plain, Added, Removed, Meta, Heading, Notice

type Item struct {
    ID       ItemID
    Kind     ItemKind
    Buffer   *buffer.Snapshot
    Window   Range                      // bytes of Buffer shown; whole lines; zero = all
    ReadOnly bool
    Lines    func(line int) LineStyle   // nil = plain
    Sticky   int                        // leading lines that stay visible while the item scrolls
}

type LineStyle struct {
    Class  LineClass
    Gutter string // e.g. the base line number, or "[x]"
}

// Sources that react to a click or key on an item (mark, expand).
type Activator interface {
    Activate(pos DocPos, action string) bool
}

// What the view painted in its last frame, for proof of display.
type Painted struct {
    Item       ItemID
    From, To   int // bytes of the item's text that were on screen
}
```

## API requests to other packages (nothing was patched)

1. `ledger` / `changeset`: `Verify` that reports "everything readable verified; these paths could
   not be" apart from a real failure.
2. `changeset`: for line-ending conversions of a checkout, a labelled, proved view (see the
   autocrlf doubt), so that a real edit in a converted file is a one-line hunk again.
3. `ledger`: lanes, when they arrive there, as data on the unit with the verifier's proof.
4. `changeset`: a constructor for change sets in tests that do not need git.
5. `view`: the list above.
6. `review/DECISIONS.md`: correct the sentence about `rank.go` importing `os/exec`.

## Depends on the owner

| Behaviour here | Waits on |
|---|---|
| `Progress.Done` is "every item reviewed, proof holds, not torn". Lapsed marks in the lapsed row do not block it. Nothing is gated on it. | ARCHITECTURE question 6: must a review be complete before it counts as done? Should a leftover lapsed mark block "done"? |
| Unexamined trees and unreadable files can never be completed; there is no waiver. | Same question, plus whether a waiver (which cannot bind to content) may be a client-side mark. |
| Mechanical items need a mark each; there is no bulk ack. A placeholder cannot be marked. | Whether bulk-ack of a proved class counts as reviewed (note 02 B5, B6.4), and what proof of display it needs. |
| Tests, docs and binaries are tags; nothing is collapsed by default. | Whether a default filter (for example tests collapsed) is wanted, given that collapsed items cannot be marked. |
| Marks live in a client-side `Store`; plain JSON, no signature; the ledger's state file is ignored. | Note 09 and R13 (local mode is escalated), and what happens to `dtreview mark`. ARCHITECTURE question 5. |
| Scope is the base tree, so marks follow a change from working tree to commit and are lost on rebase. | Whether marks should survive a rebase. |
| A lapsed mark returns to force when the exact content returns. | Whether "reviewed, changed, changed back" counts as reviewed without a second look. |
| The rule table and weights in `rank.go`; every binary and every hidden character in Decisions. | The owner's own sense of "important", after seeing it on real agent changes. |
| The text format (`[x]`, `why:`, `@@ base line`, `\u{200B}`). | The view work above; it is a placeholder for decorations. |

## Tests

`go test -race -count=1 ./review/reviewdoc/...` (about 80 s, of which `TestMutants` is most;
`-short` skips it and the 20,000-item budget).

- Review 1, unmodified: nine `TestReview1_*`.
- R14: `TestRankNeverDemotesWithoutProof`, `TestEveryRuleFires`, `TestOrderWithinALane`,
  `TestMechanicalNeedsProof`, `TestBinaryIsShownAsFarAsItCanBe`.
- Check: `TestCheckDetectsDamage` (33 kinds of damage), `TestHostileLensGivesIncompleteDocument`,
  `TestCheckSharesNoCode`, `TestProbeCheck` (both packages), `TestMutants` (44 mutants).
- Marks: `TestMarks`, `TestMarkBindsToBytesNotPlace`, `TestMarkDisplayedNeedsTheTextThatWasShown`,
  `TestLapsedMarkStaysUntilEverySuccessorIsMarked`, `TestLapsedMarksAreCountedShownAndClearable`,
  `TestFileStore`, `TestStoreFailureMarksNothing`, `TestConcurrentSession`.
- Text: `TestTextIsInjective`, `TestHiddenCharactersAreEscaped`, `TestTextShowsEveryByte`,
  `TestMetaKinds`, `TestContentIDCoversEveryShownFact`.
- Randomized models (`KAAGAZ_SEEDS=N`, default 40): `TestModelCheckHolds`,
  `TestModelMarksOnlyWhatWasSeen`.
- Budgets: `TestResolveBudget`, `TestBuildBudget`, `TestPlaceIndexMatchesEveryPair`, benchmarks.
- `docview`: `TestFlatSource` (`TestSource`, `TestPositionsRoundTrip`, `TestReceipt` went with the per-row source, 2026-11-24).
- Demonstration: `TestRepositoryHistory` loads commits `0e336ce..0630012` of this repository,
  proves the document (with `ledger.Verify`), marks 29 of 85 items into a file store, reopens,
  reloads as `0e336ce..583db1a` (24 of 392 reviewed; 5 lapsed marks, on 5 items), reloads back.

**Weak or untested:** the randomized change sets hold hunks, adds, deletes and binary replaces;
renames, modes, symlinks, submodules and outside-git kinds are hand-built cases and the property
test's synthetic excerpts. Two processes on one `FileStore`. Any real window. The mutants are
single-line; none is a combination.

## Budget tests count, not time (2026-11-20, stream B)

`TestResolveBudget` and `TestBuildBudget` asserted wall-clock limits (2 s,
15 s). Now:

- `placeIndex.near` returns how many items it examined and `resolve` sums it
  into `resolved.examined`; `ckNearFinder` takes an optional `*int` counting
  every span it reads. With 20,000 marks against 20,000 items (400 files and
  one file) each search reads at most 4 items per mark (it reads 2); comparing
  every pair is 400 million. Dropping the running-maximum cut-off reads
  400,020,000 and fails.
- `TestBuildBudget` builds and proves 10,000 and 20,000 items with as many
  lapsed marks, and one `Mark` in a session of each size, and requires
  allocations and allocated bytes to grow at most 2.5x (they grow 2.00-2.03x).
  **Doubt:** a quadratic CPU loop elsewhere in Build that does not allocate is
  not caught; the near searches, the one known quadratic risk, are counted.

## Demotion proofs after the review of R36 (b-fix-fold, 2026-11-20)

A review (`zz_review_fold_*_test.go`) found five changes of meaning hidden with Check passing.
Each was a rule narrower than its class, shared by builder and checker. The manager ruled by
class; this is what is built. Folds (classes 3 to 5) are in `REPETITION.md`, "After the review
of the folds".

(Classes 1 and 2 were narrowed again after a second review: see "Demotion classes narrowed"
below, which replaces what is said here of format only, of line endings outside Go and of the
byte order mark. `commentPlaces`, `ckCommentPlaces`, `eolOnly`, `bomOnly`, `mechanical` and
`ckMechanical` are gone.)

**1. A comment is never demoted; "format only" holds for every comment.**
- *Was:* builder (`gounits.IsToolComment`) and checker (`ckToolRead`) each kept a list of
  comments that tools read, and it was one list. `go test` reads the last comment group of an
  Example function; controller-gen reads `// +kubebuilder:` markers. Neither was on it.
- *Comments only is a label.* An item whose code tokens are proved equal carries the reason
  `comments only, not demoted: a comment may be read by a tool` with its proof, and stays in
  the lane its content gives it (Logic, or Decisions when a hint promotes it). The builder never
  puts it in Mechanical (`classifyWith`); Check fails a document that does (`in lane ... as a
  change of comments, which is not demoted`) and proves the label again like every stated
  proof.
- *Format only* needs, between the base file and the base with the item's hunks alone applied:
  the token streams equal with comments, and every comment in its place: the line breaks
  between it and the token or comment before it, and after it, are of the same kind (none, one,
  a blank line or more; at an end of the file, none or some). Builder:
  `gounits.FormatOnly`/`commentPlaces` (`format.go`); checker: `ckCommentPlaces`. No list is
  asked by either.
- *Why line breaks and not go/ast's groups:* the ruling's words are "every comment group as
  go/ast groups them and its attachment to the following or enclosing declaration". go/ast
  derives both from exactly these line breaks (a group: no blank line and no token between; a
  doc comment: the group ends on the line before; a line comment: it starts on the token's
  line), so equal places give equal groups and attachments
  (`gounits TestCommentPlacesFixWhatGoASTDerives` checks that over more than a thousand
  layouts of one file). The
  rule built is stronger: go/ast attaches nothing to a statement, so a `//nolint` moved from
  the end of a statement to its own line keeps its group and its (no) attachment, and is still
  not format only here. Stronger also keeps the builder inside the checker: both state the same
  rule, neither is looser.
- *The list stays for promotion only.* `SigToolComment` (builder) and its demand by the
  checker (`ckToolComments`, `ckToolRead`) are a coarse hint, as R36 allows. No demotion reads
  them. `Unit` no longer withholds a class beside a changed tool comment: nothing needs it.
- *Under-folds, accepted:* a formatter that adds or removes a blank line beside a comment, or
  moves a trailing comment, is not format only.

**2. Line endings and the byte order mark are proved by the language's tokens.**
- *Was:* `eolOnly` and `ckMechanical` took LF, CR LF and a lone CR for terminators in every
  file. In Go a lone CR ends no `//` comment and is dropped from a raw string: CR to LF made
  commented-out code run, and the item was in Mechanical.
- *A file in a language tokenized here (Go):* the item is proved line endings only (or byte
  order mark only) by its bytes, read as lines, **and** by the format-only proof of the whole
  file with its hunks applied (`tokenProof` in `rank.go` asks `gounits.FormatOnly`; the proof
  text says both; the checker: `ckMechanical`, then `ckGoMechanical`). Without the token proof
  (also: a side that does not parse, or no bytes held) the item is `labelled line endings only
  but not proved`, a suspicion.
- *Any other file:* only CR LF and LF are terminators. The two sides must be equal byte for
  byte once every CR LF is LF; a lone CR that comes or goes is content, and so is a final line
  feed (`eolOnly` without `anyTerminator`; the checker's `unix`).
- `changeset.isEOLOnly` labels a change `KindEOL` only when every line ends in LF or CR LF, so
  a lone CR is an ordinary hunk before any proof is asked (mutant in `review/mutate`).
- There is no whitespace kind in the change set; white space of a Go file is "format only",
  already by tokens.

**Earlier tests changed, each because it held a rule removed here.**
`gounits TestClassNeedsTheWholeFile` (a directive added is labelled comments only, not ""),
`TestCarelessAgentSignals` and `TestLargeChangeKeepsTheImportantPartOnTheFirstScreen` (a
reworded comment is in Logic, not Mechanical), `TestCheckSeesToolComments` (the forged class is
format only; forged comments only has its own message), and for the folds
`TestRepeatFoldIsProved`, `TestRepeatDeclarationFoldsUnderOneBinding`, `TestAttack6Roles`,
`TestRepeatQ2ShownDeterminesTheMember` (a name of a called expression no longer varies),
`TestAttack2SameLinesAnotherPlace` (YAML does not fold), `TestRepeatDeclarationsAgree` (a side
must parse). Mutant H03 went with its rule. `declCases` gained "one name of the context where
the others have two": the checker's one-to-one map (mutant RC32) had been held only by a
fixture whose differing names are now concrete (`mu.Lock()` against `other.Lock()`).

**Mutants.** D01 to D14 (Mechanical), RP70 to RP85 and RC50 to RC65 (folds), and one in
`review/mutate` for the change set's label; G08, G28, H01, M04, RP01, RP03, RP54 follow the
code they cut. None survives (all 274 of `TestMutants` run, 2026-11-20).

- **Open, for the manager:** `TestZZReviewFoldExactTierFoldsUnderAnotherBlockHeader` cannot
  pass under the ruling "no folds outside Go". It first requires that a right `.py` place *is*
  folded (`fixture: a right site is not folded`) and only then that the odd one is not. Its
  attack is closed (the odd place is shown in full, `TestRepeatNothingFoldsOutsideGo`); its
  fixture line contradicts the ruling. The file is the reviewer's and is unchanged. Until it is
  ruled on, that one test fails, and `TestMutants` skips it in its runs so that a test failing
  without a mutant does not count as noticing one.
- **Doubt:** the reviewer's lone-CR tests build a change set whose file has no bytes
  (`metaHunks`), so they pass for want of anything to prove. `TestLineEndingsOfGoAreProvedByTokens`
  has the same cases with the file's bytes, and there the token proof is what refuses.
- **Doubt:** only Go is tokenized. A lone CR in Python or shell is content by the strict rule;
  a CR LF conversion there is still proved by bytes alone, which is right for line-oriented
  languages and not for one with multi-line raw strings where CR counts (none known here).

## Demotion classes narrowed (b-fix-fold2, 2026-11-20)

A second review (`zz_review_fold2_*_test.go`) reopened the demotion classes a third time,
through siblings: a comment's *column* (`//go:generate` and `//line` are read only at the
start of a line), a statement joined onto the line of a `//nolint`, CR LF in a shell script
(`#!/bin/sh\r`), a byte order mark before `#!` or `{`; and folds across packages, file names
and build constraints. The manager stopped patching and narrowed the classes (ruling R36).

**1. Mechanical is two classes, both of Go files.**
- *Format only:* between the base file and the base with the item's hunks alone applied, the
  files have as many lines; a line that differs holds no comment, nor a part of one, and is
  equal once its spaces and tabs are dropped; the token streams are equal, comments included.
  Then every token is on the line it was on and no comment's bytes, line or column changed.
  Builder: `gounits.FormatOnly`, `commentLines`; checker: `ckGoMechanical`, in its own code.
- *Line endings only:* of an item the change set calls a change of line endings, in a Go file:
  the two files are equal once every CR LF is LF, and the token streams are equal, comments
  included. Builder: `gounits.LineEndingsOnly` (asked by `tokenProof`); checker:
  `ckGoMechanical`, line by line, a carriage return at the end of the file being a lone one.
- *Everything else that was Mechanical is a label and is shown in full in the lane its content
  gives it:* a comment that moved or was re-indented, a blank line or a line break put in or
  taken out, spacing on a line with a comment (all: plain content, no label), line endings of
  a file that is not Go (`signalEOL`), a byte order mark of any file (`signalBOM`). The two
  labels say whose word it is ("the change set calls this ..."), state no proof and demote
  nothing; Check refuses any class but the two in the Mechanical lane.
- A Go file's line endings that its tokens do not prove (a lone carriage return came or went)
  stay a suspicion, as before: `labelled line endings only but not proved by the tokens of its
  Go file`.
- *Removed as dead:* `commentPlaces` and `ckCommentPlaces` (the rule "every comment in its
  place"), `mechanical`, `eolOnly`, `bomOnly` (the byte proofs of line endings and of the
  mark), `ckMechanical`, `ckIsGo`, the suspicion `labelled ... but not proved` for files that
  are not Go, and the per-token line numbers first written for the new rule (equal lines but
  for blanks already give them; their mutants survived).
- *Under-folds, accepted:* gofmt output that aligns a trailing comment, re-indents a comment
  line or removes a blank line is shown in full.
- **Doubt:** in `LineEndingsOnly` and in the checker's twin the comparison of tokens follows
  from the byte rule for a file that scans and parses (a CR LF can be inside a token only in a
  comment or a raw string, where Go drops the CR). It is kept because the ruling asks for the
  proof by tokens; the builder's has no mutant, since it is equivalent. The checker's shares
  its loop with format only, where it is needed (mutant F15).
- **Doubt:** a byte order mark at the start of a file is still exempt from the rule "added
  bytes that do not show as text", so a mark that comes is in Logic with its label, not in
  Decisions. Shown in full (`\u{FEFF}`); whether it should be a suspicion was not ruled.

**2. A fold needs the same place of the file** (`REPETITION.md`, decision 5): directory,
package clause, build constraints, and the words go/build reads in the file's name, on both
sides. `repPlaceKey` (builder), `ckRepElsewhere` (checker).

**3. A fold promises the same text, not the same meaning** (`claim.SameText`): the row prints
the header of every declaration each place is in. Values of names defined outside the changed
lines are not part of the promise.
- **Rejected by the ruling, left failing:** `TestZZReviewFold2ValueTheFoldedLineUsesIsAnUnprintedHole`
  (a literal of the context, `limit := 1`, is a hole that is not printed) and
  `TestZZReviewFold2TypeOfTheReceiverIsAnUnprintedHole`. The second was expected to pass "by
  the printed header"; it cannot: it requires that the place with `s *Stub` is *not folded*,
  and the ruling folds it and prints `in: func stop17(s *Stub)` beside the others' `s
  *Server`. `TestRepeatRowPrintsDeclarationHeaders` holds what the ruling asks. Making the
  tokens of a header concrete (but for the declared name) would pass it, at the price of no
  fold across differing signatures; that is a ruling, not taken here.
- **Added, not in the ruling, because the narrowing made it reachable:** an item with a part
  that holds no token on either side (blank lines put in or taken out) never folds. Such
  changes used to be format only; now they are content, so they reached the folds, whose walk
  goes from token to token and does not say where in a declaration a blank line is (one place
  splitting an Example's `// Output:` block folded under places parting two statements).
  `TestRepeatBlankLinesDoNotFold`, mutants RP106 and RC82.
- **Closed by class, on the manager's ruling after the hand-back: a fold is the exemplar's
  changed lines line for line.** The walk compared tokens, not how the changed lines are
  written: one place adding `g()`, `// Output:`, a blank line, `// 1` folded under places
  adding `g()`, `// Output:`, `// 1`, a blank line, and go test reads another expected output
  there. Now the old and new bytes of every part must be the exemplar's once each name or
  literal that may vary is cut out, and on a line that holds a comment (or a part of one)
  nothing is cut out: as many lines, the same blank lines, indentation and spacing, every
  comment line the same byte for byte, the comment at its column. Builder: `repWritten`, a
  digest per item (`repSeq.lines`), compared in `link`; checker: `ckRepLines`, line by line
  from the file, compared in `ckRepInstance` after the tokens. Such a place stays in its group
  and is shown in full; it is not promoted. Under-folds, accepted: places that differ in
  spacing (gofmt makes them alike), and any place whose varying name is on a line with a
  comment. `TestRepeatChangedLinesAreTheExemplarsLineForLine`; mutants RP108 to RP110, RC85,
  RC86. `TestRepeatFoldIsProved` no longer varies the spacing (it holds a place spaced
  otherwise shown in full); Q7's "spacing" now means: one group, not one fold.
- **Doubt:** the declaration *around* the changed lines is still compared by tokens only: it
  is not changed, so nothing of it is hidden, but a member whose unchanged context is laid out
  otherwise folds.
- **Doubt:** the lists of systems (`repGOOS`, `repGOARCH`, `ckRepSystem`) are go/build's of
  today; a system added later is read as an ordinary word, and two files named for it and for
  nothing would fold. The directory and the constraints are compared whatever the name.
- **Doubt:** a group that spans directories folds only the places in its exemplar's directory;
  the others are each shown in full, with no reason saying why.

**Earlier builder tests changed, each because it held a demotion removed here.**
`gounits TestFormatOnlyKeepsEveryCommentInPlace` (now `TestFormatOnlyIsSpacingOnLinesWithoutAComment`:
"blank lines made one", "a comment re-indented" and "line endings" moved to the refused side;
"spaces" lost its trailing comment), `gounits TestCommentPlacesFixWhatGoASTDerives` (deleted
with `commentPlaces`), `TestFormatOnlyNeedsEveryCommentInPlace` (renamed as in gounits, cases
added), `TestFormatOnlyBuilderClaimsWhatCheckProves` (now `TestFormatOnlyBuilderAndCheckAgree`:
layouts differ in blanks too, and the checker alone is asked of each), `TestLineEndingsOfGoAreProvedByTokens`
(the byte order mark is not demoted; the refusals are by the one proof),
`TestLoneCRIsContentOutsideGo` (now `TestLineEndingsAndMarksElsewhereAreLabels`: nothing is
demoted outside Go), `TestMechanicalNeedsProof` (lanes are those of the content; the label
states no proof), `TestCommentsAreNeverDemoted` and `TestCheckSeesToolComments` (Check's
words), `TestR36AProofCoversTheWholeItem` (its reformatted line had a trailing comment),
`TestAttack9ValuesArePrintedWhole` (a member's lines hold its header too),
`TestCheckRederivesRepeat` unchanged (the place is asked after the tokens).

**Mutants.** Deleted with their code: M04, N11, G28, D03 to D10, D13, D14. Follow the code
they cut: N01, R03, D01, D02, D11, D12, RC28, RC29, RP79, RP80, RP82, RP83, RP85, RC59, RC60,
RC62, RC63, RC65. New: F01 to F15 (the two classes, builder then checker), RP86 to RP107 and
RC66 to RC86 (place, headers, blank lines, line for line; RP108 to RP110 with them). `TestMutants` skips, besides the exact-tier test,
the two tests the ruling rejects: a test that fails without a mutant notices none. 317 mutants,
none survives (2026-11-20: the whole run left F03, the builder's comparison of tokens, which
the unit's comparison of its own declarations hid; `TestFormatOnlyProofComparesTokens` asks
the proof directly, and F03 was run again alone).

## M3: repetition (2026-11-20)

The same edit at many places is shown once, with a `RepeatRow` of the other places, and the
place done differently is promoted. What is built, why, what was done about each of the ten
breaks of the attack, and the doubts are in `REPETITION.md`; this entry only places it.

- `Options.Repeat` turns it on (off by default, so every document of before is unchanged).
  `Options.Unfold` and `Options.RepeatWork` go with it.
- Folding is a demotion (R14): `check_repeat.go` proves every fold again by walking the
  exemplar's and the member's tokens, with its own tokens, classes, groups and distances. It
  derives every near-miss reason again; a missing one is said in `Proof.Order`, not as a
  failure (near-misses are hints, ruling R36). It is part of the checker to
  `TestCheckSharesNoCode`.
- New in the model: `Item.Repeat`, `RepeatRow`, `NoticeRow.Repeat`, `Mark.Repeat`,
  `Doc.Folded`, `Doc.MemberText`, `Session.MarkRepeat`, `Line.Member`, three line kinds.
  P1 now reads "every item is in exactly one item row, placeholder or repeat row".
- Work is counted in steps defined on the input and drawn from a `gitobj.Budget` without a
  deadline, so the document does not depend on the clock; an exhausted budget is all or
  nothing and is said in the notice row.
- `layout` keeps its signature (tests call it); `layoutRepeat` is the one with folds.
- **Doubt:** the reviewdoc mutants now number 274 (160 when this was written; with them the
  package's tests no longer fit `go test`'s default 10 minutes on a busy machine: pass
  `-timeout`, or `-short`, which skips them) and `TestMutants` runs the suite once for
  each (about 25 s each, four at a time). `REVIEWDOC_MUTANTS=<regexp>` runs a part.

## For the review pane (stream B, 2026-11-20)

Four things stream A's review pane (`ui/reviewcomp`) computed itself or could not do. All are
additive: no field changed meaning, no ContentID changed, no stored mark lapses.

- **`Part.TargetOff`, `Part.TargetLine`, `Line.TargetOff`.** Where a line hunk's new bytes
  start in the target file (diffcore's `Hunk.TargetOff`, `Target.Start`), and each `LineNew`
  line's offset there (-1 otherwise, like `BaseOff` for `LineOld`). Annotation, not hashed:
  where a hunk lands depends on the file's other hunks, which may be in other items, so a
  mark must not depend on it. `Check` compares both against the change set with its own code
  ("hunk target position", "a wrong target offset for a line"). Replaces the pane's own
  sum of earlier hunks' size changes.
- **`Line.ExactTabs`.** The line is the source line byte for byte once its tab escapes are
  read as tabs: the display encoding writes a tab inside a line `\u{9}` (a tab is
  `display.Unsafe`) and one in the trailing run `\t`, and nothing else in the line is
  escaped; it ends in a plain `\n`. `Exact` implies it. A view may show such a line as the
  file's own bytes; where `Exact` is false it should say so (tabs drawn as space, trailing
  ones invisible). `Check` decides it again with `ckTabExact`. (The package comment of
  `escape.go` says "tab and space are shown"; mid-line tabs are in fact escaped, by
  `display.UnsafeAfter`. The comment is left as is; this entry is the correction.)
- **`Item.BaseFile()`.** The whole base version of the item's file (from the ledger's
  `FileChange.Old`), so a comment on removed lines can be anchored in it (comments
  `AddBase`). False for an added file, a non-regular one, or bytes not held.
- **`Doc.BaseLabel()`** names the base in review/claim's words (new `claim.BaseName`, which
  `claim.Short` now uses for its base, wording unchanged): the label of a comment on removed
  lines, so pane, prompt and CLI name a base alike. Not escaped; callers escape it.
- Agreed with stream A's integrator: the draft as sent, with the tab correction, the
  `List`/`ListBase` split in comments, and the label from this package (its one change).
- Tests: `pane_test.go` (target offsets land in the target over random trees; Check notices
  a moved target offset; a table of tab cases and a random check of the flag's meaning;
  `BaseFile`).
- **Doubt:** `TestRepositoryHistorySplit` and `TestRepositoryHistoryRepeat` fail on this
  branch before these changes too (they read the repository's own newest history; Repeat
  reports near-misses in `view/ime.go`). Split:
  (583db1a..7fa573d: copied corpus files under `agentport/testdata/corpus/` lack the
  "new exported symbol" reason). Not touched here.

## Fix round after the review-pane review (stream B, 2026-11-20)

Two classes the reviewer's `zz_review_pane_receipt_test.go` found in the entry above.

- **The raw form only where nothing is invisible.** `Line.ExactTabs` no longer holds for a
  line that ends in a tab: a view of the bytes draws a trailing tab as nothing, exactly as a
  trailing space, which was already refused. Tabs inside a line still qualify (they show as
  space between text). `ckTabExact` was changed to match; the writer's `TestExactTabs` table
  now says false for "trailing tab", "indent and trailing tab", "only tabs".
- **Check derives the target position.** `ckDiffers` compared `Part.TargetOff/TargetLine`
  with the change set's own fields: a copy, so a change set naming a wrong target was proved
  and the pane painted bytes where they are not. Check now (1) derives each line hunk's target
  offset and line from the base side (`ckTargetOf`: base offset and line plus what the file's
  earlier hunks, in `Changes` order, added or took away; hunks out of base order fail), and
  (2) where the files' bytes are held, finds the part's old bytes in the base file and new
  bytes in the target file at those offsets, each at the start of that line (`ckAt`, its own
  line counter for `\n`, `\r\n`, lone `\r`). The comparison with the change set stays.
  `bigLedger` (r14_test.go) now gives consistent target offsets.
- Mutants PN1-PN5 (each new Check rule); `TestCheckHoldsHunkPositionsToTheFiles`
  breaks each rule on its own (no bytes held; base bytes shifted; target bytes shifted).
- **Doubt:** `ckTabExact`'s trailing-tab guard is unreachable from documents this package
  builds (the encoder writes a trailing tab `\t`, which never compares equal); kept as a
  defence, with no mutant since it is equivalent.

## Kept out of -short (2026-11-20, stream B, R30)

- `TestRepositoryHistorySplit`, `TestRepositoryHistoryRepeat`: load this
  repository's whole history.
- `TestBuildBudget`, `TestRepeatBudget`: build and prove documents of 20,000
  items. `TestMutants`: builds and runs mutants of the package.

## Hint review of R36 (2026-11-20, stream B)

- The workspace row says NOT PUSHED with no upstream only for a counted, non-zero number of
  commits since the base that no remote-tracking ref holds (wsfacts); with no count it says
  the number is not known and does not say NOT PUSHED; with zero it says none is missing from
  the remote-tracking refs. "its commits exist only here" is gone: not provable.
- The checker's Go rules follow the builder's class rules in its own code: `ckErrName` (error
  names), error paths compared modulo a renaming in both directions, and assertions counted
  only on names declared `*testing.T|B|F` or `testing.TB` within the spans (token rule; the
  builder's is scoped by AST, so a name reused for another type in one declaration could make
  them differ, which is an order difference, never a proof failure).
- `dtreview status` prints a failed proof under `claim.NotProved` and the checker's order
  differences under `claim.OrderUnconfirmed`; nothing there is headed "signals".

## Bulk marks (rev-fl2-marks, R55(4))

- Superseding (`Session.record`) needs every item near the lapsed mark reviewed.
- `Session.MarkAll` is the bulk mark: one store write (`BatchStore.PutAll`, implemented by both
  stores; another Store gets `Put` per mark), one supersede pass, one rebuild. Single marks go
  through the same `record`.
- `MarkAll`'s counts are of the marks the store took (`record` returns how many, from the
  first; a `BatchStore` takes all or none), and an item named twice in one bulk list is marked
  and counted once, by its first entry (rev2-fl2-marks).

## Whitespace-only changes are ordinary rows (tf-review-ws, 2026-11-24)

- `Line.Trail`: a line that is not Exact only because its trailing spaces and tabs are escaped
  (`\t`, `\x20`) and that ends in a plain `\n`. The text keeps the escapes (dt's plain text shows
  them); a drawer that draws blanks visibly may show the line as the file's bytes.
- `Part.ShownBlanks` is the one rule for which blanks a drawer marks: every changed line's
  trailing run, and in a `BlankOnly` part (same bytes once spaces, tabs and line feeds are taken
  out; a CR is not a blank) each blank run between two other bytes that differs between the
  sides. Spaces between words of a real change are never marked.
- Reason `whitespace only` (points 0, lowers nothing) when every excerpt is a hunk of
  `BlankOnly` parts with no mode change. Plain words: "whitespace changed" (R77 words never say "only").
- `PartPlace` is a part's place in plain words ("line N", "whole file") for a view that keeps
  the `@@ base line N (byte N)` head behind More (R77). The document text keeps the head.

Round 2 (rev-tf-review-ws, same day):
- A line's ending is never a blank: `"\r\n"`/`"\n"` and the missing final newline are taken off
  before every blank test (`splitLines`). `Line.Trail` now also covers a line whose only other
  mark is its ending (`\r\n`, `\ (no newline)`; never a lone `\r`). `Part.EndsKept`: no ending
  changes in the part; a drawer shows such a part live, otherwise as a copy.
- `ShownBlanks(old, new)` takes the text shown (the pane passes the buffer's), so marks follow the
  text, not the path. Beside a real change, lines are paired by content without blanks (longest
  common subsequence, capped at 2^18 line pairs) and each pair's differing blank runs are marked.
- `CopyLine`/`CopyPlace`: a pane's copy draws blanks as bytes (marked) and endings as `␍␊`/`␍`,
  a missing final newline in the part's place words; never the text's escapes.

## Dead code removed (2026-11-24, stream dead-a)

`docview` is now only the flat text and its line map, which `dt review text` (ui `ReviewText`),
the probes and `ReviewItems` read. Deleted because nothing outside tests reached them: the
`view.DisplaySource` side (`Source.Snapshot`, `Snapshot.Item`, item IDs, one `text/buffer`
snapshot of the whole text per document, the buffer cache), the per-row source (`docview.New`,
`rowKey`), `Snapshot.Locate`, `Snapshot.Position`, `Snapshot.Receipt`, `Location`.
Also deleted, reached only by the docview receipt above and by tests: `Session.MarkDisplayed`,
`Receipt`, `Displayed` (the pane marks through `Mark` and `MarkAll`). The
entries above that name them are history. Tests: `TestMarkDisplayedNeedsTheTextThatWasShown` is
now `TestMarkNeedsAnItemShown` (unknown and collapsed items, through `Mark`);
`TestZZReviewHide3GitUnitIsMarkedByItsDigest` and `TestContentNotHeldIsNamedAndNeverMarked` try
`Mark`.
`SourceOffset` and `hexColumn` (a display column to its source byte) went too: only docview's
`Locate`/`Position` called them. The column checks that exercised them, in
`TestBinaryIsShownAsHexAndMarkable` and `TestTextIsInjective`, went with them; the read-back
of every byte stays.

## `Part.EndsKept` (nb-review, 2026-11-24, review rows 19 and 33)

- `EndsKept` looks for a lone "\r" in each side alone: old ending "\r" and new starting "\n" are
  not a "\r\n". No UI route reached it: a line with a lone "\r" is never Exact or Trail, so the
  pane shows such a part as a copy anyway, and BlankOnly's content test fails first.

## The ignored line (R104, 2026-11-26, ignored-one-line)

IgnoredRow replaces ExcludedRow: the document's last row when the change set named ignored paths,
one line through claim.IgnoredNotShown ("7 ignored paths are not shown as of 14:05 (ignored
folders not counted): build/ (folder), out/ (2 and 1 folder), 3 other files"), at most four groups
and "and N more". Groups are the topmost ignored folder (IgnoredGroups); folders whose size is
unknown sort first, then by count. It is in the default view, not behind More (R25: the count is
how a careless agent's ignored files stay visible; R77's reading put ExcludedRow behind More, but
that row was unchanged entries, this one is everything git does not report). One exception, for
R77's "with nothing to review, one line": a document with no item keeps the line behind More
(IgnoredRow.Alone; TestRev12bNoChangesIsOneLineWithIgnoredFiles guards it); review text always has
it. Opened (More, the
pane's ShownLines), it lists every group, at most 200; nothing is read and no item is built for
it. LineIgnored keeps LineExcluded's value. Marks recorded on an ignored item, or on a path now
named ignored, are dropped from Doc.Marks (kept in Doc.Stored): they lapse quietly, no LapsedRow
entry and not counted. The filter sits in assembleClean, so Stage 0's rebuilt and local documents
hold none either; withLapsedRow keeps the lapsed row just before the ignored line in both (local.go
assumed the lapsed row was last). No coverage change is needed: ignored paths were never items, so R81's
"every changed hunk in exactly one item" has nothing of theirs to miss.

## Binary rule and invalid-byte text (front, 2026-12-05)

- Binary is git's rule (NUL in the first 8000 raw bytes of either side); invalid UTF-8 without an
  early NUL is text, diffed by line, escaped, and triggers R14 (`firstHidden` names the invalid byte,
  e.g. `\xe9`, rather than `U+FFFD`). Accepted: large invalid-byte files make `kgz review text` large.

## Call-order layout (t3/review-call-order, 2026-12-09)

- ByCalls is a Lens with Options.LensReadsNoMarks: the order never reads State, Mark or Lapsed, so a
  tick keeps the one-item path (frame.local). A file's items stay together (files by their first
  item's place in CallOrder): interleaving would give one file two heads under one key, which
  confuses the file tick and fold. The alt-F6 walk is built from Doc.Ranked (the rank, recomputed),
  never from Items: CallOrder breaks ties by its input's order, so the layout would change the walk.
  Session.Relayout lays the current document out in a lens from its own items and marks (rebuilt:
  nothing derived, no store read, so it cannot fail; a mark made meanwhile is in it) and keeps the
  lens for later builds: a layout switch loads nothing (ui/layout.go; Host lead 2026-12-09).

## An added Go file has one head, its creation row first (front, 2026-12-14, t3/new-file-one-head)

- From the owner's-seat walk: one added Go file stood in two places (its types pulled to the
  section's front under a second head) with a "package" row, an "import" row and a textless
  "whole file · changed" row. Ruled by the front, the second form:
  - the creation (the `KindAdd` change) keeps its own textless row, headed "file added" by the
    pane (note "new file, N lines"), and in the call-order layout it is the FIRST row under its
    file's head (`byFiles`): a person reads "this file is new" before its functions. The file's
    own place among the files is unchanged;
    One rule says which row that is, for the words and the order both (`Item.AddedGo`): an added
    regular file named `.go`. A copy, a link or a submodule named `x.go`, and an added file of
    another kind keep "whole file" and their place (Neon r1, two SMALL);
  - an added file's package clause and imports are ONE ordinary row (gounits gives a piece that
    holds an import the `package` key too);
  - an added file's type-only items are not pulled to the front of their section
    (`typesFirstIn`: `it.OldPath == ""`), so the file has one head with its rows together. This
    amends types-first for added files only; a changed file's types lead as before.
- Zero lines in the marks path is the condition of this form (the front). The first form
  (t3/new-file-one-row, PARKED the same day after two rounds, each with a BIG) joined the creation
  INTO the package row. That made a third kind of place, a creation with lines, and the marks
  machinery (`Place.near`, `placeIndex`, `markBucket`, each split by "has lines") is built on two:
  stored ticks were stranded as lapsed marks no tick could clear, first one way, then the other.
  Here every row is a kind of place that existed before: the creation a meta place, the joined
  package row a hunk place.
- Accepted: a tick stored before on an added file's old package row or import row lapses once
  (the joined row's content is both), shown as lapsed on rows of that file and cleared by ticking
  them; the totals drop by one for an added file that has imports (kgz's counts with them).
- Not changed: an added file that is not Go (its "whole file" row and line rows as before); a file
  gounits does not split; under By rank a file's rows are not kept together, added or not.
