# ui/mbuf: decisions and doubts

Note 06's "Plan, 2026-11-21" is the design; this file records what building it decided.
Doubts are marked **Doubt**.

## Step 2 (2026-11-21): MB, holds, generic loading, crossing on estimates

1. **`MB.Set` reconciles by key.** An entry's item ID is `composite.IDs` of its key; a live
   excerpt is kept (with its context counts) while its key, document and ranges stay the same.
   Ranges are lines of the disk text, mapped into a dirty buffer through `File.Map`.
2. **Holds.** `Buffers` has `Acquire` and `Release`; `Acquire` holds once per `Buffers` (each
   multibuffer, the review's code view included, has its own `ui.wsBuffers`). The `Builder`
   holds the file of every live item of its last build and releases at `Done` the files no item
   shows (an item `Add`ed over a file held earlier counts, so the review's ghosts keep theirs),
   and all at `Close`. In `ui`, a document record (`tab`) lives while it is the person's tab
   (`open`) or a multibuffer holds it (`holds`); `sweep` closes it otherwise. One rule for every
   holder: a document with unsaved edits is never closed by letting go; it stays, as a tab
   (closing that tab is refused while nothing else holds it: "save it first").
3. **Generic loading.** A file read for a multibuffer only (`fetch(name, keep)`) is not a
   requester of a tab: it lands as a held record, not the person's tab, and the consumer's
   rebuild hook runs (review: `rv.code.doc = nil; refreshCode`; MB: `Rebuild`). Showing a record
   in the file pane makes it a tab. The title's "N files open" counts the person's tabs only
   (review R42, LOW).
4. **Cap.** `DefaultMaxFiles = 64` per multibuffer. Further files are read-only copies of a disk
   read (`Disk.Copy`, off the UI goroutine), each after a "not live · Open" row. A file the host
   has open with unsaved edits (`Buffers.Open`) is always live and not counted against the cap
   (review R42, LOW: a copy hid the edits). Of the rest, live are those seen lately (`Seen`, from the List's
   painted items after each frame), then the entries' order. A copy whose file is made live
   keeps showing until the read lands (no "loading" row in between: the reader's rows would
   jump).
5. **Crossing on estimates** (`view.List.scrollTo`): items within two screens of where a walk
   starts get editors (exact landing for wheels and reveals); further items are crossed on their
   heights as they are, estimated if they have no editor. Verified to be the only thing that
   bounds the work: with the old walk, scenario `mb-500`'s wheel made 501 editors; now 13.
6. **The budget counts work** (`view.List.EditorsMade`), in scenario `mb-500`: open ≤ one
   screen of items (15 at 30 rows), a wheel across all 500 to the end ≤ 60 (two screens near the
   start, the view at the end, that view again when its copies turn live), then a jump to the
   first and the last ≤ 90. Measured: 6, 13, 13.

7. **One identity per file** (review R42, HIGH: `a.go` and `./a.go` were two holds in the
   builder and one in the workspace; dropping one closed the document under the other's live
   excerpt). `Buffers.Name` is the host's name (the workspace's `rel`); `Builder.Name` names a
   path once and everything after (files, holds, cap, index, `Home`, `Held`, `MB`'s entries and
   `TextItem.Path`) uses the name. `ui` also names specs at `OpenMultibuffer`. Assertion:
   `sweep` never closes a document a live excerpt shows (`Builder.Shows`); it reports an
   internal error instead. Other places that key files were checked: tabs, comments, `kgz open`
   and the control requests, hooks, `CheckDisk`, `Want`, `CloseFile`, `FileState` all go through
   `rel`; the review's paths are git's names. **Doubt:** `rel` is lexical: a symlinked or
   differently cased spelling of one file (case-insensitive APFS) is still two names.
8. **Focus and caret are one decision** (review R42, MEDIUM). `view.List.KeepCaret`: a list
   that has the keys and no caret gives it to the first text item in view (an editable one if
   any) after a frame. Typed text with no caret in the pane's list says so; the hint strip
   offers "cmd-S save" only while an excerpt has the caret.

## Step 3 (2026-11-21): edits from three sides, the clip, "text deleted"

9. **The clip is the MB's, computed per snapshot.** `live.window` = `Excerpt.Window` (markers
   and counts) less the lines the items just above it on the same document show (`live.prev`,
   set by each build to the code entry just before, live, same `Document`; heads between do not
   part them). It never touches counts or markers. The editor gets `view.Window.Above` (lines
   of its own the item above shows), so an own edit in a clipped item hands `OwnEdit` the
   excerpt's own first line; a clip that leaves no line is `Window.Hide` with one note row,
   "shown above" (no caret goes in, no edit is made, crossing skips it). The review pane
   (`reviewcomp`) does not clip: a focus
   shown only above would never be painted in its own item. **Doubt:** the plan says "the
   separator row goes when the runs meet"; the MB has no separator of its own (the consumer's
   heads stay).
10. **"text deleted" is a note row in the item, not the consumer's header.** The header is the
   consumer's `HeadRow`, built once per `Set`; a deletion happens per snapshot. So the item
   adds a dim row under the line where the text was ("text deleted · was: QUOTE", the focus's
   first line at bind time), and `State` answers `Deleted` (of the head, asked now). The window
   stays at the collapse point; nothing rebinds (step 7). A focus also counts as deleted when
   a rewrite left it only its last line break (a reload's refined edit keeps the bytes the old
   and new texts share at the ends, so a rewrite of every line of a focus is not one
   replacement of all of it, `marker.Collapse` does not fire, and the focus would otherwise
   shrink to one line silently). Notes are rows *under* a line: an embedded editor cannot rest
   its view in a block above its window's first line (view `setScrollU`).
11. **Counts never drift** (`composite.OwnEdit`): a window clamped at the start or end of the
   text keeps its count there instead of cutting it to the lines shown. Found by
   `TestThreeSides`: typing at the top of an excerpt near line 1 cut `before` from 2 to 1.
12. **Proof.** Scenarios `mb-typing` (excerpt, tab, other excerpt), `mb-clip`, `mb-disk-above`,
   `mb-disk-edges`, `mb-disk-deleted`, `mb-disk-dirty` (R40a merge) with `disk write` (a write
   to the file, then the watch); `TestClipIsOfTheSnapshot` (layer A); `TestThreeSides`
   (randomized, real documents over files, store watch, reload and merge): after every step
   the List's dump equals each item's lines worked out from its markers, counts and order, every
   typed token is in the buffer once, a token typed in an excerpt shows there, and only the
   excerpt typed in changes its counts (and only up). `-mb.seeds`, `-mb.steps`.
   **Doubt:** the quiet merge note (R40a) of a file only a multibuffer holds is shown nowhere
   (no tab status; the header's state is not built).

## Step 4 (2026-11-21): undo in excerpts, Left and Right crossing

13. **Default (open question 1, plan §10): cmd-Z acts in the file the caret is in**, not the
   whole multibuffer: the keys go to the focused excerpt's editor, whose `Document.Hist` is the
   file's one history, shared with its tab and every other excerpt of it. The alternative
   (undo the last edit made anywhere in this multibuffer) stays open for Piyush.
14. **Preview first, in `view`** (`Editor.undo`, `undoHere`), for every windowed editor: the
   review's code view too. `History.PreviewTop(Human, redo)` names the group and its change
   now; the change, mapped to the head, must lie wholly inside the lines the window shows (a
   clipped window's own lines `Above` are not shown, so they count as outside). Then the undo is
   made all or nothing and is an own edit: `advance` gets an `ownEdit` for its entry, so
   `OwnEdit` moves the counts exactly as for typing. Otherwise nothing is undone and the stacks
   are untouched (a test compares group IDs before and after). Undo from the tab or a sibling
   excerpt is another writer's entry to this window (counts stay, markers move).
15. **The note is a row in the item** (as "text deleted", decision 10): `TextItem.UndoRefused`
   tells the MB; the item shows "last change at line N · Open" under its last line, or "the
   agent changed these lines; not undone" for a conflict. A note is of its moment: it shows
   only while the buffer is at the revision it was made at (any edit, anywhere, may change the
   stack's top), and Open clears it. Note rows are pressable through a new `List.OnNote`
   (they stay out of `BlockRowAt`, `BlockRowPoint` and the painted block rows, so review's
   removed-row comments and seen are unchanged).
16. **Open** (R47.2) shows the file's tab at line N in the file pane: beside the multibuffer
   when two panes fit; when the window is too narrow, the layout's one-pane-at-a-time rule
   swaps to it, and cmd-2 is the way back to the multibuffer as it was (scenario
   `mb-undo-narrow`). No new back stack was needed.
17. **Crossing:** Left at an excerpt's first character goes to the end of the text item above,
   Right at its last to the start of the one below (`List.cross` takes how to enter).
18. **Proof.** Scenarios `mb-undo` (own undo moves the counts, the tab's does not),
   `mb-undo-outside` (note, Open, stacks intact), `mb-undo-narrow`, `mb-undo-agent` (R40a merge
   then undo; an agent's edit of the typed word refuses it in excerpt and tab), `mb-undo-two`
   (two excerpts of one file), `mb-cross`. `TestUndoRandom` (seeds `-mb.undoseeds`): typing in
   excerpts and tab, disk writes merged into unsaved edits, saves, undo and redo in both; a
   typed token leaves the text only by an undo, one asked for in an excerpt takes out only
   tokens it showed and puts back only tokens it then shows, a refused one keeps both stacks,
   and the excerpts stay exact. 200 seeds × 80 steps: 1298 excerpt undos made, 1440 refused as
   outside, 1 for a conflict. A mutation that skips the inside check fails it.
   **Doubt:** between the preview and the undo nothing else runs on the UI goroutine, but a
   writer on another goroutine could land an entry; the group is the same, and only its
   position moves, so the inside check is not repeated after the undo.
   **Doubt:** a note shown in a clipped item whose own lines are all above (`Hide`) is not
   shown; no caret can be there to ask for one.

## Step 5 (2026-11-21): comments in excerpts

19. **One mechanism, three answers.** `ui` asks the same `marksOf`, `boxesOf` and `fileDecor`
   for an excerpt as for the tab; what differs is an `excerptIn` (`ui/codeview.go`): nil for
   the tab, review's `Home` for the code view, and for a multibuffer `MB.Shown` (marks) and
   `MB.BoxHome` (boxes). Comments are made on the file's buffer offsets (an excerpt's editor
   shows the file's whole buffer, windowed), stored per file, placed through their anchors in
   every view: a comment made in the tab shows in the excerpts and the other way round.
20. **Marks everywhere, one box** (default of open question 2, plan §10; open for Piyush).
   Every excerpt that shows a line of a range has its mark, on the first line of the range it
   shows (`Shown`: the window less the clip). The box is under the *first* excerpt, in entry
   order, that shows a line of the range (`BoxHome`), under the last line of the range that
   excerpt shows; a press on the mark in any copy toggles that one box. Not `Home`'s "nearest
   focus" rule: an MB has no changes to be near, and "first" is what the brief named.
   A range across an excerpt's edge: mark on its first shown line, box under its last shown.
21. **The comment button** (R47.7) is the text view's: `view.List.OnComment` and
   `CommentReady` set it on each item's editor, and the List forwards pointer moves to the
   item under the pointer (`hoverItem`; `PointerGone(h)` now takes the host so the button
   goes). Read-only copies past the cap have none. The comment box (composer) opens in the
   file's tab, as from the review's code view: the tab is the one place a comment is typed;
   the keys come back to the multibuffer when it closes. cmd-K and cmd-shift-K use the
   excerpt with the caret (`mbCaret`).
22. **Opening a box keeps the reader's row** (`view.List.Hold`, R33): the box may be in another
   excerpt than the mark pressed (above it), so the press and cmd-shift-K hold the row under
   the pointer before toggling.
23. **Proof.** Scenarios `mb-comment-button` (hover, click, drag, selection, cmd-K; lands on the
   file's lines; tab and excerpt show it), `mb-comment-box` (tab → excerpt, mark and key toggle,
   both edges, the same range in two copies), `mb-comment-disk` (R40a merge moves the commented
   lines; the comment follows in both views; an agent's change of the line marks it changed),
   `mb-comment-send` (cmd-enter from the multibuffer saves a held file's unsaved edits, sends;
   the answer changes the mark, opens no box).
   **Doubt:** with the box under the first copy, a press on the mark of a later copy opens a
   box that may be out of view (the row pressed stays; nothing says where the box went).
   **Doubt:** commenting from an excerpt makes the file the person's tab (the composer is
   there), so a file held only by the multibuffer becomes a tab, and in a narrow window the
   file pane takes the multibuffer's place while the box is open.
   **Doubt:** an orphaned comment's mark and box sit at its last known line (as in the tab);
   an excerpt shows them only if that stale line is in its window.

## Step 6 (2026-11-21): expand, shrink, zoom and fold; comments typed in the excerpt

24. **Counts only.** `composite.Excerpt.Grow(snap, above, below)` and `Zoom()` change the two
   counts and nothing else: no marker moves, so nothing is bound differently. A side not asked
   for keeps its count; a side asked for is first cut to the text's edge (a count past line 1
   would make the next shrink show nothing), and never goes below 0. Zoom saves the counts and
   sets both to `composite.Whole` (1<<40), so the file stays whole as it grows; the reader's own
   edits keep it (OwnEdit's edge rule, decision 11); zoom again restores (one level). Growing a
   zoomed excerpt ends the zoom. `Step` = 3 lines (DefaultContext).
25. **Head cells.** A consumer's head row names its excerpt (`Entry.Of`); while that excerpt is
   live the MB appends, after a spring, `↑ ↓ − zoom|unzoom fold|unfold`, each a dim cell with an
   Action (`ActAbove`… + entry key; `MB.Action`). Dim, not buttons: the accent is the agent's
   (note 06 §7.1), and five accent buttons per head shouted (tried; frames looked loud). Heads
   are rebuilt by each build, so the labels follow the state. Read-only copies get none. Keys,
   named commands in `ui`'s table: `excerpt.expandAbove` alt-up, `excerpt.expandBelow` alt-down,
   `excerpt.shrink` cmd-alt-minus, `excerpt.zoom` cmd-alt-=, `excerpt.fold` cmd-alt-[ (no letter:
   `TestStandaloneKeymapIsDtsOldKeys` keeps every cmd/alt letter as dt had it).
26. **The row stays.** A cell press holds the row under the pointer (`List.Hold`), a key the
   caret's line (new `List.HoldCaret`). `List.take` no longer overwrites a hold asked for since
   the last frame with its own pick (it did, so a hold before a rebuild was lost).
27. **Merging is the clip.** Growing into a consecutive excerpt of the same file shows each line
   once (decision 9, computed per snapshot): the lines between fill in, an excerpt grown over
   the next leaves it "shown above", shrinking gives them back. Heads stay (decision 9's
   **Doubt** stands: the plan's "the separator goes when the runs meet" is not done; dropping
   the next head would change what the consumer handed over).
28. **Fold** (R47.6) is per entry key in `MB.folded` (kept across `Set`), never set by the editor.
   A folded item is its first focus line plus a note row "⋯ N lines · unfold" (R70b)
   (`KeyFolded`; a press on it unfolds); counts kept; its own edits do not move the counts
   (`live.ownEdit`); it is the box home of nothing; the clip of the next item sees one line.
   One key toggles it because the caret can stay in the one line (a "header only" fold would
   have left the key nothing to unfold with). **Deviation:** folding *inside* an excerpt
   (a function or block) is not built: the text view has no line folding at all yet (the row
   tree has `Fold`; paint, hit, motion and the caret do not skip hidden lines), which is a view
   feature for file tabs and excerpts alike, not a multibuffer one.
29. **Review** (`reviewcomp`): `Source.Grow`/`Zoom` by key (no cells: an item can hold several
   excerpts), `List.Rewindow` asks the editors again without a new snapshot. `holds` is a byte
   check only (plan §5): the count comparison is gone, and `shown` is built with the consumer's
   context (`Options.Context`), not the reader's grown counts, so expanding never drifts and an
   own edit in the built context still does. No fold in the review (a folded window would fail
   `compcheck.checkLive`: parts outside the window, removed rows missing).
30. **The comment box in the excerpt** (fixes decision 23's second doubt). `composer.mbItem`
   names the excerpt; `openComposer` takes it. The box is a `view.Box` of that excerpt (MB's
   `Boxes` hook adds `composeBox` with the excerpt's shown lines), painted by the same composer
   editor; `placeComposer` maps its rects to the window after the frame (`List.TextOrigin`), so
   the pointer reaches it. The file is not `show`n and the focus stays on the review pane: a
   held file stays held, a narrow window keeps the multibuffer. `List.RevealBox` brings it into
   view. Closing the multibuffer with the box open keeps what was typed as a draft
   (`keepComposed`).
31. **Proof.** Scenarios `mb-expand` (cells and keys, shrink floor, zoom and typing while zoomed,
   head/caret row held), `mb-expand-merge`, `mb-fold`, `mb-compose`, `pane-expand` (review:
   grown and zoomed item still open and marked; typed in grown-only line stays open; typed in
   built context drifts). Layer A: `TestExpandMovesCountsNotMarkers`, `TestShownHolds` (bounds
   moved and zoomed now hold). Existing mb scenarios' heads gained the cells (text and frames
   regenerated; `mb-comment-button` now expects the box in the excerpt).
   **Doubt:** an excerpt that is the only one showing a commented range, folded, has no box
   home: a press on its mark opens nothing visible.
   **Doubt:** with the box open in an excerpt, a `Set` that removes that excerpt leaves the box
   with the keys and no place on the screen (enter/esc still work).

## Milestone fix (2026-11-21): the caret is always on a shown line

32. **One invariant, checked where windows are installed.** Every caret and selection end of an
   item's editor lies on a line that item shows and can edit (review revmbms: a fold, a shrink or
   a grow above left the caret on a hidden line; every key was refused silently). Two places,
   one rule: `view.Editor.keepShown`, run at the end of `syncWindow` (every window an editor
   gets: advance, take, Rewindow, a new editor), moves an end outside the window to the nearest
   shown line at its column, and dedupes (selection.New); `view.List.keepFocusShown`, run by
   `List.settle` at each frame and before each key, paste and typed text (a fold key is followed
   by typing before any frame), moves the caret out of an item that shows no line ("shown
   above") to the nearest item of the same document that shows its line, at the same offsets,
   else to the nearest item with a line. Both say so in the strip (`List.Say`). Option (a) of the
   brief, "fold and shrink stop at the caret line", was not taken: the reviewer's scenarios fold
   to one line and shrink past the caret, as the reader asked.
33. **Never silent.** Whatever the editor with the keys says for a key or typed text (`e.msg`:
   an edit refused and why, no cursor added) goes to the strip through `List.Say`; an embedded
   editor has no status line of its own.
34. **Enter in a folded excerpt unfolds it** (`live.ownEdit`): an own edit that adds a line to a
   folded item ends the fold (quiet note via `MB.Say`), the counts grown only if the edit's
   lines are outside them (typed at the start of the first focus line, the new line is above the
   focus marker). Refusing Enter there was the other choice; it would refuse ordinary typing.
35. **A cursor is added only on a shown line** (`view.Editor.addCursorVert`): at an excerpt's
   edge cmd-alt-up/down adds nothing and says so. Crossing into the next excerpt is not built
   (a cursor set spans one editor).
36. **Proof.** The five `zz-revmbms-*` scenarios; `TestCaretShown` (seeds `-mb.caretseeds`,
   `-mb.caretsteps`): expand, shrink, zoom, fold (the caret's excerpt and others, with and
   without a frame before the next key), arrows with and without Shift (crossing), cursors
   above and below, typing with line breaks; after every step the caret's item shows lines and
   holds every selection end, no two cursors share a place, an added cursor is on a new line,
   and a typed token is in the buffer once per cursor on lines its excerpt shows, or in none
   with a note said. Each of the four parts disabled alone fails it (60/60, 15/60, 49/60, 49/60
   seeds). `testrig` `mb-goto` now waits for an excerpt to show its needle (files are read in
   the background; one scenario flaked under a full parallel run).
   **Doubt:** the caret moved by `keepShown` keeps its byte column; on a shorter line it goes
   to the line's end, not to a goal x.
   **Doubt:** an excerpt's editor that is not focused may keep a caret in a "shown above"
   window (it cannot take keys there); it is moved only when it has the keys.

## Step 7 (2026-11-21): rebind after a release (amended plan, after scoped review)

37. **Live: flag only.** A focus whose text is deleted in a live buffer only says so (decision
   10); its window stays at the collapse point and nothing places it again, not a rebuild and
   not a `Set` of the same entries (`TestLiveDeletedIsNeverPlaced`). Why (review): placing a
   live Deleted focus could bind it to another copy of the quote, and the item would show other
   code under the old label.
38. **One function, `rebind`** (`rebind.go`): Deleted -> Place -> Gone. It runs only when an
   entry's excerpt is made again after it was let go: its file was closed and read again, a
   read-only copy turned live, or the consumer's `Set` dropped the entry and a later one has it
   again (`MB.bound` keeps the first bind per entry key, with the same path and ranges, until
   `Close`). Each span (focus) gets one whole-line anchor at first bind
   (`comments.MakeAnchor`, Prefix and Suffix included) and a flag "unique then"; `rebind`
   accepts `comments.Place`'s answer only if the quote was unique then and is unique now
   (`unique`: `Place` with no Prefix or Suffix). Otherwise the item is `Gone`, a dim row
   "PATH: gone (REASON) · was: QUOTE", reason from comments (`text-deleted` when the item was
   flagged when let go, `quote-not-found`, `quote-ambiguous`). A short line that appeared twice
   at bind is Gone even when one copy is left: never the other copy.
39. **Gone is sticky on one buffer.** A Gone item is placed again only at the consumer's next
   `Set` or when its file was let go and read again, never at a rebuild (a load landing, a fold)
   on the same buffer: an edit that took out one of two copies would otherwise bind the other.
40. **Source-kept anchors.** `MB.Anchors(key)` returns the first bind's anchors for a consumer
   to save with its source (a saved search or tour); `Code.Anchors` hands them back to a new
   multibuffer, which then finds the excerpt by them, not by `Ranges`' line numbers. No consumer
   saves them yet (`ui`'s `mb-open` specs are line numbers; a second `mb-open` in one
   multibuffer is the "reloaded from its source" case the scenarios use).
41. **Proof.** Scenarios `mb-rebind` (live deletion flagged with a copy written back; let go,
   lines moved on disk while closed, set again: found at the moved lines and editable),
   `mb-rebind-gone` (quote twice, quote absent, short `}` repeated, flagged then let go: four
   Gone rows with quotes). Layer A: `TestLiveDeletedIsNeverPlaced`, `TestRebindAfterRelease`,
   `TestRebindGone` (incl. stickiness), `TestAnchorsFromSource`. Mutations each fail them:
   skipping the unique-at-bind flag, re-placing a Gone item at every build, binding by lines.
   The review pane (`reviewcomp`) is unchanged: it uses `Builder`, not `MB`; its tests pass.
   **Doubt:** the bound record of a key that left for good stays until `Close` (small; one per
   key ever set).
   **Doubt:** a Gone item still holds its file (the builder acquired it to try), and the title
   counts it among "files live".
   **Doubt:** the anchor is of the buffer's lines at first bind, unsaved text included (a
   dirty file is never closed by letting go, so it is found again in the same buffer).

## R51 + R52 (2026-11-21): undo is the view's, JetBrains style; enter a file

Replaces decisions 13, 15 and 16 (and step 4's "last change at line N · Open").

42. **One stack per file, one sequence.** The pane's List has `ViewUndo`: cmd-Z (redo) in any
   excerpt takes, among the List's documents, the one whose next person group (undo or redo
   stack, `PreviewTop`) has the highest `history.GroupInfo.Seq`, and undoes it through that
   file's history (`view.pickGroup`, the one place that chooses). `Seq` is one counter shared
   by every History (made with stream B paused, R52(1)): taken when a group is made, when an
   entry joins it, and for the group an undo or redo makes. No second log: file views and the
   multibuffer read the same stacks, so nothing is undone twice. Agents' groups are never on
   the person's stacks.
43. **One press undoes, scrolls, and highlights** (R110, replacing R60/R60a–e/R94). In a List
   cmd-Z (and redo) always acts on the first press: it locates the item showing the change, or
   grows/unfolds the nearest excerpt within `Step` lines (`MB.reveal`; skipping an excerpt whose
   same-file run above already shows the line), or enters the file whole (`List.EnterFile` = the
   pane's `mbEnter`, with the way back), applies the undo immediately, scrolls to the change by
   the jump rule, and highlights only what the undo touched (`Tints.UndoTarget`, steady, no timer)
   until the next non-undo action. A conflict still leaves the note in the item ("the agent
   changed these lines; not undone").
44. **No group spans files** (R110, R52(4) struck). An edit of several files is one group
   per file, each on its file's stack, undone newest first (`Seq`), each press through 43.
   The linked-group code that undid them together (`view.linkGroups`) is deleted.
45. **Enter a file** (`MB.Enter`, `Back`): a double-click on an excerpt's head (outside its
   cells; `view.List.OnHeadDouble`) or `mb.enterFile` (cmd-alt-right) shows the file whole in
   the same List, as one head row ("whole file", a "back" cell) and one text item on the
   file's own document. The excerpts stay held, with counts and folds. The ui keeps
   `List.Place()` and `Carry`s the caret (or the excerpt's first shown line) into the file
   item at the same offsets and screen row; `mb.back` (cmd-alt-left, or ctrl-minus; cmd-[ stays outdent) or "back" calls `Back` and
   `List.Restore`: the same row at the same height, the caret where it was (stamped: edits
   made in the file move it). In the file, cmd-Z is that file's (`TextItem.Main`, R52(1)).
   **Doubt:** the entered file is an embedded editor of the List, not the file's tab: no status
   strip of its own (the List's strip says what it would).
46. **Proof.** `view/viewundo_test.go` (`TestR110*`), `ui/mbuf/undo_window_test.go` (`TestR110*`),
   history `TestSeqAcrossHistories`, `TestViewUndoRandom` (seeds `-mb.undoseeds`) against per-file
   stacks of groups with sequence numbers. The review's code view uses `ViewUndo` too.
47. **Rebind at whole lines only** (rev-undo, 2026-11-21). `comments.Place` matches a quote
   anywhere, so a bound line `x = 1` was found inside `max = 1` and counted as unique. Rebind and
   the uniqueness stamp now use `comments.PlaceLines`: an occurrence counts only from a line
   start to a line end; substring hits inside longer lines neither match nor make a whole-line
   one ambiguous. Nothing else calls Place with whole-line intent (comments keep Place).
   Tests: `TestZZRevUndoRebindMidLine`, `TestZZRevUndoRebindHeld`.
48. **A new edit clears redo in every file** (view DECISIONS "a new edit clears redo
   session-wide"); `TestViewUndoRandom`'s model does the same. The test disks give each test
   its own `history.Session`, since seeds run side by side and share the person's actor.

## FASTLANE 2 (2026-11-21, fix-expand): expanding where the reader reads

- **Piece 9 (2026-12-02, front's ruling): the edge rows are gone.** One way to show more lines in
  the review and in results: the view's expand control in the gutter of an excerpt's first and
  last row (`view/expandcontrol.go`). `MB.Edges` now keeps only the counts (`countEdges`,
  `live.edgeN`), which the control reads through `TextItem.More` (`MB.more`) to show and to
  say "· N more" in its hint. Its press is the rows' (`MB.ExpandEdge`: `min(GrowStep,
  remaining)`, only lines no item shows), not the keys' (into a neighbour): with the count in
  the hint, a press past it would make the hint wrong. The review's control is its keys' step
  (no clip there). `IsEdge`, `ActEdgeAbove`/`Below` and the rows' item IDs went (no host named
  them); testrig's
  `mb-edge` presses the control and `mb-more` probes the counts. The editor's count leaves
  out the empty line after a final line break. `Recount` keeps changed counts in place (no
  build); only a folded head's count builds. The bullets below are the rows' history.
- **Edge rows** (`edges.go`, on when `MB.Edges`; the workspace sets it, the model tests do not):
  a live, unfolded excerpt with lines left that way gets a quiet header row above its text
  item ("↑ 12 more lines") and one under it ("↓ ..."); none when nothing remains. They are
  items of their own, not row blocks: a block above an embedded editor's first line is where
  its view cannot rest (view `setScrollU`), and a header cell is already a pointer target
  (`OnAction`). Item IDs are `"\x00edge-above\x00"+key` / `edge-below`; `IsEdge` finds them
  (the host's head lookups skip them).
- **What "remains"**: up to the file's edge, or up to the nearest line any other item on the
  same file shows (`live.same`: every live excerpt of the file in the build, in any order and
  not only the adjacent entry; one clipped to "shown above" shows none; review 11c,
  `zz-rev11c-merged-edge`, `-order-edge`, `-twice-edge`). An edge press grows
  by `min(GrowStep, remaining)`: it shows only lines no item shows. The head's ↑ ↓ and
  alt-up/alt-down grow by `GrowStep` up to the file's edge, into a neighbour too (the clip
  merges them, step 6, `mb-expand-merge`). The count includes the empty line after a final
  line break, as the editor shows it.
- **Steps**: `GrowStep = 20` for every grow; `Step = composite.DefaultContext = 3` stays for
  shrink, reveal (R52) and the review code view's keys.
- **Live counts**: counted at build and again by `Recount` before each workspace frame paints
  the multibuffer (`ui/frame.go`), only for excerpts whose buffer moved; a changed count
  rebuilds. Counting after the frame left one frame showing the old count (scenario expects
  flipped between runs), so it is before.
- **No jump**: the host holds the excerpt's last line (growing down) or first line (growing up)
  for an edge press or a head ↑ ↓ (`view.List.HoldLine`), the caret's line for the keys
  (`HoldCaret`; the same rows move, the new lines come in on the far side either way). The
  hold's scroll is not the person's: a pending undo survives it (`TestEdgeHoldKeepsPendingUndo`).
  A grow changes counts only: no marker moves, the caret stays, and it is no undo step.
- **`Code.Check` (calib 2):** ranges a consumer counted in a text it names are never mapped from the
  disk: at the first bind (live, or a copy past the cap) Check says whether this is that text; if so
  they are its lines, if not the item is Gone and says why. An excerpt made again later is found by
  its anchors as any other (step 7): Check is not asked then.
- **A copy past the cap is decoded as opening the file does** (`buffer.Open`: a file's bytes need
  not be UTF-8, and NewDocument takes only text). `MB.sums` is the hash of the bytes it was made
  from, for `Code.Check`: it begins and ends with the copy.
- **Doubt** (piece 9: edge counts no longer build): a changed count rebuilt the whole
  multibuffer: Enter typed above excerpts in the file's tab rebuilt once per keystroke. Cheap at the sizes tested; with 500 excerpts a
  rebuild is the cost a copy turning live already pays. Measure before a bigger consumer.
- **The keys are the control** (piece 9 review: at a zero gap ▼ was gone while the key
  still merged): Show more lines above / below excerpt is `ExpandEdge` too, so the key, the
  control and its "· N more" hint agree. The head's ↑ ↓ still grow into a neighbour (step 6's
  merge keeps that way in). **Doubt:** two rules for "grow" remain, head versus key; a ruling may
  pick one.
- **No counts, no control**: without `Edges` nothing counts and `More` says none, so a frame
  never counts edges (R102; review: unremembered, it was n² per item per frame).
- **One sort per file** (piece 9 re-review): a build and `Recount` count a document's
  excerpts together (`countGroup`: by first line, a running furthest last line; by last line, a
  running nearest first line), n log n, not n². The clip's count check runs once per pass
  (`run.pass`), not once per item: 2,500 hits in one file, one edit, recount 8 ms (was 50).
  The clip's own work is still n² per fold; next to cut if a bigger consumer needs it.
- **A folded neighbour is not there** (front's ruling): an excerpt a folded head hides does not
  cap another's count or its press. **Nor is the empty line after a final line break**: the
  counts and `ExpandEdge` stop before it, as the view's control does, and a key at "0 more" does
  nothing (ui `excerptStep`).
- **Doubt:** grow 20 and shrink 3 are asymmetric (the brief kept shrink at 3): undoing a grow
  by shrinking takes seven presses.

## nb-excerpts (2026-11-24): review rows 14, 15, 16, 32

50. **The clip is of a run, both ways** (`run`, mb.go). Consecutive live entries on one document
    are a run, clipped together each snapshot (never stored; remembered per snapshot and per
    item's own lines, which move without a new snapshot). An item with a later item of the run
    around it on both sides shows nothing, and its note says where its lines show ("shown above" when
    earlier items show all of them, "shown below" when none, else "shown above and below"); any other shows its lines less those
    earlier items show, from the top (`Window.Above`) and now from the bottom too
    (`view.Window.Below`, so the reader's own edit keeps the counts). With the first rule no
    remaining overlap is in the middle, so what is left is one run of lines: every line any
    item has is shown exactly once, in any order (row 32: lookup hits and `mb-open` specs keep
    the asker's order; search sorts). Replaces `live.prev` and `shownLast`.
51. **Folds count by what is seen** (row 16). The items that clip an item are those the reader
    sees, and those the same fold hides: a folded item's lines are what it would show with
    its fold open. `fold` now works out every fold first (`live.hider`), then counts; edge rows
    are put in after and fold with their excerpt. `Recount` compares each folded item's lines
    (`live.foldN`) as well as edge counts, with or without `Edges`.
52. **Failed is a state** (row 15). `ErrLoading` (ui's `errLoading`) is loading; any other read
    error is `Failed`, never a copy of older text (a promotion whose read fails lets the copy
    go). ui's `wsBuffers` records a copy's failed read in the same `failed` map as an
    Acquire's (R59a), so the cap moving reads it neither way until `retry`.
53. **Open files first in line** (row 14). `Buffers.Open` is a file the person has open (a tab,
    or unsaved edits). Unsaved edits: not counted (as before). Open in a tab: first in line for
    the cap, before files seen lately. Chosen over "every open file uncounted": simple, keeps the
    cap a cap, and the reviewer's enter test sets up a copy beside an open tab.
    **A copy of an open file is of its document's text, never the disk** (fix round 1, M2: the
    disk-read copy compared with a tab behind the disk re-read every frame). The disk is read
    only for a file no one has open, once per copy. `Promote` (each frame, every results list)
    reads nothing: it builds when a copy's file got unsaved edits, opened within the cap, or its
    document moved on or closed (`fromTab`: the document and revision a copy was made of; a
    closed one gives way to one disk read). A copy of an open document is checked
    (`Code.Check`) as that document. A hidden item's note says where its lines are shown:
    "shown above", "shown below", or "shown above and below".
54. **Let go, anchored again** (found by attack). A live excerpt let go with its text there
    (the cap moved) is stamped again at the lines it showed (`letGo`): made live later it
    finds what it showed, not its first bind, which the person's edits had changed (it was
    Gone). A deleted focus keeps its old anchors. Amends 38 ("first bind").
55. **Enter goes to the result** (row 14 enter). `MB.Place`: the start of the first focus, of
    the live document or the copy's. ui's enter uses the caret if it is in that result, else
    `Place`; a copy's offset is carried into the tab's text (`Carry`, merge3), so lines moved
    since the copy was read land right.
    **Doubt:** a copy past the cap of a file not open goes stale if the disk changes (no
    watcher: "not live" says so; R59a rejected watching).
    **Doubt:** files open in a tab beyond the cap (65 tabs in one results list) stay copies, of
    the tab's text at its line numbers (a copy has no anchors: if lines moved above the hit
    since the search, it shows the line now at that number).

## Benchmark (`BenchmarkMultibuffer500`, testrig; M4 Pro, load average about 48 from other agents)

500 excerpts over 200 files, whole workspace, no display, 5 runs:

| | |
|---|---|
| open, until every held file is read (64 reads, 136 copy reads) | 111 ms |
| wheel across every item to the end, until idle | 4.2 ms |
| heap added by the open multibuffer (after GC) | 5.3 MB |
| a rig step of one wheel of five rows (event + frame + text dump + self-checks), p50 / p99 | 1.4 / 9.4 ms |

**Doubt:** the p99 (plan: frame p99 < 8 ms) is a rig step, not a frame: it includes the text
surface's dump and the rig's self-checks, and the steps where a copy turns live (a rebuild of
all 500 entries). Not measured on a real window; a layer D number is for later.

## speed-marks (2026-12-03): `Index.Home` maps markers once per snapshot

`Home` (the review's comment marks and boxes, asked per comment per painted item per frame) mapped
every excerpt of the file's markers each time: 57 ms frames scrolling an 8,000-line file with 200
comments (review-speed set c). `homeMemo` keeps, per file, each excerpt's focus span and focus
lines for one `*buffer.Snapshot`. Key: the snapshot pointer (immutable; a new one per revision
and per marker change); `Put`, `Order` and `Builder.Add` drop every entry. A path with no excerpt
keeps nothing (`foldOf` asks for files outside the review). Owner and lifetime:
the `Index` (a new build, a patch's `Without` copy, a reload each make a new one). Read fresh on
every call, so never stale: the context counts (`Grow`, `OwnEdit`) and `Release`. An older
snapshot painted after a newer one recomputes (one entry per file). Exactness:
`ui/marksmemo_test.go` against `HomeFresh`, the uncached rule kept as the reference.

## Not built here (later steps; hooks only)

- Folding inside an excerpt (decision 28). Rebind is built (step 7).
- The header's dirty dot and Save cell after the tab closes (plan §2): the excerpt is editable
  and cmd-S in it saves; the header does not show the state yet.
- `MB.List()` (plan §6): the host makes the List (`ui/mbview.go`); `Place` and `Restore` are
  the List's (`view.List.Place`, `Restore`, `Carry`; decision 40).
- **Doubt:** "within two screens" for a copy turning live is approximated by the items painted
  (the view), not the view ±2 screens.
