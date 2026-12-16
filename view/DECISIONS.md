# view: decisions and doubts

Milestone M1: the prototype's text view (`proto/textview`), moved into the main module and put on
the real engine. Written 2026-11-19. Notes 05 (rendering) and 08 (keymaps) are the designs; this
file records where the code chose, departed or is unsure. Doubts are marked **Doubt**.


## CharInView: where a character is painted, read-only (hover paint B2, round 2, 2026-12-14)

`Editor.CharInView(off)` is the x and the row top, in the view's coordinates, of the character at
`off` as the layout paints it now: `caretRX` with the wrap affinity fixed down, so a soft wrap just
before `off` gives the start of the row below, whatever the caret's affinity (`isUp`). `RowInView`
and `CaretGeom` keep the caret's meaning for their callers (reveal, jumps, the IME, tests).
`XInView(off)` is CharInView's x (round 1 had it follow the caret's affinity). They move nothing
and ask no frame. The hover's box is placed with CharInView.

## A save with nothing of the person's never writes over an agent (R39 amended, 2026-12-10)

The front's rulings: the person wins a race only with something of theirs. A save whose text is
the file's as last seen (not Modified, or typed back to it: `oursLocked`) never writes over a
change on disk not brought in (it is brought in instead), and never writes back over an agent's
delete or non-text write (the question's strip stops offering cmd-S there; an edit, then cmd-S,
answers), nor over the reopen clash's file (Overwrite is not offered, the question drops its
Overwrite words; reload takes the file), nor after a failed answer to one of these whose
question's words are gone ("Changed on disk · not saved (no changes)"). One predicate,
`writesBackLocked`, is the save's, the strips' and the offers'. Retired by this ruling and skipped by name: `TestZZRevSaveAFailedSaveOfADeletedFileIsSaid`
(it needs a clean tab's cmd-S under "deleted" to start; a failed answer on a dirty tab is still
said, the path it guarded).

## Known limit: a ghost note lost by write order (ghost-order review, 2026-12-07)

A save the person discarded (Overwrite, then Discard) can still land. If its write lands and its
store call returns before the discard reload merges (the usual order on Linux; on macOS
F_FULLFSYNC makes the write land later), the reload's own look finds the ghost and asks, and
`ghostAsked` drops the record because the call has answered. A tab opened on the file afterwards
shows no ghost note. The same happens when the write lands before the reload reads. No text is
lost: the file holds the Overwrite's text and the discarded tab says so. Row 11 of simplify-2
removes the harmful form; a reload or supersede followed by a second opening remains. The front's
ruling: the test lands skipped by name and waits for the owner;
`TestGhostNoteAfterDiscardedOverwriteLandsInEitherOrder` (its macOS subtest passes).

## Written limit: Undiscard inside a discard reload's apply (save-entry-race review 2, 2026-12-06)

The discard's reload checks "the discard stands" (`d.discard != nil`) under d.mu, then replaces the
buffer with `Buf.Apply` outside it. An Undiscard (the close prompt's Cancel, a tab shown again)
landing during that Apply is not seen: the file's text replaces the person's and the tab is clean.
A ms window; one undo restores. Closing it needs either d.mu held across a whole-text Apply (buffer
subscribers run synchronously inside it) or a discard generation (new stored state; a nil check
cannot tell a taken-back discard from a new one). The front's fallback: written, not fixed;
`TestZZDtcUndiscardDuringDiscardReload` is skipped by name.

## Rule W alone: base, checked at the write (save-rulew, 2026-12-03)

The save-looks fallback (the rebuild is parked on wip/save-looks-rebuild). **The promise:** a save
writes bytes to a path only if, at the moment of writing, that path is still the file the document
last read its text from or wrote. One field is added, `Document.base` (`wbase`: an entry and ok);
nothing is deleted.
- **Set** only by an open, a reload's commit, a landed save (its own answer, or a look that finds a
  save of unknown outcome landed) and the person's answer, and otherwise only by a read through the
  held folder that is the whole buffer, unmodified (`baseFromReadLocked`: a look finding the content
  seen or the buffer's own bytes, a merge that leaves the buffer the file's text). That is R109's
  silent follow of a clean tab, a branch switch and back included (independent reviews).
  Only a read that found a FILE gives a base. A new file's tab, even in an existing folder, has none
  and creates exclusively, so a file that appears at its name asks (independent review). The answer
  (`answerAway`) and the ghost-equal case (the file holds the buffer's bytes) only name the file the
  save writes (`saveRec.moved`). Base moves to it when that write lands, and the answer writes only
  while its question is the one standing (`enterStore`). An answer retired or overtaken moves
  nothing (review round 1, BIG 1). Looks keep moving `at` and `entry` (reads go through them), and a
  merge takes text in, but neither moves base, so neither decides where bytes go.
- **Checked** twice. `enterStore` refuses, under d.mu, unless base is still the one the save
  started under (`saveRec.from`) and the entry it writes is base's (or the answer's or the ghost's). `Local.Replace` refuses, under lockTarget,
  unless the folder it writes through is base's entry (`ErrOtherFile`). Both raise the away question
  (armed) and write nothing. `placeForSave` asks before writing when the folder held is not base's
  (a look followed the path).
- **No base** (a folder missing at open or at a reload, a store that gives no entry and found no
  file): only `Expect.Exclusive`, the kernel's exclusive rename (`Local.exclusive`). Anything at the
  name, a link included and never followed, refuses. A volume without the call refuses, never a look
  and a rename. A store without `filestore.ExclusiveCreator` asks. The landed create sets base. A
  read of a file a store gives no entry for (a host's, remote) is a base unchecked by entry, as
  before, whether or not the store creates exclusively. A landed create with no entry from its store
  sets such a base too.
- **The last name is never followed** by an exclusive create: `resolveHow(follow=false)`, plain or
  confined under Root, returns the link itself, so a link to a missing folder, a loop, or one out of
  Root is something at the name (ErrOtherFile). Links in the folders on the way are followed, as
  every save does. A folder in the chain swapped for a link between the save's mkdir and the create
  is followed too: the create lands in the folder the path names at that moment, never through a
  link at the name.
- **An exclusive create makes its missing folders** (`makeFolders`, Local without Root): from the
  nearest folder that opens, each missing one by mkdirat and opened by openat with O_NOFOLLOW, so a
  folder the save made and that turns into a link before the create refuses (ErrOtherFile). That
  is only for a tab that holds no folder. One that holds a folder creates through it (R108: never
  in a folder the path reaches through a link put in since), unless it was reached through a link
  at the name (`Document.linked`); if the path no longer names it, the save asks. So a reload of a
  removed folder writes on the second cmd-S, as editor does. Where no folder can be made (Root, a
  test's sys), the missing folder is the armed away question too.
- **The cut (the front's ruling 2026-12-03; the answer-identity design is parked on
  wip/save-rulew-answer-id):** every answer to the away question is a create only if nothing is at
  the path (`answerAway`: Expect.Exclusive by the path, folders made, a link at the name never
  followed; a store that cannot create exclusively writes only if its read finds nothing). Anything
  at the path asks again and is never written over: no answer writes over a file that exists (an
  exception for a file a reopen read was built and dropped in the final round, the front
  2026-12-04). `awayOver` and `errAway.over` are deleted (they decided nothing). Every away
  question ends "Save again: create P if nothing is there. Reload: take what is there, drop your
  edits. Save As: keep your edits in another file". It repeats while something is at the
  path: a tab with unsaved text whose folder was replaced (removed and made again) holding a file of
  its name, a new tab when a file or link appears at its name before its first save, and a path
  that now leads through a link. Reload takes the file there (and loses the unsaved text), or save
  the text elsewhere. A tab that read its file is not affected by an ordinary outside edit or a
  rename of the file (same folder): R39 as before. The first of these (a branch switch and back)
  repeats only when the file that came back clashes with the unsaved edits: see the reopen.
- **The reopen (the front's limits, 2026-12-03):** a look that finds the held folder REMOVED
  (`Where` = Removed: unlinked or unreachable, never merely moved or renamed) reopens the folder by
  path with no link anywhere (`filestore.NoLinks`, `Local.resolveNoLinks`: every component opened
  with O_NOFOLLOW; a link or `..` refuses) and holds it (`reopenRemoved`). It is the only look that
  reopens, and only on a store that promises it (`filestore.NoLinkReader`). No file there yet: no
  reopen (a checkout that made the folder and has not written the file would otherwise drop base
  for a file about to appear, and loop): the folder-removed question stands, and its answer creates
  only if nothing is there. A reopen ends a folder-removed question a look raised (never one a
  save armed: no look reopens under that). A file there is merged as any outside edit (R39). Base
  moves to it only inside the d.mu section where that merge commits its text with NO clash (every
  line of theirs is in the buffer or equal to base: `merge3.Kept` of the merged text empty), or
  where a look finds the file holding exactly the text the tab read (`reopenCommitLocked`; never a
  stale look's read of the old folder: its entry must be the one held). **A reopen merge that
  clashes commits nothing** (no text, no seen, no base; the front's final ruling, 2026-12-04):
  the tab keeps its text. Because `d.mu` cannot be held across `Buf.Apply` (subscribers take `d.mu`;
  R101), each merge attempt judges clash on the same snapshot `cur` it commits against, committing
  only while the buffer is still at `cur.Rev()` (`HeadOnly` for edits, or under `d.mu` for empty
  edits and for `askReopenClashLocked`), and re-judging on any edit in between; `overQ.rev`
  records the revision at which a clash was asked (cleared with `overQ` whenever the question ends)
  so `canMerge` re-tries once the person edits (never stuck asking after an edit removes the clash,
  while preserving an armed Overwrite if the clash stands). A merge aborted by typing or
  refused moves nothing either. A link anywhere in the path, or a folder renamed, means no
  reopen: asked, as before.
- **Clash Overwrite (option B, front ruling 2026-12-04; amends the 12-03 cut of R109 for this
  one question):** **The promise:** *"Overwrite replaces only the bytes that were at the path
  when you were asked; anything else there asks again."* When a reopen merge clashes after a
  successful read of the file at the path, the question record (`Document.awayFile`, `overQ`,
  cleared with the question; no other new state) records that file's directory entry (`Entry`)
  and content hash (`Hash`). Pressing cmd-S arms the clash question with the exact label
  `"Overwrite"` beside `"Reload"` and `"Save As"` (never `"Save again"`), in the question text,
  editor notes, and key strip. Answering Overwrite writes through `Replace` with
  `Expect{Entry, Hash}` under the store's lock (nothing new in `filestore`; no R39 retry loop).
  A merge that was aborted or a path nothing read records no `overQ` and offers no Overwrite
  (`clashText`, Reload / Save As only). Different bytes (swapped or rewritten in place), a
  deleted file (no create), a moved/removed folder, or a link on the way or at the name writes
  nothing and asks again. **Accepted same-bytes swap:** another inode with the exact same bytes
  renamed into place in the same folder matches `Expect{Entry, Hash}` and is overwritten. On
  `Local`, `Local.Replace` copies mode, group, xattrs and flags from the file at write time and
  refuses hard links or another owner (`ErrNeedsOverwrite`), so nothing is lost on `Local`;
  host stores do what the host does.
- **A link is never a base by a look:** `filestore.Identity.Linked` says a read followed a link at
  the last name. A look or merge read through one (or through a folder held by one) never moves
  base, and an empty file never gives a tab with no base its first one (another program's create
  before its write). An open or a reload of a link still reads through it, as before.
- **A look owed:** a look that gives way to a flight (busy, marked under the same lock) is run when
  that flight ends (`lookOwed`, `end`), again while more gave way, and once more after the flight
  slot is free if one gave way after that, so a detached save that lands under a discard's reload is
  seen at once.
- **A host's answer** writes by the path only if its read finds nothing there (Expect.Absent), and
  nothing is made on the local disk.
- **Ghosts of a create with no base** are in the book by name. `ghostOf` and `ghostForgive` look
  under the read entry's key and the name's, so a discarded create that lands later is asked about,
  never merged (review round 1, BIG 2).
- **A look that finds the path Same** ends the away question only while the folder held is base's.
  A look that followed the path to another file leaves the question and its armed answer standing,
  and the content-back case does not idle a shown away question.
- **Arm**: a fresh cmd-S answers the away question only while it is shown; an arm left after a look
  ended the question is dropped. The away refusal clears `ext.pending`.
- **Stale looks (rule S, 2026-12-04):** `Document.lookSeq` under `d.mu` is bumped by every commit,
  question raised or ended, flight start and end (including panic and detach), look panic, and
  `Close`. A look records `lookSeq` at entry and commits its finding (`setAtSeq`, `placeForLook`,
  `lookLanded`) only while it is unchanged. A look refused because `lookSeq` moved sets `lookOwed`
  (unless closed) so a running flight's `end` / `flightPanicked` drains it, or `look` retries (up
  to 8 attempts, leaving `lookOwed` set at the cap for the next flight end or look). A look that
  panics bumps `lookSeq` (if not closed), writes no state or question, and releases any folder it
  bound.
- **Known, left with the rebuild parked:** panic status on a look (rule P, `TestZZSLFFollowReadPanicLeavesAFolderHeldAfterClose`) and the flight-end look gap (`TestGapLookDuringFlightEndIsNotSeenUntilNextLook`). None writes a wrong file.

## An item head: its place in the code face, on a band halfway to a file head's (heading-face, 2026-12-02)

- An item head's place (`CellPlace` in a `HeadItem`) names code, so it is set in `Theme.Code`
  (the host's code face and size, zoom included); its counts and tags keep the interface face.
  A file head's place ("lines 1-2") keeps the interface face.
- An item head's row is painted `Over(WithAlpha(Over(Tints.Heading, Canvas), 0.5), Canvas)`
  (`ItemBg`, `itemHeadSurface` in liststyle.go; the owner's pick from PNGs): the file head's
  surface as painted (a translucent host tint over the canvas first), halfway over the canvas.
  No role of its own: a host gets it from `Canvas` and `Tints.Heading` (which, unset, is `Text`
  at 9% over `Canvas`, so the band is `Text` at about 4.5%). `Panel` does not enter it. The rig
  names it `item`.
- Band and code-face baseline are a head's that names code (`namesCode`: a `HeadItem` with a
  place: a review item, a ghost). A tour's stop row is a `HeadItem` of sentences: canvas, and
  the words face's baseline (below).
- An agent's words in a tour (`CellWords`: its paragraphs and stops' sentences) are set in
  `ListStyle.WordsFont`, the interface family at the code's size (13 by default; it follows the
  code size, so a person's zoom reaches it), not `NoteFont` (the interface face, small, 12). The
  owner (2026-12-12): tour text was too small to read. One field picks it (`cellFont`, and
  `rowFont` for the baseline of a row holding one); wrap, row count, hits and paint all measure
  through `cellFont`, so they agree. Every other row (review reasons, results, a review order's
  notes, which are `CellText`) is unchanged; `TestTourWordsOtherRowsUnchanged` holds that. Row
  heights are not changed: `NoticeRow`/`ItemHead` scale with the code size and hold the face.
- A head row's words sit on one baseline, that of the row's face (`ListStyle.rowFont`), not
  each centred by its own face.
- The gap above an item head is `ListStyle.ItemGap`, two thirds of `Space.Gap` in whole px;
  `Space.Gap` itself (also the gap between cells) is unchanged.

## Accepted gap: a disk change told during a flight's end is seen at the next look (2026-11-28)

`look(onEvent)` (a watcher's notification, `CheckDisk`, a timer) returns at once while a save,
reload or merge is in flight; the flight's own look comes after its work. A file deleted or
changed after that look has read it, but before the flight ends, is not looked at again until the
next change on disk or the next look (focus, open): the watcher reports each change once and the
editor does not poll. Found by testrig `r39-editor-disk.txt:30` (4 lands, 1 in 85 suite runs).
An owed look carried across the flight's end (8f1d05a93) was tried and reverted: an independent
review found 5 BIGs in it (a panic in it hung WaitSave, a flight panic lost it,
it disarmed the R109 away state, WaitSave returned while it read, a stale read erased a concurrent
deletion). Rule: state in flight is someone else's moment, so the fallback stands. The host is
told (`notes/to-host-2026-11-27.md`); `TestGapLookDuringFlightEndIsNotSeenUntilNextLook` states
the case, skipped. The scenario waits for the flight to end before its rm.

## The syntax service forgets a buffer with its last holder (perf deep dive #9, 2026-11-27)

`syntax.Service.Forget` had no caller: every .go buffer ever painted (rope, log, markers) and its
spans stayed in `Service.bufs` for the workspace's life, about 97 KB live per open/close of a
16 KiB file (`ui TestZZSyntaxForgetThousandTabCycles`; 200 bytes after, the workspace's bounded
lists). Two parts:
- **Forget where the document goes.** `ui.Workspace.release`, past every "still held" check
  (another view, a results or review excerpt, the comment box, unsaved text), is the one place a
  file's document is closed; it calls `Forget` there, and `Workspace.Close` for each tab. A view
  closed while the other side shows the file (`closeOneView`) and a tab closed while an excerpt
  holds the file do not reach it, so their tokens stay the same object. Only documents read with
  `OpenDocument` have a path, so only the workspace's tabs reach the service at all (copies,
  review base text, boxes are pathless).
- **Held weakly.** `bufs` is keyed by `weak.Pointer[buffer.Buffer]` with a `runtime.AddCleanup`
  per state (stopped by `Forget`), so the service is never what keeps a buffer alive: a holder
  that forgets to call `Forget`, or a stale `Tokens` of a buffer already forgotten (a closed
  editor painting once more), is dropped when the buffer is freed. The cleanup's function and
  argument are GC roots while the buffer lives, so they reach nothing: a plain function
  (`freed`) and weak pointers to the Service and the buffer (`freedKey`). The first version
  passed the method value `s.freed`: that held the Service, whose wake and panic callbacks
  reach the Workspace, its tabs, their documents and so the buffer itself, which was then never
  freed, and one Tokens without a Forget pinned the whole Workspace (review of 823ffda9,
  `zz_rev_forget_root_test.go`). Kept rather than dropped: Forget at release covers the paths
  known today; the backstop covers a paint after Forget and an owner dropped without Forget,
  for a few lines. The UI tests check `Has` with
  the buffer still referenced, so they fail on a missing `Forget` and do not pass by the
  collector.
- Forget cancels a running scan (a context cancel under `s.mu`, no call out: R101); the scan's
  end finds a different state (or none) under its key and puts nothing back. A Tokens after
  Forget starts from nothing: a document opened again is a new buffer anyway.
- **Doubt.** The weak key works only while a Source's Tokens do not point back at the Buffer
  (a Snapshot is fine: it does not reference its Buffer). goscan's do not; a future source that
  keeps the Buffer would make its state immortal again, and only the explicit Forget would
  free it.

## Blocks keep their heights (R103 Stage 0 part 3, 2026-11-26)

A snapshot may be `Blocked`: runs of items with a key (ascending) and an identity. The height
index is two levels: each block's items (a Fenwick tree each) and the blocks' totals. A block with
the same key and identity as one of the snapshot before keeps its heights (same width and line
height); others are measured as a new snapshot's items were, one slice of 512 items a frame in
all (2026-11-26: 1 024 before, and a rebuild's new blocks took a second slice in the same frame).
Scrollbar ticks are kept per block (`itemLane.src` is the block's identity, `List.blockID`), so a
review patch of one file asks again only that file's items. A snapshot that is not Blocked is one
block: as before. Test: `zz_blocked_heights_test.go` (against a list made afresh).

## A list's frame does not read every item of a big snapshot (R102 follow-up, 2026-11-26)

`embed TestR102FrameWorkFlat` counts the work of each Frame and Event (`internal/work`: rows
built or painted, items read, lines laid out, the build's ticks) at 125, 500 and 2000 changed
files and fails if it grows; before this, the frame that took a new snapshot read every item
twice (items 3833 at 125 files, 46430 at 2000).
- **Indexed.** A snapshot that knows its items' places by ID (reviewcomp's, made in the
  build's slices) is asked (`List.at`); the list makes no index of its own for it. A neighbour
  of an anchor that left is found outwards from its place in the old snapshot. Other sources
  keep the list's own index, as before.
- **Heights in slices.** A new snapshot (width, line height) of over `heightSlice` (512 since R103 Stage 0 part 3)
  items is measured 512 a frame beyond those on the screen; the rest count at the last index's
  mean meanwhile and the lane asks for the next frame. Only the scrollbar reads the index (its
  extent, grip, ticks' places, a drag's place): it is near for those frames; rows are laid out
  from the anchor item. **Doubt:** a reload stream that brings a new snapshot every few frames
  keeps some heights at the estimate.
- **Ticks by work.** The scan looks at `listTickScan` (512) items a frame and asks items of
  `listTickLines` (4096) lines at most (their EstLines), one at least: no clock (a frame's work
  is the same for one input under any load). A count of asks alone (32) filled 500 search hits'
  ticks too slowly for testrig's mb-500 golden at `wait idle`. The items with ticks are kept apart (`marked`), so a frame goes over those, not over
  every item ever asked; items gone from the source are let go 512 a frame.
- **Ticks kept across an edit clear of the window (2026-12-02, review speed #2).** A typed key
  made every marked item of the document ask its hooks again (Window, Decor, Marks map markers,
  O(entries) each): 11 ms a key over 799 excerpts of one 8k-line file. An item whose
  `TextItem.Moves` is set (reviewcomp's live excerpts) keeps its ticks, shares of its height,
  when every edit since it was asked is more than a byte from its window's lines (`keepTicks`):
  its window is moved by the edits' byte delta, two line lookups. The edits are composed once a
  frame per revision (`listLane.edits`, cleared each frame). Comment marks are never kept (the
  List's Marks are asked again on every ask): a comment's tick can come, go or change colour on
  an edit clear of the window (an orphan's fixed line, Snapshot.Home moving it to another
  excerpt, a sent comment's quote changed; independent review). Rewindow (Grow, Zoom) makes the
  lane's windows unknown. A window of fixed lines, or clipped by its neighbours (mbuf runs),
  does not set Moves. Test: `lane_keep_test.go`, against a list that asks every item again.
## R97, R98: flights start through the close gate; a queued cmd-S is never dropped silently (2026-11-26)

- **R98** (owner's front ruling): `Document.SetGate` gives a document the editor's close gate
  (`internal/closegate`). Every flight starts through it: the write of a save (`saveLocked`, a
  queued one too), `inflight`/`inflightLocked` (merges of a change on disk from the store's
  notification, the recheck timer and `MergeDisk`; reloads; a discard's reload). Once a close
  has decided none starts; the gate is entered only to install the flight (the flight then shows
  in the close state, so the check refuses).
- **R97**: `Close` does not wait for a save of text the person discarded (the way out of a save
  that hangs).
- **R106 (front, 2026-11-26): save tickets.** Every save takes a new ticket (`ticket`, per
  document) when its write starts; Discard, Undiscard, a dropping close (`closeLocked` of a
  discarded document) and a reload (`reloadAs`, ruling (6)) retire every older one. Typing after a discard needs nothing more: the
  discard retired them, and no save starts while it stands. The one step that makes a save
  visible on disk, the store's conditional replace (R12), is `replaceFile`: it goes ahead only if
  its ticket is still the current one, checked under d.mu immediately before the call. Every
  attempt of a save, the ErrChanged retries included, re-enters it with the save's own ticket,
  so a retired save never writes, on any path, by construction. No other code calls a store's
  Replace except the callers `replaceguard_test.go` lists with their reasons (the multi-file
  applies of files not open as documents, the stores and their wrappers); it fails on any new one.
  Replaces the earlier per-path fixes (`textDropped`, then `textGen`: r9798 review showed each one
  missing a path).
- **The ticket is the only identity of a save** (after the save identity map,
  notes/experiments/save-identity-map-2026-11-26.md; `saveticket.go`). Every save takes a ticket
  when it is asked (queued or started) and has one record: what it writes, `left` (its store call
  was entered: its bytes may be on disk whatever the store said), its outcome (queued, running,
  landed, refused, unknown, retired). A newer save starting retires older ones (a save in doubt is
  superseded, map path 5); a running save that is retired gives up the flight slot at once (path
  7: no "saving…" for it, a new cmd-S need not wait for a store that hangs). A retired save that
  was in the store or in doubt leaves its bytes as a **ghost**, kept per store and file for the
  process (path 4: a dropping close is one of the retiring acts; the file reopened is a new
  document). **Ghosts, the front's ruling (ii):** discarded text is never merged back silently.
  No code calls a retired save's landing saved. One rule, from both sides, comes first in a look
  and in the merge: the disk holding exactly the buffer's text makes the document clean, with
  nothing asked or claimed (`holdsLocked`, `cleanAsFileLocked`, decided and committed on one snapshot); while the person is asked
  about a file, a buffer that comes to hold that file's text is clean too
  (`bufferIsAskedLocked`). After it, one ghost check, in the merge (the one place a change on disk
  is brought in without the person; a look leaves to it whatever it cannot call clean), finds the
  file holding a ghost's bytes and asks instead (paths 1, 2): R39 merges a change beside the
  person's typing quietly, and without it a retired save's bytes would come back in as an agent's
  change (review round 2, both tests). A ghost is recognised by its retired record, its ticket,
  store and file (the book holds the records themselves, `ghostOf`; a record keeps no text once
  retired), never by a loose hash. The book is process-wide: keyed by the host's own store
  (unwrapped through `Unwrap`: embed wraps it per Editor, so a next Editor finds an earlier one's
  ghost) and the file's directory entry when the store gives one (the same file under any
  spelling), else its name (`ghostKeyOf`). **Identical bytes from someone else:** content is all the disk
  shows, so while a record may still stand for a landing, an agent's write of the same bytes is
  asked about rather than merged (a question, never lost text); a record leaves the book once its
  one landing is accounted for: its call refused (by the store's own last answer: a retry refused
  as retired never reached it, review N4 b), a live save of the file landed once its call has
  answered (a save in doubt is answered: unknown, N4 a), or its bytes asked about once and its
  call answered, in either order (`ghostAsked`, `ghostReturned`; tests
  `TestGhostIsAskedOnceThenTheSameBytesAreAnAgentsChange`, both orders,
  `TestGhostLeavesTheBookOnceAccountedFor`). Then the same bytes are an ordinary change. **Taken in whole (map path 4):** an open (a file reopened after a dropping
  close) or a reload (Discard's too, when the discarded save had already landed) that finds a
  ghost's bytes has nothing to ask (the buffer is the file), so the editor says it plainly
  (`GhostNote`, a warning in the notes: "this file was last written by a save you discarded or
  replaced") while the file holds those bytes, until a save of the person's lands; the record
  counts as asked about. Residual: the book lasts for the process; after a restart such a file
  opens unsaid (`TestGhostTakenInWholeIsSaid`). A queued answer "mine" answers only the content it was given for (path 8). Discard
  and reload drop the overwrite offer (path 10). `SaveTicket`, `Outcome` and `WaitTicket` answer
  for one save; WaitTicket returns once its flight has ended. Path 6: a reload retires the saves
  in doubt; a late landing is then an outside change. Path 9: a close's timeout leaves the ticket
  alive (`FileResult.Ticket`: it may land, and is the person's if it does); Cancel changes no save,
  it only gives back the modal's own discards.
- **h8/h8b expectations** (front ruling 2026-11-26, scenarios kept): of the seven R13-era tests,
  five pass as written; `TestZZH8bCloseAsksWhileInDoubt` expects no doubt after the reload
  (retired, (6)) and the close asking before it, as ever; `TestZZRevH8ReloadThenOldDoubtLands`
  expects the old save's landing after the reload to be asked about by the merge, never saved.
  Nothing changed for a save whose ticket is current: a current save in doubt still makes the
  close ask, a current doubt that lands is the person's save, a current save's failure is said.
- **The 11 places that remember a save on their own** (of the map's 63; reviewed for agreement or
  conversion). Each is set only by the current ticket's end, or by a refusal before any ticket
- **The 11 places that remember a save on their own** (of the map's 63; a reviewer is to agree or
  convert each; pending). Each is set only by the current ticket's end, or by a refusal before any ticket
  exists, and is about the document now, not about one save:
  1. `state`/`reason` (Saving, Saved…): what the document shows now. Set to Saving when the
     flight's save starts (`saveTicketLocked`), back by that same record's end; a retired record
     is detached (`r.detached`) and never touches them. Identity: the record holding the flight.
  2. `failed`: why the person's last cmd-S or reload was not done, one at a time by nature. Set by
     the current ticket's refusal (the retired branch of `write` sets nothing), by the flight
     that panicked (`flightPanicked`: the slot's holder, never a detached one) or before a ticket
     (no name, read-only, closing, not read yet); any later landing or the text becoming the
     file's ends it. Needs no ticket: it is about the text, not a save.
  3. `saveFailed`: `failed` of saves alone (what `SaveFailure` and the close state read); same
     writers, same reason.
  4. `note` ("in place", "not confirmed on disk"): the qualifier of the file's last landing, set
     only in the live-landed branch, cleared by any state change after. Identity: the landed
     current ticket; it describes the file, so it needs no ticket kept.
  5. `overwriteWhy`: the offer of an overwrite in place after the current ticket's refusal
     (`ErrNeedsOverwrite`); cleared by a landing, Discard and reload (path 10). It is an offer for
     the next save, which takes its own ticket.
  6. `writtenRev`: the highest revision a save actually wrote, set by `recordedWrite` in the
     live-landed branch alone (never a retired save, a reload or a merge). Read by `Written()`.
  7. `writeSeq`: counts landings, same writer. `saveDoc` reads it with `reloads` only before it
     takes its own ticket: text pending when it was called, not pending after the wait, a reload
     in between and no landing means a reload took the text ("reloaded from disk"), a fact about
     the text, not about a save. Its own save is then judged by its ticket (`WaitTicket`).
  8. `reloads`: counts reloads asked for (autoindent lets go of enter's-blanks markers; `saveDoc`
     as above). Not about a save.
  9. `ui.Drop` (since 2026-12-10, replacing `closeModal.forced`): a close's Discard all names
     documents and revisions, not saves: `StopSaves` already retired their tickets.
  10. `saveEnded`'s goroutine (ui): waits for whatever flight runs on the document (`WaitSave`)
      before `saveDoc` asks for its own ticket; it judges no save's outcome, the ticket's does.
  11. The multi-file applies (map row 56: rename, replace across files): writes of files not open
      as documents, so no document and no ticket. Each is conditional on the disk hash it was
      planned against (never overwrites newer text), re-checks "not open" just before its call
      under the close gate's hold (R98), and is never reported as a document's save. One landing
      in a document opened meanwhile is the person's own requested change, judged by content
      (R39); one already inside the store when cancelled is the residual below.
- **The file a save writes: its directory entry** (ruling, after
  `TestZZNeon2R102IDLinkToReplacedDirRetargetWritesWrongFile`: a folder link retargeted after the
  read sent the save to another file of identical content, which the hash check let through). The
  document keeps the directory entry its name resolved to when it was opened or reloaded
  (`Document.entry`, `filestore.Entry`: the folder's (dev, inode), the final name, the real path),
  not the file's inode, which a replace by rename changes (our saves, git checkout, formatters).
  Each save's record carries it (`saveRec.entry`); `replaceFile` puts it in `Expect.Entry`, the
  retries too; `Local.Replace` checks it against the folder descriptor it has already resolved and
  renames through, after its lock and before any write: no stat under d.mu, no window between check
  and use. A mismatch is `ErrOtherFile`, "a.go: now points to a different file (it was …, now …)":
  nothing written, the save refused and saying so. A look or a merge never moves the entry; a
  reload (Discard's too) takes the one the name points to then. A new file: its folder and name.
  Stores: **Local** checks. **Remote** carries the entry both ways (`WireEntry`) and the server's
  Local checks it; client and server are one build, and a server from before this would ignore
  the field (the protocol has no version handshake). **embed's hostStore** passes `Expect` through
  to the host's store. **A host's own store** that gives no entries is never given one (nothing to
  check, as before); one given an entry it cannot check must refuse with `ErrEntryUnchecked`
  (the Store contract), never write blind. The multi-file applies' writes (row 56) carry the entry
  of their own read (`Identity.Expect`), so they refuse a retargeted name too.
- **Reviewer re-read at 16b0b116 (addendum in notes/experiments/save-identity-map-2026-11-26.md),
  fixed:** N1, N2: `Undiscard` with no discard standing does nothing (a multibuffer taking an
  open tab calls it; it retired the person's live and queued saves); while one stands no save is
  live, so its retire is the ruling's letter (`TestUndiscardWithNoDiscardLeavesSavesAlone`). N3:
  a reload retires in the section that installs its flight, not after. N4 above. N5: `Status`
  and `DiskConflict` apply the buffer-side rule as `Modified` and `CloseState` do; the check is
  cached per revision and asked content (it encoded the whole buffer per frame while a question
  was up, since 23ccf024) (`TestBufferTypedIntoTheAskedTextIsCleanEverywhere`). Not done, for a
  ruling: `writtenRev` and row 42's accessors (`SaveOwed`, `Unwritten`, `InDoubt`, `SavedRev`)
  have no production reader, but reviewer tests in view, ui, backend/giosurface and remote call
  them (and `Written`'s pair). **Dead, kept for reviewer tests** (manager ruling 2026-11-26). Path 3's wording residue (a
  document made clean by any cause before `saveDoc` takes a ticket is reported `FileSaved`) is
  unchanged.
- **Review round 3 (85f6beb1):** a retired save that gave up its flight and then panicked in the
  store ends as a detached write that returned does (`savePanicked`, `detachedEnd`): its ghost is
  settled as possibly on disk and the file is looked at
  (`TestZZNeon3R106HungRetiredSavePanicsAfterWriting`). A document whose text the person discarded
  waits for nothing in flight at Close, its discard's reload included (`discardedFlightRunning`:
  a host's hung Store.Read held the close, StateDir and the Book; R105,
  `TestZZNeon3R106StateDirAndBookReleaseDoNotWaitOnHungDiscardRead`).
  `TestZZNeon3R106ReloadDuringRunningSaveRetiresIt`: see the next entry (rewritten by ruling).
- **What a save's flight makes unavailable says so in one line** (front ruling 2026-11-26). A
  reload asked while a save runs or waits its turn is refused, never waited for and never
  retiring the save: `ErrSaveUnderWay`, "reload after the save ends" (`TryReload`; the key's
  `file.reload` says it in the editor; embed's `Editor.Reload` returns it; kgz runs the same key).
  The class, each checked: **Reload**, refused with the line (`TestReloadKeyDuringASaveSaysWhy`,
  embed `TestR106ReloadDuringASaveIsRefusedWithAReason`, reviewer test rewritten); **a second
  save**, overwrite in place and the question's "keep mine" are not refused: they queue behind
  the save and run after it, Status saying "saving…" (`TestUndiscardWithNoDiscardLeavesSavesAlone`,
  `TestQueuedSave*`); **close of the tab** waits and says "saving a.go…"
  (`TestR97TabCloseWaitsForTheSave`); **Undiscard** does nothing (no discard stands while a save
  of the person's runs: same test); **Sleep** is refused naming the file (`TestSleepWhileSaving`);
  **Discard** retires the save, as R106 has it. A reload refused for anything else says that
  too (a change on disk being taken in, a reload under way, read-only, closing).
- **The residual, plainly:** if the store is already inside its replace call when the ticket is
  retired, that write may still land. The editor then never reports it as the person's save
  (nothing is recorded as written, the look after it reads the disk), and it sees the change on
  disk as an outside one and brings it in or asks (R39).
- A cmd-S queued behind what runs (`asked`) records whether the question about the file on disk
  was up when it was asked (`answers`). Asked while the question was up, it is the answer: a look
  that finds the file still deleted or not text keeps it, and `end` writes it (R39: cmd-S
  answers). Asked before, it never auto-confirms a conflict the person has not seen, and it is
  never dropped silently: `dropAskedLocked` / `refuseAskedLocked` set `SaveFailure` ("Save not
  done: the file on disk changed (…)"), so Status says it and the close state is unsaved. Cause of
  the `TestR39DeletedOrBinaryAsks` flake (bisected to 78f157f9: the replay passed noConflict=true
  for every queued save). Deterministic tests: `queued_save_test.go`.

## Layout

| Package | What |
|---|---|
| `port/` | The surface port, from the prototype. Added: `Stroke` (see Input), `KeyF4`, click counts are the backend's to supply, `Wakeable`. |
| `view/` | The editor: display source, layout and shape cache, motions, commands, input layer, the document (buffer + history + file), painting. |
| `view/filestore/` | The one door to files: `Store` interface, `Local` implementation. |
| `backend/giosurface/` | The only importer of Gio. `TestOnlyThisPackageImportsGio` parses every Go file of the module and fails otherwise. |
| `cmd/kgz/` | The binary; `-shots DIR`, `-bench`. |

## Text and positions (rewritten after review 1)

1. **One struct, one revision, one mapping function.** Every place in the text the editor
   remembers between calls is in `positions` (`state.go`): selections, the IME's marked range,
   the origin of a selection gesture, the scroll anchor's offset. All are valid at
   `positions.rev`. `advance` is the only function that moves them to a later revision, entry by
   entry, each kind by its own rule, which depends on whose entry it is (table in `state.go`).
   `sync` is `advance` to the head; every entry point calls it first.
2. **Own edits go through the same function.** `commit` submits a transaction based on
   `positions.rev` and advances through whatever the log then holds. If its entry directly follows
   its base, the selection is the command's arithmetic. If another writer's entries came between
   (the transaction was rebased), the selection is a caret after each replacement the entry made,
   as applied: the caret follows the text. The first version dropped back to the foreign rule
   there and left the caret before the typed character.
3. **Scroll anchor = a marker, added with a stamp.** `Buffer.AddMarker` takes no base revision,
   so `setScroll` resolves its offset from the editor's revision to the head, adds, and checks
   that the add happened at the revision it resolved for; otherwise it removes and retries (four
   times), then falls back to a plain offset that `advance` maps with right bias. After a
   successful add the editor advances to a snapshot that holds the marker. Layer:
   `marker.NewLayer("view.scroll")`. **Doubt:** the check reads the marker's stamp, which a
   background restamp could change; that only costs a retry. An `AddMarker(Stamped)` in the
   engine would remove the loop.
4. **The input method's offsets are stamped too.** They are rune offsets of the text the platform
   last saw: the editor's last answer, or the result of the input method's own last edit
   (`imeSnap`). They are converted there and resolved through the log (`ime.go`). **Doubt:** if a
   writer commits between two input-method edits of one event batch, with no question from the
   platform in between, the second edit's offsets are of a text that never was a revision; they
   are read as of the revision after the first edit.
5. **Compositions** (ruling R7; rewritten after review 2, see "Review 2" below). One marked
   range, at the main cursor. Someone else's insert at either end of the marked text stays
   outside it; if the marked text is replaced the composition ends. The input method's own edits
   grow it. Any command, a pointer press, losing focus and Escape end it: the text stays, the
   mark goes. Escape is the one key handled during a composition, against note 08's "no
   exception": a composition the platform never closes would otherwise leave the keyboard dead.
6. **Wake-up.** The editor subscribes to the buffer and asks the host for a frame for every entry
   it did not commit itself (`port.Wakeable`). Its own entries are recognised by a flag held
   around `Apply`; an entry of another goroutine delivered while the flag is up is not lost,
   because `commit` reads the head again after `Apply` returns.
7. **Vertical arithmetic is integer (see "Vertical layout and soft wrap"), painting is
   anchor-relative**, and so is horizontal: content x is float64, what is drawn is its distance
   from the scroll offset. `TestFiveMillionLinesLandOnDevicePixels`,
   `TestLongLineFarRightIsOnDevicePixels`.
8. **Caret stops are grapheme clusters decided in the view** (`rivo/uniseg`), CR LF is one stop,
   and `setSel` puts every end on a stop whatever computed it. After someone else's edit ends snap
   back, after our own forward (text typed in front of a stray combining mark joins it).
9. **No whole-line reads** (`lines.go`, `cuts.go`; the long-line half rewritten after review 2,
   see "Review 2" C). A line up to 4,096 bytes is one cached string, laid out whole. A longer one
   is looked at in pieces: stops and words in a 1 KB window of the rope that starts at a certain
   cluster boundary; layout by pieces of one to three thousand bytes whose cuts are a function of
   the line's text. **Degraded on such lines, on purpose:** one text colour (a piece cannot be
   lexed alone); with soft wrap on, tab stops count from the piece's start (without wrap they
   are the line's since review 3, see "Review 3: long lines"); bidi reordering stops at piece borders
   (a piece with right-to-left script is shaped whole, as its own paragraph).

## Vertical layout and soft wrap (`wrap.go`, 2026-11-19)

W1. **One `Heights`, backed by the row tree.** `Editor.heights()` is `treeHeights{rowtree.Tree}`;
    `Uniform` is only a test double. The editor keeps the tree in step with the text in `advance`
    (`spliceTree`: one `Splice` per edit that adds or removes lines; `rebuilds` counts the times
    it had to start over, which tests require to be 0).
W2. **The interface is integers.** `Heights` speaks `Units` (int64, 1/64 px, the tree's own
    grid), not float64, and gained `Rows`, `RowHeight`, `RowTop`, `RowAt`. Pixels as floating
    point exist in two places: where a scroll delta or pointer y comes in (`ToUnits`, rounded
    once) and where a distance from the anchor row goes to the painter (`rowBox.top`,
    screen-sized). Nothing vertical is accumulated in floating point. `view/rowtree` was not
    changed: its exported API is float64, but every value it reports is a whole number of units,
    exact as float64 up to 2^53 units (1.4e14 px), so `treeHeights` converts without loss
    (`TestTreeHeightsAreExactIntegers`, 3M lines at 17.1 px). **Doubt:** exported unit methods on
    the tree would remove the round trip; left out to keep the row tree untouched while it is
    under review. `scrollAnchor.dy` stays a float32 because tests read it; it only ever holds a
    whole number of units below one row height, which float32 holds exactly.
W3. **Soft wrap is a setting, off by default** (`Editor.Wrap`, `kgz -wrap`, cmd-alt-Z;
    `WrapIndent`, `kgz -wrapindent`). Width: the text area less one character cell (caret,
    selected line break), at least four cells. With wrap on there is no horizontal scroll.
W4. **Where rows break** (`breakRows`). After blanks; on either side of a wide character (CJK,
    kana, hangul, full-width, emoji) except before closing or after opening punctuation; and,
    for a word wider than the row, before the first cluster that does not fit. Every break is a
    caret stop; a cluster wider than the row stays whole. Spaces never start a row: they stay on
    the row they end, past its edge if need be (the caret there is drawn at the edge). **A tab
    does not hang** (2026-11-27, manager ruling): it draws a mark (R48(2)), and past the edge the
    mark was painted outside the row; in a List item, which keeps no cell free, it was outside the
    view (ui `TestSeldomSeenRowsScaleToo`: a 12 px "→" at x 156-168 in a 159 px item). A tab that
    does not fit goes down like any other character, so its mark is always on a row; after a wide
    character it may go down alone, as a letter there would ("aa日\t" is two rows, not three).
    **Doubt:** this is not UAX #14 (no break after hyphens or slashes, no Thai). Continuation
    rows hang under the line's first non-blank character plus `WrapIndent` cells, capped at half
    the row; negative `WrapIndent`: none.
W5. **Nothing per line is stored but the row count.** Breaks are a function of a line's layout
    and the width and live beside the layout in the shape cache (`LineLayout.wrap`). The tree
    holds each line's count, or an **estimate**: one row for a line never laid out, else the
    count from another width or from before its text changed. `Editor.ln` corrects the estimate
    whenever a line's geometry is asked for; a frame does that for every row it paints before
    it paints any (`settle`, repeated until nothing moves; `unsettled` counts frames where
    something moved while painting, required to be 0). So a re-wrap is incremental by
    construction: an edit re-breaks the line it is in, a new width the rows in view.
W6. **The scroll anchor is the first visible row's first byte** (a marker, as before) plus dy.
    It is never a y and never a row number, so a correction or an edit above the viewport moves
    nothing on screen. Promises, with tests: an edit by anyone in lines above the first visible
    line changes nothing painted (`TestForeignEditAboveLeavesWrappedViewStill`, and every such
    step of `TestRandomWrap`); an edit earlier in the first visible line, or a new width, keeps
    the row holding that byte first at the same dy (`TestForeignEditInTheFirstVisibleLine`,
    `TestWidthChangeKeepsTheFirstVisibleRow`). Not promised: when the line count crosses a power
    of ten above 999 the gutter widens and everything re-wraps (without wrap it shifts sideways).
    `review1_random_test` asserts "anchor at a line start": true with wrap off, and with wrap on
    it is "at a row start" (checked by `wrapHarness.check`).
W7. **Scrolling by a delta of up to two screens lays out the rows it passes first**, so it moves
    by exactly that much real text, upwards into never-seen lines too. Further (a jump, the
    scroll bar there is not yet) it goes by estimates. `ScrollY()` counts unseen rows above at
    their estimates. **Doubt:** one row is a poor estimate for prose; a scroll bar will want
    `bytes/width`.
W8. **A caret at a soft break has two places**: the end of the row above or the start of the
    row below. The offset is the same, so the side is kept apart (`wrapState.up`: heads shown
    at a row end, valid for one revision and until the selection next changes). End, a click
    right of a row's end and a vertical move set it. Home/End work on the row; a second press
    goes on to the line's (Home: first non-blank, then column 0, as before). Up/down, page
    up/down, add-cursor-above/below and `delete.lineEnd`/`lineStartHard` go by rows. Motions get
    rows through `MotionCtx.Rows` (nil without wrap, and then nothing changed).
W9. **Lines with right-to-left script** that wrap are drawn row by row, each row laid out as
    its own text in one colour. **Doubt:** each row then takes its own base direction; a line
    that fits keeps its whole-line layout.
W10. **Lines past `longLineBytes` are broken piece by piece, and their rows run across the
    pieces** (since review 3; "Review 3: wrap" B at the end of this file has the rule and its
    limits). A keystroke re-breaks the piece it is in and, of the pieces after it, those that
    are looked at and whose rows moved; a new width counts rows from estimated widths and lays
    out only pieces in view and up to 16 KB before them (`TestLongLineWrapsWithoutReadingItWhole`).
    The short row every 1 to 3 KB that this entry used to describe is gone
    (`wrap-long-prose-further.png`, `wrap-long-devanagari.png`).
W11. **Measured** (M4 Pro, load 4, fake shaper, so the view's cost alone; `go test ./view -run
    xxx -bench 'Keystroke|WidthChange|WrapOff' -benchtime 2000x`). Keystroke plus frame, wrap
    off / on: ordinary line 0.070 / 0.061 ms; 10,000-character line 0.072 / 0.069 ms; a
    million lines 0.074 / 0.070 ms. A frame at a new width in a million wrapped lines:
    0.037 ms, or 0.061 ms when every line already has a count. Budget: 1 ms of an 8.3 ms
    frame; a test fails above 50 ms. **Over budget:** turning wrap *off* after every one of a
    million lines was seen walks the tree once, 38 ms.
W12. **Tests.** `wrap_test.go`; `TestRandomWrap` compares every frame with a brute-force wrap of
    the whole text that shares no code with `breakRows` (600 seeds soaked: `DT_SEEDS=600`).
    Its alphabet has no right-to-left script (see W9). A long line the model wraps as one
    text across its pieces; of the view it takes where the pieces are (for their tab stops)
    and which pieces are seams ("Review 3: wrap" B).

## Display source

D1. `DisplaySource` → `SourceSnapshot` → `Item{ID, Kind, Buffer}`; `SingleBuffer` is the file tab.
   The editor takes all text from `Src.Snapshot().Item(0)`. **Only item 0 is rendered and
   edited**; there is no item tree, window marker pair, header or gutter spec yet. The interface
   is the seam note 05 asks for, not the composite pipeline. The 3% gate (direct view vs
   one-item source) was not measured: there is no direct path left to compare with.

## Editing behaviour

E1. **Undo grouping** is the history's (adjacent, same kind, within 500 ms). Forced new groups:
   Enter, Tab and indent, paste, cut. IME composition joins. An edit session
   (`LayerHost.BeginEdit`) makes everything until `End` one group.
E2. **Undo restores the selection** from before the group, mapped through the *net* change
    between then and now (`buffer.Snapshot.Net`), which is exactly what others did meanwhile.
    Mapping entry by entry would collapse every position inside text removed and put back.
    The table of recorded selections is bounded (4096).
E3. **cmd-Z is `AllOrNothing`.** Where the agent changed the same text since, the undo is refused
    whole with a message; nothing merges. The history then stops at that group (history
    DECISIONS 6). **Doubt:** the human is stuck until the conflict goes away; partial undo
    (`ApplyNonConflicting`) is the other choice. An undo also brings the caret into view, so
    "an edit above the viewport does not move the text" is not true of the human's own undo.
E4. **The stand-in agent** (`agent.go`, F2/F4) is actor 2, one turn per edit, and always submits
    against the revision it last saw: its target is carried back through each entry's inverse,
    and the buffer rebases it forward. Text typed since inside its span is therefore kept.
E5. **Indentation.** Enter keeps the line's leading whitespace up to the caret. When the text
    before the caret (the selection's start) ends in `{`, `(` or `[`, blanks aside, the new line
    gets one more level; when the text after the caret starts, blanks aside, with that opener's
    closer, the closer goes on a line of its own below at the line's indentation (the blanks
    between caret and closer dropped, those before the caret kept) and the caret stays between
    (be-enter, 2026-11-23, what VS Code, Sublime and Zed share). Brackets are read as text: a `{`
    at the end of a string or a comment counts too. No language rules (Python `:`), no
    auto-closing, no outdent on typing `}`. A line of indentation only keeps it on enter (its
    blanks are not trimmed; enter's own blanks are, E5a). shift-enter is the same command (as in VS Code). Paste never goes through
    enter. The comment box sets `PlainEnter` (prose): its shift-enter only keeps indentation.
    The unit (`Editor.unit`) is one function for enter, tab, indent and outdent, worked out from
    the text as it is now: again at the first press after any new revision (the person's edits,
    a reload, another writer), so every view of a document (the file pane, an excerpt) agrees.
    It reads at most 64 KB in one pass over plain bytes: the whole text, or four 16 KB windows
    (start, a third, two thirds, end), so one block at the top (a docstring, a usage text) does
    not decide alone; about 50-80 µs per press in a 100k-line file, flat or indented (the first
    version walked up to 2000 lines through the rope: 10-38 ms per enter in prose). Makefiles
    (`Makefile`, `makefile`, `GNUmakefile`, `*.mk`) always use tabs. Otherwise tabs if more lines
    with text start with a tab than with two spaces or more; else the most common step of 2 to 8
    spaces between a line's indentation and the previous line's (as VS Code and Sublime; the
    smaller on a tie); no indentation: tabs for Go and names without a dot, four spaces
    otherwise. Outdent takes a line back to the previous stop of the unit (six spaces in a unit
    of four go to four, as VS Code), or removes one leading tab. (be-enter fix rounds,
    2026-11-23; before, the smallest run of spaces, fixed at open.)
    Tab indents when a selection spans lines. Blanks beyond 1024 bytes beside the caret are not
    looked through (`bracketWindow`).
E5a. **Enter's blanks do not stay behind** (tf-autoindent, 2026-11-24; VS Code's trimAutoWhitespace;
    narrowed in fix round 1 by the manager: save and focus do nothing).
    State: `positions.auto`, one `autoLine` (line start, blanks, the enter's undo group) per line enter
    left holding only its blanks with a caret at their end, one per cursor, ascending; moved by
    `advance` (`autoFollow`). Every pass is a merge of sorted lists (markers, heads, edits): linear.
    - Removed when no caret is on the line at the end of a command (`Exec`, not undo/redo), an event
      (`Event`), or at a frame's start (a host's jump, a List crossing). The removal joins the undo
      group of the enter that made the blanks only while that group is the person's newest in this
      file (enter + arrow-away: one undo; redo gives both); otherwise it is a step of its own (after
      an undo or redo, after the other view's typing): a new edit, so it ends redo, as any edit does.
      Enter on such a line moves its blanks to the new line in its own edit and leaves it empty.
    - His: any edit touching the line, from its start to its end (typing, even typed and deleted back
      or typed over with the same text; paste; cut; tab; an agent; an IME composition, even
      cancelled; another view of the file): dropped, nothing removed. A reload drops every marker
      (`Document.reloads`; it is committed as the smallest edit, which may miss the line). Blanks from
      the file, or typed, are never removed.
    - Save and focus do nothing: a save with the caret on the line writes its blanks; leaving it after
      takes them out and the file is then modified (the dot is honest). Undo restores markers with
      its record (`selRecord.auto`, the group forgotten), kept only where the restored caret is
      (`autoKeepCareted`): never a removal right after an undo or redo.
    - Cost (`TestRevaiCostManyCursors`, 8,000 cursors on 200k lines): frame 0.15 ms (base 0.1-0.3),
      enter and keys as base; the leave that empties 8,000 lines 0.47 s (base's move 0.28 s).
E6. **Clipboard.** No selection: copy and cut take the line, and it pastes back as a line. Several
    cursors and as many lines of text: one line each. Pasted line endings become the file's.
    `lineCopy` is a one-entry register; note 08's register service replaces it.
E7. **Add next occurrence** is a plain substring search over rope chunks, wrapping; not whole-word.
E8. **Not done:** auto-pairing, bracket matching, drag autoscroll by timer (a drag past the edge
    scrolls one line per pointer event), gutter clicks, find.

## Files: the save rule (R39, R43, 2026-11-21)

17. **The save rule (R39, with R40(a); R43).** Supersedes items 17 to 36 of earlier versions (R8, R12,
    R15, R19, R35, R38: the save refused on any change, the kept-copy and holder machinery of
    reviews 4 to 9 (leases, process scans, `Unheld`/`Held`/`Refused`, `KeptDir`, `Tidy`, `dtwhere`
    records, orphans, the leftover strip line and its keys, volume probes), the "guessed" refusal,
    "nothing from the disk enters the buffer by itself"). Their text: `git show
    9654281:view/DECISIONS.md` (lines 187 to 1022) and 7bff885 for item 36. The person's buffer
    wins every race.
    1. **Cmd-S writes what the person sees** (`Document.write`, `filestore.Local.Replace`):
       complete temp `.dtsave-<name16>-<rand8>` beside the file (APFS clone, else attributes
       copied), held locked, synced, hashed once more, then one rename over the name; conditional
       on the hash last seen. Rename, not exchange (R43): both are one atomic call, the exchange
       left the old file under the temp name to delete (more code, and a kill between left it
       behind) and bought nothing else. If the file changed and was not brought in yet, the save replaces
       what is there now (up to 8 tries), and the saved note says "over a change on disk that was
       not brought in yet". Only a file found gone (twice, `settleRead` apart) or not text is asked
       about instead; the next cmd-S answers "mine" and writes over it. Bytes a writer puts in
       between the last look and the commit, or through a descriptor it opened before, are lost:
       accepted (the agent re-reads and retries).
    2. **Writes through us are conditional** (`agentport/acp/files.go`): with `Options.Files`, an
       agent's `fs/write_text_file` is conditional on the revision it last read or wrote; stale is
       a JSON-RPC error "stale, re-read: …", nothing written. Not wired into `kgz -acp` yet.
    3. **A plain process writing the file** (`external.go`): the poll sees it, `look` marks it
       pending (`SaveDiskChanged`, quiet), and `merge` runs on the store's goroutine, at the end of
       whatever is in flight, or from the host's per-frame `MergeDisk`. A content is believed after
       two reads `settleRead` (50 ms) apart; one that looks cut short (`merge3.EndsEarly`), has more
       zero bytes than the text, or is not text is a transient for `settleCut` (2 s). A clean buffer
       becomes the file's text. A dirty one gets `merge3.Keep`: the agent's changes away from the
       typing as one Agent turn; where they meet, the person's text stays (a change that replaces
       as many lines as it puts in goes line by line). The note is quiet, in the strip: "agent
       changed lines 40-52; your text kept over the agent's change at lines 7 (cmd-2 reviews it)".
       Applied head-only, recomputed when a keystroke lands.
    4. **Asked only when nothing can be merged**: deleted, no longer a file, still not text after
       `settleCut`, a save's outcome unknown with something else there, or the base cannot be told.
       Strip: "CHANGED ON DISK (why): cmd-S writes your text, cmd-alt-R loads the file";
       `DiskConflict` is true only then.
    5. **A killed save is not recovered (R43).** A save is atomic: the file is the old or the
       new text. `OpenDocument` calls `Store.RemoveLeftovers`, which deletes every
       `.dtsave-<name16>-*` beside the file (complete, torn or of an earlier version's naming)
       except one a running save of another kaagaz holds locked; nothing is ever offered as text
       (R34 holds trivially). A crash loses edits not yet saved, like any editor without a journal.
       Removed: `Leftovers`/`ReadLeftover`/`RemoveLeftover`, the classes and the age rule
       (`young`, `LeftoverAge`), the state directory (`JournalDir`, `MkdirAll`), the recovery
       copy of the overwrite in place, `recover`/`forgetRecovered`, the exchange route, the
       rename-aside unlink. The overwrite in place (cmd-alt-S, offered only after a save is refused
       because the file cannot be replaced) stays, keeping no copy: a crash during it can leave a
       mixture, and the strip says so. Earlier versions' `.dtover-*` copies in the old state
       directory are left where they are.
    6. **A cmd-S is never silently dropped (save review, save-fix11).** A cmd-S while
       anything is in flight (a save's write or look, a reload, a merge) is queued and started when
       it ends, with the text of that moment; `Close` waits for it too (the `loading`/`looking`
       flags and the "not started during a write" case are removed). `Document.Busy` covers the
       look (rig idle, `Workspace.Busy`). Status is derived, not the last event: a save in flight,
       else the question, else `failed` (why the last cmd-S or reload was not done, until one is
       done; shown only while the text is not the file's, so an undo back to it ends it; a merge
       does not wipe it), else the rest.
       `MergeNote` shows the wait only while that change is pending. Notes are functions of the
       state, not records (review 12): "your text kept" is recomputed on every call
       (`merge3.Kept`: stretches where the buffer is not the file as brought in that meet a change
       from the saved revision to that file; cached per revision), so a later merge keeps it, a
       line that already holds the agent's text is never named, and a save ends it. "agent
       changed" is the last merge's lines, dropped by the person's save or reload.
       A keystroke whose rebase conflicts with a merge committed between `sync` and `commit` is
       carried over it (`change.Set.Map`) and made at the head, never dropped.
    - Tests: `view/r39_test.go`, `testdata/scenarios/r39-*.txt`, `r43-killed-save-deleted.txt`,
      `view/merge3/keep_test.go`, `agentport/acp/files_test.go`, `view/filestore/torn_test.go`;
      kept: the crash enumeration (kill and power loss before every call, then the next open),
      atomicity, the keystroke races of the merge. Retired tests are listed in the commits (R39,
      R43); reviewer tests edited under R43 say "Changed (R43)".
      Retired by R39 (deleted, 2026-11-21): `TestZZReview3ReloadRacedByAKeystrokeLoadsNothingAndSaysLoaded`
      (its harm, the agent's version of the file lost by a later plain save, is the accepted
      agent-side loss; it also skipped on almost every run, its race rarely hit).
      `TestKeystrokeBetweenHeadCheckAndCommitIsKept` covers the merge's keystroke window on every
      run through the test seam `mergeBeforeCommit` (nil in production); the reviewer tests
      `TestZZReview3MergeSecondKeystrokeKeepsTheJoinedText` and `…JoinedRevisionIsPublished` stay
      unchanged and are probabilistic (they race for the window and usually skip).
    - **Doubt:** a second kaagaz opening the file in the moment between a clone and its lock
      deletes the running save's temp; that save fails with "nothing was saved" (enumerated,
      nothing lost). The person saves again.
    - **Doubt:** line by line, an agent's CRLF conversion beside typing leaves the typed line LF.
    - **Doubt:** a save of the person's text over a change not yet brought in replaces the
      agent's change; only the saved note says so (a save with nothing of theirs writes nothing). `testdata/mutate.py` plants defects in the old code; not updated.
    - **Doubt:** a keystroke carried over a merge (item 6): a deletion inside text the agent
      replaced deletes nothing (that text is gone already). A deletion of the agent's next to a
      typed line counts as kept over (a line comparison cannot tell the two apart).
    - A save that lands while the merge's "kept your edits over agent change at lines N" stands
      for the text it wrote (keptAt, asked before the landing clears the merge) says "overwrote
      agent change at lines N" in its own note, joined with "overwrote unmerged disk changes" as
      one clause (front's ruling, B and D of rv/fable-save-merge). The merge's note itself still
      ends at the save. Decided: the re-merge after an undo waits behind turn undo, not before
      12-17; an undo of the kept typing then a save writes the pre-agent line, and says so
      (`TestZZFabSaveMerge5UndoAfterKeptLineThenSaveRevertsAgentLine` is skipped for it). The lines
      are those where the bytes the save replaced (the merged file by hash, or what the R39 loop
      read) held an agent's change the text written does not keep (merge3.Overwritten: a deletion
      counts only where the text puts lines back). Nothing written (How Already), a created or
      other file, or a save in doubt: none. A host store that leaves How at its zero (Already)
      gets no note: a missing warning, never a false one
      (`TestZZKeptnote2HostStoreWithoutHowStillSaysOverwrite` skipped by name). Large files, where
      merge3's diff gives up (maxCells), get no "overwrote" note (diffFine says so; the merge's own
      note is unchanged). Known bugs [rare], skipped by name until 2026-12-12 (owner Save): a stale
      savedRev after a late in-doubt save can name a false line; a line kept over an agent's
      deletion beside an adjacent edit gets no note.

## Commands and input (note 08)

Adopted: commands in one table with declared `Params`, `Flags` and a `Result`
(`Done`/`Failed`/`NotApplicable`); count is universal (declared or repeated by the dispatcher);
motions return `(pos, ok)` and carry `Kind` and `Jump`; text objects take a range and `inner`;
`cursor.X`, `select.X`, `delete.X` generated from the motion table; `select.*` is one namespace;
`port.Stroke` with `Code`, `Text`, `Repeat`; context as key/value with `! && || == != ()`;
unknown keys and undeclared arguments are load errors; keymap sources layered, with ambiguity
and prefix conflicts decided exactly by enumeration and shadowed bindings listed; sequences of
any length, no timeout, a wrong continuation swallowed with a message; `NotApplicable` falls
through to the next binding; the input layer gets a `LayerHost`; **while a composition is open no
keymap sees any key** (`Event`, tested).

23. **`Stroke.Code`, `Text` and `Repeat` are always zero**: Gio reports none of them. Bindings
    match the logical key and modifiers only. Left/right alt is not in `Mods`.
24. **`Claims` is asked by the view, after the fact**, not by the backend before the input method
    (Gio has no such hook). The rule "bound strokes are resolved before the input method" is
    therefore not met; only the composition rule is.
25. **Departures from the study.** `Exec` returns `(Result, error)`: an unknown name or argument
    is a programming or keymap error, not a `Failed`. `LayerHost` adds `Context()` and
    `MotionCtx()` (a layer needs both to resolve bindings and to call a motion). `Problem` for a
    shadowed binding is a warning list (`Shadowed()`), not an error, so a user source may
    override the base. Prefix conflicts are errors across sources too, unless the lower binding
    is unbound or covered.
26. **Deferred, on purpose:** registers and the kill ring, marks and jump history, block (column)
    selection, the command recorder and dot repeat, cursor styles, raw-key mode, `Args.Register`,
    `Char` and `Prefix`, command aliases, the continuation popup, keymap files and reload, the
    VS Code, JetBrains, emacs and vim layers, modifier-only taps, "commands computed on the
    painted revision" (they are computed on the head at dispatch).
27. Mouse gestures set selections directly, using the same text objects.

## Performance and the selection-lag question

28. `-bench` now measures shift-arrow and drag selection inside one line and across 5,000 lines,
    and eight drag events in one frame. Selection geometry is built for visible lines only
    (binary search into the sorted ranges; tested with a 5,000-line selection).
29. **Found in the windowed path:** Gio runs the display link only while a frame is pending. It
    stops after each frame, and the next input event starts it and waits for its first callback.
    In a burst (drag, held arrows) that is paid per event. The backend now asks for the next
    frame while the button is down and for 150 ms after any input (`warmFor`), then goes idle.
    **Not verified on a display** (it was asleep during this work): the size of the delay, and
    that the change removes it, are read from Gio's source, not measured.

30. **Typed text while a key sequence is pending** is a wrong continuation: swallowed, with a
    message. A sequence unbound by a higher source no longer holds its prefix.
31. **Fonts** (`backend/giosurface/emoji_darwin.go`). Gio's fallback left boxes for mathematical
    alphanumerics, braille and several scripts, and drew a keycap as a digit beside a loose
    keycap. The backend now maps more system fonts (about 0.1 s at start) and shapes a cluster
    that asks for emoji presentation (U+FE0F, U+20E3) with the emoji font named.
    `TestFallbackFontsLeaveNoBoxes` lists what is covered, by kind. Not covered: CJK extension B
    and later (the font that has it costs 0.4 s to parse); control characters draw as boxes.
32. **"0 pixels move" against the review's 17.** Both hold. **Doubt:** "a second insert changes
    none" is true of the text the test was written on, not of every text: with another text one
    pixel changed by one level (the gutter's numbers change the glyph set too). The test read
    `view/editor.go` and so changed its answer when that file was edited; it now reads a fixed
    copy (`backend/giosurface/testdata/anchored_insert.go.txt`).
    `TestAnchoredInsertChangesShadesNotPositions`: the first insert above changes a few glyph-edge
    pixels by one to a few levels of 255, because the glyph set of the frame changed (status
    strip, line numbers) and with it Gio's atlas packing; a second insert with the same status
    text changes none; one device pixel of real movement changes tens of thousands by up to 206.

## Tests

`go test -race ./view ./view/filestore ./backend/...`. The first review's tests are in the suite
as `review1_*_test.go`, unchanged but for a renamed field and the outcomes listed in Files 25. Added for the classes it
found: `TestEveryStepWithAWriterInBetween` (a writer commits between the editor's read of the
head and each kind of step), `TestOffThreadChangeWakesTheView`, `TestScrollAnchorWithoutAMarker`,
`TestLongLineStopsMatchTheWholeLine`, `TestLongLineLayoutStaysExact` (after review 2 it compares
the cuts and counts with a layout made afresh, no longer one total width: widths of pieces not
yet looked at are estimates now). `TestExchangeGivesBackWhatItDidNotExpect` is gone with the
undo it tested (Files 19, 24). `DT_SEEDS=2000` soaks both randomized tests.

**Weak or untested:** the real window (never opened here: keys, chords, click counting, IME,
warm frames, the wake-up through Gio); the rename route and the Linux calls of `filestore.Local` on a real
system (fake file system and cross-compilation only; Files 26); bidi and proportional fonts on
very long lines; the suspended cursors with a real input method.

## Review 2 (2026-11-19): what changed, and why the class is closed

The second review broke four promises the first fix round had closed case by case. Each is
now closed by making the wrong state unrepresentable or by a test over the whole class.

### A. Input method with several cursors (ruling R7)

**Was:** only the main cursor's composing text was a tracked range; at every other cursor the
input method's update replaced "as many bytes before the caret as the main cursor has marked
text". Nothing checked those bytes were still the composing text (36 of 72 cases destroyed
text), and a stale update after a paste collapsed three cursors to one.

**Now** (`ime.go`): the platform's range is replaced where the platform said, and nowhere
else. The code that derived a range at another cursor from a byte count is deleted;
`ReplaceText` has one edit in it. There is one marked range in `positions`. The other cursors
are *suspended*: ordinary ranges of the selection, each over the text the keystroke that began
the composition typed at it. That range is read from the log entry that typed it (`suspend`:
the editor's latest entry must be one insert per cursor, the main one's exactly the marked
range), never inferred from a caret. Being selection ranges they are mapped by `advance` like
any range, so what another writer does to them is always known. When the platform closes the
composition, the text it left replaces every suspended range in one transaction joined to the
composition's undo group (`distribute`): committed text at every cursor, one undo step; a
cancelled composition (it leaves nothing) leaves nothing anywhere. When the composition ends
another way, the text stays as typed and the suspended ranges become carets. A command ends a
composition before it reads the selection (`Exec`), so nothing but the input method's close
can type into a suspended range. Drawn: a broken, unblinking caret and a thin line under what
it holds (`ime-three-cursors-composing-kana.png`); the status strip says how many wait.

**Why the first keystroke is at every cursor.** Gio delivers a composition's first text as a
plain edit and marks it afterwards; at the edit the editor cannot know. R7's "the others
receive nothing" therefore starts at the mark. Taking the first letter back at the mark was
the other reading; the reviewer's test places another writer's edits by offsets that count
those letters, and both readings give the same text at the end. **Doubt:** the others show
the first letter (often a Latin "k") while the main one shows kana.

(Review 3: the accent popup acts at every cursor again, by a rule that does not count bytes;
`suspend` no longer reads the log. See "Review 3: input method".)

Tests: `ime_multi_test.go`, the review's two, the older ones unchanged.

### B. Places in the text outside `positions` (ruling R6)

**Was:** `dragState.idx` (a selection index nobody renumbered), `Editor.rs`, `imeSnap`,
`up`/`upRev` held outside the struct; the status strip called `sync` in the middle of a frame.

**Now:** all of them are fields of `positions`. The dragged range is by definition the main
range; `gesture.idx` is kept equal to `sel.MainIndex()` by `advance` and `snapSelection`, and
the drag code no longer reads it. `positions_test.go` type-checks the package with `go/types`
and fails if any struct other than `positions` has a field that holds an engine type carrying
a place or a revision, **or any plain integer** that is not in a commented allow-list (an
offset is an `int`; only a deny-by-default on integers can see one). Structs that live within
one call are listed as such, and the test checks that no struct keeps one; `dragState` is
listed as part of `positions` and may be a field of nothing else; stale allow-list entries
fail. Tried: an `int`, a `selection.Range` and a `dragState` added to `scrollAnchor` each fail
it. **Doubt:** it judges fields, not closures or locals that outlive a call (there are none
that hold a place; nothing checks that). The save path's `Document.modRev`/`savedRev` are on
the list as "R8", not judged.

**A frame is one revision** (`Editor.inFrame`): after the frame's one `sync`, `sync` does
nothing and `advance` refuses any other revision, so no part of a frame can move positions.
Placing the scroll-anchor marker needs the buffer's head: if the head has moved since the
frame's sync the anchor stays a plain offset for this frame and the next frame (already asked
for by that writer's entry) places it.

### C. Long lines

**Root cause:** a long line's pieces were the rope's chunks: cut anywhere (inside a Devanagari
syllable: carets 21 px off), different after every edit, and every piece not plain ASCII was
shaped once just to learn its width (1.3 s at 5 MB). Two edits in one line threw the layout
away (295 ms at 500 MB).

**Cuts are a function of the text** (`cuts.go`, where the rule is stated in full). A place is
a candidate if it is a break opportunity (a word start after blanks, either side of a wide
character where a row may break) or, failing those, lies between two characters that can
never share a grapheme cluster (`glueRune`: neither attaches to a neighbour under any rule
of UAX #29). Which candidates become cuts is decided by a hash of the 8 bytes at the place and
by what qualifies within 768 bytes before it, so a cut depends on the text from 1.5 KB before
it to 768 bytes after it and on nothing else: not the rope, not history. An edit therefore
re-reads about 5 KB around itself and every other cut stays (`spliceLong`). Text in which
nothing qualifies (one phrase repeated: the hashes repeat) has no content cuts; such a
stretch is cut every 2,048 bytes from its start, each cut moved forward up to 256 bytes to
the best place, and these cuts are not stored but worked out when a piece is looked at, so
an edit before them costs nothing. `TestLongLineCutsAreAFunctionOfTheText`: eight kinds of
text, random edits by one to four cursors and by another writer twice between frames; after
every step the pieces equal those of the same text opened afresh, every cut is a cluster
boundary and a permitted place.
**Shaping-safe, as far as stated:** class-1 cuts (blanks) are safe for every script. Class-2
cuts happen only where there is no word start within 768 bytes; they are cluster-safe, and
lose joining in a cursive script, and a ligature or kerning pair in a proportional font.
`splitSegments` (short lines and inside pieces) had the same fault in its last tier and
follows the same rule now.

**Only what is looked at is shaped.** Opening a long line reads it once (`buildLong`, no
shaping). A piece nobody looked at has an estimated width: exact for printable ASCII in a
monospace font, else by character class, measured once from the font. Laying a piece out
replaces the estimate; what is right of it moves by the error, and if the piece starts left
of the viewport on a visible line the horizontal scroll moves by as much, so that line stays
put. A frame lays out the pieces and carets in view until nothing moves, then paints
(`unsettled` stays 0).
**Caret x against the whole line, stated tolerance:** equal to shaping the whole line within
0.75 px (measured: identical, the review's seven undeclared cases and tabs, real shaper;
within 0.05 px with a context-dependent test shaper) **for a caret whose text to the left is
plain ASCII, or was laid out, or is at most 32 KB of other text** (`exactify` lays that out:
at most about 8 ms once). Further into unseen non-ASCII text the caret is off by the
estimates' error until the text between has been seen; what is drawn on screen is always
consistent with itself. **Doubt:** when the scroll compensates for one long line, other lines
in view shift by the error (a few px, while scrolling sideways). **Doubt:** after an edit
splits a span too long to re-read (over 32 KB without a content cut) that holds some
non-ASCII, its halves keep a share of the old counts and are marked `approx`: never taken for
plain ASCII, exact again once re-read.

**Promise, per keystroke and per frame**, for a line of n bytes with c cursors in it
(`TestLongLineCostDoesNotGrowWithTheLine` holds the read and shaped bytes to it at 256 KB and
8 MB, 1 and 16 cursors, and for two foreign edits before a frame):
- read: O(c · 5 KB + bytes inserted and removed), independent of n; cursors closer than
  5 KB share a reading. Measured: 8-13 KB per keystroke, 120-160 KB for 16 cursors.
- shaped: O(the segment each edit is in, plus pieces newly in view), independent of n.
  Measured: 200-800 bytes; 16 cursors 2-4 KB.
- plus one pass over the line's spans to renumber them: O(n / 2.5 KB) additions, the only
  term that grows with n. **Doubt:** a tree would make it O(log n). The 500 MB line measured
  below is one phrase repeated, so one span, and does not show this term; 500 MB of prose
  is 187,664 spans. (Corrected after review 3: the estimate here was 0.2 to 0.5 ms and "not
  measured"; measured it was 1.9 to 2.5 ms, because every span was copied for each edit. Now
  0.07 to 0.22 ms: see "Review 3: long lines".)
- several entries between two frames are followed as their composed change; nothing is
  thrown away (`advance`), where before any second entry dropped every layout.
- first look at a line: O(n) reading, 1.3 ns/byte (it was 0.6: the scan also looks for cuts).
  **Doubt:** 0.6 s for a 500 MB line, on the UI thread, once. (Review 3 measured 689 ms;
  now about 100 ms, by scanning in parallel, still on the UI thread and still not bounded
  per frame: see "Review 3: long lines".)
- Enter inside a long line still builds both halves afresh (O(n)).

### D. Idle frame

`Frame` looks each visible line up once (`lrs`, on the stack) and every pass uses that; a
short line's layout is fetched once per frame; the caret pass reuses both. `CaretX` bisects
instead of walking the clusters.

### Measured (M4 Pro, fake shaper unless said; `TestZZReview2Cost`, medians)

| | before | after |
|---|---|---|
| idle frame, 1,000,000 lines of 2 KB | 26 µs | 23 µs |
| 5 MB line: keystroke + frame | 76 µs | 120-170 µs |
| 5 MB line: 2 cursors in the line | 2.9 ms | 0.19 ms |
| 5 MB line: 2 agent edits, then a frame | 2.9 ms | 0.14 ms |
| 50 MB line: 2 cursors / 2 agent edits | 29 / 28 ms | 0.18 / 0.14 ms |
| 500 MB line: keystroke + frame | 1.3 ms | 0.11 ms |
| 500 MB line: 2 cursors / 2 agent edits | 295 / 296 ms | 0.17 / 0.11 ms |
| 5 MB / 50 MB / 500 MB line, first frame | 3.0 / 29 / 289 ms | 8 / 69 / 683 ms |
| 200-line file: idle frame (`BenchmarkZZReview2SmallIdleFrame`) | 61 µs (review) | 23 µs |
| 5 MB CJK line, first frame, real shaper | 1.26 s | 23 ms |
| 1 MB CJK line, first frame, real shaper | 253 ms | 11 ms |
| 1 MB accented Latin line, first frame, real shaper | 258 ms | 6 ms |
| caret x, long line against whole line, real shaper | Devanagari 21 px off | identical, 9 kinds of text but Arabic (declared) |

A keystroke on a long line costs more than before (pieces are 2 to 3 KB, not 256 to 512
bytes, and 5 KB is re-read); it is far inside the 1 ms budget.

`cutScan.feed` and its helpers are `//go:norace`: they read an immutable string and the
scan's own state; instrumented, the race build spent 40 ns a byte there and could not hold the
review's 100 ms first-frame test. **Doubt:** it was the only such exemption in the package; review 3 added `shiftSpans` (three loops of additions over the layout's own slices) for the same reason.

`gofmt -l` still names `view/filestore/zz_review2_store_test.go` (the reviewer's file, in a
package this round may not touch); `view/zz_review2_perf_test.go` was reformatted by gofmt
(one blank line removed), nothing else in the review's tests was changed.

## Review 3: long lines (findings 2, 3)

### Cuts and caret stops are grapheme cluster boundaries, by one segmentation (R17)

**Was:** two places took "a rune boundary" when their local rule ran out. `snapCut` (an
arithmetic cut with no permitted place within 256 bytes) fell back to the first character
boundary; `lineText.window` (the text a caret stop is found in) gave up after 2 KB without two
characters that cannot join and started "on a mere rune boundary". Both are wrong for text in
which a boundary cannot be told from its two neighbours: a run of regional indicators pairs up
from its start, conjoining jamo join by pairs, a base with 20,000 marks has no boundary at
all. Flags were cut in two (10.5 px off, real shaper), and a caret stood inside a flag.

**Now there is no such fallback, in either place.**
- `certainBoundary(p, c)` (`cuts.go`) is the one test for "a boundary whatever stands
  around": it is false when either character attaches to any neighbour (asked of the
  segmenter), when both are regional indicators, and for Hangul it asks the segmenter about
  the pair. The comment there goes through the rules of UAX #29 one by one.
  `TestCertainBoundaryIsABoundary` checks it against the segmenter on 20,000 random strings
  of marks, joiners, flags, jamo, conjuncts, prepended marks and emoji.
- `safeStart` (every stop of a short line and of a piece) and `lineText.windowAt` (stops of a
  long line) start segmenting at the nearest certain boundary before the column and search
  for it as far back as it takes; `windowAt` also reaches forward until the cluster the column
  is in has ended. Cost: the length of the run of characters that can all join, which in
  ordinary text is a few bytes (and for CJK one character: it was the whole piece, see below).
- An arithmetic cut is a place of a class within 256 bytes (`snapCut`, which now reports
  "none" instead of inventing one), or else the first cluster boundary from its nominal place
  on, found by `lineText.clusterAt`: the same windows, the same segmenter (`rivo/uniseg`,
  through `clusterAround`) as the caret motions. `text/internal/grapheme` cannot be imported
  from `view` (internal to `text/`); the view's stops were uniseg's before and still are, so
  there is one source. **Doubt:** two segmenters in the module (the engine's and uniseg) can
  disagree on a future Unicode version; nothing compares them.
- A cluster longer than a piece is one piece, however long. The pieces whose nominal places
  it covers are empty; `nextPiece`, `prevPiece`, `lastPiece` and `pieceIn` skip them
  (`fullFwd`, `fullBack`), and the span remembers such clusters (`lspan.big`) so that each is
  segmented once, not once per piece.
- `spliceLong` keeps a looked-at piece across an edit only if the piece ends before the edit
  can reach it (`v.b <= limit`; before, only its nominal end was compared, which a cut moved
  far forward by a long cluster passes wrongly).
- `breakRows` segments a cluster once (it asked `SnapStop` for every shaper cluster inside
  it: quadratic in a long cluster).

Tests: the review's five (`zz_review3_long_cuts_test.go`, and the real shaper's
`TestZZReview3LongFlagRunCaretX`), `TestLongLineCutsOnlyAtClusterBoundaries` (seven kinds of
such text, wrap off and on, random edits by the human and another writer: pieces equal those
of the text laid out afresh, every piece starts at a boundary, the walk over pieces forward
and back is the line's text with no empty piece, no frame painted while something moved),
`TestLongLineTabsAndClustersCaretX` (real shaper: decomposed Hangul, flags in runs).

**Doubt:** cost in such text. A caret stop or a cut inside a run of regional indicators costs
the run's length from its start (parity is not local): 25 ms a step in the test's 40 KB run of
flags. One cluster of many kilobytes is shaped and segmented whole: a 10 KB cluster costs
about 10 ms a frame, a megabyte-sized one is unusable. Both were fast and wrong before.
(Review 4: the caret stops next to such a cluster are now remembered, see "Review 4, C".)
**Doubt:** an empty piece counts an estimated row until it is looked at (then 0 rows would be
right; `ensure` gives it the one row of an empty layout): a wrapped line with a cluster of
several kilobytes may show an empty row after it.

### Tabs in a long line

**Was declared:** "tab stops count from the piece's start". **Was false as a bound:** nothing
said how far off; measured with a context-dependent test shaper, carets after a tab in a
later piece were up to 31 px (ASCII prose) and 58 px (mixed text) from the whole line's
layout: up to one tab width per tab since the piece's start.
**Now, without soft wrap:** a piece with a tab is laid out for the x it starts at
(`ShapeCache.LayoutPlainAt`, the phase is part of the cache key; pieces without a tab share
layouts as before), so its tabs go to the line's stops. When a piece to the left gets its
real width the phase changes and the piece is laid out again, inside the frame's settle loop.
Exact under the same condition as carets (text to the left plain ASCII, or laid out, or at
most 32 KB): `TestLongLineTabsGoToTheLinesStops` (0.05 px, fails at 31 px without the phase),
real shaper within 0.75 px. Further into unseen non-ASCII text a tab is off by the estimate's
error modulo the tab width, until that text has been seen.
**With soft wrap, still degraded and now stated exactly:** tab stops count from the start of
the piece (each piece is wrapped from a row start, and its rows may not depend on an
estimate), so a tab is up to one tab width (32 px at the default) narrower or wider than in
the unwrapped line. It goes away with rows that span pieces (W10).

### What an edit costs does not grow with what was seen (finding 3)

Measured on an M4 Pro with other agents' test runs loading the machine, fake shaper, medians;
"before" is the review's number.

| | before | after | budget |
|---|---|---|---|
| Enter + frame, 600,000-line file, after paging through it once | 15 ms (100 ms after 1M lines) | 0.063 ms (0.060 when just opened) | 1 ms |
| keystroke + frame, wrapped line of 10,000 CJK characters | 5.5 to 8 ms | 0.18 ms (English: 0.10) | 1 ms |
| keystroke + frame, 500 MB of prose in one line (187,664 spans), middle | 1.9 to 2.5 ms | 0.17 ms | 1 ms |
| the same at the line's start / end | 2.5 ms / - | 0.22 / 0.07 ms | 1 ms |
| first frame, one line of 5 / 50 / 500 MB | 8 / 69 / 689 ms | 2.2 / 12 / 100 ms | **not met**: one frame |

- **`Editor.lines` and `Editor.long` are bounded** (1,024 line texts, 64 long-line layouts;
  `lines.go`). They are keyed by line number, so an edit that adds or removes a line
  renumbers them, and that is now at most 1,024 texts and 64 layouts plus the long lines
  looked at since the last frame, whatever was looked at before. The text cache is emptied
  when full (a frame reads the lines in view again: microseconds). Of the long-line layouts
  the ones looked at longest ago go, those under 1 MB first, because a layout comes back by
  scanning its line; one looked at since the last frame ended never goes, so a tall window
  showing more than 64 long lines scans none twice (`TestLineCachesAreBounded`,
  `TestMoreLongLinesInViewThanTheBound`). **Doubt:** a command that touches very many long
  lines between two frames keeps all their layouts until the next long line is looked at in
  a later frame. **Doubt:** a 500 MB line scrolled away from, with 64 other lines of a
  megabyte or more looked at since, is scanned again when it comes back (100 ms).
- **`IsStop` no longer rescans.** `safeStart` walked back to two adjacent ASCII bytes, of
  which CJK has none, and segmented the piece from its start for every place between two
  wide characters. It now stops at the nearest certain boundary (above): one character back.
- **`spliceLong` copies nothing in the usual case.** A keystroke that leaves the number of
  spans as it was (300 of 300 at each of three places in the 500 MB measurement) replaces
  the spans it rewrites where they are, and what follows moves by three numbers: `off`, `x`
  and `row` get one addition each per later span. That is the only term that still grows
  with the line: 0.15 ms for 187,664 spans, 0.8 ns a span (`shiftSpans`, `//go:norace`: the race build takes 0.40 ms for the keystroke with it, 3.5 ms without). **Doubt:** it is still O(spans
  after the edit); a tree of sums would make it O(log n) and was not built (`off`, `x` and
  `row` are indexed directly all over `lines.go` and `wrap.go`, which another
  change is rewriting at the same time). **Doubt:** a keystroke that makes a cut appear or go
  copies the spans as before (about 2 ms at 500 MB of prose; it did not happen in 900
  measured keystrokes, and it is not what the median shows). `x` after such additions
  differs from a fresh sum in the last bits (1e-7 px per edit at 5e8 px).
- **First frame of a huge line: faster, not bounded.** `scanLine` scans a line of 2 MB or
  more in stretches, one goroutine each, and the UI thread waits for them. The cuts are those
  of one scan (`TestScanLineInStretchesEqualsOneScan`: nine kinds of text, 2, 3 and 5
  goroutines; a cut depends on 2*768+8 bytes before it and 768 after, so each stretch is
  scanned from 2*768+32 before to 768+16 past its end, the margins `spliceLong` already
  relies on). **Not done, and why:** R17 asks for work bounded per frame (estimate, then
  refine across frames). That needs a layout whose tail is not scanned yet: cuts and widths
  there are estimates that change when the scan arrives, under the caret and under edits,
  and every query (`pieceAt`, rows, `exactify`, `spliceLong`'s counts) has to know which
  part it is in. It touches the same row code the rows-across-pieces change is rewriting; it
  was not attempted in this round. 100 ms once for 500 MB, 12 ms for 50 MB, uses every core
  for that time. Enter inside a long line still builds both halves (O(n), now in parallel).
- **Doubt:** per-edit terms that still grow with something seen: none known in `view`; the
  row tree's own cost is O(log lines).

## Review 3, findings 5 and 6 (2026-11-20, ruling R17)

### Finding 6: the view asks the tree for its error

**Was:** every edit of the row tree was assigned back (`e.tree = e.tree.Splice(..)`), and
nobody asked `Err()`. A refused edit left a tree with other rows than the view painted, or
with other lines than the text, silently.

**Now** (`wrap.go`, `treeEdit`, `checkTree`, `resetTree`): no result of a tree edit is kept
without a look at its error. All five edits go through `treeEdit`, which keeps the tree from
before a refusal and records why (`wrapState.treeErr`). Two states follow, both shown in the
status strip in the warning colour for as long as they hold:
- *a row count was refused* (`SetWrap`): the tree is the sound layout from before, the line
  keeps its old count, `gen` does not move (so a frame comes to rest). "LAYOUT REFUSED, some
  rows are not as shown".
- *anything else was refused* (the row height, a splice, a reset): the tree is made again from
  the text; if that is refused too the editor holds that refusal, a tree without lines at the
  editor's row height. The frame then paints the background and the strip and nothing else:
  "CANNOT LAY OUT THIS TEXT, nothing is shown: rowtree: New: window taller than
  MaxTotalHeight". No row is invented.
`checkTree` runs at the start of every frame: it tries a refused tree again (the text or the
font may have changed) and clears a refused row count, which the frame raises again if it
still holds. Tests: the review's, `TestTreeRefusalIsAVisibleState` (keys, clicks, a drag and
scrolling while nothing is shown; the state ends when the text shrinks),
`TestRefusedRowCountShows`. A refusal does not count as a rebuild (`rebuilds` stays 0).
**Doubt:** while nothing is shown the text can still be edited, blind. Read-only would be
kinder; the strip is the only sign. **Doubt:** the only refusal reachable from the view today
is a font size in the tens of millions; `ErrTooManyLines` needs 2 GiB of newlines and is
tested in the tree only.

### Finding 5: the checker of R6 follows types and sees every number

**Was:** `positions_test.go` stopped at any type of another package that was not one of
thirteen, and knew integers only as Go's integer kinds. A place kept in a `rowtree.Anchor`, an
`atomic.Int64`, a `time.Duration` or a `[]float64` passed unlisted; `Editor.goals` was one.

**Now:** the walk goes into every type it meets, other packages' and unexported fields
included (aliases, generic arguments), and any numeric kind counts: integer, float, complex.
It stops at an interface, a function, and at a type in `notPlaces`: 22 types of other packages
of which no value is a place in the text (a colour, a lock, a moment, a font, a shaped string,
a file's identity), each with the reason; a stale entry fails. A type that can hold an offset if
someone puts one in (an atomic integer, a duration, the tree's `Pos`) is not on that list, so
its fields are judged one by one. 33 fields were newly flagged:
- **moved into `positions`:** `goals` and `goalsOK`, the sticky x per selection index (it is
  of one selection; `advance` drops it at every entry).
- **listed, a place-keyed structure outside `positions`:** `wrapState.tree` (rows by line
  number, kept in step by `spliceTree` inside `advance`, as `Editor.lines` and `Editor.long`
  already were).
- **listed with what they are:** 30 pixel, time and scale fields (`scrollX`, `lineH`,
  `wrapInfo.x0`, `Stats.build`, ...). `treeHeights` is transient.
**Doubt:** deny-by-default on floats makes the list long (93 entries); every entry is a
sentence someone wrote, not a check. A `px` type would let the compiler say it. **Doubt:** it
still judges fields, not closures or locals; and `notPlaces` is by type, so a `time.Time` or
a `port.Point` used to smuggle a line number would pass. **Doubt:** strings are not judged.

## Review 3: wrap (finding 4)

### A. A row laid out alone (lines with right-to-left script, W9)

**Was:** the rows of such a line were broken by the advances of the whole line's layout, in
which a tab is one blank (a line with right-to-left script is shaped whole and has no tab
stops, `layout.go`), and then each row was laid out as its own text by the ordinary rule: a
row whose own text held no right-to-left script got real tab stops, came out up to a tab
wider than it was measured, and ran past the wrap width where nothing can be scrolled to
(review 3: 192 px in a 178 px row).

**Now, two rules that hold for every such row, not for the case found:**
- *One function for line and row.* A row of a line with right-to-left script is laid out by
  `rowLayout`, which asks for the same layout the line gets whatever the row's own text holds
  (`tabsAreBlanks`): shaped whole, a tab one blank. The tab stops of a row are therefore those
  of its place in the line, which in such a line are none.
- *A row is measured as it is drawn.* `fitRows` lays each row out on its own and, while its
  text (less the blanks at its end) is wider than the row, ends it at an earlier place (the
  last place a row may end, else the last caret stop) and breaks the rest of the line again
  (`wrapInfo.resume`). So a row shaped apart that comes out wider than the same letters inside
  the line (other joining forms at its ends, another base direction) still fits; only a row of
  one cluster may be wider, as on every line. Cost: one layout per row, one more per row that
  had to shrink; such lines are at most 4,096 bytes.
Tests: the review's `TestZZReview3WrapMappingsRTL`; `TestRTLRowsFitAsTheyAreDrawn` (a shaper
whose first and last cluster of anything shaped together are half a cell wider; it fails
without `fitRows`).

**Doubt (W9, what is left):** each row still takes its own base direction, so a row of only
Latin words in a Hebrew paragraph starts at the left; the order of rows is logical, the order
inside a row is the shaper's for that row alone. A tab in a line with right-to-left script is
one blank wide, wrapped or not; it is not a tab stop. The pieces of a line past
`longLineBytes` go through the same two rules (`wrapPiece`), piece by piece.

### B. Rows of a long line run across its pieces (W10)

**Was:** each piece of a line past `longLineBytes` was wrapped from a row start, so every
piece ended in a short row: every 18 rows of English at 110 columns, every 5 of Devanagari.

**Now** (`wrap.go`, "The rows of a long line"). A piece is still broken on its own, but from
what the piece before it ended with (`pieceIn`): the x its last row's text reached, its last
character (whether a row may end between the two pieces is `breakBefore` of that and this
piece's first), and whether that last row has a place to end. `breakPiece` goes on in that
row. Three outcomes besides the plain one, each what `breakRows` does inside one layout:
the piece's first word does not fit and a row may end at the seam: the piece starts a row
(`fresh`); it does not fit, no row may end at the seam, but one may earlier in the row, in
the piece before: that piece's last row ends there and the word's start comes down with it
(`pull`, `lsub.pulled`); neither: the row ends before the first cluster that does not fit.
A piece counts the rows that START in it (none, if it fits whole into the carried row), so
the row numbering, the tree and `pRow` are as before; a row is one `rowRef` with a further
part per piece it runs into (`rowRef.more`), and caret x, hit testing, selection and
painting go part by part.

**Why this is the class and not the pictures.** The pieces form a chain from the line's
start: a piece is right if it was broken from what the piece before it, itself right, ended
with. That is checked, not assumed: every time a piece is asked for after anything changed
in its line (`longLayout.epoch`: an edit, a width, a piece broken anew), `chain` compares
the stored `in` of it and of the pieces up to 16 KB before it with what the piece before
now ends with, breaks again those that differ, and stops where they agree. So an edit
re-breaks its own piece and then only as far as rows really moved, among pieces somebody
looks at. `TestLongLineWrapsAsAShortLineWould`: ten kinds of text (the long-line kinds, and
words longer than a row and than a piece), three widths, with and without hanging indent:
after opening, after typing near the start, after another writer's insert and after a new
width, the row starts equal those of the brute-force model wrapping the whole line as one
text, and the tree's count is the model's. `TestRowsAcrossPiecesMapBothWays`: on rows of
several parts caret x rises with the column, a hit on a caret's x gives the caret, the
painted text is the line's in order. `TestRandomWrap`'s model wraps long lines as one text
too. Pictures: `wrap-long-prose*.png`, `wrap-long-devanagari*.png`, `wrap-long-cjk*.png`
looked at before and after: the short rows are gone, nothing else moved.

**Also fixed here, because it is in `breakRows`:** it asked `IsStop` for every place between
two wide characters, and `IsStop` segments from the last two adjacent ASCII bytes, of which
CJK has none: quadratic in the piece. The stops are now found going forward along the row.
`TestZZReview3LongWrappedCJKKeystrokeIsOverBudget`: 6.9 ms before, 0.16 ms after (English
0.10 ms, unchanged).

**Measured** (M4 Pro under load from other agents, fake shaper). `BenchmarkKeystroke`, wrap
off / on: ordinary line 0.054 / 0.052 ms, 10,000-character line 0.113 / 0.117 ms, a million
lines 0.058 / 0.060 ms; `BenchmarkWidthChange1M` 0.035 / 0.058 ms.
`TestLongLineCostDoesNotGrowWithTheLine` unchanged (7 to 13 KB read, 0.2 to 0.8 KB shaped
per keystroke). `TestLongWrappedKeystrokeDoesNotWrapTheLine`: ten keystrokes at the start
of a 4 MB wrapped line read under 96 KB each.

**Limits, stated.**
- **Doubt: seams.** Reaching a piece none of whose 16 KB before it was ever wrapped (a jump
  deep into a line longer than that: cmd-End, a search hit, a click in the scroll bar to
  come) cannot wait for megabytes: the chain starts 16 KB before it with a piece that starts
  a row whatever precedes it (`lsub.seam`), and that piece keeps doing so until the width or
  its text changes, so that rows in view never move because a piece above was wrapped later.
  There the old short row is back: one per jump, and one per 16 KB when scrolling upwards
  from a jump through text never seen. A line of up to 16 KB, and any line read from its
  top, has none. A later pass over the line (or an idle task) could remove them; not built.
  (Review 4 found "read from its top" false after a jump; fixed, see "Review 4, B".)
- **Doubt: staleness beyond 16 KB.** The check looks 16 KB back. After an edit further up
  than that which nobody has looked at since, the rows in view are those from before the
  edit (consistent with each other, no short row), until the view passes the edit; then they
  are broken again, which moves rows in view once.
- **Doubt: a word across three pieces.** `pull` reaches one piece back. A row that covers a
  whole piece and parts of both neighbours needs a row of more than 768 bytes; if in that
  case the place to end the row lies two pieces back, the row ends before the first cluster
  that does not fit instead.
- **Doubt:** the piece before a pulled row keeps the early end if the piece after it was
  edited and has not been looked at since (its last row is then one early until it is).
- Tabs: a piece's tab stops still count from the piece's start, so a tab in a long line is
  not as wide as in the same text as a short line, and the equality above is tested without
  tabs. Right-to-left: a piece with such script neither goes on in a row nor is gone on
  from (A applies to it); around it the short row remains.
- The parts of one row are each placed on a whole device pixel (`snapPx`), so at a seam two
  glyphs can be up to half a device pixel closer or further apart than inside a piece.

## Review 3: input method (finding 1, rulings R7 and R17)

**Was.** Two beliefs about the platform, both wrong. (1) "The platform's text is ours": after
every answer and every edit the editor stamped its own text as what the platform had seen.
With several cursors that is false from the first key on: the platform believes one letter
was typed, the editor typed three. (2) "A selection call is a request": Gio follows every
edit with a selection event that only repeats what Gio itself believes, and `SetSelection`
replaced the whole selection set with it, so multi-cursor typing collapsed to one cursor at
the first letter in the real window. And `suspend` found the other cursors' letters by
reading the editor's latest log entry and gave up silently when it did not look as expected
(another writer's entry in between, touching selections, a letter typed over itself).

**Now: the platform's picture is a thing the editor keeps** (`positions.plat`, `ime.go`).
- `plat.sel`: the selection the platform believes, in its own offsets: the editor's last
  report, or where the platform's own last edit left its caret. It stands for the main
  selection. `SetSelection` equal to it is an echo and does nothing at all. An edit of exactly
  that range is plain typing at the main selection, wherever that is by now. Only a selection
  that differs is a request: inside the marked text it moves the main caret and the suspended
  cursors stay; anywhere else the platform chose a selection and it becomes the only one.
- `plat.diff`: the ranges where the two texts differ, with what the platform believes is
  there. They are positions, moved by `advance` (`platFollow`). Every offset the platform
  hands in goes through them (`platRune`), every answer is given through them (`toPlat`,
  `TextForRange`, `Len`).
- A report (`Selection`) while nothing is composed tells the truth and empties the list. While
  a composition is open the editor answers **in the platform's picture**. This is not
  cosmetic: Gio compares what a frame reports with what it believes and, on any difference in
  the selection or the surrounding text, discards the input method's composition
  (`shouldCancelComposition`). With the first letter at three cursors the report always
  differed, so composing with several cursors could not work in the real window even with the
  echo fixed. Found by reading Gio and confirmed by the rig below (with truthful reports it
  counts three discarded compositions and the text is `aakか漢漢字`).
- What a keystroke typed at each cursor is noted when it is typed (`typedBy`: a caret that
  stands behind the typed text), not looked up at the mark. `suspend` has no way to fail: a
  cursor at which the keystroke typed nothing (a modal layer took the key) waits as it is and
  gets the committed text at its place. The one branch that cannot be reached (the selection
  refusing its own ranges) sets a message.
- A platform edit of exactly what the last keystroke typed at the main cursor (the
  press-and-hold accent popup: `e` becomes `é`) is that keystroke corrected and is done at
  every cursor it typed at. It replaces the rule review 2 deleted ("N bytes before each
  caret") with ranges that are known.
- `Set.Map` lets a range touching replaced text take the replacement in; a suspended range
  right beside the marked text swallowed the composition and the main cursor. The input
  method's own edit now maps suspended ranges without growth
  (`TestZZReview3IMEAdjacentSelections`).

**The test model is the platform (R17).** `backend/giosurface/imetrace.go` records every
`port.TextInputClient` call the backend makes, with the answers; `DT_IME_TRACE=file` records a
real session in the window. `backend/giosurface/ime_gio_test.go` runs this package's real
frame code (`surface.build`, split out of `frame`) on Gio's real `input.Router`, with Gio's
editor state and cancel rule copied verbatim (`gio_ime_copy_test.go`, compared with the module
cache on every run) and Gio's macOS entry points (`gio_setMarkedText`, `gio_insertText`,
`gio_unmarkText`, `EditorStateChanged`, the `callbacks`) transcribed and pinned by SHA-256 of
their source. 14 scenarios (typing, two keys in one frame, composing with the main cursor first
and last, commit followed by the next composition in one frame, cancel, unmark, dead key,
accent popup, text outside the basic plane) are checked for their outcome, for **zero
discarded compositions**, and against the traces in `view/testdata/imetrace`, which
`view/ime_trace_test.go` replays call by call, requiring every recorded answer.

- **Doubt:** nothing here was recorded from a keyboard. Which entry point AppKit calls for a
  key is written in the scenarios from the NSTextInputClient contract. The first real session
  should be run with `DT_IME_TRACE` and its trace added as `real-*.trace`.
- **Doubt (closed in review 4, see "Review 4, A"):** on cancel the suspended cursors lose
  what they hold, and a selection the first key replaced there is not put back (the main
  cursor's is not either: the platform deleted it). One undo restores all of it.
- **Doubt:** the others still show the first letter while the main one shows kana (R7 as read
  in review 2; the reviews' tests fix that reading).
- **Doubt:** when the input layer changes the number of cursors on a typed key, nothing is
  noted; the platform's picture is then wrong until the next frame's report, and a
  composition begun in that very frame marks by plain offsets.
- **Doubt:** the echo rule trusts that a selection equal to the platform's belief is never
  meant as a request. A platform that re-sends an old selection to move the caret back there
  after the editor moved it by a command, within one frame, would be ignored.
- Doubt 4 of "Text and positions" (a writer between two input-method edits of one batch)
  stands.

## Review 4 (fix round 4, rulings R6, R7, R17, R21)

### A. What a suspended cursor receives: one rule, of slots (findings 1, 2, 6)

**Was.** What the other cursors got was decided by their selection ranges at the close
(`distribute`): each suspended range was replaced by the committed text, or by nothing on
cancel. Three failures of one kind: (2) a range over a composed character that joins the
cluster before it (a jamo, a combining mark, the second regional indicator) is no pair of
caret stops, so the selection's own rule (`snapSelection`) collapsed it to a caret after the
cluster and the commit inserted the text there, beside the first copy; (6) on cancel a
selection the first key had replaced stayed deleted; (1) an agent's edit during the
composition was reported to Gio at once, Gio found its picture contradicted and discarded
the composition, and the stray first letter stayed at every cursor.

**Now** (`ime.go`, "What every cursor receives"). At the mark every cursor gets a slot
(`positions.susp`): the bytes the composition's first keystroke typed there (or its own
range, if it typed nothing), and `orig`, what was there before that keystroke; the main
cursor's slot is the marked range and its `orig` what the keystroke replaced. Slots are
positions: `advance` carries them through every entry, the editor's own and anyone else's,
and they never grow (`slotsFollow`), so another writer's text beside one is never taken in.
At the close the main cursor has gone from `orig` to the marked text; every other slot is
replaced whole, by the marked text on commit and by its own `orig` on cancel (and, with
several cursors, the main cursor's `orig` is put back where its marked text was); the
cursors are carets after a committed text, ranges over a restored one (`closeWith`, one
transaction in the composition's undo group). Slots are byte ranges, not caret stops, so a
character that joins the cluster before it is replaced, not snapped away; the selection's
suspended ranges are only what is drawn. Nothing else decides what a cursor receives.

**Re-based across other writers' edits.** While a composition with several cursors is open,
another writer's entry becomes a difference of the platform's picture (`platForeign`): the
range it wrote and what the platform still believes there (the text from before, merged with
any difference it touches). The reports stay in the platform's picture, so Gio's comparison
holds and it discards nothing. Offsets Gio hands in before the next report reach that edit
through the log (`imeRange`), not through the new difference (`platDiff.fresh`). The first
truthful report after the close tells Gio the other writer's text.

Tests: the review's three (`zz_review4_ime_test.go`), `TestIMEForeignEditWhileComposingAnywhere`
(an agent's insert at eleven places, before, between and beside the slots, main first and
last, commit and cancel, through Gio's router: right text, three cursors, no composition
discarded while composed), `TestIMEJoiningCompositionCancelled`; the 14 recorded traces
replay unchanged.

**Doubt: one cursor.** Two rules stop at one cursor. (a) Cancel over a selection with one
cursor leaves it deleted, as the platform did and macOS text views do; the random editing
test's model holds that (`TestReview1RandomEditing`), and R7 speaks of several cursors. (b)
Another writer's edit is hidden from the platform only with several cursors: with one,
`TestIMEComposition` holds `MarkedRange` to the editor's offsets after an agent's insert, and
answers must agree with each other (`TestZZReview2IMESecondaryCursorsAndAnotherWriter` feeds
`MarkedRange` back as offsets). So with one cursor an agent's edit elsewhere still makes Gio
discard the composition (the marked text stays as typed, the candidate window closes). Fixing
it means changing what `TestIMEComposition` asks; not done without a ruling.
**Doubt:** after a cancel with another writer's edit pending, the first truthful report makes
Gio discard its composition, which is empty by then (no effect seen; counted in the rig).
**Doubt:** a slot whose text another writer deleted receives the committed text at the place
it collapsed to; two slots another writer's edit put in one place give one cursor.

### B. Per-piece properties that are the line's (findings 3, 4)

Looked for every property a piece of a long line decides from its own text that the short
line decides from the whole line. Two:
- **Right-to-left script** (finding 3): a tab in a line with such script is one blank (A of
  "Review 3: wrap"); a piece without Hebrew of such a line put its tabs on stops
  (`hasRTL(piece)`). Now the line counts its right-to-left characters (`longLayout.rtl`, counted
  by the scan as `cutMark.rtl`, kept exact through every edit by what the edit read in and
  `longEdit.gone`), and `layoutOf` lays a piece with a tab out with `tabsAreBlanks` whenever
  the line has any. Tests: the review's, `TestLongLineRTLIsOfTheLine` (the last Hebrew letter
  deleted: stops again; one typed: blanks again). What stays per piece, by design: a piece
  with such script is drawn row by row (W9) and neither goes on in a row nor is gone on from.
- **Whether the chain reaches the line's start** (finding 4): a seam piece (a chain started
  16 KB before a jump) stayed a row start for good, so a line read from its top after a jump
  kept the jump's short row. A piece now knows whether its chain reaches the line's start
  (`lsub.top`: the first piece, and a piece wrapped on from one that does); when the piece
  before a seam is such a piece, the seam goes and the piece is wrapped on (`chain`). Scrolling
  up from a jump still keeps seams (rows in view never move because a piece above was wrapped
  later); reading down from the top removes them. Test: the review's.

### C. One huge cluster next to the caret (finding 5)

**Was:** the caret's stops next to a cluster of a base and 20,000 marks were found by
segmenting the whole cluster, several times a keystroke (snapping the selection, its x, the
motion): typing after a 40 / 160 KB cluster 5.6 / 7.4 ms, right+left across it 3.6 / 14 ms.
**Now** (`bigcluster.go`): a cluster of 1 KB or more whose ends `windowAt` searched for is
remembered as a position (`positions.big`, at most 8), moved by `advance` (`bigFollow`) and
asked first by `snap`, `nextStop`, `prevStop` and `clusterAt`. It stays exactly true or goes:
an edit inside it or over an end drops it; an edit at an end or before it marks that end,
which is checked against the text of now on the next question (`endHolds`: a line end, a
certain boundary, or an ASCII neighbour that no UAX #29 rule joins to it). Measured (fake
shaper, M4 Pro under other agents' load), 10 / 40 / 160 KB cluster: typing after it 0.13 /
0.14 / 0.15 ms, right+left 0.03 ms each. Test: the review's, and
`TestKnownClustersAnswerAsTheSegmenter` (40 seeds of edits of marks, joiners, prepended marks,
regional indicators, jamo, conjuncts, emoji, line breaks at, before, inside and after the
cluster: every answer equals segmenting afresh). **Doubt:** the first question next to such a
cluster still costs its length (it is found once); shaping it is the shaper's cost, once per
text of its piece. A run of regional indicators is many clusters and is not helped (25 ms a
step at 40 KB, as before).

### D. RowAt when no line has a row (finding 7, R21)

The view never gives a line fewer than one row (`setRows`); a block hiding every line would
leave no row for `RowAt` to name. `heights()`, through which every caller turns a y into a row,
now keeps one (`keepARow`): if the tree has lines but no row, the first line gets its row
back, under the block. A tree without lines is the refused state and stays.
**Doubt:** it changes the tree in a read, and a widget meant to hide everything shows one row.

### E. The R6 checker judges package variables' numbers (finding 8)

A package variable of any numeric kind (an integer, a float, an array or atomic of them, a
map holding them) now has to be listed as `"var name"` in the allow-list, like a field. Six
are listed (character tables and two settle durations).

## Memory, 2026-11-20

**Observed:** `kgz -bare -spin view/editor.go` at 1.2 GB resident after 8 s. Reproduced offscreen
(no window) at the window's size, 1100x800 at scale 2, frames built and submitted to Metal
without read-back: `backend/giosurface/zz_memory_test.go` (`DT_MEM=1`, `DT_MEM_SYS=1`,
`DT_MEM_FRAMES`, `DT_MEM_NOGPU`, `DT_MEM_PROF`), heap profiles with `runtime/pprof`.

| | Go heap in use | Go Sys | RSS |
|---|---|---|---|
| system fonts, surface made, before any frame | 610 MB | 745 MB | 1,003 MB |
| system fonts, 600 frames | 644 MB | 804 MB | 1,068 MB |
| `-nosysfonts`, frame 10 / 1,200 / 4,800 | 12 / 56 / 58 MB | 35 / 113 / 121 MB | 55 / 134 / 143 MB |

RSS minus Go Sys (memory Go did not allocate: Metal driver, Gio's GPU side, mapped files) is
about 20 MB without system fonts, so the GPU and Gio's GPU caches are not the problem.

**Cause 1, fixed cost (about 900 of the 1,200 MB): the eagerly loaded fallback fonts**
(`emoji_darwin.go`, `emojiFaces`). go-text's loader copies every table it parses onto the Go
heap (`opentype.(*Loader).findTableBuffer`: `ReadAt` into a fresh buffer), so mapping the files
saves nothing: the mapping is read through once (and stays resident, about 260 MB of RSS),
and the copy is kept as well. The comment there ("only the glyphs actually drawn are paged
in") is wrong. Per file (heap / RSS added): Apple Color Emoji.ttc 388 / 584 MB (two faces in
the collection, each with its own 194 MB copy of the `sbix` table), Hiragino Sans GB 51 / 70,
Arial Unicode 46 / 66, SFNS 33 / 77, the ~100 Noto and Sangam files together about 70 / 80.
Measured fixes (`TestMemoryEmojiOneFace`): unmapping right after parsing frees the mapping's
RSS (592 -> 409 MB for the emoji file alone; a face still shapes and draws its bitmap with
the mapping gone); keeping one emoji face halves the heap copy. A freed Go heap is not given
back to macOS promptly (`FreeOSMemory` did not lower RSS), so what helps is never parsing,
not parsing and dropping.

**Cause 2, bounded growth (about 45 MB heap, 90 MB RSS, flat after ~1,200 frames): the status
bar's frame stats.** `paintStatus` draws `e.stats.String()`, a new string every frame;
`renderer.Glyphs` hands each run to `text.Shaper.Shape`, whose glyph-path LRU (1,000 entries,
keyed on the glyph run) keeps a fresh outline path per distinct run (`clip.Path.QuadTo`).
Not a leak: it stops at the LRU's size. It also evicts real text's paths, so the spinning
measurement measures a cold path cache. Applies to any changing text (a clock, a counter),
and to the `-demo` window, which builds its renderer the same way (same fallback faces, one
load per process).

**Suggested fixes.** (1) Load the fallback faces lazily: none until a run has a rune the Go
fonts lack; emoji only for a cluster with emoji presentation (the check `ShapeLine` already
makes), through a second `text.Shaper` built on first use; for the emoji collection parse
only face 0 (`opentype.NewLoaders` + `font.NewFont`, wrapped in a `giofont.Face`, ~15 lines);
munmap every file right after parsing (3 lines, takes ~260 MB off now). About 80 lines in
`backend/giosurface`; brings a code file with no fallback glyphs to roughly 80 MB.
(2) Draw changing digits so runs repeat: the stats in fixed fields, one `Glyphs` call per
digit cell, or no path caching for runs the view marks volatile; ~20 lines.
Pins: `TestZZMemorySystemFontsFixedCost` (heap <= 150 MB, RSS <= 250 MB; now 613 / 1,018) and
`TestZZMemoryStatusLineChurn` (growth <= 8 MB over 1,400 frames; now 42 MB), both failing.
**Doubt:** whether go-text keeps any slice of the source for fonts other than the emoji one
was not checked file by file; the unmap must be tested by drawing from each fallback file.

**Fixed, 2026-11-20** (both pins pass). (1) `backend/giosurface/fallback.go`: no fallback
file is parsed until a line to be shaped has a rune the Go fonts lack (then only the first
file in `fallbackPaths` whose character map has it; cmaps of all files are read once, on the
first such rune) or an emoji-presentation cluster (then the emoji file). The shaper is
rebuilt with the files loaded so far; a shaped line keeps the shaper that made it
(`gioGlyphs.sh`, glyph ids name its faces). Files are read through the descriptor and closed,
never mapped; of Apple Color Emoji only face 0 is parsed. The doubt above is settled by
`TestFallbackFilesDrawAfterClose`: all 178 faces of all fallback files shape, outline and
rasterise a glyph after their file is closed (go-text's `Font` keeps no loader). (2) The
view draws the frame stats with `volatileGlyphs`: one `Glyphs` call per digit and per run of
other characters, so the runs repeat. Measured offscreen (`DT_MEM=1 DT_MEM_SYS=1`, same
machine, same day):

| system fonts, `view/editor.go` spinning | RSS before | RSS after | heap before | heap after |
|---|---|---|---|---|
| surface made | 1,002 MB | 88 MB | 610 MB | 8 MB |
| frame 600 | 1,061 MB | 94 MB | 645 MB | 17 MB |
| frame 2,400 | 1,389 MB | 94 MB | 671 MB | 20 MB |

Without system fonts the heap still grows about 5 MB over the first 2,400 frames and is flat
after (16.7 -> 16.9 MB from 2,400 to 4,800). **Doubt:** which rune a fallback file is loaded
for is decided by our cmap scan, first file in order; Gio picks among the loaded faces by its
own rules, so a rune that two files have may draw from a different file than when all were
loaded. Text with emoji now costs the emoji face (about 200 MB heap) when the first emoji
appears.

Under the race detector (fix-timing, 2026-11-21) the two giosurface pins
(`TestZZMemorySystemFontsFixedCost`, `TestHostFaceFixedCost`) keep the 150 MB heap bound and the
host face's "no fallback file parsed" check, and log instead of holding the 250 MB RSS bound:
the detector's shadow memory is resident (311-316 MB against 106-108 MB without it) while the
Go heap is the same (12-13 MB either way). The bound itself is unchanged; it is held in every
run without -race (scripts/check full).

## Triple click (2026-11-20)

A triple click selects the line **with** its line ending; the caret (head) is at the start of
the next line. Intended, as in VS Code, Sublime and Xcode: cut or delete removes the whole
line, a drag by lines joins whole lines. Do not "fix" it (`pointer.go`, `unitAt`;
`TestTripleClickTakesLineEnding`). The last line, having no ending, ends at the text's end.

## Drag autoscroll at the top and bottom (2026-11-20)

**Was:** a drag selection scrolled sideways at the left and right edges (the caret reveal) but
not at the top or bottom: the pointer's row was clamped to the edge row, and with no pointer
event nothing moved. **Now** (`pointer.go`, `edgeScroll`): while the button is held and the
pointer is at or past the top or bottom of the text area, each frame scrolls by rate x time
since the last tick, rate = 8 + 0.25 per px past the edge lines/s (the step is capped at
100 ms), then extends the range to the row at that edge. The clock is `FrameInfo.Now` and the
next tick is `Host.InvalidateAt`, so tests advance time by building frames (no timer, no
wall clock). Release or a pointer back inside stops it. The tick does not reveal the caret:
the edge row may be cut, and revealing it scrolled a whole row per frame whatever the rate.
A wheel during a drag extends the range to the row now under the still pointer; in the
workspace the wheel goes to the pane being dragged in (`ui/frame.go`). Tests:
`view/edgescroll_test.go`, `ui/edgescroll_test.go`.

## Focus at startup with two views (2026-11-20, giosurface)

The spike's FAIL: Gio grants the first frame's `key.FocusCmd` whatever the first responder,
so with two views in one host window both believed they had the keyboard. `giosurface` now
tells the client focused only when Gio's key focus is on its tag **and** the platform's last
`app.ConfigEvent` said `Focused` (on macOS: the view is first responder of the key window);
until the platform says anything, Gio's word alone (a standalone window, the rigs). Test:
`backend/giosurface/focus_test.go`, two surfaces with their own routers. **Doubt:** not run
in the real embed (no windows in this round): if AppKit does not send `resignFirstResponder`
when the spike moves Gio's view out of its own (never shown) window, both views could still
carry `Focused` from Gio's `makeFirstResponder` at creation. The spike's self-test answers it.
## Composite view, windows, marks, tokens (2026-11-20; note 12 and its Revision)

### L1. `List` hosts windowed editors; `Editor` is not split
A composite source is painted by `view.List` (list.go): it owns the scroll position, focus, the
input-method client and the header rows, and gives each materialised text item an embedded,
windowed `Editor` on the item's own document. Text rows of a file tab and of an excerpt go
through the same `Editor.Frame`. Note 12 §3 wanted `Editor` itself to become a list of windows;
that rewrite of every `e.` in the package would have collided with two builders working in
`view/` at the same time, and this is additive (list.go, liststyle.go, window.go, marks.go; a
dozen lines in editor.go, state.go, wrap.go). **Doubt**: the cost is one `Editor` per item in
view (LRU 64) and no selection across items; it is the thing to attack first.

### L2. A window is derived, and lives in `positions`
`Editor.Window(snap)` is asked in `advance` for every snapshot (syncWindow); the answer
(`positions.win`: first and last line, row blocks) is of that revision like every other place.
Carets are clamped in `snapOff`, own edits checked in `commit` (inWindow), nothing else knows.
Rows outside the window keep their place in the row tree (no zero-row trick); the frame simply
does not paint them and the List sizes the item by `winSpan`. Row blocks are `rowtree` blocks,
reconciled by key (syncBlocks) and re-added after a tree reset.

### L3. Own edits keep the first line and move the last
After the reader's own entry (and only when it is the single step of that advance) `OwnEdit` is
told `first, last+delta`. When another writer's entry lands in the same advance the counts are
left alone: a line typed at the window's edge at that very moment can fall outside. **Doubt.**
Closed 2026-11-21 (multibuffer step 3): in an advance of several entries the reader's own text
is carried to the head (`ownAt` in `advance`) and the window, as its counts make it, grows to its
lines (`ownInWindow`); another writer's text in the same advance still only pushes context out.
`Window.Above` (the lines of a clipped window the item above shows) makes `OwnEdit`'s first line
the window's own; `Window.Hide` is a window with no line (only its note rows, `RowBlock.Note`).
Test: `TestOwnEditRacedStaysInWindow`, `TestWindowHideAboveNote`.

### L4. Undo is not window-checked
`edit.undo` goes through the history, not `commit`, so cmd-Z in an excerpt can change lines the
excerpt does not show (note 12 §4's refusal is not built). The caret is clamped afterwards.

### L5. Gutter marks use the gutter's left padding
`Editor.Marks` draws in the 1.5 character cells left of the line numbers, so adding the first
mark moves no text and no existing test. Two marks on a line overlap by half. Shapes carry the
state (`decor.MarkShape`), colour only repeats it. A press anywhere in the line's gutter cell
hits the mark (`MarkAt`): a touch-sized target. There is no touch event in `port` yet.

### L6. Token colours never enter a layout
`markOpts.Syntax` (view/syntax) is asked once a frame; runs are split by token spans at paint.
Lines an edit since the scan touched fall back to `HighlightLine` until the next scan lands
(frameTok.lineShift). Row blocks (removed lines) are fragments and keep the stand-in.
Go names (2026-12-01): goscan classes each name as Type, Func or Field by the one file's syntax
(go/parser with AllErrors). When the file does not parse, names the parser did not reach (a broken
package clause, a skipped region) get only the per-line rules, as the stand-in HighlightLine does
(func/type before, "(" after, "." before): the scanner never guesses a type, so those show no type
colour rather than a wrong one. Over goscan.ClassBytes (192 KiB) there are no name classes, only
the lexical scan: dense valid Go at 1 MiB took 55-64 ms classed and tripped SlowScan's colours-off;
at the cap the worst measured is ~14 ms classed, 1 MiB lexical ~16 ms. T(x) is a call (Func) unless T is predeclared;
pkg.X is a field unless called or in a type position. Theme Func and Field, unset, derive from
the theme's Number and Keyword over Text (Theme.names), so a host's older palette still matches.

### L7. Style tokens
Everything the List draws takes its size, font and colour from `ListStyle` (lengths are `Px`);
(Superseded by L12: the list's tokens are made of the theme, `Theme.ListStyle`.)
`DefaultListStyle` is an interim look awaiting the design lead. `UIFamily` is "Helvetica Neue":
a backend without it falls back silently. **Doubt**: no font memory or measurement of that.

### L8. The 3% gate (note 12 I33), measured 2026-11-20
Baseline b200222 against this commit, six alternated runs each, M-series laptop under some load
(other agents' jobs): see the table below. Recorded per the attack's T2: later commits are to be
gated against b200222, not against their parent.

| Benchmark | base ns/op (median, min) | head ns/op (median, min) | median | min | allocs base → head |
|---|---|---|---|---|---|
| `Keystroke/line10k/wrap=false` | 322994, 167702 | 231088, 175305 | -28.5% | +4.5% | 360 → 361 |
| `Keystroke/line10k/wrap=true` | 300024, 158748 | 203946, 159323 | -32.0% | +0.4% | 312 → 313 |
| `Keystroke/lines1M/wrap=false` | 114578, 89133 | 97301, 87576 | -15.1% | -1.7% | 197 → 198 |
| `Keystroke/lines1M/wrap=true` | 115822, 88378 | 94145, 87195 | -18.7% | -1.3% | 194 → 195 |
| `Keystroke/typical/wrap=false` | 121175, 82330 | 89115, 80943 | -26.5% | -1.7% | 185 → 186 |
| `Keystroke/typical/wrap=true` | 118839, 81246 | 95282, 82367 | -19.8% | +1.4% | 182 → 183 |
| `WidthChange1M/seen=false` | 52994, 44756 | 47876, 45220 | -9.7% | +1.0% | 112 → 112 |
| `WidthChange1M/seen=true` | 76818, 71427 | 77611, 71531 | +1.0% | +0.1% | 115 → 115 |
| `WrapOff1M` | 45523804, 39917077 | 65900668, 40502409 | +44.8% | +1.5% | 47 → 47 |
| `ZZReview2SmallIdleFrame` | 40004, 36362 | 50053, 36586 | +25.1% | +0.6% | 51 → 51 |
| `ZZReview2SmallKeystroke` | 97054, 84338 | 122564, 84505 | +26.3% | +0.2% | 139 → 140 |
| `ZZReview2SmallKeystrokeNoFrame` | 47290, 44089 | 61462, 44304 | +30.0% | +0.5% | 62 → 63 |

The machine was not quiet: medians move by 30% in both directions between identical runs, so
the best of six is the number to read. Best of six: every benchmark within +1.5% of the
baseline except `Keystroke/line10k/wrap=false` at +4.5% (its median is 28% *faster*: noise).
The allocs column is from before one fix: `commit` called `cs.Edits()` for the window check on
every edit; it now does so only for a windowed editor, and allocs/op equal the baseline on all
twelve (re-measured). **Doubt**: I33 is met on allocations; on time it is met within noise but
not shown cleanly. Run the six benchmarks again, alternated with b200222, on a quiet machine before trusting 3%.


### Not built (so nobody assumes it)
Spans and copy across items; sticky file header; context growth; find across items; a Fenwick
heights index (heights are walked from the anchor; `scrollTo` walks items); horizontal scroll in
the List (wrap is on); `Seen` (I32); row blocks are not selectable.

### L9. After the merge of `editor` (d99c3c2 and later), 2026-11-20
- **Drag autoscroll in a List** (`List.edgeTick`, `dragExtend`): the same rates and frame clock
  as `Editor.edgeScrollTick`; an embedded editor skips its own tick (it never scrolls itself)
  and the List scrolls and then extends the range in the item the drag began in. A drag does
  not leave its item. A windowed editor that is not embedded uses the editor's own tick.
- **Header rows carry structure, not look**: cell roles are `CellReason`, `CellSuspicion`,
  `CellProof` (were Pill/Warn); a lane row has `Done`, `Lapsed`, `Total` as numbers; every row
  and text of an item names its head in `Item.Card`. `ListStyle` alone decides whether those are
  drawn as pills, tags, a progress bar or a card. Today's drawing is unchanged and interim.
  A right margin for comments is not built: comments in an excerpt are gutter marks only.
- The key-hint strip and the status line are designed out (the front): not touched further.

### L10. Boxes under lines (ruling R33), 2026-11-20
- **`Editor.Boxes` / `Box` (`box.go`)**: a pane's block under a line. The view asks once a
  frame for every box of the snapshot (also those out of view: they have height), keeps one
  row-tree block per key (`syncBoxes`, order after the owned rows of `window.go`), calls
  `Paint` inside the text clip for the boxes in view, and refuses a caret there
  (`pointer`, `BoxAt`). It knows nothing of what is in a box. `List.Boxes` hands the hook to
  each item's editor; `winSpan` counts boxes under shown lines; `List.Frame` syncs an item's
  boxes before it asks its height, so an opened box is in the same frame's layout.
- **The scroll anchor may rest inside the blocks under its row** (`restsAt`, `setScrollU`,
  `normalizeScroll`). Before, `dy` was clamped to the row, so a wheel step that landed in a
  block under a line was thrown back to the row: a block taller than one step could not be
  scrolled past. `Heights` has no word for "block"; `RowAt` of a y inside one names row 0 of
  its line, so the test is "RowAt of the place names the anchor row". `maxScroll` lets blocks
  under the last line scroll up to their last row's worth. This holds for the owned rows of
  windowed editors too. **Doubt:** blocks *above* a line still cannot hold the view's top (a y
  inside one snaps to the line's row, forwards); nothing puts tall blocks above a line today.
- **`Flow`**: read-only text for a box, a private `Document` and an embedded `Editor` with
  wrap on, one text colour, no caret, no events. Chosen over a second wrap-and-paint routine:
  breaking rows (`breakRows`, `fitRows` for right-to-left rows, CJK breaks) is the editor's
  and stays in one place. `Height` lays every row out once per text, width and scale; `Paint`
  draws the rows in view only. **Doubt:** a buffer and an editor per shown text is heavy for a
  label; the workspace keeps them only for open boxes and lets go of them two frames after.
- **`RevealBox`** scrolls a box into view but never past the last row of its line; it is not
  used when a box is merely opened (R33: the line pointed at does not move).
  When the box is not in view and rows wrap, `showBox` measures the view's worth of rows above it
  and places it again (2026-12-14, t3/box-reveal-settles; from the line's start for a box above
  its line, whose own rows are under it). A box already in view is not measured for: nothing
  moves, the scrollbar included, and a key typed into a box in view lays nothing out (round 2).
  Wrapped rows are counted short until measured, so a box far
  below rows not laid out yet was placed short and ended under the view (a comment box on a line of
  a long Markdown file opened off screen). `measureUp` from the box's line is what a scroll by hand
  does for the rows it goes to (`scrollBy`). The ask still ends in the frame that knows the box's
  place. A first form kept the ask alive until the box was found in view; round 1 showed it never
  ends for a box that cannot be in view and then undoes the person's scrolls; dropped.
- `positions_test.go` allow-list: `Box.At` is a byte of the frame's snapshot, read in that
  frame only.

### L11. The pane fix (2026-11-20): marks, the reader's row, resting above a row

- **Each gutter mark is a target** (`paintMarks`, `MarkAt`, `MarkPoint`). One mark on a line
  has the line's whole gutter cell, as before; several share it, each with the part around
  itself. Before, the first mark's target was the whole cell and the others could not be
  pressed.
- **`List.Marks` and `List.Boxes` are told the item** that asks, so a pane can put what belongs
  to a line shown by two items in one of them.
- **The reader's row holds over a change of the source** (`listHold`, `holdRow`, `applyHold`).
  When `List.take` sees another snapshot it notes the row under the pointer (or, with the
  pointer elsewhere, the first row wholly in view) as a stamped place and its y; the next frame
  scrolls so that it is there again. The anchor (the row cut by the top edge) is not enough:
  rows that appear between it and the row being read push that row down. `List.ReaderRow`
  says which item that is; `List.Painted` is the snapshot the last frame painted, for a pane
  that must know what a press was aimed at. `listHold.at` is a `buffer.Stamped` outside
  `positions` (allow-listed): it is the List's, lives for one change, and is only ever resolved
  through the buffer.
- **The view may rest inside a block above a row** (`Editor.restsAt`, `rowAbove`,
  `setScrollU`). A removed line is a block above the line it was removed at; `Heights` names
  that line for a y inside the block, and the scroll position snapped to the line's top. So a
  row could not be kept where it was when a removed row came to be right above it, cut by the
  top edge. Now the anchor is the row before, with dy reaching into the block (as dy already
  reaches into blocks under a row). Not at the first line of a window: there is no row of the
  window above. **Doubt:** this is the scroll rule of every text view; only windows have
  blocks above a row today.

### L12. One theme of named roles (ruling R32), 2026-11-20

- **One type.** `view.Theme` (theme.go) is the old palette (`Theme`/`DarkTheme` in editor.go)
  folded into the roles that were `view.Look`, then renamed. `DefaultTheme(dark)` is note 14 §3
  with pastel syntax. The interim values of `DefaultListStyle` and `UIFamily` are gone:
  `Theme.ListStyle()` makes the list's tokens of roles. Old names are not kept as aliases: a
  host that says `view.Look` should fail to build, not paint from a type nothing reads.
- **Where the old palette went.** Bg and Gutter: Canvas (note 14 has no gutter fill). CurLine:
  Tints.SelectedRow. Selection: Tints.Selection. GutterText: LineNumber; GutterCur: Text. Caret:
  You. Composition: NeedsYou. Suspended: Tertiary. Status strip: Panel, Secondary, NeedsYou
  (warning), Tertiary (frame stats). Text[style]: `Theme.Style` (Text, Syntax.*).
- **Roles added to what stream D agreed** (all optional, all derived when unset, so D's
  `ThemeFromFyne` is unchanged): `Syntax.Punct` (unset: Text; the lexer has a class for it and
  note 14 has no sixth tone); tints `Heading`, `Lane`, `Notice`, `Pill`, `Draft`/`DraftQuiet`,
  `Sent`/`SentQuiet`, `Done`/`DoneQuiet`, `Composing`; `Space` (named lengths, by density);
  `Theme.UI(step, weight)` (the interface face in note 14's sizes) and `Theme.RowHeight`.
  A new tint is a share of a role over the canvas like note 14's; the shares are mine, chosen
  so that every tint of a default theme is its own colour (`TestEveryRoleIsSet`): a text frame
  names colours, and two states in one colour would read as one.
- **The quiet highlight (R33) is three roles**, each half the share of the range looked at.
  It was a mix computed in ui/palette.go from two literals.
- **Four colours a host sets apart** (host ask, 2026-12-12): `Caret` (unset: You), and tints
  `ListRow` (Selection), `FindTick` (FindCurrent), `Thumb` (Pill). Never filled, by Resolve or
  DefaultTheme: a resolved theme may hold 0, and four methods (`CaretColor`, `ListRowColor`,
  `FindTickColor`, `ThumbColor`) read the field or its source at paint. Filled once, they
  stopped following a source changed later: a look built on DefaultTheme (already resolved)
  with You changed kept the old caret (the front, 2026-12-12, withdrawing "fill after the
  merge"). The literals scan fails on any other read of the four in view/ and ui/;
  `TestEveryRoleIsSet` lets them be 0. Check reports their pairs only when one differs from
  its source.
  A tick's colour is looked up by role when the lane is painted (`paintLane`), so ticks kept
  in the lane's caches follow a new look on the next frame.
- **No literal outside theme.go.** `TestNoColourLiteralOutsideTheTheme` (literals_test.go) reads
  the source of view/ and ui/ and fails on a hex number of six digits or more, a number made a
  `port.Color`, an image/color literal or a "#rrggbb" string; three hash multipliers are
  allow-listed with reasons. What a source test cannot see (a colour computed while painting, a
  view that missed `SetTheme`) the scenario rig checks on every frame of every scenario: each
  colour painted is a role of the theme in use (testrig/theme.go).
- **Replaceable at run time.** `Editor.SetTheme`, `List.SetTheme`, `Flow.SetTheme`. Colours
  and lengths are read at each frame. A new code face, leading or scale goes through one
  function, `Editor.reshape` (what a change of display scale did before): metrics, the shape
  cache, long-line layouts and the rows of wrapped lines are measured again; the scroll anchor
  and the selections are places in the text and stay.
- **`Editor.Theme` stays an exported field** (tests and a pane read it), but is set through
  `SetTheme`: assigning it changes colours and not the face. `NewEditor(doc, font)` keeps its
  signature (the default theme with that code face).
- **Check** grew with the roles: text on every new tint (4.5), syntax on the selection and on
  the comment ranges (3: code stands on them; note 14 names no number), secondary on a pill,
  needs-you on the notice tint. Both default themes still pass with no issue.
- **Still literal, and why.** Numbers that are geometry of a shape, not a look a host would
  set: a gutter mark's proportions (fractions of the cell), the underline of a composition
  and of a suspended selection (1 to 1.5 px under the baseline), the caret's width (1.5 px),
  the gutter's width in cells, the list's sizes in `Theme.ListStyle` (named tokens, scaled by
  density and code size; note 14's cards replace them). Behaviour, not look: blink period,
  edge-scroll speed, cut sizes.
- **Doubt:** `Done` is a share of Added (green), as the window did before; note 14 says "done
  is never green". Changing what a state looks like is note 14's layout pass, not this one.
- **Doubt:** the interface face is now note 14's (Go 13, proportional) where the status strip
  used the code family at 11 px and the list "Helvetica Neue". No test sees a real window in
  this change (text frames have one cell per character whatever the face); the label code
  measures shaped widths, so it should hold, and it needs one look in a window.
- **Doubt:** compact density gives rows of 1.35 times the code size (19 px at 14); the text
  rig's cells are 21 px, so its frames cannot show compact rows well. Unit-tested only.

### L13. What a frame painted; header rows that wrap (pane review 2), 2026-11-20

- **`Editor.PaintedRows`, `List.PaintedItems`** (painted.go): per frame, the lines with the rows
  of each that were painted whole (top and bottom inside the view, to half a pixel), whether the
  line's text is cut at the side (no wrap, or scrolled sideways), and the rows of row blocks
  painted whole (a block's rows do not wrap: `Cut` when one runs past the view). A frame that
  laid a row out while painting (it asks for another) reports nothing. The slices are the
  editor's own, valid until its next frame. Line numbers are of the snapshot handed out with them.
- **`HeadRow.Wrap`**: a header row lays its cells out on as many rows as they take at the view's
  width (`layHead`): a cell that does not fit moves to the next row; text wider than a row is
  broken, after a space where it can be; the cells after a spring stay against the right edge of
  the first row. Without `Wrap` a header is one row as before, and `PaintedItem.Cut` says when
  something is clipped or left out. The layout is cached per item, width and cells (`HeadSig`).
  A header's height now depends on the width, like a text item's.
- **`Editor.RevealBelow(h, n)`**: with the next reveal of the caret, the n lines under its line
  come into view too, as far as the view holds them; a count, taken back by any caret change.
- **Doubt:** breaking a cell's text measures prefixes (a guess by proportion, then rune by rune):
  a handful of shapings per broken cell per width, cached by the shape cache. It breaks between
  runes, not grapheme clusters; header text is escaped display text.

## Comment button in the gutter (R47.7), 2026-11-21

- **Where** (commentbutton.go): painted at the right end of the gutter, in the last char between
  the line number and the text (it never covers a number), under a state's bar (the bar's fact
  stays). Its target is the whole gutter cell of the line right of the mark column
  ([numLeft, gutterW): number, bar, button; the gutter's geometry is named in editor.go,
  `gutterNumPad`, `numLeft`, `numRight`). A comment's mark keeps the mark column (and its own
  part should a third mark reach past it); a press on a mark is the mark's. A line with a mark
  has two targets side by side, in one fixed place whether or not the line has a mark. A press on
  the number therefore comments (when the button shows) instead of putting the caret at the
  line start; the mark column of a line without a mark still does that.
- **What it names**: hover a line (text or gutter) -> that line; a drag from it (either way)
  -> the lines between; a non-empty main selection -> the button sits on the selection's head
  line (the line before when the head is a line start ending the selection) wherever the
  pointer is, and names the selection. `CommentReady` false (the workspace's modal comment box
  is open) hides it.
- **No hover assumed**: a press on a line's gutter shows the button there (on the mark column
  it also does what it did); a press on the button's target where none shows only shows it; a
  press held 500 ms on text (by the events' `Time`) shows it. A pointer move clears what a tap
  showed (a pointer that hovers is not a finger).
- **Frames**: a move asks for a frame only when what the gutter is to show changes (`btnWant`
  against what the last frame painted): line, hot (pointer on the button), drag range. The
  port has no damage regions, so "only the gutter cells change" is proved on the frame (a
  test compares cells), not by a partial repaint. `port.PointerLeave` is new: the pointer left.
- **Edges**: a drag from the button held at the top or bottom scrolls like a selection drag
  (`edgeScroll`, `btnDragging`), and its range follows the line at the edge.
- **Doubt:** the target is about 4.5 chars by one row (38 x 20 px at 13 px Go Mono): still
  under a 44 pt finger target; a tap shows it first, so a near miss is harmless.
- **Doubt:** a List (the multibuffer) does not yet forward hover or edge-scroll a button drag
  in its editors; that comes with the excerpts.
- **Doubt:** the hover and tap state are lines and a point, not anchored in the text: an edit
  under a still pointer shows the button at whatever line is now there, which is what is under
  the pointer, but a tapped line moves off its text after an edit above it.

## Faces and sizes from the host (R47(4)), 2026-11-21

- **Roles**: the face roles were already there: `Theme.Code` is CodeFace + CodeSize,
  `Theme.Interface` is ProseFace + UISize (note 14 rule 1: interface and sentences are one
  sans; `UI(step)` scales from its size). New: `CodeFont`, `InterfaceFont`, the bytes of a
  font file for either (a string: the theme stays comparable with `==`, the bytes immutable).
  Names were not duplicated into new fields: two ways to say one thing (R42).
- **Loading**: `Theme.LoadFonts(shaper)` hands the files to a `port.FontLoader`, once per theme
  and shaper (ui.Workspace at the top of its frame). A refused file is a `FontIssue` (role,
  family, reason): its role falls back to Go Mono / Go (`FallBack`), the rest of the theme kept,
  the strip says so, embed reports `EvFonts`. A host wanting the answer at once calls
  `giosurface.CheckFont`.
- **Relayout keeps the caret's line**: a new face, size or font bytes (`setTheme`) notes where
  the main caret's row is on screen (`noteKeep`) and the next frame puts it back there
  (`keepPlace`), the pointer's share of the row kept if the pointer was on it; so the line
  read stays under the pointer. Caret out of view or no layout yet: the top row stays.
- **Doubt:** comment boxes' flows paint sentences in the code face (`Flow.SetTheme(th.Code)`),
  not ProseFace; changing it is a note 14 layout change, ruled out here.
- **Doubt:** a List (review pane, multibuffer) keeps its own scroll anchor on a face change; it
  does not pin its caret's row as the Editor does (view/list.go was out of bounds).
- **Doubt:** a standalone `view.Editor` (no Workspace) does not load `CodeFont` itself; its
  host calls `Theme.LoadFonts` with the shaper.

## Tab marks (R48(2), 2026-11-21; R123, 2026-12-12)

A tab stays the file's byte everywhere; a view whose `TabMarks` points at true draws every tab
(`tabs.go`): in its lines, its row blocks (removed lines) and its sticky band. R123: ui's code
views (file tabs, the review, every multibuffer) all hold `TabMarks` pointing at the one
`Config.TabMarks`, off by default, read at paint, so one switch draws every tab everywhere or none. A tab before a line's first
character that is neither space nor tab is a 1 px indent guide at the tab's column, in the
`IndentGuide` role; any other tab is the glyph "→" at its column, in `TabMark`. Spaces draw
nothing, so a space/tab mix shows guides only where its tabs are. `TabSign` (review as text)
measures indentation after a leading `+`/`-`. Roles unset derive from Text over Canvas (guide
16 %/14 %, mark 50 %). The layout lists tab columns (`LineLayout.Tabs`): no run draws a tab,
and the RTL path shapes tabs as blanks. Marks change no column, width, hit or painted byte. Off: no mark on an ordinary tab; a tab in a
visibly drawn blank span keeps its arrow (`decor.Span.Blanks`, `RowBlock.Blanks`: trailing blanks,
a blank-only change, where the blanks are the change; `paintBlanks`), in every view that draws such
spans. Not code lines, so no marks: a review head's code cell (`gounits.headLine` turns its tabs to
spaces), a Markdown table drawn as a grid (its cells, without markup; the source, shown with a caret
in it, draws them), a Flow (comment and note text).
In text frames a guide is `caret:guide C` (a thin vertical fill), the glyph is `→` with
`fg:tab C`. **Doubt**: a guide of a long line's tab past 64 KiB of indentation is judged by the
first 64 KiB only (`maxLeadScan`).

## Caret invariant of windowed editors (2026-11-21, multibuffer milestone fix)

`Editor.keepShown` (end of `syncWindow`) keeps every selection end on a line the window shows;
`List.settle`/`keepFocusShown` (each frame, each key and typed text) moves the caret out of a
window with no line; `List.Say` takes what the editor with the keys says (refusals are never
silent). `addCursorVert` adds only on a shown line. Details: `ui/mbuf/DECISIONS.md` 32-36.

Round 2 (revmbms2, 2026-11-21): `keepShown` clamps an end to the shown text in document order
(`bounds`: start of the first shown line, end of the last), never at the same column on another
line. A selection with an end that moves collapses to a caret at its clamped head and says so
("selection dropped"): narrowing it would select text the person never selected. An IME
composition whose marked text leaves the shown lines (fold, shrink, another writer, Hide) is
cancelled by `dropHiddenComposition` (called from `keepFocusShown`), the way the input method's
own cancel is (empty the marked range, `closeWith(true)`); that one edit may lie outside the
window (`unshowing`). Cancel, not commit: commit would leave unseen text on a hidden line; it
matches macOS `discardMarkedText`. **Doubt**: single cursor, a composition begun over a
selection leaves that selection deleted on cancel (as the platform's own cancel does).

## Undo scoped by the view, one press always (R51, R52, R110, 2026-11-27)

Replaces the R60, R60a–e, and R94 show-first machinery (`fileUndo`, `goTo`, `seen`/`unpainted`/`paintedWhole`,
`undoPend`, `holdSeen`/`holdApply`, `reaimUndo`, `undoSaid`/`sayUndo`/`undoStrip`, `markPainted`, `unseenNote`,
`spanEnd`/`revealEnd`, `UndoOnePress`). `viewundo.go` shrank from 1,321 lines to ~475 lines.

- **Scope and order (R51, R52(1)).** `pickGroup` is the one place that chooses: of the view's documents
  (a file view or a file entered whole via `TextItem.Main`: its own; a List with `ViewUndo`: every
  document it shows), the one whose next person group has the highest `history.GroupInfo.Seq`. No group
  spans files. Every List item's undo goes through `List.undo`, which finds an open item showing the
  target lines, or grows/unfolds the nearest excerpt (`TextItem.Reveal`), or enters the file whole
  (`List.EnterFile`), and calls `undoIn` immediately on the first press.
- **One press, scroll, highlight (R110).** Every pane (file tab, multibuffer, review pane, entered file,
  comment box, find box) applies undo and redo on the first press (`Editor.undoNow`), scrolls to the
  change by the jump rule (`revealJump = true`: off screen centred, on screen no scroll), and highlights
  what the undo changed until the person's next non-undo action. Comments continue to ride undo, redo and
  line moves through `buffer.Tx.Restores` and `text/marker` ghosts, completely independent of view undo.
- **Exact highlight model (`undoMark`, `changedRanges`, `syncMark`, `paintUndoMarksPart`, `paintUndoMarksEOL`).** From
  `res.Applied` (at `res.Rev`), each edit `ed` maps to a `markRange{from, to, join}` (`join = from == to`). Never `LineBg`:
  - Non-empty restored text (`!join`, `from < to`): `Tints.UndoTarget` painted inside `rowParts` **after**
    selection backgrounds (so undoing a cut/Backspace/type-over/paste-over stays visibly highlighted even
    while the pre-edit selection is restored), plus one `charW` cell at `l.endX()` on any line whose
    restored line break lies inside `[from, to)` (painted after selected line-break cells).
  - Pure deletion / join point (`join`, `from == to`, e.g. an undone Enter or undone typing): one uniform
    `Space.Bar` (3px) vertical bar in `Theme.Removed` placed right beside the caret (`[x+1, x+1+bar]`)
    both mid-line (inside `rowParts`, avoiding lazy shaping on long unwrapped lines) and at line end / EOF
    (in `paintUndoMarksEOL`), never underneath the caret and tinting zero untouched characters.
  - Steady (no timers or animation). If another writer edits while the highlight is shown, `syncMark`
    trims or splits `!join` ranges around the foreign edit (never highlighting foreign bytes, never
    turning deleted restored text into a join mark) and drops `join` marks crossed by a foreign deletion,
    with an O(1) fast path when foreign edits fall after the last mark.
  - One window-shared `UndoSlot` owns the active highlight (`ed`, `gen`); any non-undo input event
    (`UndoSlot.Act`, `dirtyBy`, `Exec`, `CancelUndo`, `Carry`, `Restore`) clears it; pointer move/leave,
    key release, and modifier-only strokes do not.
- **Retired reviewer tests.** Byte-identical `zz_*` tests pinning show-first (R94, R60, R60a–e) are
  skipped by name in `view/zz_skips_test.go`, `ui/mbuf/zz_skips_test.go`, `ui/zz_skips_test.go`, and
  `testrig/zz_skips_test.go`. `Editor.Aside`, `UndoSlot.Pending`, `Editor.UndoPending`, and
  `List.UndoPending` (returning `false`) stay as compile-compatibility no-ops so those files remain untouched.
  R84/R93's paint readers (`PaintedRows`, `ForgetPainted`, `Aim`, `SeenAsIs`, `SeenRange`, `lineSince`)
  are untouched — they belong to comments and review seen-tracking, not undo.
- **Tests:** `view/viewundo_test.go` (`TestR110*`), `view/r110_cover_test.go` (`TestR110*`),
  `view/zz_rev_r110_attack_test.go`, `view/zz_rev_r110_cover_test.go`,
  `ui/mbuf/undo_window_test.go` (`TestR110*`), `ui/mbuf/r110_cover_test.go` (`TestR110*`),
  `ui/mbuf/undo_test.go` (`TestViewUndoRandom`).
**Doubt:** the code view has no `EnterFile` and its items no `Reveal`: an undo whose change
no excerpt shows says "this view cannot show" and changes nothing (R51 would go there).
`List.Unfold` (piece 10, 2026-12-03): where the change is in an item a mark folded and no
open item shows it, the undo asks the List's owner to open that item's fold (the review's
code view sets it), then undoes there. With no item focused (the mark folded the caret's
item), cmd-Z and cmd-shift-Z still reach this undo (`undoKey`: the keys bound to edit.undo
and edit.redo), asked from the first text item's editor, or a stand-in editor on its
document when every text item is folded. Tests: `view/list_undo_nofocus_test.go`. Not yet:
an edit in a folded file (no item of it in the list) is out of the undo's reach (NEXT
QUEUED).
Replaces: the caret excuse (`atCaret`), the line-number test (`inSight`), the paint check of
every press (R60 N2, R60a).
`List.Place`/`Restore`/`Carry` keep a reader's row and selection, stamped, across a source
that swaps its items (a multibuffer entering a file). Details: `ui/mbuf/DECISIONS.md` 42-48.

- **A new edit clears redo session-wide** (rev-undo, 2026-11-21). In one file a new edit
  clears redo; across files, a new person group drops every redo group with a lower `Seq` in
  every file of the session (`history.Session`), which, `Seq` being one order, is all redo. So
  the multibuffer cannot redo over a newer edit in another of its files (R51(1) "1 file-ish";
  `TestZZRevUndoRedoAfterNewEditInOtherFile`). Reading of R51(1): its file view rule is about
  undo ("that file's undo of the person's edits"), which is unchanged; a file view's redo now
  also ends when the person edits another file. That only refuses, never redoes anything
  wrong. **Doubt:** if Piyush wants a file view to keep its redo across edits elsewhere, the
  narrower rule is per view (clear redo in the files of the view the edit was made in), which
  the history cannot see.

## The gutter, in Piyush's order (2026-11-21; amends L5 and "Comment button in the gutter")

- **Order**, left to right: the comment cell, the line number, the marker column, the text
  (editor.go, `commentW`, `numLeft`, `numRight`, `gutterW`, `textLeft`). The comment cell is a
  row's height wide (square) and holds the comment button and the comment marks; the whole cell
  is their target (a press on the number is the number's again: caret to the line). On a line
  with marks and the button both, the marks keep the left half and the button the right
  (`btnPart`, `paintMarks(withBtn)`); alone, either has the whole cell. A drag from the button
  tints the cells it covers.
- **Marker column**: `Theme.Space.MarkerCol` (10 px at 13 px code; scaled with the face from note 14 step 5), reserved for
  breakpoints and the like, empty now but for a state's bar just right of the number. The gutter
  is rounded up to a whole char, the slack going to the marker column, and the text starts right
  after it. Nothing in the gutter depends on whether a line has a mark or a button, so the text
  never moves (gutter_test.go). At 13 px Go Mono (and in the 8 x 21 test grid) the text starts
  where it did before; numbers sit about one char further right.
- Removed rows (row blocks) show no number; their minus sits right-aligned in the number column
  and a bar in the removed colour takes the marker column, where an added line's bar is
  (changeBarX): shape and colour both mark them (note 14 §3). In the prose gutter (a Markdown
  file tab: no number column, and 5 px beside a bar in the marker column, less than the sign)
  the row is as it was: the minus centred in the marker column, no bar; widening the marker
  column would move the text of every view. A file tab's open removed-lines triangle sits on
  the bar in the same colour and reads as a notch on it (left as it is). The right margin stays reserved
  for git author / PR annotation (R33).
- `Editor.ContentHeight`: the height of all rows as laid out now, for a host sizing a view to
  its text (the comment box).
- **Doubt:** a tap (no hover) on a marked line's cell is the mark's; on touch the "+" for a line
  with a comment shows after a tap on the number, then takes the right half of the cell.
- Gutter marks (Piyush, 2026-11-21): a line (or a row block's row) draws one mark for all the
  marks beginning on it, the first one's shape smaller with the count beside it; the whole cell
  part is its target and `MarkGroup(id)` names every comment it stands for. A mark whose range
  runs past its line also draws a bar (`max(2, 0.1·row)` wide) down the comment cells of its
  lines, in one of `barLanes` = 2 lanes at the cell's left edge; a third overlapping range
  shares a lane and is reached through its own mark. The pane may give marks above the view for
  their bars.
- **Doubt:** the one mark takes the first (oldest) comment's shape, so a newer comment's state
  shows only in the box and the tray. A bar breaks where a box or removed-line block sits
  between two lines of its range.

- The order a multibuffer's files are read in does not move its caret (R59, fix3-fl2-box;
  replaces fix2's `List.auto`, which re-gave the caret each frame while a selection fingerprint
  said nobody had moved it: it missed input the List never sees, a comment box, and moved the
  caret on a reveal). The List only has `EnterItem` (the caret at the start of an item, what
  KeepCaret does); the multibuffer pane decides the caret's place once, at open (ui/mbview.go
  `mbPane.target`), and the person's inputs, counted where the workspace receives them, end it.

## HoldLine: keep an item's first or last line (FASTLANE 2, fix-expand, 2026-11-21)

`List.HoldLine(id, last)` holds text item id's first (or last) shown line at the row the last
frame painted it, by the same `listHold` as `Hold`/`HoldCaret`. A pane calls it before it grows
an excerpt from a control that is not one of its lines (a multibuffer's edge row, a head's
↑ ↓): `Hold` would pin the control pressed, and the excerpt's lines would jump by the step.
The line may be off screen. An item not painted in the last frame falls back to `Hold`. The
hold's scroll (`applyHold` → `scrollTo`) is not a person's event and does not cancel a pending
undo (R60b(2)); `ui/mbuf TestEdgeHoldKeepsPendingUndo` checks it.

## Lengths scale with the code face (note 14 step 1, R66, 2026-11-22)

Every length the editor paints with is a field of `Space` (view/theme.go); drawing code in view
and ui writes none down (`lengths_test.go`, as `literals_test.go` does for colours: a float32
number literal of 3 or more, or a package constant used as one, outside theme.go, that is not an
operand of `*` or `/`; a short allow-list names pointer aims, the comment boxes and tray, and the
divider's `minPane`).

- The rule: a default length is note 14 §2's value at a 13 px code face, times
  `Code.Size / 13` (the interface's size where a host gave that larger: R78, below), at the
  density (`Density.Px`), rounded to a whole px, at least 1. A host's
  face (R47(4)) moves the list's rows, padding, gaps, buttons and marks with it, as the code
  rows (`Leading`) already were.
- `Resolve` rescales: a length still at the default of the size and density it was last
  resolved at (`Space.at`) takes the new default; a length a host set is kept as set. So
  `NewEditor`, `NewList` and `SetTheme` after a face change all land on the same lengths.
- **Superseded by R78 (below): there is one group; only `Divider` stays.** Two groups: `Space.scaled()` (note 14 §2's: `Side`, `Unit`, `Gap`, the list's heads and gaps,
  `Check`, `Button`, `ButtonPad`, `Radius`) follow the face now; `Space.chrome()` (the title
  bar, the strips, the tray, the comment boxes, `Pad`, `Divider`, `Bar`; `MarkerCol` until step 5) keep
  their old values, at the density only, until the step of note 14 that restyles each (the
  header is step 3: `PaneHeader` 40 and its 20 px padding come then; boxes and tray later, R66),
  so each picture in the rig changes once.
- Done is grey, never green (note 14 §3): `Tints.Done`/`DoneQuiet` are `Tertiary` washes (24 % /
  18 %: 22/16 collided with `Pill` and `SelectedRow`), a done list mark is filled `Tertiary`,
  an answered gutter mark, bar and tray state are `Tertiary`/`Secondary`, and the review
  title's coverage no longer turns green when all is reviewed.
- **Settled by R78 (the larger face rules the lengths), was a doubt:** the chrome follows the code face, not the interface face. Note 14 sizes its lists
  in the code's units (rows of 20 at 13 px); a host with a large UI face and a small code face
  gets tight list heads.
- **Doubt:** the key strip's gaps follow `Gap` (8; was 6) and `Pad + Gap` (18 as before), so
  they move with the face while the strip's height does not yet.
- **Doubt:** the review title's "Show as code" switch now shows when it fits beside the title
  (was: a pane wider than 320 px) and is `Button` high, clipped to the title bar until the
  header is 40.
- **Settled by R78, was a doubt:** the comment boxes and the tray keep literal lengths
  (allow-listed); they move to `Space` with their restyle.

## One size scales all text (R78, 2026-11-22)

- `Theme.Interface.Size` 0 is "the code's", and `Resolve` leaves it 0: a resolved 13 could not be
  told from a 13 a host gave, and a later change of the code size would lose one or the other.
  `UI(step)` is the one reader of the number.
- Every `Space` length scales, with the larger of the two faces (so a host's large interface face
  has room); `Divider` is the only px left, a hairline. `BoxHeader` is at most a row of code less
  the px under a box, or rounding gave every box a blank row at 14.
- A label never shows part of a glyph: `Fit` cuts it to whole characters and "…" (list cells,
  the status strip, ui's labels). A wrapped row wider than the view (under four characters of
  room) is Cut: not painted whole (R36).
- A change of size is a relayout: the caret's row stays, clamped into the view, its column in
  view if it was; else the top row and the left column stay. A List holds the caret's row, else
  the reader's, and lays its editors out before it asks their heights.
- **Doubt:** a view handed a new face between frames is hit-tested in the new glyphs on the old
  rows until it paints (`reshape` zeroes the row height): a press on text then lands a few
  columns off. The size keys avoid it (they apply at the next frame); a host's `SetLook` or any
  `SetTheme` does not, as before R78. Fixing it needs a theme waiting for the frame.

## Drawn controls in one file, named in text frames (note 14 step 2, R66, 2026-11-22)

- `view/controls.go` owns the controls of note 14 §4 that the editor draws: checkbox, chevron,
  the gutter marks (yours round: ring while a draft, disc once sent; the agent's 7 px square),
  dot, the scrollbar's thumb and ticks, the focus bar, the comment button's plus. The shapes
  are ported from `proto/design/controls.go`, which now calls them (its `Checkbox`, `Chevron`,
  `Scrollbar`, `Dot`, `AgentMark` and its gutter marks delegate), so the prototype's pictures
  and the product are the same functions. Buttons, key caps and fields stay the prototype's
  until the editor has them.
- Geometry is note 14's px on a grid whose unit is a share of a theme length (`grid`: a
  checkbox's 16 units are `Space.Check`, a mark's and a chevron's 8 are `Space.Mark`, the
  lane's 12 are `Space.Lane`). The coordinates are float64 literals, which the lengths test
  does not read: they are shares of a theme length, like the operands of `*` and `/` it
  allows. New lengths `Space.Mark` (8) and `Space.Lane` (12) scale with the code face.
- Text frames see shapes: a control brackets its fills with `port.ControlNamer`
  (`BeginControl`/`EndControl`), which `backend/textsurface` implements and Gio does not. The
  grid paints none of the control's fills and writes one legend item `role:shape:colour` over
  the columns it covers, in the row of the line beside it (`mark:ring:warn 1`,
  `checkbox:done:dim 1-2`, `button:plus:accent 2`). `ui`'s `depthCanvas` passes the calls on.
  `ui.ColorNames` names `agent`, `border` (ControlBorder), `text2` (Secondary; was `#a6a7a4`
  in goldens), `focus` and `thumb-active`.
- The list's mark control is the checkbox: open, done, changed→lapsed, blocked→disabled
  (Hairline ring, ControlBorder slash; it was a red struck ring). Open's border is ControlBorder (was Tertiary).
- Gutter marks are `Space.Mark` across (8 at 13 px; they were 12), smaller (6) beside a count.
  The draft's mark is a ring (was a diamond); `decor.MarkDiamond` stays as an alias of
  `decor.MarkRing`, as reviewers' tests name it.
- Pills and the list's button stay plain rounded fills (`rrect`): they are labelled by their
  words, and their `bg:pill`/`bg:notice` extents stay in frames.
- `Tints.Focus` (55 % of You) rings a focused checkbox; `Tints.ThumbActive` (22 % of Text) is
  an active thumb. The thumb at rest is `Tints.Pill` (12 % of Text, dark), not a tint of its
  own: the two were the same colour, and every tint must be its own.
- **Doubt:** the draft's ring is still NeedsYou (amber). Note 14 says your marks are You and
  round; the draft's bar and wash are amber today, and recolouring drafts is not this step's.
- **Doubt:** the orphaned mark stays a red struck ring; note 14 has "an amber ring for a comment
  that lost its place", which would be the same shape as a draft's.
- **Doubt:** the review text ("Show as code") still writes `[x]` and `[ ]`
  (`review/reviewdoc`): words, not a drawn control, and outside this step.
- **Doubt:** no product code draws a chevron, the scrollbar or the focus bar yet (steps 3–5 and
  the boxes); they are here as the prototype's spec and are tested only in text frames.

## One header per pane, laid out from the right (note 14 step 3, R66, 2026-11-22)

- Each pane has one header, `Space.PaneHeader` (40) high. `view.LayoutHeader` lays it out
  from the right as a pure function, tested in plain Go: the "?" key cap (`Space.KeyCap`,
  18), then up to `MaxCounters` (3) counters `Space.HeaderGap` (20) apart. A counter is gone
  at zero, has a dot of its colour when he can act on it, and uses tertiary words for a state
  he cannot act on; a long one takes its shorter form (`Alts`). The left side gets what is
  left: a pane's name (kept whole, with its button's room when that fits), or a path whose
  directory is cut from its head, then goes, before the name is cut in the middle.
- The tab strip and the status line are gone. What the status line said is now a counter or
  words in the file pane's header (`Editor.Notes`: "saved", the agent's state, a notice); the
  workspace shows no status strip (`NoStatus`).
- The key strip is one quiet line (R66) with the keys for where the caret is: in a multibuffer
  enter cmd-alt-right, back cmd-alt-left, grow alt-up/down, comment; in a file back, comment,
  and a slot kept for go-to-definition once cmd-click lands. It is one row and never wraps;
  hints drop from the right when narrow. No motion.
- Every whole-window golden changed once (59). A script checked each: only chrome rows
  changed, and code rows are the same apart from the vertical shift (+1 row for the file pane;
  the review pane is one row shorter, so a scrolled one loses its first or last row).
- **Doubt:** the "?" cap is drawn only; it has no action yet.
- **Doubt:** the header lost its focus fill and blue underline; the focused pane shows only by
  its name's colour.
- **Doubt:** "saved" is a quiet counter, not a dot.
- Priority (manager, after review): the file's name is never cut under `MinName` (10) runes,
  in the middle; the review's coverage (R61) is its first counter and never goes silently:
  "Review of the change" is cut to "Review…", then loses its "Show as code" button, before
  the coverage goes. Lower counters collapse to a "+N". `Counter.Quiet` is dropped first, with
  no "+N": "Ln N, Col M" (back, at the lowest priority) and a passing message.
- The key strip shows back (cmd-alt-left, FASTLANE 3) first wherever there is a step back,
  the file pane included; cmd-2 is labelled "go to the review", not "back".
- **Doubt:** a passing message (`w.msg`, "agent changed line 2 (cmd-2 reviews it)") is Quiet,
  so a narrow header drops it with no "+1"; counting it would cost the review its button.
- **Doubt:** situational hints (send, next comment, save) stay after the core keys, so a
  narrow window drops them first.
- **Doubt:** the symbol at the caret (the first piece to go in note 14) is not shown: nothing
  knows it yet.
- **Doubt:** "last change: human" is dropped. The comment-box scenarios check `sel` and the
  tray row.
- **Doubt:** the tray stays as it was; note 14 may fold it into a counter.
- **Doubt:** the prototype's `Header` (`proto/design`) was not switched to `LayoutHeader`.
- **Doubt:** at the demo's 549 px the review header reads "Review…": the coverage and the
  button win over the title's words.

## File pane scrollbar, cut-line fade, gutter from tokens (note 14 step 5, R66, 2026-11-22)

- **Gutter**: kept Piyush's 2026-11-21 order (comment cell, numbers, marker column, text).
  `MarkerCol` and the new `Fade` (24) moved to `Space.scaled()`, so the gutter follows the
  code face; at the rig's 14 px MarkerCol is 11 and the text column stays at 56 px, so no
  golden's text moves. The state bar's offset is `Unit/2` (was a literal 2; same value).
- **Scrollbar**: `LayoutScroll` (pure, scrollbar.go) lays out the thumb and ticks; the editor
  paints it at its right edge, over the text, only in the file pane (not embedded, not
  `NoGutter`). The thumb is still and never fades (R66).
- **Ticks**, from state the editor already has: `tick-comment` = a comment's gutter mark, in
  its mark's colour (draft warn, sent accent, answered dim); the agent's square mark gives a
  flat tick. `tick-caret` = the main caret, in You. Both tick the visual row of their byte
  (2026-11-22: with wrap on, the line's top put the caret of a long wrapped line far from the
  thumb while in view). The caret's row is exact (settle laid it out), and so is a comment's
  on a row in view; a comment's elsewhere is its byte's share of the rows the layout counts
  for the line, since laying out a far line while painting changes row counts mid-frame (in
  a line mixing wide and narrow characters that share can be tens of rows off). A comment's tick can so sit below its gutter mark,
  which stands by the line's first row. Ticks de-duplicate per px row, role, colour and shape.
- **Fade**: a line cut by the text area's left or right edge (no wrap) fades into its row's
  background over `min(Fade, textW/4)`, in half-Unit steps; text frames name it
  `fade:left|right` in the canvas colour.
- **Doubt:** note 14 puts code at 68 px; that would move every golden's text about two chars
  against the 2026-11-21 gutter ruling, so the ruling won.
- **Doubt:** note 14 shows the lane always; here it is empty when the whole text is in view
  (in a short file it would only repeat the view, and it broke many tiny-file frames).
- **Doubt:** the fade's background knows the current-line wash only; over a comment's or a
  selection's wash it ends in canvas.
- **Doubt:** only the main caret ticks; extra carets do not.
- **Doubt:** no search-hit ticks (no search exists yet) and no review-mark ticks (the review
  pane's editors are embedded and get no lane).
- **Doubt:** the agent's gutter bar (two thin lines on lines it changed) is not built: no
  "agent changed this line" state exists, and the brief forbids state only for ticks.
- ~~**Doubt:** the scrollbar takes no pointer input~~: it does since tf-scroll (2026-11-24), below.
- **Thumb from rect fills (2026-11-22, after giosurface failed):** the thumb was a rounded
  path. When the text grew it changed size and place, Gio packed its path atlas (shared with
  the glyphs) differently, and 283 text pixels changed by up to 4 levels on an insert above
  (0 before step 5). `pill` now builds it from rect fills only, with three-step stair ends.
  giosurface's `textArea` leaves out the lane (x ≥ W−Lane), where the thumb and ticks move by
  design. Text under the lane is left out with it.

## A press on a header row; a List with no caret (R69 hole, b-unfold, 2026-11-22)

- `List.OnHeadPress` is told of a single press (click or tap: one `PointerPress`, nothing assumed
  before it) on a header row outside its action cells, after the action hits and `OnHeadDouble`.
  Reporting true ends the press. The review pane opens a folded item with it; the multibuffer
  leaves it unset. `TestListHeadPressOutsideItsActions`.
- `List.Unfocus` takes the caret from every item (focus 0, the state `keepFocusShown` already
  reaches when no item has a line). The review pane's item step uses it at a folded head, which
  holds no caret.
- `List.HoldFold` (R69a) is the hold for a change of the source that folded rows, called after the
  change and before the caret moves: the caret's folded item in view holds its head (top if it was
  above the view), else the caret's row in view, else Hold's row or the head it folded under. It
  overrides a hold pending, adds no state, and never scrolls past either end. `caretRow` is
  `HoldCaret`'s row, shared.
- rev11f, for a header that has the caret: `List.HoldItem` holds it over the pointer's row,
  `List.EnterBeside` is an arrow's move off it (`cross`, from that row), and `List.OnFocus` tells a
  host of every move of the caret between items, so an aim kept beside the List cannot outlive it.
  An item folded since the last frame takes neither a press nor `FocusItem` (`foldedSince`): the
  frame's `keepFocusShown` would hand the caret to the text below. The multibuffer folds by windows
  and never sets `Item.Folded`: nothing changes there.

## Crumbs in the file header's layout (R71, b-crumbs, 2026-11-22)

- `HeaderSpec.Crumbs` take `Dir`'s place in `leftSide` only: the counters, the warnings and the room
  kept for the name are laid out as without them.
- Default: the name and up to two directories, whole. No room: the directories go, the name is cut
  between the arrows, and the arrows go before it has fewer than `MinName` runes.
- `Back` is absolute (the leftmost crumb, counted back from the name), so a change of width changes
  how much shows on the right, never where he stepped to.
- `ChevronBack` is `Chevron` mirrored, named `chevron:left` in text frames.

## The nearest crumb outranks three counters' room (R71a, b-crumbs, 2026-11-22)

- `Counter.Yield`: "saved", "N files open", and Ln, Col. Ln, Col is under both and dropped first, so
  it cannot outrank a crumb that they do not; left out, an 800 px split still had nothing to click.
- They fold from the last, only while the default header has no crumb, and only when that gets one:
  counted in the "+N" (Ln, Col uncounted, as ever). Folding only frees room, so no other counter
  loses a word. It is decided at `Back` 0, so a step does not move the counters.
- With one crumb the name may be cut, to `MinName` runes; with two it is whole.

### A queued save leaves no idle moment (R73.1, 2026-11-22)

`Document.end` cleared `inFlight`, let go of the lock and only then started the save asked
behind the one that had ended. A `WaitSave` in that moment returned, so a quit exited with
the second save unwritten (quit_save_test.go: within 115 rounds in 6 of 6 runs). Both are now
one critical section; `Buffer.Snapshot` is an atomic load, so taking it under the
document's lock adds no lock order. What it removes: the second locked entry into `save`.
`SaveFailure` is for a close path: the reason an asked save was not done. It has its own
field (`saveFailed`): `failed` is also a reload's and a merge's, which owe the file nothing.
It holds until a save or a reload lands, whatever the text is (rev-core dc1341b): whether a
file has the text cannot be told when it was never there or cannot be read. A read-only text
has nothing to save, so that is no failure.

## The tab strip's layout (R82, fl12-tabs, 2026-11-23)

- `LayoutTabs` is pure: a tab is its name and a close slot (× or the unsaved ●). What does not
  fit scrolls behind two arrows (`First`); the current tab is always shown: `reveal` (after a
  switch or close) scrolls the least that brings it into the run; otherwise, scrolled away, it is
  shown at the end it is beyond. The arrows give way when the current tab would not fit beside
  them; a name is cut in the middle, to nothing if it must be (the box stays).
- After rev-r82-tabs (BIG: tabs a long current tab left unreachable): the current tab takes at
  most half the room between the arrows; the scroll is over the other tabs, the last cut to what
  is left, so every arrow press changes what is shown. With no room for two cut tabs the current
  one is alone and its arrows switch to the tab before or after it (`Switch`). Look-alike names
  (NFC and NFD) count as one name when the tabs are told apart (ui `tabNames`).

## Toggle line comment (cmd-/, be-comment, 2026-11-23)

1. `edit.toggleComment` (`commands.go`) goes the way of `indentLines`: `selectedLines` (a
   selection ending at a line start does not touch that line), one `commit` of all the edits,
   one undo step. Every non-blank touched line starts (after its indentation) with the marker:
   remove it and one following space. Otherwise insert marker and a space at the smallest
   indentation (in bytes) of the non-blank lines. Blank means empty or only blanks; when every
   touched line is blank they are commented at their own indentation (VS Code; manager's ruling
   in the fix round). The indentation is counted over the rope's chunks, with no length limit.
   CRLF and tabs are untouched: edits never reach a line's end.
2. Selections: `keepLines`, shared by `indentLines` and the toggle. A caret stays on its
   character; a selection starting where text goes in keeps covering it; one ending at the start
   of a line keeps ending there (before: it grew into that line when another cursor's edit put
   text there, in both commands).
3. The marker comes from `lineComments` (`textutil.go`), one table by extension or whole name
   (Makefile, Dockerfile). There was no extension table in view to reuse: the highlighter
   (`view/syntax`) asks each source `Handles(path)`, and `syntax.LangOf` is the cgo bake-off's.
   Unknown kinds: "no line comment known for this kind of file", nothing changed.
4. Neighbour: `caretAtChange` (undo keeps the restored selection only if its caret is at the
   change, so the view goes there, R51/R52) counts a selection's end at the start of a line as on
   the line before, the last line it touches. A first fix that took any line the selection
   covered broke redo after select-all (the view stayed at the end; reviewer's
   zzrev-togglecomment-redo). A redo still puts carets after the changes, as for any edit.
5. A read-only document refuses it in `Exec` (FlagEdits); a multibuffer excerpt edits the file
   inside its window, like any edit.

## Markdown styled where it is edited (R83, fl12-md, 2026-11-23; front's ruling (c))

- What is drawn: every byte, in place. A style is a colour (theme roles: markers `Syntax.Comment`,
  code `Syntax.String`, links `Syntax.Keyword`, a line through `~~struck~~` text) and a weight or
  slant (headings and a table's header row bold, `**strong**` bold, `*emphasis*` italic). Code spans
  and fences are never bold or italic (note 14). The face changes only at a caret stop
  (`cutFaces`): a cluster is never shaped in two faces. In the code face a weight or slant keeps the
  advance (Go Mono measured; a face of one file is emboldened or slanted by the backend, which
  keeps it too: `TestSynthBoldAndItalicForAOneFileHostFace`). So carets, hits, selections, wraps,
  the painted-rows record and what counts as seen are those of the plain text (`markdown_test.go`).
- When: an editor with `Markdown` set whose document's path ends in .md or .markdown, at any
  size. The file pane sets it, and turns wrap on, for every tab; a List sets it for every excerpt
  (multibuffer, review). A rename away from .md ends it. Not styled: the review's removed rows
  (fragments without a document; they keep the stand-in colours, as code's do), lines over 4 KB
  (laid out in pieces, plain, as for code).
- New state: one `mdstyle.Doc` per `Document`: the parse of one revision, made when a frame first
  styles a line at that revision (the whole text, from line 1: nothing is carried from one
  revision to the next), replaced at the next revision, gone with the Document. With it, the
  inline units parsed at that revision. Per editor, `mdMemo`: the runs of the lines laid out at one
  revision, dropped when the revision moves.
- Cost of a keystroke with the frame that paints it, the whole file parsed again, 200 keystrokes
  in real notes (`TestMdKeystrokeCost`, M-series laptop, at d193cc8e after the linear inline pass;
  the middle of three runs): 50 KB median 0.26 ms, p99 1.3 ms; 200 KB median 1.1 ms, p99 2.9 ms;
  1 MB median 7.1 ms, p99 12.5 ms (the three runs' 1 MB p99s: 11.0, 12.5, 15.0 ms). Accepted by
  the front (an incremental rescan held 1 MB at 0.3 ms; its stale state was judged the greater
  risk).
- Accuracy: `view/mdstyle/oracle` (its own module: goldmark is a test-time dependency only)
  compares block kind per line and style per text byte with goldmark on the CommonMark 0.31.2 and
  GFM examples and notes/: 73.7% of examples exact, 99.57% of bytes, 99.99% of notes lines.
- Tables in prose (2026-11-30, R83 (c) amended): a table's pipes and its delimiter row take the
  theme's `LineNumber` tone (markers' `Syntax.Comment` and `Tertiary` are nearly the same grey),
  and so do inline markers inside its cells (they share the run). A wrapped table line hangs
  under its first cell's text: `Spans` returns that byte as the hang, the same mechanism (and the
  same unlaid-line height estimate) as a list item's. `mdLine.pre` stays the container prefix, so
  Home and Enter are unchanged. The hang applies in raw markdown too, as list hangs do; the dim is
  prose only. Not in it: padding cells to column widths.
- Not styled, by the ruling (front, (c)), and what shows instead:
  - HTML blocks: a `<div>` line and the lines after it are an ordinary paragraph: the tags in
    plain text colour, and `*`, `` ` `` or `_` among them may style text as emphasis or code.
  - Link reference definitions and reference links: `[x]: /url` is a plain paragraph line;
    `[text][x]`, `[text][]` and `[x]` are plain text, brackets undimmed, no link colour.
  - www and http(s) autolinks: a bare `https://...` or `www....` is plain text; `<https://...>`
    is still a link (dimmed brackets, link colour).
  - The review's removed rows: drawn as for code (the stand-in colours), not as markdown: they
    are fragments without a document.
  Other known misses: blank lines at the ends of code blocks, a bad link destination taken as a
  link, nested images, emphasis leftovers on the other byte of a run, e-mail autolinks.
  - Lines over 4096 bytes: their parts are laid out plain, no markdown styling, the same
    accepted limit as code colours on long lines (R83: long lines wrap as code does).
- The inline pass is linear in a paragraph's bytes (rev-r83: unclosed `[a](b `, `<!--` and deep
  emphasis were quadratic): a scan for a closer that reaches the end is not made again (backtick
  runs by length, `-->`, a title's closing quote or paren), the link brackets before a link are
  dead at once, matched emphasis leaves the delimiter list, and what emphasis encloses is summed
  once. A paragraph of any length is one inline unit.
- A press aimed at an older frame (R84 `Aim`): a line whose text is unchanged can still break
  into rows elsewhere (in markdown its rows hang by the lines above it). The press goes to the
  bytes that row held as painted, not to the row of that number; it is refused only as before
  (the line's own text changed). The column is found in the row as painted (`aimAt`: each painted
  row's one part, kept with the layout it was drawn from, its origin and its columns, nb-mdcrumbs):
  a wrapped right-to-left row has a layout of its own, and a press past a row's end is at that
  row's end, never in a row below that was not painted. No re-layout at the press.
- Strikethrough (nb-mdcrumbs): a line over the clusters the struck text covers (`paintStrike`,
  `SelSpans`), in as many pieces as they are drawn in: right-to-left and mixed text included. The
  struck columns are the line's styling, so a wrapped right-to-left row (laid out on its own,
  unstyled) still gets its line.

- **Esc keeps the first cursor (be-esc, 2026-11-23; rule fixed after review).** `select.collapse`
  with several cursors keeps `sel.First()` (the cursor they were added to), its selection as it is,
  not the newest. Every selection the view rebuilds from its own goes through `keepFirst`, and every
  such rebuild lists range i as what old range i became (motions, edits at each cursor, the input
  method's commit, which lists by slot): the index carries, and normalising carries it through the
  sort and into a merge, so cursors may pass one another (Home on one line swaps two). A count rule
  ("its place from the top") was tried and was wrong for exactly that (rev2). With more ranges the
  new list must start with the old ones (added cursors: cmd-D, alt-click, add above/below); with
  fewer, the old first by value; otherwise the main one. Selections not made from the current
  one say their first (`setSelFirst`): undo restores the recorded one; redo's caret per change takes
  its record's first when the counts match, else the last change's; a List place restored and the
  caret moved to another excerpt carry theirs. **Doubt:** when the first cursor itself is removed
  (alt-click on it) the newest remaining one becomes first, not the next oldest (no age per cursor).

## HandOver: the platform's picture from another text input (be-goto2, 2026-11-23)

`Editor.HandOver(a, b, ms, me)`: a window's text input moves to this editor from another (the
workspace's input slot closing), and the platform still holds that one's picture until this
editor's next report. Its selection a..b is taken as the platform's believed selection (an edit
of it is plain typing at the caret); a composition ms..me, if any, is remembered until the next
report, and an edit of exactly that range (the input method committing what it composed there)
is dropped. Found through Gio's router (backend/giosurface gotoline tests).

## The file's text being brought in is not unsaved (be-flake, 2026-11-23)

A merge (`external.go`) and a reload (`Reload`) commit the file's text to the buffer, then record
it as the file's under `d.mu` (`markSavedIfSame`, or `ext.base`). Between the two, `Modified` was
true; ui's poll makes a tab of every Modified file (R82), so a file only a multibuffer showed got a
tab by timing (testrig mb-disk-edges, mb-disk-deleted, mb-rebind-gone, mb-rebind-gone-closed: 7 in
150). `bringing(text)` marks the text across the window: a buffer holding exactly it is not
Modified; any other text (a keystroke in the window) is. A reload marks only a hashed read (only
that one is recorded as the file's after). Tests: `merge_modified_test.go` (the buffer delivers the
commit's event on the committing goroutine, inside the window: deterministic).

## What a close loses (R85, be-close, 2026-11-23)

- `Document.Unwritten`: modified (or the last save failed) and no save the person asked for
  is under way for this very text (one in flight of this revision: `writing`, or one asked to
  start when what runs ends). The program's close asks of it; a close waits for saves, so a
  document for which it is false loses nothing (R73.1).

## One reveal rule for every jump (tf-reveal, 2026-11-24)

- **Call `Editor.Jump(h, from, to)` for every jump** (go to line, definition, find next/previous,
  a place opened at lines, back, review item to file, a comment's place). It selects [from, to)
  and the next frame applies `JumpScroll` (viewport.go), the one decision: the rows of the range
  wholly in view, nothing scrolls; otherwise, a row cut by an edge included, the range's middle
  goes to the view's middle (its top at the top when taller than the view), clamped at the
  file's top (the end may scroll past, so the last line can be centred). `RevealOffset` (find
  while typing; caret stays) uses the same rule; in a List, `List.jumpSpan` applies it to a
  focused item's `Jump` and to `List.RevealOffset`. Other managers: call `Jump`, not
  `SelectRange`; test where a target landed with `Editor.RowInView(off)`.
- Not jumps, unchanged: typing, arrows, cmd-up/down (`touched`, least scroll with the keys'
  margin), a click's caret and an input's text selected (`SelectRange`), the review pane's item
  steps (head at the top, R69), entering a multibuffer excerpt (row kept where it was, R51(4)).
- State: `revealJump` marks a pending `needReveal` as a jump; it is applied in `settle` on the
  layout that frame paints (a screen above and below the range laid out first, so wrapped and
  long lines count as painted), so a jump into a file not laid out yet lands right. Any other
  caret change (`touched`) replaces it. A person's vertical scroll before that frame takes it
  back: `Editor.ScrolledVertically` / `List.ScrolledVertically`, called by the wheel when
  Delta.Y != 0 (a diagonal swipe counts; a purely sideways one does not) and to be called by
  a scrollbar drag. Before an editor's first frame the wheel is kept in `preScroll` and the
  first frame scrolls by it, so his scroll wins and is not lost.
- A range taller than the view (back to a long selection, cmd-J to a long comment): the
  caret's row is the target and is centred (`JumpClip`); the selection stays the whole range.
  After any jump the caret is on screen, so the next key does not throw the view to it
  (review of tf-reveal, fix round 1).
- Sideways too (tf-cols, 2026-11-24; the wide rule is keys-replace 753cfe36's, one rule for
  both): a jump's frame, wrap off, scrolls sideways. A range no wider than the view less the
  keys' margin is shown whole: to its start, then to its caret, each with the margin (`revealX`,
  the least scroll). A range wider than that puts its **start at the left margin**, the caret
  end off the right side (the caret is then not on screen). The jump's selection is not the
  person's (`hostSel`, set by `Jump` as by `HostSelected`; `PersonSelected` for his own carried
  from the review) until a frame painted all of it: every line's part with rows whole and every
  column inside the view's sides (`allSeen`, `seenRange(.., whole)` line by line). One column
  truth: `seenRange` in painted.go; `SeenRange` (replace) is it with "the start, then as much
  as fits", the comment keys with "every column". Until then the comment keys refuse
  (`SeenAsIs`); one that can never be on the screen whole (`SelectionFits`: taller than the
  view, or wider, wrap off) is refused with "select the part you mean yourself", not "press
  again" (R60a: no loop); fitting means the union of its lines' column spans fits (fix round 1).
  "Not his" is the selected bytes', not the last setter's (fix round 1): extending it with its
  anchor kept (shift-arrows, shift-click) keeps it, until a frame paints all of it; undo and
  redo put it back with the selection (`selRecord.host`); any other new selection is his. While
  it is not his and on the caret's line, a reveal shows its start too (an extension before the
  jump's frame took the jump's reveal). A frame asks the start's x only then, or on a jump's
  frame (settle laid out its rows): a frame never lays out a line for this bookkeeping
  (`TestZZRevColsFromLineLaidOutMidFrame`: that dropped the painted record every frame under
  an agent's stream). Front's ruling: scrolling through a taller-than-screen host selection
  does not make it his (`TestZZRevColsScrollThroughTallHostSel` documents it and fails). A
  wrapped line needs no column check beyond `seenRange`'s: a whole wrapped row is within the
  sides. A tab hanging past the edge at a soft break (`rowHang`) is only
  whitespace: the caret after it is within the sides, so it counts and no
  character goes unseen (attack: `TestTFColsAttackWrapped`).
- In a List (multibuffer, code view) the List places the rows of a reveal it takes and leaves the
  sides to the item (`Editor.sideReveal`, applied at the item's frame). Was: an excerpt with
  wrap turned off (the demo's wrap key, a host's binding) was never scrolled sideways, so a jump
  far right in it refused at every press (attack: `TestTFColsAttackExcerptLongLine`).
- A whole-line range (to at a line start) ends on the line before, so `kgz open a.go:10` does
  not count line 11. Tests: `reveal_test.go`, `reveal_list_test.go`, `ui/reveal_jump_test.go`.

## Pointer shape (2026-11-24, branch tf-pointer)

1. **Views say what is under a point; one function picks the shape.** `Editor.UnderAt` and
   `List.UnderAt` (`under.go`) answer from what the latest frame painted: text rows (I-beam),
   things every host acts on (header buttons, the comment button, gutter marks: hand), and kinds
   the host decides (`UnderHead`, `UnderNote`, `UnderBlock`, `UnderBox`). No view calls
   `SetCursor` any more (the editor's I-beam on a scale change and the comment button's hand/I-beam
   were removed). ui's `shapeAt` (`ui/pointershape.go`) follows the routing of a press and sets
   the shape after every frame and every pointer or wheel event.
2. **State:** the last pointer position only (`Workspace.ptr`), from the first pointer event
   till the pointer leaves (arrow). No shape is kept across frames.
3. **Arrow, not I-beam:** the gutter (numbers, marker column, an empty comment cell), the file
   pane's scrollbar lane (always, painted or not: the lane is a control, the brief asks arrow over it),
   the status strip, below the last line, between items. The comment box and the input slot are
   text fields: an I-beam over their whole text rect; the close prompt's slot takes no text:
   arrow, discard a hand.
4. **giosurface emits the cursor op after the paint**, not before: the shape the client sets in
   `Frame` is that frame's, and a replayed paint keeps the shape the frame's events set.
5. **Doubt:** the multibuffer's headers (search results) are arrows: a double click enters the
   file, a single click does nothing. A hand would promise a single click.

## Sticky function header (nav-sticky, 2026-11-24)

- Where: `Editor.Sticky` (ui sets it on every file-pane tab), a `.go` path, not embedded, not
  windowed. Multibuffer, review, search results, other languages: nothing (v1).
- When: the top row (the row at scroll y) is in a top-level func, method or type whose keyword
  line is wholly above the view (never the partly scrolled top row itself: review round 2).
  Doc comments, imports, the package clause and blank lines between declarations pin nothing.
- The band covers the top row; it does not push rows down. One row high (a row at every size),
  across the whole width (gutter included: the line number), `Tints.Heading`, a `Hairline` at its
  foot, text cut at whole glyphs with the usual cut fade. Text and gutter layers are clipped below
  it and rows wholly under it are not painted (no glyph is drawn where none of it shows); a row
  partly under it is cut by it as by the pane's edge (ui's size scan counts its foot as an edge).
- Not text: rows under it are not whole in `PaintedRows`/`aimLines` (so `SeenAsIs` and a comment
  key refuse the covered row), and every point reader returns none on it: `OffsetAt`,
  `CharAt`, `GutterAt`, `MarkAt`, `BoxAt`, `BlockRowAt`, `NoteRowAt`, `lineAt` (so the
  comment button and `CommentButtonAt`). `hit` and `lineAt(clamp)` clamp to the row below it (a
  drag onto it takes that row); the drag's top edge for autoscroll is its foot. `Aim` returns a
  point on it unchanged: the press is the band's.
- A press on it (any clicks, any modifiers) sets `bandPress` and nothing else; a drag does
  nothing; a release on it jumps (`Editor.Jump`, the one rule of a jump) to the start of the line
  it painted, mapped from the painted snapshot to now. If someone else changed that line since
  it was painted: "press again" (R84); the person's own edits count as seen.
- Landings, one rule (`usableView`, review rounds 2-3): in a Go file of the file pane under 8 MB
  every reveal fits and places its target in the view less its top row, whether or not the band
  is painted now (its parse may land after the reveal). Amended (fix-def, 2026-11-24): whether
  the target is already on screen is asked of the view as it is, and there the top row is
  reserved only if a band would be painted at that scroll (a declaration whose first line is
  wholly above the top row: `bandAt`) or may be (the revision's parse has not landed). A target
  on the top row with no such declaration does not scroll. A reveal that scrolls fits and places
  in the view less the row, as before (`usableView(click, moving)`; jumpTo, settle's
  `revealCaret`, showBox: each fit and its placement in one of the two views, never across). `usableView` returns that view (its y,
  height, and the reserve); settle's `RevealSpan` (margin cap, undo and RevealBelow spans),
  `jumpTo` (`jumpSpan`'s clip of a tall range, `JumpScroll`'s centre) and `showBox` all compute in
  it and scroll to the y found less the reserve: nothing measures in one view and places in
  another (round 3: a range fitting the view but not the view less a row lost its caret). A jump
  onto the top row there counts as off screen (centred). A click's reveal (`revealClick`, set by
  the pointer) reserves nothing: where the person pointed, never the band; a click on the top
  row must not scroll. A pane under 3 rows (`minRows`: the band plus a target row and a row of
  context) shows no band and reserves nothing. Scroll setters that are no reveal and keep their
  place: `keepPlace`, `normalizeScroll`, `scrollBy`, the pixel-mode restore (state.go),
  `setInner` and the List's excerpt anchor (embedded: no band). A comment key refused with the
  caret on the covered row reveals it as a key does (`UncoverCaret`).
- State: `paintedBand` (snapshot, line, its start, its text, rect), set by each frame, cleared by
  the next and by `ForgetAim`; `Document.decls` (`internal/godecl.Memo`, dropped at `Close`).
- Parsing (`internal/godecl`; review/gounits not reused: it imports changeset/diffcore): one
  whole go/parser parse per revision (AllErrors: past 10 errors it returns an empty file; lines by
  `PositionFor(p, false)`, never a //line directive's). A declaration counts only if it ended
  before the first error and the next began no later. Up to 48 KB (`SyncBytes`; 96 KB cost ~2.4 ms a parse) on the frame;
  above (to 8 MB, `MaxBytes`) off it for every revision, the first too (`safego.Go`, one at a
  time, the newest revision asked wins, an older result is dropped, the editor woken): no band
  until the current revision's parse lands (absent, never another revision's). `Close` drops the
  memo; a parse under way ends and keeps nothing. `Memo.Ready(rev)` says whether a revision is
  known (for the outline). History: a windowed parse (misread a cut in a string as an error) and
  then a reuse across changes with chunked storage were built and removed (manager ruling, size).
  While the declaration under the top row does not parse (`f(` typed open) there is no band.
- Tests: godecl against a plain parse (random texts with strings, runes, raw strings, comments,
  //line), `Try` elsewhere (newest wins, Drop mid-parse, the 96 KB edge); view against a fresh
  parse after every frame under random person/agent edits with parses landing off the frame
  (`sticky_race_test.go`, once under -race); landings incl. `Jump` onto the covered row.
- Cost (`sticky_perf_test.go`, STICKY_PERF=1, load average 20-27): over 48 KB a keystroke or an
  agent's edit plus frame costs as without the band (median ~0.06-0.12 ms; p99 mostly under
  2 ms, spikes to ~20 ms under load with and without the band); the band is gone while typing and
  back after a pause in ~3-7 ms (60 KB), ~40-130 ms (1 MB), ~170-240 ms (4 MB). At 40 KB (on the
  frame): ~1.1 ms median a revision, p99 ~6 ms (0.07 ms without the band).

## Pinned header (List, sticky-file-head, 2026-12-02)

- A header painted a second time, never a hidden or added row: heights, row numbers, the anchor
  and holds are the List's as they are, so pinning or unpinning moves nothing. The only state is
  the frame's paint record (`List.pin`: which head, its rect, its targets), like `vis` and `hits`.
- A snapshot opts in with `Pinning.PinHead(i)` (the review: one search of its segments; no item
  is walked, R102). Pins when the top item's group head is above it, or is the top item cut.
- Push: the first painted row of another group ends the pin where it begins. Items of the group
  under it get `Editor.cover`, the file tab's band with no line (sticky.go): not painted, not
  whole (SeenAsIs, comment keys), no point of their text. Header targets under it are cut away.
- A press on any header row (real or pinned) goes through one function (`headHitAt` + `headPress`).
  On a pinned copy: a path click (`CellDir`/`CellPath`) calls `OnPathClick(id, pinned=true)` (the host
  opens the file at `NearPin`); a tick or fold cell runs `OnAction` and holds the header where the pin
  painted it; a double-click on a pinned card's `CellPlace` calls `OnPlaceDouble`; elsewhere on the
  pin does nothing (piece 12 replaced piece 8's press-scrolls-to-top). Reveals (revealSpan, jumpSpan, ScrollToItem, boxes) fit their target below the
  head of its group (`pinRes`), whether or not a pin shows there now, as `usableView` does.
- Pins take at most a third of the view (`pinMax`, as the file tab's band in its shortest
  pane): a head wrapped taller at a narrow width does not pin.
- Holds land below them: a held row is never put under the pins that head it (applyHold), so
  "the top" a folded head goes to is the pins' foot. A size step inside a wrapped line with a pin
  painted keeps the row at the pins' foot (pinRowHold, liftHold), not the anchor's byte under it.
  The reader row (`ReaderRow`) skips a pinnable group or card header whose own item has a whole
  row visible in `[pinBottom, size.Y)` (`pinHeaderSkipped`), so `ScrollToItem` onto a file's first
  item or any item under the pins reports that item's row rather than its file or card head, while
  keep-place (`holdRow`) keeps the first whole row (including a top-aligned file head) and
  `changeHold` (`pinHoldFor`) switches to the deepest surviving row in that skipped-header chain
  whenever the held header left the new snapshot or that row moved before it or out of its group/card.
  A ghost inside its own file keeps the file pin, so its text can drop by its heading's growth.
- Two rows at most: under the group's pin, the head of the card (`PinCard`, a review item's
  heading) of the row at the group pin's foot, when that head's top is above the foot. The next
  card's row pushes it; another group's row pushes both. A press on its cells acts on that item as on
  the group's; a double-click on its `CellPlace` calls `OnPlaceDouble`; off its cells does nothing.
  Reveals reserve both.
- No pin for what has no body under it: a folded head (Item.Folded or HeadRow.Folded), a binary
  file's rows. Nothing points under the pins: the comment +, marks (CommentButton, MarkPoint,
  PaintedMarks), the first text an arrow enters; the lane gives the pin its right edge as a
  header row's. A drag held on the pins scrolls up, as on a file tab's band (edgeTick).

## Outline: the declaration crumb and its list (nav-outline, 2026-11-24)

- What: in the file pane's header, for a `.go` file, the crumbs end with one more after the file's
  name: the top-level declaration whose lines hold the main caret (`func Width`, `func (T) Width`,
  `type Box`), from the current revision (`Editor.DeclAtCaret`, the sticky header's memo,
  `godecl` public calls only). None on the package clause, imports, doc comments, between
  declarations, other languages, files past `godecl.MaxBytes`, or past a parse error (godecl's
  rule). Vars and consts count (`var a, b` names all of a spec's names). A parenthesised group
  (`type (`, `var (`, `const (`) is one declaration per spec, each its own lines (the spec's
  first line is its "keyword line", the outline's jump target and the band's line): the `(` and
  `)` lines, blanks and comments between specs are in none, and a line two declarations share
  (`type ( A int; B int )`) is in none (which one a column is in is not known by line: absent,
  never wrong; R87; nb-mdcrumbs). A method's receiver type is read from its func line, star and type
  parameters dropped; a receiver not all on that line or not one name reads `(…)`.
- Width (`HeaderSpec.Decl`, `placeCrumbs`; front's ruling 2026-11-24, replacing "it goes
  first"): what survives when short is the name (MinName runes), then the declaration's crumb
  (more than MinName runes of it, cut at its end), then the nearest directory, then farther ones;
  a farther directory needs the whole declaration first; the name's runes past MinName still
  rank below the nearest directory (R71a, unchanged). A directory crumb narrower than the
  declaration's least form may show without it, only when the declaration does not fit even with
  the Yield counters gone: for the declaration they fold to "+N" and then go uncounted
  (nb-mdcrumbs, review row 25; the directory alone still only folds them to "+N"). The Yield counters ("saved", Ln/Col) fold for
  the declaration's presence as they fold for the nearest crumb's; the others (agent state,
  conflicts, coverage) never go for any crumb. Only with Back 0 (stepped left, it gets what is
  left after the name). With no declaration the layout is the one before, path for path. In the
  tests (8 px shaper, `TestOutlineWidths`): at an 800 px pane it shows whole at size 13 and cut
  at 28, one pane or two; at 320 it does not fit at either size.
- The list (ui `outline.go`): a press on the crumb opens the crumbs' dropdown (`dirList` with
  `dir == outlineKey`, plus the revision it was read from; rows carry their line's start and a
  mark), read at the press with `Editor.Outline`: top-level funcs, methods and types in file
  order, the caret's on a selection tint and scrolled into view (the one difference from a
  directory list, which opens at its top). Painted, scrolled and closed by `paintDrop`,
  `scrollDrop`, `pressDrop`, esc and a press elsewhere, as a directory's; a second press on the
  crumb closes it; a directory crumb's press swaps lists.
- A row (fix round after review, replacing "a changed revision jumps nowhere"): a press is on
  the rows as last painted (`dirList.shown`), never on rows read since. A row is a declaration's
  identity: its label (kind, receiver, name) and how many rows above it share that label. At the
  press it is looked up in the current text's declarations, whatever changed since (an agent
  streaming below never stops it: R60a, R84 "a click is never refused because something else
  changed"): found, the caret alone to the start of its keyword line by `Editor.Jump` (the one
  reveal rule of every jump), one step of back, keys to the file; gone, one line "func X is no
  longer in the file" and the list read again; the current text still being parsed (big file),
  one line "the file's declarations are being read: press again", never an older text's
  offsets; no outline any more (grew past `MaxBytes`), the list closes and says so.
- The list closed (a jump, esc, a press elsewhere) but not yet painted closed: a press inside
  the rect it was last painted in does nothing (what is under it was never seen); the next
  frame clears the rect. Directory lists too.
- The close prompt (R85b) takes the pointer; the list (any dropdown) closes when it shows and
  is not painted while it shows, so it never covers "discard".
- Arrows: the right arrow stays right after the name and is the declaration's chevron (off
  while the name shows), so neither arrow moves when the caret enters or leaves a declaration
  (`TestRevOutlineDeclMovesTheRightArrow`). They can move only where the declaration's least
  form takes a directory crumb's room (narrow; the survival order).
- No outline without the crumb in v1: the file name's crumb opens nothing new. Command
  `outline.show` ("Go to symbol in file") opens the list while the crumb is painted, else does
  nothing; no keys (the keys manager binds JetBrains cmd-F12 / VS Code cmd-shift-O later), and
  `Keymap.Unbound` leaves out a command no preset or standalone table gives a key (it lists one
  whose key the host keeps). The embed README lists it with "—" (no key), as the other keyless commands.
- **Doubt:** two declarations with one label swapped by an edit jump by order (the nth),
  which follows the text, not the painted line.
- A big file (over `godecl.SyncBytes`, parsed off the frame by `Memo.Try`): the crumb is absent
  until the current revision is parsed, never an older revision's. The list opened before that
  holds one row, "reading the file's declarations" (`dirList.reading`; not pressable; `Busy`),
  and each paint of the dropdown asks again until it fills (the parse asks for a frame when it
  ends). `TestOutlineWhileParsing` runs it with every parse off the frame.

## A scrollbar you can grab, with marks (tf-scroll, 2026-11-24)

**Was:** the lane was painted only (a 12 px thumb in a 12 px lane); a press there put the caret
in the text under it. The List (review pane, search results) had no scrollbar at all.

- **One grip** (`scrollGrip`, scrollbar.go) for the file pane's editor and every `List`
  (listlane.go). The zone is `laneZone` = Lane + Unit (16 px) from the view's right edge. A
  primary press there on the thumb holds it where pressed; off the thumb the thumb centres on
  the press and is held at its middle. Each drag puts the held point under the pointer,
  whatever x it is at (out of the lane, out of the window), until the release, `CancelPress`,
  focus lost, or `Close`. The press is judged against the lane as last painted.
- **Never the text's:** any press in the zone (any button, clicks, modifiers) is the lane's,
  and so is the drag after it. Decided: the zone is dead **also when no thumb is painted**
  (the text fits): the never-rule wins over a click at the end of a long line there.
  `ui/frame.go pressLane` routes the press before anything else a press does (the comment box
  parking, R84 aim, find closing, marks); only the divider's grip wins where the two meet.
  Focus is not moved by a lane press. In a List with no thumb painted, a header row keeps its
  whole width (a press on a folded head's right end opens it, R69, `ui/zz_calib_fold_test`);
  text items stay out of reach from the zone.
- **Thumb:** at least `minThumb` = 2 x Lane (24 px); shown active (ThumbActive) while the
  pointer is in the zone or the thumb is held.
- **Height moving under a held thumb** (rows laid out, estimates made exact, wrap): the frame
  after re-aims from the pointer's y by the height as it is then (`reaim`), so the thumb stays
  under the pointer and the text moves instead.
- **Marks: one source.** `decor.Span.Tick` names a span's role in the lane (`change`, `find`);
  the view picks the colour (`Theme.tickColor`: Added, FindCurrent). Comments keep their
  gutter marks' colours and the caret its own. A span may carry a tick only (paints nothing
  else). Sources: find (ui/find.go), the review's added lines (reviewcomp Options.Added), a
  multibuffer's hits (mbuf live excerpts' focuses), and in the file pane the file's changed
  places, from its own diff against the review's base (ui/changediff.go, `changeMarks`).
- **Cost (fix round 1, 2026-11-24):** the lane's marks cost nothing per frame in proportion
  to their number. The file pane's span ticks are worked out once per (revision, text and
  lane height, `LaneKey`) and kept bucketed (one per lane px row per role); the pane gives
  them through `LaneSpans` (find's matches as find keeps them, the review's changed ranges:
  nothing merged), else the whole text's `Decor`. ui's key: the find (its matches slice),
  the comment book's version, the review snapshot. A List keeps its ticks as (item, share of
  the item) per (source snapshot, items' document revisions, `LaneKey`) and places them each
  frame by the item tops it walks anyway. It asks its items a few a frame (`listTickBudget`,
  2 ms), the ticks before staying shown, so a 500-hit search's first frame is not 500 items'
  windows (was 150-500 ms, `ui TestSearchFiveHundredOpenFast`; check fast, 2026-11-24).
- **Rule (tf-lanetick, 2026-11-24): the lane never shows a mark the same frame does not have,
  and does not blink.** A List keeps each item's ticks with the document revision and
  `LaneKey` they were asked at; a frame shows an item's ticks only if both are its own. An item
  whose ticks went stale (an edit in it, a key change: a comment, a draft typed, a find) and
  that has any is asked again in that same frame, whatever the budget: they are the items that
  mark something, and their windows are kept per revision and snapshot, so a key change in a
  500-hit list costs ~6 ms. Items with no ticks are asked a few a frame (2 ms): a new mark may
  come a few frames late. A new source snapshot alone keeps the ticks shown and asks again
  within the budget (the same items mark the same things; places may move). Was (round 1):
  any key change dropped the whole set (blink while typing a draft), and a text edit kept a
  reverted change's tick (`zz_revlt_lanetick_test`, both). `TestListLaneNeverShowsAGoneComment`
  (one item a frame, no clock) still holds; the file view asks its comments' marks every
  frame (`TestFileLaneCommentsInStepWithTheFrame`). Was: whole-file `Decor` every frame, 16-35 ms per
  drag frame with find on 200k lines (not a cost before the lane: with find on and no lane,
  frames asked only the rows in view). Now 0.7 ms median, under 1 ms p90; a keystroke with
  10,000 matches on 200k lines 5.5 ms median against 2.7 ms with no lane ticks.
- **Beneath what is painted over a pane:** a press goes to the zone only after quick open,
  the breadcrumb dropdown, the find box and the comment box (paneAt) have had it, and a box
  painted in the text (`BoxAt`, the file pane's or a List item's) or the sticky header's band
  (`onBand`) wins over the zone.
- **Wrap (fix round 1):** with the file pane's lane, the rows and their one free cell end short
  of the zone: no text cell is ever under it. The wrap harness is widened by the zone, so its
  widths give the same cells, and runs with the lane on.
- **Two sides (tabs A/B, 2026-11-24):** each side's lane is its view's: the List it shows, else
  its file's editor (`ui/frame.go scrollZoneAt`); the divider's grip between the sides wins over
  the left side's zone; the right side's zone runs to the window's edge.
- **Not done: a List's items.** Their rows still run up to one cell from the edge, so ~8 px of
  a full wrapped row's last cell lies under the List's zone. Wrapping them short of it moved
  wrap points onto two bugs that exist on `editor` at other narrow widths (shown by taking 16
  px off the width there): back from definitions in a narrow multibuffer lands a row off
  (`ui/defland_test` narrow/a multibuffer excerpt, at 2*minPane-17), and at a wrap width at its
  4-cell floor a review item's last row is not painted after two frames
  (`ui/zz_tfws_attack_test` combined, at 288 px). Those first.
- **Doubt:** with no `LaneKey` (a host that sets none) the marks are asked every frame.
- **Doubt:** mark ticks do not take a press (clicking a tick does not jump to it).
- **With tf-reveal and tf-pointer:** a lane press that scrolls and every drag call
  `ScrolledVertically` (a pending jump does not take the view back). The shape: the zone
  (16 px, `InLane`, the same test as a press) is checked first in `UnderAt` and is an arrow,
  thumb or not; a held thumb is `Dragging` with an arrow wherever the pointer goes.

## Input-method sync: one gate per window (h7, 2026-11-24, design 18)

- The platform's picture of the text is the window's, not an editor's: `IMEGate` (imegate.go), one per
  window (the workspace's; a List's or an Editor's own when that is the whole client). It replays the
  platform's own edits (Gio's editorState) and is told the truth only at a report (`Selection`) with no
  composition open in the editor with the keys. A call reaches the editor by identity (selection, composing
  range, last insertion), by offset only while the picture is that editor's text (same editor, same
  revision, changed since only by the platform's own edits made exactly), else not at all, with one line.
  Rejected: converting offsets through the log and a diff list (plat, imeSnap): every divergence needed
  a patch and three BIGs came through them.
- The editor keeps the marked range and the slots (what the platform's last edit put in at each cursor;
  while composing, the suspended ranges). `HandOver` is gone: the keys moving is the gate's business.
- Endings: another writer's edit touching the marked text cancels at the next sync, and only what is left
  of the composition's own text is taken back (`markLeft`): an agent's text inside it stays (attack
  found it). A refused update or commit cancels where the editor may still edit, else keeps it as typed
  (R87). The person's own moves keep it as typed. An edit of a range outside the composition while
  composing (only in step) ends it as typed first.
- Fix round 1 (manager's ruling): an edit touching what *any* composing cursor holds, suspended ones
  included, cancels. A touched cursor gets nothing back (no original glued to another line); what is left
  of every touched cursor's own text is taken back, the other writer's text stays. Two byte-identical
  reviewer tests ask the opposite and are named for the manager to retire: zz_review2_edit_test.go:89
  and zz_revh7_gate_test.go:61-62.
- A composition has a name (`markID`, from `imeComps`). The gate holds the platform's composing range to
  be the editor's only while the editor holds that composition: an ended one's re-sent mark, update or
  commit is dropped whatever the offsets say, and the next report then gives a caret at an end of the
  platform's composing range, so Gio discards it (its next key is plain typing at the editor's caret).
- An editor made again (a List at a new scale) takes the whole composition (`takeComposition`); an editor
  a List lets go (an item gone, one not kept) cancels it with a line first. Nothing keeps the cursors
  without the composition.
- The caret after a commit is decided in one place, `closeWith(false)`: after the whole committed text
  (the marked range's end), at every cursor, before its transaction (and by its `rebased` rule if another
  writer's entry comes between). Every commit reaches it: Gio's and ibus's commit is an edit of the
  composing range then a cleared composing range (`SetMarkedRange` empty), equal, shorter, longer, after
  a clause selection, at one cursor or several. In a composition the editor's main caret is the input
  method's, always (`SetSelection` inside its composing range is applied, echo or not). Round 1's
  correction in `imeEdit` stays only for an edit outside any composition (the stored edit is trimmed).
- Fix round 2: a window that stops showing what any composing cursor holds cancels (not only the main
  one's). A composition another writer cancelled leaves its line (`imeLine`) for a List to say once.
- Final review round: the one rule for every call of the platform's, stale or not (imegate.go,
  `classify`). It is read against the platform's own picture on its raw offsets, before any clamping,
  and touches only what it names there: its composing range (or runes inside it) only while the text
  with the keys holds that composition by name; exactly its selection, outside any composing range, as
  typing at that text's caret; exactly its last insertion as that keystroke; nothing else, ever, with
  one line. No offset of the platform's is used as an offset of the editor's: a picture equal to the
  editor's text can still be newer than the range an input method remembered (AppKit's press-and-hold
  range taken before an agent's edit above). Where a close leaves the carets is never the platform's:
  `closeWith` (commit: after the committed text; cancel: where the composition was) and
  `endComposition` (as typed: after the marked text) decide it. Reports: the truth, except while the
  text with the keys holds the platform's composition, or while the platform goes on with one no text
  holds after a report told it the truth without contradicting it (then its own picture, until it ends
  that composition itself); a report whose selection contradicts the platform's composition leaves it
  "discarding" (Gio's discardMarkedText comes before its "none", so a commit may still name the old
  range). The round-1 nudge is gone: telling Gio mid-composition let its commit land as plain typing.
- An Editor's own gate (its port methods, called by Go code: tests, cmd/kgz) is code's API, not a
  platform: `offsetsOK` lets it use a range that is no identity by offset while its picture is the
  editor's text, never while or right after the platform composes what no text holds (`staleOffsets`,
  until its next identity call). Tests across ui use `ed.ReplaceText(offsets)` as an editing API
  (reviewer files among them); the window's gates (workspace, List, cmd/kgz -bare) keep the one rule,
  offsets never. No platform is ever handed an Editor's own gate. A test that edits through the
  window's port by offset is refused like a stale call; it edits through the editor's own instead.
- Merged with keys-held (be22948e): its box hand-over (`HandOver`, `lostIME`, `lateCommit`) is the
  gate's ended composition. ui asks `EndedComposition(a, b)` before ending a held key: the commit of a
  composition no text holds is no key of the person's. R94's undo mark (`dirtyBy`) is set where a call
  reaches an editor through the gate, not for a dropped ended commit.
- A caret the platform puts at one end of its own selection is that end of every one of the editor's
  selections (identity: its selection stands for the editor's). Without it, the refused move left the
  platform's caret as "its selection", and its next key typed over the editor's whole selection (h10's
  rig, TestH10RefusingSleepDuringComposition). A caret anywhere else still moves nothing.
- The composition is carried through every entry while its cancel is pending (`markHit` stays set until
  it is closed), and what a keystroke typed at a cursor is read from the caret, else from where the
  layer edited (a key typed before a combining mark joins its cluster).
- An Editor's own port methods are its own gate. In a window they are not the platform's; ui code asks
  `Composing()` instead of `MarkedRange()`, and the close prompt clears its box with `Clear()`.
## The blink is timed by the frame clock alone (h6, 2026-11-24)

The caret's blink was started on the wall clock (`time.Now()` in touched, focus, IME, a list's
drag) and on the frame clock at the first frame, and always read on the frame clock (`idle :=
f.Now - blinkStart`). With any distance between the two clocks the caret's phase after a start
was set by that distance: no caret right after a key or in the first frame, or (a clock behind)
an idle stop that never came and a redraw every 530 ms for good. Now every start made between
frames is pending (`restartBlink`: zero) and the next paint stamps it with `f.Now`; a frame
clock gone back restarts it. So the frame after focus or a key shows the caret whatever the
clock, the blink stops 15 s after the last start, and tests that paint on a fixed old clock are
right as they were (they never mixed clocks; the wall-clock starts did).
`Theme.SolidCaret` draws carets that do not blink and asks no redraw for them: a host's
setting, and the scenario rig's (testrig/DECISIONS.md, h6).
- (round 3) The pending start is stamped where the caret is read, not at the top of the frame:
  a start made in the frame before the read is shown in it, and one made after the read asks
  for the next frame (Frame's deferred Invalidate), so no start waits for unrelated input.
- (round 3) A header's Quiet counter gives way to the counters after it before any of them folds
  into "+N" (`placeCounters`'s yield pass): before, a passing note took the room, then lost its
  own place to the "+N" and was dropped, and the header showed "+1" for counters that had room
  (mb-enter `entered`, comment-button `drag`).

## Expand selection without a parser; select all occurrences; matching bracket (keys-select, 2026-11-24)

`smartselect.go`. Commands `select.expand`, `select.shrink`, `select.allOccurrences`,
`cursor.matchingBracket`; keys per the keys table: standalone and VS Code ctrl-cmd-shift-right /
left, cmd-shift-L, cmd-shift-\; JetBrains alt-up / alt-down, ctrl-cmd-G, ctrl-M (its derive drops
the four VS Code keys). None edits; each acts on every cursor.

1. **Expand is the smallest step strictly around each range**, of: the word at it (word
   characters; a caret touching a word takes it, else the run of punctuation), the inside of the
   string or line comment it is in and then the whole string or comment, the nearest bracket pair
   around it (inside, then with the brackets; an opener at its start counts), its lines (from the
   first one's text after the indentation to the last one's end), the indentation block (lines
   at its indentation or deeper; then the parent line above with less indentation and what is
   deeper below it, and so on out), the whole text. Smallest-first is how the steps order
   themselves: in a Go body the statement's line and its block of statements come before the
   braces' inside, which comes before the `func` line holding them. A name before a call is a
   word; the call `f(...)` is not a step (no parser).
2. **How far it goes without a parser (stated):** brackets are ( ) [ ] { }, paired by kind
   (a stray bracket of another kind does not stop a pair). Strings are "...", `...` and '...'
   on one line, with backslash escapes except in `...` (so `"a\"(b"` is one string); a ' after a
   letter or digit is an apostrophe. A bracket inside a string or a line comment does not count
   from outside; from a caret inside one, only that string's or comment's brackets count. The line
   comment is the file's (`lineComment`: // or #, # only at a line start or after a blank).
   **Not known:** block comments (`/* ) */` counts its bracket), strings across lines (Go raw
   strings, Python triple quotes), char literals that are not '...' shaped (Rust lifetimes `'a`
   can pair with a later '), language rules (markdown emphasis, YAML flow). Indentation counts a
   tab as four columns.
   **Reach:** the steps are worked out cheapest first, and the bracket and block scans read only
   as far as a step smaller than the best so far could reach (`brScan.narrow`, `blockStep`'s
   size), never more than `maxScan` (1 MB) each way: a pair or block reaching further is no step
   (expand goes on to the file; the bracket jump says there is none). Each scan reads its text
   once (one Slice) and lexes it; no per-line rope lookups (they cost seconds at 10 MB). A line is
   lexed only up to the end of the window asked about, recording only what reaches into it (the
   text before is read just to know where strings are; `lexLine`'s from/to), pairs are found by
   walking the lexed bracket array, and the word step reads runes through a cursor, not a
   copy of the line. A 5 MB one-line file: every press under the 50 ms bar
   (`TestRevExpandOneLongLine`, review round 1; the line-to-file press was 230 ms). 10 MB of
   short lines: the slowest press ~45 ms, at the line-to-file step (`TestExpandBigFile`, not
   -short).
3. **The stack** (`Editor.grow`, `growState`): the selections before each expand of one run of
   presses, stamped with the revision and the selection the latest expand or shrink left. Shrink
   restores the set exactly (ranges, main, first). It ends on any other command that moves or
   edits (`Exec`), an edit by anyone (the revision), any other selection change (a click, the
   input method: the selection differs), focus loss. Shrink with nothing to take back fails.
   Overlapping results merge (selection.Set's normalise; main and first carried), and shrink
   gives the cursors back.
4. **Select all occurrences** searches the text shown (an excerpt: its lines only; a hidden window:
   nothing) in one pass over the rope's chunks, case-sensitive, plain text (no regex). A caret's
   word is matched as a whole word; a selection's text anywhere. Occurrences never overlap: left
   of the main range only ones ending by its start, then the main range, then right of it (as VS
   Code; "aaaa" with "aa" at 1..3 keeps 1..3 alone). Every range takes the main one's direction.
   The main range stays the one it was and becomes the first too (esc keeps it) (review round 1). More than 100 000 occurrences: nothing selected,
   said. 5 243 matches in 10 MB: ~9 ms (`TestSelectAllOccurrencesBig`, not -short). For this,
   `snapOff` answers at once from the two runes around the place (`quickStop`): two ASCII bytes
   that are not CR LF, or any pair whose first rune is not a ZWJ, a regional indicator or a mark
   (the only cluster rules that look further back need one of those), decided by `SnapStop` on the
   two runes. Otherwise the line is read as before. So setSel of thousands of ranges no longer reads
   each line (130 ms in ASCII and in Japanese before; ~7 ms now). `TestQuickStopAgreesWithSnap`
   checks it never calls a place a stop that the full rule does not. **Doubt:** add next occurrence (cmd-D) is still a plain
   substring search after a caret's word, so after select all it adds `foo` inside `foobar`;
   VS Code's would not. Not changed here.
5. **Matching bracket** per cursor (its head): the bracket after the caret goes to just before
   its partner, else the bracket before it to just after its partner, else the nearest pair around
   it to just before its closer (from inside a string or comment with no bracket of its own: the
   pair around the string). So the press after a jump comes back. A bracket with no partner is
   no bracket; a cursor with nothing stays; none moving fails, said. Shown by the jump rule: one
   cursor through `Editor.Jump`, several through `jumpSel` (the same `placeSel` Jump uses, with
   the main one revealed); the command is FlagQuiet so Exec's key reveal does not replace it.
6. JetBrains' alt-up / alt-down are expand and shrink everywhere since keys-fix moved the
   excerpt's commands to ctrl-alt-up / down (closed 2026-11-24).
7. **Unseen stays unseen (R84, second review; since R93 by `SeenAsIs` alone, `hostSel` and `keepUnseen` gone, see R93 below).** A selection the person has not seen whole
   (`hostSel`: a host's or a jump's, not yet painted all) that expand, shrink or select all start
   from gives a selection that is not his either, until a frame paints it all (`keepUnseen`, the
   one rule for the three; matching bracket moves carets through `Jump`, which sets it). So the
   comment key never quotes columns he did not see because a selection command regrouped them.
8. **Second review's smaller fixes.** A refused occurrence (not on caret stops: 🇦🇦 inside
   🇧🇦🇦🇦) does not hide one overlapping it (`findAll` goes on one byte later). The 100 000 cap
   counts the main range and the ones before it. A caret touching a quote (before the opening, after
   the closing) gets the string as a step (`regionsAt` takes strings that touch it). A 5 MB line:
   the lexer keeps restart places outside strings every 64 KB of a long line, per revision
   (`lineMarks`, `Editor.lexMarks`), so a press lexes from the nearest one, not from the line's
   start; and when the best step is one byte more than the selection (a line and the file's last
   newline) nothing is scanned. Every press at the end of a 5 MB line under 41 ms.
9. **Third review (select2).** A quote or bracket is no part of a punctuation run (`wordClass`),
   and a caret touching a string's quote gets the string before the punctuation beside it
   (`Println(|"hi")`, `"a"|, nil`: the string, not `("` or `",`). Speed with several cursors on long
   lines: the lexer marks and the line's text are kept per line (two cursors on two 5 MB lines no
   longer wipe each other's), at most 32 MB of text (`lineMarks.text`); the string check lexes only
   to the selection's start; pairs are found in one pass with a stack per kind (`pairStream`, same
   answers as the recorded scan: `TestPairStreamAgrees`), recording neither brackets nor strings; a
   block of long lines reads their indentation by cursor. Two 5 MB lines, the lines-to-file press:
   ~18 ms of CPU (was ~46).


6. **Doubt:** JetBrains' alt-up / alt-down are still the excerpt's workspace commands on this base
   (`TestJetBrainsTextTable` fails on it): the workspace runs them first, so in an excerpt and in
   the comment box (where the key closes the box) expand and shrink do not reach the text under
   JetBrains until that preset's excerpt keys move (keys-fix). The file pane is not affected.

## Line commands (2026-11-24, branch keys-lines)

1. **Commands** (`linecmds.go`, registered beside edit.indent): `edit.moveLineUp/Down`,
   `edit.duplicate` (JetBrains: each selection copied after itself and selected there, else the
   line below, caret on the copy), `edit.copyLineDown/Up` (VS Code), `edit.deleteLine`,
   `edit.insertLineBelow/Above`. Ids in `LineCommands`; the presets bind them (presets.go, add
   lists only). MacKeymap (standalone) does not: its keys today are the workspace's (alt-up/down
   excerpt, cmd-enter send, cmd-shift-K box); standalone takes the VS Code table in job 3.
2. **One press, one transaction** (`commit`, GroupNew): one undo step whatever the cursors; no
   new undo mechanism. Holding the key: one step per press (as VS Code and JetBrains, believed;
   not checked against them here).
3. **Lines acted on** are selectedLines' (a selection ending at a line's start does not touch
   it); lines several cursors share are acted on once. Move and delete join neighbouring lines
   into one block; copy and insert act on each run of overlapping ranges.
4. **A move does not rewrite the moved lines**: the neighbour is taken out on one side and put
   back on the other, so markers on the moved lines (a comment, a draft) stay on them. The
   entry says it puts the neighbour's bytes back (`buffer.Tx.Restores`, Entry 0, one per piece:
   at the text's end the neighbour and its break go back in two pieces), so the neighbour's
   comments go with it, and undo and redo put every anchor back (b-ghost; marker DECISIONS 7a).
5. **Endings**: a moved or copied line keeps its own terminator; a CRLF pair is never split;
   a break a command adds is `eol()`. A last line without a break stays without one (the
   neighbour comes over with the break in front).
6. **Edges**: the text's first and last lines, or an excerpt's window (never past it: the move
   at its edge fails with "not moved: this excerpt shows no line above/below"; at the text's
   own edge nothing is said). If any block is at the edge nothing moves. Delete at the window's
   (or text's) last line takes the break before it; a window's only lines deleted leave one
   empty line.
7. **Selections** stay on the moved text (bias per range end: at the block's start after what
   goes in, elsewhere before), go onto the copy, or become one caret per deleted run at the
   first cursor's column (bytes, clipped to a character) on the line that comes up.
8. **Undo's caret rule** (`caretAtChange`, viewundo.go) was widened for these: a change at a
   line's start also touches the line before. An undo gives back the selection the group was
   made from if any of its lines is at the change, however tall (fix round: copy line up on a
   tall block). A redo's record (the selection before its undo, maybe a select-all) counts
   whole only if the view shows it whole, else by its caret's line (`zzrev-togglecomment-redo`).
   **Doubt**: after undoing a tall block's line command the view follows the caret at the
   block's far end, so the change at its other edge may be off screen.
9. **A move carries comments; R90(4) retired** (b-ghost, 2026-11-24; fix round 1 per the
   manager's ruling). A comment wholly inside the moved lines or the line jumped over goes with
   its text; one over moved lines and lines that stay (R56b, a draft over several lines), or over
   the block's last break at the text's end, is **refused**, never stretched, squeezed or dropped
   (R84, R90(3)): `moveTears` runs each comment the move meets through the move as its marker will
   go (`marker.Mark.Through`) and refuses unless it comes out on exactly its bytes; the sentence
   names that comment's first line; any caret's refusal stops the whole move, held or not. A
   comment on an empty line whose break a move gives to another line (the last line moved up past
   it) is detached, as admitted, and undo brings it back. A point comment must stay before its
   byte; one at the text's end is refused whenever the move reaches it. At an excerpt's edge the
   neighbour moves with its own break (the window allows a move to take the break at its edge out
   and put it back: `inWindow(.., moves)`). The Tx says `Moves`, so the buffer does not refine it
   (a line diff would change which bytes moved). `commentIn` and `commentAtEnd` are deleted.
   Tests retired: `TestLineMoveRefusedOverComment` (view) and
   `TestLineMoveRefusedOverSentCommentThenCommentKey` (ui, now `...OverSentComment...`: it carries).
- **R93: commenting acts on what the latest frame showed whole, whoever made the selection**
  (front, 2026-11-25; replaces tf-seen1's whose-a-selection-is flag and its four rounds of rules).
  `SeenAsIs(from, to, selected)` is the one answer the comment gestures ask (ui `codeMoved`): a
  selection only if the latest frame painted every byte of it between the sides, on rows
  painted whole (below the sticky band: rows under it are not whole), its lines changed by no
  one since, the person included (`allSeen`, `seenRange(.., whole)`; his edit is shown by the
  next frame); else ui says "no comment: the selection is not all on screen. Select the part you
  mean, or comment with nothing selected for the caret's line." (never "press again": a tall or
  wide one is never all on screen). No selection (the caret's line, a gutter drag): the lines
  painted as they are, his own edits counting as seen on the lines they touch (R90(1),
  `ownSpans`); refused with "press again". Comment boxes are rows between lines, not over them.
  Removed with the flag: `selection.Set.Placed`/`WithPlaced`, `madePlaced`, the Frame's clearing,
  `navPlace.placed`, `pendSel.placed`, `suspPlaced`, `platView.mainPlaced`, `editsInside`, the
  cancel and select.all rules. Kept: `SelectFrom` (copies keep their direction), `HostSelected`
  and `PersonSelected` (do nothing, for hosts), `HostSel` (on demand: the latest frame did not show
  all of the selection), `SelectionFits` (a query), jumps revealing columns, seen as the bytes
  painted.
- **Seen is the bytes as painted** (fix rounds 1-2, front): `PaintedLine.SeenFrom..SeenTo` and
  `SeenMore` are the bytes a frame showed whole between the sides, recorded while painting
  (`seenBytes`): wrapped at a width the text area holds, the rows' bytes (a blank or tab hanging
  past the edge at a soft break shows no text); otherwise (not wrapped, or a pane narrower than
  a wrapped row's four cells, whose rows run past the edge) only clusters wholly between the
  sides, so the spans can be several. `seenRange` asks whether a range lies in one span, never
  rows or x from the layout now: a fence opened above (markdown hang), a new font or size (the
  aim record is kept through a size change, R78), wrap turned off or a new width, rewrap or
  restyle the line without painting it. Highlighting does not change widths in code; folds are
  whole List items. Only replace's wide case still measures x, for "from its start as much as
  fits", after its start byte was checked painted.


## Line commands, fix round (keys-lines2, 2026-11-24)

1. **The refusal counts an anchor of no width anywhere in a deleted span, its ends included**
   (`commentIn`): a comment on the empty last line sits at the text's end, the end of the span a
   move down over it deletes. Before, only one strictly inside counted, and the comment landed on
   the moved code line (reviewer, `zz_neon_lines_eofcomment_test.go`). *b-ghost:* replaced
   by `moveTears` (line commands 9), which still refuses this case.
2. **Insert line below / above on a line of enter's blanks** (an autoLine) leaves that line empty
   in the same edit, its blanks going to the new line, as enter does (R87; `insertLine`). Before,
   the marker was dropped as "his" and the blanks stayed.

## RevealOffset gives way to the caret (nb-find, 2026-11-24)

`RevealOffset` (find's match while the query is typed, the caret staying) is taken back by any
caret move (`touched`, `placeSel`) and, in a `List`, by a press or the focused item's caret
reveal in the same frame: the caret is what is shown. `List.EditorOf` makes the editor of an item
folded when painted and open now (`itemNow`); the next frame's `take` keeps it.

## A save in doubt is saved at its own revision (h8, 2026-11-24)

"Saved" (and a close that asks nothing) holds only when the buffer's text is what the store last
confirmed. The confirmed state is a pair: `savedRev` (or, when no revision can be the file's, the
kept text `ext.base`) with `seen.Hash`. Before: when a save whose answer was lost (`ErrUnknownOutcome`)
was later read back from disk, `look` moved `seen` to its bytes and set `SaveSaved` but left
`savedRev` where it was if the buffer had moved on; undoing to the text before the save then showed
"saved" over a disk that held the save's text (independent review). Now each save in doubt keeps the
snapshot and format it wrote (`doubt`); when its hash is read back, `savedRev` becomes that
snapshot's revision. If a newer revision was confirmed since (`Buffer.MarkSaved` refuses to go
back), the snapshot's text is kept as the file's text, as after a merge beside unsaved text, so the
person's newer text shows as unsaved. Saves in doubt after the landed one stay in doubt (a host
store may land them out of order); a failure is cleared only if no save ended after the landed one
(`saveSeq`). Fix round (rev-h8): every place that moves `seen` moves the pair with it through
one helper, `savedAt(snapshot)`, naming the revision whose text the file holds, not the buffer's
head: `write` (the snapshot written), `look` (the landed save's snapshot), `Reload` (the revision
the reload committed: a keystroke between the commit and the record left `savedRev` at the text
before the reload), `markSavedIfSame` (the head, when it encodes to the file's bytes); `merge` keeps
the file's text (`ext.base`) when no revision holds it. While any save is in doubt the file is not
saved: `Unwritten`, `SaveOwed` and `InDoubt` say so, `Status` keeps the failure, neither
`markSavedIfSame` nor `Reload` clears it, and ui's `Dirty`/`UnsavedNow` and embed's Close (which
saves again) count it. A save in doubt of the bytes the file is seen to hold is dropped (landed or
not, those bytes are there).
- **Replace** (keys-replace, 2026-11-24): `Editor.Replace(h, base, edits, ReplaceOpts)` is find's
  replace: the person's one undo group through `commit` (same refusals), stale when the text left
  `base` or a change lands under the edits (the R39 carry-over is off for it), `Seen` asks
  `SeenAsIs` of every edit first, `Shown` skips the window check (the caller checked the excerpts).
  `editPoints` places many edits' start and end points in one pass for `patchLines` and
  `spliceTree` (218k OffsetToPoint calls were ~150 ms).
- **Replace fix round** (2026-11-24): `ReplaceOpts.Seen` asks `SeenRange`, not `SeenAsIs`: the
  match's own columns inside the view's sides as painted (`aimX`), its rows whole, and its line
  untouched by any entry since that frame, the person's own included. **Doubt** (reported, not
  fixed): `SeenAsIs` (R84's comment key, ui/comments.go) checks lines, not columns, so a host or
  jump selection far right of a painted line's start passes on a cut line. The undo path's
  `seen` and `unseenNote` place sorted ranges in one pass (`unpainted`), cached per paint record.
- **Replace fix round 2** (2026-11-24): `SeenRange(from, to int) bool`, final meaning (the front's
  ruling): one line, unchanged since the latest frame by anyone; its rows painted whole; its start
  column painted, and from there as much of it as fits (all of it, or the view's width less the
  reveal's left margin, `aimX[2]`). To match, a jump (`Jump`) to a range wider than the view less
  that margin puts the range's start at the left margin instead of revealing its end. A long
  line's layout no longer follows more than `longFollow` (4096) edits of one change: it is laid out
  again (a replace all on one 10 MB line went from ~1 s to ~70 ms).
- **Replace fix round 3** (keys-replace2, 2026-11-24, the front's narrowest rule): replace's enter
  asks `startSeen(at)` (replace.go), not `SeenRange`: the match's start byte inside what the
  latest frame painted whole of its line, and the line byte for byte as painted, whoever edited
  since. Nothing is asked of the rest of the match, so the show press (Jump) is always followed by
  a replace, whatever the font advance, the line's length or the wrap. `SeenRange` keeps its
  meaning (no caller in production now but tests), with a pixel of slack for scrollX's rounding;
  the comment key (`allSeen`, whole) is untouched. A jump to a wide range on a long line keeps its
  start through the piece-layout retries (editor.go: `wide`).



## A marked blank past the edge cuts the line (nb-review round 1, 2026-11-24)

- Wrapped, blanks at a soft break stay on the row they end, past its edge if need be. A plain
  space draws nothing there; a tab draws a mark, and so does a space drawn visibly
  (decor.Span.Blanks, RowBlock.Blanks: the review's rows). Any of those past the edge is not
  seen (`rowHang`, below; R115 removed the review's own record of it, `PaintedLine.Cut`).
- Plain spaces at a soft break (prose in the file pane) still cut nothing: they draw nothing
  anywhere, and cutting them would make undo and comments refuse ordinary wrapped lines.
- After R93 (rebase onto editor baea2305): one predicate, `Editor.rowHang`, decides what of a
  wrapped row was drawn inside the edge: SeenFrom..SeenTo (R93's, the comment gestures'; the
  review's PaintedLine.Cut / From..To went with R115), whose span on such a row
  ends before the first marked blank past the edge. Plain spaces past the edge stay seen in R93's
  record, as R93 has them; they cut nothing in either.
- SelectionFits asks the same rule (hangsIn → rowHang): wrapped, a selection holding a marked blank past the edge, or the rest of its row, does not fit, so the comment gestures say "select the part you mean", never "press again" (R60a; try-fixes' TestTFColsAttackWrapped).

## One close state per document (h13-closestate, 2026-11-24)

`Document.CloseState()` (closestate.go) is the one answer every close path reads: what the file
holds of the text (Kept: clean, unsaved, in doubt, discarded) and what runs on it (Flight: none,
save, reload, merge, discard), plus Writing (a save of the text as it is now is under way or
asked). It is derived under the document's lock from the fields its saves, reloads, merges and
discards write; nothing outside computes its own. Readers: Unsaved (Dirty, the tab's dot, the
header), Pending (Close waits, Sleep refuses: Unsaved or a save in flight), Owed (stays a tab),
Asks (the close prompt; a discarded document asks nothing).

The discard moved here from ui (h10b/h10c's `w.discards`): `Discard` drops a save asked before
and refuses every later one (saveLocked), so no path writes discarded text (save-all, a queued
save after a merge, Close); its reload (`ReloadSince`, never over the person's typing since)
starts at once or when what runs ends (`end`), up to 8 tries. It ends when the reload lands,
when the person types again, or on `Undiscard` (reopened: by the ruling, the person's again).


## Markdown Direct Prose Editing — Phase 1A (2026-11-25)

- **Incremental `mdstyle.Doc` (`view/mdstyle/`):** `Line.first` deleted; lines live in a gap buffer (`lineBuf`) so local splices avoid O(N) memmoves; block scanning streams directly from `rope.Chunks` (never `t.String()` or `r.Line(i).String()`) capped at `longLineBytes = 4096` with zero-alloc `countCells`/`delimRow`. Two-slot monotonic state (`slots[0]` head, `slots[1]` older snapshot) prevents split-tab/excerpt backward reparse ping-pong. Inline parsing fixes `emphasis()` (`len(ds)-bottom`) and `linkEnd()` (`noCloseParen` + CommonMark 32-depth paren cap), caps multi-line units at 16 KB / 64 lines with line-local fallback, and caches by paragraph content in a 512 KB byte-bounded LRU.
- **Per-line variable heights & metrics (`Editor.Prose`):** `Editor.Prose` defaults `false` (`view.List` keeps it `false`). Five metric slots (body 1.00×, H1 1.60×, H2 1.35×, H3 1.15×, code 1.00×) scale with `e.Font.Size` on R78 zoom; `rowtree.Tree.ResetRowHeights()` clears stale custom heights in O(visited nodes) inside `reshape()` without changing `rowtree` internals. `lnAt` sets row heights lazily (passing `0` for default-height lines to preserve RLE coalescing). `measureDown`/`measureUp` subtract per-line `hs.RowHeight(line)` and `scrollGrip.reaim` caps consecutive reaims at 2 frames.
- **R84, R91 & caret-pin scroll:** `PaintedLine` stores per-line `RowH`/`TextTop`/`TextBot` (replacing scalar `paintedState.aimH`) so `Aim()`, `visibleY()`, `whole()`, and `SelectionFits()` stay exact on tall headings. `Editor.CaretGeom()` uses the caret line's own metrics. While focused in Prose Mode with the caret visible, foreign edits arm `caretPin` to keep the caret row's screen Y at 0 px drift across layout-height shifts above it.

## Markdown Direct Prose Editing — Phase 1B (2026-11-25)

- **Proportional prose & x-height scaled code (`view/markdown.go`, `view/layout.go`):** In Prose Mode (`Editor.Prose == true`), body prose and H1–H3 headings render in proportional `"Go"` (`Theme.Interface.Family`, fallback `"Go"`), while inline code (`StyleCode`), fenced/indented code (`Fence`, `FenceBody`, `ICode`), and GFM tables (`THead`, `TDelim`, `TRow`) render in `"Go Mono"` (`e.Font.Family`) at `0.92×` of body size to match `"Go"`'s x-height. H1–H3 use 3 distinct bold sizes (1.60×, 1.35×, 1.15×), H4–H6 stay body-size bold (H5–H6 muted via `Theme.Secondary`), and all sizes scale under R78 zoom. Very long (>4 KB) prose lines keep proportional `"Go"` via `proseEstT` (`mono == false`) and `lineMetrics(i).font`.
- **Viewport-width wrap, breathing margins & `ProseGutter` (`view/editor.go`, `view/wrap.go`, `view/under.go`):** Source line breaks stay untouched (no reflow) and prose soft-wraps to the full viewport width minus symmetric breathing margins (`proseMargins`, shrinking smoothly on narrow 400 px splits; never hard-clamped to `72ch` or `760px`). `contentLeft() = gutterW() + proseMarginL` stays distinct from `gutterW()`, and blank left margin returns `UnderNothing` (arrow cursor, R87). `Editor.ProseGutter` (active in Prose Mode) hides line numbers without disabling `+` comment buttons, agent change bars, or the scrollbar (never reusing `NoGutter`).
- **Dimmed syntax, outdenting & block visuals:** 100% of raw Markdown bytes remain visible 1:1 (zero `ColMap` concealment). Top-level ATX `# ` headings outdent left of `contentLeft()` only when `proseMarginL >= prefixW + pad` (keeping all `Cluster.X >= 0` and preserving `hit`/`Aim`/`SeenAsIs`/`CaretGeom`); nested lists and blockquotes stay rightward from `contentLeft()`. Blockquotes draw per-level vertical accent bars (`ControlBorder`) and muted text (`Secondary`); thematic breaks draw horizontal hairlines; code blocks draw `Panel` cards with `Hairline` borders, quiet opening-fence language badges, and heuristic `HighlightLine` spans inside `FenceBody` capped at `<= 128` runs/line (matching GFM table pipe capping at 128 pipes/line) to protect Gio's 1,000-entry `pathCache`.
- **Smart prose editing (`view/commands.go`, `view/autoindent.go`, `view/command.go`, `view/motion.go`, `view/input.go`, `view/linecmds.go`):** Outside `FenceBody`/`ICode` in Prose Mode, code auto-brackets (`openerBefore`/`closerAfter`) are disabled, `Tab`/`edit.indent` always insert spaces (never `\t` from a Go fence's `detectIndent`), smart `Enter` continues lists (`- `, `* `, `+ `, `1. `→`2. `, `- [ ] `, `- [x] `→`- [ ] `) and blockquotes (`> `), `Enter` on an empty prefix clears/outdents it, `Shift+Enter` (`edit.newline` with `plain: "true"`) inserts a plain newline, `Backspace` removes an empty auto-inserted prefix in one press, leaving an untouched auto-inserted prefix strips it via R87 `autoLine`, and `motionLineStartTo` stops symmetrically at `md.Pre` before col 0 for both `cursor.lineStart` and `select.lineStart`.

## Lane ticks in slices after a patch (R103 Stage 0 part 3, last round, 2026-11-27)
- The List's placed ticks are two lists (`listLane.list`): one painted, one built by a pass
  (`placeTicks`) over the marked items, `listTickPlace` (48) a frame, begun in the frame that
  saw heights move (`heightIndex.takeMoved`: low, the top of the first change; drift, how far
  anything below may have moved) and stepped from the next. The patch's frame does the patch's
  items only: the items of new blocks are asked and placed at once, those of blocks taken out
  (`heightIndex.gone`) and folded are taken down at once (Role "" in place; a pass compacts).
  A block taken out with no marked item is not gone over (`listLane.inBlock`): without it a
  2000-file landing's frame did ~180 items more (TestR102FrameWorkFlat at its margin).
- Bound: settled within `listTickSettle(L)` = 2·(1+⌈L/48⌉) frames of the last frame a height
  moved (L the order's length, at most 2·marked+64). A move during a pass lets it end and
  begins another.
- Meanwhile ticks below `low` are held back (not painted) while `drift` is a lane px or more:
  every tick painted is within a lane px of its row's place now. A sub-px move holds nothing
  back (no blink while scrolling corrects header heights). A frame that went over every marked
  item anyway (key, document changed, snapshot not of blocks) places all at once, as before.
- A press or drag on the lane is resolved to the row it was painted over (item and offset,
  `paintedAt`, by the heights as last synced) at the event, and the next frame puts that row at
  the top wherever a patch taken in since moved it (`laneAim`). Before, the painted proportion
  was applied to the new rows: a fold above the pointer landed it rows away.
- **Doubt**: the held-back ticks blink out for ⌈L/48⌉+1 frames below a fold in a small list
  (where the fold moves them a lane px or more); not tried on screen.

## A rescan of the lane counts its run afresh (R103 Stage 0 part 3, landing, 2026-11-27)
- `listLane.rescan` is the one way the tick scan begins again (key, a snapshot not followed by
  blocks, a document's revision): it drops `allFresh` and the run of fresh items counted so far.
  A new snapshot during a scan drops the run too. Before, an edit's rescan kept the run (12 of
  12) and ended after one item, so an item whose first tick the edit made (testrig mb-undo-walk's
  undo highlight, loop-demo's agent edit) was never asked. Test: `lane_rescan_test.go`.
- testrig mb-500's `frame-is open` waits (`wait asked == false`) for the lane to settle: 1628
  items are asked and placed a slice a frame and `wait idle` does not wait for that. The golden
  is the settled frame, unchanged.
- Every frame of the lane honours a document's edit, whatever its snapshot did (reviewer test
  TestZZHydContinuousBlockedSnapsStarveDocEditInOtherBlock: a new block every frame hid an edit
  in another block). One check after the switch (`itemsEdited`), not one per branch. It keeps
  nothing per document (manager's ruling, 2026-11-27: buffer subscriptions leaked as documents
  left and needed a lifecycle): each item's ticks carry the revision they were asked at, and a
  frame compares that with its document's for the items on screen and `listEditLook` (64) more,
  round-robin by index from one cursor. Bound: an edit is seen in the frame its item is on
  screen, else within ceil(L/64) frames painted, and its tick shown within ceil(L/512)
  frames of the scan after (TestLaneEditOffScreenTickWithinBound). Work a frame: the items on
  screen + 64, flat at any length (TestStage03bLaneTicksPatchFrameFlat). **Doubt**: the bound
  is in frames painted; a list at rest paints none, so an off-screen edit no frame follows waits
  for the next frame (a caret's blink, any input).

## Markdown tables: grid or source, never both (md-table-oneview, 2026-12-01)

Form 0, smaller promise (after review: changing row heights on a flip jumped the scroll and
fractional heights never settled). A GFM table with no selection head in its lines (a head just
past its last line, ending a selection of it, counts as in) draws each source line as ONE grid
row at that line's own height; a cell that does not fit is cut with an ellipsis. Heights never
change, so a flip moves nothing. A table with any line that would wrap at the width, a long
line, over 256 rows or 1024 cells, or words too wide shows its source. Only the pointer reads
grid geometry (hit, via PaintedLine.Grid so a drag before the next frame stays in the cell);
offAtRowX, motions and selection work on source offsets; Aim refuses a press on a grid line
when anything changed since it was painted. Grid lines report no whole rows and no seen bytes.
Cache: grids by table text and wrap width, scale, prose face and code face.
Ruling (b): a table that does not fit (a line wraps or is long) keeps its source and gets the
read-only grid in a box under its last line, cells wrapped in columns, under a dim caption
"read-only view of the table above" (drawn in the box's top gap; the box height is unchanged).
In the one view the delimiter line draws as a gap (column rules through it) closed by a hairline.
Round 2: the source also shows while a selection, a find hit or comment (a Decor span that draws
something, or a gutter Mark) touches the table's bytes, since the grid draws none of them. A press
on a grid is a click only (no drag gesture): a drag after a frame would read the source's x.
gridState.heads stays: zz_hyd_tablebox_budget_test reads it.
Never bare source (mdtable-grid, 2026-12-10): fitCols falls back from the greedy split to words plus
a proportional share (a split exists whenever the widest words fit), then to cutting the widest
words down to one level, no less than a floor (an ellipsis and one character); such a table is
boxed, and a word wider than its column ends its row with "…" at a grapheme boundary, the rest
of the word dropped. A boxed cell is broken in one pass over its graphemes (breakCell, not
breakRows + re-breaking), and a cell is laid out only up to gridCellMax (2 KB) bytes, its last row
then ending in "…": a cell's cost is bounded whatever its text. In right-to-left text the "…" is
on the left, and only the kept prefix is shaped. Change marks (line tint, gutter bar, dot) do not
show the source; a caret, selection, find hit (Bg, Underline, Blanks, Tail) or comment Mark does. A table in a list or quote, over the caps (256 rows, 1024 cells),
too many columns for the floor, or with wrap off gets one dim line (a Box "mdnote:", which leaves
the scrollbar lane like "mdgrid:"). Budget: a table is charged cells plus lines and waits when that
would pass gridShapes, unless it is the frame's first (then it is laid out alone: at most 1024 +
258). Grid cells do no shaping past their one layout each: right-to-left rows are broken in the
cell's layout (no fitRowsFont) and clipped to the column when painted. The cache key holds the
delimiter row; reshape drops the grids (font bytes are no part of the key).
In a grid (both forms) a cell's Markers are dropped (t3/table-cells, 2026-12-11): a code span shows
without its backticks, `\|` as `|` (in code too), emphasis and link marks go. The exception to
"Marker: dimmed, never hidden": the grid draws no caret, and the source keeps every byte. A pipe
between cells merged into the last column stays. A line the inline styles skip (over 16 KB, or 128
pipes or more: mdstyle.CellsInline) has each cell styled on its own (CellSpans; a cell is at most
gridCellMax bytes). A column's widest word counts as at least one character, so a column of cells
that are only markup is never 0 wide.

## Markdown tables in review items (review-mdtables, 2026-12-10)

A review item's table is never parsed for its grid while the item loads (grid.hold before
gridTabAt), but laying out any line of a Markdown review item parses the document's styling
(mdOf, reached from List.inner via anchorRow), as on editor. So
`TestZZRevMdTabR2LoadingItemDoesNotParseMarkdown` is skipped by name (host lead, 2026-12-10):
review-mdtables: laying out a loading Markdown review item parses its styling, as on editor.

## Code folding in file tabs (R116, note 24, code-fold, 2026-12-02)

- **No fold list.** The row tree's fold depth is the set. A head is folded when the line after it is
  hidden (`folded`), so the gutter caret and "⋯ N lines" come from the tree, and a fold whose
  declaration stops parsing still shows and still opens. godecl only says where a fold may start.
- **The frame never walks hidden lines.** `lrs` holds shown lines only (a hidden stretch is one
  `HiddenRange` step), and the pane's `Decor` is asked per run of shown lines. A 200,000-line file
  with Fold All costs a frame about what it costs open (TestFoldBigFileFrameCost).
- **Rule 1 lives in settle** (`keepUnfolded`): any selection end on a hidden line opens its fold.
  Up and down step over a fold (`shownStep`, used by `rowStep` and `motionLines`); Fold moves ends
  inside to the head's end first (`keepOut`). A sideways step into a fold opens it.
- **Rule 3 in spliceTree** (`openTouched`): a change touching a hidden line opens its fold before the
  tree splices, and so does one adding or removing lines on a head; typing on the head line does not.
- **Rules 4 and 6 take the simple form**: a box on a hidden line is not drawn; a box opened there
  (composer, toggle, draft) or revealed (`RevealBox`) opens the fold, while one already open stays
  hidden when its declaration folds. `resetTree` opens every fold.
- **No folds with soft wrap** (review round 1, the manager's smaller form): the wrap paths
  (`rowMove`, `measureDown`) walk hidden lines. With wrap on nothing folds and no caret shows, and
  turning it on opens every fold (`syncWrap`). The fold column keeps its width. Go tabs do not wrap
  by default (only Markdown does, R83).
- A caret click folds only a head the last frame painted open (`paintedOpen`): never over a change
  that opened the fold unseen. Line commands move a folded head with its fold.
- `Sticky` doubles as "this is a file tab" (`foldOK`): the fold column exists only there, for Go.
- A pane narrower than 48 characters has no fold column (`foldColMin`): its text keeps every cell
  (testrig h5-limit, ui `TestR75A…` at 360 px). Folds, "⋯ N lines" and the keys still work there.
## The expand control: from the layout as it is (piece 9, 2026-12-02)

▲ and ▼ (expandcontrol.go) sit in the left half of the comment cell, on the row of the window's
first line (▲) and of its last line's last row (▼). Their place is worked out from the layout now
(`expandRects`), never kept from the last frame: the frame works it out before it decides the
comment button (`btnWant` asks `inBtnCol`, which asks `ExpandAt`), and a press works it out again
after `Aim` (R84) moved the press to where the painted row is now. The review of ce1ddbba0
found each way the cached rects went wrong: an agent's delete, a press that grew the item under a
still pointer, a ▼ that moved under the +. A control shows while the middle of its row is in view
and below the sticky band; a sliver of a row has none. Its target is its half cell clipped to the
view. The button and marks give up the left half only on the row that has a control: a wrapped
last line keeps the whole cell on its first row. One `expandHalf` (on a whole pixel) splits the
cell for both sides, so an odd cell has no seam both claim. Only a plain primary press expands,
as with the +.
Counts need no font: after a new theme or font, before its frame, the hint still counts, and a
press uses the rects the screen shows (no rows are laid out till the frame). The split's grip
(ui onDivider) stops at the right side's edge, so the gutter's first pixels are the control's.

Skipped for rule W (manager, 2026-12-04): view/zz_skips_test.go names each test retired by the cut of rule W, with the file that restates it, the premise that went, or, for the five non-write findings of the save-looks rounds, the parked rebuild (wip/save-looks-rebuild).
- **A review list holds the caret over writes** (holdOverWrites, R117 A). A review's removed rows
come from the file's diff against its live text, so a write the reader's editor did not make (a
disk reload merged in, an agent's edit) can grow or shrink the rows above the caret in the same
frame, before any rebuild. With a CaretHolding source, a frame whose focused item's buffer moved
past what its editor synced holds the caret's line on its row, as changeHold does over a rebuild.
A multibuffer is not CaretHolding: its excerpts grow from their keys and the reader's row holds.

## Rename proves bytes; SeenAs stays what was seen (front, 2026-12-08)

`SeenAs` is the file content the document last loaded, wrote or brought in, nothing cleverer: a
version that answered the asked file's hash for a buffer holding it had a stale ask cache across a
BOM-only merge and lagged a reload's landing (reviews xfam-d and xfamr2). Whoever places offsets
counted in disk bytes into a buffer proves them now with `HoldsBytes` (the buffer as a save would
write it, nothing landing, one d.mu section). The three `TestZZXfamR2SeenAs*` tests pin the
reverted value and are skipped by name.
## No tick rests on a stamp (foldcache, ruling C, 2026-12-08)
`Document.StampSure` (text, OnDisk, Modified, format under one lock; unsure while a change on disk
waits or a merge or reload brings the file in) is derived, with no state of its own. A folded item
the review has not compared is never ticked (ui), so nothing relies on a stamp being consistent
across a merge or reload. The four tests that pin that (TestZZXfamr2StampNotTorn*,
TestZZXfamr3StampSureFalseDuringReloadOfDeletedFile) are skipped by name (view/zz_skips_test.go).

- **Gone's two round-3 limits** (F5, t3/f5-deleted-item-ticks; Review lead 2026-12-10, round 3 by
  Gemini 4 Neon at 67fed278c, the last round, so no production change). Known bugs, not accepted,
  [rare]; both tests skipped by name in `zz_skips_test.go`, the file kept byte-identical:
  `TestZZRev3F5GoneNonNoLinkStoreDanglingSymlink`: lookOnce's NoLinks read is trusted on any store,
  but only a `filestore.NoLinkReader` promises it, so on a host or remote store a dangling symlink
  reads as Gone. The fix: ask for the NoLinks read only when the store is a NoLinkReader (else
  never Gone). `TestZZRev3F5GoneAfterClose`: closeLocked leaves goneSure set, so a closed Document
  answers Gone after its file is recreated. The fix: Gone false once closed.

## The end clamp and the pins (front, 2026-12-11)

The List's end clamp rests the last item's last row at the view's top, under a pinned head and card, as on editor; cut from the scroll-lock fix and left for its own piece (skipped: `TestZZScrollLockFixNeonEndClampUnboxedWrappedLastClampedBack`, `TestZZScrollLockFixNeonEndClampFoldedCardHeadClippedUnderPin`).

## CharAt: the character under a point (pointer on no character, front, 2026-12-13)

`Editor.CharAt` is the character a point is on: the cluster whose glyph box (x and advance on the
row painted there, read through the painter's own `rowParts`) holds the point, out to whole
graphemes (a ligature's box holds all its characters); none on blank space beside a row's text, a
continuation row's indent, the gutter, a fold count or tail, a box, a note or block row, the band,
above the first or below the last row, or a markdown grid row. It keeps no state and moves nothing;
`OffsetAt` stays the caret stop. It replaced `PastLineEnd`. ui's symbol gestures use it (ui/DECISIONS.md
"Pointer on no character").

Limits (written, front 2026-12-13):
- With soft wrap, a press made after text changed above it and before the next frame can be judged
  one character off: refused on a name's last half-letter, or taken for the name from the blank
  beside it; the next press is right. (The layout as last synced: ui aims a press with `Aim` and
  then asks `CharAt` at the aimed point.)
- A prose markdown table cell resolves no name.
- The answer is by the layout as last synced.

## The dots ask a frame when they change (t3/dot-look, host lead's piece, 2026-12-15)

The tab's dot reads `CloseState().Owed()` and the file header's reads `CloseState().Unsaved()`
(ui/tabs.go, ui/frame.go). The promise is the settled state: after a look, with no input and the
window unfocused, the dots are right. `lookOnce` takes `closeStateLocked` in its first locked
section (before `placeForLook`, whose healed-away clears state) and `lookLanded` asks a frame when
the close state after its section differs: the dots' own outputs, no list of fields. This covers
the file coming to hold the buffer's text (`cleanAsFileLocked`, state and reason unchanged), a lost
save's base with `Buf.Saved` unchanged, and an away question healed in `placeForLook`. A quiet
poll runs no look, so it computes nothing and asks nothing (the idle promise gives way only for a
look that moved the close state). Mid-flight is the flight's own: a slow `Discard` asks no frame
and its dot corrects itself when the reload ends (front's narrowing; the first form's Discard wake
is out). A save's own end and every flight's end (`end`) wake as before. Left (host lead's list):
a save started off the UI goroutine asks no frame while held; a closed document's late `end` and
`recheck` still wake; `placeForLook` wakes on each unchanged rewrite while the away question shows.
Second look (t3/dot-look2, front's ruling: Neon's cure): `was` is taken before the unlocked read,
so `lookLanded` also compares the close state before and after its own locked section on its one
snap (an edit during the read that ends equal to the disk bytes), and `placeForLook`'s
`lookClearAway` asks its own frame, after `d.mu` is released, when it clears away (a second look
during the read, or a panic in it, then cannot drop the heal's frame). It wakes in a save look
too: the clear changes the dots now, as `placeForLook`'s asked path already wakes in a save, and a
slow store can hold the save's own end-frame back; one frame more at most. Left: `cleanAsFileLocked`
clears the merge note under "in doubt" without a wake (outside CloseState; test kept on
wip/host/rev2-dot-look).
Tests: ui/zz_dot_look_test.go, ui/zz_rev_dot_look_test.go, view/zz_dot_look_test.go,
view/zz_rev_dot_look_test.go, view/zz_rev2_dot_look_test.go.
