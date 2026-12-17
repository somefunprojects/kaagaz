# ui: decisions, shortcuts, doubts, what is faked

Written 2026-11-19 for ruling R18: the first end-to-end loop in one window. `ui/` imports no UI
toolkit; it is a `port.Client` made of `view.Editor`s and draws its own chrome through `port`.

## A file away in conflict or with a failed save: the key line names it (awayWarning; t3/conflict-away, front 2026-12-16)

While an open document that is not on the screen has a disk conflict ("CONFLICT") or a failed
save ("SAVE FAILED"), the key line says it with its name ("a.go: CONFLICT"), for as long as it
lasts: `awayWarning` (ui/frame.go) walks the held documents (`w.tabs`) every frame, once, so a
conflict that ends while away is gone in the next frame. One place covers the other file side, a
background tab of a shown side, a hidden side's current tab (LayoutFile, or a collapsed split), a
single-tab pane, the same base name in two folders, and a document held only by a results tab or
the review (round 1, front 2026-12-16: it walked the sides' file tabs and missed those).

- **Only his text** (round 2, front 2026-12-17: "a document with unsaved edits in conflict is his
  text"). A document counts only while `CloseState().Unsaved()`: unsaved edits, or a failed save
  (which has them), and not discarded. A clean document deleted on disk, one held only by a closed
  review's buffers, and one he chose Discard all on say nothing
  (`TestZZRev2ConflictAwayStaleOrReleased`). So a read-only outside (lib) file never warns: it has
  no edits, and its refused save is "Read-only", not a failed save.

- **On the screen** means a visible side's current tab is a file tab of that document: a file tab
  with its own header, shown. A document shown only inside a results tab or the review, even on
  the screen, has no header of its own that says it, so it is not on the screen and the key line
  names it (`TestZZRevConflictAwayHeldOnlyByResultsOrReview`).
- **Never the current file** (t3/conflict-away-2 round 1, front 2026-12-17): `w.cur`'s notes are always
  its own, as before the piece, so the away word speaks only for ANOTHER file and never hides a
  second warning of the current one (a hard-linked file's "SAVE FAILED · ctrl-alt-S: NOT crash-safe",
  `TestZZRev1CA2HardlinkSaveFailedHidesNotCrashSafe`); the Keys tab over a file in conflict says it
  in the Keys header, once.
- **Which one.** One document only: the current tab of a hidden side first, then by path from the
  workspace root (no sort, no allocation: the least of the walk). Stable: the same state names the
  same document.
- **Its name** is `tabName`: its tab's in the whole strip (`tabNames(w.strip())`, every side's file
  tabs, each once), else (no file tab) its path from the workspace root as the headers say it:
  `display.SafeLine(w.pathText(path))`, never the raw `w.tabs` key. Not the painted strip's (t3/
  conflict-away-2, front 2026-12-17, a deletion): a side's strip tells apart only its own tabs, so
  y/m.go hidden on one side and x/m.go shown on the other both said "m.go"
  (`TestZZRevLandCASameNameAsShownFileOtherStrip`). The name may be longer than its tab's
  ("y/m.go"), or shorter where one pane shows a file split onto both sides ("m.go" for a tab that
  says "dir/sub/m.go"; `TestZZRevConflictNamesSplitSameFileStripMismatch` skipped by name). The
  name goes first when room is short, and only whole: never past the margins, never costing another
  word its room, never past labelIn's 400-byte cut. Names drop together (round 1, BIG 3): once one
  word on the key line goes without its name, every later one does too, never "CONFLICT a.go: SAVE
  WARNING" (`TestZZRev1CA2AwayNameDropsBeforeCurrentFileName`). Cost with 64
  tabs: the whole strip's names, about 8 us and 83 allocations a frame while a warning is away
  (measured as the old fallback, `TestZZConflictAwayCost64`, reported only), not cached;
  nothing past the walk (about 2.5 us) while none is.
- **Order on the key line.** The away warning goes before the agent's state and the link's status,
  so neither cuts or drops it; before the current file's own carried warning where that file is
  off the screen, its warning named ("c.go: CONFLICT a.go: SAVE WARNING"), but after a SHOWN file's
  warning carried from its header, which has no name and would read as the away file's after it
  ("CONFLICT c.go: CONFLICT"; t3/conflict-away-2, front 2026-12-17,
  `TestZZConflictAway2ShownFileWarningBeforeAway`). An agent
  QUESTION goes before it (round 2, front 2026-12-17), at every width and on every tab: its keys
  act only while it fits, so the question is armed at exactly the widths it is without an away
  warning (`TestZZConflictAwayQuestionArmedSameWidths`).
- **paintHint's accounting** (one, for the refusal's form, the name's fit and the clip): an item's
  words get `own = min(room, limit-x-Gap-Mark)`, where room is the cap's (words and the gaps
  between them, 0.55 of the line unless a refusal fits whole) and `limit` has already moved past
  every word, dot and gap drawn; `need` is the words after it with their dots and gaps. So nothing
  is drawn past the left margin. "Fits whole" counts n words, n dots and n-1 gaps. The 0.55 cap
  holds words only, as before: dots are counted against the margins, not the cap.
- **The current file's own warning, as before the piece** (t3/conflict-away-2, front 2026-12-17).
  Whatever `fileNotes` gives for it (SAVE WARNING, READ-ONLY, a conflict, DISCARDED SAVE...) is said
  where editor said it at b4db43c9d: the file side's header (carried when it has no room), the Keys
  header for the Keys tab over it (bare), the key line one pane at a time. On the key line, where the
  file is not on the screen (a hidden file side, the Keys tab over it, no file side), it is named
  as the away word is ("a.go: SAVE WARNING"); a file side on the screen carries it bare. With a
  question waiting it keeps its place before the question, so the question is armed at b4db43c9d's widths
  (`TestZZConflictAway2QuestionArmedAsBefore`).
- **Limit (no cure, front 2026-12-17):** one pane, a clean file shown, a background tab's conflict:
  at 160 to 246 px the key line drops the name and says a bare CONFLICT
  (`TestZZRevLandCABareConflictUnderCleanShownFile`, skipped by name; KNOWN-LIMITS, the lead's).
- **pollTab** says nothing for an empty MergeNote (it said a bare "a.go: "); the key line has it.
- **A visible change with no conflict, intended.** A carried refusal with its own forms followed by
  dotted words (the agent's question, the link's status) now takes the longest form that leaves
  room for the words after it (`fitForm(max(room-need, 0))`): the words after it stay whole, where
  editor gave the refusal its longest form and clipped them ("reconnecting since 14:…").
  `TestZZConflictAwayRefusalShortFormNoConflict`.
- **Limit (not changed): a shown file whose own header has no room** keeps editor's behaviour: the
  file side's warning carried to the key line is held to the 0.55 cap and can be cut
  ("CONFLI…"), and a shown side other than the file side carries nothing. Known limits has the
  line; `TestZZRevConflictEmptyNoteNarrowHeader*` pin it (red).

## Hover on rest (B1: no paint; hoverpop.go, 2026-12-13)

The pointer still on a name in a clean Go file tab asks gopls's hover once and keeps the text as
"the hover shown" (`hoverShown()`) only while it is still true of the name under the pointer in the
text the tab shows. Nothing is painted yet: B2 paints it. Rulings: RULINGS 2026-12-13 "hover order"
and "the popup's duties". The service is lookup/serve's `hoverFunc` (land A), handed over by
`Control.SetHover` in `Late`'s bind (nil when the lookups cannot hover: a nil func is checked too).

- **Fields.** `Workspace.hoverFn` (atomic: the hover, any goroutine) and `Workspace.hov`, one
  `hoverRest`, UI goroutine only: `gen` (moves on when an ask in flight ends: its late answer is
  dropped), `timer` (the one timer for the workspace's life: `time.AfterFunc` at the first arm, then
  `Reset`), `armed` (the dwell runs), `due` (when the armed rest's dwell ends), `cancel` (the ask in flight), `key` (the hover func itself, tab,
  editor, pane, revision, span, seen hash, format: the token the rest is on) and `text` (the
  answer, made safe). The func is in the key (round 1): a `SetHover` swap or a rebind no longer
  holds, so the old provider's answer is dropped and the next rest asks the new one.
- **Dwell: 500 ms** (`hoverDwell`), the front's rest time. Any move resets it and sets `due`.
- **A deadline, not a count** (round 1; it replaced `stale`, a count of fires already under way,
  which one lost post left off by one for good). A fire's post means only "look now"
  (`hoverRested`): nothing armed, nothing; before `due` (an older arm's fire), the one timer is
  `Reset` for what is left; at or past `due`, ask. So never early, never twice, and a rest that
  stays asks exactly once (`TestHoverStaleFireInterleavings`, 14 orders against a model). A post
  lost (a panic earlier in its drain) leaves the rest armed and asking nothing: it costs that one
  rest, and the next move, on the same token or another, arms anew (`TestHoverLostPostCostsOneRest`).
  `hoverEnd` just stops the timer; a fire already under way finds nothing armed or a later `due`.
- **The rest's clock** (`hoverNow`) is the timer's own `Now()` when it has one (the tests' timer,
  which says when time has passed), else the wall clock. `due` is set and compared by the same
  source: the source follows the timer's type, and `hov.timer` is set once and never replaced. In
  the product it is nil until the first arm, then `time.AfterFunc`'s `*time.Timer`; neither has
  `Now`, so both read the wall clock. A test puts its timer in before any arm.
- **When it asks** (`hoverKeyAt`, the same test at the move, the dwell's end, the answer and every
  frame): hover on; the window focused; the pointer in it, no button, no modifier (cmd-hover and
  cmd-click are untouched); no close prompt, menu, dropdown, input slot or comment box up; a file
  pane (never the review or a multibuffer); a `.go` tab that is not an outside file; a name by
  cmd-hover's resolver (`nameIn`), in code by **current cached syntax tokens only** (stale tokens: no
  rest; nothing is tokenized here), not a keyword; the tab clean (`StampSure`: sure, on disk, not
  modified, its revision the view's), hashed (`SeenAs`), no save in flight or in doubt. At the dwell's
  end also: no open `.go` document unsaved, in doubt or saving (`CloseState().Pending()`, round 1:
  an undo back to clean in another file leaves it in doubt; ui's own `.go` test; an unsaved
  go.mod/go.work is not counted and the service refuses it, silence the same), the snapshot's
  revision the key's, checked before `OffsetToPoint` reads it, and the column known in disk bytes
  (`diskCol`, the BOM's 3 on line 1). The request carries the SeenAs hash and that format.
- **The ask** runs on `w.loader` (cmd-click's): Close does not wait for it, its context is a child
  of `w.life` (Close's `endLife` ends it), its answer comes back by `w.post`, and nothing is added to
  `w.checks`, so `Busy` never counts it (a close must not wait 30 s for a cancelled hover). The
  answer's post is deferred: a panic in the hover func (the loader catches it) still posts, as
  silence, so the ask's context is always cancelled (round 1).
- **What ends it** (`hoverEnd`: timer stopped, ask cancelled, gen moved, key and text cleared; it
  never waits and asks no frame): every event but a move on the same token or a key release (the
  deferred hook in `Event`, on every way out of it); `touch()` (keys, presses, scrolls, typed text,
  IME composition and selection, menu commands); `Run` (a host's command, a mode change); `Close`;
  and `hoverCheck` after each frame's layout when the key no longer holds (an agent's edit, a merge,
  a reload, a tab switch or close, the prompt opening). The answer is kept only if its gen is the
  one in flight and the key still holds; its cancel is called either way.
- **Refusals are silence.** A refusal word, an error or an empty text keeps the key with no text:
  nothing on the strip, nothing logged, no second ask while the pointer stays on that token; leaving
  it and resting again asks again.
- **"gopls loading" asks once more at the load's sweep** (host, 2026-12-15): `Control.HoverAgain`
  (bound by serve.Late to the handle's `SetLoaded`) asks the rest again if its answer was that word,
  or after its answer if the sweep came while it was in flight, and only if the key still holds.
  At most one more ask per rest, never for another refusal; a load swept while no rest waits asks nothing.
- **The text** passes `display.Safe`, without gopls's doc-link target lines: a whole line
  `[label]: file://target` with no space, tab or bracket in label or target. Prose that only
  contains `]: file://` is kept (round 1). Whitespace only, CRLF too, is no text. Kept whole: B2
  cuts it.
- **P1, P2, P3.** No timer and no post for a rest on no name; hoverpop.go calls no Invalidate (B2: but hoverEnd, when a drawn box comes off)
  (`TestHoverP1*`). One timer object for any number of moves (`TestHoverP2OneTimerFor1000Moves`).
  The check while shown is hoverKeyAt: the layout's lookups, nameAt's refWindow, the span's cached
  tokens and a few document locks, nothing proportional to the file; a minute at rest after the
  answer asks no frame, no ask and no arm (`TestHoverP3AMinuteAtRestAsksNothing`, frames attributed
  by stack).
- **What B2 must do.** Read `hoverShown()` when painting (it checks the key again). B1 asks no frame
  when the text arrives or goes: B2 must ask the frame itself on both (in `hoverAnswered` when text
  is kept, in `hoverEnd` when kept text goes). Done in B2 (below): the arrival needs none of its
  own (its post's frame paints it); `hoverEnd` asks one when text goes.
- **Limits.** No rest before the tab's first syntax scan lands, and none in files over the scanner's
  1 MiB (`syntax.MaxBytes`: no tokens). The name is the one a glyph under the pointer is part of
  ("Pointer on no character" below): the character just after a name (a space, a `(`) is none, both
  halves (`TestHoverSpaceAfterAName`). IME `SetSelection`/`SetMarkedRange` end a rest
  (they are inputs, `touch`); Gio sends them when the caret or the text in view moves, which a
  still rest does not do, but this was not watched on a window.

## Hover on rest, B2: the paint (paintHover, hoverLines; 2026-12-14)

- **Where.** `paintHover` runs in `frame` right after `paintHeaders`: after both panes are laid
  out and painted (text, sticky band, scrollbar, change lanes), before the tabs, the tray, the
  strip, the change-mark label, quick open, the symbol box, the menu or dropdown and the close
  prompt. So it is over its own pane's text and under every popup; with any of them, an input slot
  or the comment box up the key does not hold and nothing is painted.
- **Its check is the frame's.** It paints only `hoverShown()`, which tests the key again
  (`hoverHolds`) on this frame's layout, after both panes, in the same Frame; `hoverCheck` after
  the frame then ends the rest if that test failed, as before. A popup opened, an agent's edit or
  focus lost with the text still held paints nothing in that very frame
  (`TestHoverPaintChecksInTheFrame`).
- **Place, computed each frame.** The box's bottom is the top of the row the name's first
  character is painted on and the text's left is that character's x (`Editor.CharInView`, new,
  read-only, round 2): the character's own row whatever the caret's wrap affinity. `RowInView`
  and `CaretGeom` follow the caret's affinity (a click past a wrapped row's end shows the caret at
  that row's end), which put the box above the wrong row (round 1 BIG). Folds and removed-line
  blocks above are in the layout. Clipped to the body of `key.side`'s pane; never the tabs or
  breadcrumbs (not the body). No room above inside the body, or no glyph of the first line fits
  across (`view.Fit`, as `labelIn` cuts): nothing, never flipped below, never an empty box.
- **Never over a sticky row** (hover look, 2026-12-14). With a band this frame painted
  (`Editor.StickyBand`, read in the paint: the panes are painted first), the box shows only the
  whole lines that fit between the band's bottom and the name's row; not one fits: nothing painted
  for that frame, the hover kept as it is, nothing asked. Only the first lines are painted and the
  width is of those; the lines dropped get no "…" (the mark is only `hoverLines`' cut of the text).
  Computed each paint from the band and the row; nothing stored.
- **Inside the text area** (hover look). Clamped to `Editor.TextSpan` (new, read-only): from the
  gutter's right edge to the view's right edge less the scrollbar's zone when the editor has a lane.
  So never over the line numbers or the lane at any width; a pane narrower than the box makes the
  box as wide as the text area, its lines cut by `labelIn` as before, and nothing when no glyph fits
  in it. A name at the text's left edge has its text a pad right of the name. Computed each paint
  from the layout; nothing stored.
- **Look.** The menu's colours (ControlBorder edge, Floating fill, Text), the code face and its
  row height, `BoxPad` inside; `labelIn` cuts a line too wide for the box (or the body) with an
  ellipsis.
- **Text, shaped once when kept** (round 2; `hov.text` changed meaning: it is now the text as the
  box shows it, lines joined by newlines). `hoverAnswered` makes CRLF one newline before
  `hoverText` escapes anything (`hoverText` itself still escapes a lone CR: an older test pins
  it), then `hoverLines`: fence marker lines dropped (a line that starts with three backticks
  once trimmed), blank lines at either end dropped, a CR before a line end dropped, a tab as four
  spaces, at most 6 lines, the 6th marked with an ellipsis when a line with text follows. Each
  line is read to 401 bytes, then past them only across blanks (spaces, tabs, CR) to 64 KiB, the
  size of a whole answer (`goplsclient.HoverCap`), and nothing after the 7th line with text, so
  the work is bounded by what is shown, not by what gopls sent. A line is cut only when text, not
  blanks, is lost (blanks past 64 KiB count as text): trailing blanks never make a mark, and a long
  blank line is an empty row. A line's cut and its mark are made in one place (`hoverCut`): at
  most 397 bytes plus the ellipsis, inside `labelIn`'s 400-byte cap, so the painter never strips
  it; ellipses left at the cut are dropped first, so a marked line ends in exactly one (a 6th line
  already cut is not marked twice), while a line not cut is shown as sent, its own "…" too. The
  mark stays whenever more follows, even after a full stop; a line ending a sentence with nothing
  after it has none (front, 2026-12-14). Nothing left: "" stored,
  as a refusal (silence, the key kept). A blank line inside is an empty row. No markdown,
  colours, wrap, scroll, selection or links.
- **Frames.** The answer comes by `w.post`, which wakes the window, and is taken in that frame's
  jobs, before the paint: that frame paints it. `hov.drawn` (round 2) says the last frame painted
  the box: set by `paintHover` when it draws, cleared at the start of each `paintHover` and in
  `hoverEnd`. `hoverEnd` asks a frame (`w.host.Invalidate`) only when `drawn` and the window may
  still paint: not closed and no close decided (`w.gate.Decided()`, R98). So the box comes off
  after a move off the name, which asks no frame of its own; a text kept but not painted (no room,
  too narrow) and a close ask none. A rest with the box up asks none (`TestHoverPaintFrames`). No
  allocation while nothing is shown (`TestHoverPaintIdleAllocs`); while shown, the stored lines
  are walked with `strings.SplitSeq` (not measured).
- **Passive.** It records no hit, sets no shape and takes no key: a press, wheel or key on its
  place does what it does without it (`TestHoverPaintPassive`).

## Pointer on no character (front, form A, 2026-12-13)

cmd-click (`defPress`), cmd-hover and the hover on rest (`nameIn`) and the menu's symbol rows,
Rename's too (`menuPress`'s `past`), act on a name only with the pointer inside the glyph box of
one of its characters on the row under the pointer: `nameUnder`, by `view.Editor.CharAt` (the
painter's own row parts, by cluster box; it replaced `PastLineEnd`). So blank space right of a
line's or a wrapped row's end, a continuation row's indent, beside an outdented heading and off RTL
glyphs is no name, nor is the character after a name (`(`, the `.` of `a.b`, a space), though a
press there puts the caret at the name's end. A cmd-click on no name says what one on punctuation
or a keyword says ("No symbol at cursor to find the definition of"); cmd-hover and the rest stay
silent. Carets, selections, drags and drops are unchanged (`OffsetAt`); the Rename key still acts
at the caret where the row is not offered. A cmd-click asks about the pressed character itself
(`nameUnder`'s offset), so it resolves exactly the name cmd-hover's `nameIn` resolves at that point:
both read `nameAt` at that offset, a long name cut by `refWindow` included (round 1).

Limits (written, front 2026-12-13):
- With soft wrap, a press made after text changed above it and before the next frame can be judged
  one character off: refused on a name's last half-letter, or taken for the name from the blank
  beside it; the next press is right. (The layout as last synced. Reopen form: when Aim had to move
  the point, refuse the symbol lookups for that press.)
- Inside a selection the menu's symbol rows are about the selection's head, wherever in it you
  press. (Reopen form: the rows follow the pointer in a selection too; it needs the front's word on
  what Rename means with a selection.)
- A prose markdown table cell resolves no name.
- The answer is by the layout as last synced.

## A folded file is its head row (piece 10, 2026-12-02)

Replaces R114's fallback (Fold File folded every item). `codeView.foldFiles` (by title, session
only) is `reviewcomp.Options.FoldFiles`. Not piece 5's "rows in no segment": a folded run's item
rows are all in one segment that makes its file head alone (`foldedRow`), so `entOfRow` finds
every one of them and a mark inside a folded file is an ordinary `Patch` of that segment (its box);
the List still meets one row (note 24 A, B). Costs a word per item of the file per mark there.
`Source.FoldFile` remakes the file's runs only, within what is left of the frame's build slice
(`remakeFile`; a patch reads each file once); refused (build whole, in slices) under a build, a
ghost, files past the cap, or more work than that. The file head's chevron is the file's fold,
never its items': item folds are untouched, so an open gives them back. Targets inside open first
(`openFileOf`: landItem, landPlace, itemStep, jumpToBase), and land only once the list has painted
the opened rows (`landLater`/`landPending`, after the frame's paint: the List takes a composite at
layout); a later landing puts a waiting one away. Hidden sections are checked before anything
opens. The folded set is the snapshot's `fileSet` (shared base plus a few changes), so one more
fold does not copy a thousand; the UI asks it only when the set or the composite changed
(`foldsShown`). A fold's patch shares the entry list's untouched chunks
(`entList`): a header a chunk, not 32 B a segment. A folded head says what it hides,
as a folded item's: its items' suspicion words (an agent's //nolint is never hidden by the fold),
"unsaved", its drafts (`Options.FileNotes`, `fileNotesNow`); a draft in it stays in the tray. The
mark key on a ticked folded head unticks its items (`Session.UnmarkAll`), as on an item. Fold All folds items only; Open All also opens files. An edit inside a folded file
leaves it folded (its items have no live excerpts to drift). So a tick cannot see their drift:
a folded file whose tab has unsaved edits counts all its items unsaved (`unsavedFolded`: the box
and bulk ticks skip them, ", N unsaved skipped"; the item key refuses), wider than `Drifted`, never
ticking what is not shown. A ghost beside a folded item still shows, under the run's head
(`foldedGhosts`; the head stays the segment's first row).
With the section boxes: a section's tick ticks and unticks a folded file's items like any others
(the unsaved ones skipped), the file staying folded. A folded file's items have no excerpts in the
drift set, so a section's row (and `ReviewedDrifted`) counts as changed the reviewed items of a file
folded in the composite shown, or opened from a fold after that composite's load began (`codeView.opened`:
its excerpts were made from the text of then; the open's fold generation against the load's start,
`codeView.startGen`, one compare whatever composite of the load is asked, painted, built or patched;
a save's refresh begins when the load whose files it reuses began), whose open tab's buffer, encoded as a save would write
it, does not hash to the text the painted composite's load read of that file (a per-tab memo of
revision and hash); no tab counts as unchanged, anything unknown or ambiguous as changed: unsaved
edits, a save or an agent's write before the reload lands (`changedFolded`, `Source.FoldedChanged`, `reviewedFoldedChanged`). A tick skips them as
unsaved. Folding or opening a file never ticks its section's box. The mark key on a folded head unticks through `untickSome`.

## Hidden sections: what is never hidden, and hidden rows in no segment (2026-12-02)

The owner asked to hide tests and generated code. `reviewcomp.Options.Hide` hides a section;
generated starts hidden (`ui/hidesections.go`). Two decisions from the manager's review round:

- **Kept: never hidden silently** (manager's ruling, R14's promote-only applied to hiding;
  refined twice). `reviewcomp.Kept` keeps an item shown in its hidden section when:
  - it carries a content suspicion. These never keep (`shapeSignals`): the Go declarations'
    shape and behaviour changing, which regenerated code does whenever its input changed
    (`exported API change`, `new exported symbol`, `declaration removed`, `unexported signature
    or declaration changed`, `error handling changed`, `error handling added`, `panic or
    recover changed`, `control flow changed`, `concurrency changed`), `existing test lines
    changed or removed`, which any edit of a test raises, and `added binary bytes that do not
    show as text`, which every added or modified binary raises (the Binary section's own), and
    `created and never added to git` (and its named variant): git's state, true of every new
    file before `git add`, not the content. Content suspicions still keep: hidden
    characters, look-alikes, suppressions, tool comments, weakened assertions, the
    careless-agent rules.
  - it is a `.go` file generated by a loose name alone (`_gen.go`, `zz_generated*`) with no
    `DO NOT EDIT` marker: perhaps written by hand. Protobuf names (`pathkind.IsProtobuf`: the
    `.pb.` and `_pb` families) are exempt, because no hand-written file is named so. Files under
    `vendor/` or `node_modules/` are exempt too: their updates are huge, and they stay hideable.
  - it has unsaved edits (`Options.Unsaved`, which the pane works out from its tabs).
  The section's row then says "N shown" (files). A hidden Tests row also says "N with changed
  tests" (`SectionHeader.TestLines`, counted once per load from the same signal).
- **A hidden row is in no segment.** No row is made for it and no segment holds it. It is a
  gap in the document's row ranges between two segments (`builder.hiddenRow`, `spansOf`).
  Earlier the hidden rows were spanned inside the section head's segment, so a mark or reload
  of one hidden item remade the whole section: O(hidden files) work on the UI goroutine. Now a
  mark of a hidden item changes no segment (`Patch` skips its row). A reload's plan works out,
  off the UI goroutine, which hidden items went and which came (`Reload.hidGone`, `hidMade`)
  and the files shown per section (`kept`). The call order is indexed per hide class
  (`callOrder.next`, `prev`, `rowPre`), so a step and its "N hidden items skipped" are lookups.
  A ghost of a hidden section is hidden with it. A placeholder of a hidden section is hidden.
- **No patch while a build makes other rows** (2026-12-15). A hide, an unhide, an unsaved edit of
  a hidden file or the long form toggled begins a build with another `Hide`, `Unsaved` or
  `ClaimMore` than the composite painted. A mark meanwhile is not patched into the painted
  composite (`patchCode` refuses while `cv.shown` and `codeOptions()` differ in those three, the
  options a `Patch`'s rows read: `hiderOf`, and `ClaimMore` for the notes behind More and the
  hunk heads; `Claim` and `BaseGone` are the banner's, which a `Patch` never remakes). Patched with
  the building's, it dropped the section's files' rows under its open row, or made one item in the
  long form under the short banner, until the build ended. The build's end shows the mark; till
  then a person's next tick says "mark again after" (`reading()`). The head (`progressNow`) reads
  the ticks of the shown document and the drift of the painted snapshot, so Done in the window is
  the landed build's (`TestDoneWindowHideRefusedTickAgreesWithLanded`).
  Extended (t3/patch-painted-truth): every patch of the painted composite (`patchCode` building
  or not, `patchLanded`'s landed reads, `remakeFile`'s fold) refuses while `paintedAs` is false,
  and a whole build follows (a read landed with the review covered waits until it is shown); the
  banner's OK (`ActDismiss`) begins its build as `beginCode` does, recording what it is built with,
  so `cv.shown` is never another composite's options.

## A started build is recorded in one step (t3/record-started-build, 2026-12-15)

Dismiss and beginCode record a started build through one step (`recordBuild`): the doc, options,
long, words, hide, unsaved. Four pieces in a row had each mended one more hand-copied field on
ActDismiss's line, one of them bringing a regression; now the two cannot record differently. The
callers pass what differs: the doc built (the painted one for Dismiss, the shown one for
beginCode), the options and the words (Dismiss takes both before the notice is cleared). What
stays outside the step, each caller's own:
- The Source call: Dismiss clears the notice and drops any build under way, a newer one too, then
  builds the painted document; beginCode only begins one. The clear is what OK is for.
- beginCode's early returns, its patch path and its never-drop guard: OK must build even when
  nothing else changed (the notice goes) and must drop the newer build; a reload must not.
- `keepFolds`: beginCode prunes the folds by the document it builds; Dismiss rebuilds an older one
  and would drop the folds of a newer document's items.
- holdAim and dropAim: beginCode sets holdAim (the caret's row, held at the build's end) for a new
  document; Dismiss sets neither. Known, left: Dismiss drops a beginCode build under way without
  clearing the holdAim that build set, so its own build's end holds that row (true on editor
  before this piece; round 1 SMALL, not cured here).
- `o.Reader`: beginCode keeps the reader's place over a reload, a new document's rows; Dismiss's
  are the same document's, and round 1 read where Reader is used: not needed there.
- `wakeUp` against `stepCode`: beginCode leaves the build to the frames; Dismiss does its first
  slice in the press, as any press's work.

## R115: a tick is a tick (2026-12-01)

A review mark is the person's statement and folds its item (R69a). Deleted: the pane's per-item
record of what frames painted (`reviewcomp/seen.go`), the receipt, "marked, not read" with its
glyph, header count, "read the rest" button and cmd-alt-E. A mark is no longer checked against
what was painted. Kept: actions aim at the last painted frame (R36), comments act only on what
the latest frame showed whole (R84, R93), undo's paint record (R60c), folds.

## Tours, landing 1: `kgz tour FILE` (2026-11-28; design notes/design/22-tours.md)

A tour is a results tab (`ui/tour.go`), not a subsystem: `Control.Show` of kind `tour` checks the
parts again (`wire.CheckTour`: the channel is untrusted), resolves every stop and refuses the whole
tour if one is missing, outside, overlaps or repeats another, or runs past the end of its file
(`checks.showTour`: resolve cuts such a range for `kgz show`; a stop is exactly its lines or
nothing). Shown, its entries are the title (a wrapped lane row), each paragraph line as a wrapped
notice row, and per stop a wrapped item row "N of M" + sentence, then the head and excerpt
`mbEntries` makes for that stop (same keys, so a tour asked again keeps the excerpts it shares, and
the caret in them, as R59 says). All rows are rank 0 and head no text, so the fold keys and fold-all
act on the files exactly as in other results. Identity is `by = "tour"` + title: a tour of the same
title replaces its tab, from any program; a `kgz show --refs` of the same title is another tab.
Wrapped form, not the fallback: `view.HeadRow.Wrap` passes through `mbuf.MB` untouched (mb.go's
build copies `e.Head`; fold copies the row), so nothing new is stored.
The only new state is `mbPane.stops` (the keys of each stop's three rows, and landing 2's hash), set
with the entries and gone with the tab. **Step keys taken out** (manager ruling,
2026-11-28, after review: three BIGs in stepping, so the front's fallback): the item keys do in a
tour tab what they do in any results tab, nothing; landing 2 may bring stepping back (the reviews'
cases: a stop clipped or shown above by the one before, a step before a frame after a replace, a
step while a file is entered in place, a stale aim after a replace).
**Open full file from a tour** (2026-11-29, smaller form): in LayoutSplit,
**Open full file from a tour** (2026-11-29, the lead with the owner, taking a reviewer's smaller form): in LayoutSplit,
every way into a file from a tour (`mb.enter`, a head's double-click, the Open button: one function,
`showEntered`) shows the file in the side the tour is not in (the second made if none, laid out
anew: `forgetPainted`, a press ended) and the tour stays shown at its place (`besideTour`). In
LayoutFile (embed's default: one side at a time) beside would hide the tour anyway, so the file
opens in place as from any results, and back returns. No new state. The owner's "back went to
README" was not reproduced (`tour_back_test.go`: both layouts, his keys, tour, .md stop, refs).
**Late Show** (review): a tour honours "a late Show does not take the pane" like every Show.
With a file open the Opening is kept to the landing and `Opening.Settle` asks the same question
`toBackground` asks (`Workspace.late`, factored out of it); with no file open the first file's own
`Opening.Show` decides. Late, the tour is made or filled in its tab (`openTourBehind`: the one of
that title, else a new tab at the end of the side with the keys), no side's shown tab changes, the
keys stay, the strip says it is ready, and the answer has `Background`.
**Landing 2, the mark** (2026-11-28; a plain mark, no before/after). Each stop
keeps one SHA-256 of its own whole lines' text, line breaks left out (`mbuf.MB.Sum`, live excerpts
only; none while loading, Gone or deleted), taken when the excerpt first shows text: at the Show for
a file read already, else when its read lands (`newBuffers`' rebuild), so a write between the Show
and that read is missed, like one between the agent's read and `kgz tour`. Form: the brief's
fallback, **at draw**: nothing listens to edits; `tourMarks` hashes again before each frame that
paints the tab (~50 µs for 12 stops of 60 lines, `TestTourMarkFrameCost`) and changes a sentence
row only when its mark flips, by `MB.SetHead` (a build, not a `Set`: a `Set` would retry Gone items
and drop places, R59). A tab behind is marked when next painted. **A tour asked again** binds every
stop anew to the lines named (`MB.Forget` before the `Set`; review BIG, both reviewers): an excerpt
of the old tour that moved or was deleted is never kept under the new words. **Lines named but
deleted in an unsaved buffer** are Gone ("text deleted (unsaved edits)", in `mbuf` for every
multibuffer), never their neighbour. The "file changed after this tour was written" claim was cut
(manager ruling after review: a touched file, a pipe or clock skew makes it misfire; the hash
covers the real case). Not built: before/after; restart. **Doubt:** the caret's first place (R59) is stop 1, and a long answer above
it may be scrolled past only when the caret lands; the answer is now up to 60 words at the code size
(2026-12-12; was 40, small): whether it still fits a short pane is not measured.

## R103 Stage 0 part 3, fix round (2026-11-26; independent reviews)

What changed after two reviews (their tests unedited: a67e705e, f647fd18):

- **Never older than painted (A).** A patch made while a build of the same document runs marks
  the build stale; at its end it is dropped and the newest document built (`Source.Restarted`),
  the patched composite shown meanwhile. At most two in a row (`maxRestarts`); then a patch
  waits for the build, which commits, and is applied right after in the same call.
- **The live set (MaxFiles) only provably unchanged (B).** `mbuf.PatchCap` places a file only as
  the last build placed it (its unsaved edits as then, or nothing waiting past the cap); a file
  the last build did not place is new: live only with room and nothing waiting (reloads), else
  built whole. `LiveSetSame` asks the files with unsaved edits now (`Source.Modified`: the pane's
  tabs). With files waiting past the cap a reload whose segments place other files is built
  whole, and one that moves files is patched only when an exact placement of its new order
  (`sameLive`: the first MaxFiles files counted, a word a segment, its set made at a build's
  commit) gives the live files the last build gave. Deleted: the guessed `same` placement,
  `Uncount`, the boundary shortcut (it accepted a reload a full build placed otherwise).
  Lane lapsed counts are summed from the segments at each patch (`lapsedOf`).
- **Work (C).** Hints and fold-all use counts (`Snapshot.Heads`); a fold-all slice is 64 items
  (a fold copies its segment and the list measures it again). The review list's scrollbar key
  is its live excerpts (`Snapshot.LivesKey`, kept by a patch that shows the same ones), not the
  snapshot. `view.List.laneTicks` asks again only the items of blocks a rebuild did not carry
  over, or of a document whose revision changed, and places ticks again only after a change.
  **Known not flat:** placing the ticks again after a height change goes over every item with
  ticks (a mark that folds moves the rows under it): one pass over the live items' ticks.
- **Memory (D).** The lookup trie drops the entries of the segments a patch takes out.
- **Presses (E).** `SameRows` compares the pressed item's own rows (identity, kind, fold, cells,
  text document), not its segment.
- **Small (F).** A continuation segment's head flag is what `item()` emits; a replaced block's
  ticks are asked again; heights keep dirty items over a rebuild; an editor the row hold made and
  the frame did not paint is closed.

## R103 Stage 0 part 3: one file's rows made again, in the next frame (2026-11-26)

The promise: when one file's review state changes (a mark, unmark, a bulk mark, an
agent's edit, its buffer's read landing), the code pane shows it in the next frame with work in
that file's items; what it shows equals a full build of the same document; nothing on the screen
moves; a press is refused only when its own rows changed; a patch and a build under way never mix.

- **Segments** (`reviewcomp/segs.go`). A composite is made of segments: one per document row that
  is not an item row (claim, lane head, lapsed marks), one per run of one file's items in a lane
  (its file head and theirs), and the banner. A full build makes one `store` cut into segments;
  a patch makes a store of the segments it makes again and a snapshot that shows them in place of
  the old ones, every other segment shared. The public `Snapshot` API is unchanged; lookups by ID
  and content are the last full build's maps plus a persistent hash trie (`pmap.go`) of the
  segments patched since, each answer checked against the segments the snapshot shows (an old
  snapshot answers for itself). A fold copies its segment (`foldSeg`): nothing is built for it.
- **What triggers a patch** (`codeview.go` `patchCode`, `patchLanded`): a document made from the
  shown one by marks (`reviewdoc.Doc.Since`: the rows that differ; `local` records them); a read
  landing (`wsBuffers.landed`: the files read); a reload (`reviewcomp.PlanReload`, run by the
  loader off the UI goroutine: which segments of the new document are the same rows,
  `reviewdoc.SameRow`, as segments of the one before). Anything else is a full build as before.
- **cmd-R builds whole**: the load the person asked for (and the first) is laid out anew, never
  patched (its plan is dropped in poll): failed reads are read again (R59a), and a reload "lays
  the files out again" as R102's tests type through. Loads after an agent's edit or a save patch.
- **Refused, so built whole** (equivalence is kept by refusing, never by approximating):
  a ghost stands, or the reload would leave one (`readerMoved`, leaveGhost's rule: the reader's
  item changed and moved or went, e.g. an agent grows the item being read and its file re-ranks);
  with files waiting past MaxFiles, a reload whose live set a full build would decide otherwise
  (`sameLive`) or a file new to the count (`mbuf.PatchCap`); a build under way when a reload lands
  (it queues, as before); a patch during a build that would make or replace a live excerpt.
  `Source.Refusal` says which.
- **A reused segment is made again** when a document it was bound to has another text of its file
  since (`seg.docsSame`: the open document and its `SeenHash`): a full build binds anew, so a buffer
  that took the agent's change after the reload is re-bound at the next reload.
- **A build under way and a patch**: a mark patches the composite shown at once; the build goes on;
  its end is patched to the newest document in the same call (`stepCode` calls `refreshCode` before
  anything else), so no frame paints the build's older state. No per-file version counter: the
  order is the documents' lineage (`Since`), and a patch whose document does not descend from the
  shown one is a full build. Stated as the brief asked: per-file state begins at the full build that
  made its segment and ends at the next patch of that file or the next full build.
- **Presses** (`shown.go`): `unpaintedAt(id)` refuses only when the segment holding id is not the
  one the last frame painted (`Snapshot.SameRows`); `unpaintedItem` for the caret's item. A mark
  during a build of the same document is no longer refused.
- **Gone**: a fold's second whole build (`foldNow`'s `begin`); the full build a mark, an unmark at a
  folded head, a bulk mark, a read landing, or an agent's edit of one file began.
- **Doubt**: a patch shares the list of segments in chunks of 32 to 64 (`entList`, as a B-tree's
  leaves): it makes again the chunks it touches and a header a chunk (40 B: about 4 KB at 4 000
  files, was 32 B a segment). The List still rebuilds its top-level height tree over the blocks;
  counted at 64 a tick (work.Items). A deeper tree would make both O(log). The tick scan of the list (512 items a frame) is unchanged.
- **Doubt**: `Snapshot.ItemHeads` is made at first ask after a patch (O(items)); the frame's hints
  use `Heads()`. `itemStep` scanned every item before this change and still does.
## R109: a document's write identity is its held folder and name (front ruling, 2026-11-26)

Design reviewed (3 BIG, 9 SMALL); code not yet
reviewed. Page: `notes/design/r109-save-identity.md` (as built). Most of it lives in `view`
(`saveidentity.go`) and `view/filestore` (`dir.go`); here:

- `entryStore.Replace` (`entrystore.go`): a write carrying an identity (`filestore.AtFrom`)
  skips R108's path check: the document compared the path with its folder before and after
  (`At.Where`). A write with none (a store that is not the local disk, a document whose folder
  did not exist at open, before its first save) keeps R108's check.
- `SaveDocs` (`closemodal.go`): a document asked (`SaveDiskChanged`) is looked at again before
  SaveAll refuses it: what was asked may have healed (a link put back).
- Open flights (`workspace.go`): a read's followers at any depth get its outcome; `discard`
  settles them (R109 promise "followers get the leader's outcome").
- The answer to "the path names another folder now" is the person's next cmd-S on that tab
  (armed by the refused save), never SaveAll or the close modal's Save all: those refuse again,
  so a modal never writes into a folder the person was not asked about.
- **Doubt** / known-open: switching to a tab by its spelled path is instant and is re-resolved
  after (R108 `recheck`), but the re-resolve does not compare the tab's folder: after the folder
  was replaced, opening `dir/a.go` again shows the old tab, not the new file (tabs, the comment
  Book, holds and bg are keyed by path; the old tab would have to give up its key). Saves never
  follow that match: they go through the document's own identity.
  `TestZZNeon5R108ReopenAfterParentDirReplacedWithNewDir` is skipped for it (manager ruling).
- Tests: `r109_save_identity_test.go` (real `git checkout` dropping and recreating the folder,
  folder renamed, live renamed folder with equal bytes, ghost with equal bytes, clean tab
  following, a new folder's first save).

## R97, R98: a save in flight is unsaved; one close gate (owner's front rulings, 2026-11-26)

- **R97** (amends R73.1, part of R95): a save in flight (or a cmd-S queued behind a merge) is
  unsaved until its outcome is known. Quit (`MayClose`), a host's Close/Sleep/RequestClose and a
  tab's close wait for it: the close modal says "Saving a.go…" and ends by itself once nothing it
  names is unclean (`settleModal`, run by the frame's `closeStep`); success lets the close go on,
  a failure keeps it open naming the file as unsaved with why (`modalLines` adds the document's
  `SaveFailure`). A log line is never enough. Tab close used to refuse ("Cannot close a.go while
  saving"); it now asks through the modal (`closeAsks`). A save that hangs keeps the editor open.
  Discard all belongs to the close request (2026-12-10, close model piece 1,
  notes/design/2026-12-10-close-model.md): in the answer's delivery, with no disk, `dropAll`
  stops the named documents' saves (`Document.StopSaves`: retired, a queued one never starts) and
  ends the modal with `Outcome.Drops` (document, revision the person saw). Nothing is dropped
  there. A tab, results tab or review closes in that delivery (`askTabClose` passes the drops;
  `allDropped`: if one it alone shows turned unsaved since, nothing is dropped and the prompt
  asks). What it drops is what the prompt named, not what the close state says now, and it
  drops it there, before any tab or focus moves (`dropText`, 2026-12-11, round 4): a hidden
  holder's document not clean (a deleted file included) reverts in the background (`dropHeld`),
  a closing one gets `Document.Drop` (no reload; its close does not wait for a hung flight).
  The close then lets go of what owes nothing (`sweep`); no discard flag reaches the release,
  so a file the prompt did not name (the comment box's, in a results tab) is kept shown as a
  tab, and one it named is not kept by a sweep that ran first (the comment box parked).
  A stopped save leaves the file "not saved: stopped" (`StopSaves`), so a failed check never
  shows a deleted file's stopped recreate as clean. With nothing unsaved beyond the drops
  (`UnsavedBeyond`, shared with embed's `decideAs`), a clean file still loading from disk does
  not make the quit ask again: the prompt names it and waits, keeping the drops (`closeStep`). The quit (`quitDrops`,
  `allClean(drops)`) and embed's `decideAs` count a dropped document at its revision as no
  obstacle, whatever runs on it, and `DropText` discards it only after the gate shut (no reload
  starts); `Workspace.Close` and `Document.Close` then do not wait for its flight. If the check
  fails the prompt asks again and every file holds its text. A second quit while an answered one
  is under way asks nothing again (`MayClose`: `quitWanted`), and the frame's close step makes the
  quit. `FileState.Clean` is unchanged.
- Save all reports what its own save's ticket says (`SaveTicket`, `WaitTicket`: landed, refused,
  unknown, retired): no counter of anyone's writes decides FileSaved (save identity map path 3).
- Cancel is "everything as it was": the modal's Discard all discards nothing before its close is
  decided, so there is nothing to give back (embed read review, BIG 3).
- **Unsaved is not "not clean"** (2026-11-26, cause of the `TestExternalChangeLocalIsNoticed`
  flake, 7 in 60 before, 0 in 60 after): `FileState.Unsaved` (what a close would lose or must ask
  about: unsaved or in-doubt text, a failed save, a save under way or asked, a disk conflict) is
  what `Dirty`, embed's `State`, `Unsaved` and `CloseDiscard`'s list report. A clean document
  whose only flight brings the disk's text in (a merge of an agent's change, a reload, a
  discard's reload) is not unsaved, but is still not `Clean`: the close's check waits for it
  (R98). Before, every agent edit showed the file as unsaved for the length of its merge.
  saving"); it now asks through the modal (`closeAsks`). A save that hangs keeps the editor open;
  Discard all is the explicit way out, but a document discarded while a save is in flight is not
  clean until that save ends (`FileState.Clean` requires no flight; `discardedOverSave` no longer
  exists), and both `Workspace.Close` and `Document.Close` wait for that save (`WaitSave`).
- **R98**: from a close's "nothing unsaved" check until the editor is shut, nothing changes a
  buffer or writes a file. One gate, `internal/closegate.Gate` (`Config.Gate`; the workspace
  makes its own when nil, embed passes the one its view's input uses). Routed through it:
  1. input: `Workspace.Event`, `Run`, the text router's `ReplaceText`/`SetSelection`/
     `SetMarkedRange` (and embed's `client.Event`/`gatedInput`, the -bare window's);
  2. every job a frame runs (`runJobs`: language-server answers such as rename, file loads
     (`land`), `Control.do` requests (agents and hosts over the socket), timer results, copy reads,
     the close modal's answer); refused jobs get their `abort`;
  3. every document flight's start (`view.Document.SetGate`, set in `readFile`): the write of a
     save (also a queued one), a merge of a change on disk (store notification, recheck timer,
     the frame's `MergeDisk`), a reload, a discard's reload;
  4. the multi-file applies, which hold it from the job that starts them until their result is
     posted (`Gate.Hold`): rename's writes of unopened files, replace across files. The check
     cannot pass during one: the open files were edited before (unsaved, so the check refuses),
     the disk files are all written or refused before any check, never half.
  The check: `closeCheck` (Look, every document clean, Decide), from `MayClose` and from the
  frame's `closeStep` (a modal's answer arrives inside a delivery, where the gate cannot look).
  Once decided, `MayClose` says true without looking again (the quit is the person's answer).
  A rename answer landing after a tab closed is refused whole by `validateRenameResult` ("was
  closed during rename").
- Tests changed to R97 (assertions only; the refusal sentence became the waiting modal):
  `TestTabsSavingCloseRefused`, `TestZZRevCloseRetryInFlightAfterAFailedSaveStaysRefused`, the
  "tab close states via CloseFile" case of modal_test. `TestR95ModalNothingToAsk` tries the tab's
  close before the quit (MayClose's true is now the decision, after which no key passes).
- **Doubt**: a hung save the person discarded may still land after the close and write the text
  they dropped (the store never answered; nothing can stop it).
- The -bare window (cmd/kgz `bareCloser`) has a gate of its own: its `Event` and text input pass
  it, its document's flights start through it, and its `MayClose` is `Gate.Check` over the
  document's close state; a save under way makes it say "Saving bare.txt…" and its next frame
  after the outcome quits or says why (`frame`). Unlike the workspace's, its decided check asks
  again if the document changed past the gate (only a test typing into the editor directly can:
  `TestR85BareRefusesEveryTime`); the workspace's stands (`TestR95ModalQuit`).
- **Doubt**: `MayClose` returning true shuts the gate. A host that asks it and then does not close
  leaves the window deaf; giosurface always closes after true.
## R108: a document's identity is its directory entry, resolved now (front ruling, 2026-11-26)

Reviewers found the identity class three rounds running (memo checks, inode joins); ruling:
a document's identity is its resolved real path, the directory entry (links resolved, the
spelling folded as the volume folds case and Unicode), resolved off the UI goroutine at open and
again at save, never by inode. Two paths are one document if and only if they resolve to the
same entry now.
- `fileid.Name` resolves every path anew; the memo only suggests a spelling to Lookup and Known
  (keyed by `foldKey`: lower case, NFC). A listed spelling is chosen only by that folding and as
  the one entry (`walker.spelled`), never as another name of the file. `fileid.EntryOf` (real
  path spelled the same way, the parent directory's device and inode, the final name) is
  recorded on the document at read (`Document.SetEntry`/`Entry`), and for a file first written
  by our save once it is on disk (`noteEntries`; Busy meanwhile). A replace by rename keeps the
  entry.
- A read whose entry is open in a tab reads nothing and lands on that tab; a read again resolves
  again (`f.real` reset). A read's channel is closed once (`closeRead`).
- **Hard links are two documents.** Opening the second says "also open as <name> (same file)"
  (`alsoOpenAs`: asked only of a file with more than one name, a note, never a join); an edit
  saved in one reaches the other as an outside change (R39).
- The save check stays entry-based (the resolved path and the parent folder's identity, at the
  moment of writing): view's save code, the R106 builder's. **Doubt:** until it lands, a save
  writes the path named at read (the real path: a link retargeted after the open does not
  redirect it; a folder on that path swapped for a link would).
- **Final form (front, closing the line): promises A and B only.** Switching to a file open
  in a tab stays instant (`fetchAt`'s one look at `names` by the name asked: dropping it made
  every switch to an open file wait a disk round trip, and 13 tests that switch then act broke);
  that name is resolved again off the UI goroutine at once (`recheck`, Busy meanwhile), and if
  it leads to another entry now that entry opens as its own document and the status line says
  so. **Doubt (asked of the front):** the ruling said every Open resolves first; this keeps the
  instant switch and corrects within a frame or two, A holding at save regardless. A request is
  filed under its spelling only while it resolves, then by its entry (`readFile`: `f.real` is the
  entry, the tab's key); a follower leaves the flights, so nothing follows a follower. Every other
  Open resolves first, off the UI goroutine, within `resolveBound` (10 s): past it, "cannot resolve
  <path>", never a hang (B). No folder watcher: an open document re-resolves its entry where the
  editor already looks (the outside-change check: `lookEntry`, which says once when the path
  leads elsewhere; reload; the save). **A at this level until R106's save record carries it:**
  each document's store is an `entryStore`, whose `Replace` (the only write) is refused unless
  the path, resolved at that moment (`fileid.Lands`), lands in the document's entry
  (`Names.SameEntry`: the parent directory's device and inode and the name, as the volume tells
  names apart); the save fails with the reason and the text stays. A document with no entry
  (not on disk when opened) writes, then gets one (`noteEntries`). `TestR108SaveGoesOnlyToTheEntryOpened`,
  `TestR108NoChainOfFollowers`.
- **Known limit (front):** one document per file at every instant while paths change
  underneath is not promised. Between look points a retargeted link or a case-only rename may
  briefly give two documents; at the next look the status line says so and R39 applies. Review
  round 4's tests that assert only that (and the concurrent hard-link note) are skipped by name
  with "front ruling 2026-11-26: outside A/B (R108 known limit)".
- Removed (R108: deleted, not dormant): `Names.same` (memo trust), `Names.own`, `Names.listed`
  and the `spell` cache (mtime-trusted listings), the walker's fallback to any listed entry with
  the same inode (it joined hard links), `Workspace.openAs` (open-time join by device and inode),
  `flight.alias` and its "one document" note.

## R102 follow-up review, fixed: a name is the file's own over its whole path; one read per file (findings (1)-(3), (7)-(9))

- **(1)-(3) (replaced by "resolved now", above)** A remembered own name held only over its whole path (`fileid.Names.own`, the
  manager's class): every component from the root's real spelling down is still no link (a
  directory replaced by a link names the link's target's files: (3), and with it (1), whose save
  wrote the third target's file: the tab is now named, and so reads and saves, by the file's
  real name), and on a volume that folds case each is spelled as its directory lists it ((2):
  after a case-only rename the old spelling still opens the file, by another name). A few calls a
  component; a directory is listed again only when its modification time changed (`spell`).
  **Doubt:** a rename within the same second on a volume of one-second times is not seen; and a
  save re-checks nothing at the moment of writing (view's save code, the R106 builder's).
- **(7)** A gone spelling's case-fold entry goes with its memo entry: Known forgets it.
- **(8)** A read whose name is a file open in a tab already reads nothing: it lands on that tab
  (`flight.open`; if the tab closed before it landed, the file is read after all).
- **(9)** A read is let go only when neither its requesters nor those of the reads that follow
  it want it (`flight.wanted`); a follower's claim given up lets go of its leader's read the same
  way.

## R102 follow-up review, fixed: no event resets work done; one call's work bounded (findings (4)-(6))

The class (manager): no event restarts or resets work already done, and one call's work is
bounded however many files there are. `TestR102FrameWorkFlat` (embed) now also holds fold-all
and keeps reloading (40 rounds of an agent's write, a reload, a fold-all and a scroll), counted
at the host's call (`work.Call` in embed's `client.Frame`/`Event`, which run the host's jobs
before the workspace's Frame; a Call inside one counts as part of it). With fold-all done in one
call it fails: items 2916 at 125 files, 19935 at 2000.
- **(4) A build under way is never dropped for a newer document.** `refreshCode` waits while
  one runs (a document landing mid-build is built when it commits: `stepCode` calls
  `refreshCode` at its end); agent writes faster than a build show the review after one build.
- **(5) A fold never sends the build's index pass back.** `Source.refold` adjusts the folded
  heads' count for the heads that pass has counted (`st.headAt < bd.i`), and the shown
  composite's count per fold, never by a pass over the heads.
- **(6) Fold-all in slices.** The press decides fold or open from the composite's counts,
  folds the caret's item and those on the screen, and starts a `foldJob`: `foldSlice` (128)
  items a call (the press's and each Frame's), through `Source.RefoldItems` (those items only).
  The same key again goes on with the job; the other way starts over that way; a reload goes on
  over the new document's items. Busy while one runs. A fold press with no build under way
  begins one, as folds always did, but does none of it in its own call (`beginCode`).
  `List.HoldFold` looks up only the rows it holds by (the caret's, those in view) when the
  snapshot keeps its own index. Every fold path (keys, notes' words, drifted folds) refolds its
  items only; nothing goes over every item at a press.
- **quitDrops** (review finding N6, restated 2026-12-10): a quit's Discard all drops nothing until
  its check passed; an abandoned quit clears its drop set (`TestR97ForcedDropEndsWithItsClose`).

## R102 follow-up review: its nine findings (2026-11-26), all fixed

The review of the follow-up (6512180a..5aae09f1) found 6 BIG and 3 SMALL; none was worse than
editor before the follow-up, so the follow-up landed first (owner's order) and these were fixed
as their own landings, (4)-(6) first, then the rest (sections above). Their tests (7fdf898f)
are all in the tree, unchanged:
- **(1) BIG** `TestZZNeonR102FSymlinkDirRetargetWritesWrongFile` (ui): a directory link retargeted
  twice; the tab's save wrote the third target's file, not the one read.
- **(2) BIG** `TestZZNeonR102FCaseOnlyRenameCreatesTwoDocuments` (ui): after a case-only rename
  on a case-insensitive volume, a.go and A.go were two tabs and two documents of one file.
- **(3) BIG** `TestZZNeonR102FDirReplacedBySymlinkCreatesTwoDocuments` (ui): a directory replaced
  by a link kept its old name for the file below it: two documents of one file.
- **(4) BIG** `TestZZNeonR102FNonstopAgentWritesStarveFirstReview` (ui): agent writes faster than
  one sliced build: each load dropped the build; no review appeared.
- **(5) BIG** `TestZZNeonR102FFoldAllHeldStarvesPassIndex` (ui): a held fold-all reset the
  build's index pass at each press: the build never ended.
- **(6) BIG** `TestZZNeonR102FFoldAllWorkGrowsWithFiles` (ui): one fold-all press did O(files)
  work in one call.
- **(7) SMALL** `TestZZNeonR102FDeletedLinkStaysInFoldMap` (internal/fileid): a deleted link
  left its case-fold entry: Known still named its old target.
- **(8) SMALL** `TestZZNeonR102FOpenAlreadyOpenByOtherSpellingReadsOnce` (ui): opening an open
  file by another spelling read it again.
- **(9) SMALL** `TestZZNeonR102FCancelPrimaryCancelsFollowerOpen` (ui): cancelling the first of
  two spellings' requests cancelled the read the second followed.

## R102 round 2 (independent review, rulings 2026-11-26)

- **A remembered name is an answer about the past (front).** `fileid.Lookup` answers on the UI
  goroutine only for a spelling that was itself a name; any other spelling (a link, another
  case) is the text, a read's key only. Every read names its file on disk first (`relDisk`,
  `Name` checks as SameFile did; a name remembered as its own is not trusted once its file is a
  link) and reads by that name, so the document saves the file that was read: no remembered
  name decides an open, a tab or a save (the save resolves its path in filestore, off the UI
  goroutine). Retargeted links open their new targets.
- **One read per file, whatever the spelling (R96, R102 follow-up).** A read is keyed by the
  spelling asked and, once named, by the file's name too (`flights[real]`); a read of another
  spelling that names a file being read already follows that read (`flight.followers`: it reads
  nothing and ends with that read's outcome). A landing keeps its flight registered until the tab
  is in `w.names` (`forget` after the install): a request between the two joined nothing and read
  the file again (TestR96SamePathTwiceOneRead under load; a control Show's naming off the UI
  goroutine made the gap reachable). A read let go or failed is forgotten at once, as before.
- **A multibuffer's documents too (testrig zz-revmbms2-one-doc-case, a data-loss regression of
  R102).** `wsBuffers.Name` (the multibuffers' one name of a path) answers at once only for a name
  known as itself or the text of an open tab; any other path is named off the UI goroutine
  first (`relDisk`), its excerpts "loading…" meanwhile, and the multibuffer is built again with
  the name: "C.go:2" and "c.go:3" are one document of one file, as before R102.
- **Identifying an open file by another spelling.** `Names.Known` (unchecked: the memo, a case
  fold on a volume that folds case, the links learnt beside each file read, `LearnLinks`)
  answers `DocumentOf` only; `CloseFile` of an unknown spelling is named off the UI goroutine
  (Busy meanwhile), then closed, or said not open. **Doubt:** `DocumentOf` by a spelling never
  learnt (a link elsewhere in the tree to an open file) still finds no document.
- **Folds are applied to what is built (front).** `reviewcomp.Source.Refold`: a fold change
  (fold keys, fold notes, a drifted fold) patches the composite shown, as a new snapshot of the
  same rows, and the build under way (its built rows now, its rows to come by the same state);
  nothing is built again for it. `setFold` is the one place a fold is laid out, at a build's
  row and in Refold. With no build under way, a fold also begins one, as before.
- **The guard's cost is the test binary's, not a host's (bigrepo bench, R102 follow-up).** Armed,
  every guarded file system call asked for its goroutine's number (a stack trace) and took the
  guard's lock: the bench's review loads were timed with that in (bun-restructure's first rows
  5.1 s armed, 2.7 s not, 3.0 s before R102). `Touch` and `Carry` return at once while no
  goroutine is inside a UI mark; the bench runs unarmed (`KAAGAZ_BIGREPO_GUARD=1` arms it).
- **Frames over budget under heavy load are off the CPU (TestFreezeMassiveDiffReviewShown).**
  At 2000 files a build slice (32768 ticks) is about 1.5 ms of CPU; slices measured at 19-21 ms
  of wall time held no CPU samples (the thread was descheduled, no lock waited for), and a slice
  a quarter the size did no better under 12 burners. 10 of 10 pass under 12 burners at load
  about 26; at load about 51 (another full check besides) 5 of 10 went over. **Doubt:** a 50 ms
  wall-clock budget cannot hold at four runnable threads per core, whatever a frame's work.
  Profiled at 1 kHz under 12 burners (3 runs): the UI goroutine's CPU in any one Frame was 5 ms
  at most; the ui Frames of 22-46 ms of wall time held 0-2 ms of CPU.
- **A frame's work is counted, not timed (front, TestR102FrameWorkFlat).** `internal/work`
  counts what each Frame and Event does (`work.Call` in both): composite rows built and list rows
  painted, items read (heights, the lane's scan, the build's commit, the multibuffer's let-go, a
  list's own index), lines laid out (the shape cache), and the build's ticks (its slice bounds
  them). Off, each count is one atomic load. view/DECISIONS.md has what it found. **Doubt:**
  the test does not fold: `reviewcomp.Source.Refold` goes over every item's state (and counts
  the folded heads again) at each fold key, one item's or all's: O(items) in that Event.
  (Fixed: finding (6), above.)

## R102 round 1 (independent reviews, 2026-11-26)

- **Identity is never decided from text on the UI thread (A).** relNow's text answer is only a
  provisional key for a read: `readFile` names the file on disk first (`relDisk`, off the UI
  goroutine; `flight.real`), and `land` installs the tab under that name, or hands the requesters
  the tab already open by it and closes the read's document. One file, one buffer, whatever
  spelling asked (a link picked in a listing, a file under a linked directory, another case
  followed). The read still starts when asked (the 45 tests that wait for it are unchanged).
  `CheckDisk` with an unknown spelling is named off the UI goroutine first (`namedThen`, Busy
  meanwhile). **Doubt:** `CloseFile` and `DocumentOf` answer at once by Lookup or text; their
  callers pass names (a tab's, a comment's, a control result's); a host passing another case of
  an open file's name finds no tab.
- **No per-frame pass over the composite (B).** `Snapshot.ItemOf` is the index; the item heads,
  the lane heads, the items with live excerpts and the fold count are kept with the snapshot
  (`codeHeads`, `laneSegs`, the fold hints, `dropDriftedFolds`). `foldNotes` starts from the tabs
  with unsaved edits and the open drafts, through a per-load index of items by file
  (`rv.byName`, made with the names off the UI goroutine). view.List's extent, ticks and grip use a
  Fenwick index of item heights (view/heights.go): made once per snapshot or width (with the
  source's cheap `Shape`), each frame the items laid out are measured again. `HoldFold` is called
  at once after a fold (`holdFold`): the fold is in the composite shown from its press on
  (`refoldItems`), so the source's snapshot it reads is already the folded one; it does not wait.
- **The lane's tick refresher** looks at most 4096 items a frame (through `Shape`) and asks for
  more frames only until one pass finds nothing stale (view/listlane.go: it walked every item
  each frame, 75 ms at 5000 files). A read names its file only when it read one from disk, from
  what fileid knows first (`Lookup`), then the disk; a file not on disk has no other spelling.
  A closed review tab drops the build under way. fileid spells a path from the root's own spelling
  (decided at New), not from `/`: a name cost a listing of every ancestor (70 ms per open under a
  temporary directory of thousands of entries), and opens landed out of their asked order.
- **Rows within a file (C).** A row block's lines (a hunk's removed lines) are measured a slice a
  frame and painted from the first in view (view/blockrows.go); a big item's exactness is worked
  out in the review's loader (`reviewcomp.Source.Warm`, items of 4000+ lines), not by encoding
  its lines in the build.
- **Liveness (D).** A load while no review is shown repeats its walk at most 3 times while the
  tree changes (`changeset.Options.MaxScans`; 8 with 6.35 s of pauses otherwise): under constant
  agent writes a review appears in about a second, said to be read while files were changing,
  and the next load refines it. A build is not restarted by a reload: only a load let in begins
  one, and a build under way is finished before the landed files' rebuild.
- **Liveness, tested (manager ruling 2026-11-26).** Busy stays true while a load is always in
  flight (honest). TestZZRevR102HReloadStreamStarvation's idle assertion is retired by one t.Skip
  line; TestR102ReviewAppearsUnderAReloadStream holds the promise instead: under the same stream
  a built composite is on screen within 8 s (about 1 s measured), its coverage says it was read
  while files changed, and the workspace is idle within 20 s of the stream stopping (about 1 s).
  The freeze and R102 wall-clock budget tests are in scripts/check.serial.
- **The guard follows the UI's waits (E2).** `diskguard.Carry`/`As`: a helper goroutine the UI
  waits for (`gitobj.GuardValue`) carries the UI's marks; calls inside `Allow` are recorded as
  allowed (seen by Take, not failures). The mark's read and write of the marks store
  (`PutAll`, `Delete`, `Marks`) are the allowed exception.

## R102: no file system call and no per-file work on the host's UI thread (2026-11-26)

Front ruling R102: no Frame and no host-thread call (Open, SetFrame, focus, keys, Event) does a
file system call or work that grows with the number of changed files. Measured before (freeze
review, CPU profile): the frame taking a review in held the thread 1.0 s at 125 files, 3.6 s at
500, 13 s at 2000: `reviewcomp row → mbuf PastCap → Name → reviewed/rel → fileid canon`, an
Lstat and a listing of every ancestor directory from `/`, per file, uncached.

- **Names come with the load (class (1)).** The review's loader names every path of the change
  (new and old sides) off the UI goroutine (`nameChange`, `fileid.Batch`: each directory listed
  once for the whole change, not once per file and ancestor) and hands them in with the result
  (`rvResult.names`); `rv.names` keeps them per load (ledger) for the load let in, the document
  last shown and the session's own (`keepNames`). `reviewed` answers from them; the builder's
  `Name`, `PastCap`, `foldNotes` (every frame, for a folded deleted file too) never reach fileid.
- **`Workspace.rel` never asks the disk on the UI goroutine** (`onUI`: the goroutine that last ran
  a frame or event). There it is `relNow`: what fileid decided before (`Names.Lookup`, filled by
  every `Name` off the UI goroutine: the review's load, an Open's goroutine, a rename's loader),
  else the path's own text inside the root or the root's real spelling (`Names.Text`). Off the UI
  goroutine it is `relDisk`, as before.
- **TestZZHydR102NamesKeepNamesEvictsBuildingDoc is skipped by name** (`zz_skips_test.go`, the file kept
  byte-identical; manager, 2026-11-27): it waits for an older review build to be painted, which R103
  Stage 0 part 3 forbids. The bug it found (keepNames evicting a building load's names) is fixed and
  covered by TestR102BuildOfAnOlderLoadNamesByItsOwnLoad (20/20 failures without the fix).
- **Which goroutine is the UI goroutine** (R102 names, 2026-11-27; design after
  independent review). `onUI` (rel names without the disk there; Load refuses to wait there) is
  true for: (a) a goroutine inside a host call now (Frame, Event, `EnterUI`: embed's
  `client.run` before the view's jobs), per goroutine with a depth (`uiIn`, its own mutex), for
  that call only; (b) the goroutine of the last Frame, kept: frames come only from the host's UI
  thread, so its calls outside Frame and Event (Open, DocumentOf, CheckDisk, CloseFile,
  Opening.Show) are the UI goroutine's; (c) before any Frame, the goroutine that made the
  workspace when `Config.MadeOnHost` (OpenLoop; embed makes it off the host's thread and does
  not set it), counted from New's end so New's own naming still asks the disk. Before: "the
  goroutine that last ran Frame or Event", set by Event and by `runJobs` after `poll`; a frame
  after another goroutine's event built review rows with `relDisk` (lstat per file) on the
  host's thread (check fast, `TestControlShowBadRefsChangeNothing`), and that other goroutine
  stayed "UI" after its event (its Load refused, its rel by text: review). A single "current
  caller" atomic with a saved previous value was rejected: overlapping calls (X in, H in, X out,
  H out) leave X marked. **Out of contract, not covered:** a host whose frames come from changing
  goroutines and which calls the workspace outside Frame and Event on yet another goroutine.
  **Out of contract, reported (ruling 2026-11-27, review round 2):** a workspace made
  with `MadeOnHost` false knows no host thread until its first Frame; a host that calls Open,
  DocumentOf, CheckDisk, CloseFile or Opening.Show before it either sets `MadeOnHost` (made on its
  thread) or makes the calls inside `EnterUI`. Otherwise the call names on the disk. Not fixed in
  code; made checkable: `hostCall` at the top of those five, with the guard armed, records a hit
  `diskguard.OpHostUnknown` ("host thread unknown") with the caller's stack whatever the call then
  touches, so a test binary with such a host fails at Report. Internal callers use
  `documentOf`/`closeFile` (no report). Reviewer test
  `TestZZHyd2R102NamesMadeOnHostFalseHostCallsBeforeFirstFrame` is skipped by name for this
  ruling; `TestR102HostCallBeforeFirstFrameIsReported` holds the report (four cases: no mark,
  EnterUI, after a Frame, MadeOnHost) and failed with the report off; embed's
  `TestR102EmbedHostCallsBeforeFirstFrameAreKnown` holds that embed's requests made before any
  frame run inside `EnterUI` (it failed with client.run's `EnterUI` removed).
  **The marks' cost** (review round 2): `goid` was `runtime.Stack` (1.3 µs on a shallow stack,
  9 µs 30 frames deep, one allocation) twice a Frame plus a map and a closure: 3.2 µs and 3
  allocations. Now `internal/goid` (the goroutine record's number, its offset found at start-up by
  matching runtime.Stack in five goroutines; runtime.Stack if not exactly one offset matches) and
  a map-free slot for the usual one goroutine in a call: 8 ns, 0 allocations. **Doubt:** amd64's
  `getg` (`MOVQ (TLS)`) is built and vetted, never run here (no Rosetta); arm64 is tested.
  Guards: `r102_frame_names_test.go` (frame after another goroutine's event, plain and symlinked
  root, rename and re-case mid-review, NFC names; a frame on a new goroutine; the control
  socket's Show with a load waiting; marks per goroutine under overlapping calls),
  `embed/r102_jobs_names_test.go`, reviewer test `zz_hyd_r102names_uig_test.go`. The other disk
  namers run off the UI goroutine: `buffers.go`'s two `relDisk` and `namedThen`'s in `w.spawn`;
  `readFile`'s in `w.loader`; control's `resolve` (EvalSymlinks) and `shortRef` (fileid.Real) in
  `Show`/`Comment` on the wire server's goroutine, before `Control.do`; `placeName` from the
  Port's `agentEvent`; review.go's and gitlistpane.go's `fileid.Real` in their loaders.
- **A review name is one load's** (R102 names, review). The code view's builder caches a
  spelling's name (`mbuf.Builder.Name`) per document (`reviewcomp.Source.namesFor`, at Begin,
  each Step, Patch, PatchReload; `Builder.ForgetNames`), and the review's buffers name by the
  document worked on (`wsBuffers.namesOf`, set by `codeView.namedBy` around a build's slice and
  a patch), not the one shown; `keepNames` keeps the load of a build under way. Before: a link
  retargeted between loads kept its old name (a read-only copy), and a load landing mid-build
  dropped the building load's names. **Doubt:**
  `TestZZHydR102NamesKeepNamesEvictsBuildingDoc` waits for the older build's composite to be
  painted, which R103 Stage 0 part 3 forbids (a document landed mid-build is patched in at the
  build's end, in the same call); `TestR102BuildOfAnOlderLoadNamesByItsOwnLoad` holds the class
  instead (20/20 failed without the keepNames fix). `namedBy` matters only when two loads name
  one spelling differently: `TestR102OlderBuildNamesByItsOwnLoadWhenLoadsDisagree` (a link
  retargeted between L1 and L2, L1's build in its rows' pass when L2 lands: L1's rows must never
  read or hold L2's target) failed 20/20 with `namedBy` a plain call, passed 60/60 with it.
- **A reused segment names what it named** (R102 names, review round 2). A reload's patch
  (`PatchReload`) reuses a segment of the old composite where `PlanReload` found its rows the
  same bytes (`SameRow`) and its documents unchanged (`docsSame`). Neither sees names: a link
  retargeted to a file with the same bytes, a re-case, a rename to the other Unicode normal form
  left the old name on its excerpts. A segment now keeps every spelling its rows named with the
  name it had (`seg.spelled`), and is reused only when each names the same now (`namesSame`,
  with the builder's names of the new load: a map lookup per spelling, no disk). The other reuse
  paths need no check: a mark's `Patch` is of the same load (`Since`), so of the same names; a
  build of an older load finishing is patched to the newer one through `PatchReload`; a full
  build forgets names (`Begin`). Guards:
  `TestZZHyd2R102NamesPatchReloadSameContentSymlinkRetarget`, and
  `TestR102ReloadAfterSameBytesRenameNamesTheNewFile` (re-case, NFC to NFD, NFD to NFC; the
  wanted names are a fresh workspace's full build), each failed without `namesSame`.
- **fileid without a disk root:** a workspace whose root is not on this disk (another store's,
  `/mem/ws` in tests) names by text (before, Name asked the disk and found nothing).
- **Opens on the UI goroutine** (`openThen`: a follow, a symbol, a listed file, a comment's
  file, a reopen) name by `relNow` and start their read at once, as before. Tried and dropped: an
  open of a path never named was first named off the UI goroutine and went on at the next frame;
  45 ui tests (and R96's "the read starts when asked") broke, and the paths that reach it are
  directories' own spellings (listings, names, lookups' answers) whose text is their name.
- **R73 through a link on the UI goroutine:** an absolute path spelled through a link outside the
  root's spellings is placed only by the file system: `relDisk` does it for every caller off the
  UI goroutine (the host's Open and FileChanged, control requests); `relNow` refuses it.
  `TestRelThroughSymlinks` tests `relDisk`.
- **Disk looks leave the UI goroutine:** `checkDisk` (the stand-in agent's "look at every file
  now") spawns each `Document.CheckDisk`, counted in `checks` (Busy); a rename's confinement
  (`confineReplacePath`, which resolves links) is decided in the rename's loader (`confineAll`)
  and `validateRenameResult` reads it.
- **The code view is built in steps (class (2)).** `reviewcomp.Source.Begin` starts a build,
  `Step(budget, d)` does a slice, the last step commits; `Update` is Begin plus one unbounded step.
  `stepCode` gives the builds one slice per host call (Frame or Event: `cv.spent`, shared
  by every build the call begins, so a mark then a fold in one event build in it): `codeStep` =
  512 rows' worth of ticks (a row is 64, a note row 16, a file prepared for live excerpts 2048,
  a part found in its file 64, an excerpt made 512, a copy built 512, a bookkeeping item 1). No
  clock (R102 follow-up, manager): a frame's work is the same for one input under any load (a
  growth test measures one frame's allocations; an 8 ms cut made which frame did the work depend
  on load: 1 or 2160 allocations for one landing). **The bound:** per call, at most 512 rows'
  worth of ticks (one row or 16 note rows over), however many files changed; measured 13-18 ms
  worst frame at 125 and 500 files under load ~20. A review of 150 rows is in at the frame that
  takes it in; 2000 files (6000 items) take about 13 frames.
- **Not visible rows first: the last composite, whole, until the new one is (deviation from the
  brief's "visible rows first").** Nothing a build makes is seen before its commit: its excerpts
  are laid over `Source.live` (`builder.live`), the ones it replaces released at commit
  (`replaced`), what it changes of excerpts the shown snapshot uses done at commit (`later`), and
  ghosts, slots and the banner are its own till then. mbuf keeps the last index for queries
  (`Builder.next`; `Shows` sees both). Reasons: a half-built composite would let marks, folds,
  the reader's row and ghosts act on rows that are not there (the attack list), and a dropped
  build (a reload mid-slice: `Begin` drops the one under way and releases what it made) would
  leave rows of a document no longer shown. Meanwhile `reading()` refuses a mark ("Review is
  reloading"), `Busy` is true, holds (`HoldItem`, `HoldCaret`) and `attachBases` and the sweep of
  files read for the view (`sweepPending`) wait for the commit (a file swept before the build
  reached its rows was read again and again: a livelock found in the freeze test).
- **The build says how far it is (front, 2026-11-26).** `Source.Progress`: the document's files
  (an item's new path, else its old one) whose rows are built, of all of them. On a first load
  (no composite yet) the pane paints the spinner note "Loading review: laying out N of M
  files…" (`firstBuild`); on a rebuild the title line (`Coverage`) starts with "laying out N of
  M files… · " over the last composite. `ReviewProgress` reads it (tests, hosts).
- **A file read landing mid-build does not restart it.** The build goes on (rows it passed show
  "loading…"), commits, and one build after it takes every landed file in (`cv.dirty` waits
  for the commit); the sweep of files read for the view waits for that build (a build that
  passed a file's rows before it landed does not hold it). Before, each of up to 64 landings
  restarted the build, and the progress shown went back each time.
- **A big read-only copy is made off the UI goroutine** (`copyBig`: more than 256 parts or
  128 KiB; an ignored tree of 20 000 files is one item of as many parts): `compute` is a function
  of the review item alone; `EnsureDoc` is nil until it is made, then installed on the UI
  goroutine.
- **An item's note rows are made in steps too** (`builder.resume`): the ignored tree's item has
  one note row per file; the rest of the item and the next row come after them.
- **SECOND KNOWN EXCEPTION (manager ruling 2026-11-26):** a comment made, edited or sent on the
  UI thread appends and fsyncs the comments journal there (`comments.FileJournal.Append` inside
  `diskguard.Allow`), and the Book changes only if that worked (its durability contract, left as
  it is). Every write, fsync and truncate of a journal file opened earlier is said to the guard
  (`diskguard.Touch` at the journal's write sites), so any other one on the UI thread fails a run.
  The reviewer test TestZZRevR102CommentSubmitDoesNotWriteJournalOnUIThread was dropped from this
  branch: held for the state-writer job (manager ruling).
- **Exception closed (Stage 0, 2026-11-26):** a mark (key or click) no longer touches marks.json
  on the UI goroutine. `reviewdoc.FileStore` takes the change in memory and a writer of its own
  writes it behind (coalesced, in order; see review/reviewdoc/DECISIONS.md "Stage 0"); the
  `diskguard.Allow` around it is gone. A failed write is said once in the strip by `poll`
  ("review marks not saved: …", reviewdoc.Behind.Failure) and the mark stays; `Loop.Close` and
  embed's close flush it within `reviewdoc.FlushWait` (1 s) and name what was not written.
- **Doubt:** a path never named before, spelled other than its directory spells it (another case,
  NFD, a file that is itself a link) and reached on the UI goroutine (a quick-open pick of a linked
  file, a host's `CloseFile`/`DocumentOf` with another case, a dropped path) is taken by its text:
  a linked file opened so is a tab of its own, not its target's. Before, the disk was asked there.
- **Doubt:** the work before an item's note rows (`NonPartLines`, the part counts) is still one
  pass over its parts in one step: 20 000 parts measured about 10 ms.
- **Doubt:** a build in steps restarts on a mark or a fold (as Update rebuilt before); the
  progress shown starts again then.
- **Doubt**: `MayClose` returning true shuts the gate. A host that asks it and then does not close
  leaves the window deaf; giosurface always closes after true.

## Massive-diff review responsiveness (2026-11-25)

- **Closed review tab does zero work:** `poll()` gates `loadReview()` and `refreshCode()` on `w.reviewTab() != nil`; `Busy()` gates `reviewDirty` on `w.reviewTab() != nil`; `refreshCode()` returns early when closed. Reopening (`reviewTabOpen` / `toReview`) refreshes the code view and wakes to load any pending `reviewDirty`.
- **Not shown does zero work too (2026-11-26, front's promise for the embed; round-1 review):** the gate above is `reviewShown()` (tabs.go), not `reviewTab() != nil`: the review's tab open, the tab its side shows (not behind a results or file tab), and that side on the screen (in `LayoutFile` only the side with the keys is). While false: no load, no composite build, no fold, no rebuild per file read, no look at the tree (`lookAtTree` records `rv.lookOnShow`; a look landing after a hide says nothing). `poll` takes up what waits the frame it comes true: the due load, `refreshCode` (not gated on `code.doc != nil`, so a composite skipped while hidden is built), the first-load fold (`rv.foldHidden`), the look. A load in flight when hidden lands cheaply (`textDirty`). cmd-R while hidden says "The review reloads when shown". `Busy` counts a due load only while shown (it is work under way; none runs until shown, so an idle wait would never end); `ReviewDue()` reports the waiting load. r801's reload helper accepts a reload left due behind a multibuffer. Probes: `ReviewLoads()`, `ReviewDue()`.
- **A send reads its drafts' files itself (front ruling 2026-11-26):** a draft is never refused for the editor's own loading state. `finishSend` holds each draft's file that no tab or view has open (`sendFiles`, its own `wsBuffers`), waits for the reads off the UI goroutine, checks and seals, and lets go (`releaseSendFiles`) only once the outbox has handed the batch over (`poll`, `outboxBusy`): AtSend checks each comment against the document it was sealed from, and a document closed under it marks the comment changed-since (ev12 "another show, an agent edit above"). No tab is opened or moved. A gone file is still "file deleted or renamed" and the draft stays. Before, the embed's hidden review happened to hold changed files open.
- **Lazy flat text (`rv.textDirty`):** `refreshReview()` sets `rv.shown` directly from `rv.sess.Doc()` (gated by `rv.load` via `rv.lastDoc`) without calling `docview.NewFlat` (`rv.src.Current()`) or `spliceClaim()`. `ensureReviewText()` materializes `rv.text` and `rv.lines` only when `ReviewText()` or `ReviewItems()` is called (with an O(N) title-offset map).
- **Coalesced code-view rebuilds (`cv.dirty` + `wsBuffers.deferRebuild`):** Async file-read completions for `rv.code.bufs` mark `cv.dirty = true` and queue their paths in `sweepAfter`; `frame()` runs at most one `refreshCode()` + `sweepPending()` after `runJobs(h)`.
- **On-demand base attachment (`attachBases` / `attachBasePath`):** `attachBases(doc)` checks `Book.ListBase("")` first and only calls `Book.AttachBase` for paths that actually have base comments. Creating or reading an unchecked base comment attaches that single path on demand.
- **Lazy read-only copies (`view.TextItem.EnsureDoc`):** Beyond `MaxFiles`, `reviewcomp.Update` uses `Item.NonPartLines()`, counts lines without allocating, and defers `it.Lines()` + `view.NewDocument()` until the item enters the viewport (`view.List.editor`), `Unseen`/`Receipt`, or on-demand access. `FoldedLines` uses the exact precomputed `EstLines` without materializing folded copies. `laneNow` and `ReviewedDrifted` scan only `reviewedLive` items.
- **Viewport-bounded header layout & lane ticks:** `view.List.height()` never calls `layHead()` for off-screen headers (only visible/near headers lay out); `laneTicks()` skips `Doc == nil` items, checks staleness only on `ln.items`, and enforces `listTickBudget`.
- **Loading spinner (`paintReviewNote`):** While `rv.loading && rv.shown == nil && rv.err == "" && rv.off == ""`, draws an 8-dot rotating spinner in `w.th.Secondary` beside `"Loading review…"` and schedules `InvalidateAt(now + 100ms)`; stops calling `InvalidateAt` as soon as loading finishes.

## Rename symbol (`CmdRename = "symbol.rename"`, 2026-11-25)

- **Keys (R86):** `F2` in VS Code and standalone, `shift-F6` in JetBrains.
- **Demo mode neighbour (`w.demoKeys()`):** In demo mode (`w.cfg.Poke != nil && w.cfg.Window == nil`, i.e., `kgz -demo` with the stand-in agent and no `-keys` flag), plain `F2` continues to poke the stand-in agent (and is swallowed in the comment box) so existing demo scripts and tests remain intact; `Workspace.Run(h, CmdRename)` still invokes rename. In normal standalone (`w.cfg.Poke == nil`), `kgz -keys vscode`, and embedded VS Code, `F2` invokes `CmdRename`.
- **Input slot (`inputRename`):** Reuses `w.inp` seeded with the Go identifier under the caret (all selected). Refuses cleanly outside Go files, outside code (comments/strings), on Go keywords, or outside the file pane. Validates non-empty, distinct, non-keyword Go identifiers before calling `gopls`.
- **Safe apply (R64/R74/R95):** All target files are confined via `confineReplacePath` and pre-validated against the `askedNow()` snapshot (revision, unsaved state, `FromOpen`, `DiskHash`, read-only/conflict state, UTF-8 rune boundaries) before any edit is applied. Open files edit in-memory on the UI goroutine (`t.ed.Replace`, one undo group per file); unopened files edit off the UI goroutine via `w.cfg.Store.Read` (hash-verified against `DiskHash`) and atomic `w.cfg.Store.Replace` (`filestore.Expect{Hash: fe.DiskHash}`).

## Deep-review Multi-Edit hardening (2026-11-26)

- **Replace across files preview-to-apply integrity (R39):** `replacePreview` records per-file document identity + buffer revisions (`openStamps`, because a closed-and-reopened tab starts a fresh `*view.Document` at `Rev() == 1`), clean open-tab disk hashes (`openDiskHashes`), and per-file SHA-256 hashes of readable unopened disk files (`diskHashes`) at preview time. Apply refuses any open tab whose document/revision moved (unless reopened cleanly with the same disk hash), any newly opened tab whose content/hash differs from preview, and any disk file whose hash differs from preview (or had no previewed hash), passing the previewed hash as `filestore.Expect{Hash: expectHash}` to `Store.Replace`. `askedText` also records `*view.Document` so Rename refuses closed-and-reopened tabs with colliding revisions.
- **Cancelled/closed mid-apply reporting:** When Esc or another close cancels an in-flight disk apply in Replace across files or Rename, `replaceFilesApplyLanded` and `renameApplyLanded` report what was already modified and how many files were not updated via `w.say` even when `!live` (box already closed).
- **Confinement re-check in disk apply:** Both `replace-apply` and `rename-apply` re-check `confineReplacePath` before `Store.Read` and immediately after `Store.Read` (before `Store.Replace`) so a parent directory swapped for an outside symlink during Read is caught even if the outside file has identical bytes. **Doubt:** a swap happening strictly inside `filestore.Local.Read`/`Replace` itself requires root confinement inside `view/filestore/local.go` (tracked by the sibling `deep-rev-security-comments` stream).
- **Workspace symbol stale-line check:** `jumpSymbolWS` verifies via `symbolLineMatches` that `sym.Line` is in bounds and still contains `sym.Name` as a whole identifier in code before jumping; otherwise it cleans up any newly opened background tab and tells the user to refresh the symbol index.

## Ruling R81, option N (2026-11-23): the review pane made plain

Entries below that speak of `compcheck`, a composite "not proved", `Snapshot.Err`, "NOT PROVED"
banners or strip sentences, "not proved here" cells, proved reasons (`view.CellProof`), "same
text as N" groups or the "mark all N" button are history: that code is deleted.

- The pane lists every item in full, important first; the only fold is R69a/R70 ("N lines").
- Each item may carry one reason for its place (`CellReason`), drawn dim with a grey dot, worded
  as a hint (`reviewdoc.Reason.Plain`). It changes order only.
- The one warning when the review's check fails is the document's `BannerRow`, one line,
  exactly `claim.NotCovered`. The header keeps its counts in the warning colour and no words of
  its own; the lane strip is unchanged. Nothing is blocked.
- The failed state changes counts, glyphs and words only (manager, after rev-r81-n). A mark
  is a tick whatever the check says (R115), so no fold opens or closes when the warning starts or
  clears. The list holds the caret's row (else the reader's) across the
  build where the warning comes or goes (`codeView.failed`, `List.HoldCaret`).
- The header names the base in editor speak (`claim.Label`, 2026-12-01: "base 1a2b3c4d5e6f · HEAD",
  "· read by host", "base snapshot …") and says no verdict; only what is wrong is added (changed
  since loaded, not reloaded, checking). Never "proved complete". The base's name is a Quiet
  counter after the coverage (`baseLabel`), so it goes first and uncounted, as Ln and Col do, and
  the coverage's own forms are unchanged; `kgz review text` line 1 is `claim.Short`, the same words.
- The binding guard stays (`reviewcomp/bind.go`, moved out of compcheck): a live window is used
  only if the file holds the part's new bytes and draws its removed lines; else a read-only copy.
- What compcheck held is held by tests: `zz_r81n_pane_test.go` (rows read back, mode said, marks
  lapse) and the R75 rig in `r75_test.go` (one warning line, mark glyphs, healing).

## The pieces

| File | What |
|---|---|
| `workspace.go` | `Workspace`: open files (tabs without a tab bar), focus, the panic guard, `Summary` |
| `frame.go` | layout, event routing, the text-input router, title bars, the key strip |
| `comments.go` | comment box, range decoration, tray, send, delivery labels |
| `bookview.go` | the workspace's view of the Book: read on change, ranges carried edit by edit |
| `safety.go`, root `internal/safego` (shared with agentport) | the panic guard off the UI goroutine: `spawn`, the guarded Port and Sink |
| `review.go` | review pane: background loading, text refresh, marks, jumps, line classes |
| `script.go`, `demo.go` | a script player that runs inside frames; the demo script |
| `loop.go`, `fixture.go` | `OpenLoop` (wiring with the stand-in agent), the scratch git workspace written without git |
| `demoagent/` | the stand-in agent's brain behind `agentport/fake` |

## Decisions

1. **Panes are editors.** File pane, review pane and comment box are each a `view.Editor` painted
   under a translate and a clip, with events translated to its rectangle. The workspace owns focus
   (`paneHost.RequestFocus` is a no-op) and is itself the `TextInputClient`: it routes typed text
   to the pane that has the keys, so the backend can keep one client for a whole frame.
2. **No offsets of its own; nothing grows with history.** Comment ranges come from
   `comments.Book.List`, stamped with their revision, and are carried to the snapshot being
   painted (`Editor.Decor`). `Book.List` maps every marker through every edit since it was
   stamped, so it is read only when the Book changes (`bookview.go`): a change ui makes, one the
   outbox makes through the guarded Sink, cmd-R, or a change noticed by a cheap fingerprint
   (batch count, marker count of the open files) in `poll`. Between those, each range is carried
   from the revision it was last placed at through the new edits only, and kept: per keystroke
   and per frame the work is one step per comment, whatever the history (review 1: 42 ms per
   keystroke+frame with 300 comments after 2000 unsaved edits, now 0.3 ms; `cost_test.go` counts
   it over history length and comment count). The open comment box holds a `comments.Selection`
   (revision, range, quote): what the user saw, carried the same way. Review lines hold offsets
   into the pane's own buffer, which only the pane changes.
3. **The agent writes the disk; the editor merges it as another actor.** `view.Document.MergeDisk`
   (new, `view/external.go`) compares the file with the text last seen on disk, and applies those
   changes as one turn of `view.Agent` wherever the buffer's unsaved changes leave room
   (`view/merge3`, by lines, never inside a line). If a change on disk meets or touches unsaved
   text, nothing is applied: CHANGED ON DISK stays, the title bar says CONFLICT, and the strip
   offers cmd-alt-R (take the file) and cmd-shift-S (keep mine). Unsaved text stays unsaved.
4. **Send saves first.** The agent reads the disk, so cmd-enter saves modified files, then seals
   and hands the batch to the `agentport.Outbox`. If a save is refused the batch still goes and
   the strip says the agent sees the older file.
5. **Review pane = the document's own row text** (`docview.NewFlat`) in a buffer of the pane, shown
   by a text view that gets no edit: its keymap has motions, selection and copy only, and typed
   letters are commands. Old/new lines, titles, lane headers and lapsed notes are line backgrounds
   (`decor.Span.LineBg`); the state of an item and the item under the caret are bars. The text is
   replaced as one minimal edit, so the reader's scroll position and caret survive a reload or a
   mark. The change set is loaded off the UI goroutine (`changeset.Load` against the session base,
   no git); everything the pane says is of the document it shows, not of one being loaded.
6. **Jumps name text by content.** Review item to file: (path, the bytes of the hunk's new side,
   the expected offset); the bytes are looked up in the buffer as it is now. Comment to file: the
   comment's stamped range. This is the (document, byte range, content hash) addressing note 11
   can reuse; no proposal of note 11 is built.
7. **The comment box is not modal** (it was until 2026-11-21; see "No invisible comment mode"
   below). A click or command elsewhere keeps what was typed as a draft. Escape with nothing typed
   cancels. Closing the window with the box open keeps
   what was typed as a draft comment (it is not sent until cmd-enter). `kgz` runs that close path:
   `giosurface.Options.OnClose` calls `Loop.Close` when the window closes, before the process
   exits (it used to `os.Exit(0)` first, so `Loop.Close` never ran in the product).
8. **A panic does not take the text down, on any goroutine.** `Workspace` recovers a panic in an
   event or a frame, logs the stack, counts it (`Panics`), closes open clips and keeps the window.
   Every goroutine ui starts goes through `spawn` / `safego.Go` (the review loader, disk checks,
   the stand-in agent); `nogo_test.go` fails on any other `go` statement under ui/. The outbox's
   goroutines are agentport's, so what they call of ui's is guarded at the boundary: the Port
   (a panic in Send becomes an error, read as UNCERTAIN: the agent may or may not have it), the
   Book as Sink, and OnChange. A loader that panics still hands back a result (an error), so the
   pane never waits for it. Tests run with `Strict`, where a panic propagates on every goroutine;
   `kgz -demo` fails if one was caught. A goroutine counted in a WaitGroup (`w.bg`, `w.loaders`,
   SaveDocs) starts through `safego.GoDone`: Done runs after the panic's report (and when the
   report re-panics, Strict), so Close's `w.bg.Wait` returns only after the report of every
   `w.bg` goroutine (spawn, spawnLayer, spawnUnlessClosed, and runCheck, which defers its own Catch
   after its Done) ended. Goroutines Close cancels but does not wait for
   (`w.loaders`, tint, the wait line, bounded calls, timers) can still report after Close. The
   cost: an OnPanic or OnServiceDown that waits for the UI goroutine, or calls Close, hangs Close
   (both docs say so).
9. **State on disk**: comments in the Book's per-user sidecar, marks in a `reviewdoc.FileStore`,
   both under a state directory outside the working tree. Restart finds drafts, batches and marks.
   `kgz FILE` keeps one state directory per repository (`<config>/kaagaz/loop/<name>-<hash of the
   path>`): `FileStore` replaces its whole file on each change, so one `marks.json` shared by two
   processes on two repositories lost one's marks. Per-repository files, not a lock, because two
   processes on one repository are already refused by the Book's lock. Marks kept in the old
   shared `<config>/kaagaz/loop/marks.json` are not carried over.
9a. **An agent dt runs, and its questions (R26, `kgz -acp`).** `ui/agentproc` runs the agent as a
   child in a process group of its own and is the Port in front of it: the handshake goes on in
   the background (session state unknown, phase "starting": the Outbox holds batches), one
   session id `acp:NAME` for the life of the state (a new process after a restart is the same
   session; what the old one had becomes Uncertain, as for any adopted batch),
   and Close ends the group (stdin closed, SIGTERM, SIGKILL after 2 s). The workspace follows the
   active session of any Port that can answer (`agentport.Answerer`) or runs its agent
   (`AgentProcess`) with a subscription of its own (`agentwatch.go`; the Outbox ignores questions):
   state, questions, when it was last heard. A question is never answered by itself: the strip
   and the tray name it and the files the request is about (`Question.Files`, from its tool
   call's locations; relative to the root when inside it, escaped, two named then "+N more";
   nothing when it names none), cmd-alt-Y picks the
   agent's `allow_once` option (never `allow_always`), cmd-alt-N its `reject_once` (or another
   reject; with none, "cancelled", and the strip says which). After `Config.QuestionWait`
   (default 10 min) dt declines it and says so: a session never waits silently.
   - Resolved (merge of stream B, 2026-11-21): the strip named "the last place the agent
     reported"; it now names the request's own files (`agentport.Question.Files`), and the
     fake agent asks by tool call id alone after reporting another place, so
     `acp-question-allow` tells the two apart. Activities are no longer followed for the strip.
   - **Doubt:** `kill -9` of dt runs no code; the agent sees its stdin close (ACP agents exit on
     that), but helpers it started are left. A helper that made its own session is never ended.

10. **Busy covers what is due.** `Busy` is true from cmd-S until the review shows the save: a save
   or merge that ended but that `poll` has not taken in yet (the file's seen hash moved) counts,
   since the review reloads for it.

## Shortcuts (the strip at the bottom shows the ones that apply)

| Key | Where | Does |
|---|---|---|
| cmd-K | file | comment on the selection, or on the caret's line |
| enter / shift-enter / esc | comment box | add / new line / cancel |
| cmd-enter | comment box | add the comment, then send (as below) |
| cmd-enter | anywhere | save, seal the draft comments, send to the active session |
| cmd-shift-enter | anywhere | send the oldest UNCERTAIN batch again |
| cmd-J / cmd-shift-J | anywhere | next / previous comment: show its file, select its range |
| cmd-shift-backspace | anywhere | remove the comment selected in the tray (also: click its ×) |
| cmd-1 / cmd-2 | anywhere | file pane / review pane (also: click) |
| m (or space, x) | review | mark the item reviewed / take the mark back (also: click `[ ]`) |
| n / p (j / k, tab / shift-tab) | review | next / previous item |
| enter (or o, or double click) | review | go to the item's place in the file |
| esc | review | back to the file |
| cmd-R | anywhere | load the change set again |
| F2 or cmd-shift-R | anywhere | demo: the stand-in agent edits its lines again |
| cmd-S, cmd-shift-S, cmd-alt-R, cmd-Z ... | file | the text view's own (`view.MacKeymap`) |
| drag the divider | | resize the panes |

## What is faked

- **The agent.** `agentport/fake` with `ui/demoagent`: for each comment it inserts a note line
  above the commented lines, or renames (`rename A to B`) on them, or answers a question in
  `NOTES.md`; the first comment of a batch also adds a line to `NOTES.md`. It reads the batch
  through `Book.Batch` instead of parsing the prompt. It works for `-agentdelay` (1.5 s).
- **"Uncertain"** appears only with `kgz -drop` (first send loses the connection).
- **The demo workspace**: copies of `port/port.go`, `README.md` and a sample `geometry.go` with a
  base commit written by `NewScratchWorkspace` (loose objects, no git), under the user's cache
  directory. With a FILE argument the loop runs on that file's real repository and the stand-in
  agent writes into it.
- The review text is coloured by the text view's Go lexer stand-in whatever the file type.

## Doubts

- **Doubt**: `MergeDisk` is new code in the save path (`view/external.go`), which rulings R8/R15
  designed on paper first. It only adds a third answer to CHANGED ON DISK and refuses on any
  contact, but it has had no independent review. Its tests are the ui tests (model monkey,
  conflict test) and `view/merge3`.
- **Doubt**: a merge that brings in the agent's lines while other text is unsaved leaves the
  document "modified" even if the user then undoes their own typing (the saved revision is older).
- **Doubt**: the review pane flattens the document into one text (`docview.NewFlat`, which its
  author calls a stopgap). Multi-item painting, per-item gutters and windows on real buffers
  (reviewdoc DECISIONS, items 1, 3, 5) are not built; marks and jumps do not depend on the flat
  text's shape beyond line lookup.
- **Doubt**: `agentport.Active` and mark-store writes run on the UI goroutine. Fine for the fake
  and a local file; a remote Port needs them moved off it.
- **Doubt**: the review reloads on saves, merges, turn ends, F2 and cmd-R, not on a watch of the
  whole tree: a file changed by another program that is not open shows after the next of those.
- **Doubt**: a change of the Book (add, remove, send, each delivery update) still costs one
  `Book.List`, which grows with the unsaved history (the marker mapping is in `comments`/`text`):
  about 10 ms with 300 comments after 2000 unsaved edits, once per such change, never per key.
  A change to the Book by other code that adds no comment, removes none and seals no batch (an
  edited body, say) shows after the next change, cmd-R, or `Workspace.BookChanged`.
- **Doubt**: a panic in agentport's own outbox code (not in what it calls of ui's) still ends the
  process; that package is not ui's.
- (Settled: batches left Delivered by an earlier run become Uncertain after 10 s of silence
  from their session; consolidation round.)
- **Doubt**: cmd-K shadows the text view's `cmd-k cmd-s` chord in this window.

## Consolidation round (2026-11-20)

- **The review pane opens with one line about the base** (NEXT item 5, "zen simple"):
  `review/claim`'s short form in place of the document's base row, e.g.
  `base: session snapshot 1a2b3c4d5e6f · complete against a hostile agent`. `b`
  in the review pane swaps in the long form (full ids, paths, state directory, what is outside
  the claim) and back. The title's verdict is `claim.Verdict()`. ui no longer has words of its
  own for the claim: `baseLine` is gone.
- **The comments strip says one quiet line about the way to the agent** when there is
  something to say: the oldest uncertain batch, "its session is gone" when
  `agentport.SessionLost` says so, with `cmd-shift-enter` (send again) and the new
  `cmd-alt-backspace` (abandon: the comments are drafts again); else `Outbox.Fault()`.
  The Outbox's 10 s silence timer (agentport DECISIONS) makes a vanished session's batch
  Uncertain without anyone pressing Kick. Test: `outboxnote_test.go`.
- `internal/safego` is the root package shared with agentport; `nogo_test.go` allows no file
  under ui/ a bare `go`.

## Fix round after review 1c (2026-11-20)

- **A line-structured text gets `display.SafeLine`, never `display.Safe`** (which keeps
  newlines, for prose). The claim lines (`claimLines`) and the strip's "outbox: ... (see the
  terminal)" line use it; `review/claim` also holds its own lines together whatever escaper it
  is given (`oneLine`), so a working tree whose path holds a newline cannot forge an "outside
  the claim:" line (`TestZZReview1cClaimLinesCannotBeForgedByAPath`).
- **Every log line goes through `display.Logf`** (guard, panicked, the kept composer draft):
  arguments are escaped by the one rule, a stack or a typed body as `display.Lines`. A source
  test in internal/display bans `log.Print*`/`log.Fatal*` everywhere but there.

## Depends on the owner

| Here | Waits on |
|---|---|
| The editor holds the Outbox and asks the Port for the active session | who holds the agent connection, and what "active session" means |
| Marks and comments are per user, outside the repository | whether they are shared across users |
| Agent edits arrive through the disk and are merged by lines | whether agents should send buffer transactions instead (note 03, D5) |
| Send saves all modified open files | whether sending may save, or must refuse while unsaved |

## Views and the window; the control channel (2026-11-20)

- **A view is not the window.** A view is what a host asked to see, addressed by the ID it
  chose: a file at a line range, the review, references (`wire.ShowRequest`). The `Workspace`
  is one window that holds views; where a view lands (file pane, review pane) is the window's
  choice, and no request names a pane, a position, a size or a key. `control.go` speaks only of
  views (`Workspace.views`: ID to what it shows; the same ID focuses the same view). A host that
  owns the layout would take views without this window: not built. Today's panes are still
  the window's two fixed slots; a references view of several is a multibuffer (below, R62).
- **`Control` is the workspace's `wire.Editor`.** `Show` and `Comment` are queued for the UI
  goroutine (`Workspace.jobs`, run in the frame after `poll`, the window woken) and the caller
  waits; `Resolve` reads files on the caller's goroutine and touches no view. Closing the
  window fails waiting requests with `closed`. Every path is resolved by `Control.resolve`:
  inside the root after symlinks, a regular file, at most 32 MiB, the lines must exist. The
  strip says which session asked (`DT_SESSION`), escaped.
- **`LoopOptions.Port`** replaces the stand-in agent (never started then). `kgz -agent host`
  passes `wire.TextRoute(hub)`, so cmd-enter hands the batch to the host's terminal.
- The tray shows comment bodies through `display.Safe` (a `kgz comment` body is untrusted).
- **Doubt**: `kgz comment` adds a comment authored `Human`; the channel cannot tell a person in
  a terminal from an agent running `kgz comment`.

## The review pane as code; gutter marks (2026-11-20; note 12 and its Revision)

- **Two sides of one pane.** `reviewPane.code` (codeview.go) shows the shown document as a
  composite (`ui/reviewcomp`) in a `view.List`; the plain text stays and is what `ReviewText`,
  the marks by letter and the existing tests use. `Config.CodeView` picks the start; `kgz`'s
  window starts as code, tests and the scripted demo as text. The switch is a pointer target in
  the pane's title ("Show as code" / "Show as text") and a button in the composite's first row.
  The composite is built only while the code side is on (it opens a tab per changed file).
- **Packages under `ui/`**, not `review/`: that tree belongs to another stream. `reviewcomp`
  builds, `reviewcomp/compcheck` judges and imports nothing of the builder.
- **Which parts are live.** A line hunk whose lines the document shows byte for byte, or with
  tabs alone escaped (`\u{9}`), ending in a plain `\n`, in a file whose disk text holds the
  part's new bytes at the computed offset (or exactly once). Everything else is a read-only copy
  of the document's own lines. **Doubt**: reviewdoc escapes a leading tab on purpose (tab and
  spaces look alike); the code view shows the file as an editor does, so that difference is
  visible only in the plain text.
- **Binding** follows Revision R2 (`Document.DiskText`, then a line diff into the buffer through
  `merge3.Merge(disk, disk, buffer)`). CRLF files and files without a final newline are copies.
  At most 64 files are opened; further ones are copies that say so.
- **Marks.** `markItem` refuses while the composite is not proved or the item's lines drifted
  (I19). It calls `Session.Mark`.
- **Reload.** A new document swaps the snapshot at once; items keep their IDs, excerpts their
  markers and context when their ContentID is unchanged, the List keeps its anchor. A banner
  counts changed / new / gone items until dismissed. Note 12 §5's pending snapshot and `u` are
  not built: order can change under the reader on a reload. **Doubt.**
- **Keys in the code view**: letters type. cmd-E is the mark control of the item with the
  caret; cmd-S saves that file; every other action is a pointer target.
- **Gutter marks.** `fileMarks` beside `fileDecor`: one mark per comment on its first line,
  shape by state (draft, with the agent, answered, changed, orphaned at its last known line).
  The range's background is painted only for the comment looked at (`activeComment`: selected
  in the tray, pointer on its mark or tray row, caret on its line); the bar stays. This changes
  what the file pane paints: before, every range was tinted all the time.
- **Head rows are wordy.** Every line of an item's own text that is not a part is a note row
  (`why:` with evidence, `tags:`, facts of an excerpt), because the checker demands each. A
  split item repeats `hunk path=...`. **Doubt**: reads like the plain text; the design lead may
  fold these behind the pills.
- `monkey_test.go` turns the code view off when a random click finds the switch: its model of
  the review pane is "letters are commands". No monkey types in the code view yet.
- **Interface wanted from stream B** (`review/reviewdoc`): (1) the target-side byte offset of
  each `Part` (today recomputed from base offsets and sizes in `targetOffsets`); (2) a per-line
  "exact but for tabs" flag, or the unescaped predicate, instead of matching `\u{9}`; (3) a
  base-side anchor in `comments` for
  comments on removed lines.
- **After the merge of `editor` (2026-11-20).** Scenarios `gutter-marks.txt` and
  `code-view.txt` (testdata/scenarios) hold the behaviour tests, with right-to-left and CJK
  lines in both views; `testrig` got five commands and five probes for them (its README says
  which). The loop demo's frames were rewritten: they differ only by the title's switch, the
  gutter marks and the tint that now shows for the comment looked at only. Gutter marks ask
  whether a comment's text changed only for marks in view (`fileMarks`), so a frame's cost does
  not grow with comments out of view. A wheel during a drag in the code view goes to the list.
- **Busy counts the outbox (2026-11-20, rig fix).** `Busy` is true while the outbox has a batch
  or an agent's event not yet handled or a call to the agent in flight (`idle.go`: a `Flush`
  with a done context, and one goroutine that waits for it to settle). A held or queued batch
  waiting on the agent is not busy. The Book sink sets `reviewDirty` when a batch settles, so
  the review reload is due before the outbox is idle. `Loop.Busy` adds a prompt the stand-in
  agent has not handled when it runs on its own; `Loop.RunAgent` runs it by hand and looks at
  the disk at once (as a watch event would).
- **Comment ranges snap to characters (2026-11-20, rig fix).** `stamp.at` hands back offsets of
  another revision when a frame paints a snapshot older than the stamp; they could fall inside a
  multibyte character, and `fileMarks`' slice panicked ("range splits a UTF-8 sequence",
  gutter-marks about 1 run in 200 once `agent run` merged the agent's edit at once). Offsets are
  now clipped to rune boundaries. **Doubt:** the older-snapshot case still paints a range one
  frame off; the stamp could keep the revision it was placed at for each snapshot.
- **Comment boxes (ruling R33, 2026-11-20; `boxes.go`).** A commented range always shows a
  highlight (`quiet`, the state's colour halfway to the text background; in full for the comment
  looked at) and its gutter mark. What the comments say is in a box under the range's last
  line: a `view.Box`, a block of the row tree, so the lines under it make room and nothing is
  painted right of the code. Closed by default; a press on the gutter mark or cmd-shift-K with
  the caret on one of the range's lines opens or closes it. Nothing else does: an agent's
  answer changes the mark and the tray's counts. Decisions:
  - **One box per range.** Comments whose ranges are equal in the snapshot painted share a box
    (creation order). The box is named by its first comment. A comment whose text is gone sits
    on the line its mark is on.
  - **Open is the workspace's, by comment**, not a pane's: a box is open while any of its
    comments is marked open, and the review pane's excerpts show the same boxes as the file's
    tab (`List.Boxes`). Not kept across a restart: closed is the default.
  - **The line pointed at stays** because a box is always under the lines of its range and the
    views keep their place by content. So a box opened under the last line in view is not
    scrolled to; the strip says "open under its line: scroll down". The comment box is the
    exception (`Editor.RevealBox`): the reader is about to type in it.
  - **Untrusted text.** Bodies and notes go through `display.Safe` and are laid out by
    `view.Flow` (the text view on a private buffer), so wrap, right-to-left rows and wide
    characters are the file's own. Who and which state is a line of the workspace's words in
    the interface face, per part: a body cannot forge it. Shown text is cut at `comments.MaxText`
    (64 KiB; 16 KiB before h5) with a line that says so: only a text another writer kept over
    the limit is ever cut, as no Book takes a longer one by default.
  - **One way to type a comment.** The comment box (`composer`) is now a box under the range,
    for a new comment and for a draft: a press on a draft's text in its open box, or cmd-alt-K,
    opens it holding the draft; enter is `Book.EditBody`, esc leaves the draft. What was sent
    is not edited. The floating box is gone.
  - Box heights are whole rows of the code font, so lines under a box keep the rhythm (and a
    text frame shows them on its grid).
  - `deliveryLabel` is split: `stateLabel` (the state alone, the box's head) and the tray's
    line with the agent's last note.
  - **Doubt:** colours. `quiet` derives three colours from the palette (no new literal), named
    `draft-quiet`, `sent-quiet`, `done-quiet` for frames; stream D's theme should make "comment
    range, quiet" a role. The box itself uses `colBox`, the bars the mark colours.
  - **Doubt:** in the review pane a press inside a box does nothing (the text view swallows
    it); editing a draft is the file pane's. cmd-alt-K there says so.
  - **Doubt:** cmd-shift-K and cmd-alt-K are my choice of keys; the hint for the first shows
    only while the caret is in a commented range, and at 120 columns it pushes "cmd-S save" and
    "cmd-2 review" off the strip.
  - **Doubt:** two comments on one line but different ranges get two boxes under that line and
    two marks side by side; a press on a mark is told apart only by which mark `MarkAt` names
    first (the whole gutter cell is the target of the first mark on the line).
  - **Doubt:** a comment hidden while it is in the comment box leaves its box (if it is alone)
    for the comment box, which is 5 rows; the lines under it move by the difference.
- **Pane fix (2026-11-20, after the review of the pane: scenarios `zz-panerev-*`).** Six
  findings, four classes. It amends "Comment boxes" above where it says so.
  - **(a) An action in a pane names its target from that pane.** cmd-K comments on the
    selection (or the caret's line) of the pane that has the keys: `beginComment` asks
    `caretEditor`, which is the file pane's editor or the excerpt with the caret, and only an
    excerpt of the file itself (`fe.Doc == t.doc`; a read-only copy has a caret in no file).
    The comment box is still the file tab's: the file is shown and gets the keys while it is
    typed, and they go back to the review pane when the box closes (`composer.back`). With the
    review pane showing plain text there is no caret in code, and cmd-K says so instead of
    commenting where the file pane's caret was left. The caret's file is asked of the
    composite by node (`Snapshot.PathOf`), not through the review item, so it also works in a
    ghost (below). A press on an item's mark control is checked against what the last frame
    painted (`List.Painted`): if the row is another item by now, nothing is marked.
  - **(b) A mark is of what the item shows.** `reviewcomp` records per live excerpt what it
    shows besides its parts' new bytes (`shown`: the context above, between and below the
    parts, read from the file as the review read it, and the context counts), again at every
    build. `drifted` compares all of it: a line put in where lines were removed, an edit to a
    context line, or bounds moved by the reader's own edit make the item "changed since
    loaded", and the pane refuses the mark. The session's mark names the content id
    only (R115): a mark already made does not lapse in the store when only context changes (the
    pane shows "changed" over it while it is so).
  - **(c) One box per range, in one place per pane** (amends "One box per range", "Open is
    the workspace's" and the doubt on two marks). Each gutter mark is its own pointer target
    (`view.Editor.paintMarks`: marks of one line share the gutter cell), and cmd-shift-K takes
    the smallest range that holds the caret, so two ranges on one line can both be opened.
    In the review pane a comment's mark and its box are in one excerpt only, the one whose
    change is nearest to the range (`reviewcomp.Snapshot.Home`; `List.Marks` and `List.Boxes`
    are told which item asks): two excerpts with overlapping context no longer both open the
    box and push each other's lines. There the mark is on the first of the range's lines the
    excerpt shows and the box under the last of them, so a range that goes on below the
    excerpt is read where its mark was pressed. Open or closed is still the workspace's.
  - **(d) A reload keeps the reader's rows.** Nodes of an item are named by its place (file
    and first declaration: `assignSlots`), not by its content, so an item an agent changed is
    the same row with its editor and caret; if its new parts are among the lines the excerpt
    showed, it goes on showing those lines. `view.List` keeps the row the reader is at where
    it was over any change of the source (`listHold`: the pointer's row, else the first row
    wholly in view); for that the text view may rest inside a block above a row
    (`Editor.restsAt`). If the reader's item changed and the document now has it elsewhere
    (another lane) or not at all, its rows stay as a **ghost** (`leaveGhost`): a head that
    says "changed since you looked: now under <lane>" with a mark control that shows changed
    and does nothing, and the item's live excerpts. The item itself is shown where the
    document has it. The banner's OK puts ghosts away. `compcheck` knows ghosts
    (`Meta.Ghost`, `checkGhost`): not of the document, never markable, text only from a
    file's own buffer.
  - Golden frames of `code-view` (`drift`, `scripts`) were rewritten: the excerpt keeps its
    caret and the item its place over the reloads, which is the point of (d).
  - **Doubt:** `zz-panerev-box-two-excerpts` does not pass and cannot as written. Its line
    32 (`expect row 19 ~ "    7  func Two() int {"`) is a precondition, before any press, and
    fails on the reviewer's own commit e59b593: the line begins at 416 px, 19.8 rows, so the
    text surface puts its gutter mark in legend row 19 and its text in row 20. The behaviour
    it is after holds (`pane-box-one-excerpt`, the same setup with rows 20 and 21, and the
    upper excerpt checked too). Moving the layout 9 to 17 px to fit was not done.
  - **Doubt:** the ghost is a new kind of row the checker lets through; it is one per reload
    at most (the reader's item) and says what it is, but it is text in the pane that is not
    the document's. An item of the reader's that is simply gone is kept as a ghost too
    ("no longer in the review"). Items the reader is not at still move without a trace other
    than the banner.
  - **Doubt:** a second mark's target on a line is half a character wide (the marks are half
    a mark apart); enough for a pointer, small for a finger. The look is note 14's.
  - **Doubt:** the nominal context is checked from the file on disk at build time; if the
    file was written between the review's read and the build, the parts' own check
    (`CheckBound`) catches the parts, not the context.
  - **Doubt:** with the comment box in the file tab, a comment begun in the review pane of
    the one-pane layout switches panes for as long as it is typed.
- **States of the text route are short (2026-11-20, the owner's taste; R26).** "handed over:
  arrival cannot be confirmed" is gone. A comment whose batch is `HandedOver` says what the
  route knows, from `Batch.Taken` and the session (`handedLabel`): "pasted, not yet sent" (the
  text is in the terminal's line; he presses enter), "entered in the terminal" (the host
  submitted it, or he said he took it), "copied, not yet pasted" and "pasted" for the
  clipboard. None says delivered or names the agent; the route suffix (" · via text") stays.
  **Doubt:** a `textsink.Typist` used without `wire` or `embed` that submits and never calls
  `Taken` would read "pasted, not yet sent" though it was entered; both routes in use set
  `Taken` on submission.
- **Why `zz-panerev-box-two-excerpts` stays red (2026-11-20, asked by the manager).** Not a
  misalignment a user sees. `view/marks.go` draws a mark centred on its row (`cy = top +
  lineH/2`), where the row's text is. The text surface indexes the two by different rules
  (`backend/textsurface/grid.go`): `Glyphs` puts text in the row nearest its top
  (`floor((top+CellH/2)/CellH)`); `Fill` takes the mark (9.92 px tall, under `CellH/2`) for
  an underline and files it under "the row above the cell boundary nearest to it"
  (`floor(cy/CellH+0.5)-1`), which is `floor(top/CellH)`. In the file tab rows begin 5 px into
  a cell and both say the same row. In the list this line begins at 416 px = 19.81 cells: it
  covers 4 px of cell 19 and 17 px of cell 20, the text is in row 20, and the legend files the
  mark in 19. The scenario asks for text and mark both in 19: the legend number is the
  artefact, the row number is one too low. Making the surface index a mark with its row would
  move the legend to 20 and the scenario would still fail (and `backend/` is stream D's).
- **Comments on removed lines (2026-11-20, pane-shown).** Stream B's API is
  used (`Part.TargetOff`, `Line.ExactTabs`,
  `comments.AddBase`/`AttachBase`/`ListBase`). Amends "Marks" and (b) above.
  - `targetOffsets` and `asInFile` are gone: `Part.TargetOff` and `Line.ExactTabs`. A line
    ending in a tab is now a copy (it was live): its tab would show as nothing.
  - **Removed lines take comments** (`basecomments.go`). A press on a removed row of a live
    excerpt (`view.List.OnBlock`, `Editor.BlockRowAt`) opens the comment box on that line;
    shift-press on another row of the same run while it is open takes the rows between. Enter
    is `Book.AddBase` with `Doc.Scope` and `Doc.BaseLabel()`, the range in
    `Item.BaseFile()`'s bytes. Every build of the code view attaches each item's base file
    (`AttachBase`, once per document). Marks come from `ListBase`: a `decor.Mark` with
    `Block`/`Row` is drawn beside a removed row (`view.paintBlocks`, same `DrawMark`, no new
    colour); its box is a `view.Box` with `Above`: under the removed rows, above the line
    they were removed before. Open/closed is the workspace's, as for every box.
  - **Doubt:** the comment box for removed lines is the file tab's, under the line above where
    the lines were (one place a comment is typed); the file tab does not show the removed
    lines it is about. Its head says "Comment on removed line N of <base path> in <label>".
  - **Doubt:** comments on removed lines are not in the tray (`Book.List` leaves them out),
    are not edited in place (`editAtCaret` is the file pane's), and one whose quote is not in
    the base shown now (orphaned) has no mark in the pane. They count in the draft count.
  - `BannerRow.Order` is not on `editor` (BannerRow has `Problems` only): not rendered.

## The theme (ruling R32, 2026-11-20)

- **The workspace holds one resolved `view.Theme`** (`Workspace.th`) and every colour, face and
  named length of its drawing code is a role of it. frame.go's `col*` variables and size
  constants are gone, with the literals in review.go and palette.go. The mapping: chrome
  (title bars, strips, tray): Panel; focused title: Tints.SelectedRow; lines: Hairline; words:
  Text, and Secondary for the dim ones (they carry facts: "agent: idle", a state; Tertiary
  never does alone); accent: You; warn: NeedsYou; ok: Added; bad: Removed; a box: Floating;
  comment ranges: Tints.Draft/Sent/Done and their quiet roles, Tints.Composing; review rows:
  Tints.AddedTint, RemovedTint, Heading (title), Lane, RemovedEmphasis (banner), Notice
  (lapsed), Panel (hunk). Lengths: `view.Space`.
- **`SetTheme` repaints everything at the next frame**: every open tab's editor, the review
  text, the code list and its editors, the comment box being written, every flow of an open
  box, the window's own shape cache and label face; and it builds the code composite again
  (the composite holds the colours of added rows; found by the rig's role check, not by
  reading). It returns the contrast issues (`view.Theme.Check`) and keeps them for
  `ThemeIssues`. Nothing is repaired.
- **`Config.Font` is the code face where a theme names none.** A host that sets only colours
  must not change the face the workspace was opened with; a theme that sets `Code` wins, part
  by part (`Workspace.resolve`).
- **`ColorNames(theme)`** takes the theme: the same names for the same roles in any theme, so
  a text frame reads the same. "hi" (the focused title) is gone: it is the selected-row tint,
  "curline". "dim" is Tertiary. New: "notice", "pill". A hunk row is Panel, which a legend
  leaves out as it does every chrome background.
- `handedLabel`, `stateLabel` and `markLook` take the theme: they return a colour and are not
  methods. In codeview.go and review.go nothing else changed (another builder is there).
- **Still literal, and why:** gaps between two labels of a strip (6, 12, 16, 18 px), the
  widths a tray row gives its parts (230, 30), the 2 px focus underline and 1 px rules, a
  box's free pixel, the most a comment box is wide (560), the least a pane is (60), pointer
  slop (4). They are layout of the interim window, which note 14 replaces (one header row,
  no key strip); naming each as a role now would put roles in the theme that the next layout
  deletes. Named, and roles: every height and padding that note 14 keeps (`view.Space`).
- **Doubt:** hosts get issues from `SetTheme`'s return; `embed.SetLook` (stream D) calls
  `Check` itself, so the list is computed twice there. Harmless; D may use the return.

## The pane after review 2 (2026-11-20): acted on as painted

Files: `shown.go` (the pane and the last frame), `view/painted.go` (what a frame reports). Tests:
`shown_test.go`, `view/painted_test.go`; the reviewer's `zz_panerev2_*` and `zz-panerev2-*`.

- **An action is aimed at the last painted frame.** A finished reload is taken in at the end of
  any event (`poll`), so between two frames the pane's document can be one no frame has painted.
  Every action that finds its target through the pane's document asks `unpainted()` first: the
  mark by press and by cmd-E, the banner's OK, a press on a removed row, and in the plain text
  the letters m/n/p/enter, tab and a press. If the last frame did not paint the pane as it is now
  (code view: `List.Painted()` is not the source's current snapshot; plain text: the frame painted
  another revision of the pane's buffer; either: the frame painted the other view, or none), the
  action does nothing, says "nothing done: the review changed as you pressed" and asks for a
  frame. Dropped, not held for the next frame: a held press would land on rows no frame showed. Not gated: `b`/More (no target), typing in an excerpt (the caret is a place
  in the file's buffer and the editor is the painted item's), a press on a comment's mark (named
  by comment id). Rejected: taking reloads in only in frames (the reviewer's tests, rightly, let
  events move the document; a window may deliver many events per frame).
- **Fact rows, file names and item heads wrap** (`view.HeadRow.Wrap`): nothing they say is cut at
  the pane's edge.
- **n, and a mark, bring the item into view** (`view.Editor.RevealBelow`): n shows all of the
  item it goes to if the pane holds it, and after a mark the next item is brought into view with
  the one just marked. Scenario `loop-demo`: three row numbers and five frames follow the new
  scroll positions.
- **Every draft has a place on the screen.** The tray lists comments on removed lines too
  (`trayList`). One whose removed rows the pane does not show now (the change no longer removes
  the lines, or the pane shows the plain text) is `placeless`: its tray row is the only place it
  is, so `trayPick` never leaves it out for newer rows or the selected one, and the row says
  "base line". A press on its row says what it is on; × removes it. If the row has no room for all
  its words, the press also opens the comment box on it, under the caret's line of the file shown
  (`openStray`, R75): with a multibuffer over the review (nothing closes one but the window's end)
  or past the live files no key or click showed the rest of it. That box edits the draft and never
  makes a comment on the line it happens to be under. A folded draft on a file's line needs nothing:
  cmd-J brings its row back and its mark in the file's tab opens all of it (e and f, listed).
  A draft inside a fold is `placeless` too (`foldOf`), on a removed, added or context line: a
  folded row is never painted, and the file's tab may show another file or other lines. A removed
  line's row still says "removed". Reaching it from the tray (a press, or the step through the
  comments) shows it: one on a file line in the file's tab, which has no folds, so the review's
  fold stays; one on a removed line in the review pane, the only pane with those rows, so the jump
  opens the fold (`setFolds`). No ruling says a jump unfolds; it is the
  small way to make "shows it" true. Like any open by hand it marks nothing, and the item stays open (R69a). The jump reveals the
  comment's box (`List.RevealBox`): the item's top alone left a line far down a long item off
  screen. **Doubt:** a step through the comments opens every fold it passes with such a draft.
- **A load cut short by the clock is read again** (`refineCoarse`). Cause of the
  `zz-panerev-reload-keeps-place` failure under load, as far as it could be shown: the loader gave
  each file's diff one second by the wall clock; a diff that runs out is coarse and the review is
  another document (that scenario: 31 items for 3), and nothing loaded it again, so the scenario
  waited its 20 s. Forcing the deadline to 1 ns gives exactly that failure, at that line, in 20 s.
  The failure itself did not come back in 160 runs under load at 575bce7, so the link is by
  signature, not by capture. Now a coarse document is loaded again with 4 s, then 16 s, and
  not shown meanwhile (shown, the reader's items became others and came back, each under a
  "changed" banner: every scenario of the pane passes with every first load forced coarse);
  one still coarse after that is shown, and kept until a load comes back fine.
- **Doubt:** with more placeless drafts than the tray has rows (6), the oldest have no row;
  the header's count still has them. The tray lists file comments first, then comments on
  removed lines, not strictly by age.
- **Doubt:** a reload that lands between a frame and a press makes that press do nothing (said
  in the strip). Right for the reader; a script that presses without a frame after its own
  write will see it.

## The pane after review 3 (2026-11-20): one gate for what is shown

- **A press in the plain text needs the text where the frame painted it.** The text view scrolls
  in the wheel event; the frame records where it painted (`paintedY`, `paintedIn`), and a press
  that finds the text elsewhere is dropped before the text view sees it (the caret stays), said
  in the strip, and a frame is asked for (`pressOffFrame`). The code view needs nothing: a
  `view.List` applies a wheel in its next frame and finds a press through that frame's layout.
  Keys are not gated on this: they act on the caret's item, not on a place on the screen.
- **One gate for what the pane shows** (`refreshReview`): the session's document is shown only if
  it is of the load poll let in (`rv.load`, a load being known by its ledger). While the session
  is ahead (a coarse load being read again) every refresh, whoever asks (b, a mark), re-shows the
  document the reader has. A mark or unmark in that time is refused and said (`reading`): the
  session would make it on a document the pane cannot show.
- **Doubt:** while a coarse load is read again (up to 4 s + 16 s per file under heavy load) the
  reader cannot mark. Showing a mark made on the hidden document would need the session to keep
  two documents; for stream B, see below.
- **Doubt:** a failed or torn load still lets the session's document in (as before), which may be
  a coarse one that was being held.
- **For stream B:** `reviewdoc.Doc` has no name for "which load"; the pane uses `Doc.Ledger`
  pointer identity. A `Session.Reload` that returned the new document without installing it
  (install on the UI goroutine's say-so) would remove the window in which the session is ahead
  of the screen, and with it the refusal above.

## Comment button (R47.7), 2026-11-21

- The file pane's editor gets `OnComment` and `CommentReady` (ui/commentbutton.go): the button
  opens the comment box on what it names, as cmd-K does; no button while the box is open. The
  embedded view is this workspace, so it has it too (embed/commentbutton_test.go). Hover reaches
  the editor through `Workspace.hover`; a pointer leaving the window is `port.PointerLeave`.
- The review pane (plain or code view) has no button yet: the multibuffer gets it from view/
  (List would forward hover to its editors and set their `OnComment`).

## Merge of stream B's R37 (no demotion), 2026-11-21

- `NewScratchWorkspace` writes an index that stages its commit, as a clone has. Without one,
  stream B's workspace facts (rightly) read every file as staged for removal, so the review's
  UNCOMMITTED / ONLY HERE rows described the fixture, not the session (`git status` of a fresh
  scratch tree is now checked clean in `TestScratchWorkspace`).
- No item is demoted any more: the fixture's comment edit on `type Point` is a Logic item listed
  above `Area`. Tests that looked at `Area`'s removed rows run in a taller window; scenarios that
  scrolled to fixed rows scroll further; `loop-demo` follows the new order (all four items Logic,
  in file order). ui had no code of its own for Mechanical lanes or repeat rows to drop.

## Host fonts (R47(4)), 2026-11-21

- `SetTheme` marks the theme's font files due; the frame hands them to its shaper before
  anything is shaped (`loadFonts`, again for a new shaper). Refusals: `FontIssues`, the strip,
  and a new count in `hostState` so OnChange fires (embed's `EvFonts`).
- `SetTheme` now reaches the multibuffer's List too (it was missed: a multibuffer open during a
  theme change kept the old faces and colours). The edit is in hooks.go, not ui/mbuf.

## File identity (revmbms2), 2026-11-21

- `Workspace.rel` is the one identity of a file and now asks the file system
  (`internal/fileid`): each component spelled as its directory holds it, found by
  `os.SameFile` (device+inode), symlinks resolved while the target stays inside the root.
  `C.go`/`c.go` on macOS, NFD/NFC on APFS, a link and its target: one name, so one tab, one
  Document, one comment key. The control channel's `resolve` reports that name too.
- A memo (existing files only) saves directory reads; every use is checked by SameFile.
  **Doubt**: a case-only rename on disk keeps the old spelling for names already remembered
  (I/O still reaches the file; only the key's spelling is stale). A link to a file outside the
  root keeps the link's name (two such links are two documents).

## The comment box takes the caret and is as tall as its text (Piyush on the Mac, 2026-11-21)

- **Focus**: `openComposer` ends with `syncFocus`, and `closeComposer` (which every close path
  goes through: enter, cmd-enter, esc, Send, the window closing) does too, so whatever opens the
  box (cmd-K, the gutter button by click or tap, a press on a draft, cmd-alt-K, a removed row,
  an excerpt) moves the caret and the keys into its typing area, and closing gives them back to
  the pane that had them, its caret where it was. Before, the button's path left the file editor
  focused (its caret blinked in the code) until some later event synced. `Workspace.CaretIn`
  (probe `caret-in`, embed `State.CaretIn`) reports which views say they have the caret, so a
  test sees two blinking.
- **Height**: the box was the heading plus a fixed three rows of typing area; the two rows under
  a one-line comment were that reserve and meant nothing. Now the typing area is the rows of its
  text as laid out (`view.Editor.ContentHeight`, one row when empty, up to `compMaxRows` = 12,
  then it scrolls), so the box grows a row per line or wrap. A wrap found only when the text is
  laid out at the box's width asks for one more frame.
- **Thread**: a comment typed on a range that already has comments shows that range's box (its
  comments) above the typing area, open or not (`boxesOf`, `thread`).
- embed `State.CommentButton` is where the button was last painted (line and point), for hosts
  and the selftest (M8 clicks it with the real pointer on macOS).

## No invisible comment mode (Piyush on the Mac, 2026-11-21)

He ended in the comment box with no box or caret on screen: the strip said "finish the comment
first", and typing, cmd-Z, cmd-S and clicks in the text did nothing. What made it possible: the
box was modal (every press outside it, every command but send, refused), and a box can leave the
screen (the pane scrolled, a removed row's box opened under a line far off in the file, a press
beside a mark on the comment button's half of the cell). Deleted: the refusal message and the
modality, at all five sites (pointer, key, `Run`, both comment-button handlers).

- `parkComposer` is the one way out that is not enter: nothing typed (blanks only), cancelled; a
  draft looked at and not changed, as it was; else a draft (`Book.Add`, `AddBase` or `EditBody`),
  its box collapsed to its draft mark, counted in the strip, remembered in `Workspace.parked` so
  that its mark opens it again in the box, caret at the end (`editComment`). A finished draft
  (enter) is not parked: its mark opens its box as before.
- Callers: a press anywhere but the box (judged against the last frame before the box's rows
  leave the text: a press on text puts the caret where the text was), a tray row, any workspace
  command but allow/deny/save/send/comment (key and `Run`), the comment button elsewhere, the
  window closing.
- A box out of the views is parked by one rule, not by its callers (fix-fl2-box): `hostComposer`
  runs in `syncFocus` and at every frame and parks a box whose host is gone (its file's tab not
  the file shown; its excerpt gone from the multibuffer, another file's, or no longer showing a
  line of its range; its range not placed in the text). It replaced the park calls in `show` and
  `closeMultibuffer` and covers what had none (the multibuffer opened again on other excerpts
  while typing in one). The box is a holder of its file (`sweep`), so a multibuffer that lets go
  of the file does not close it before what was typed is a draft on it.
- esc: nothing typed, cancel; typed, park. esc never deletes a draft (R56): removed the rule "an
  esc right after deletes that draft" and `Workspace.escKept`, which deleted a parked draft on
  an esc after typed text, and all of an edited draft (text confirmed earlier included) on esc
  twice. A draft is deleted by emptying its text (empty boxes vanish) or the tray's remove.
- Empty means gone, in one place (`writeDraft`, fix2-fl2-box): every way the box writes a
  draft back (enter, a click out, a parked box, cmd-enter) goes through it, and an emptied draft
  is deleted as the tray's remove deletes it (`removeComment`). Only esc keeps it as it was.
- `writeDraft` judges the comment by its state now, not when the box opened (rev3-fl2-box): a
  send waits for saves, so a draft in the box can be sealed under it. No longer Open: the box
  never changes or deletes it; typed text (not empty, not unchanged) becomes a new draft on the
  same range. `Book.Delete` keeps deleting any state: the tray's remove of a sent comment is a
  tested Book contract (batch_test), so the rule lives in the box, not the Book.
- Text the Book refuses when the box is closed (over MaxBody, say) goes to the clipboard and the
  log, and the strip says so: the box is gone and nothing typed is lost (parkComposer).
- **Doubt**: a comment sent while in the box and retyped becomes a new draft; if its batch is then
  withdrawn or fails and the old comment returns to Open, the range has two drafts (old text and
  new). Nothing is lost and the tray shows both; linking them was not cheap. Left for a ruling.
- "Which draft is in the comment box" has one answer (`editingDraft`), asked by every view
  (file tab, review excerpts, multibuffer excerpts): that draft's own box is left out wherever the
  comment box is, so it is never shown twice with its old text.
- cmd-S saves the file with the box open (the workspace's key, or the text view's cmd-S that the
  box's keymap leaves out); the box stays. cmd-Z in the box is the box's own undo.
- Every key, paste or typed text into the box asks for the box in view (`revealComposer`).
- **Doubt**: a press on the comment button's half of a commented line's comment cell still opens
  a new box (R47.7). It is now harmless (in view; a click away with nothing typed cancels it), but
  it may be what he hit "clicking marks". Branch fl-b is changing how marks are grouped and drawn.
- Comment boxes group by the line a range begins on, not by the exact range (Piyush,
  2026-11-21): a press on a line's one mark opens all its comments in one box under the last
  line any of them has, oldest first, each part with its own head and state. In an excerpt a
  mark may stand for comments of several lines (ranges beginning above it): `toggleMarkOf`
  opens or closes all their boxes together.
- Which excerpt has a line's mark is decided for the line's group, as for its box (fix-fl2-box):
  `marksOf` asks `excerptIn` with the group's range, not each comment's. The review's `Home`
  depends on the whole range (nearest change), so a one-line comment and a longer one on the
  same line had the short one's mark in one excerpt and the box it opens in the other
  (`TestGroupMarkAndBoxInOneExcerpt`).

## Marks are never refused (ruling R55, 2026-11-21; amended by R115)

- One click (or cmd-E) ticks the item and folds it (R115: a tick is a tick). Nothing is
  checked against what frames painted, and there is no "marked, not read" state.
- Bulk marks are buttons: "mark all N" on a repeat row, "mark all TAG" on the tags row, "mark
  file", "mark lane". Each item is marked as one click would; marked items are left alone (a
  bulk mark never downgrades or unmarks). The pane now builds the document with
  `Options.Repeat` so groups exist.
- Removed rows (row blocks) wrap like lines (`Editor.blockWrap`).
- **Doubt**: the brief named an "N more" expander for lines over the long-line limit; the code
  view has none (long lines are laid out in pieces and wrap whole), so nothing was kept there.
- A bulk mark is one call, `Session.MarkAll([]ContentID)` returning `(n, err)` (rev-fl2-marks):
  one store write, one pass over lapsed marks, one rebuild.
- A lapsed mark's line reads "changed since tick <date> (title)" (`claim.ChangedSinceTick`).

## A multibuffer's caret and failed reads do not depend on read order (R59, fix3-fl2-box, 2026-11-21)

- The caret's place is decided once, at open: the first excerpt, first line (`mbPane.target`).
  Until its rows land the caret is in the first excerpt that has (List.KeepCaret); when they
  land it goes there once, unless the person gave any input since open (`w.touches`, counted
  where the workspace receives keys, typing, presses and scrolls; pointer movement is not
  input). A second open, `MultibufferGoTo` or the placement itself ends it. Then nothing but the
  person moves the caret.
- A failed read stays failed: `wsBuffers.Acquire` returns the error at every build and never
  reads again (rev5: two unreadable files re-read each other for ever). Retry is the person's
  reopen only (R59a; no disk watch): the multibuffer opened again, or the review's code view
  turned on again, reads it once more; the notice says "· open again to retry". A failed
  read-only copy stays failed the same way. A second open also clears a pending caret target.
- A scale change remakes the List's editors (shaped at the old scale) with their selections, so
  it never moves the caret (rev6).

## Wall-clock tests under the race detector (fix-timing, 2026-11-21)

- `TestZZReview1FrameTimeWithHundredsOfComments` and `...AfterManyUnsavedEdits` hold a 16 ms
  frame budget, a promise in time: they skip under -race (raceEnabled, race_on_test.go) as
  they already skip under -short. The operation side of the same doubt (Book.List calls per
  keystroke, edits walked per keystroke) is in cost_test.go and runs either way.
- LoopOptions.Marks lets a test hand the loop its mark store (testrig counts its calls).

## The tree as loaded (R61, b-reviewload, 2026-11-21)

- The claim is of the tree as the load read it. `lookAtTree` (reviewtree.go) runs
  `ChangeSet.Moved` (names, sizes, times, no content) off the UI goroutine (`w.spawn`, safego)
  at five moments: a load let in (poll; covers writes during the load, and cmd-R's reload), the
  review pane getting the keys (`setFocus`), the surface getting the keyboard back (a
  `FocusEvent` false→true: the window's return; embedded, a click from the host's terminal into
  the editor, the manager's addendum to R61), and before a mark (`reading`, which every mark
  path asks). No watcher, no reload of its own; a timer only for the shown review's own check
  (below).
- While a look runs (and after one cancelled), the coverage line drops the verdict for
  `claim.Unconfirmed` ("checking for changes…"). One that ended without an answer (an error,
  timed out, panicked) says the final word `claim.NotChecked` ("not checked", the NeedsYou
  colour, never folded narrow) and heads the claim's lines with `claim.NotCheckedReload`, until
  a look or a load returns (front, 2026-12-11; the 2 s check's stat look confirms nothing, its
  whole look does); a look that did not finish is not a change. A change found replaces the verdict
  with `claim.ChangedSinceLoaded` ("changed since loaded: ctrl-alt-L reloads"), says the path once in
  the message line, heads the claim's own lines (short and long form) with `claim.Withdrawn`,
  and stays until a load with another ledger is let in: a later clean look does not take it
  back (rev-reviewload: a temporary file that came and went). Marks go through at once (R55). A
  look of a load no longer shown is dropped; one asked during a look runs after it. Busy counts
  a look, so "wait idle" is deterministic.
- Looks and the review's load run under `w.life` (Close cancels it before waiting for them), so
  closing never waits out their 60 s clocks.
- **The shown review's own check (F2(ii), 2026-12-10; off the frame 2026-12-11):** while the
  pane is shown and its head unmarked, a check 2 s after the last look landed: the rows' stats
  only until `rv.fullNext`, then the whole look. It runs on its timer's goroutine (`runCheck`;
  its state `shownCheck` and `rv.fullNext` under `w.mu`) and wakes a frame only when it has
  something to take in: a change, a look that did not finish, an unconfirmed to take back, or
  any result once it was turned off while it ran (a look asked meanwhile waits for it, then runs;
  the host's keeps host and its gaps through hostAsk). As editor's looks did: a hide cancels the
  check under way, which hands over what it says, and makes the next check due at once on show. A check that found nothing draws
  nothing: before, each drew two frames (35 against 21 per 10 s idle on docs_500);
  `review_idle_frames_test.go` holds it. `Busy` does not count a check, `LookingAtTree` does.
- Each look lstats every file the load read (one per file, no content): accepted cost of
  "names and stats only" on a big tree (rev-reviewload).
- **Doubt:** between moments the verdict stands on a tree that may have moved (the probe
  zz_probe_reviewload stays red by the manager's ruling: it changes a file with no moment
  after). Each pane focus shows "unconfirmed" for the frames a look takes: on a big tree a
  visible flicker of the header.

## `kgz show --refs`: several references are a multibuffer (R62, b-refs, 2026-11-21)

- **The way in for people and agents.** `kgz show --refs REF REF...` (or `--refs FILE`, the
  references found in a text; `-` is stdin), or a `wire.ShowRequest{Kind: ShowRefs}` from any
  host, opens a multibuffer over the references in the order given, in the review pane's place,
  with the keys: the same `openExcerpts` as testrig's `mb-open`, one excerpt per reference
  (PATH alone is the whole file). One reference keeps the old behaviour: its file in the file
  pane, as `kgz open`. A text with no reference still shows nothing and is not an error. No new
  protocol: the existing `ShowRefs` request; its answer has `Path` empty and `Note` "N
  references shown in a multibuffer". A second request replaces the excerpts (`OpenMultibuffer`'s
  rule), and is the retry of a failed read (R59a).
- **All checked first, all or nothing.** Every reference goes through `Control.resolve`
  (inside the root after symlinks, a regular file, the lines exist) and then `Control.excerpts`:
  no two may name the same lines of one file (repeated or overlapping ranges; two spellings of
  a file are one file, by the workspace name). Any failure refuses the whole request: one error
  listing each bad reference (state, reference, why; at most 20, then "and N more"), escaped
  (`display.SafeLine`), code from the first failure; nothing on screen changes. More than
  `wire.MaxRefs` references is refused, not cut. Why all or nothing: a multibuffer with silent
  holes reads as "this is everything" (R48's "nothing hidden"); an agent gets a clear error
  to fix its list. Rejected: showing the good ones and listing the bad (a half view the person
  did not ask for); merging overlaps (the order given would no longer be the order shown).
- **A range checked here can still fail to read** (the file changes after the check): the
  excerpt shows the failure and "open again to retry"; sending the request again retries
  (R59a; `TestControlShowRefsFailedReadRetriedBySendingAgain`).
- **No place in the order of opens.** The order of opens is the file pane's; a multibuffer
  reads its files itself, so a several-reference request neither supersedes nor is superseded
  by a pending file open. The same `ID` does not stand in for a multibuffer: its references are
  always the request's.
- `resolve` now refuses a line range from a program that `wire.ParseRef` would refuse (from 0,
  or backwards), for every request that resolves; and a missing file named through a symlinked
  spelling of the root (`/var` for `/private/var`) is "missing", not "outside" (`realOf`).
- **Doubt:** the multibuffer takes the keys whenever asked, even mid-typing in the file pane (as
  `kgz review` does); a file open waits instead ("a late Show does not take the pane").
- **After rev-refs (2026-11-21).** (1) One rule for every queued control request
  (`Control.do`): the job and the caller's deadline race once for the request; a request the
  caller was told failed never applies (it used to open the multibuffer a frame later). Checking
  the references also stops at the deadline, between files. (2) R59 per list: opened again,
  the caret stays when its excerpt (or its pending target) is still shown; otherwise the new
  first excerpt is the target, decided at open, so read order decides nothing. (3) A text's
  references are counted after resolving: one line named again in prose, in any spelling, is
  one reference; a repeat in a `Refs` list is still refused. Every several-or-one decision is
  made after that (a several-ref request takes its place in the order of opens as asked and
  gives it back once it turns out several). (4) Names in excerpt heads and in mbuf notices pass
  `display.SafeLine`. (5) `kgz show --refs PATH:LINE` (one argument with lines) is a reference,
  so `kgz show --refs "$@"` works for one; a bare `PATH` alone is still a file of text. Over
  `wire.MaxRefs` found in a file is refused, not cut. (6) A new editor's first window places its
  starting caret silently (view/window.go): the "caret moved to line N" note no longer covers
  "N references shown (asked from ...)".
- **Doubt:** `kgz show --refs notes.txt` and `kgz show --refs b.go` are both "a file of text";
  a whole file is shown by `kgz open b.go` or as one of several references.

## A draft's line takes the gesture; a visible draft is editable at the click (fix-draft, 2026-11-21)

Found by hand (owner): on a line holding his draft, the comment gesture made a second box; a
draft shown in a box could not be edited where he clicked. Front's ruling: a line that already
holds the person's draft never gets a second box from the gesture; the gesture puts the caret in
that draft. A visible draft is always editable: a press in it opens it with the caret at the
press. R56 stands. Tests: `testrig/zz_draftreopen_test.go` (rev-draft).

- **One step for every comment gesture** (`commentHere`): the gutter button and cmd-K, in the
  file's tab, a multibuffer excerpt, and the review's code view. It parks a box being typed,
  refuses a read-only file, then asks `draftFor`: the person's draft (Open, Human) on the range
  itself, or, for the line gesture (no selection: the caret's line, the button's line or lines),
  the first made of those whose range covers the line the range begins on (a draft over lines
  2-3 holds line 3 too). Found, the box opens on that draft (caret at the end); else a new
  comment. A selection, even of exact whole lines, is never the line gesture: it starts a range
  comment beside the draft (R56a; the gesture is a selection when [from, to) is the view's main
  selection, so the gutter button on a selection counts too). A draft whose text is gone holds
  no line: it keeps its mark until removed, but the gesture on that line makes a new comment
  (fix11c; rev11c scenarios).
- **One step that opens a draft** (`openDraft(id, host, at)`): the gesture above, the mark of a
  parked draft, a press on a draft's text in any pane's box, cmd-alt-K in any pane. host is the
  multibuffer excerpt to type in, or 0 for the file's tab (shown for it; the review's code view
  types there, as cmd-K from it always did). at is the byte of the draft for the caret (-1: end).
- **One step for a press on a gutter mark** (`pressMark`), file pane, multibuffer and code view
  alike: a parked draft's mark opens it to go on typing (pressed again, closes it: the press
  that took it out of the box is `Workspace.pressClosed`), any other mark toggles its box.
- **Box presses in every pane.** `paintBox` records each part it paints with its pane, excerpt,
  the rect of its text and its flow, in the painting editor's coordinates (it recorded the file
  pane's only, in window coordinates). `view.List.OnBox` (new) routes a press on an excerpt's
  box; `view.Flow.OffsetAt` (new) is the byte at a point of a box's text, mapped back through
  `boxText`'s escaping by `bodyOffset`.
- Removed: `commentOn`, `mbCommentOn`, `editComment`, beginComment's two openers, the file
  pane's inline parked-mark logic, `isDraft`'s "in the file pane's file", editAtCaret's "a draft
  is edited in its file's tab" refusal, and the doubts "in the review pane a press inside a box
  does nothing" and "the comment button's half of a commented line's cell opens a new box" (for
  the person's drafts; still so for a line holding only sent or agent comments).
- `BoxPad` is 6, as `ComposePad`: a draft's text in its box sits where the comment box types
  it, so a press on a character opens the draft with that character still under the pointer.
  At 8 the text moved 2 px left on opening, and the rig's cell grid put the press on the
  character before.
- `Workspace.BoxPoint` (the rig's `box click`) now presses right of the text's last row in
  view, so the caret goes to the end as scenarios written before this expect; a press at a
  column is `click R:C`.
- Scenarios moved to the ruling (they had the second box): `comment-box` (second comment on
  the same range), `draft-no-hidden-mode` (cmd-K again on the esc'd draft's line),
  `comment-box-focus` (the thread now shows above a new comment on a line whose comment was
  sent; golden `thread.txt` regenerated), `mb-comment-button` (the tap on a draft's line);
  `ui/markgroup_test.go` makes its first-line comment from a selection.
- **Doubt:** a selection of other text than a draft's on a draft's line is a new comment beside
  the draft (`zz-panerev-two-ranges-one-line` and `mb-compose` keep two ranges on a line, which
  the ruling's "never" would forbid). Whole lines selected exactly count as the line gesture.
- **Doubt:** comments on removed lines are still not edited in place: their box parts are not
  drafts to a press (`baseBoxes`), so it selects the tray row only.

## Go to the definition: cmd-click and cmd-B (b-click, 2026-11-22)

`definition.go`. cmd-click on a name in the file pane or a multibuffer excerpt, or `CmdDefinition`
(standalone cmd-B; VS Code preset ctrl-alt-B; JetBrains cmd-shift-B, its cmd-B is CmdFollow), asks the
lookups `kgz def` asks, in-process: `lookup/serve.Editor` gives them to the window (`SetDef`). Position
lookup lives only here (R68: dt asks by name).

- **The request.** One function, `defAsk`: a `DefRequest`, the name's first byte as a position in
  the text gopls reads (R75 a: the fed buffer while unsaved, else the file) and the name read in the
  buffer: a buffer position is never read in disk text, so without gopls the index goes by that name
  (rev-click). `DefRequest` is in-process only (`lookupwire.DefAt`); the wire has no positions. The path is the tab's, under the
  editor's root; `lookup/serve.rooted` turns it into the worktree's and back (one place, both ways). Budget: the agent default (10 s); esc cancels it (the order of opens).
- **Off the UI goroutine, never late (R72).** A pending definition lands unless the person moved on
  by key: typing, paste, an IME commit, or any key but a modifier alone (`w.keys`) drops it, and the
  strip says "came after you moved on: not shown". A wheel, a pointer press and the keyboard going to
  the host do not: a trackpad twitch during gopls' warm-up forfeited the jump. `SetMarkedRange` and
  `SetSelection` are no key either: Gio on macOS sends "composition cleared" whenever the caret or the
  text in view moves, so after the cmd-click itself. An IME's typing always comes as `ReplaceText`.
  Any edit to the clicked file by anyone (its buffer's revision moved, an agent's too) drops it as
  well: the position was in other text. Both are asked at the answer and again when the target has
  been read (`place.lands`); so a definition never lands in the background (the order of opens' yield
  counts the wheel and presses). esc, a newer file shown, or Close drop it silently, as every open
  does, and so does a newer definition request: it replaces the older one, whose answer says nothing.
- **Counted on disk, never landed in unsaved text (R74).** An index answer counts lines on disk:
  into a file unsaved at the question (`hit.Stale`) or at the landing it is "not shown: unsaved".
  There is no disk-to-buffer mapping: every one tried showed another line as right (rev-map). The
  check is `notShown`, made by `place.lands` at the turn, after any wait or read, so a refusal shows
  nothing, supersedes no one and pushes no step; several show the others and say "N not shown: ...".
  `defAnswer.layer` (who counted) lives from the answer to the landing. A gopls range that spelled
  the name when gopls answered (R64a: not `ColsUnconverted`) must spell it at the landing, else "not
  shown: changed"; one never checked lands only in a clean file. A refusal names no file, so the
  header has room for it, is said after what giving the place back says, and is a `Counter.Warn`: the
  file's name gives way before it. With the keys in the review it is in the file's header (the
  review's puts the coverage first), and with that header off screen in the key line.
- **Known narrowness, for Piyush (R74; front, 2026-11-22: kept, no exemption).** With gopls and the
  target file unsaved, cmd-B on a package qualifier (`fmt.`), or on an import path into an unsaved
  package, is "not shown" instead of jumping: those ranges never spell the name, so they never pass
  R64a's check. A true answer with its reason; an exemption would be a new special case.
- **What lands.** One hit: its file in the file pane, the name at the answer's column selected (no
  column to trust: the whole line, never a match on it), the keys there. Several: a multibuffer of
  their lines, each file checked as `kgz show --refs` checks references. None, or every hit outside
  the workspace: one line with the answer's fallback and notes; nothing opens.
- **The answer's column (promise 4).** A hit is its file (by the workspace's name), line and column:
  two on one line are two, and the first never stands in. All of several on one line are "not shown:
  N on one line" (the index answers by name and cannot say which); among others the line is one
  excerpt and the count is the definitions'. A byte order mark is counted in a disk column and is no
  part of the buffer or of what gopls is fed (`inBuffer`).
- **The text a line was counted in (calib 2).** gopls counts in an unsaved Go file's buffer, as fed;
  every other line counts on the disk (`defAnswer.fed`). A hit lands, or is bound, only where that
  text is proved (`sameText`): the file's very bytes (`LookupHit.Disk`, the snapshot's hash,
  in-process only), or the text at the question unchanged down to the end of its line (for a fed
  buffer the feed's revision must be the question's: `LookupHit.Fed`). Comparing can
  only refuse ("not shown: changed"): nothing carries a line between texts (R74). It is stricter than
  R74's spelling for gopls on purpose: a range still spells the name when it became its twin or was
  commented out from above. `defAnswer.asked` (the open files at the question) begins at the question
  and ends at the landing for one hit; for several, trimmed to their files, with the definitions'
  multibuffer, whose excerpts are checked again when bound (`mbuf.Code.Check`: a file read later, a
  copy past the cap), in the row and in the strip. A hit with no hash (a host's own DefFunc) into a
  clean file not open at the question lands as read.
  **Doubt:** an edit above the definition while the lookup runs refuses it, though it may be right.
- **Whose text an answer was counted in (R75).** It begins at the question's feed (`askedText`, the
  column, `lookupwire`'s generation) and ends at: the landing or a refusal, a newer request or file
  shown, esc, Close, the lookup's error or cancel; for several, at each excerpt's last bind, so when
  their multibuffer is replaced, closed, backed out of or trimmed past 32 (`mbPane.under`).
  - (a) `diskCol` turns the column both ways: the mark's three bytes on line 1; past a bad byte or in
    another encoding it is not known ("not shown: not UTF-8"). gopls's answer about a saved file
    stands only if the file was the bytes last seen, untouched from before the request to after it
    (`askedIn`: a write taken back counts); about an unsaved one only if that revision was fed.
    The index goes by the name and is asked none of this.
  - (b) an answer that another request's feed moved comes back with none, `Changed`: "not shown:
    changed" here, the reason in one line in dt.
  - (c) a copy past the cap shows a line only if it was counted in those very bytes: never one of a
    fed buffer, nor one with no hash.
  - **Doubt:** saved between the question and its feed, or rewritten with the same bytes during it,
    the answer is refused though it may be right.
  - **Doubt:** gopls reads other files from the disk itself, which can be newer than the snapshot
    whose hash a hit carries (R49b's race): not covered here.
- **A hit outside beside others is named (R75 #6).** One sentence, `defAnswer.outside`: "N not shown:
  outside the workspace" and the answer's notes, or ", N outside" after another reason. N counts
  the External hits and those the finish pass dropped as outside the worktree (`Outside`). Where the
  header has no room for a refusal's words, the key line has them (`paintHeaders`, `carryMsg`), whole
  before the keys; with no room for that beside the other warnings, "N outside" alone. A hit that
  could not be opened, like the place of an answer wholly outside, comes after the count ("not shown: unreadable, N outside · why").
- **Outside the workspace: said, not opened, but for one named exception** (R75 #6 amended,
  2026-12-02, `libfiles.go`). A hit with `wire.LookupHit.Lib` (under this machine's gopls's GOROOT
  or GOMODCACHE, in-process only, so never a remote one) is added to `w.libs` when its answer is
  read, and only then: its exact real path becomes a name (`rel`, `relDisk`, `storePath` take it as
  is; no other spelling, no ".."). `isLib` stays in `rel` (reopen, excerpts and the open all name
  by it) rather than routing lib opens apart; the guard is at the read: every read of one
  (`readFile`, a copy read) first checks `libStill` (its real path is still itself, a regular file),
  so a part swapped for a link since the answer is refused. Only with the plain local store
  (`libOK`). State: that set (path → where). Read-only is the buffer's own (`Buffer.Fix`,
  `Snapshot.Fixed`): every edit, undo, reload, merge, agent edit, cut and save refuses as for
  undecodable bytes; mbuf shows a fixed file's text. Rename, replace-in-files and the comment button
  leave it out. Left out by `isLib`: session tabs, quick open, replace-in-files, change marks and
  the R108 entry. The agent's `resolve` still says Outside (its several-hit check uses
  `resolveLocal` in the file's own folder). The header shows `Lib` as the one crumb, which opens
  no list; status lines show `pathText` ("net/http/client.go"). Any other outside hit (a sibling of
  a subdirectory root, a go.work or replace folder) stays "defined outside workspace … (not opened)".
- **One back history** (`w.backs`, cmd-alt-left / ctrl-minus): entering a multibuffer's file
  (FASTLANE 3) and a jump to a definition each push a step; back takes the newest step that can still
  go back (a closed file's, or a replaced multibuffer's, is skipped), and with none leaves the entered
  file as before. A jump's step restores the file, the selection and the pane with the keys as they
  were at the click, not as a scroll or press made while it was pending left them (clipped to a
  character of the text as it is then: the offsets follow no edit). A step asked with a nil host says
  whether it can still go back, so "back" is hinted only while one can. 32 steps.
- **Several definitions get a multibuffer of their own** (calib 1; `openOver`), over the one shown.
  Opening them in the shown one left them behind its entered file, gave them an earlier lookup's
  binds and folds, and made back build the first again by rebind (repeated lines came back "gone").
  `mbPane.under` begins at that landing and ends when back shows it again (`closeOver`: entered file,
  excerpts, counts, folds, caret and scroll as they were), at CloseMultibuffer or Close (the whole
  chain), or when more than 32 are kept (the deepest). Kept, it holds its files like any multibuffer,
  its markers follow edits, and its pending undo and paint record end when it leaves the view
  (R60c, R60d). Every `openExcerpts` (`kgz show --refs` too) leaves an entered file first: what the
  strip claims is what is shown.
- **Whose lines a set of excerpts counts is part of their identity** (rev-calib 1). An entry whose
  lines a Check says are the text's as shown (a definitions answer) has a key of its own
  (`mbEntries`, "|counted"), so it lives with that set and ends when the set is replaced, by any
  route: a later kgz show, search or OpenMultibuffer of the same numbers never takes its live
  excerpt, its bind, its fold or its item, and back's multibuffer keeps its own.
- **A disk column is read in the disk's bytes** (rev-calib 3; `inBuffer`). Whether a byte order mark
  is counted is the file's format as last seen (`Document.SeenAs`: merges and reloads change it; the
  buffer's Format stays as opened), or, where the line was proved by the text at the question, the
  format then (`askedText.format`, which ends with `asked`). Past a byte that is no UTF-8, or in a
  file of another encoding, the column is not known: "not shown: not UTF-8".
  **Doubt:** that refuses a definition behind such a byte on its own line, though its line is known.
- **The reference under the caret is a whole match** (rev-calib 5; `wire.RefAt`, its bytes in the
  line), refused where the window's edge cuts it; never looked up again as a substring.
- **A jump ends the click that asked** (calib 9; `jumpLands`). `w.capture` and the pressed editor's
  gesture begin at the press and end at the release, at a landing (either pane or the comment box), or, for the file
  pane only, when another file is shown (`show`): a drag in the other pane goes on. Ending is
  `CancelPress`, never a made-up release, which would comment from the button. `w.jumped` begins at a
  landing and ends at the next first press: until then a press of two or more clicks does nothing,
  as the rest of the click that chose in a crumb's list (R71). A landing closes that list, and
  several park the comment box, whose keys they take.
- **No underline while cmd is held.** Not cheap: view has no underline decoration, and no backend
  reports a modifier pressed alone.
- **Key strip (R66):** `defHints` in `definition.go`, called from the file and multibuffer branches
  of `hints` in `frame.go` (one call each): "definition" while a lookup is there; "back" in the file
  pane while the history has a step (the multibuffer's back hint is step 3's).
- **The strip is one line:** the answer's first note (its fallback, else its first note) and
  "(+N notes)"; `kgz def` shows them all.
- **A click past the line's end is not a name** (`view.Editor.PastLineEnd`): one line says so.
- **Doubt:** back restores the file pane's selection, not its exact scroll.
- **Doubt:** VS Code's own key is F12, which port has no key for; ctrl-alt-B is a stand-in.
- **Doubt:** a cmd-press counts as on text when the caret lands where it was pressed; a press on a
  mark or box exactly at the caret's offset would look the caret's name up.

## On the definition itself: its references (def-refs, 2026-11-28)

`definition.go`. cmd-click and cmd-B on a name whose one definition is that very name, with no
definition outside the workspace beside it (`d.exts == 0`), show its references. The self check is
the one CmdReferences makes (`atSelf`): the file asked in, open, the name's first byte where it was
at the question, gopls columns converted. Both keys do this.
- **One lookup, asked on (independent review, 2026-11-28).** `defAnswer.refsAt` asks the references on
  the first lookup's place: same order number, asker, `look.under`, back and buffer revision. The
  place's `lands` is restored to the unwrapped one and `look.what` is renamed. A first version
  started a fresh lookup. It minted a newer order (it yanked a newer Open), lost `look.under` (a
  newer cmd-B went to the background), re-read back after a hand click, and re-resolved the asker
  (closing the excerpt did not drop it). The R72 drops are the first question's: a key, an edit,
  esc, a newer lookup, or cmd-B again.
- **What leg 2 reads is its own (independent review, 2026-11-28).** Leg 2 takes a fresh `askedNow()`
  and recomputes the asked file's unsaved state and disk column, exactly as a References lookup
  started at that moment would. Leg 1's snapshot made a save of the asked file, or an agent's edit
  of a target file, between the legs read as "not shown: unsaved" or "not shown: changed". Only
  what decides who wins carries over: the place, asker, `look.under` and back.
- **Counted by what may be shown.** When the shown references are that name and one other, the
  name is dropped and the other is jumped to ("1 reference to X: f.go:N", plus the not-shown
  count). Find references itself still lists those two. A definition elsewhere, in this file or
  another, lands as before. There is never a "press again" line.
- **Doubt:** an answer of the name itself plus other workspace definitions lands as definitions.
  Tests: `defself_test.go`, `zz_neon_defrefs_order_test.go`.

## A pending lookup: one decision, its tab, "a newer file shown" (fix-def, 2026-11-24)

- **One decider, three outcomes** (manager's ruling, fix round 1). `lookLands` (definition.go)
  decides dropped or not; `toBackground` with `lookAway` decides landed or backgrounded; both are
  asked at the answer and at the turn once the target is read (`when`), `lookLands` also when a
  tab closes (`tabClosing`, from `dropTab` and from `closeTabNow` before a neighbour is shown).
  State: the question on the place (`place.look`, `lookAsk`: the asking tab, the buffer and its
  revision, `w.keys` then, a closed flag, `under`), from the request to the landing or the drop.
- **Dropped by**: esc, a newer lookup, Close (silently: its place is gone); a newer file shown
  ("the definition of X dropped: another file was shown", `shownBut`; manager, fix round 2);
  the asking tab closed by any means, cmd-W, its ×, a host's CloseFile, a close prompt's discard,
  or the one view of two that asked ("the definition of X dropped: the tab is closed"); an edit
  of the asked buffer; a key other than a bare modifier.
- **Backgrounded** ("X ready: ctrl-alt-shift-O shows it") when the asking tab's side shows
  another tab than the asker at the landing: the person or a host switched it (Keys, results,
  review, by pointer or by host). Switched back to the asking tab before the answer, it lands
  (showing the asker again supersedes nothing for it: `shownBut`). A tab an older open put there
  meanwhile (the order of opens' stall) counts as the asker's: the newer lookup still wins over
  it (`under`, set in `asRequest`). A close prompt showing backgrounds it too. Neither the
  yield's "touched since" nor `keysMoved` applies to a lookup: the hand never backgrounds it.
- **A switch to another FILE tab** in the asking side is "a newer file shown" (R72 c wins over
  the round-1 ruling; manager): dropped with its line, not backgrounded.
- **Keys are counted before any surface takes them** (`heard`, top of `Workspace.event`): the
  right-click menu's closing key, a dropdown's, an input slot's, a pane's. The menu still does
  nothing else with that key (front's narrowed rule); typed text counts in `ReplaceText` as before.
- **A newer file shown** means a side's shown tab replaced by a file tab it did not show (a tab
  switch, an open, a jump, back/forward, reopen, a close showing a neighbour). Giving the keys
  to a tab its side already shows (a press in its text, a click on its tab, the other side's
  included) is not (`showIn` supersedes only then).
- **A press that gives the keys to the other side** is `keysMoved`, as a click on that side's tab
  (`pointer`): a pending open of another kind lands as a background tab, either way.
- **Where one answer lands**: in the side of the file tab that asked (`showIn`), never over the
  other side's file; a target that is a tab only in the other side gets a second view in the
  asking side (`secondView`, the model allows one document in both sides), the other side keeps
  what it shows. Asked from a results excerpt: as before (`show`). Several answers: job E's rule
  unchanged (results beside the reader at the landing).

## Find references (nav-refs, 2026-11-24)

- **One path with a kind.** `DefRequest.Kind` (`LookDef`, `LookRefs`) is the only new state; the
  pending lookup stays `defAt`, so a references request replaces a pending definition and the other
  way round, and every R72 drop rule (key counter, asked buffer's revision, esc, a newer file,
  Close) is cmd-B's unchanged. `lookWords` is each kind's wording; `lookCmd` its command. A third
  kind is a constant, a row in each, and a lookup kind in `lookup/serve` `defFunc`.
- **Several:** the hits that may be shown are sorted out first (`mayShow`, cmd-B's checks). One
  left jumps, as a definition does; its line still counts the others ("1 reference to X: f.go:3,
  1 not shown: unsaved"). Two or more open as the multibuffer cmd-B opens. References on one line
  are one excerpt, never R75's "N on one line" refusal (that is about definitions).
- **The caret's own place alone** (the asked file, the name's start at the question): nothing moves,
  "no other references to X". An unconverted column is never taken for it.
- **Every dropped hit is counted in the line's first " · " part** ("N references to X, 1 not shown:
  changed, 2 not shown: outside the workspace, 5 not shown: dropped by the lookup"): a header shows
  only that part when narrow (frame.go). "Dropped by the lookup" is gopls's drops other than
  outside the worktree, plus hits past the per-group cap. A bind that refuses an excerpt counts the
  references on its line.
- **Index answers say "by name, not by type"** first in the tail. cmd-B's index answers do not say
  it (they say the fallback reason only); unchanged.
- **A word in a comment or a string is no name** for references (`inCode`, the index's Go
  classifier): nothing is asked. cmd-B still asks there (unchanged).
- **Keys (R86, nav-fkeys):** shift-F12 (standalone, VS Code), alt-F7 (JetBrains); it also runs by
  id (`Run`).

## Find implementations (nav-impl, 2026-11-24)

- **References' landing, a third kind** (`LookImpl`): several open as the multibuffer, one jumps,
  drops counted in the first part of the line. No "own place" rule (gopls never answers the asked
  name itself).
- **gopls alone:** an answer that is not gopls's (off, warming past the budget, the other window,
  crashed) is one line, "Find implementations needs gopls; <reason>", and nothing pending.
- **Another name:** a hit lands where one whole identifier starts at its range (`spells` with "").
  A file moved on disk during the lookup is refused before it reaches here (index/lookup
  DECISIONS: sameText alone does not catch a clean tab not yet reloaded).
- **gopls answered with an error** about the name: "Find implementations: <its reason>".
- **Every hit is checked and counted at its excerpt's bind, of every kind** (cmd-B too: two
  definitions on one line refused count 2).
- **A key does not cancel the gopls request;** its answer is dropped when it comes (cmd-B's R72,
  checked at the landing).
- **Keys:** standalone and JetBrains cmd-alt-B; VS Code cmd-F12 (R86, nav-fkeys).
  JetBrains' follow-elsewhere gave cmd-alt-B up and has no key there until the keys manager moves
  it.
- **A list of one** (the others refused at their excerpts' binds) says "1 implementation of X" (or
  reference), not "1 implementations".

## The right-click menu (nav-menu, 2026-11-24)

- **The dropdown holding commands** (`menu.go`): `dirList.menu`, its point, the window size it was
  opened at and the armed row; `dirRow.key` is a command's key, painted at the right. One popup:
  opening either replaces the other; `closeDrop` closes both. paintDrop paints both (R78 sizes);
  only the box differs (`menuBox`: at the point, flipped left/up, clamped to the window).
- **On code, everywhere; elsewhere nothing** (menu-everywhere, front ruling 2026-12-12, which cut
  "only on the file side's text"; round 2's ruling cut two buttons). With no other button down, a
  right click (or ctrl-click) opens the menu on code or does nothing, and its drag and release are
  swallowed (`secondary`, at the top of `Event`; `menuPressHeld`, which a primary press or a focus
  change ends); a taken event still reaches `notePointer` and the host's `changed`, nothing else. While a primary gesture is under way (a capture, a split drag, an armed menu row,
  a modal's pressed button) a secondary press is ignored whole; both buttons down and released in
  either order is not promised, because the port's release does not name the released button: the
  backend piece that names it (giosurface) is owed. The place is what cmd-click resolves
  (`textTargetAt`); a file tab keeps its own test. **Decided first:** Aim (R84), the rows, and
  "no rows, no menu" are settled before anything changes (box, input, focus, caret), on a file
  tab too (a stale line now leaves the find box and the comment box as they were). Then the
  pressed excerpt takes its list's caret (`FocusItem`) and rule 2 puts the caret. On a list,
  Comment on selection is offered where the comment key would comment: `commentWhy` (commentHere's
  own refusals) and `SeenAsIs` (codeMoved's) say none; Paste is left out of a read-only document or
  a `Locked` excerpt; a file tab's rows are as before. **One rule for a list's menu**
  (`menuLost`): it holds while its side has the keys and its excerpt is the list's focused one;
  `overSides` and `paintDrop` close it, and a row's release on a lost one closes it, running nothing.
- **Rule 2:** a press outside every selection puts the caret there (`SelectRange`, as a press with a
  box open does); inside one (ends included) nothing moves and the lookups ask at the caret's head.
  A box open is parked first, as a press in the text; R84's `Aim` refuses as for a press.
- **Rows:** lookups where `nameAt` finds a name at the caret, not past the line's end, with a lookup
  service (`def()`); references and implementations only in code (`inCode`, as `definition`
  refuses otherwise); implementations only in `.go` files (gopls alone). Comment and Copy with a
  non-empty main selection. Paste always (the clipboard is not known without asking the host).
  Rows are fixed at the press; an agent's edit meanwhile moves the caret with the text, and the
  command asks at the caret in the text as it is at the click (as its key would; a name gone is
  refused with the lookups' sentence).
- **Rename symbol and Open Old Version** (menu-rows-rename-old, 2026-12-12): each row asks its
  command's own refusals, moved out into one function the command calls too: `renameWhy(t, ed,
  off)` (openRename's place checks, fed the pressed file tab, its editor and the caret's head; a
  list's code passes none, the key's "focus a Go file") and `oldWhy(item)` (openOldOf's, fed the
  pressed excerpt's review item). openRename keeps its own two: a rename box already open, and an
  input box from a side that is no file; the menu's press closes any input box first, so the row
  then opens a fresh box for the pressed name. Rename sits after the lookups on a file tab (the
  palette's order); Open Old Version after them on the review's code only. Code the menu does not
  open on (a deleted file's removed rows, a copy shown for a symlink or a BOM change, a binary's
  row) has no row, though the command acts or refuses there by its key.
- **A row runs on the release of a press on it** (press elsewhere, release on it, or the reverse:
  nothing). Workspace commands by `Run` with `keys++`; Copy and Paste by sending the text view's own
  key as a stroke, so they go exactly where cmd-C and cmd-V go.
- **Closing: the one event that closes it does nothing else** (front ruling 2026-11-24, after two
  rounds of a hold that macOS cannot end: it sends no key-up for cmd chords or letters). Any key
  but a modifier alone (cmd-W only closes the menu), one text or marking event; focus
  lost, a size change, a file shown, the close prompt, quick open, find or a comment box opening
  close it too. Nothing is held after: the next event acts, and a held key's repeats act
  (**listed**, like R85b's held cmd-S). Every press, any button, anywhere (the text, another pane,
  the menu itself) but a primary press on a painted row closes it and is taken to its release (a
  release always comes; a press or a focus change ends it if not). A second right-click closes; the
  next one opens. A press before the first paint is outside the menu.
- **A composition under way at the press** is ended as a primary press ends it (`SelectRange`);
  its commit, replacing exactly the range the input method last marked (`imeMark`, as the
  platform said it), lands as it does after a press, and the menu stays open.
- **ctrl-click on macOS** is the secondary button in giosurface (`pressButton`, ctrl alone);
  elsewhere ctrl is the shortcut key and ctrl-click stays cmd-click.

### What closes an open menu

1. A key that is not a modifier alone (`menuEvent`); Esc is one.
2. The keyboard leaving: `FocusEvent{false}` (`menuEvent`).
3. Any press that is not a primary press on a row or inside the box: closes and is taken whole to
   its release (`menuPress`). A primary press inside the box off the rows is taken and closes nothing.
4. Typed or composed text, including an input method only marking text (`menuText`).
5. The close modal opening: it takes every event but a focus change (`modalEvent`, before
   `menuEvent`), `menuEvent`'s modal branch closes the menu at a focus change, `paintDrop` at paint.
6. At paint: the window's size changed since it opened, a prompt or the comment box opened, no
   visible file pane (`paintDrop`).
7. A list's menu only: its side lost the keys or its excerpt is no longer the focused one
   (`menuLost`); a wheel reaching a lost menu closes it and goes on. A file tab's menu is not lost
   when its side loses the keys (`menuLost`, ui/menu.go:122): it closes when the file tab under it
   changes (`overSides`, `setCur` in tabs.go, `showIn`). Known, older than the wheel piece: a walk
   landing can take the keys from under an open file-pane menu (next piece, t3/menu-press-is-a-press).
8. Commands that open something else: quick open, outline, symbol, new file; a press on the empty
   state (`emptyDismiss`); a definition landing (`jumpLands`).
9. Running a row (`menuRun`), or a row's release on a lost menu (`menuRelease`).

NOT a wheel (front 2026-12-13, withdrawing "the wheel" of the 2026-11-24 ruling): any
`port.ScrollEvent` on a menu not lost (line 7) is taken and does nothing, the menu stays with its rows and nothing scrolls; a
trackpad's two-finger click makes small scrolls. Gio drops zero-delta scrolls itself.

## The review pane of note 14 (step 4, b-14-4, 2026-11-22)

Lane strip (`lanes.go`), reasons with their marks (`view.ReasonMark`, never pills), removed rows
without numbers (their base line stays in `RowBlock.BaseLine` and the text frame's data, not the
gutter), reviewed items drawn grey, and folds by key (R69).

**Folds (R69a, R70a; R69's keys).** A fully reviewed item folds by itself at two events and no other
(`autoFold`); a fold is an event in `cv.fold`, never derived from state on a frame or a refresh.
- **The person's mark** that results in reviewed, by every route: `markItem` (key, click), `markMany`
  (the items that press marked, not ones marked before).
- **A load that folds**: the first shown and cmd-R's (`reviewPane.foldLoad`, the one new piece of
  state). It is spent by the load awaited: not one that is to be read again (`rv.again`: torn, or
  cmd-R came while it was being read; a coarse one is not shown at all), nor the failure of reading
  a torn or coarse one again (rev11f: a failed read does not reset `rv.torn`, so the five tries are
  over reads since the last good one). An automatic load (`reviewDirty`) is an agent update and
  folds nothing; a cmd-R whose one read failed folds at no later load.

So an item opened by hand stays open over scrolls, undos and agent updates until cmd-R, with no set
of items opened by hand. A fold lasts while its item is reviewed: unmarked, lapsed, or with a new
unreviewed row (`keepFolds`, at every new document), or changed under its mark
(`dropDriftedFolds`, every poll), it is dropped. The change taken back leaves it open; marking it
again is a mark and folds it. An item being edited (drifted) is not folded by cmd-R and keeps its
caret. Only `reviewedNow` items fold or count for the keys and their hints. The fold is not kept
across a restart: the load folds what is reviewed.

`CmdFoldItem` (cmd-alt-F) acts on the caret's item, or with the caret in no item on the aimed head
(below); it folds a reviewed item, opens a folded one, and refuses in any other.
`CmdFoldReviewed` (cmd-alt-shift-F) folds every reviewed item, or opens them all when all are
folded. A press on a folded head opens it. An open reviewed item's head is in the done grey
(`HeadRow.Reviewed`). A folded head ends with a spring and "N lines" (`HeadRow.Folded`, R70a); N is
R70's count of text lines, a row of words as one however it wraps (`compcheck.FoldedLines`, shared
by the builder and the check). The multibuffer's row says the same, "⋯ N lines · unfold" (R70b); it
is known by `mbuf.KeyFolded`, never by its words.

**The caret and the screen when an item folds by itself (R69a).**
- The caret inside goes to the head (`landHead`, the one setter of the aim `lastFold`): cmd-E there
  takes the mark back, cmd-alt-F opens it, cmd-S saves its file, Up
  goes to the text above and Down to the text below (`reviewArrow`, `List.EnterBeside`), next and
  previous go on from it (`targetItem`). None acts on the item below. A caret elsewhere stays.
- **The aim ends (rev11f; RISK row 9: no key marks or unmarks what the person did not aim at).**
  `dropAim` alone clears it: the caret into an item (`List.OnFocus`), the keys to another pane or a
  multibuffer (`syncFocus`), a press anywhere but on that head (`pressEndsAim`), a step to a comment
  (`cycleComment`), the item away from the document (`refreshCode`). It does not come back. While it
  lasts it is the keys' target only on screen (`aimHead`); out of sight, only the places arrows and
  steps start from. With no target cmd-E refuses with a line.
- **Input before the fold's frame** never reaches the next item: a press on a row that folded since
  it was painted does nothing and says so, `FocusItem` refuses such a row, a step stops at that
  head, and an arrow with the caret in no item waits for the frame (`unpainted`).
- **The caret's row wins over the pointer's:** with the aimed head on screen, every rebuild holds
  it where it was (`refreshCode`, `List.HoldItem`): its mark taken back, made again, a fold, a load.
- `List.HoldFold`: if some of the caret's item was in view, its head keeps its y, so what is above
  does not shift and the rows below move up; a head that was above the view (or cut by its top)
  comes to the top. For another item's fold the caret's row keeps its y if it was in view; if not,
  the reader's row does (pointer's, else the first whole one), or its head if that row folded. An
  item folded wholly out of view does not pull the pane to it, and is then no aim (rev11d2).
- **Limit, by test (`TestR69aFoldAboveAtTheTopStopsAtTheTop`):** when less is left above the held
  row than where it stood, the pane stops at its top and the row comes up. Holding it would need
  blank rows over the first, which is new scroll state; not built.
- **Doubt:** cmd-alt-F keeps the List's own hold unless the head is already on screen, so low in a
  long item it can leave the head just above the view (no aim until it is scrolled to). R69a leaves
  that key as before.
- **cmd-alt-shift-F with the caret in an item it folds (R69b)** lands the caret on that head and
  holds it as an auto fold does (`List.HoldFold`, `landHead`), never in the next item, where typing
  would edit (`TestR69bFoldReviewedLandsTheCaretOnItsHead`).

**Folds are view-only (RISK row 9).**
- Only a **reviewed** item folds (the builder folds only `State == Reviewed`). An item changed
  under its mark opens at once (`Snapshot.Item`).
- The fold is view-only. The folded rows stay in the snapshot: compcheck still proves the whole
  document is there. compcheck rejects a fold anywhere but under a reviewed item's head, and
  folded rows whose head does not end in the fold cell with `Folded` set, with N the folded rows'
  count (or a head that says so over open rows: the cell anywhere in it, or `Folded`).
- The List gives a folded item no height, no editor, no paint and no `vis` entry, so
  `PaintedItems` never reports it.
- Tests: `TestFoldsByMarkAndLoadOnly`, `ui/r69a_test.go`, `TestFoldItemKeyActsOnTheCaretItem`,
  three compcheck mutants in `TestCodeViewCheckerNoticesPlantedDefects`, `view/list_fold_test.go`,
  and the reviewer's `zz_rev144_*` and `zz_rev144b_*`.

**A failed proof (R75, #10).** `Snapshot.Unproved` is of the build shown: the document's proof or the
composite's failed. It is read from the current composite, with no state of its own, so it holds
from that build, before any frame, and ends with the next. Then the header says NOT PROVED COMPLETE
(also when only the composite failed: it said "proved complete"), `Summary.Proved` is false, the
lane strip's place has one amber sentence and no lane takes a press, the claim's first row, short or
long, reads `claim.ShortUnproved` (the long one said "proved complete for ..."), and each item's
head says "not proved" beside its mark. The banner at the top is not enough: the reader's row is
held over a rebuild, so it is often out of view.
- The pane as text (`kgz review text`) follows the document's proof, and its display's: the claim's
  first line is `ShortUnproved` there too, short and long, under WITHDRAWN as well (R61). A failed
  document's reason lines say "(not proved: ...)", in the text and on screen
  (`claim.UnprovedReason`). With only the composite failed the text keeps its claim: the document is
  proved, and it is where the banner sends the reader. the retired dtreview command's own head was not the pane's and
  is untouched (**Doubt:** it prints the claim above `careless`'s NOT PROVED).
- A press is judged by what was painted: on the sentence it goes to no lane, also once healed.
- The box stays the mark, and takes a press (R55). Note 14 §7.2's "every box cannot be marked" is
  older than R55 and is not built (`TestZZCalibUnprovedReviewReplacesLaneStrip` keeps its skip for
  that one assertion).
- **Doubt, for a ruling:** with the *document's* proof failed `reviewdoc.Session` refuses every mark
  (its P2, `ErrNotProved`: "not marked: ..."), against R55's "never refused".

**A merge during a build is no failed proof (R75).** `Document.merge` edits off the UI goroutine, so
compcheck could read the buffers on both sides of one agent edit and say NOT PROVED until the next
build. A failed check is made again, up to three times (`Source.Update`): one edit spoils one
reading, a defect every one. **Doubt:** four edits inside one build's checks would still say it.

**compcheck refuses a folded item shown as changed (R75, #11).** The app makes no such state
(`Snapshot.Item` opens it at the drift, before `dropDriftedFolds`' poll), so it is never a false NOT
PROVED (`TestR75DriftUnderAFoldIsRefusedAndNeverFalselyNotProved`). **Doubt:** a drift of context
lines alone is known to compcheck only by the head saying changed, as for an open item (I19 above).

**Lane strip.** `Space.LaneStrip` high, taken from the review pane (never drawn over the list, so no
row is under it), only while the code view shows lanes. Equal segments in the order of the page, with
name, "n of m", and a `view.LaneBar` (grey marked, amber lapsed). The current lane is the one above
the first row in view (its head, or above it; the first lane while above them all), drawn strong.
A lane's numbers are of this moment: an item changed under its mark counts lapsed, not reviewed
(`Snapshot.laneNow`). Lapsed means `State == Lapsed` in the lane head and in a placeholder alike
(`reviewdoc` counted items with any lapsed mark there, reviewed ones too). A press goes to that lane's
head. Under `Space.Phone` (640; deleted 2026-12-14): the current lane's name, and the others' number left (changed 2026-12-14,
"A narrow lane keeps its word" below: every lane keeps its name). It is navigation
only.

- Reviewer test edits, positional only: `zz_panerev3_wrap_test.go` `paneH` adds `Space.LaneStrip`
  (the pane it sizes now has the strip above the list); scenarios `zz-panerev-reload-keeps-place` and
  `zz-panerev-box-two-excerpts` had their row numbers moved down by two.
- The plain-text pane stays for this step (R69); it is retired in its own cut after step 5.
- Reviewer test edits for R69's call shape: `zz_rev144_compcheck_test.go` folds by
  `CmdFoldReviewed` (nothing folds on a mark now); the compcheck mutations drop the "N rows folded"
  words, or clear `Folded`, in place of the Show button; after rev-14-4b a third changes the words
  ("0 rows folded") with `Folded` kept.
- **Doubt:** the bar has no "proved, not yet acknowledged" dotted part: the lane head carries no such
  count.
- **Doubt:** "draw grey" is the head's words; the code rows of a reviewed item keep their colours
  (greying code would make it hard to read again).
- **Opening from the head (R69, b-unfold).** A press, click or tap alike (one `PointerPress`, no
  hover or move before it), on a folded item's own head outside its action cells opens the item
  (`openFoldedHead`, via `List.OnHeadPress`); a press on an open head does nothing (a press never
  folds), and it is aimed at the last painted frame like every press (`unpainted`). For the keyboard,
  the item keys (`itemStep`) stop at a folded head, where no excerpt can hold the caret: the caret
  goes to no item (`List.Unfocus`), the head goes to the top, and the head is the aim (`lastFold`),
  so the item key opens that item and the key line offers "open"; the next step goes on from that
  head. Before, the steps skipped folded items, so one folded item among open reviewed ones could
  not be reached by keys. Opening only lets its rows be painted: an open before a frame
  paints nothing (`TestPressOnAFoldedHeadOpensIt`,
  `TestItemKeysStopAtAFoldedHeadAndTheItemKeyOpensIt`, both failing before the change). No new key;
  the key line is unchanged (R66).
- **One rule for the item key (rev11d).** The key acts on the caret's item; with the caret in no
  item, on the aimed head (`aimed`: `lastFold`, the item the key folded last or the folded head a
  step stopped at). Folded: it opens; reviewed and open: it folds; else it refuses. A fold by it takes
  the caret out of the item (`List.Unfocus`) instead of letting `keepFocusShown` push it into the
  next item, and leaves the aim on the folded head, so the key pressed twice gives back what it did
  and never folds a second item (`TestZZRev11dFoldItemKeyTwiceFoldsTheNextItem`). The key line says
  "open" or "fold" for the same item. A step from no caret goes on from the aimed head.
- **Doubt:** a fold or a step to a folded head drops the caret; typing goes nowhere until a step
  or a press puts it back.
- **Header counts are of this moment (rev11d).** The coverage line's counts, the mark messages
  and `Summary` read `progressNow`: an item changed under its mark (unsaved edit) is not reviewed
  but open and lapsed, as its lane counts it (`Snapshot.laneNow`), until the review loads again.
  The verdict ("proved complete") stays of the tree as loaded (R61): it speaks of the change set's
  completeness, not of marks.
- **compcheck counts the same moment (rev11d2).** A lane head is proved against the document's
  "reviewed of items" less the reviewed items of that lane whose head, in the same snapshot, shows
  its mark control as "changed" (`showsChanged`), the moment `laneNow` and `progressNow` count.
  Before, a composite built again while an item was changed under its mark (a fold or an open
  rebuilds it) showed "0 of 1" where compcheck wanted "1 of 1", and a whole view said NOT PROVED
  (`TestZZRev11d2FoldWhileAnItemIsChangedSaysNotProved`,
  `TestZZRev11d2EditingAFoldedItemSaysNotProved`). Not a looser check: a lane count lower than the
  document with no head showing "changed", or the document's count over a head that shows
  "changed", still fails (`TestLaneCountsAreCheckedAtTheMomentTheHeadsShow`). Whether a head may
  show "changed" is `checkItem`'s question, as before.
- **The aim is on screen (rev11d2).** `aimed` holds only while the aimed head is among the rows the
  last frame painted (`List.Visible`); scrolled out of sight, the item key with the caret in no
  item refuses ("the caret is not in an item") instead of folding an item the person cannot see
  (`TestZZRev11d2ItemKeyFoldsAnItemOffScreen`). Since R69a
  cmd-E acts on the aimed head too, so the key line offers "mark" there again and
  `TestZZRev11d2MarkKeyOfferedAtAFoldedHeadDoesNothing` runs instead of skipping.
- **Doubt:** with the caret in no item and no aim (entering the code view) the key line still leads
  with cmd-E "mark" (the demo's `code-view` step wants it first), which answers "the caret is not in
  an item". Older than this; left for a ruling (put the caret in the first item on entry, or not
  offer the key until it is in one).
- **Copies (rev11d).** An item shown only as a read-only copy of the review's text (no `Window`,
  no `Path`) is a stop for the item keys (caret at the copy's start), and cmd-alt-G from it opens
  the item's file (`NewPath`) and says the code was a copy; the caret is not mapped (a copy has no
  place in the file).
- **The fold's words (R70, R70a).** Text lines, not rows as laid out: a wrapped note is its one
  line and the words do not change on resize
  (`TestZZRev11dFoldedRowsCountsAWrappedNoteAsOneRow`). The words are "N lines". compcheck knows
  the fold's cell exactly (`hasFoldCell`: a spring, then a dim cell of digits and " lines"), since a
  reason may end in "lines": a folded head must end with it and say the right N, an open head may
  hold it nowhere (`TestR70aFoldCellIsMatchedExactly`).
- **Tests changed for R69a/R70a.** Tests that fold by key themselves first open by key what the
  mark or load folded (`unfoldByKey`, which fails if nothing had folded); no assertion was dropped.
- **Doubt:** "+N more" for long reasons was not built: it would hide words of a reason. Reasons
  still wrap with the head.

## The plain-text review pane retired (b-textpane)

The List (code view) is the only painted review view. `[x] == why:` text stays as data:
`ReviewText`, the CLI and the `review` probe. The text pane's editor, painting, focus, letter keys
(n/p/m/b, enter to jump), its switch (`SetCodeView`, "Show as text"/"Plain text") and the testrig
`codeview` command are deleted; the `codeview` probe stays (always true while a review is shown).

- cmd-R (CmdReviewReload) now also retries a failed read of the review's excerpts (R59a's "explicit
  reload"); the notice says "<key> to retry". It used to be the switch off and on.
- Esc in the review pane goes back to the file (it did in the text pane); the hint reads esc where
  the host keeps cmd-1.
- The demo (ui.DemoScript, loop-demo scenario) marks with ShowReviewItem/code-goto + cmd-E and the
  mark control; its jump steps went (the List has no jump to the file), the second file is opened
  with `control open`.
- zz tests, ported (same property, new call shape): `zz_review1_keys` (cmd-E, esc), `zz_review1_
  reviewrace` (show next unreviewed, cmd-E), `zz_panerev3_actions` (two items as code; window 600 so
  both mark controls are painted; claim via More), `zz_rev6_fl2box` (reopen became cmd-R), `zz_review1c_claim`
  (claim via More). Positional: `zz_panerev3_wrap`, `zz_rev144_lanes`, testrig `zz_revfl2_marks_bulk`,
  `zz_revtabs_pane` ("codeview on" became "frame"), eight `zz-*` scenarios (the "codeview on/off"
  line dropped). Deleted: `TestZZPanerev2TextPaneMarksWhatNoFramePainted` (m on the pane's buffer;
  the List's key path is `TestZZPanerev2KeyMarksWhatNoFramePainted`).
- Other deletions: `TestLoadReviewJumpLandsAfterTheRead` (text-pane jump), the text sections of
  `pane-tabs`, `pane-mark-scrolled-through`, `theme-switch`. `comment-box-text` row 5 is now an exact
  match (nothing is painted right of the box on that row).
- No full-text view in the pane: the whole review as text is `dt review text` (below), and the NOT
  PROVED banner names it.
- **Doubt:** "No changes" is now the composite's header.
- `mb-rebind-gone`: the review's code view now always holds the files it shows, so e.go (changed on
  disk) is held by the review too: the scenario waits for the review, expects "held 2" then "held 1"
  after the multibuffer lets go (was "closed 0", which raced under -race).
- In `mb-rebind-gone` e.go is rebound while the review still holds it open; the closed path is
  `mb-rebind-gone-closed` (the line is added after the base and taken away again, so the review lets
  the file go and it is closed before it is bound again: Gone, text-deleted).
- **Doubt:** in `mb-rebind-gone` itself e.go is no longer closed before the rebind. The review building and holding excerpts while a
  multibuffer covers its pane is as it was with the code view on; whether it should wait until shown
  is not decided here.
- **Doubt:** the review title is whole now ("Review of the change"); nothing else asks for its room.

### rev-textpane findings (on 3835741)

- Every row of words in the List wraps (R36, R55(4)): `builder.head` always sets `Wrap`, as do the
  NOT PROVED banner and the ghost card head. Lapsed-mark rows, workspace facts, notices and the base
  claim take the rows they need; only code rows (text windows) stay one row per line, with their own
  cut marks. compcheck refuses a header item without `Wrap`, so a cut row of words is a NOT PROVED
  document, not a silent one. Proof: `zz-revtp-lapsed-row-cut`; the theme-switch golden's workspace
  lines wrap again.
- `kgz review text` prints the review whole as text (`ShowRequest.AsText`, answer in
  `ViewInfo.Text`, through `display.Safe`); nothing is shown and focus does not move. (Since
  2026-11-26 in pages that fit a frame, made off the frame: "The review text off the frame".) The NOT PROVED
  banner ends "The whole review as text: kgz review text".
- The text pane's enter, n and p are commands of the code view: cmd-alt-G (the place at the caret in
  the file pane, the same offset since an excerpt is the file's buffer), cmd-alt-J / cmd-alt-shift-J
  (the next / previous item's first excerpt, its head at the top). The R66 key line names them after
  the fold keys. Scenario `pane-item-keys`. The keys are new (`oldDT` lists them as added).
- Dead `rv.snap` and the comments that spoke of the pane showing plain text are gone.
- Tests: the ui test surface is 1100x1400 (was 800 tall), since wrapped notes push items below the
  old fold. Row-pinned scenarios moved rows or got taller windows, positional only, each with a
  "Changed (rev-textpane ...)" line: `pane-expand`, `pane-base-comment`, `pane-box-one-excerpt`,
  `pane-tabs`, `comment-box-review`, `draft-no-hidden-mode-review`, `zz-panerev-box-below-excerpt`,
  `zz-panerev-box-two-excerpts`, `zz-panerev-reload-keeps-place`; testrig `zz_revtabs_pane` (50 rows,
  scan 50) and `zz_revfl2_marks_bulk` (40 rows, so the lane's first item is painted).
- **Doubt:** wrapped notes cost rows: in a default-height window the first item's excerpt now starts
  10 or more rows lower (the workspace facts alone take ~10 rows at 70 columns). A fold for the
  workspace block, or a shorter wording, would give the rows back.
- **Doubt:** with the revtabs window at 30 rows only the control test failed; the two BIG revtabs
  tests likely passed because the line was below the fold (never painted, so never marked), not
  because of the guard. At 50 rows they look at a painted line again. Nothing
  flags a check that holds only because nothing was on screen.
- **Doubt:** a wrapped header row sometimes shows a blank text row in the middle in the frame dumps
  (row height not a whole number of grid rows); taken to be the text surface's projection, not looked
  into.

## Crumbs in the file header (R71, b-crumbs, 2026-11-22)

- `crumbs.go`. The state is `crumbBack` (0 is the default; else the leftmost crumb, counted back from
  the file) and `dropdown` (the directory, the rows read for it, the list's scroll; closed, it has
  no directory and stays until the next click's first press). `crumbRoot` is
  worked out once in `New` from the workspace's root, so no frame asks the disk; a repository nested
  in the workspace does not move it.
- The dropdown hangs under the whole path, at least as wide as it, not under the crumb pressed: it
  stays put while one directory's list follows another, with no anchor to keep.
- While it is open a press is the list's: on another directory's crumb it drops that one's list
  (front's ruling, rev11g); on the same crumb or elsewhere it closes and does nothing more. The
  later presses of that click reach nothing, also once the list is closed (rev11g BIG: the second
  press deleted a comment under the list). Esc closes it before anything else esc does.
- The list is as wide as its widest name among the first `shapeMax` and the one with the most bytes:
  a huge directory is not shaped at a frame.
- The unsaved mark is not among the ten runes the crumbs leave the name.
- A file opens through `openThen`, with a step of the back history (`backHere`, the definition's).
  Outside the workspace the strip says "NAME is not inside the workspace": `rel`'s error without its
  two absolute paths, which left the header no room to show it.
- **Doubt:** a list is read with `os.ReadDir`, not through `Config.Store` (which cannot list): with
  files on another machine the crumbs list this one's disk.
- **Doubt:** only the nearest crumb has room of its own, and only over "saved", "N files open" and
  Ln, Col (R71a, view/DECISIONS). A passing message, or the agent's state beside a long directory's
  name or in a split under about 800 px, still leaves no crumb to click.
- **Doubt:** back restores the selection, not the scroll (rev11g, left: `backHere` is every jump's).

### A failed save is said at close (R73.1, 2026-11-22)

`Loop.Close` returns, in its error, every open file whose asked save was not done
(`view.Document.SaveFailure`); dt already writes that error as "closing: ...". Nothing is
saved that was not asked for. An embedded editor does not use `Loop` and is unchanged.
A file that only excerpts held is not released while a save of it is owed
(`view.Document.SaveOwed`): it keeps its tab, as one with unsaved changes does, so the close
waits for that save and can say it (rev-save 0ce3878).

## One size, and the keys that change it (R78, 2026-11-22)

- `Workspace.codeSize` is the one size: what the next frame paints at. cmd-=, cmd-- and cmd-0
  (`view.ZoomKey`) set it in a window of its own only (`Config.Keys` nil); they are not commands
  of the table, so no preset, host or capture gets them. Not persisted.
- The keys change nothing painted until the frame: events before it are aimed at the screen as
  it is (R36). What frames showed is forgotten at the key (`sizeChanged`): the main editors'
  paint record (R60c).
- `SetTheme` with no code size, or with the one painted, keeps the person's size; with another
  it sets it. A zoom keeps colours and faces and lets the interface follow the code again.
- One pane at a time only where two of the divider's least do not fit (a first threshold of
  320 px at 13 was withdrawn: two panes wherever they fitted before). The divider leaves a pane 6 x `Space.Side` (120 at 13; was 60): the gutter and
  four characters, under which glyphs were cut. A pane narrower than that (a host's side column,
  a window under about 230 px at 32) still cuts code.
- **Doubt:** at 32 in an 800 px split (325 px at 13) the header has no room for a crumb beside
  the name's 10 characters (R71: the crumbs give way first). One pane of 800 has.

### The plain line, plain reasons, and whose words are whose (R77 as amended, 2026-11-23; replaces the one-line claim above the items)

- One line stands above the items: what is compared (`claim.Since`), or "No changes yet." with
  nothing to review, nothing wrong, nothing unsaved here and no load or look under way. "since
  this window opened" only if this run took the snapshot (`Config.SnapshotNew`: the state
  directory named none at `OpenLoop`); else its manifest's time, else no time.
- An item's head says each suspicion (amber) and at most one other reason in plain words
  (`reviewdoc.Reason.Plain`, one table beside the rules; `Item.MainReason`). The head is the same
  with More, so a row's identity does not depend on More. The "why:" lines
  and a fact line that only repeats the item's path ("hunk path=P", `Item.BehindMore`) are behind
  More.
- More (`reviewPane.long`, the button alone; there is no key) adds those lines, the claim short
  and long, the workspace, notice and excluded rows (unchanged entries), a banner's reasons and
  a lapsed row's full heading. `compcheck.ShownLines` is the one list of the rows it may hold:
  the builder draws from it, the checker holds the built rows to the document by it (as with
  `FoldedLines`), and only under a working More over the one line. A failure's row is never quiet.
- A failed proof, a failed reload and a changed tree each have an amber sentence in the lane
  strip's place, wherever the list is scrolled (`stripSays`); there are no lanes meanwhile.
  More then heads the claim WITHDRAWN.
- `ReviewText` is as it was (the claim, and every workspace and why line).
- A file the change set calls worktree-only reads "listed only": true of permission bits, a
  nested repository and what was not examined.
- In a comment box (shared by the file pane, the review and the multibuffer) an author's name
  and every row of their words are You or Agent, an agent's with the square and an Agent bar;
  the state, "answered", "added" and the note of a cut are the editor's. The colour comes from
  `comments.Author` alone: no speaker is found by scanning text.
- **Doubt:** status messages that quote an agent (a question's title, a session's title) are in
  the editor's colour and name the speaker in words only. `kgz comment` records its author as
  the person (asked of the front).
- While the last reload failed the header has "not reloaded" in the verdict's place, as a changed
  tree has (R61).
- **Doubt:** fact rows that say more than the path (a mode, from=, content=, detail=, blob ids,
  "eol path=", "bom path="), "cannot be marked" with a SHA-256, and a repeat
  group's places stay in full by default: R16 and the bulk button need them.
- **Doubt:** the gutter mark of an agent's comment has its state's shape, not the square.

## The review header never shows a part as all (R78 follow-up, 2026-11-23)

- Every short form of the coverage line ends "+N", the parts it folds (`coverageForms`): "2
  reviewed" at 18 in 1280 px read as all of it, with "3 open · 1 lapsed" gone.
- What gives way, in order: the quiet verdict, zero counts, cannot be marked, reviewed,
  open and lapsed, folded not checked. A warning (NOT PROVED, changed since loaded, read while
  files were changing) outlasts every count, and the name gives way to it.
- The name is cut while that keeps every count (the verdict alone folded); past that a shorter
  form leaves it whole, as the short pair did.
- With no room for "+N" beside the cut name, the "?" cap and the name go: never silence.

## Room at large text: what holds, and one leftover (rev12d, 2026-11-23)

- cmd-alt-Y and N answer only a question the latest frame painted into its title, in the file
  header, the key line or the tray (`sawQuestion`; R36's aim). "agent asks" alone arms nothing;
  nor does a host reading `AgentQuestion`. Unpainted, the keys say "not on the strip yet".
- The lane strip gives way where it would leave the review less than its tallest row
  (`Space.Banner`): a row that can't show whole can't be read.
  The sentence of a failed proof keeps its place.
- A change of size inside a wrapped line keeps the byte at the top, and a draft being typed that
  was in view stays in view.
- **Leftover, accepted (manager, 2026-11-23): at 22-32 px in narrow panes a warning can give
  way** to the room: UNCERTAIN at 320 px from 25, "could not be built" at 800 from 28, -bare's
  status warning at 640 at 32. A verdict folded to "+N" in the header is still said by R77's
  sentence in the lane strip's place (NOT PROVED, not reloaded, changed since loaded; cut to
  "NOT PROVED C…" at 320), while the review pane shows. Not covered: "read while files were
  changing" (the strip has no sentence for it), a hidden review pane, and three sentences in a
  pane 300 high at 32, whose rows of 23 px cut the glyphs.
- The key line offers "allow once" and "deny" only while the keys would answer (`ag.shown`).

### cmd-K never comments where the caret was left after a press off code (R80.1, 2026-11-23)

After a press in the review pane (the code view or a multibuffer in its place) on what is not
code, cmd-K, cmd-shift-K and cmd-alt-K refuse: "cmd-K comments on code: press a code line first",
painted in the key line at any width. The key line does not offer them. The editor's own rows
take no comments: the owner withdrew R80.

- The state is one fact per list, `view.List.OffText`. The list sets it for a press it sees, the
  workspace for the pane's title, lane strip, note and inside edge. A multibuffer that closes
  hands it, and a refusal, to the list it uncovers, whose caret was not put since.
- Not code: a head, notice, banner, control, note row, empty space, the inside edge, a removed
  row and the box of a comment on one. A press on a +, a gutter mark or a box of a code line is
  code: it never sets the state and moves no caret (nor ends it: the caret is where it was left).
- It ends when the caret is put: a press in code, a caret key (also at an edge it cannot pass),
  an edit that did something, typed text, a jump (`FocusItem`, `EnterItem`, `Carry`). Not at esc
  that only drops the selection, copy, save, scroll, reload, an agent's edit, a fold or focus.
- The item keys find their item in `targetItem`, which does without the caret while the state is
  set: cmd-E and cmd-alt-F get R69a's aim or say "the caret is not in an item".
- After a refused comment key the words meant for the box are never typed into the code (R84):
  until the next press or caret placement `Editor.commit` refuses, as for a locked excerpt, and
  says so. A press alone changes nothing about typing (zz-revmbms-hidden-caret).
  Rejected: `List.Unfocus` at the refusal. It drops the selection (R80: it stays), and cmd-C,
  undo and cmd-S are dead until a press (cmd-S silently, in a multibuffer).
- Removed rows: cmd-K after their box closed refuses; it never takes the caret's line.
- **Doubt:** item-to-file, typing and the other edits still act where the caret was left after a
  press alone; the tray's delete removes the comment selected there. Listed by the manager.
- **Doubt:** with a caret elsewhere, cmd-K after a press on a mark, + or box comments at the
  caret, not on the pressed line, as before E1.

### A comment on code goes out right or is refused (job G, R84, 2026-11-23)

A comment's place is checked at two moments, plus once more as its batch goes out.

- **The gesture**, against what was painted: see "The comment key's check" below (round 7
  replaced the first rule here, which refused a press after any edit or scroll), and a + whose
  line went while it was held. Each says why and what to do.
- **The seal.** cmd-enter saves as before, then each draft's file is read off the UI goroutine and
  compared with the editor's text. Equal: vouched for. Anything else stays a draft, said
  ("not sent, changed on disk: send again"). The check never saves, merges, loads or retries: the
  save is the send's and the merge the poll's (RISK row 2). `sealing` begins at that read and ends
  at its seal, or the window's close. So a comment is sealed a frame or more after cmd-enter.
- **Going out** (`bookSink.AtSend`, its own commit, so it can be dropped alone): the file is read
  again. Through the comment's last line it must be the editor's text (a file not open: the text
  its place was saved in); else the comment still goes, as written, "changed since".
  A Changed item's "now reads" text must also be the book's text of its range at that same
  revision (nb-susp-fix S3): an agent edit between the outbox's read and the send never sends a
  "now reads" older than the file (since 2026-11-28 the hook checks one reading of the Book, below).

Never typed into the code:

- A refused gesture in the review pane sets E1's `List.Refused`; in the file pane, and when a box
  is closed by someone else (a host's Open, Run or show, a view that went), the keys go to
  `paneNone` until a press or a pane's key. No state is added: both exist.
- The second click of the click that opened a box does nothing (`jumped`). A drag over removed
  rows is refused; shift-press extends the box over its run.
- A definition that lands while a box is open is not shown.
- A refusal is painted in the key line at any width (`refusal`): "<head>, <why>: <what to do>",
  and only "<why>: <what to do>" where the head has no room.

Refused, by ruling: copies in the review (deleted files, CRLF, trailing tabs, no final newline,
look-alikes, files past the cap) and a press before the repaint.

The review's paths are from its tree's top and the workspace's from Root: `Workspace.reviewed` is
the one translation (the code view's `Buffers.Name`).

- **Doubt:** which of two identical adjacent lines an edit deleted cannot be told; the marker
  follows the merge.
- **Doubt:** a selection of several carets comments on the main one; the box names its lines.
- **Doubt:** after a refusal in the file pane cmd-C copies nothing until a press.
- **Doubt:** a host's palette that runs "go to the file" over an open box leaves typing off until
  a press: it cannot be told from a host doing it by itself.
- **Doubt:** cmd-K in a host that neither keeps nor captures it starts the text's own sequence;
  words typed after it are typing.
- **Doubt:** `kgz comment` anchors at the buffer's head, not at what its caller saw.
- **Doubt:** a store read that ignores its context leaves a send at "reading the files".
- **Listed, not fixed (manager, 2026-11-23):** Close says what the Editor's own Book never sent
  even when it gives up waiting (`ErrUnsent`), but if the saves themselves hang, Close never
  reaches the comment box: words typed there and not entered go unsaid.

## The review header never shows a part as all (R78 follow-up, 2026-11-23)

- Every short form of the coverage line ends "+N", the parts it folds (`coverageForms`): "2
  reviewed" at 18 in 1280 px read as all of it, with "3 open · 1 lapsed" gone.
- What gives way, in order: the quiet verdict, zero counts, cannot be marked, reviewed,
  open and lapsed, folded not checked. A warning (NOT PROVED, changed since loaded, read while
  files were changing) outlasts every count, and the name gives way to it.
- The name is cut while that keeps every count (the verdict alone folded); past that a shorter
  form leaves it whole, as the short pair did.
- With no room for "+N" beside the cut name, the "?" cap and the name go: never silence.

## Room at large text: what holds, and one leftover (rev12d, 2026-11-23)

- cmd-alt-Y and N answer only a question the latest frame painted into its title, in the file
  header, the key line or the tray (`sawQuestion`; R36's aim). "agent asks" alone arms nothing;
  nor does a host reading `AgentQuestion`. Unpainted, the keys say "not on the strip yet".
- The lane strip gives way where it would leave the review less than its tallest row
  (`Space.Banner`): a row that can't show whole can't be read.
  The sentence of a failed proof keeps its place.
- A change of size inside a wrapped line keeps the byte at the top, and a draft being typed that
  was in view stays in view.
- **Leftover, accepted (manager, 2026-11-23): at 22-32 px in narrow panes a warning can give
  way** to the room: UNCERTAIN at 320 px from 25, "could not be built" at 800 from 28, -bare's
  status warning at 640 at 32. A verdict folded to "+N" in the header is still said by R77's
  sentence in the lane strip's place (NOT PROVED, not reloaded, changed since loaded; cut to
  "NOT PROVED C…" at 320), while the review pane shows. Not covered: "read while files were
  changing" (the strip has no sentence for it), a hidden review pane, and three sentences in a
  pane 300 high at 32, whose rows of 23 px cut the glyphs.
- The key line offers "allow once" and "deny" only while the keys would answer (`ag.shown`).

### Off code in the review's code view, no edit at the caret (R84's added clause, front, 2026-11-23)

- While the last press in the code view was not on code, typing, IME commit, paste, delete and cut
  say "not typed into the code: press a code line first", and item-to-file and comment-delete say
  "nothing done: press a code line first". A press on code or a caret key ends it.
- The state is `List.Refused` beside `OffText`, widened: the code view sets it at such a press.
- Limited to the code view: in a multibuffer typing goes on after a head's grow control
  (zz-revmbms-hidden-caret).
- **Doubt:** a press on the mark of a comment on removed lines selects it but is off code: the
  delete key refuses there (the tray's × and cmd-1 then the key delete it).

### The comment key's check: the lines as painted (G round 7, R84, front, 2026-11-23)

1. cmd-K, cmd-shift-K, cmd-alt-K and + act only when the line(s) under the caret or selection
   were in the latest painted frame, and their text is byte-identical to what that frame painted
   for those lines. The comment then anchors to that buffer range and carries that text.
2. Otherwise they refuse with one sentence: "press again".
3. Edits elsewhere, scrolling they cause, and other views changing never refuse.
4. No press sequence may loop (R60a): an agent editing other lines every frame for two seconds
   while the person presses cmd-K once must open the box on that first press.
5. The pointer press's aim follows the same principle: a press is resolved against the rows the
   latest frame painted, and is refused only if its own line was not painted or changed since.
6. (front, 2026-11-23) The person's own edits since the frame count as seen; only someone else's
   edit on the target lines refuses.
7. (round 8) A click below the text, or on a bottom row the pane cuts, under a stream: resolve it
   to the nearest painted row, or do nothing; never "press again" in a loop. A cut row that was
   visible counts as painted for clicks.
8. (round 8) Stale aim after the host closes the multibuffer, or for a multibuffer under another:
   every list's aim is dropped or refreshed each frame, not only the list on screen. One rule, no
   per-list exceptions.
9. (round 8) Tall selection: a selection the person made himself counts as seen, like his own
   edits. It refuses only if someone else changed text inside it since he made it.
   **As built:** a selection (the key with a non-empty selection) skips the "painted" condition;
   someone else's edits inside it are checked since the latest frame, not since the selection was
   made (no record of when it was made). A host's selection (`showAt` with lines,
   `Editor.HostSelected`) is not the person's: it needs its lines painted, and counts once a frame
   painted it (independent review, 2026-11-23).
10. (independent review) The hold after a refused key (`holdKeys`: no pane has the keys, or the code
   view's `List.Refused` set by that refusal, `Workspace.hold`, until the person's next press)
   survives every focus move that is not the person's: a host's Open (`showAt`) and an agent's
   show-review keep it (`Workspace.held`). A press off code (E1) alone does not hold against them.
11. (independent review) Attach re-places a quote found elsewhere only with a side of its context that
   is whole (200 bytes) or that still runs to the file's edge (`beside`); a few bytes such as
   "\n}\n" are no evidence: else it is orphaned and said.

The check for keys and + is `view.Editor.SeenAsIs(from, to)`, called by `codeMoved`
(ui/comments.go), the one check of every comment gesture: whether the range is a selection is read
there from the editor's selection, never passed by the gesture; since R93 a selection counts only
if the latest frame showed all of it, whoever made it; for a press, `view.Editor.Aim(p)`, called by the press gate (ui/frame.go).
Both read the aim record: the latest frame's lines (`PaintedLine`, each with its painted `Y`), its
snapshot, scroll and row height. It is set where the paint record is, dropped at each frame start
(`forgetPainted(true)`) and kept through a size change, which drops the paint record for undo
(R78) while the screen still shows that frame (R36). `SeenAsIs` walks the entries since that
frame back: someone else's entry must leave the lines' bytes as they were; the person's are taken
as seen. Each line must have had a whole row painted. An end at a line's start, after the start,
is not that line. `Aim`: nothing moved, the press stands; else the row painted under it is found,
its line mapped to now and checked as above, and the press goes to that row where it is now;
refused ("press again") if that line changed, went or left the view. In a List (multibuffer,
code view) the press reaches the excerpt's editor through the item positions as painted
(`List.TextAt`, the frame's `vis`), then the same. A press off the rows (below the text, a
row the edge cuts) goes to the nearest painted line's row, as far from it as on the screen.
`forgetPainted(true)` drops the aim of every tab and every list (the code view's under a
multibuffer too) at each frame start.

## Tabs (R82, fl12-tabs, 2026-11-23)

- `tabs.go`. A tab is `tab.open`; `tab.order` is its place, given once by `openTab` (the one
  setter) and never changed, so nothing reorders the strip. Reopened after a close, a file goes
  last. The strip shows from two tabs (`doLayout`, one `Space.ItemHead` row above the header,
  matching review file/item headings); with
  one there is no row. Each tab keeps its editor, so caret, selection and scroll stay per tab.
- Close (`CloseFile`, the strip's ×, standalone cmd-W) refuses a tab with unsaved text, a save
  in flight or a failed save, held by a multibuffer or not (it used to let a held one go, hiding
  the text). R85 changed the unheld case: see "Closing with unsaved edits". The shown tab's right neighbour shows, else its left; the last is never closed.
- (Retired by tabs-a: R85b per document asks when a close leaves unsaved text in no view.)
  `poll` gave a file with unsaved text that is no tab its tab.
- `sweep` runs `pollTab` before a document is let go: a save that ended since the last poll still
  reloads the review and checkpoints the comments.
- Back (`backHere`) skips a closed tab, a held one too: back never reopens a tab.
- A press on the strip: only a click's first press acts, and it sets `jumped`, so a double-click
  on a × closes one tab and its second press reaches nothing where the strip was.
- A press on a tab whose file was opened in the background shows it as cmd-alt-O would (lines).
- "N files open" is gone (the strip says it). The presets bind cmd-W too; a host that keeps it
  wins (HostKeymap drops reserved keys).
- **Doubt:** closing a tab whose document no multibuffer holds drops its undo history (as before).
- **Doubt:** closing the shown tab shows another file, which supersedes a pending open, as any
  file shown does.
- **Doubt:** in a split the strip makes the file header one strip lower than the review's.

## Find in file, and the input slot (finding-things job 1, find-1, 2026-11-23)

- **The slot** (`find.go`, `Workspace.inp`): at most one one-line input `{kind, pane, tab|mb, doc,
  ed, find}`. It is a row at the top of its pane, under the header (doLayout takes it off the
  pane's rect), so it never covers the file name or the counts (R71/R71a); at narrow widths the
  field gives way first, down to 2 sides (40 px at 13), then "wrapped to top ·" drops, then the
  count is cut (rev-find-1: at 320 px the count had been cut to nothing). It scales with
  the one size (applyTheme sets its editor). It has the keys while open (`target() == paneInput`);
  its editor joins no undo session and binds no enter, tab or `file.*` key, so nothing typed there
  reaches a file or its history. It closes at esc (keep: the caret selects find's current match,
  keys back to the pane), at any press outside it, when its pane stops showing what it was opened
  over (`hostInput`, run like `hostComposer`: tab switched or closed, multibuffer closed or
  replaced), when the comment box opens (`openComposer` closes it; only one of the two), and
  before any workspace command but find's own, save, allow and deny (those run as after esc:
  cmd-K comments on the selected match, R84: `SelectRange` is a person-like selection).
- **cmd-F with the comment box open** parks the box (its words kept as a draft, as any other
  command does) and opens find.
- **Jobs 2 and 3 plug in** as new `inputKind`s: `openInput(kind, pane, text)` gives the box;
  `inputKey` gets a `kind` switch for enter (quick open: open the selected row as a tab; search:
  run and open the multibuffer) and up/down (quick open's row); `paintInput` paints a result list
  under the row for quick open (its own rect in `layout`). No second input mechanism, no new focus
  pane. Opening one kind closes the other (`openInput` closes first).
- **Matching**: literal; case-insensitive (Unicode simple folding, rune for rune, so "ß" ≠ "ss",
  ẞ = ß, the Kelvin sign = k) unless the query has an upper-case letter; left to right, never
  overlapping ("aa" in "aaaa" is 2). Empty query: no tints, no count. Multibuffer: each shown
  excerpt (not folded, not hidden) in order; the same file in two excerpts counts in each.
- **Revisions**: matches are recomputed when the query, a text's revision, or the excerpts change
  (`findSync` at every frame and after every key; the decor asks again if the snapshot painted is
  newer). The current match is carried through the edit (`stamp`): it stays the same match, or
  becomes the first after where it was. "wrapped" stays until the next move or query edit (an edit
  that leaves the query as it was does not clear it).
- **Tints** (`Tints.Find`, `Tints.FindCurrent`, from Tertiary) are painted after the comment
  ranges (`withFind`); where a match lies on a range they tint, that part is the find tint at 60 %
  over the comment's tint, so the comment still shows and a commented match looks unlike a plain
  one (rev-find-1). The selection is painted over all.
- **Keys before a box's first frame**: a `view.Editor` takes no key until it is painted, so a
  backspace over find's seed or an arrow typed at once was dropped. `prime` lays a new box's
  editor out once on a canvas that paints nothing (when the window has been painted); the comment
  box had the same bug and is primed the same way.
- **cmd-G closed** (cut after review of size, 2026-11-23): reopens the box on the last query
  (never on the selection) and steps. From a selection that is the current match: the next
  (previous) one. From a caret or another selection: the first match at or after it, with
  "wrapped to top" if that is above it. The presets keep cmd-shift-G for the review pane, so their
  previous is shift-F3 (both IDEs use it), and shift-enter in the box. In the box, command keys
  are matched before the box's own F2-F4 swallow, so shift-F3 is never lost.
- **The tints' own re-sync is kept**: `findSpans` asks for the matches again when the snapshot it
  paints is newer than theirs. The frame-start `findSync` covers every edit made before the
  frame; whether an edit can land between it and the editor's paint was not proved impossible,
  so the cheap check stays.
- **Slot API for jobs 2 and 3** (unchanged by the cuts): `openInput(h, kind, pane, text) *input`;
  `closeInput(h, keep)`; `hostInput`; `inputKey(h, s, id)` (enter, esc, then commands, then the
  box's text: a kind switch goes on the enter and esc cases, plus up/down for quick open);
  `paintInput` paints the row (a kind's list goes in a rect of its own under it in `layout`);
  `findSay` says nothing for another kind.
- **Review pane**: refuses with "find works in files and multibuffers: open the file to search
  it" in the key line: a colon, not the brief's semicolon, so that it is a refusal whose to-do
  comes first where the two key-line rows cannot hold it all (at 320 px). Letting refusals take
  three rows was tried and dropped: the pane's height then follows the message's length
  (TestSeveralDefinitionsShownAndBackLosesNothing caught it).
- **Cost**: every match is kept (capacity reused); the count says "10,000+" past 10,000. The
  scan looks for the lead byte of every rune the query's first rune folds with
  (`strings.IndexByte`, each byte's next place kept), so "s" (s, S, ſ), "k" (k, K, the Kelvin
  sign) and "é" are as fast as "a" (rev-find-1: they had tried every byte, ~35 ms on 10 MB). Measured
  on a 10 MB file (-count=1, M-series Mac): "needle " (218k matches) worst key 14.5 ms, "e" (655k)
  6.9 ms, "a" (1.09M) 18.5 ms. **Doubt**: the scan is linear in the file, not bounded by a
  budget; a 10 MB file with a one-letter query is about one frame.

## Search across files (finding-things job 3, find-3, 2026-11-23)

- **The slot as kind search** (`search.go`, `inputSearch`): cmd-shift-F (`search.open`, all presets;
  the host's reserved keys win as for any key) opens the slot over the pane find would use (the
  file pane, or a multibuffer in the review's place; from the review itself, over the file pane),
  seeded from a one-line selection, else the last search text of the session (set at enter and at
  close), selected. Again while open: its text selected. cmd-F in it opens find in its place.
- **Enter asks what `kgz search` asks, in-process**: `Control.SetSearch` (set by `serve.Editor`
  next to SetDef, cleared at stop) holds the lookups' Search and the Control whose Show the hits
  go through: `wire.HitRefs` makes the references, `Control.Show` with `ShowRefs` opens them, so
  resolving, the excerpts, one hit as its file, and R62's replace or add are `kgz search --show`'s.
  Literal; IgnoreCase unless the text has an upper-case letter (find's rule; the engine's folding
  is its own, not find's rune-for-rune folding); Limit 0 (the engine's default, as dt's).
- **One copy of the words**: `hitRefs` moved from cmd/kgz to `wire.HitRefs`, and the coverage
  parts of dt's footer to `wire.Coverage`; dt's output is byte-identical
  (now cmd/kgz/testdata/search_golden.txt; recorded before the move).
- **What is said**: shown: the hint strip says "N places with “q” shown in a multibuffer" (one:
  "1 place with “q”: path:line"), then " · " and HitRefs' lines, the Coverage parts and the
  answer's first note; the box closes. Not shown: the box says why ("no matches for “q”",
  "nothing to show for “q”" with the same tail, "cannot search now: <the engine's reason>",
  "search failed: <first line>", "no search here: it needs the lookup service, which runs in a git
  worktree", "type the text to search for") and stays open. At 320 px the line is cut, the field
  keeps its 6 sides (find's rule).
- **Unsaved buffers**: the index reads disk; a hit in a file with unsaved edits is Stale
  (index/lookup dirtyIndex), so it is not shown and is counted "N hits not shown: 0 outside the
  workspace, N stale", with "stale: not proved fresh" and the engine's note "N unsaved files not
  searched (the index reads disk)": exactly what `kgz search --show` does through the editor.
  Text typed into an unsaved buffer is not found. One hit into a file unsaved at the landing
  (typed during the search, or not marked Stale) is refused as R74 refuses (its own error type, `unsavedHit`, never recognised by its code): "PATH not shown: it
  has unsaved edits and the search read the disk; save it, then search again", in the strip, the
  box closed, the caret unmoved; no mapping by text (nb-susp-fix S4; `kgz search --show` too).
  Several hits still open the results tab. A program's `kgz show PATH:N` and a host's Open with
  lines are not search hits and still select line N of the buffer (**Doubt**: whose line numbers).
- **In flight**: one search per slot (`searching`: cancel func, sequence number). The box says
  "searching…". esc, close, another kind, the comment box, a tab switch or a command from the
  box cancel it; a newer enter cancels the older. A cancelled search opens nothing, also when its
  hits were already waiting for the UI goroutine: `Control.do` now runs no job whose caller's
  context ended (before, a job queued before the caller noticed could still run; dt's deadline
  case gets the same fix). An answer that is not the slot's newest says nothing.
- **500 excerpts were a 26 s frame** (fixed, find-3 round 2): mbuf's edge rows asked every
  item's window against every other item's on the document, and each window walks the items
  above it (the clip): n³ `Excerpt.Lines`. `mbuf.remember` keeps each window and last shown line
  per snapshot for one pass (`withEdges`, `Recount`; nothing kept after, so no count change can
  make it stale). 500 places now open in a 35-210 ms frame (together or every 10th line, one
  file or 50); the rest is linear, an editor per excerpt (`view.detectIndent` reads the whole
  file for each). **Doubt**: that rest is ~0.4 ms per excerpt of a 5,000-line file.
- `Focus()` and `CaretIn()` name the slot's kind ("find", "search"; quick open adds its own).
- Text is asked as typed: whitespace-only and non-ASCII are literal searches, and the box shows
  the text with its spaces (not `clip`, which folds them), escaped.
- **Keys that keep the slot open: one rule** (rev-find-3): `slotKeeps(id)` (search.go), asked by
  `inputKey` and `Run`, for every kind: save, allow, deny; cmd-F and cmd-shift-F (their kind in
  its place, or its text selected); next and previous match. Those two step only in find: in
  another kind the box stays as it is and the strip says "cmd-G steps through find's matches:
  cmd-F to find in the file" (`findKeyHere`). Quick open is a case of it (find-2 at the merge):
  cmd-P keeps the slot (its own kind: text selected; another: quick open in its place).
- **Every way out of a search lands** (rev-find-3): the search goroutine posts its landing from a
  defer, so an engine or show panic ends the check (not Busy for ever) and the box says "search
  failed: the search engine crashed (logged)"; the panic then goes on to safego.
## Quick open (finding-things job 2, find-2, 2026-11-23)

- **The slot as kind open** (`quickopen.go`): cmd-P (jetbrains preset cmd-shift-O; its cmd-P is
  parameter info) opens the slot over the **file pane** whatever pane has the keys (that is where
  the file opens), seeded with the last text (saved when the box closes, any way), selected. Its
  list is an overlay under the box (`lay.quick`, painted after the tabs, under the crumbs'
  dropdown), as many rows as it has and the pane holds, at least one. Esc closes and changes
  nothing: the keys go back to the pane that had them (the review pane too). cmd-P again selects
  the text; any other command closes the box (as esc) and runs; cmd-F replaces it with find
  (find's last query kept), and cmd-P replaces find. The comment box: cmd-P parks its words as a
  draft, as cmd-F does. Which commands keep the box is `slotKeeps` (search's rule): cmd-G and
  cmd-shift-G with quick open open leave it as it is and the strip says they are find's. A
  command that closes it closes as quick open's esc (the keys stay where they were).
- **Files** come from the index in-process: `SetPaths` (beside `SetDef`), set by
  `serve.Editor` from the same `workspace.Workspace` the lookups use, only the names under the
  editor's root, named from it. A refresh walks the tree under the index's lock: measured on a
  100k-file repo (M-series, load ~13), cold 3.5 s, warm 610 ms, `Snapshot.Paths` 11 ms, and a
  cmd-click asked meanwhile waits behind it. So each cmd-P asks twice off the UI goroutine
  (`loader`, cancelled by Close): first the last snapshot any refresh made
  (`workspace.Workspace.Last`, no walk, no lock), then a fresh one, which walks only when that
  snapshot is over 5 s old (the lookups refresh it at every query) and else says "nothing newer".
  While the fresh one is on its way the row says "refreshing…". A list that lands while open
  keeps the selected path selected if it is still listed, else the best row. The list is the
  index's last refresh: it can lack a file added since or name one removed since, and it never
  says it is complete. Open tabs and
  recent files are listed even when the index lacks them. No `SetPaths` (no `Serve`, a root
  that cannot be read, tests): one line, "no file index here (no lookup service): open tabs and
  recent files only" (h12: a folder outside any git worktree has a list now, so the line no
  longer names git); a list cut by a folder's walk cap (`ListShort`, h12) is listed and its
  reason is the last line, before "N more" or "no file matches" when those are said (a narrow
  pane cuts the line's end, and the cut must stay readable: rev-h12); a failed refresh with no list: "no file index: why"; the first refresh: "listing
  the workspace's files…"; nothing matching: "no file matches"; past 200: "N more: type more of
  the name". Never an empty silent list.
- **Recent**: every file shown in the file pane (`show`: quick open, crumbs, `kgz open`, cmd-click,
  tab switches, any route), most recent first, cap 50, the session only. So a closed tab is
  recent, and a file open and recent is listed once (open wins).
- **Match**: the query's runes in order in the repo-relative path (each rune looked for as its
  whole encoding, so a match never splits a rune); `strings.ToLower` on both unless the query
  has an upper-case letter. The leftmost match (review of find-2: matching from the right made
  "ab" in "ab_xb.go" two runs): in the base name if the query is there, else in the path; runs
  counts its stretches of consecutive runes, 1 if the query is there whole. **Rank** (one packed
  uint64 per match, sorted): group (tabs in strip order, recent by recency, the rest), match in
  the base name, fewer runs, the group's order, shorter path, name order. Deterministic. Within
  recent, a better match beats a more recent file. **Doubt**: leftmost is not always the fewest
  runs (a later start can join more runes); it is one pass and stable.
- **One layout for the list** (`layQuick`, review of find-2): it syncs the list to the box's
  text first, then gives the rect, the number of file rows painted (`lay.quickRows`; the note
  keeps the last row) and the first row. Painting, a press and the wheel read only that: a
  press maps to a painted file row or does nothing (the note, padding); a list that fits whole
  does not scroll.
- **Cost**: 100,000 paths all matching, typed letter by letter: worst key 9-13 ms at load ~13
  (matching 5.2 ms, the sort of every match about 4.5 ms; M-series, -count=1;
  `TestQuickOpenLatency`, not -short). The folded names are made off the UI
  goroutine with the list. Paths past 2M are not listed (the index field is 21 bits).
- **Keys in the box**: up/down and ctrl-P/ctrl-N move the selection, stop at the ends, and it
  stays in view; the wheel over the list scrolls it (the selection follows into view). Enter
  opens the selected row of the list for the text in the box at that moment (the list is brought
  up to date before, so keys typed before the next frame count; the rule is "what the text says",
  not "what was painted"). Enter with nothing listed does nothing; a held enter opens one file
  and its repeats are eaten until another key (they would type newlines into the file).
- **One way to open** (`openFile`, crumbs.go): crumbs and quick open; a step back first, then
  `show` and the keys (R82 tabs: an open tab is focused, a new one appended; back retraces). A
  file a list named that is gone from the disk is refused ("cannot open x: it is not on disk any
  more") and the tab its read made is closed, not shown empty. Quick open only (manager,
  2026-11-23): every other route (`kgz open`, a host's `Workspace.Open`, cmd-click, crumbs) opens
  a missing path as a new empty file, as before. Crumbs are left out because they read their
  directory when the dropdown opens, not at the click, and a crumb was never meant to create a
  file; the same stale case there is a follow-up. `Document.OnDisk` (view) says it.
- **Narrow, big**: each row is the base name, then its directory, dimmer: the directory is cut
  first, then the name's end. At 320 px and size 32 the name stays painted.
- **One pane at a time** (LayoutFile, or a window too narrow for two) with the review shown: the
  box and list go over the review pane (the file pane has no width); enter shows the file, which
  takes the window.
## Go to line, a kind of the input slot (be-goto2, 2026-11-23)

- **ctrl-G** (`CmdGoToLine`; JetBrains preset cmd-L) opens the slot as `inputGoto` over the file
  pane, empty; again while open selects what is typed. Enter: the keys go back to the file pane
  and its caret, alone, goes to N or N:C (columns in characters, as the header's Ln, Col counts
  them); out of range is clamped and said in one line ("line 900 is past the end: went to 312");
  a column inside a character (a combining mark) says where the caret stopped; a bad input moves
  nothing and says why. The jump is one step of back (`pushBack(backHere)`), none when the single
  caret is already there. Esc and everything else that ends the slot are the slot's. ctrl-G is
  in `slotKeeps` (it runs with the box open: over go to line it selects what is typed, over
  another kind it closes that one as esc does and opens go to line); cmd-F and cmd-shift-F over
  go to line open theirs (openInput closes it); cmd-G there says what it does (findKeyHere).
- **Placement** follows the slot: a row at the top of the file pane, as VS Code's, not the key line
  (the first build, be-goto, put a prompt in the key line; rebuilt on the slot: no second input
  mechanism). Its right side says "line, or line:column", which gives way to what is typed at
  narrow widths (the typed number is never cut first).
- **Elsewhere** (a multibuffer excerpt, the review pane): "go to line works in the file pane: open
  the file to go to a line in it", in the key line; nothing opens.
- **After a box closes, keys typed in the same frame land where the person now is, once** (owned
  by be-goto2, for every kind; attacked as kind x {enter, esc, press} x {letter, paste} through
  Gio's router: backend/giosurface TestSlotEndThenTypeOrPasteInOneDrain). The platform still
  holds the box's picture until the next report, so:
  - `closeInput` hands it to the editor that gets the keys, the file's or the excerpt's with the
    caret (`view.Editor.HandOver`): an edit of the box's selection is plain typing at that
    caret (or over find's match); the box's composition committed after a press or esc is
    dropped. **Doubt**: the review's code view getting the keys back is handed over the same
    way only through `paneList`.
  - **A person's open under way** (ruling, be-goto2 round 4, simplest stable form; `opening.go`):
    from quick open's enter or a crumb's file until that open ends (shown, a tab only, failed,
    cancelled: its request leaves the pending ones), keys, text, compositions and pastes bound
    for the file left are dropped, each saying "not typed (pasted): NAME is still opening (esc
    cancels)". The open's place is the only state, so the drop ends with it however it ends;
    nothing strands. Esc cancels the open even if the file left has a selection (escTaken).
    Workspace commands, boxes and other panes take keys as ever. **Listed, not promised**: keys
    typed before a slow file appears are dropped, not played into it. Rejected: the round-3
    type-ahead holder (five BIGs: a holder stranded by a host open, replayed opens, paste and IME
    replay, esc with a selection) and round 2's one-frame drop (too short for a slow read).
  - Paste, one rule both ways (`keysHost`, `keysOwner`): a paste is owed to what had the keys when
    it was asked (the code, a box, the comment box, the review's list); an answer that finds the
    keys elsewhere is dropped with "not pasted: the keys moved before the clipboard arrived; paste
    again". One request, one answer: a second answer before the next frame is stale and dropped
    (a surface that answers every request, as textsurface does). **Doubt**: a request never answered
    stays owed; the next paste elsewhere is dropped once, with that line.
- **A refused ctrl-G** (over a multibuffer, the review pane) leaves an open box and its text as
  they are: the pane is decided before anything closes.
- **Off macOS** Control arrives as the shortcut key ("cmd-G", find next), so ctrl-G there is find
  next, and go to line has no key off macOS yet (**Doubt**). On macOS Gio hands a Control letter
  only to a filter that names it: the surface asks for ctrl-G alone (backend/giosurface).


### Order fixed, and no open lost (be-flake, 2026-11-23)

(R96 replaced the supersede/adopt/letGo, stall and turn parts of this section: see "Simpler opens
(R96)" below. The arrival, tab-place and missing-file rules stand.)

- **Arrival** of a request to open a file is the moment it takes its place in the order of opens
  (`takePlace`, under `w.mu`): `Open` (and keys, jumps) on the UI goroutine; a control request
  in `Control.Show` before any I/O of its own. Requests on several goroutines are ordered by who
  takes `w.mu` first; nothing earlier (the socket, the wire) defines an order.
- A tab's place in the strip is its request's place (`openTabAt`): tabs and requests share one
  sequence (`w.order`). A read joined by several requests takes the earliest. A tab made any
  other way (a file shown, unsaved text) takes the next number then. So the strip is the order
  of arrival however the reads land. Before: the place was given when the read landed, and
  `TestTabsAttackHostOpensMany` swapped neighbours 2-5 times in 10.
- **Superseded: one rule (`supersede`), by who asked** (manager's rulings, fix round). A host's
  request (`Workspace.Open`, `Place`/`Want`: the control socket, `kgz open`, embed's
  `Editor.Open`) superseded before it was shown is still a tab at its place, whatever phase it was
  in: its existence check, its read, or none (the file loaded already). The workspace takes its
  claim over (`adopt`: joins or starts the read; a new read of a file not on disk installs
  nothing, since the request may not have checked). A control request superseded before it named
  its file is adopted when it does (`For`). The person's request (a follow, a jump, a definition:
  R72) superseded does not land, and that includes no tab in any phase: its read never makes a tab
  (`fetchAt` claims a tab only for a host), only showing does, and a file it read but never showed
  is let go (`letGo`). Before: every open's read made a tab when it landed, and a superseded
  read was cancelled, so a tab appeared or not by timing. Changed with it:
  `TestLoadNewerOpenSupersedesAndCancels` became `…SupersedesKeepsTheTab`; the reviewer's
  `TestZZRevFlakeFollowSupersededDuringCheckIsATabToo` asserts no tab (ruling 2). The control
  reply stays "not shown: another file was opened meanwhile".
- **One place rule for every open** (fix round 2): a file a request shows is a tab at that
  request's place (`asRequest` carries it to `show`), the person's too, so a person's open and a
  host's keep the order they were asked in. A host's read makes its tab when it lands, at the
  same place; a request landed in the background (no yank) too.
- **A missing file** (fix round 3, editor's "One way to open"): a host's open that is shown opens
  a missing path as a new empty file, as every route but quick open does. Only a superseded one,
  whose claim the workspace took over, installs nothing for a file not on disk, in any phase.
- A read's tab place is the earliest place among the host requests still standing on it
  (`flight.tabs`, keyed by place; `drop` removes its requester's): one that gave up leaves no
  place behind.
- `letGo` closes a file the person's request read but never showed only if no pending request
  names it (a newer request for the same file joined the read).
- Weighed (manager, fix round 2): one queue of opens handled in arrival order. The order of opens
  is already that queue (places numbered at arrival); handling it strictly in order would
  replace places, turns, stalls and the background landing and make
  a slow read hold back later opens. Kept the places; both decisions are made where a place is
  shown or superseded (`asRequest`, `supersede`).
- What drops a host's claim: esc (cancelled), its caller giving up (a ctx ended, `End` without a
  show), a failed read, Close. Tests: `tabs_arrival_test.go`, `zz_revflake_test.go`,
  `embed/zz_revflake_test.go`.
- **Doubt:** a host's superseded read on a hung store is no longer cancelled: it holds `Loading`
  (and the rig's idle) until the store answers or the window closes. Esc cannot reach it (it has
  no note). The person loses nothing; a host waiting for idle may wait.
- **Doubt:** a host's request for a file a multibuffer holds, superseded, posts its tab; if the
  person closed that file's tab in the one frame between, the tab comes back at its place.
## Closing with unsaved edits (R85b, be-close, 2026-11-24)

- **Never an unseen prompt (nb-susp-fix S2).** The slot sits over the side it was asked in; when that side is not on the screen (one side at a time, narrow or short), it is laid out over the side that is, and goes back when both show: tabs2's `slotSide` is the one rule (nb-susp-fix's own copy dropped at the rebase). Layout only; the prompt's answers are unchanged.
- `closing.go`. Any close (the window's button, cmd-Q, the Dock's Quit, the window manager's,
  a tab's × or cmd-W) that meets unsaved edits closes nothing: the input slot shows a prompt
  (`inputClose`, over the file pane): "a.go has unsaved edits. cmd-S saves and closes · click
  discard to close without saving · esc keeps editing" (two files: "a.go and b.go have … saves
  both"; three or more: "N files have … saves all"; a tab's names that file only; the save key
  from the keymap). Narrow: the names go first, then "cmd-S save · discard · esc keep", then
  "cmd-S · discard · esc"; the key line lists them too.
- Answers type nothing (front's R85b): the save key saves the named files and closes once they
  land (one in flight is waited for, R73; a failed save ends the prompt, everything open, and
  says why); esc keeps editing, always (saves under way still finish); discard is a click on
  the word "discard" alone (no keyboard discard), as a button: the primary button pressed on
  it and let go on it; a drag off it, another button, a double click do nothing. While it shows every other key, command,
  press and close gesture does nothing, and typed text is dropped (`promptTyped`), never sent
  to a file. A click on discard while saving: the close happens when the saves land, what is
  not saved discarded. The program's close, once going, keeps the prompt until it ends.
- The line follows the unsaved files every frame; once none is unsaved the prompt ends,
  nothing closed. A host's open under it goes to the background, shown when it ends.
- What the program's close throws away is `view.Document.Unwritten` (a save under way for the
  text as it is is finished by the close, R73.1).
- Kept from R82: an owed save refuses the tab close; unsaved text a multibuffer or the comment
  box shows refuses it as before. The comment box, open when the program's prompt comes, is
  kept as a draft.
- A held save key that answered a tab's prompt goes on saving the file shown next: accepted
  (front, round 9: it is the save key, nothing is lost, VS Code does the same).
- The plain enter (no modifier) that closed a box (quick open, go to line, search, the comment
  box) does nothing more, while no box is open, until its key-up (`enterHeld`, find.go): a held enter opens one file and types no lines into it. Any
  other key, typed text, a pointer press or focus ends it. Key-ups come from the backend
  (port.KeyRelease; X11's release+press pairs of a held key are no key-up). Replaced R85a's
  s/d answers and every key-hold rule they needed.
- -bare has no slot: its close with unsaved text says "not closed: … save them (cmd-S) or undo
  them, then close", every time, and never discards.
- The rig: `restart` is the window's close; `key cmd-s` and `discard` answer; probe `prompt`.

## F1..F12 (keys-f, 2026-11-24)

- port.Key has F1..F12 (F1, F5..F12 appended after F4, so older values keep theirs; port.FKeys and
  Key.FNumber name them). Every key table reads and writes them: ParseKey/KeyString ("shift-F12",
  "cmd-alt-F7"; "f12" reads too), the text view's key strings ("f12"), testrig, Gio's filter and
  name mapping (giosurface namedKeys, gioFKeys), Fyne's key codes (embed/fyne fixedKeys, already).
- An F-key a live command binds runs it everywhere a cmd-letter key would: file and review pane,
  the comment box (the words parked as a draft, as any preset key there), find and quick open.
  The comment box's demo-key swallow of F2..F4 is now for keys no command binds: before, the
  jetbrains preset's F2 (comment.next) never left the box.
- An F-key nothing binds does nothing in the workspace (swallowed: no typing, no box change). An
  unbound F2, with any modifiers, still pokes the stand-in agent as it always has; F3, F4 stay dt's
  demo keys that do nothing here. A host's own F-key is decided before the view (HostKey), so the
  swallow never takes a key the host keeps.
- macOS: the top row sends media keys unless fn is held or System Settings > Keyboard > "Use F1,
  F2, etc. keys as standard function keys" is on. Not ours to change; a key list naming "F12" means
  fn-F12 on a default Mac. **Doubt**: the presets' F-keys may want a one-line hint about fn.

## Whitespace-only changes and the copy's head (tf-review-ws, 2026-11-24)

- Amends "A line ending in a tab is now a copy": a line whose only escapes are its trailing
  blanks (`reviewdoc.Line.Trail`) is live. The blanks `Part.ShownBlanks` names are drawn faintly
  (space `·`, tab `→`, `TabMark`) through `decor.Span.Blanks` on the buffer and
  `view.RowBlock.Blanks` on removed rows; nothing else in the excerpt gets marks. Over text typed
  since the load, a focus marks its lines' trailing blanks (`reviewdoc.TrailBlanks`).
- Cause of the owner's report: liveness was per line of the document text, so a lone
  auto-indent tab made the item a copy whose rows are the document's raw text
  (`@@ base line N (byte N)`, `+\t`); the same buffer text, unsaved over a liveable save, was live.
- A read-only copy (CR, no final newline, hidden characters, disk not yet taken in) shows
  "line N" / "whole file" for each part; the `@@` head is a More row.
- **Doubt**: a copy because the tab has not yet taken in a disk change shows until the idle disk
  check merges it; the rows then become live. Not path-free for that moment, but no raw form.
- Round 2: CRLF files and a last line without newline are live when no ending changes
  (`Part.EndsKept`, and `sameEnding` against the file for a one-sided part). Marks are made from
  the buffer's text per snapshot (`mbuf.Excerpt.Blanks`, memo per snapshot): ~8 µs an excerpt;
  only excerpts a frame asks for are computed. Copies draw `reviewdoc.CopyLine` with a Blanks
  decor; the R81 read-back reads that form.
## The text view's keys per preset (R86, keys-text, 2026-11-24)

- **Where the table lives.** Each `Keymap` carries its text view's table (`Keymap.Text`):
  `view.VSCodeKeymap` standalone (since keys-fix; `view.MacKeymap` before) and in VS Code (MacKeymap without cmd-K cmd-S), and
  `view.JetBrainsKeymap` (view/presets.go) in the presets, with the host's `Bind` applied by
  `HostKeymap`; its `file.save` follows the save command's keys (`withSave`). The live table is
  `w.keymap().Text()`: the host's, or the standalone one (`Config.Window`, dt `-keys`; default
  `StandaloneKeymap`) without a host or while it captures.
- **Who rebuilds the editors' layers.** Nobody walks them. Every editor's `Input` is a
  `liveKeys` (keys.go) that reads the table at each key: `SetCapture` bumps `keysGen`, the
  workspace compiles one layer per kind (file, comment box, input slot) per generation, and each
  editor's layer takes a clone at its next key, keeping a key sequence half typed
  (`KeymapLayer.TakePending`; its next key resolves against the new table). A composition and
  the cursors are the editor's, not the layer's: untouched. So excerpts made later, the comment
  box and the input slot cannot keep a stale table.
- **Essential vs bindable.** `textBindable` (select.addNextOccurrence, addCursorAbove/Below,
  edit.indent, edit.toggleComment, delete.lineStartHard, delete.lineEnd, file.saveOverwrite,
  file.reload, file.overwriteInPlace) are the text commands a host may rebind or unbind by id.
  Every other text command's single keys are essential (`Keymap.TextKey`, from the live preset's
  table): no Bind may use them, and `Lost` lists the reserved ones. edit.outdent stays essential
  (shift-tab), so its cmd-[ is protected in VS Code too.
- **One press, one meaning.** A Bind key is taken only from a preset command of its own kind; a
  key the other kind holds (after the whole Bind) is an error: workspace onto VS Code's cmd-D or
  JetBrains' ctrl-G / cmd-alt-Y, text onto cmd-F. JetBrains' agent.allow moved to ctrl-alt-Y
  for cmd-alt-Y to be reload (the keys table's row).
- **The comment box's shift-enter** is a new line in every preset, the box's own key: it is
  essential in every table (`textKeyIn`), so no Bind takes it, a host that keeps it sees it in
  `Lost`, and the strip (which drops kept keys) then does not offer it (fix round, the front's
  ruling: the strip stays true).
- **The wrap toggle is a demo key** (fix round): the file pane binds cmd-alt-Z only where the
  stand-in agent is (`Config.Poke`, the signal F2's poke uses). In a host it does not exist, so
  a Bind onto cmd-alt-Z acts as bound; where both meet (Poke and a host's Bind of a text command
  onto cmd-alt-Z) the Bind acts and the toggle is gone; a workspace command acts first anyway.
  Reviewer test `TestZZRevKeysTextWorkspaceBindOntoWrapToggle` was deleted: superseded by the
  manager's ruling: demo keys exist only with Config.Poke.
- **cmd-shift-S** (manager's ruling): Save As in both editors, which we do not have; in both
  presets it does nothing and file.saveOverwrite is on ctrl-alt-shift-S. Standalone keeps it
  until job 3. JetBrains cmd-S (Save All there) stays save-this-file until job 3.
- **Preset keys moved by the keys table** (fix round): VS Code reload cmd-alt-shift-R, overwrite
  in place ctrl-alt-S; JetBrains cmd-up/down and cmd-shift-up/down nothing (doc start/end on
  cmd-home/end).
- **Sweep** (every text key of both presets through the keys manager's keylook): every key
  matches, but cmd-shift-S and JetBrains cmd-S, both ruled above.
- **Not done here.** The view's own CHANGED ON DISK status line (view/editor.go, -bare only)
  still names cmd-alt-R.
  There is no "?" keys list yet: `Keymap.List` / `Workspace.KeyList` is its data, golden-tested.

## Chords and the keys a message names (keys-text fix round 2, 2026-11-24)

- **One form for a chord** (`port.BaseKey`): a KeyRune stroke is its unshifted key with Shift
  among the modifiers. AppKit and X11 name shift-= "+", shift-minus "_", shift-0 ")"; the Gio
  surface (`chord`) turns those into '=' / '-' / '0' with Shift, `ParseKey` reads "ctrl-+" as
  ctrl-shift-=, `SameKey` and the view's `strokeOf`/`parseStroke` compare in that form, an
  embed `Shortcut{Key: "+"}` is cmd-shift-= too. US layout: on another layout a shifted
  symbol may be another key's (a chord without Shift keeps its key).
- **Control chords reach the client** (backend/giosurface `drain`): every chord holding the
  port's secondary modifier (Control on macOS, the logo key elsewhere), with any of Shift,
  Option, Command, is a key event, as Command chords always were; the shifted symbols are
  among the names taken. Option alone and Shift alone never make a chord: they type through
  the input method as before (é from alt-E then e). The fix needed nothing outside
  backend/giosurface but `port.BaseKey`. embed/fyne hands keys to that same view.
- **No message names a key literally.** The view's notes (CHANGED ON DISK, the overwrite in
  place, the merge note's review key) ask `Editor.keyFor`: `Editor.KeyName`, else the input
  layer (`view.KeyNamer`; ui's `liveKeys` names workspace commands' live keys and the live text
  table's); none: the phrase is left out. ui's messages use `keySaid`. The comment box's own
  keys (enter, cmd-enter, esc) are fixed in code and named as such.
- **The workspace swallows only keys nobody binds** (`textHolds`): an F-key or a freed cmd-S
  that the live text table binds (a host's Bind) goes to the editor.
## Results lists: groups and folds (job B of "everything is a tab", tabs-b, 2026-11-24)

- **Groups** (results-kinds, 2026-12-02; the owner: "generated … also make one that is strings"):
  Code, Tests, Comments and Strings, Data, Docs, Generated, in that order; a group with no hits
  has no heading. A file's group is the review's one rule, `pathkind.Kind` (Generated by name or
  Go's header, then Data, Tests, Docs, Code); the review maps Docs to Code and Data back to
  Tests or Code. Comments and Strings is per hit line: a line of a Code or Tests file whose every
  hit lies wholly in one string or comment span of `goscan.Literals` (the spans Go is coloured
  by). The file is then under both groups, each head with its own lines (the second head's key
  is the file's plus `|text`; existing keys unchanged), so the counts add up. Data, Docs and
  Generated are never split.
- **What a hit's extent is.** The show request carries each ref's hit columns
  (`wire.ShowRequest.Cols`, `HitCols`) and `Width`: the literal text's bytes (cmd-shift-F,
  `kgz search` without `-e`), else 0, the name at the column (refs, def, a regexp's). A regexp
  match that runs past the name at its start, out of its string, is grouped by that name alone.
  A ref with no columns (a program that sends none) stays with its file. Nothing printed changes:
  `kgz` output never shows the grouping.
- **Cost bound** (`classHits`, in Show, off the UI goroutine, R102): only Go files not generated
  by name are read (the one language with classes, and the only one with a header), each once,
  at most 1 MiB each (`classFileBytes`) and 32 MiB in all (`classTotalBytes`), in the order of
  first hits; hits of a file not read stay with it, generated by name only. `Literals` scans
  140 MB/s (BenchmarkLiterals, M4 Pro): under 0.25 s of one core at the bound, for at most 500
  files (`wire.MaxRefs`). The text is an open document's (what its excerpts show; gopls answers
  from it), else the disk's or the remote store's.
- **Not the index's class** (review round 1 weighed it): the index's "strings and comments" is the
  class at a match's start, by `index/classify`, not the colouring's spans nor "wholly inside";
  carrying it would add a hit field that `kgz search --json` prints, or an in-process one that
  `kgz search --show` never gets, so the scan stays either way. Search hits in unsaved files are
  stale and never shown, so the disk and the buffer do not differ for them.

- **Any review item folds** (reviewed or not, edited or not): the item key (cmd-alt-F), the all
  key (cmd-alt-shift-F), and the head's **fold control** (`view.CellFold`). A press anywhere on a
  folded head opens it, as before. A press on the rest of an *open* head stays an off-code press
  (R80.1/R84, g84 and r801 tests): folding on any head press would hide the caret's item and drop
  the selection those rulings keep. R69a stands: a mark folds, a load folds the reviewed, a
  hand-opened item stays open, cmd-E at the head takes the mark back and opens it.
- **A fold ends when its lines change after it** (fix round 1, replacing the "changed since
  loaded: stays open" refusal): `codeView.foldSig` is the text of every line the item shows when
  it folded (`Snapshot.LiveSig`, the lines Drifted reads). Given to the composite
  (`Options.FoldSig`), a folded item whose lines differ from it shows open at once, before any
  poll (`changedUnderFold`, R75's "never folded over a change"), and `dropDriftedFolds` ends that
  fold for good (R69a: an agent's change opens it). An item the person edited folds over its
  edited text and stays folded, its head saying "unsaved". R75's `honest` check exempts exactly
  that: a fold whose signature is the item's text now.
- **The all key and its hint are one decision** (`foldAllPlan`): every item folds when any is
  open, else all open. Edited items count like any other.
- **The fold control** (the front's ruling, fix round 1): a chevron, down open, right folded, no
  word; its target the head's full height (gap and wrapped rows included) and at least 20 px
  wide (`ListStyle.FoldW`); hand pointer (an action: `view.Under`). Placed at the **left end, in
  the row's margin** (x 0 to PadX): as a cell before the checkbox it moved every cell right, and
  R84's tests' press on a head's words (x+60) landed on fold or mark: that is the clash the ruling
  names. In the margin nothing else on the row moves; review item heads, results file heads and
  Code/Tests/Docs headings have it at the same x. Its target starts one MarkGap in (a host's
  divider grip takes the pane's first 4 px) and runs to the margin's end or 20 px
  (`Space.FoldTarget`: the margin, never under 20 px), so at default size it meets the checkbox's target by 4 px of
  empty space: the chevron's wins there (its piece is laid first); the checkbox's target stays
  28 px or more, from before its glyph. In the cells it is the last before the spring (readers of
  `Cells[0]` as the mark control, and of the first text cell as the title, are unchanged). Its
  Text ("fold"/"unfold") names it for scripts; `List.Dump` names it last on an open head (as the
  old fold cell read) and not on a folded one (the count says it).
- **A folded results head keeps no excerpt cells** (↑ ↓ − zoom act on hidden lines; at 420 px
  they crowded over the head's words, so a press meant to open it grew a hidden excerpt).
- **Find in a results list** searches folded files too; showing or selecting a match opens the
  folds that hide it (`mbReveal`), as editors do.
- **Folded heads say what they hide** (promise 6): "unsaved" when the item's file (review) or a
  hidden excerpt's file (results) has unsaved edits, "N drafts" for drafts on hidden lines. Worked
  out each poll (`foldNotes`, `mbNotes`); the composite builds again only when the words change.
  "unsaved" is per file, not per hidden line: it can say so for an edit outside the fold (never
  the other way). A comment box open in an excerpt that folds away is parked as a draft first.
- **Multibuffer folds are a head's** (`mbuf/fold.go`): a head row folds the entries after it up to
  the next head of its rank or higher (`Entry.Rank`; a group heading is 1). Hidden items are
  `view.Item.Folded` under that head (`Card`), as in the review. The old one-line excerpt fold
  ("⋯ N lines · unfold" row, `KeyFolded`, cmd-alt-[) is retired: a folded head reads
  "⋯ N lines · unfold" (a heading "⋯ N files · unfold"). Fold state: `MB.folded` by head key,
  kept across `Set` while the head is in the entries. In ui the caret of an excerpt that folds
  away goes to the head that hides it (`mbPane.aim`, R69b's rule), and the list keeps no caret of
  its own meanwhile (`KeepCaret` off: it would put one into another file at the next frame).
- **Grouping**: `wire.ShowRequest.Hits` marks refs as a lookup's hits (cmd-shift-F, dt
  search/refs/def --show all set it; `kgz show --refs` and in-editor definitions do not). Those
  lists are grouped Code, Tests, Docs (`classify`, one pure function, table-tested), a heading
  "Code · 4 files, 12 hits" each, empty groups left out, one head per file in first-hit order. A
  file head with several excerpts has no ↑ ↓ − zoom cells (they would act on one excerpt only)
  and no double-click enter; the keys and edge rows do those per excerpt. dt's printed output is
  unchanged (grouping is the editor's).
- **Run again**: a search run into the same multibuffer keeps folds by key (`file|PATH`,
  `group|Code`); a file no longer a hit drops out and comes back open. If the results become a
  new tab per run (job A), folds start open there.
- **Keys** (R86): one toggle (`review.foldItem`, `review.foldReviewed`; ids kept for hosts' Bind)
  with standalone keys only; the presets give those none (VS Code's cmd-alt-F is Replace) and
  bind one-way commands instead, which `Commands()` lists with their keys. `Unbound()` lists the
  two toggles in a preset, truthfully: a host may Bind them or reach them by `Run`;
  `fold.close/open/closeAll/openAll` = VS Code cmd-alt-[ / ] / shift-[ / shift-], JetBrains
  cmd-minus / cmd-= / cmd-shift-minus / cmd-shift-=. No clash with R78's size keys: those exist
  only in the standalone window. Standalone cmd-alt-[ is gone (one fold key).
- **Doubt**: "unsaved" is per file, so in the review every folded item of a file being edited
  says it (the demo's 08-all-marked frame), though a review item's own lines changing opens it
  (drift) and so a fold there rarely hides an unsaved edit. Precise would be "an unsaved change
  inside the hidden lines"; it needs the saved text per file. Left per file: it never under-says.
- **Size**: about +670 / −166 code lines (comments and tests aside), over the brief's ~400: the
  R86 one-way commands and their hints, the per-head notes, and the results grouping. Reported.


## Sides: everything is a tab (job A, tabs-a, 2026-11-24)

- **State** (`tabs.go`): `Workspace.sides [2]side` (paneLeft, paneRight: the panes are sides, their
  values index the array), each `{tabs []*vtab in strip order, cur, first (strip scroll), reveal}`;
  `w.focus` is the focused side (paneNone: held off, R84); `w.split` the left side's share. A
  `vtab` is `{kind: file | review | results, file *tab | res *mbPane, order}`; `order` is the one
  sequence of opens (`w.order`), so a file tab lands where its request was asked (R82) and nothing
  reorders a strip. Job A: files in the left side (`fileSide`), the review and results in the right
  (`listSide`); the review tab is never closed.
- `w.cur` (the file the file side shows) and `w.mb` (the results the list side shows, nil: the
  review) are kept by `setCur`, the only writer, because ~80 call sites and the R84 tests
  (`g84_*`, byte-identical) read them. **Doubt**: job D (any kind in any side) makes them
  "the file/results of the focused side" or removes them.
- **Retired**: paneFile/paneReview as fixed panes (renamed paneLeft/paneRight; what a pane shows
  is its side's current tab), `tab.open`/`tab.order` (a file tab is a vtab: `fileTab(t)`),
  `tabFirst`/`tabReveal` (per side), `mbPane.under`/`focused`, `openOver`, `closeOver`, `maxUnder`,
  `closeMultibuffer`, `rv.code.focused` (a list's focus is `List.HasFocus`, the view's own record),
  `poll`'s "unsaved text that is no tab gets one", cmd-1 and cmd-2.
- **Results tabs** (`mbview.go`, `openResults`): a search (title: its text), a several-answer
  lookup (the name; `fresh`: a multibuffer of its own, no earlier binds), `Control.Show` with
  `ShowRequest.Title` (none: "Excerpts", R62's one replaced tab) and `OpenMultibuffer` ("Excerpts").
  The same title shows and refreshes its tab; else a new tab at the end of the right side, focused.
  A hidden results list keeps caret, selection and scroll; it rebuilds when its reads land
  (shown or not); theme, wake, aim and paint records go to every results list, shown or not.
- **Close** (`closeView`, cmd-W and every ×, the focused side's shown tab): a file as R82/R85b,
  except per document: a close that leaves the text shown in another view (results, review) just
  closes; one that leaves unsaved text in no view asks (`closeRefusal`, `onlyHere`). A results tab
  whose files' unsaved text only it shows asks with the same prompt (`closing.res`, slot over its
  side so esc gives it the keys back); discard closes it with `wsBuffers.discard`, so `release`
  lets that text go. The review tab: "the review stays open: cmd-W closes files and results;
  cmd-alt-R comes back to it". The safety net stays: a document whose last holder goes while it is
  unsaved becomes a file tab ("stays open"), so nothing is ever held by no view.
- **Keys** (R86): `pane.review` cmd-alt-R in every keymap (it wins over the text view's
  `file.reload`, whose hint and header words no longer name cmd-alt-R); `tab.next`/`tab.previous`
  cmd-shift-] / cmd-shift-[ (round from the ends, in the focused side); `side.other` cmd-alt-\
  (JetBrains preset: alt-tab: giosurface's filter takes Tab with any modifier and the embed's
  keyDown passes Option-Tab, only ctrl-tab is the focus-out key; not tried on a device).
  `pane.file` stays for hosts (embed.CmdFilePane) with no key. Not bound: cmd-\, ctrl-cmd-arrows (job D).
- **Enter and back**: the person's enter from an excerpt (double-click on its head,
  cmd-alt-right) opens the file's tab in the left side with the excerpt's caret offsets and the
  keys; back (cmd-alt-left) shows that results tab again as it was. Undo's way to a change no
  excerpt shows (`view.List.EnterFile`) still enters the file in the results' place
  (`mbEnterHere`, R52) with its "back" cell. A back step (`backHere`) also shows again the results
  tab a lookup covered (what `closeOver` did), without closing the lookup's tab.
- **Focus()/CaretIn()**: "file", "review", "results" by the focused side's shown tab.
- Narrow (below 2x6 sides + divider): one side at a time, the focused one, with its own strip.
- **R84 per view (front's ruling, fix round 1)**: the person's own edits count as seen in every
  view; only edits not his (agent, disk) make a view's lines "changed since painted". When his
  edits changed the target lines (a join, an undo of a line typed above), the lines they brought in
  need not have been painted in this view; at least one of them must have been
  (`view.Editor.seenLines`). The comment carries the text at the key press, on its lines.
- **Results identity (fix round 1)**: a results tab is who asked plus what (`mbPane.by`, `title`):
  `byOpen` (OpenMultibuffer), `byLookup`, `byShow`+the asking program (the search box's Show is
  program "search"). A search for "Helper" and a lookup of Helper are two tabs; a search for
  "Excerpts" is not kgz show's untitled tab.
- **The program's close prompt (fix round 1)**: cmd-Q's prompt is over the focused side (the one
  on the screen when narrow), and esc gives the keys back there; a tab's prompt over its side.
- **After the rebase onto pointer shapes and session state (2026-11-24)**: every side's strip
  reports through `pointerShape` (`stripAt`, `tabAt(side, p)`): a tab, its × (the review's too:
  it answers with its sentence) and an arrow that steps are hands. The session (ui/session.go,
  embed/session.go) keeps the file side's tabs as before (`TabsState`, one `SideState`), plus
  `focus` (the side with the keys, `KeysSide`/`PutKeysSide`: put back only if the person has not
  acted yet) and `review` (open; not its place), both `omitempty` in version 1: an older file
  loads with the keys in the file side, a newer one's unknown fields are ignored, a focus out of
  range is the file side. Results tabs are not kept.
- **Fix round 2 (2026-11-24)**: a reload is the disk's for what the person has seen, though its
  entry is Human so one undo takes it back: `view.Document` records the revisions a reload made
  (`FromDisk`), and `seenLines` treats them as someone else's (merges are Agent already; typing,
  autoindent's blanks, undo and redo are the person's). The kept side with the keys yields to
  anything that placed the keys since New (`Workspace.placed`, set by `setFocus`: a host's Open,
  kgz open, quick open, a command) and to the person's input before the view had a workspace
  (embed `client.early`). The new session fields are read raw: a wrong type drops that field only.
- **Rebase onto keys job 2 (2026-11-24)**: a text-view binding whose key a workspace command
  takes is dead (commands run first): `textKeyName`, the editors' notes (`liveKeys.KeyFor`) and
  `Keymap.List` leave it out, so nothing names standalone cmd-alt-R as reload (it is the review,
  R86) nor lists cmd-S twice. The keys job's JetBrains reload (cmd-alt-Y) stays.

## Outline in the crumbs' dropdown (nav-outline, 2026-11-24)

The Go declaration crumb and its list share the R71 dropdown (`dirList.dir == outlineKey`); rules,
stale-row handling and doubts are in view/DECISIONS.md "Outline".

A press while the crumbs' list (a directory's or the outline) is open is the list's first, before
the right-click menu and before the find box closes (nb-mdcrumbs, R87 "a closing event does
nothing else"): a primary press on a row takes the row; a primary press on another directory's
crumb swaps lists; every other press, any button, anywhere (a right-click on a row included),
closes the list and does nothing more: no caret move, no menu, the find box stays. The next
press acts. The same rule as the menu's own (`menuPress`).

## The Keys tab (job C of "everything is a tab", tabs-c, 2026-11-24)

- **Opened by** the headers' "?" (a hand; `lay.helps`, the header's height) and `keys.list`
  (standalone and VS Code cmd-shift-/, JetBrains cmd-alt-shift-/, R86): one tab of kind keys in
  the focused side (the file side when the keys are held off), or the one there is, focused.
  In the comment box the key leaves it as find and quick open do (the words kept as a draft); under
  the close prompt it does nothing (the prompt takes every key).
- **One source**: the rows are `KeyList` read at each frame (so a capture turned on or off shows at
  the next frame), split at its two spaces. A key the host keeps (`reserved`, cmd-K, cmd-1..9,
  cmd-alt-1..9 in the harness) is **left out** of every row (a sequence by its first key) and the
  host's keys are one last row, "the host's: these keys never reach this window". During a capture
  the host keeps none, so none is left out.
- **Filter**: its own small `port.TextInputClient` (`keysIME`, runes, caret always at the end), so
  typing, a composition and a paste (the live text table's `clipboard.paste` key asks) are the
  filter's; line breaks and tabs become spaces, control characters go, at most 200 runes (a longer
  paste says so); its end is shown when wider than the line. Case-insensitive substring of the
  keys or the words. Esc: ends a composition, else clears the filter, else gives the keys back to
  the tab they came from (`keysPane.back`; gone: the other side); the tab stays.
- **Read-only**: a command that is not the window's (`keysRuns`: sides, tabs, close, review, search,
  quick open, send/retry/abandon, allow/deny, reload, background) says "nothing done: the Keys tab
  has no code; KEY works in a file or the review" (in `run`, so a host's `Run` too). cmd-S is one
  of them. Up/down/page up/page down and the wheel scroll. Enter does nothing (the optional "run
  the row's command" needs a row cursor: left out).
- **Job A's w.cur with a Keys tab in the file side**: `w.cur` stays the file the side holds behind
  it. `show(w.cur)` shows that file again (it returned early); closing files behind it keeps one
  file (`otherFile`) and the Keys tab shown; `codeList` is the review's only while the list side
  shows the review. The header there says "Keys" with the file's notes and the agent's state (no
  crumbs, no position). **Doubt**: job D (any kind in any side) should retire this by making the
  file side's "file" a property of its current tab.
- Not kept across a restart (the session keeps file tabs only). Focus()/CaretIn() say "keys".
- **Fix round 1 (rev-tabs-c)**: the person moving the keys by a tab switch (`switchTo`: strip,
  cmd-shift-] / [, back, the Keys tab, the review key) or cmd-alt-\ (`otherSide`) calls
  `keysMoved`: typing is no longer dropped for an open under way, and that open (every route lands
  through `when`: quick open, crumbs, the review, results, a host's/dt open) lands as a tab with
  "ready: cmd-alt-O shows it" (`place.moved`, `toBackground`). A definition keeps R72: a press does
  not turn it away; after a key that moved the keys its own rule says "moved on: not shown". A press
  in the other pane is not counted (R72's test). `setCur`, the one way a tab comes to the front:
  closes the crumbs' dropdown, notes a file in quick open's recent list, and sets the Keys tab's
  `back` to the focused side's tab. A composition in the filter ends when the keys leave it
  (`syncFocus`).

## Free sides (job D of "everything is a tab", tabs-d, 2026-11-24)

- **Sides and roles** (`sides.go`, `tabs.go`): `w.sides[0..1]` are the physical sides (paneLeft,
  paneRight index them; the second is right or below, `w.bottom`); one side is always `sides[0]`
  (`roles` moves the second into the first's place when the first empties). `w.kside` is the side
  with the keys. The rest of the package keeps speaking of two **roles**, not sides: paneLeft = "the
  file" (`w.cur`, its active editor `w.cur.ed`, `w.lay.file`/`fileTitle`, the tray) and paneRight =
  "the list" (`w.mb` or the review, `w.lay.review`/`reviewTitle`, the lanes). `roles` binds each to
  a side showing such a tab, kside first (`w.fs`, `w.ls`; `noSide` none); `w.focus` is kside's role
  (paneNone: held, R84); `setFocus(role)` and `syncFocus` keep kside and focus one fact. Why roles:
  about 100 production call sites and the byte-identical R84 test suite (g84 and others) read paneLeft/paneRight,
  `lay.file`, `w.cur.ed` as "the file" and "the list"; binding the roles kept every one of them
  (default layout: role == side). **Doubt**: a reader must know which of the two a paneID means;
  `w.sides`, `kside`, `paneAt`'s physical rects (`lay.body`, `lay.head`) and `stripAt` are sides,
  everything else is a role.
- **The side with no role** (both sides show files, or both lists): painted from its own view
  (`vtab.ed`, or its list), a plain header (crumbs, name, place; a list's title: R71 each side has
  its crumbs), scrolls by side (`passiveAt`); a press on it parks a comment box, gives it the keys
  (`focusSide`: the roles swap, `relayout` binds the rects at once) and then is an ordinary press.
  Hover there does nothing (no comment-mark hover, arrow pointer).
- **Two views of one document** (cmd-\, `splitTab`, `secondView`): `vtab.ed` is each file tab's
  editor; `tab.ed` is the document's active one (the file role's view, set by `roles`), so every
  `t.ed` reader acts on the view with the keys. A second view is a `view.NewEditor` on the same
  `Document`, dressed the same (`dressEditor`: keys, decor, find's tints, marks, syntax, wake), from
  the first view's caret, selection and top line, its own after. Nothing in `view.Document` assumed
  one editor: md and decls memos are per document and keyed by revision; seen/painted, IME, carets,
  undo's caret records are per editor; `Document.SetWake` is the workspace's one wake. Undo is the
  document's history; the view that pressed undo places its caret (no record of the other view's
  edit: caret after the change). The comment boxes (open comments, the draft's box) are drawn in the
  active view only; the other shows marks and tints (`dressEditor`'s Boxes). At most one view of a
  file per side: a move onto a side that shows the file shows that view and closes the moved one.
- **Moving** (ctrl-cmd-right/left, `moveTab`, `carry`): the tab goes as it is (same view or list),
  last in the other side's strip (a new `order`: the only change to "nothing reorders a strip"), the
  keys with it; a side's only tab with no other side stays. Moves, splits and turns forget what was
  painted (R84: press again until a frame shows the new layout).
- **Orientation** (`newSide`, `roomRight`): when the second side is made, right if each half keeps
  80 columns of the code face plus two gutters at the size now, else below. "Turn the split"
  (standalone cmd-alt-shift-\, no preset key) swaps. `w.split` is the first side's share of the
  width or height; the divider drags in either (`onDivider`). The port has no resize pointer: the
  divider shows the arrow as before. Narrow (R78): one side at a time, kside's, by width when right,
  by height when below.
- **The review closes** (`closeReview`): its tab goes, `w.reviewAt` remembers the side, its list,
  marks, folds and scroll stay in `w.rv` and the review goes on (reloads, comments to the harness).
  cmd-alt-R (`toReview`, `reviewTabOpen`) opens it in that side if it is there, else the second
  side (made). `codeList` is the review's list only while shown in the list role. Job A's sentence
  "the review stays open" is retired (tabsa_test changed for it).
- **Closing** (R85b per document): one of two views closes silently (`closeOneView`); a close that
  leaves the document in no tab asks; discard closes every view (`closeTabNow`). The window always
  has a file tab (the last is refused, as before). cmd-W acts on kside's shown tab.
- **Where things open**: a file already a tab shows where its view is (kside's view first; the keys
  follow it if they were on a file); a new one opens in kside if it shows a file, else in the file
  role's side, else in a side with file tabs (`sideFor`, `openSide`). No second view is made but by
  cmd-\ (and job E's enter, below). Results no one asked from code (kgz show, OpenMultibuffer) open
  as in job A: the list role's side, else one with the review or results, else a second side
  (`resultsSide`); a lookup's and the search box's: job E, below.
- **Session** (`TabsState` per side, `LayoutState`, `PutSides`; embed/session.go): `sides[1]` is the
  second side's file tabs, each view's own caret; new raw fields `bottom`, `share`, `reviewSide`
  (each read alone, a wrong type drops it), written only when the layout is not job A's default, so
  a default session file is byte-for-byte job A's. A second-side file is read with the others and
  moved (or split, if the first side kept it too) once loaded; a gone file is the usual one line.
  The review is always reopened (its closed state is not restored: not relied on); its side is.
- **Fix round 1 (rev-tabs-d), side/role crossings**: distinct Go types for sides and roles were
  not cheap: the byte-identical tests (g84, zz_revtabsa, zz_revtabsd) index `w.sides`,
  `lay.body` and compare `kside`/`whereIs` with the paneLeft/paneRight constants. So each place a
  paneID crosses between the two kinds is listed and tested instead:
  - the input slot: `input.pane` is the ROLE (esc gives it the keys), `input.at` the SIDE it is
    laid out over (`openInput`: the role's side; doLayout reads only `at`). The close prompt sets
    `at` to the side of what closes: a results tab's side (it was its side read as a role: laid
    out nowhere, BIG), a file's view shown in either side (`closingView`: a × on the side with no
    role prompts there), the program's: kside. Tests: TestRevTabsDResultsPromptInItsSide,
    TestRevTabsDCloseXOnPassiveSidePromptThere.
  - focus: `setFocus(role)`, `focusSide(side)`; `syncFocus` maps a role written to `w.focus`
    (closeComposer, closeInput, hostComposer) to its side. `openResults` called setFocus with a
    side (fixed in the build). The roles' rects are rebound at once when a press moves them
    (`focusSide` → `relayout`; it was only at the next frame: a press on the side with no role
    landed nowhere. TestTabsDPressOnTheOtherViewLandsThere).
  - `w.capture` and `paneAt` are roles; `passiveAt`, `stripAt`, `pressTabs`, `closeView`,
    `switchTo`, `paintSide`, `lay.body/head/strips` are sides; the pointer shape over the side
    with no role is its view's (`shapeOf(noSide, …)`).
  - `reviewAt` is a side and follows the renumbering when a side goes (`roles`: the first side
    gone, the second's review place is the first; its own side gone, noSide: a second side,
    made). TestRevTabsDReviewReopensSecondWhenItsFirstSideWent.
- **Held cmd-W (front's ruling)**: a repeat never closes a tab that opened during the hold and
  never answers a prompt (`noteCloseKey`: the tabs at the press; see its comment for what each
  backend tells: X11 repeats and key-ups, macOS key-ups only, a host maybe neither, where every
  press is new). **Doubt**: a host that tells neither gets no protection.
- **Session, front's ruling**: the review's tab closed stays closed (`"review": false`); open, it
  comes back in its side at its place among the kept tabs (`reviewIndex`); `PutSides` runs for
  every reopened session, whatever side 2 holds; a session with nothing to reopen keeps the
  view's layout from the start.
- **Fix round 2 (rev2-tabs-d)**: back names the view (side and tab), the file only when that view
  went (`backHere`): a file in both sides comes back in the view the key came from, the other
  view's caret untouched. A close never moves the keys unless the closed tab had them
  (`closeTabNow` shows a neighbour through `showIn` only in the side with the keys). `PutSides`
  rebuilds both sides in one pass: the review to the first side first (so the first side keeps a
  tab while its files go), files carried to the second yield like `PutBack` (a host's lines win),
  views made fresh take their kept place; then the review's place. Other "show this file" paths
  (definition, results enter, crumbs, quick open, kgz open) go through `sideFor`: the side with the
  keys if it has a view of the file, else the side that has one.
- **Held cmd-W, the front's second ruling (2026-11-24)**: the hold state is deleted (macOS sends
  no key-up for cmd chords: "a tab opened during the hold" cannot be told from a new tap). A
  repeat may close a tab that landed mid-hold; it never answers or passes a close prompt (the
  prompt takes every key). TestRevTabsDHeldCloseSparesANewTab is skipped as retired.
- **Parking says where**: every parking of the comment box (cmd-\, cmd-alt-\, ctrl-cmd-arrows,
  find, search, quick open, a tab switch, a press elsewhere) says "comment kept as a draft on
  a.go line 2, not sent (N draft): its mark opens it again" (`parkComposer`); ctrl-cmd-arrows
  now leave the box like the other side keys (they moved its caret before).
- **Rebase onto job C (the Keys tab)**: the Keys tab stands in for the file role in a side that
  holds a file tab (`w.cur` stays the file behind it, as job C had it), else for the list role;
  `keysShown(role)` finds it by the role's side. It moves, splits (one of a kind: moves) and turns
  like any tab (`keysRuns` lets the side keys run in it). `showIn` shows a file again when the Keys
  tab is over it. The lanes job's `LaneSpans` buffer is per view (two views of one file would share
  one slice). `scrollZoneAt`, `pressLane` and `keysOwner` take a role (`listOfRole`), not a side.

## Notes timed by the frame clock (h6, 2026-11-24)

The hint strip's note (`say`) was stamped with the wall clock and read on the frame clock
(`msgFor`, 6 s): a host whose frame clock is not the wall's showed it too long, too short or
never (the scenario rig, a minute ahead, never painted one). Front's ruling: one clock, the
frame's. `sayNote` leaves the stamp pending and the next frame stamps it with `f.Now` (a clock
gone back restamps it), as the caret's blink is (view, h6). The host's change watch counts notes
(`msgN`), so the same words said again are still a change.
- (round 3) The stamp is taken where the note is read (`noteUp`), not at the top of the frame: a
  note said inside a frame (a job, poll, a script step) is painted in it, and one said after the
  frame's last look makes the frame ask for the next (Invalidate), so an idle window shows it.
- **Fix round 3 (review of the merged D)**:
  - *Shown in a tab*, one rule (`shownBy`): a view of the file in a side, or an OPEN list tab
    (review, results) that holds it. Hidden holders show nothing: the review's buffers while its
    tab is closed. `closeRefusal` (a file's close), `onlyIn` (a results or review tab's close; was
    `onlyHere`'s `holds == 1`) both use it, so any close that would leave unsaved edits in no open
    tab asks. The review's tab now asks too (`closing.rev`); its discard reloads those files from
    disk (the review goes on holding them), save saves them. Holders audited: `wsBuffers` (the
    review's, each results tab's: the only `holds` counters), the comment box (`closeRefusal`
    refuses while it is on the file), the background open (no document until it lands). Sleep
    and restart do not close documents.
  - *Slots*: `slotSide(at, outer)` is the one place that decides the side a slot sits over: the
    side asked for if it has tabs and is on the screen, else the side with the keys. `openInput`,
    `ask` (the close prompt) and `doLayout` use it; esc gives the keys back to the side they came
    from (`input.from`). The comment box and the crumbs' dropdown sit in their own view's rects;
    the Keys filter in its tab. Swept by TestTabsDSlotsLaidOutEverywhere (8 slot kinds x 7
    layouts x keys in either side).
  - `PutSides` moves no keys (the carries' kside is put back); `PutKeysSide` puts the saved side,
    0 or 1, last. `noteOpened` runs after both sides paint.


## The workspace's keys per preset, and standalone = VS Code (R86, keys-fix, 2026-11-24)

The governing table: notes/experiments/keys-table-2026-11-24.md (the front's rulings A and B).
`commandTable` holds each command's JetBrains and VS Code keys; standalone is the VS Code
column except where its own column says (cmd-K comment first, cmd-1 / cmd-2 the panes, as
they were: the tabs manager owns panes). `TestKeyTableIsR86` writes the table out by hand.

- **Matching is exact everywhere.** dt's loose matching is gone. **What dt users lose:**
  cmd-ctrl-K no longer comments, cmd-alt-enter and cmd-ctrl-enter no longer send, cmd-shift-1/2
  no longer switch panes, cmd-ctrl-S no longer saves; and every dt key that moved (cmd-J,
  cmd-E, cmd-R, cmd-enter, cmd-shift-K, cmd-alt-K, cmd-alt-F, cmd-alt-J, cmd-alt-O, cmd-alt-Y,
  cmd-alt-N, cmd-B, alt-up/down, cmd-alt-right/left, cmd-alt-R reload (cmd-alt-R is the review
  now), cmd-shift-S, cmd-K cmd-S, cmd-alt-S) does nothing now, never something else (`TestStandaloneOldDtKeysSameOrNothing`).
  The standalone text table is `view.VSCodeKeymap`.
- **The comment box under every keymap**: any command's key leaves the box (its words kept as
  a draft) and runs; standalone's old exception (only cmd-K/J/R/S/1/2 left it, other command
  keys typed into the box) ended with the loose matching. So ctrl-G in the box now opens go to
  line (scenario zzrev-gotoline3-panes), as it did under the presets already.
- **One key, two commands, once: the definition key.** reference.follow and definition.go
  share JetBrains' cmd-B and VS Code's F12 (`sharedKey`). `Keymap.Command` returns follow (it
  is first); `Workspace.sharedCommand` sends the press to the definition when no PATH:LINE is
  under the file pane's caret or the keys are elsewhere (follow is the file pane's). One
  press, one meaning to the person: what is under the caret. VS Code keeps alt-enter for
  follow alone. A host that rebinds either command breaks the pair: the key left does only its
  own command.
- **Fold is the tabs manager's** (job B; the front's release: promise 3 of this job dropped):
  its rows are kept exactly, standalone included: dt keeps its toggles cmd-alt-F /
  cmd-alt-shift-F (the one place standalone is not VS Code's table), the presets have the
  one-way fold.close / fold.open / closeAll / openAll keys. This job's first fold pair
  (fold.fold, review.foldAll, excerpt.fold unbound) was dropped for theirs.
- **JetBrains cmd-S is Save All** (`Keymap.saveAll`, `saveAll`): every open document with
  `Unwritten` text saves as cmd-S saves one; each save is its own, so one that fails stops none;
  `saveAllPoll` (each frame) says, once all have landed, which failed and why by name, or how
  many saved (one saved is named, so a failure said before does not stand). A save counts as
  failed by its own outcome (`SaveFailure`), not by the text at the frame: undone back to the
  disk's text, it is still "not saved" (nb-susp-fix S1). With none unsaved it says so and writes
  nothing. The close prompt (R85b) saved
  every file it names already, under every keymap.
- **kgz -keys jetbrains size keys moved** to ctrl-alt-= / minus / 0 (JetBrains' own IDE zoom:
  ZoomInIdeAction, ZoomOutIdeAction, ResetIdeScaleAction), from keys-text's
  ctrl-alt-shift-= / minus / 0, which the table gives JetBrains' excerpt zoom and shrink.
- **Demo keys** (F2 and cmd-shift-R poke, F3/F4 in -bare, cmd-alt-Z wrap) act only where the
  stand-in agent is and the keys are dt's own (`demoKeys`: `Config.Poke` and no
  `Config.Window`); each is a real key of both editors, so `kgz -keys` has none.
- **The multibuffer's strip**: with unsaved edits in the excerpt's file, its save key comes
  right after the keys for the caret's place, so the longer keys never push it out (R66).
- **Hints name the live key** (keys-text's `keySaid` for the strip's messages), and also the
  review's claim ("KEY reloads": claim's ChangedReload / WithdrawnReload) and its "KEY tries
  again". `kgz open` (a client without the window's
  keymap) names ctrl-alt-shift-O, the same in every keymap dt has.
- **mb.enterFile in VS Code: cmd-alt-shift-enter** (free there, swept again). A double click on
  an excerpt's header does what the key does (`OnHeadDouble` → `mbEnter`, unchanged); a single
  press on it stays nothing, so a click meant to aim does not leave the multibuffer.
- **Gaps left, not mine:** JetBrains has no pane.file key (the table: esc, which leaves only
  the plain review, not a multibuffer); the strip then offers none there. The tabs manager's
  panes close it.
- **Sweep** (every command, text and size key of both presets through keylook, 2026-11-24):
  each means what it means in that editor, is context-only there (rule A), or is the ruled
  cmd-alt-R gap.
- **Fix round (rev-keys-fix, 2026-11-24).** In the comment box only plain enter adds; the live
  send key (ctrl-alt-enter) adds and sends; cmd-enter is the text table's there (a new line
  under VS Code and standalone, as its insert-line-below; nothing under JetBrains), and the
  box's strip names the send key. Strip keys say what the key does now (`keyHint` skips a key
  whose press runs another command: the definition key on a PATH:LINE is "follow" only);
  under JetBrains the save hint says "save all files". Every slot takes only a plain or
  shift enter as its own: a modified enter in Go to line is the command it is (the send key
  closes the slot and sends), as in find.

- **Save All fix round (2026-11-24).** Each file goes through the save key's
  own path (Document.Save), except a file with a disk question (DiskConflict: deleted, or a
  change that could not be brought in) other than the one the key is in: saving it would
  answer a question never seen, so it is skipped and named ("changed on disk: show it to
  answer"); the file with the keys answers its own question as the single cmd-S does. A
  change on disk that is brought in (R40) is no question: the merged text saves. A press
  while an earlier Save All is under way adds to it (`savingAll` merges), so every file asked
  is told. Failure is the person's save failing (`SaveFailure`, which an undo back to the
  file's text does not clear), not the status of the text now. The Keys tab lets Save All
  run (it is no code command there under JetBrains).
- **Save All fix round 2 (rev-keys-saveall, 2026-11-24).** Save All never writes over a disk
  change the person has not seen: only the file the key is in takes the single save's path
  (R39); every other file saves through `Document.SaveKeepingDiskChange`, which on a change
  not brought in writes nothing, brings it in, and fails "changed on disk: not saved" (named).
  The report reads what each document recorded (`savingFile` keeps the document, so a tab
  closed after its write is told saved), and names each file once. The R85b close prompt names
  a file with a disk question ("b.go deleted: stays open"); its save key saves only the files
  that ask nothing, and the prompt then asks about the rest: nothing closes over a question.
- **JetBrains Save All dropped** (the front's fallback, 2026-11-24, after rev2-keys-saveall
  c80b3488 found save-all recreating a deleted file again: a save queued behind one in flight
  took the question that one raised as answered). JetBrains' cmd-S saves the shown file only,
  as VS Code's and standalone's do; savingAll, saveAllPoll, the save-all hints and
  view.Document.SaveKeepingDiskChange are gone. The close prompt's fix stays: it names files
  with a disk question, its save key saves only the files that ask nothing and have no save,
  reload or merge under way (no save is queued behind one), and nothing closes over a
  question. Superseded: JetBrains cmd-S saves one file, front's fallback 2026-11-24:
  TestZZNeonFixSaveAllSecondPressDropsInFlightFailure,
  TestZZNeonFixSaveAllUndoneFailedFileNotReportedSaved,
  TestZZNeonFixSaveAllDoesNotSilentlyRecreateDeletedBackgroundFile,
  TestZZNeonFixJetBrainsSaveAllInKeysTab (file ui/zz_neon_fix_saveall_test.go deleted),
  TestZZRevSaveAllOverwriteOfUnbroughtChangeIsSaid, TestZZRevSaveAllClosedAfterSavedNotReportedFailed
  (deleted from ui/zz_rev_saveall_disk_test.go), TestZZRevSaveAllDeletedDuringFirstNamedOnce
  (file ui/zz_rev_saveall_twice_test.go deleted), TestZZRevFixJetBrainsSaveHintSaysAll (deleted
  from ui/zz_rev_fix_slot_test.go, with the "strings" import it alone used), and c80b3488's
  TestZZRev2SaveAllSecondPressRecreatesDeletedBackgroundFile and
  TestZZRev2KeepingSaveQueuedBehindQuestionRecreatesDeleted (never merged here), and
  nb-susp-fix's TestZZNbSuspAttackSaveAll with its helpers saveAllRig and waitSaves (deleted from
  ui/zz_nb_susp_attack_test.go, the rest of that file left as it was), and nb-suspicions'
  TestZZNbSuspSaveAllFailedThenUndoneIsNotSaved (file ui/zz_nbsusp_saveall_test.go deleted, its
  only function). The earlier
  Save All bullets above describe what was dropped.

## Back and forward through jumps; reopen a closed tab (keys-nav, 2026-11-24)

- One history per window (`w.nav`, nav.go) of the places the caret jumped **from**: back takes the
  newest and keeps where the caret is now for forward; a new jump drops forward (both editors).
  Cap 100, back and forward together, oldest dropped. Replaces `w.backs` (pushBack, backHere,
  goBack, backLive).
- Recorded in ui, not at `Editor.Jump`: Jump knows its own editor only, and a jump into another
  file or tab leaves a place Jump never sees. `show` records a file switch (tab, quick open, crumb,
  a host's Open); `jumpTo` every ui jump (go to line, find, a comment, a code-view place);
  `openResults`, `switchTo` (another list tab) and a file entered from results record too. A file
  shown and a place selected in it record once (`quietly`). A definition records the click's
  place, taken at the click (R72). Closing a tab records nothing.
- The arrival is where the caret is when back is pressed (JetBrains). Arrows, clicks and page
  keys record nothing; VS Code also records caret moves of more than a few lines: the simpler
  rule was taken.
- A place: the side with the keys and its tab; a file's selection stamped with the buffer's
  revision and carried through its edit log (`stamp.at`: the person's and an agent's edits
  alike), with the results tab beside it (shown again if covered); a list's `view.List.Place`
  (stamped the same way), the file entered in place, and how many times the results' entries were
  set (a place in replaced entries is gone). A closed file's places keep their offsets as numbers
  (`navReleased`, the buffer and the view let go), clamped once the file is a tab again. A
  closed results tab's places are dropped (`navSweep`).
- Back and forward never read a file from disk (the manager's ruling after rev-keys-nav2, the
  third BIG in the disk-read class; confirmed by the front, 2026-11-24). A place in a file that
  is no tab is passed over as if deleted, kept in the history in its order (the other way meets
  it first), and one quiet line says so: "skipped a.go, closed; cmd-shift-T reopens it" (the
  live reopen key; none under JetBrains). Reopen is how the file comes back; its places are
  reachable again (TestNavSkipsClosedFiles, TestNavRepeatOverClosedFiles). R82's "back never
  opens a closed tab again" stands (TestTabsBackSkipsClosed; the calib and rev-click dead-hint
  tests as their reviewers wrote them).
- A step that lands on results says where (`landedLine`, 2026-11-30): "back to tour: <title>"
  (no stop: Restore's focus lands a frame later; the rows say "N of M"), "back to results:
  <name>", "back to the review"; names through `mbPane.name` (cut, SafeLine: a tour title is an
  agent's). A file landing says nothing new (manager, 2026-11-30): its tab, crumbs and caret show
  it, and a note would push R82's crumbs out of the header. The skipped line wins when files were
  passed over (TestNavSkipsClosedFiles). At either end "no earlier place to go back to" stays.
- Retired (superseded by that ruling, each its file's only function): the reviewers'
  TestZZRevNav2UnlandedBackKeepsItsPlace (zz_rev_nav2_unlanded_test.go),
  TestZZNeonNavFastBackOverOnlyClosedEntry (zz_neon_nav_repeat_test.go),
  TestZZRevNavTwoBacksOverClosedFile (zz_rev_nav_twobacks_test.go, earlier); and my own
  TestNavClosedAndDeleted, TestNavPressesBeforeAFrame, TestNavSecondBackWaitsForTheRead,
  TestTabsBackReopensClosed.
- What reopening a closed file on back would take, as JetBrains and VS Code do: a read that
  belongs to the history entry, not to the order of opens (no esc, no supersession by an agent's
  Open), so an interrupted read leaves the entry where it was and the next press retries it;
  state: one in-flight read per window with its entry and direction, plus a reviewer
  round. The bug class it must close: a press whose read never lands erasing or reordering
  entries (three BIGs: two presses before a frame, a deleted file, an interrupted read).
- `mb.back` is `nav.back` (`CmdMbBack = CmdNavBack`; "mb.back" an alias for Bind and Run,
  `CommandName`). Its row keeps its keys and title until the R86 table (keys-fix); JetBrains'
  cmd-[ / cmd-alt-left back, cmd-] / cmd-alt-right forward (keys-fix freed them); VS Code
  ctrl-minus / ctrl-shift-minus, standalone the same (cmd-alt-left / right are VS Code's tabs).
- tab.reopen: the last 20 file tabs closed (recorded in `closeTabNow`, where every file close
  ends, the R85b discard too), newest first, read from disk at the caret clamped (a discarded
  edit is never part of it). A deleted one is skipped with one line and the next reopened. A
  press while one is still reading waits for it (no supersession). The side is kept; job A
  opens every file in the left side, so that is where they reopen.
- **Doubt**: one history per window; with splits it may want one per side.
- The place left is recorded before anything changes sides: `switchTo` and reopen call `leave`
  before `kside` moves, then work quietly. Reopen puts the file back as a new tab of the side it
  closed from, whatever that side shows now, with the keys on the file; that side gone, the
  first. A closed file's places let go of its view (`vtab`) as well as its buffer.
- Agent flood (manager's ruling, 2026-11-24): host and agent Opens (`showAt`: Open,
  Opening.Show) with no key, click or scroll of the person's between them (`w.touches`) are one
  step: only the first records the place left, the person's, so one back after an agent's run
  returns there (`hostLeave`, TestNavAgentFlood: 50 Opens, one press). The person's own jumps,
  follow among them (`showLines`), record as before.

- **cmd-enter submits in the comment box** (the front's ruling 2026-11-24, overturning the
  keys-fix review's): inside the box cmd-enter adds the comment and sends, in every preset and
  standalone, as VS Code's comment widget and commit box and JetBrains' commit box submit on it;
  ctrl-alt-enter (batch.send) does too; the box's hint names cmd-enter; cmd-shift-enter does
  nothing there. Outside the box nothing changed: cmd-enter / cmd-shift-enter are the text's
  insert-line keys, send is ctrl-alt-enter. The reviewer's TestZZRevFixCmdEnterInBoxIsNotSend is
  superseded by the front's ruling 2026-11-24, cmd-enter submits in the box: that function
  was deleted from ui/zz_rev_fix_box_test.go, the rest of the file left as it was.
- **The key that closed a box is held** (rev-keys-box, 2026-11-24): `enterHeld` covered plain
  enter only; it now holds whichever key closed the comment box or a slot (enter, cmd-enter,
  the send key, esc, a command's key that parks the box): that key does nothing outside the
  boxes until another key, typed text, a pointer press, focus moving, or its key-up. No time
  window (R85b). A host that keeps cmd-enter sees the live send key in the box's hint instead.
- **Fix round 4 (independent review)**: the safety net is one function, `keepShown` (buffers.go):
  unsaved text (or a save owed) that would be shown in no open tab becomes a file tab, said.
  `release` calls it for every hold let go without a prompt, also while a hidden holder (the
  closed review's buffers) still holds the document: a results tab refreshed (an identical
  search, kgz show replacing excerpts, a fresh lookup replacing its list) or closed, the review's
  items dropped by cmd-R, a file tab or comment box gone. Discard reloads the document from disk
  when a hidden holder keeps it (`release(…, discard)`), so "discard discards" holds everywhere.
  One predicate of text not on disk, `unsaved` = modified or a save that did not land
  (`SaveFailure`): `UnsavedNow` (Sleep, Close's at-risk), `Dirty` (Close's saves, the host's
  state), `keepShown`. A prompt (cmd-Q's list, a tab's or a list's close) narrows it by the save
  under way for this very text, which the close waits for (`unwritten` = unsaved and
  `Document.Unwritten`, R73.1). Sleep refuses during a save, as before.
  One predicate of unsaved text, `unsaved` = `Document.Unwritten` (a save that did not land
  counts; one under way for this text does not): cmd-Q's list, a tab's and a list's close,
  `UnsavedNow` (Sleep, Close's at-risk) and `Dirty` (Close's saves, the host's state).

## Results to the other side (job E of "everything is a tab", tabs-e, 2026-11-24)

- **Who counts as asking from code**: a lookup with several answers (cmd-B, cmd-click, find
  references and the other LookKinds: one path, `definition` → `defLanded`) and the search box
  (cmd-shift-F: its Show carries "asked" in its context, `askedIn`, read by
  `Control.Show`). kgz show, kgz def/refs/search --show (Control.Show from a program) and
  OpenMultibuffer are not: they open where job D puts them (`resultsSide`).
- **The reader's side** (manager's ruling (c), fix round 1) is the side with the keys when the
  answer lands, not when it was asked (`readerNow`, the one function): a click into the other side
  while a lookup is pending (R72 lets it land) puts the list beside where he now reads. If the
  keys are in a results tab then, see "asked in results".
- **Placement**: a new results tab goes to the other side from the reader's, joining whatever is
  there (results, the review, files); with one side, `newSide` makes it (right if both halves keep
  80 columns of the code face, else below: job D's one rule; tabse_size_test scales the shaper
  with the size) and what was painted is forgotten (R84: laid out anew, as a move). The same
  question again (job A's identity: who asked + title) shows its tab where it is; if that is the
  reader's side, the tab MOVES to the other side (`carry`: same tab, its folds and place) and is
  shown there (ruling (b): the side read never changes; tabsa_test's search-again-from-the-review
  changed for it). The refresh itself is job A's (a lookup's is fresh: a new multibuffer).
- **Fix round 2 (independent review)**: ruling (b) holds on every ask path, asked in results too: an ask
  has one target side (the other side from the reader's, or the results' side when asked in
  results) and an existing tab of that identity anywhere else is carried there (`carry`), so it
  never stays over the code read. Back after results opened from a slot (search from the review)
  returns to the tab with the keys: nav's `here()` records the side with the keys for a slot, not
  its role's side (the review's search box lays out over the file's side); only the comment box
  maps its role. Reopen (`reopenTab`) records the place left before it moves the keys (keys-nav2's fix).
- **Asked in results** (a lookup in an excerpt, a search with the keys in a results tab): the new
  tab joins that results tab's side, asked from where it was asked (its `readerSide`; a kgz show
  tab's: not asked). The literal "other side" ping-pongs results between sides and covers the code
  with a second results side (ruling (a)).
- **Recorded on every ask**: each ask or refresh sets the tab's `from` to that ask's reader's side,
  so enter and esc go to the latest asker's side.
- **Keys**: `openResultsFrom` gives the keys to the results' side (`focusSide`), not to the list
  role (`setFocus(paneRight)` gave them to the reader's side when that showed a list, e.g. a lookup
  from an excerpt).
- **Remembered**: `mbPane.from` (the side asked from) and `asked`, set at each ask, kept across a
  fresh refresh, renumbered by `roles` like `reviewAt` (gone: `noSide`).
  `readerSide`: from if there, else the side that is not the results', else the one side. Not
  saved (results are not saved).
- **Enter** (cmd-alt-right, a head's double-click, a read-only copy's Open cell; `showFrom`): asked
  results show the file in the reader's side: its view there, else a new tab there (`openTabIn`;
  `showIn` now opens a new tab in the side it was given), else, when the file is a tab only in
  the results' side, a second view in the reader's side (`secondView`: the one other place a
  second view is made). Back (cmd-alt-left) shows the results tab again, keys there. Undo's
  enter-in-place (`mbEnterHere`) unchanged.
- **Return**: esc in asked results with nothing else to do (no composition, selection, pending
  open: `escTaken`, `cancelPending` first) gives the keys to the reader's side (frame.go);
  cmd-alt-\ does as it does. Narrow (one side at a time): the results' side is the one shown; esc
  or cmd-alt-\ shows the reader's side again as it was.
- **R72 unchanged**: a lookup the person moved on from by key opens nothing anywhere (the check is
  before `defLanded`). A press elsewhere while pending (allowed by R72) moves the reader (ruling (c)).

- **What is open over a side follows it (fix round 4, the front's rule)**: `roles` (every change
  of sides, tabs or keys) ends in `overSides`, the one place: the crumbs' or outline's dropdown
  closes the moment the file header it belongs to is another side's or another view's; the input
  slot and the close prompt are renumbered with their side (`input.at`, `input.from`) and, their
  side gone, laid over the side with the keys (`slotSide`); the comment box is parked when its
  view is not shown (`hostComposer`). Swept by TestTabsDSlotsFollowTheirSide (6 slot kinds x 4
  layouts x keys either side x the other side goes / the keys switch sides) and
  TestTabsDDropdownFollowsItsSide (which fails with `overSides` off).



## Line commands' keys (keys-lines, 2026-11-24)

- **Bound per preset** (view/presets.go, add lists): JetBrains alt-shift-up/down move,
  cmd-D duplicate, cmd-backspace delete line, shift-enter / cmd-alt-enter insert line below /
  above (cmd-D, cmd-backspace, shift-enter left `jbDead`). VS Code (and standalone, which is
  its table since keys-fix): alt-up/down move, alt-shift-down/up copy, cmd-shift-K delete,
  cmd-enter / cmd-shift-enter insert below / above (`view.VSCodeLineKeysAfterRekey`, the keys
  keys-fix freed, appended at its rebase).
- **Bindable** (`textBindable`): all eight ids; a host may move or drop them.
- **The comment box is multi-line**: the line commands act in it as in any text (JetBrains does
  in its commit message box). Reviewer test `TestZZRevLinesCommentBoxKeys`: its assertions on the
  box's text were deleted, superseded by the manager's ruling: the comment box is multi-line.
  Its check that a key in the box never writes the file stays.
  Its key to open the box was respelt cmd-alt-C to ctrl-alt-C (manager's ruling: keys-fix moved
  comment.add); nothing else in it changed.
- **The input slot** binds none of them (`inputSource` drops `view.LineCommands`): one line.
  The comment box keeps them (its own lines); its shift-enter stays a new line, and enter /
  cmd-enter stay the box's (frame.go runs them before the layer).
- **Doubt**: `textKeyIn` holds shift-enter essential in every table, so a JetBrains host that
  re-Binds edit.insertLineBelow onto shift-enter (its own default) is refused.

## A key held after a surface (keys-held, 2026-11-24; replaces keys-lines2's)

- **The record is the physical key** (`heldKeyEvent`, frame.go; `samePhysical`: key and rune,
  base key, modifiers aside), made at the one place every key passes, after `heard` and before
  the menu. Every key pressed while a surface that takes the keys is up (`keySurface`: comment
  box, input slot and its results, close prompt, right-click menu, breadcrumb dropdown, Keys tab
  with the keys) is recorded; once none is up, that physical key does nothing until a different
  key goes down, its own key-up (key and rune compared), typed text, a press or focus change.
  Cmd let go before enter (the repeats then plain), the menu's enter, a dropdown's or the Keys
  tab's esc: all held (reviewer tests `zz_rev_held_*`).
- **Cost**: a second press of the same key with no key-up between (macOS sends none for a cmd
  chord) does nothing; another key, a click or typed text first. `TestMenuCloseKeyAndThePrompt`
  now lets cmd-W go before the press that asks.
- **The script driver lets every key go** (`Driver.stroke`): a person pressing once. The demo's
  enter then ctrl-alt-enter (one physical key) needed it. So does embed's test surface (`fakeSurface.stroke`): ev12's
  enter then ctrl-alt-enter hung `TestG84AttackBetweenGestureAndDeliver` without it.
- `TestZZRev9CmdEnterClosingABoxEatsTheNextEnter` (reviewer): superseded by the physical-key
  hold rule 2026-11-24 (manager's ruling): its shift-enter then plain enter with no key-up between
  is a held key repeating; a real keyboard sends enter's key-up first. Deleted; its version with
  the key-up is `TestHeldShiftEnterThenKeyUpThenEnterTypes`.
- **Input-method text after its box closed** (reviewer, `zz_hyd_held_ime_test.go`): every
  box's close goes through one `handOver` (find.go; the comment box skipped it): the next text's
  editor drops the late commit of the box's composition, and the workspace keeps that range
  (`lostIME`) so the commit is no key of the person's: it goes nowhere, never ends the hold, and
  a line says so when it holds more than blanks. A press forgets the range.

- **One rule, one record** (frame.go, find.go): every key pressed while a box (the input slot or
  the comment box) is open is recorded (`enterHeld`, `heldKey`); once no box is open, that same
  key does nothing until another key, typed text, a press, focus change or its key-up. No list of
  closing keys and no modifier test: JetBrains' shift-enter submitting search (whose box closes
  when its results land) had leaked into the file as insert line below (reviewer,
  `zz_neon_lines_boxheld_test.go`).
## Find where it meets other features (nb-find, review rows 8 and 24, 2026-11-24)

- **A match in a folded file opens the fold** (not skipped): one rule with `mbReveal`, and a
  match is never hidden without a word. The caret goes there at once: `List.EditorOf` gives an
  editor to an item opened since the last frame (the mirror of `foldedSince`), so esc and typing
  before the next frame land on the match. cmd-K still waits for a frame to paint it (R90(2)).
- **Wrap words** are said only when the step passed an end: cmd-shift-G with the box closed goes
  to the last match before the caret, and says "wrapped to bottom" only when there is none.
- **A pending reveal ends** when find closes without keeping (a press, another box, its tab gone)
  and when the caret moves (view: `Editor.touched`, a press in a `List`).
- **Keys tab**: a command from a box that is over the Keys tab acts as from the tab (`keysUnder`):
  find, go to line and steps refuse with the tab's sentence and never reach the file behind it.
- **Comment box note** runs after both sides are painted (the file may be in side two).
- **Quick open and go to line take one line from a paste**: the first non-empty line, breaks
  (LF, CRLF, lone CR) dropped (`firstLine`). Not "strip": two pasted paths would run into one
  name. Find keeps newlines (a multi-line query is a real search); search is not changed.
- **"refreshing…"**: every answer of the file list asks for a repaint, including "nothing newer"
  and an error.
- **"press again" is true** (fix round 1, manager): codeMoved's refusal sets `Workspace.again`;
  the next cmd-K, and only it, lifts the hold and is checked against the painted frame anew (so
  it refuses at most until a frame shows the lines, never a loop). Typed words stay held. Any
  other command, a press, or someone else's move to no pane ends `again`. A find step is the
  person's caret move: it ends the hold and the list's off-code flag (R84 amendment).
- **A current match an edit took**: `finding.was` keeps where it was; the next step goes to the
  first match after that place (previous: the last before), not one past it.

## Replace in the file (keys-replace, 2026-11-24)

- **One slot, a second line** (`replace.go`): `find.replace` opens find (or adds to the open find)
  a replace line under the find line; the slot is two rows high (`inputHeight`). `input.ed`/`doc`
  stay "the line with the keys" so every reader of the slot (text input, pointer, HandOver, undo
  in the box) is unchanged; `other` is the line without them, `onRepl` says which is which, and
  `query()`/`replText()` read the lines by role. Tab moves between the lines; a press on the other
  line gives it the keys; cmd-F gives the find line the keys. The keys go to the replace line when
  find has text, else to find. The replacement is kept for the session (`lastRepl`) as find's query.
- **Enter in the replace line** replaces the current match only if the latest frame painted its
  line as it is (`view.Editor.Replace` with `Seen`, which is `SeenAsIs`); otherwise it selects and
  shows the match (Editor.Jump via selectMatch) and the next enter replaces. So key repeat before
  a frame replaces at most the matches the person saw. After a replace the current is the first
  match after the replacement, so a replacement that holds the query is not replaced again until
  find comes round ("wrapped to top").
- **Replace all**: cmd-alt-enter in the replace line (VS Code's `editor.action.replaceAll`;
  JetBrains has no keymap action for it, only its button) or a click on "replace all" ("all" when
  narrow). One `Editor.Replace` per file: one change set, one undo group (R52, R60 N1); the box says
  "replaced 12" (multibuffer: "replaced 12 in 3 files") until the next move or query edit.
- **Every edit is the person's edit through the file's editor** (`commit`): read-only, `Locked`,
  the refused-comment guard refuse with the words typing gets; comment anchors and drafts follow
  the change set as they follow typing (R84: a range not overlapped keeps its place; an overlapped
  one ends as typing over it does). The base revision must be the one find matched on; an agent's
  edit between (or one landing under the edits during the apply: the R39 carry-over is off for a
  replace) makes it stale, and find runs again and replaces what is there now (5 tries, then "press
  again"). Line breaks in the query or the replacement are refused in one sentence: no match then
  spans or splits a line break (CRLF included).
- **Multibuffer**: only matches inside the excerpts' shown lines (find's parts); a folded excerpt's
  are left and said. Two excerpts of one file are one group, made through one of their editors
  with the window check off (`ReplaceOpts.Shown`: every edit lies in a shown excerpt). The review
  pane refuses ("replace works in files and multibuffers: open the file to replace in it").
- **Keys** on this base: VS Code cmd-alt-F. Standalone cmd-alt-F is the fold toggle and JetBrains'
  cmd-R is `review.reload` here, so neither has a key until keys-fix frees them (one string each).
- **Cost** (10 MB, 218k matches): ~130 ms CPU, ~200 ms wall under load ~40. Needed two shared
  changes: `change.Set.Apply` builds the text in one pass from 4096 edits (`applyWhole`), and the
  editor's line caches and row tree place many edits' points in one pass (`view.editPoints`).
- **Not built**: replace across files (search's results): would reuse this replace over a
  multibuffer of every hit's excerpt (the search multibuffer already holds the matches), plus a
  confirmation of the file count. Regex and capture groups: find has no regex.
- **Fix round 2** (2026-11-24): replace all (cmd-alt-enter) works from either line. A match wider
  than the pane counts as seen once its start and as much as fits were painted (`SeenRange`);
  the show press puts its start in view. The front narrowed the budget (200 ms for files whose
  lines are under 1 MB; up to 2 s with "replacing…" past that), but the one-line 10 MB file now
  also runs under 200 ms (long-line layout relaid, Trim in one pass), so no "replacing…" state was
  built and TestZZRev2ReplaceOneLineBigInTime runs, not skipped.
- **TestZZRev2ReplaceOneLineBigInTime is skipped by name** (`zz_skips_test.go`, the file kept
  byte-identical): superseded by the front's narrower promise 2026-11-24 (200 ms for files whose
  lines are under 1 MB; a longer line up to 2 s). Measured on one 10 MB line: replace all ~70-110
  ms, its undo ~150-215 ms (load 14), so no "replacing…" state was built: nothing comes near 2 s.
  Keys typed during it queue on the UI goroutine and apply after, to the new text.
  `TestReplaceOneLongLineWithinTwoSeconds` holds the 2 s promise.

## Lines from outside into an unsaved file (nb-unsaved-line, front's ruling 2026-11-24)

- kgz open, kgz show (one reference) and a host's Open (Workspace.Open, embed Open/Reveal: all
  through `showAt`) at lines of a file whose buffer has unsaved edits open it, never refused,
  with the caret on the buffer's lines as numbered, and one line in the strip:
  "PATH has unsaved edits: line N is counted in what you see, the sender counted on disk"
  ("lines N-M are" for a range; past the buffer's end the caret is on its last line and the
  line says so). Control.Show puts the same line in the reply's Note, which dt prints. No
  mapping of disk lines (R74). `unsavedLines` is the one place the sentence is made.
- "Unsaved" is `Document.Modified`: the buffer differs from the file, whoever made it. A change
  on disk with no edits of the person's reloads and is clean; undo back to the file is clean.
- For an unsaved file the disk's line count neither refuses nor cuts the lines
  (`Control.bufferLines`); the landing clamps to the buffer. If the file went clean between
  resolve and the landing, past its end is refused as resolve would.
- Not changed: a one-hit search into an unsaved file is refused (R74, unsavedHit), checked before
  this. Several references (a results list) carry each disk line's text into the buffer
  (`kgz show a.go:3 b.go:1` shows the line that was the disk's 3) under a header "lines 3-3" in
  disk numbers, with no sentence; the sentence would not be true there (what is shown is the
  disk's line, not the buffer's line 3).



## Folded heads and pending selections (nb-review, 2026-11-24, review rows 17 and 18)

- A folded head's "N lines" is counted in `reviewcomp.Snapshot.Item`, at read time, over the rows
  under it as they show now (as its mark control already was): edits, undo and redo in the file's
  tab move it before the next frame, without a rebuild. The stored head holds an empty cell.
- `view.List.applyPend` keeps a pending selection (Restore, Carry) only before the first frame. An
  item that has no editor then (folded, not text) drops it: before, back to a folded item armed
  a selection that a later unfold installed, taking the caret out of another item.
- Reading kept: a plain press on a folded head opens it (R69, TestZZNeonNavBackFoldedHeaderPress
  requires it); a plain press on an open head folds nothing; only the chevron folds.
- (try-fixes manager, via nb-review) A whole-line selection ending in a tab or a dotted blank that hangs past the edge can never be seen whole in wrap mode (view.Editor.rowHang), so cmd-K on it refuses ("select the part…"); selecting less, or widening the pane, works, so it is not a loop. Measured cheaply: of this repo's 418k tracked text lines, 42 have trailing blanks and none hangs at 100 columns (character-wrap estimate, tab = 4).
- **After an entry that puts text back, the Book is read again** (b-ghost, 2026-11-24): the
  workspace carries comment ranges by position between Book reads (bookview `stamp`), which
  cannot see a comment come back with an undo, redo or moved line. `noticeRestores` (in poll)
  calls `bookChanged` when an open buffer has a new entry with `Restores`; every other edit
  still costs the list nothing.
- **An empty line's comment is placed only on an empty line** (b-ghost fix round 1): carried by
  position, its point would stay on the next line once its line is gone; `place` asks what the
  Book's `lost` asks.


## Simpler opens (R96, simple-opens, 2026-11-24)

The promise, in four sentences (workspace.go, "the order of opens"): one read per path; every
asked file becomes a tab in asked order; a file is shown when it lands unless something newer is
already on screen; a late file never takes the screen or the keys from what he is using. No
timer, no turns: no request waits for another, none is superseded.

- **State kept, with lifetimes.**
  - `w.flights` (per path, mu): from the first request for an unread file to its landing,
    failure, the last requester's cancel, or Close. `flight.tabs` (asked numbers of the
    requesters whose file becomes a tab; a lookup claims none) replaces the adopted/not map.
  - `place` (per request): its asked number `n`, `used` (w.used when asked), its context
    (cancelled when it ends, with why: nil shown, `errBackground`, `errGivenBack`,
    `ErrCancelled`, `errClosed`), `f` (its read, while it reads), `note`, `name`, and a
    lookup's `look`/`lands` (R72). From the asking to its end.
  - `w.pending` (mu): the requests not ended yet, by asked number: for re-saying the newest note
    (`sayPending`), esc, `letGo`. Close empties it.
  - `w.onScreen` (UI goroutine): the asked number of what is on screen: the request that showed
    it (`shown`), or a fresh number when anything else showed a file (`otherShown`, from
    `showIn` outside a request: a tab clicked, a jump, back). Lives with the workspace.
  - `w.used` (atomic, written on the UI goroutine): the person's uses of the screen: a key or
    paste or text that reached a pane (after the drop of `opening.go`, excluding `paneInput`
    boxes such as Quick Open, Find, Go to line), the keys moved to another
    tab or side (`keysMoved`, not inside a request's own landing). Lives with the workspace.
  - Kept as they were: `inBg` (ctrl-alt-shift-O), `inRequest`/`reqAt` (`asRequest`: a shown
    file's tab at its request's place), `noteOwner`, `dropFor`, `defAt`, `touches` (other users:
    the multibuffer's placement, the session layout, back's host runs).
- **The decision** (`arrive` → `toBackground`): at the landing, a request is a tab only when
  `p.n < w.onScreen` or `w.used != p.used` (a lookup: `lookAway`, R72) or the close prompt is
  up; else shown. A tab-only landing whose file is already on screen (an older request for the
  file a newer one showed) changes nothing: the newest request's lines stand.
  Kept (t3/kept-not-background, 2026-12-13): "on screen" is `inFront`, the file's tab is the tab
  its side shows on a side the window shows (one pane: the side with the keys), checked after
  the landing's own `openTabAt`, so NewEmpty's first file shown by that open counts. Then
  `toBackground` returns (late, front=true), nothing goes to the background, nothing is said;
  `Opening.Kept` reports it and `Opening.Background` keeps meaning late (the tour's late line
  reads it). A file behind the review, results or Keys tab in one pane is not in front: it takes
  the background path. Before, `w.cur.path == name` stood for this, and a host was told
  Background with a ctrl-alt-shift-O that did nothing. A file not on disk
  is never a tab by landing (be-flake ruling 1): only a shown one is; a tab-only landing of one
  is let go, and an `Opening.Show` of it fails ("not on disk").
- **Removed** (state and goroutines): `places` (replaced by `pending`), the `turns` channel,
  `stallAfter`/`stallBound` and each place's stall `time.AfterFunc` goroutine, `place.at`,
  `ready`, `park`, `yielded`, `yieldAt`, `moved`, `host`, `req`/`showReq`, `w.showing`; the
  functions `turnOf`, `turn`, `bumpTurns`, `stalled`, `stalledLocked`, `readyLocked`, `nextTurn`,
  `when`, `shownBut`, `supersede`, `adopt`, `claimRead`, `resetShowing`, `endPlaces`,
  `placeErr`, `openThenAs`, `Opening.Wait`; the API `ErrSuperseded`, `ErrWaiting`, and
  `wire.CodeSuperseded`/`ErrSuperseded` (an esc-cancelled Show answers the new
  `wire.CodeCancelled`, final). The retry loops on `ErrWaiting` in `Control.Show` and embed's
  open goroutine are gone: one `Show` per request.
- **Special cases removed**: a newer request holding an older ready one; the 1 s bound that let
  it through; the "yield" bookkeeping that decided no-yank only after a stall; a superseded
  host request's claim taken over by the workspace (every request keeps its own claim now); the
  person's superseded opens never becoming tabs (they are tabs now, as the host's); a newer file
  shown cancelling a follow's Stat or a host Open's check (only esc and Close end a request).
- **Changes a person sees**: an older file that lands while a newer read is still under way is
  shown at once (the newer replaces it when it lands, unless he used the screen meanwhile); a
  host or person open that lands after he typed into, pasted into, or switched away from what
  he was using is a tab with "X ready" instead of a yank (before: only after a stall); the
  person's own overtaken opens are tabs; a failed read is said even when newer opens are
  pending.
- **Neighbours checked**: R72 (lookups keep `lookLands`/`lookAway`; a newer file shown by a
  request drops an older pending lookup, `otherShown` drops it unless asked in the tab shown
  again; `asRequest` still records `look.under`), R82/R88 tab order (`flight.tabs` earliest,
  `openTabAt`), esc and the "(esc cancels)" note, R59a (a failed read installs nothing; a reopen
  reads again), quick open/crumbs/follow/reopen (`openThen`, `openAt`), control/`kgz open`
  (`Place`/`For`/`Load`/`Show`, `ViewInfo.Background`), HandOver and the held-key record
  untouched, goid() untouched.
- **Doubt**: "used the screen" counts keys, pastes and text that reached a pane and moves of the
  keys; a pointer press or drag in the same file and a scroll do not (R96's words: typed,
  edited, switched). A selection made by mouse while a host open reads is therefore yanked
  from when the open lands; R90's painted-frame rule still keeps cmd-K off unpainted lines.
- **Doubt**: a request whose read hangs stays pending until esc or Close (nothing else ends it):
  its note is said again whenever the strip is empty after another request ends.
- **The person's drop ends when another file takes the screen** (`shown`, `otherShown` clear
  `dropFor`): with nothing superseded, the person's own open stays pending after a host's open
  is shown over the file left, and its drop would have eaten keys meant for the host's file
  (found by `opening_test` `TestOpeningDropEndsWithTheOpen/host open`).
- Tests RETIRED (t.Skip "retired by R96"): `slowload5_test` `TestSlowLoadNewerWithinBoundHoldsOlder`
  (turns, bound), `withdraw_test` `TestWithdrawLandedOlderOpenIsShownThen` (an older read waited
  for a newer pending request) and `TestWithdrawOlderOpeningWaitsForItsTurn` (`Opening.Wait`,
  `ErrWaiting`), `r74_test` `TestR74EveryEventBeforeTheLanding`'s "after the answer" phase only
  (its gap was the answer waiting for its turn behind a newer request; the read gap stays in
  `TestR74WhileTheTargetIsRead`, the "after the question" phase stays), `zz_revflake_test`
  `TestZZRevFlakeFollowSupersededDuringCheckIsATabToo` (R96 promise 2: a follow overtaken during
  its read becomes a tab in asked order), `zz_slowloadreview4_test`
  `TestZZSlowLoadReview4CloseReleasesAShowWaitingBehindAHungRead` (no turns: an older Show never
  waits behind a newer pending open).
- Tests REWRITTEN (scenario kept, expected outcome changed only where R96 changes it):
  `slowload5` `StalledFollowLetsOlderShowThenWins` (no bound: shown at once, the follow still
  wins), `EscCancelsControlShow` (`wire.ErrCancelled`), `CommentOnShownFileSupersedesNothing`
  (wording); `slowload6` `lateShow` set-up, `LateShowAfterUseIsBackground`,
  `LateOpenOfTheKeysAfterUseIsBackground` (no stall knob; no-yank kept); `openorder_test`
  `KeysThenControl` (the older lands shown, the newer over it, strip in asked order) and
  `ControlShowSupersededReturns` → `TestControlShowOvertakenIsATab` (ok, Background, at its
  place); `tabs_arrival` `TestTabsSupersededHostOpeningByPhase` check/read/loaded (Load ok, Show
  Background, same tab order); `withdraw_test` `FailedFollowKeepsThePersonsOpen` (`pending`);
  `definition_test` `TestDefinitionStalledIsNotBackgroundedByTheHand` and `r74_test` (no stall
  knob, same R72 outcomes); `impl_test`, `load_test` `landed` (no `showing`); `load_test`
  `TestLoadSlowReadKeepsTheWindowRunning` (R96 changes the outcome: typed in a.go while b.go
  read, so b.go lands as a tab with "ready"; the ready key shows it at line 2); `opening_test`
  `TestOpeningDropEndsWithTheOpen/host open` (the person's open is released after c.go shows:
  it lands as a tab only; typing reaches c.go); `tabs_arrival` `TestTabsSupersededFollowLoadedIsNoTab`
  (R96 promise 2: the person's follow is a tab before c.go, c.go shown). Reviewer tests:
  `zz_rev2flake` `PersonNewestReopenLostToLetGo`, `MixedPersonHostOrderSwaps` (no stall knob,
  same outcome), `MissingFileOpeningSupersededDuringRead` (calls Show; still no tab);
  `zz_revmap_turn` `MappedThenWaitsItsTurn` (nothing waits a turn: the mapped line lands at once
  and the merge after it moves the selection; outcome unchanged); `zz_slowloadreview2`
  `FollowLosesToAnOlderOpen` (no `showing`), `SupersededShowIsNotBusy` (R96 changes the outcome:
  ok in the background); `zz_slowloadreview5` `LateNewerDoesNotYank…` (no stall knob, same
  outcome); `zz_goto2c_test` `TestZZGoto2cReplayedOpenThenTextLandsInFileLeft` (captures `said`
  right after typing `"x"` because `b.go` landing in background later says `"b.go ready"`);
  `zz_revcalib_pending` (already skipped; knob removed).
- New: `r96_test.go`, the brief's attacks: a hung first read holds nothing (host and dt), older
  lands while newer reads (both orders), typed-then-late is background with every key in the
  file used, same path twice is one read with the newest lines, a clicked tab keeps the screen,
  a failed read says so and holds nothing and reopens (R59a), keys during the person's own open
  are dropped and the file still shows (a host open drops nothing), Close with three reads in
  flight ends every Load and every read goroutine, a non-ASCII path through dt, a repeat press.
- **Fix round 1 (simple-opens-fix1, 2026-11-24)**:
  - `toBackground` no longer exempts `here && !older`: a late-landing open for the file already on
    screen still goes to background when `w.used != p.used` (person typed or moved focus) or when
    the close prompt is up, keeping caret, focus and close prompt untouched.
  - `Opening.Show` sets `o.bg.Store(true)` whenever `toBackground` returns true (reflecting
    whether THIS request was backgrounded, not `w.cur.path != o.name`), so older duplicate-path
    `Control.Show` and `embed.Open` requests report `Background: true`, publish no stale `EvFocus`
    or strip overwrite, and do not call `e.Focus()`.
  - `bgOpen` records `n uint64` (`p.n`): when multiple opens for the same path land in background,
    `w.inBg` keeps the newest request's target lines (`p.n >= w.inBg.n`).
  - `cancelPending` falls back to the newest pending request with `q.note != ""` in `w.pending`
    when `w.noteOwner` is nil (e.g. after a previous `esc` put `"cancelled: …"` in the strip),
    so successive `esc` presses cancel earlier hung opens.
  - `NewContext` accepts a context that cancels the initial file read in `New`; `Opening.PlaceInitial`
    lets `embed`'s `placeEarly` assign the initial tab's asked order before the workspace is published.
- **Fix round 2 (simple-opens-fix2, 2026-11-24)**:
  - `w.bgByPath` (`map[string]bgOpen`, UI goroutine) keeps each backgrounded file's newest target
    (ordered by `p.n`) independently so a second backgrounded file never drops the first's target
    and an older duplicate never reverts a newer target. `w.inBg` continues to point to the newest
    announced entry for `CmdShowBackground`. Entries are deleted via `clearBg(path)` when the file
    is shown (`showIn`, `showBg`), its tab is closed (`closeTabNow`), or its tab is released
    (`sweep`).
  - `toBackground` checks `w.comp != nil` (alongside `w.prompt() != nil`): an open comment box
    protects the screen from late-landing opens (same-file or other-file) even before the first
    character is typed, while opening and immediately cancelling with `esc` still does not mark
    `w.used`.
- **Fix round 3 (simple-opens-fix3, 2026-11-24)**:
  - **Single input/dispatch boundary (`ui/frame.go`, `ui/keymap.go`)**: `w.useScreen()` runs at
    the single stroke dispatch boundary before `w.key` (for non-modifier, non-`esc`, non-`paneInput`,
    non-input-opening strokes when not dropping for the person's own open) and in `w.Run` (for
    non-input-opening commands), so every workspace command (review commands, comment, save, etc.)
    advances `w.used` automatically without per-command call sites and without self-backgrounding
    opens started inside `w.key`.
  - **`toBackground` (`ui/workspace.go`)**: protects active comment boxes (`w.comp != nil`) and
    active input boxes (`w.inp != nil`: Find, Quick Open, Go to line, Search, Replace) only for
    non-lookup opens (`p.look == nil`), keeping R72's lookup-landing rule intact (e.g. a mouse
    definition landing over a draft box). `clearBg` falls back to the newest remaining entry in
    `w.bgByPath`; `closeTabNow` applies a neighbour's `bgByPath` entry when switching to it.
  - **`Control.Show` (`ui/control.go`)**: populates `info.Note` with `unsavedLines` before the
    `o.Background()` early break, so backgrounded `kgz open` replies still carry the unsaved-lines
    note without overwriting the strip or publishing `EvFocus`.
  - R96 amendment (front, 2026-11-24): esc cancels pending disk reads (when 'opening X' is shown);
    a hung Stat before the read starts is not cancellable by esc (it ends on ctx/Close).
- **Fix round 4 (simple-opens-fix4, 2026-11-24)**:
  - **Pointer press & scroll (`ui/frame.go`)**: `w.useScreen()` runs on `port.ScrollEvent` and
    `port.PointerEvent` (`PointerPress`) before `w.pointer(h, e)`, so clicks and scrolls protect
    the screen from late-landing opens without self-backgrounding opens started inside `w.pointer`.
  - **Single command dispatch (`ui/keymap.go`, `ui/frame.go`)**: `if !isNoUseCmd(id) { w.useScreen() }`
    lives in `w.run(h, id)` (called by `w.key`, `inputKey`, `openKey`, and `w.Run`), so workspace
    commands advance `w.used` even when closing an input box or while `w.dropFor != nil`;
    non-command keys reaching a pane still call `w.useScreen()` in `ui/frame.go`.
  - **`toBackground` (`ui/workspace.go`)**: removed the `w.dropFor` exemption so `p.look == nil && (w.comp != nil || w.inp != nil)` protects an active input box even when the person's own earlier open lands.
- **Land fix (simple-opens-land2, 2026-11-25)**:
  - **`toBackground` (`ui/workspace.go`, `ui/find.go`, `ui/comments.go`)**: `input` and `composer`
    record `openedAt = w.askedOrder()` when created. `toBackground` backgrounds a non-lookup open
    for an open box only when `p.n <= openedAt` (asked *before* the box opened), never for opens
    asked *after* the box is already open (e.g. one-hit search jumps or host `Open` closing
    Find/Quick Open/Go to line/Comment). Keeping box-openers in `isNoUseCmd` preserves
    `TestSlowLoadCommentOnShownFileSupersedesNothing` (cmd-K then esc) and
    `TestZZGoto2cReplayedOpenOrderAcrossHolders` (cmd-P while a read is in flight).
    The close prompt (`w.prompt() != nil`) still protects the screen and sets `c.hostBg = true`
    (required by `TestZZRev5HostOpenOverTabPromptThenD`, `TestZZRev1UlBackgroundThenShown`, and
    `TestZZRevR96NoYankSameFileAfterScreenUse/close_prompt_up`).
  - **`isNoUseCmd` (`ui/keymap.go`)**: added `CmdTabReopen` so two quick `cmd-shift-T` presses do
    not background the first reopen (`TestReopenAfterDiscard`).
  - **Test updated for R96**: `TestZZNbUnsavedLineWhileClosePrompt` (`ui/zz_nb_unsaved_line_test.go`)
    updated to expect `v.Background == true`, caret unchanged under the close prompt, and
    `v.Note == ulSentence(...)` (matching R96 promise 4 and
    `TestZZRevR96NoYankSameFileAfterScreenUse/close_prompt_up`).
## The close modal (R95, keys-modal, 2026-11-24; replaces R85b's one-line prompt)

One modal for every not-clean document of a close: "Save all, Discard all, Cancel". The seam,
the requests and the one save and discard are h13's (`closemodal.go`: OpenCloseModal,
CloseModalOpen, CloseWhy, Outcome, SaveDocs, DiscardDocs); the drawing and the input are
`modal.go`; the standalone close paths are `closing.go`.

- Who opens it: MayClose (the window's button, cmd-Q, the Dock's Quit) when a document's close
  state Asks(); its Save all or Discard all quits (Config.Quit) once, and later closes are let
  through (`quitting`). A tab's close (cmd-W, ×, the menu, CloseFile) when its document is not
  clean and no other tab shows it; a results tab's or the review's close for the documents only it
  shows (`askTabClose`); the close happens once the answer made them clean. A close while it is up
  joins it (CloseFile says errAsking). SIGTERM and logout ask nothing; kgz -bare keeps its sentence.
- What it shows: each listed document not clean now, its state read from view.CloseState at every
  frame (deleted on disk, changed on disk, unsaved, save in doubt, saving, discarding, loading from
  disk); one or two by name, more counted by state; why a Save all left a file. Agent edits and
  disk events update the list and never auto-answer the modal.
- It takes every event but a focus change (`modalEvent`, before the menu), typed text, the input
  method (`textRouter.ed` nil), commands (Run), a paste. Nothing behind it is touched when it
  opens (the comment box stays), so Cancel finds the keys where they were (h13's setFocus on
  Cancel removed, the harness manager agreeing).
- Keys: enter and cmd-S Save all (in every preset; outside the modal JetBrains' cmd-S saves the
  shown file only), cmd-D Discard all, esc Cancel. A click answers on a button pressed and let go
  on it (primary, one click).
- The held-key record is still one (`heldKey`, frame.go): `keyDown` (the last key not let go:
  ended by its key-up, another key, a press, typed text, a focus change) and `modalHeld` (it was
  down when the modal opened or took a key): such a key never answers it; let go, or another key
  first.
- A Save all or Discard all under way is Busy().

Deleted (unreachable with the modal): the prompt in the input slot (inputClose, `closing` and
its fields, promptParts/Savable/Answer/Follow/End/Names/Poll/Close/Pointer/Typed, paintPrompt,
the narrow-width shortening), PromptDiscardPoint and ClosePrompt, `lay.promptDiscard`,
`discardDown`, errAsking's "box at the top" wording, the slot hand-over for the prompt (hostInput,
inputKey), the prompt's hints, its pointer shape, "nothing closes over them" (a file with a disk
question is now just named; h13's close state decides). The rig's `prompt` probe is `modal`, its
`discard` clicks Discard all.

Retired, superseded by R95 (functions deleted, never edited):
- backend/giosurface/zz_rev6close_test.go: TestZZRev6TapWithinOneFrameArmsSwallowAfterKeyUp
- backend/giosurface/zz_rev7close_test.go: TestZZRev7AnswerKeyUpWithOptionNeverTold TestZZRev7ComposingDAnswers TestZZRev7DAnswerMovesTheNextFilesCaret promptOverB
- ui/keys_fix_test.go: TestClosePromptJetBrainsSavesEveryFile
- ui/keys_saveall_test.go: TestClosePromptQueuesNoSaveBehindOne TestClosePromptSavesAroundAQuestion
- ui/pointershape_test.go: TestShapeClosePrompt
- ui/r85_close_test.go: TestR85HeldTabStaysRefused TestR85ProgramPrompt TestR85PromptFollowsChanges TestR85PromptNarrowAndPress TestR85PromptSaves TestR85TabPromptDiscards TestR85TabPromptEscAndSave discardPrompt savePrompt typePrompt
- ui/tabsd3_sweep_test.go: TestTabsDSlotOverTheHiddenSideWhenNarrow
- ui/zz_fabletabsd_hidden_test.go: TestFableTabsDDiscardResultsWithReviewClosedDiscards TestFableTabsDDiscardWithReviewClosedDiscards (manager's ruling, fix round 1: the three non-prompt `keepShown` safety-net tests — `TestFableTabsDSearchAgainHidesUnsaved`, `TestFableTabsDShowReplacingExcerptsHidesUnsaved`, `TestFableTabsDSearchAgainWithReviewOpenKeepsShown` — are restored with `ClosePrompt` -> `ModalText` and assertions byte-identical)
- ui/zz_nb_susp_attack_test.go: TestZZNbSuspAttackPromptNarrow promptOnRight promptSeen
- ui/zz_nb_unsaved_line_test.go: TestZZNbUnsavedLineWhileClosePrompt
- ui/zz_nbsusp_promptnarrow_test.go: TestZZNbSuspClosePromptStaysVisibleWhenNarrow
- ui/zz_neonclose_test.go: TestZZNeonCloseMayClosePromptsForDiscardedFile
- ui/zz_neontabsd_reviewunsaved_test.go: TestNeonTabsDCloseFileAfterReviewClosedAsks TestNeonTabsDCloseReviewWithOnlyUnsavedViewAsks
- ui/zz_rev1_ul_tabs_test.go: TestZZRev1UlBackgroundThenShown
- ui/zz_rev2menu_hold_test.go: TestRev2MenuHoldEatsThePromptsSave
- ui/zz_rev3close_test.go: TestZZRev3TabCloseKeyWithABoxOpen TestZZRev3WindowCloseWithABoxOpen
- ui/zz_rev4close_test.go: TestZZRev4CloseWithGotoOrQuickOpenOpen
- ui/zz_rev5close_test.go: TestZZRev5DWhileSaving TestZZRev5HeldSProgram TestZZRev5HeldSTab TestZZRev5HostOpenOverTabPromptThenD TestZZRev5NarrowWhileSaving TestZZRev5PromptWhenNothingUnsaved TestZZRev5ZoomWhilePrompt
- ui/zz_rev6close_test.go: TestZZRev6HeldDBeforeTheTabCrossDiscards
- ui/zz_rev9close_test.go: TestZZRev9DiscardPressDraggedOffDiscards TestZZRev9DoubleClickOnDiscardReachesTheNextFile TestZZRev9EditUndoneClosesWithoutAsking TestZZRev9HeldSaveAnswerSavesTheNextFile
- ui/zz_rev_saveall_disk_test.go: TestZZRevClosePromptDeletedFileNamed
- ui/zz_revclose_test.go: TestZZRevCloseDiscardThenProgram TestZZRevCloseLineNamesAsTheStrip TestZZRevCloseRefusedCloseBetweenEndsTheMark
- ui/zz_revtabsa_narrow_test.go: TestRevTabsAEscAfterQuitKeepsTheSide TestRevTabsANarrowQuitPromptIsOnScreen
- ui/zz_revtabsd_roles_test.go: TestRevTabsDCloseXOnPassiveSidePromptThere TestRevTabsDHeldCloseStopsAtThePrompt TestRevTabsDResultsPromptInItsSide
- testdata/scenarios: r85-armed-then-change, r85-file-then-window, r85-names-narrow, r85-two-files,
  r85-window-close-twice, r85-window-close-type-close, zzrev-close-quickopen (prompt lines);
  r85-tab-discard-keeps-drafts ported to the modal (R84 still holds).
- Builder tests ported (not retired): ClosePrompt → ModalText, PromptDiscardPoint →
  ModalButton(1); TestTabsDDiscardEveryView now has the box stay under the modal; the prompt's
  helpers (savePrompt, discardPrompt, typePrompt) answer the modal (modal_helpers_test.go).
  In ui/zz_revh7_ui_test.go (landed on editor 98ecb7c5), TestRevH7ClosePromptOpensDuringComposition
  updated ClosePrompt → ModalText with its IME assertions unchanged (manager's ruling). In
  ui/zz_revh13hydro_closemodal_test.go (manager's ruling), TestZZRevH13HydroOpenCloseModalJoinWhileBusyDropsNewDoc
  and TestZZRevH13HydroCloseModalTypingDuringSaveAllClosesModalWithDirtyFile replace in-modal
  `s.driver().Type` (written for h13's no-UI stand-in) with programmatic `ed.ReplaceText` edits,
  all assertions unchanged. In ui/zz_rev_r96_test.go (landed on editor 347019b2), the close-prompt
  precondition updated `w.prompt() == nil` → `!w.CloseModalOpen()`, all R96 assertions unchanged.

- **Doubt**: a key-up can be lost (port.KeyRelease): a press, focus change or another key ends a
  stale record, so at worst one press of that key is not taken.
- Resolved (Cut B, 2026-11-25): `OpenCloseModal` and `chooseClose` call `syncFocus` (`active := w.winFocused && w.modal == nil && !w.dropdown.isMenu()`), so opening the close modal or right-click menu ends any active IME composition cleanly as typed (keeping the comment box or input slot open behind the close modal) and cancelling restores focus without leaving `Composing()` stuck. `CmdCommentEdit` and `CmdCommentBox` check `codeMoved`/`SeenAsIs` (with `w.again` retry), and active IME composition owns plain keys (and `ctrl-N`/`ctrl-P` in pickers) in both the comment box and all input slots (R91). In `ui/zz_hyd_held_ime_test.go` (landed on `editor` before Cut B), `TestZZHydHeldEnterWithIMECompositionInBox`'s premise was updated from plain `KeyEnter` to `cmd-Enter` (`Mods: port.ModCmd`, as its comment already named) because plain `KeyEnter` during composition now belongs to the IME (`ui/zz_hunt_a1_ime_comment_test.go`); all held-key and late-commit assertions are unchanged.

## An input on the close prompt changes nothing behind it (t3/prompt-takes-all, front 2026-12-13: R95 over R72)

- What the prompt takes stops there: `Event` runs a press's `clearHere`/`cancelLandWait`,
  `gitHeard` and `undo.Act` only when `behind`; `heard` returns at once otherwise (no touch, no
  `keys`, no `movedOn`: a pending lookup is not dropped, the walk's highlight does not lapse);
  typed text and the input method count no key (`ReplaceText`), and `touch` counts nothing while
  it is up. The pointer's place and focus still pass. The event that answers it (esc, the Cancel
  click's release) is the prompt's alone too.
- The held key that answered it is the prompt's until let go, though the prompt is gone:
  `modalRepeat` asks, before `heard` and Event's gates run, the question `heldKeyEvent` asks
  before it swallows a repeat (keyDown, modalHeld, the same physical key). It only reads that
  record: no piece adds to or changes ui's held-key state (front, 2026-12-13). After the key's
  release, or another key, a key counts as before.
- A walk's waiting landing (`landAfter`) is held while it is up (`landPending` returns; it asks no
  frame) and lands at the first frame after Cancel. It is dropped (`endModal`, after its requests
  are told) when the answer is not Cancel and the close is a whole one (quit, window, a host's
  close or sleep) or left the review with no tab; a prompt for another tab only leaves it to land
  once the prompt is gone. A Save all that leaves files keeps the prompt and the hold. Not inside
  `cancelLandWait`: a host that clears or replaces the order under the prompt still cancels the
  wait (`setAgentOrder`).
- A lookup's answer that arrives under the prompt is unchanged: it lands as a tab in the
  background, "ready" (`arrive` → `late`: the prompt is up).
- Found, not changed: the cmd-hover underline was already refused under it (`overOverlay`); its
  opening and its Cancel drop an undo's highlight (syncFocus → FocusEvent → UndoSlot.Act; older).

## Go to symbol (file + workspace, daily-goto-symbol, 2026-11-25)

- Two kinds of the single workspace input slot (`ui/symbol.go`): `inputSymbolFile` (`CmdSymbolFile = "symbol.file"`) and `inputSymbolWorkspace` (`CmdSymbolWorkspace = "symbol.workspace"`).
- **R86 keys**: `CmdSymbolFile` is `cmd-F12` in JetBrains and `cmd-shift-O` in VS Code & standalone; `CmdSymbolWorkspace` is `cmd-alt-O` in JetBrains and `cmd-T` in VS Code & standalone. `CmdOutline` (`outline.show`, header crumb dropdown) stays unchanged.
- **File symbols**: reads `ed.Outline()` directly (works at any width even when the header declaration crumb is hidden), selects the declaration at the caret initially, fuzzy-filters with smart-case subsequence, and re-resolves the chosen `(label, nth)` against live `ed.Outline()` at Enter/click time before jumping via `w.jumpTo` (R87), so an agent edit while the picker is open never lands on a stale offset.
- **Workspace symbols**: queries `SetSymbols` asynchronously off the UI goroutine (`index.SymbolsUnder` locally via `lookup/serve`, `remote.OpIndexSymbols` over RPC in remote workspaces with negotiated `MaxFrame` truncation). Stale responses are dropped by sequence number and context cancellation on Esc/close/newer query. Landing refuses open files with unsaved edits (`t.doc.Modified()`, R74) rather than jumping by a disk line number.

## Replace across files (daily-replace-files, 2026-11-25)

- Extends `inputSearch` with a second line (`in.repl = true`, `ui/replace_files.go`), sharing the two-line input slot layout (`inputText`, `inputOther`, `inputAll`), `Tab`/`Shift-Tab` swapping, and pointer hit-testing with `ui/replace.go`.
- **R86 keys**: `CmdReplaceInFiles = "search.replace"` is `cmd-shift-R` in JetBrains and `cmd-shift-H` in VS Code & standalone.
- **Preview before apply**: nothing is modified until Enter previews matches for the current search query and the user explicitly confirms (`cmd-alt-enter` or clicking `"replace all"`). Preview queries `w.searchSvc` for disk files and scans all open `w.tabs` in-memory buffers (deduplicating open paths so dirty edits and deletions are counted accurately). Any edit to the search query immediately invalidates the preview via `(previewQuery, previewRev)`.
- **Safe apply (local & remote)**: open tabs are edited synchronously on the UI goroutine via `t.ed.Replace` (one undo group per file, R95 `Modified()` accurate, refusing read-only/conflicted tabs). Unopened files are processed off the UI goroutine via `w.cfg.Store` (`Read` + literal smart-case re-scan + atomic `Replace` with `filestore.Expect{Hash: id.Hash}`), confining paths strictly inside the workspace root, refusing binary/non-UTF-8/outside/conflicted/unknown-outcome files per-file, and reporting exact counts and sanitized per-file skips/failures. Works identically in local and remote workspaces with zero new RPCs.

## Markdown Direct Prose Editing — Phase 1B wiring & toggle (2026-11-25)

- **Default Prose Mode on Markdown tabs (`ui/workspace.go`):** `dressEditor` sets `ed.Prose = !t.rawMarkdown` for `.md` / `.markdown` file tabs (so Markdown files open in Prose Mode by default while non-Markdown tabs and `view.List` review/multibuffer excerpts keep `ed.Prose == false`).
- **1-key per-view Raw Source toggle (`CmdMarkdownRaw = "markdown.toggleRaw"`, `ctrl-alt-M`):** Follows R86's `ctrl-alt-*` rule for kaagaz-only commands (identical in JetBrains, VS Code, and Standalone; zero collisions with harness or IDE bindings). Toggles `vtab.rawMarkdown` and `vtab.ed.Prose` on the active Markdown view while preserving its shared `*view.Document`, caret, and scroll anchor, allowing `cmd-\` split views to show Prose on one side and Raw Source on the other.

## The review text off the frame (review-text-off-frame, 2026-11-26; R102; host's issue 2)

- `kgz review text` (Control.Show with AsText) held the host's main thread 8-10 s on an 860-file
  branch, then failed "the answer is larger than a frame": the frame job flattened the whole
  document (docview) and spliced the claim (ensureReviewText, spliceClaim) on the UI goroutine.
- Now the frame takes only what the text is made of (`reviewTextIn`, O(1): the immutable document
  shown, the claim's lines from its first row, a flat snapshot if one was made already) and the
  request's goroutine waits for a build on a workspace goroutine (`reviewtext.go`). The build owns
  its input alone; ReviewText, ReviewItems, the probes and the demo use the same `build` on the
  calling goroutine, so the text is one implementation, byte for byte the old one
  (`TestReviewTextGoldenOffFrame` keeps the old code verbatim as the reference).
- One build at a time (`reviewTexts`): a request for the same input shares the build under way,
  or takes the last text made at once (the pages after the first); one for another input waits
  for the build under way, then builds its own. A caller that goes (cancel, disconnect, deadline)
  is answered at once; the last one gone stops the build (asked every 64 rows), which keeps
  nothing. Close sets `closed`; the build asks it with the same stop and ends; it was started
  only while not closed (Add before Close's `bg.Wait`), so Close waits at most 64 rows of it.
- Pages, not a limit (wire/DECISIONS.md, "the review text in pages"): a limit would answer the
  agent with an error and a way to ask for parts that does not exist yet (by file, by group);
  pages give the whole text to any caller with no new notion. Pages are sized to the caller's
  negotiated frame, so a text that fit before comes in one page, as it was. `kgz review text`
  prints page 1 and, when there are more, one line on stderr naming the next page and the
  version; `--page N --version V` gives page N of that version or refuses a changed text;
  `--all` prints every page of one version (the text whole) and starts again, three times at
  most, if the review changes between pages.
- Counting: a build on the UI goroutine adds its rows and lines to `internal/work`'s Rows, so the
  frame work tests see one if anything ever makes it on the frame again
  (`TestControlHandlersFrameWorkFlat`, embed `TestR102FrameWorkFlat`; before this change: 5773 →
  46027 rows in one frame from 250 to 2000 files, 3398 → 54022 in the embed). Timed:
  embed `TestFreezeReviewText2000` (scripts/check.serial).
- Every control request that runs on the frame, at 250 and 2000 changed files (counted, most work
  one frame did while it was served): review text (pages 1 and 2), show review (also with its tab
  closed and reopened), show file, show refs, comment, save-all, resolve: all flat. Off the frame
  already: Resolve's reads, Files' saves (request goroutine), Subscribe/Ack/Taken (the hub),
  search/refs/def (lookup/serve), embed's `showReviewAsText` before a workspace exists (the
  caller's goroutine). The embed's `e.cl.do` jobs (Say, PutBack, TabsState, SetTheme, AdoptBook,
  Send, Run) are O(tabs), O(drafts) or one command's own work, none of the review's size.
- **Doubt**: Comment's frame job lists the Book (`w.drafts()` rebuilds the comment lists after
  `bookChanged`): it grows with the comments held, not with the review; not measured here.
- **Doubt**: in the test rig, a frame shortly after `Busy()` went false can still take a slice of
  the composite (one `codeStep`); the rig waits for frames with no build work before it measures.
- **Known gap** (review fix round): embed's `showReviewAsText` (a remote editor asked before any
  Open) loads and builds the whole review again for every page asked, off the frame: measured
  6 pages (5.5 MB) = 6 remote review loads, 2.0-6.5 s for `--all` (reviewer's
  `embed TestZZRevRTRemoteSharesTheBuild`, which stays failing until this is built: a cache there
  needs its own key for "the remote review has not changed", which a load is what tells). A page
  below 1 is refused there before anything is loaded. Its text has no claim line spliced in: it
  is not the workspace's text. Both as before this change.

## The review text streamed (review-text-stream, 2026-11-26; host round 5)

- The host saw `kgz review text --all` time out after a minute with nothing printed (331 pages),
  resident memory grow 476 → 559 MB during it, and a page dump a .ttf as hex. Now:
- The text is never made whole for the control channel (`reviewpages.go`). A source gives it as
  groups of chunks (a row: the blank line before it, then its lines with their newlines; the
  claim spliced in as `spliceClaim` does); one pass finds where each page begins (the cuts
  `wire.PageText` makes of the whole text, the same code: `JSONCost`, `ClusterCut`) and hashes
  the text for its version (`wire.TextVersion`, unchanged); the build keeps only a place per page.
  A page is made from its place when asked, the last row's chunks kept for the next page.
  Measured (`TestReviewPagesMemoryPerPage`, 16 KiB frames): 100 → 800 files (88 KB → 704 KB of
  text, 6 → 46 pages): the cut pass allocates 14.3 bytes per text byte at both (garbage, linear),
  keeps 2.4 KB and 20 KB on the heap; one full page allocates 287 KB and 283 KB.
  `TestReviewPagesAreThePagesOfTheWholeText` holds each page equal to PageText's page of the
  old whole text, at 1 MiB, 16 KiB and 2 KiB frames.
- `kgz review text --all` prints each page as it comes; its wait is per page
  (`reviewTextPageWait`, 60 s; page 1 is the longest, it waits for the cut pass). A text of more
  than `wire.MaxAllPages` (64, about 64 MB) is refused after page 1's answer, nothing printed,
  naming the page count and `--page N --version V`. The review changing between pages stops it
  with "ask again": pages printed so far are of one version, and it never starts again on its
  own (it has printed already). Was: three tries of the whole text under one 60 s wait.
- A binary side of an item (not valid UTF-8, or holding a NUL: git's sense) is one line in the
  review text, `-binary, N bytes, sha256 0123456789ab` (`reviewdoc.LinesShortBinary`), in place of
  a hex dump or escaped lines of every byte; the part's `@@` head stays. Also on the remote path
  (`docview.FlatShortBinary`). The pane's document text (`ReviewText`, the probes) still shows
  every byte. `TestReviewTextBinaryIsOneLine`: NUL in UTF-8, invalid UTF-8, a 400 KB font and a
  PNG, added, deleted and modified: 5.6 KB of review text where the pane's text is 4.9 MB.
- **Doubt** (R16, R48: "every byte on some line"): the review text an agent reads no longer shows
  every byte of a binary side; a size and a 48-bit digest stand for them. The document, the
  pane and the coverage claim are unchanged; whether R16's wording covers the agent's text is
  the front's to say.
- Not here: the ignored group's per-file `why:` lines (t3/ignored-paths-one-line removes them).
## Git's list before the first review (Stage 1 L2, 2026-11-27; R99, R102, R103, R104)

`gitlistpane.go`. From the review tab's first load until the first document's composite is built,
the review pane shows git's list (review/gitlist, opened at the repository's top whatever the
root): a note row ("N files, as git reports them · diffs are still building…", `gitBuilding`; one line, cut short
with an ellipsis in a narrow pane), then per group
(pathkind: Code, Tests, Docs) a heading and one head row per path, path order: old → new for a
rename, status, +/− or "counts pending", "generated" by name, an untracked folder or a nested
repository as one row. It is its own `view.List` over a fixed snapshot made whole off the UI
goroutine (ids 1.. in order, `view.Indexed`: no map at the landing frame); never a Doc, never in
the composite, the coverage claim, marks or scrollbar marks. `listOfTab` returns
it while it is up, `focusedCode` never does: mark, comment, fold and item keys on it refuse in one
sentence (`gitRefusal`). A press on a file row opens the file in the file pane; a folder, nested
repository, deleted or submodule row says why not.
- Swap: whole, never merged, at the first frame after the composite is built, held one frame (never
  more) by a press in the review pane or a key while git's list has the keys (`gitHeard`; a key in
  the file pane holds nothing: round 2). Every frame the swap is due or held asks for the next
  (`gitSwapDue`, after stepCode; a host draws on request only). The place carries: the row pressed
  last, else the top row's file, goes to the top of the review where the review has that file
  (`gitMatch`, by identity: its new path, else its old path, which is all a deletion has and where
  a file renamed since git's list is, else a rename's other side). Focus is not touched: a file
  opened from the list keeps the keys, and a press that moves the keys to the review side counts
  that move before the row's open is asked (pointer's `movedNow`), so the open is not sent to the
  background by the press that asked it. While the list shows, it, never the code list, has the
  review's focus (syncFocus). The row pressed is selected (manager's ruling, 2026-11-27): its
  item's head gets the caret (the aim, `landHead`, as a step to a folded item) the first time the
  review has the keys, no item holds the caret, and the pick's own open is over (`landWait`: its
  file shown, given back or failed; never while a request shows its file, whose keys are on their
  way to it), whether that is at the swap or after (`landPicked` in syncFocus and every frame);
  then the pick is spent. A head holds no editor, so "selected" is the aim.
  Gone for the session after (a reload, coarse retries and counts never bring it back).
- Only for a git base on this machine (not `cfg.ReviewLoad`, not `cfg.Snapshot`). Nothing runs
  while the review is not shown: the loader starts from loadReview's gate, and poll cancels it
  when the review is hidden or closed (asked again when shown again with no document) or when the
  first document arrives. git missing or failing: the loading note carries one line, said once in
  the message line when the review is shown. A slow git (the document first) is stopped and says
  nothing (manager's ruling, 2026-11-27): nothing is missing, the review is today's.
- `kgz review text` while the list is up (and only then: `reviewTextIn` keys on `gitUp`, no flag of
  its own) is git's list as text, at once: "list only, diffs still building: N files, as git
  reports them", then each group's heading and its rows a line each, as the pane shows them
  (`gitText`, off the UI goroutine for the control: it reads only the list's file rows, immutable
  once made). It follows what the pane paints: the list until `gitSwap` (which marks the text dirty),
even over an installed document whose first build or a press still holds the swap; then the
review's text as before (design note
  review-preview-2026-11-28, FALLBACK; front ruling 2026-11-28). With git missing or failing, or a
  review never shown, it is what it was. An embed with no file open (`reviewTextEarly`) has no
  pane and no list: it builds the review whole before it answers, as before.

## NewEmpty: a workspace with no file (2026-11-27, mailbox landing #1)

- `NewEmpty(cfg)` (embed, before its first Open) puts a placeholder tab in the file side
  (`w.noFile`): a kindFile vtab over an empty document that is in no `w.tabs`, has no comments and
  no session tab (sideFiles and strip skip it). `w.cur` is never nil, so no new `w.cur == nil`
  guard was needed. While it is there Event passes only FocusEvent, the text input edits nothing,
  and Frame runs its jobs, poll and closeStep, then fills the theme's canvas only. The first file
  that becomes a tab (openTabIn) takes its place in the first side and is shown (dropNoFile);
  `HasFile` is true from then on.
- gitTop (the crumbs' root) is found by a loader, not in New; readFile waits for it (topKnown), so
  no file lands, and no crumb is drawn, before the root is known.
- `Post(fn, onDrop)`: embed's jobs, in the order posted, in `w.posted`, drained at the top of
  Frame before anything of the frame (runPosted), as embed's own queue ran before the view's
  Frame; ui's own jobs (lands, control requests) stay in w.jobs at runJobs' place. At the top,
  not at runJobs: the frame forgets the last frame's paint first (forgetPainted), and a host's
  Run of the comment key judges that paint (G84, H5, the keymap's Run(comment.add) failed so).
  Never at an Event: a posted job may show another file (an Open's o.Show), and drained at an
  Event it puts a key typed on one file into another (attack 1; embed
  TestMailboxKeysLandInTheFileShownAtThePress failed 2 in 200 so; Frame only: 200/200).
- The first file takes the keys the placeholder had (openTabIn's syncFocus): a FocusEvent before
  any file reached only the placeholder (attack 9; embed TestH6RestartKeysWhateverTheReadOrder,
  ui TestNewEmptyFirstFileTakesTheKeys).
- Commands on the placeholder (independent review, attack 7): Run returns false for every command
  while no file is open, quick open included (each acts on a document or a pane, or opens a box
  over them: tab split put a view of the placeholder in the second side, which outlived it into
  session.json; review pane, find and quick open moved the keys or opened a box over nothing).
  Files come from the host's Open, a dt request or the session. A refused command still counts as
  the person's input (touch): the session's keys side yields to it (TestTabsASessionFocusYields).
  dropNoFile removes every view of
  the placeholder from both sides; the placeholder never gets a caret (syncFocus), so State has
  CaretIn "none" and no Selection while no file is open.
- show --refs with no file open: the first reference's file opens as the first file, shown, and
  the multibuffer beside it, as when that file made the workspace (Control.Show; the placeholder
  paints nothing else, so refs alone would show nothing).
- Tests: newempty_test.go (first frame: one fill, no work counted; no input taken; the keys;
  crumbs know the top at the first land, which fails without readFile's wait).
- Measured (design §5, embed TestMailboxMeasure, median of 15, this Mac, vs editor 47dfbc82): New
  on the host's thread 474 µs (432); New to ready 28 ms (10: NewEmpty now runs in the load);
  first Open to EvOpened 3.1 ms (18.4); most shaped lines in one Frame or Event 524 (717); the
  first frame with no file: one canvas fill, zero work counts.
- PlaceInitial and the Checker are gone (their only user was embed's workspace-less path).

## Skipped: the placeholder tab-split check that fails by construction (manager, 2026-11-27)

TestZZHydMailboxRunCommandsOnPlaceholderDoNothing/tab_split_does_not_leak_placeholder_tab ends
with `w.twoSides()`, which is true for every workspace because the review tab lives in side 1
(the manager checked: no split, file loaded, still true). It is skipped by name in
zz_skips_test.go; an independent reviewer restated the promise (no non-review tab in side 1 after a
split on the placeholder) in zz_hyd_mailbox_restate_test.go, shown to fail when the placeholder
is split.

## An untouched file never goes as changed since (changed-since-untouched, 2026-11-28; R84)

Flake of three lands (G84 "open, untouched", ev12 close-with-one-queued multibuffer and review
code): a comment on a file nobody touched went `status="changed-since" changed_while_waiting
sealed_as="current"`. Cause: the outbox reads the batch (`BatchNow`), then the hook (`AtSend`)
read the Book again and compared the two; a document attached between them (a reopen, a restored
session, a send's own file read landing) made the first Unchecked and the second Current, and
`stands` took any difference as "moved as it went", so changed since.

Rule now (fallback after a second BIG of this class in review, 2026-11-28): the hook
sends changed-since only when its one reading shows a change; what it cannot confirm either way
goes as "unchecked", which claims nothing, with Since and sealed_as kept. The reading is
`Book.GetSnap` (the view and the snapshot it was read from, under one lock), taken before the
file is read. Confirmed (the file holds that snapshot's text through the place's last line; not
attached, the whole file hashes as saved and the saved place still reads as the comment's, its
quote or, for an empty quote, an empty line): sent as that reading says, Since against what was
sealed. Shown changed: the file differs from that text, the saved hash differs, the file is gone
or no longer text, or the reading has the place lost. Unknown: no saved place, the saved place
not reading as the comment's, an unreadable file. The hook never uses the workspace's document
(`names`). History: 6385d468b re-read up to 4 times (broken by attach/detach churn and a
named-but-detached empty line, `zz_hyd_sendrace_attacks_test.go`); 3bc392b46 took one reading but
still sent every unconfirmed item as changed-since (an unattached empty-line comment, Since
dropped on the saved path, `zz_hyd2_sendrace_attacks_test.go`).
Repro: ui/g84_attachrace_test.go. Counts on editor ef8987af0, load 20 to 80: ev12 7 of 80
failed, G84 open 1 of 60.

## A comment on a tour (2026-11-29, brief's fallback)

In a tour tab the comment key with nothing selected opens the input slot (kind `tour.comment`),
not the comment box; a selection in an excerpt is still a code comment. Enter copies the comment
to the clipboard, quoted with the title and the caret's stop (`agentport.RenderTourNote`). It is
no Book entry: a tour has no worktree file to anchor to (AddBase/Add need one; AtSend re-reads it),
and a new kind would change the journal. Not through the outbox either: a direct Port.Send would
claim a terminal session the outbox does not know of. The quote is taken when the box opens; the tour asked
again (mbPane.sets moves), a click out or the tab going closes the slot and drops what was
typed (the slot keeps nothing). A file entered in place in the tour tab comments as code.

## The empty state (t3/empty-crumbs, 2026-12-01)

- With NewEmpty's placeholder and `emptyUp`, the frame runs as any other: the placeholder's header is
  the root as Name (crumbAt maps a press on it to the root's list) with the Review cap, and its pane is
  `paintEmpty`, drawn from the keymap each frame (no tab kind, no stored state).
- `emptyUp` (independent review BIG 1-2): what was on screen stays while a file is on its way. The root known,
  and either the last frame painted the placeholder (`lay.tab`, paintSide's own record) or nothing is
  on its way: no `kept` reserve, no live `pending` place but a lookup's (an Open's or Show's, an early
  embed Open from placeEarly), no flight that becomes a tab. So a Wake, or an attach with an Open,
  paints the canvas alone till the file; a late Show over the empty state keeps it till the file.
- Input with the placeholder: Run refuses everything while not `emptyUp` (attack 7 as before). Up, `run`
  itself gates by `emptyCmd` (so a box's own keys cannot reach Find or split: review BIG 3): quick open,
  search, review and the Keys list run; with the keys' side not showing the placeholder (review, Keys
  tab) any command but those that move or split its side. Event (`emptyTakes`) keeps presses, wheel,
  paste and other keys from the placeholder's view; a kept press closes a list or box over it
  (`emptyDismiss`). Standalone zoom passes. A box over it is not "gone" (hostInput). The key strip
  offers open file, search and review only.
- The header's Button is laid out only when the header shows the same words, arrows and counters as
  without it (view.LayoutHeader, sameShown), so it goes before anything else does.
- The last file tab never closes, so the empty state never comes back after a file.

## Change marks in file tabs (t3/change-marks, 2026-12-01; front's ruling: the tab's own diff)

- **One source, the tab's own diff, always:** a file tab's bar, wash and removed-lines dot come
  from `changeset.DiffText` (the review's diff function) of the review's base file
  (git's since R117 B, `readBase`: the blob id at the base through the workspace's one cat-file,
  resolved by git each time; a blob id the tab has not seen is checked with `Lister.TreeEntry`
  (`git ls-tree`: a symlink, submodule or folder there is not in the base) and read with
  `Lister.Blob`; a look that finds the same id keeps the bytes it has, no process started, so a
  reload's look settles within frames; where git gives no answer (missing, older than 2.36, not
  running, nothing within `gitguard.Stall`) `changeset.BaseFile`, the load's fallback rule; or
  `Snap.File`) against the buffer, never from the review's focuses, so marks do
  not jump when a review loads. Both are fresh: they agree. A host's loader (`ReviewLoad`),
  remote files, or no base: no marks.
- **State:** one `chgState` per tab (one per document: a second view shares it): the last diff's
  ranges at its revision, moved forward through later edits when painted (`at`, so a frame
  resolves only the edits since the last), the base's text and key, one job. Dropped with the
  tab; a late answer lands in a closed tab nobody reads.
- **When it diffs:** off the UI goroutine, one job at a time per tab, the next one when it
  ends and the text moved (coalescing is the debounce); only for tabs a side shows. Text over
  `chgLiveMax` (512 KiB) is diffed again only when its buffer is as saved
  (open, save, a merge into an unchanged file). Measured, `DiffText` of generated Go with 1 %
  of lines changed, 2026-12-02 on this Mac (another agent's tests running): 256 KiB 2.4 ms,
  512 KiB 8.7 ms, 768 KiB 18 ms; past 1 MiB the review's diff turns to Myers with no inner
  edits, cheap again (1 MiB 3.9 ms, 1.5 MiB 6.1 ms), but stays save-only here. The base is read again on the window's return
  (focus: a commit, a sleep), a review load, and a save or merge of the tab; the same blob id
  reuses the bytes it has. `Busy` counts a diff running or due (`chgDue`, the one test
  `pollChanges` starts by), and testrig's settle waits on `MarksSettling` before a compared
  frame: when a diff lands depends on the machine's load.
- **Review round 1:** a base that cannot be read (HEAD moved to a commit whose blob
  is missing) clears the marks till the next look: none rather than stale. A buffer the
  review's rule calls binary (`changeset.IsBinary`: a NUL) has no marks. A dot (an empty range)
  is moved through edits with left bias, so text typed at its line's start leaves it there. The
  base's text is let go for a tab no side shows and after diffing a file over `chgLiveMax`
  (the key stays; the next due diff reads it again): 20 big tabs do not hold their bases.
  A root below the top is git's `--show-prefix` (the Lister's `Prefix`); `Snap.File`
  leaves out what `LoadSnapshot`'s walk leaves out as ignored now (git's sources, index and
  HEAD tracked, each .gitignore down to the file), a look's cost on a snapshot base.
- **Line ends:** the buffer keeps them raw and git may convert them: both sides are diffed with
  CR LF as LF and the hunks mapped back by line, so a CRLF file is not wholly marked. A UTF-8
  BOM in the base is dropped; a base that is binary or not UTF-8, and a read-only buffer, give
  no marks.
- **Lone CRs** (t3/gutter-lone-cr, 2026-12-08; Neon rounds 1-2): the diff reads a lone CR as the
  end of a line, as the review does, also one right before a CR LF (`changeset.CRLines`, which
  reviewcomp's tint uses too), and its hunks land on the buffer by the lone CRs of the text
  (`chgDiffBytes`' `at`): a mark or dot can start or end part way along a buffer line. Removed
  rows read the base the same way (`baseLineStrings`). Bytes that are not UTF-8 keep the old split:
  a buffer read as UTF-16 (its CRs are not the text's, and its raw bytes can hold 0D 0D 0A inside
  other characters) and a base with a UTF-16 byte order mark. Text with no CR left once CR LF is
  LF diffs and maps exactly as before.
- **Blame and lone CRs:** blame counts git's lines (LF alone). The diff makes `gitLines` beside
  its base lines once (each end as git counts the base, start -1, or -2 where the line the hunk
  ends at changed: it ends after a lone CR in the base, or removes lines part way along a line of
  the buffer), and blame gives those to `mapBufLineToBase`, which then reads no text: a resting
  frame does no whole-file work and allocates nothing. Given the diff's own base lines (a start
  of 0 or more: tests), it counts the text's lone CRs itself, read in place from the rope's
  chunks and kept for the last four texts (`loneSeen`). Checked on 80 000 random pairs over a, b,
  LF, CR LF and CR (scratch harness, not committed): marks agree with reviewcomp's offset mapping
  and removed rows with the raw base's lines every time; blame never names another line's commit
  (editor's mapping did on 28 328 of 272 494 lines) and says "Uncommitted" on 2 573 lines that
  editor got right, where the diff places an ambiguous insertion next to a lone CR (the review's
  tint shows the same). **Doubt:** that last kind could be cut by sliding such hunks to LF ends;
  not done.
- **Colours:** the review's added rows' own roles: `Added` (bar), `Tints.AddedTint` (wash,
  opaque, so it covers the caret line's wash as review rows do), `Removed` (dot). A half-share
  wash was tried and cut: the scenario rig allows only theme roles as backgrounds, and a
  translucent fill is blended in linear light (7 % read as about 20 %). Comments paint after it
  (their bar wins); find's matches are drawn over it.
- **Next Change / Previous Change** (`file.nextChange` alt-F3, `file.prevChange`
  alt-shift-F3, all keymaps; VS Code's own; JetBrains' ctrl-alt-shift-down is review.nextItem
  here): the caret alone to the next change starting below (above) the main caret's line, round
  from the ends. No marks: nothing, quietly.
- **A save goes first** (t3/speed-save): a tab's hash change (a save or a merge) records its path
  (`reviewPane.saved`); the next load refreshes the last landed change set with those paths and
  every open tab's file (`changeset.Refresh`, `wsfacts.GatherAfterSave`), lands it, and loads in
  full right behind. A remote or snapshot workspace, a load the person asked for, and anything
  Refresh refuses load in full as before.

## A section's box (section-tick, 2026-12-03; R55(2), R102)

- **In place of "mark section":** each section row has a box in the column of the file and item
  boxes. It presses `markLane:` and the section's number. A press ticks every item of the section,
  hidden ones too, and the strip says how many were hidden ("6 ticked (6 hidden)"). The other bulk
  ticks still tick only what is shown. A ticked box unticks on press, like an item's box
  (`Session.UnmarkAll`), not "0 ticked" (the manager, 2026-12-03). There is no key for it yet.
- **Ticked:** the box is ticked when the row's counts say every item is. An item changed since its
  tick (an unsaved edit included) opens the section's box at once (`reviewcomp` `sectionNow`), while
  the file's box stays ticked until the save (`fileMark` reads the marks). This difference is kept
  on purpose (the manager, 2026-12-03): the section's count is of this moment, and the file's box
  is of the marks.
- **Cost (R102):** a file's or tag's bulk tick is one action of the session (one `MarkAll`, one
  store write: `TestZZRevFL2BulkMarkIsNotQuadratic`). A section's box ticks or unticks
  `tickSlice` (512) items per action, one action each frame (`tickJob`, `stepTicks`). A larger
  section's press takes only its first `foldSlice` (64) items, the ones on screen, as a fold-all
  does. The session's work is about 8 µs and 19 allocations per item (its
  per-file mark index), so a section of thousands would otherwise stall one frame. A section of
  up to 512 items is ticked in the press with one write, as before. While a slice is pending the
  strip says "the Code section: 512 of 2500…". The screen's work is sliced too: the composite is
  patched or built again a slice a frame (`refreshCode`), and the ticked items fold `foldSlice`
  per frame (`autoQ`, `stepBulkFolds`), the visible ones and the caret's first. A bulk untick's
  opened folds are applied the same way (`refoldQ`). The section row's drift count is kept up to
  date edit by edit (`reviewcomp` `driftSet`), not counted over its items each frame.

Known (2026-12-04, HELLO without git): HELLO states the last base resolved, and two writers set it unordered: a review load and the one-shot review text (reviewtext.go). A load that resolved before main moved can land after a one-shot's resolve of the newer base, so HELLO goes back to the older one, which is the base the loaded review shows, until the next load. TestZZHngOlderResolveDoesNotOverwriteNewer is skipped by name for it.

- Tab strip on ItemHead, known limit (manager, 2026-12-04): a host that sets `Space.ItemHead` shorter than the tab label's ink plus `Space.Bar` (e.g. 16 px with 12 px labels) gets labels drawn over the active tab's underline; the strip keeps the host's height rather than growing. Skipped: TestZZTabhSmallItemHeadCollidesWithUnderline.

## Copies stopgap (R117 B, 2026-12-04)

A copy past the cap (a file past MaxFiles, or a deleted one) with an open tab whose text differs
from the copy, unsaved or saved before the reload lands, keeps its item unticked and not done.
The check (changedFolded) is computed once per frame and cached on the open tabs' revisions
(R102); a tab is hashed once per revision, and only for a past-cap copy.

Known gaps of the stopgap (fixed and unskipped in `Copies, the rest` below): a ticked past-cap
copy staying folded over an unsaved edit, a folded copied file whose old path is a past-cap file
bypassing the guard, and the copy part of a partly-live item being tickable over unsaved edits.

Past the cap is decided by the file's place in the cap order (mbuf OverCap), or by the file being
deleted. Two known limits (tests skipped by name): a file inside the cap that is open with unsaved
edits is not counted, so a whole build may let it tick while a patched reload refuses; the
refusal is the safe side and matches R115. OverCap says no file is past a cap of 0, unlike File;
reviewcomp never passes 0 (it turns 0 into 64).

## Paint-only copies (R117 B, 2026-12-04)

Front ruling (2026-12-04): R117 B read-only copies (files past `MaxFiles=64`, and deleted files)
are materialized only when painted (`EnsureDoc`), never at build time (`bindCopy`, `badgeTint`,
`ghost`). Build-time copies and `builder.copiesBuilt` (plus the stopgap's cap-half tests and skip)
are deleted. `MaxFiles` for live files is untouched.

- **Lifecycle and memory:** painted copies are uncapped and stay open across unchanged reloads
  until the file leaves the review, changes on disk/base, or `Source.Close()` runs (which releases
  and closes every owned copy `Document`, returning to 0 alive, and marks `Source.closed` so a
  post-`Close` or stale-snapshot `EnsureDoc()` returns `nil` and allocates nothing). When a painted
  copy is replaced by a deferred excerpt on reload (`attach`), `b.live[lv.key] = nil` clears the
  replaced entry so `commit`/`finishPatch` closes the old copy `Document` instead of keeping it.
  One file is bounded by `changeset.DefaultHugeBytes` (20 MiB); there is no total-bytes ceiling.
- **EOL/BOM badge on copies (front's ruling, round 5):** late, never wrong. An unpainted copy's
  head shows NO badge before paint (`""`), and `copyBadge` / `headBadge` do not exist. Live heads
  are untouched and match `editor` `e43fb6bfb` byte-for-byte (`TestR117BLiveHeadBadgesGolden` over
  42 cases against `testdata/livehead_badges.golden`). A copy head never takes an earlier live
  (non-owned) tint (`badgeOf`), and a painted copy's badge comes only through the path `editor`
  already uses (its own `fileTint`, whose `saidBadge` starts at `""` so `SettleTints` re-patches
  the head once painted; partial `Patch` does not overwrite an owned copy's `saidBadge`, and
  `commit()` resets a mid-build-painted owned copy's `saidBadge` to `""`). Known limit: copies with
  no tint (parts that fail `canTintCopy` and take `fallbackCopy`) show no endings/BOM badge.
  Second known limit (manager, 2026-12-05, within the front's "late, never wrong"): a copy painted
  while a sliced reload is building, whose head that build had already made, can keep its head
  without the badge until the next reload (the build reuses the painted tint and records it as
  said). The badge is missing, never false. Tests skipped by name:
  `TestZZPO6MidBuildPaintSecondItemHeadStaysEmpty`, `TestZZPO6MidBuildPaintSecondRunHeadStaysEmpty`.
- **`BaseHome` before paint:** for an unpainted copy (`lv.Doc == nil && lv.ensure != nil`),
  `Snapshot.BaseHome` uses a lazy per-snapshot `basePath` index (`baseBy`, O(1) in files per call)
  and applies the same `tintRemovedMax`/`tintRemovedShown` + `keepRemoved` cut rule (`cutBytesEnd`)
  without creating a `Document`, so `jumpToBase` locates, scrolls to, and paints it consistently
  before and after `EnsureDoc`.

## Copies, the rest (R117 B / R115, 2026-12-05)

Built on paint-only copies (`22398ff58`) without bringing back build-time copies, the copy cap, or
`ownedDocs`:

- **No tick over unsaved edits on any copy or zero-text item (R115):** `itemState.hasCopy` marks any
  item with a read-only copy excerpt or fallback copy (`Snapshot.HasCopy`), and
  `Snapshot.NeedsTabGuard` / `Snapshot.HasCopies` covers every non-fileOnly item not covered by live
  mutable excerpts alone (pure copies, partly-live items with a copy part, and zero-text items —
  including every added file's `"file added"` item as well as empty added files, mode-only changes,
  and generated zero-text items — leaving live items with text untouched). `computeChangedFolded`
  collects folded (`shutCS`) and guarded (`copyCS`) items in one pass per open tab without gating
  `copyCS` on `len(shutCS) == 0`, so folding a copied file whose `OldPath` is a past-cap file cannot
  bypass the guard; unticked, unfolded zero-text items are skipped per frame and checked at tick
  time (`zeroTextTabChanged`) so keystrokes in an added file do not hash the whole buffer on the UI
  thread; as a result, an unticked, unfolded zero-text item over unsaved edits shows open with no
  `"changed since loaded"` badge until it is ticked or folded (safe side: it is open, and a tick
  checks). Within `MaxFiles`, a clean open tab lagging a disk write is not guarded (only unsaved
  edits `t.doc.Modified()` or past-cap/deleted files `IsPastCap` enter `copyCS`), so clean live
  tabs stay unhashed and tickable as on `editor`. `copyChanged` checks `(!st.hasMutable() ||
  st.hasCopy)` so partly-live items and zero-text items in `changedFolded` un-tick cleanly. The 3
  stopgap skips in `ui/zz_skips_test.go` are removed.
- **Unfolding changed copies and zero-text items (fold record parked, front's ruling 2026-12-05):**
  `codeView.foldCopy` is parked on local branch `r117-b-copies-foldrecord-parked` and removed from
  `r117-b-copies-rest`. `dropDriftedFolds` follows one rule with no extra stored state: any folded
  `NeedsTabGuard` item (copy or zero-text) named by `changedFolded` always unfolds (live items with
  text keep `editor`'s live-drift-only rule even after file fold/open). A copy or zero-text item
  never stays folded over unsaved edits; known limit: a copy's fold is not kept across a file
  fold/open (or job-B fold) when its open tab differs from the review load's text (safe side: it
  unfolds).
- **Mid-build paint `saidBadge` (reverted per front ruling):** resetting `saidBadge` for every owned
  copy tint in `commit()` caused a re-patch storm on already-badged copies and an infinite rebuild
  loop when `Patch` was refused (e.g., with a standing ghost). Reverted to `22398ff58`'s `commit()`
  behaviour with the 2 `TestZZPO6MidBuildPaint*` skips and second known limit restored for its own
  follow-up piece.


## Save before reload: a known limit (R115, front's ruling 2026-12-05, option B)

Within MaxFiles, a file saved, or taking in a disk write, before the review reloads has a clean tab
unlike the load. Until the review reloads by itself (pollTab marks it dirty; a few polls), a tick on
its copy part, a partly-live item or the file box is accepted over the new bytes, and an item ticked
earlier can be drawn done again. When the reload lands, the tick comes back lapsed, so no tick stands
over stale bytes once the writes stop. Kept as a limit: the owner reads after agents finish, and the
fix (refuse or hold ticks while a reload is due) traded away R103 promise 3, "a press is refused only
when its own lines changed", for this self-closing window. The fix after three review rounds is parked
on `reload-at-once-parked` (1a7fad0c2): reloadDue, tickJob.load, open tabs' disk state, +67 lines, no
per-file state. Skipped by name: the five TestZZCR8* tests in ui/zz_cr8_savebeforereload_test.go.

## Item context and Go declaration headings (2026-12-05)

- **Painted context stops at neighbouring items (`reviewdoc.Doc.NeighbourSpans`, `reviewcomp.builder.boundContext`):**
  on every build and reload, each live excerpt's painted `(before, after)` context is capped at the
  nearest neighbouring item of the same file (pure deletions produce no span so their anchor line
  stays available as context). Folds (`Snapshot.LiveSig`, hashing the union of painted lines and the
  unbounded shown range) and drift (`lv.shown`) both read the unbounded shown range, and only
  painting is bounded, so an edit on a neighbour's line within the default context (or on a grown
  or zoomed line) drifts and unfolds this item just as on `editor`. Pure deletions' removed rows
  are suppressed in neighbouring items (`reviewdoc.Doc.OtherRemovedCovers` over immutable per-build
  `frame.baseRems` checked in `tintRemoved` with zero per-excerpt state, keeping the anchor line as
  context and splitting merged cross-item diff blocks back to each item's own parts; zoomed
  excerpts are "the file" and skip suppression/splitting so every removed row paints in place;
  `TestZZICFBDeletedNeighbourRowsNotRepeated` unskipped; a removed run over 200 rows is tested
  as one item in `ui/removedmore_restated_test.go`, since 300 separate `var` declarations are 300
  1-row items). Accepted limit: deleting the gap line
  between two items repeats a line until reload (`TestZZICFBReaderDeletesGapLineNeighbourRepeated`
  stays skipped; fixing it would need drift-like bookkeeping on the painted context).
- **Grown and shrunk sides survive reload (`Source.readerCtx`, front's ruling 2026-12-05):**
  removing the earlier fallback snap-back regression against `editor` `db0fcddf1`, `Source.Grow`
  records the reader's per-side Show-more / Show-less count per unchanged item (`reviewdoc.ContentID`
  and excerpt edge `partRef` — first part for above, last part for below) on `Source.readerCtx`;
  `Zoom` does not write it. At each build commit (`commit`, `finishPatch` for `Patch`/`FoldFile`/`PatchReload`,
  and `EnsureDoc`), those counts are applied absolutely to the painted excerpt only (`composite.Excerpt.SetContext`,
  leaving zoomed excerpts untouched) for live and read-only copies across reloads and file fold/open,
  while untouched sides still stop at neighbours; a grown side may paint past a neighbour and never
  paints fewer lines than the default when a neighbour leaves, and a shrunk side stays bounded at
  neighbours without ratcheting when a neighbour comes and goes. Pruning is by item only: entries
  are dropped when the `ContentID` leaves the review or on `Close` (bounded by the item's part
  count; a merge then split restores what the reader set on that part as their own choice).
  No drift bookkeeping is added: `lv.shown`, the drift set, and `LiveSig` stay unchanged (`LiveSig`
  already hashes painted ∪ shown so folds still reopen on edits to grown lines).
- **Go declaration signature headings (`gounits.Analysis.UnitHead`, `view.HeadCell.Code`):**
  ungrouped top-level Go declarations show their first signature line (plus `"…"` if multi-line)
  painted in Go code colours (`goscan.ScanDecl`, lazily cached per visible `headLay`); grouped
  blocks, deleted Go files (1 item with path + `"deleted"`), non-Go items, and binary items keep
  their existing headings.

## One-shot review text off the tab (2026-12-05)

- `Control.serveReviewText` (`reviewtext.go`) uses the live review tab (`reviewPages`) only when
  `HasFile() && canFrame() && reviewShown()`; otherwise (`!HasFile()`, hidden review tab, pre-attach
  or hidden view via `SetFrameLive(false)`), it runs stateless `reviewTextOnce` off the UI thread
  without waiting on `Frame` or retaining `rtext.done`, `rv.sess`, `rv.shown`, `rv.sessionHead`, or
  composite slices.
- `reviewTextOnce` runs `loadReviewSpec` (shared with `loadReview`, `CarryFromStore: autoBase`) and
  shares the tab's `refineCoarseStep` to retry coarse builds with `reviewDeadline` within `ctx`,
  joining its loader goroutine before answering (full text or `*wire.Error`, never Stage-1
  `"list only"` partial text); a second ask builds again.
- Known limit: a cancelled one-shot answers an error only after the stage under way ends (~0.7 ms per changed file), as the tab's load does.
- Known limit (manager, 2026-12-05): each page ask is its own build. When a load stays coarse through all three tries (a loaded machine for 1+4+16 s, or a diff that never finishes), a later page can be another version and the read fails "changed": an error, never mixed pages; `--all` then repeats the tries per page. The three tries share the ask's own deadline.
- Known limit: a host hide (`SetFrameLive(false)`) between `serveReviewText`'s `HasFile() &&
  canFrame()` check and `c.do` makes that in-flight ask wait for its context.
- **The one-shot looks once (2026-12-13).** After its last load (not after a coarse load read
  again) the one-shot runs the tree look (`reviewMoved`, or `Config.ReviewMoved` for a host) on
  the load's own goroutine, so Close cancels it (`w.life`) and waits for it (`w.bg`). A change
  found heads the claim's lines with `claim.WithdrawnReload`; any other answer after a load with a
  change set whose look did not run to its end clean (an error, out of time, a panic, the 60 s
  of `reviewTextOnceLimit`, which only tests shorten, gone in the load) with `claim.NotCheckedReload` (round 1: only a look that returned clears it). A panic in the look reports as the
  review layer does (`layerPanicked("review", "review text look")`, outside Strict): the host's
  OnServiceDown once, or with none the strip note and the panic count; never OnPanic. The answer
  says NOT CHECKED and the editor goes on. Changed 2026-12-13 by the front's ruling after embed's
  TestEveryGoroutineHandlerReports refused the nil handler (the first form logged only);
  `runtime.Goexit` in the look is not a panic and reports nothing. It touches none of the pane's look state. The reload key's name is
  read with `keyNameIn` and the atomic capture flag: `keyName` is UI-goroutine only.
- Known limits: a write after the look read its path, or after the look returned, shows at the
  next ask; a load that used most of the shared 60 s leaves the look little time and answers NOT
  CHECKED over an unchanged tree; a stat-dirty file is hashed by an `io.Copy` with no context
  (`changeset/fromgit.go`), so a huge touched file or a stuck disk holds the look, and Close.
- The head is a line of page 1 (the base row's place), and each page ask is its own load and look.
  A later page asked with page 1's version is refused by `CheckVersion` when its look's head moved
  the hash; one asked with no version while its own one-shot has a head (`reviewTextIn.headed`) is
  refused `CodeBadRequest` with words to ask page 1 again or send page 1's version (front, round
  2): never a bare page after a look that did not run clean.
- General load errors in `Control.Show(AsText)` (both one-shot and live-tab) return `*wire.Error`
  (`CodeInternal`) so `kgz` exits non-zero, while `Workspace.ReviewText()` keeps `"Could not load
  review:"` for pane callers, and `off`/`baseGone` keep returning `v.Text` with `err == nil`.
- Deleted unused exported `ui.ReviewText(doc)` (`embed`'s `reviewTextEarly` was its sole caller).

## R117 A: binary files follow git's rule (2026-12-05)

- **One predicate everywhere (`changeset.IsBinary`), matching git:** a file side is binary if and
  only if its first 8000 raw bytes contain a NUL (`0x00`), checked before trimming any UTF-8 BOM.
  The same test applies to both old and new sides across `review/changeset` (`contentOf`, `KindOf`,
  rename/copy `newSignature`), `review/gitlist` (`blameBinary`), `review/reviewdoc`
  (`Excerpt.BinarySide`, `binarySide` for `LinesShortBinary` on whole-content parts),
  `ui/reviewcomp` (`fileTint.setBase`, `canTintCopy`), the file tab (`ui/changediff.go` `chgText` /
  `chgDiffSnap`), blame (`ui/blame.go` `isBinarySnap`), and replace across files
  (`ui/replace_files.go`).
- **The git list keeps git's numstat** (front's ruling B): for files marked `-diff` in
  `.gitattributes` the list shows no line counts while the review shows the diff; for a
  `working-tree-encoding` file the list shows git's counts while the review shows one binary row
  (review/gitlist/DECISIONS.md; the reconcile is parked on t3/r117a-gitlist-attrs-parked). Files
  such as lockfiles that repos mark `-diff` are what the Generated group is for.
- **UTF-16 change marks, a known limit:** a one-line UTF-16 file with no NUL in its first 8000
  bytes can get its tab mark at the wrong column range: the hunks come from the raw bytes, the
  lines from the decoded text, and some characters (上) encode with a 0x0A byte. Any UTF-16 newline
  holds a NUL, so only one-line files meet it.
- **Everything else is text:** invalid UTF-8 (Latin-1, stray invalid bytes, UTF-16BE without NULs),
  control bytes without NUL, and files with a NUL only past byte 8000 are diffed by line, take part
  in rename/copy matching, show invalid bytes escaped (`\xHH`), and trigger R14's `"hidden or
  unusual characters"` class (reporting the byte, e.g. `\xe9`). Binary files keep R81a's `"binary"`
  row (`"text → binary"` / `"binary → text"` when the two sides differ in kind). Accepted: large
  invalid-byte files (without NUL in the first 8000 raw bytes) make `kgz review text` large.
- **Unheld base branch dropped / unreadable base parked (`r117a-unreadable-base-parked`):** in a
  real change set, an unheld base (over `HugeBytes`) is `Content == Huge`, a whole-content replace
  with no line parts, so `fileTint` never reads an unheld base through `Options.Base` in real loads.
- **Skipped reviewer tests superseded by the 2026-12-05 git-rule ruling** (restated in
  `ui/binary_git_rule_restated_test.go`, `ui/reviewcomp/binary_git_rule_restated_test.go`, and
  `review/reviewdoc/binary_git_rule_restated_test.go`): `TestZZNeonBinarySymlinkControlTargetNotHidden`,
  `TestZZNeonBinaryControlTextTurnedBinaryShowsSuspicionInPane`,
  `TestHyd2ReviewPagesMixedBinaryAndTextSides`, `TestHyd2ReviewPagesBinaryEdgeCases`,
  `TestReviewTextBinaryIsOneLine` (`ui`);
  `TestZZB3LabelEveryStatus`, `TestZZB3StrayByteReasonsSayNotUTF8`, `TestZZB3PastCapMixedSides`,
  `TestZZB3MixedSides2000ItemsR102Flat`, `TestZZPO4BinaryBaseWithBOMPrefixGetsBOMBadge` (`ui/reviewcomp`);
  `TestZZNeonBinaryControlBytesShortBinaryOneLine` (`review/reviewdoc`).

## R117 B 3b: git's list as the review's source (2026-12-06)

- **Skipped by name** (`zz_skips_test.go`, files byte-identical):
  `TestZZR117b3b2FilteredFileWithEditPaintsOnlyTheEdit`, because a file tab runs no filter (R104) and a
  file git filters has no change marks (KNOWN-LIMITS); `TestZZSGFoldedCopiedFileBypassesPastCapGuard`,
  because copies are "added" (front's ruling 1) and its premise needs a copy with an old path.
- **Edited for wall time, not promise:** git's list takes longer in wall time than the walk did, so
  three tests that stepped frames without waiting saw work still under way.
  `TestZZCRSaidBadgeResetWithGhostCausesInfiniteRebuildLoop` waits for the look at the tree (its
  relist runs git, and Busy counts it). `TestZZRev2H6NoteTimedOnAnyFrameClock` takes the keys from
  the window: the file tab's caret, focused when git's list gives way (gitSwap's `syncFocus`), asked
  blink wakes. `TestTFWSCopyMarksBlanks` uses a store that does not watch: the 250 ms poll took the
  disk in during the longer reload.
- **The full load behind a save's rows** (front's speed ruling, one rule): a save's rows landing
  owe a full load (`rv.againNext`, with the poll and the frames begun and ended then); it starts
  at a poll where it is owed, no save's load is pending, and a frame has ended since the rows
  landed (or, no frame begun, a poll has passed: a host that paints none). Starting any full load
  pays it. A burst of saves owes one, after the last rows paint, never in the frame that lands or
  paints them. plainLine and ReviewDue count it; Busy only while the review is shown (as a due
  reload), and a frame asks for the next on its account only when the next poll starts it
  (`fullStarts`: hidden or off, it waits at rest). `TestR117b3bFullLoadComesAFrameAfterTheSave`,
  `TestR117b3bSaveAfterSaveDoesNotStarveTheFullLoad`, `TestR117b3blast*`.

## A tick reaches folded files (R121, 2026-12-11; replaced ruling C's "folded, not checked")
A file, section or head tick, and the item key, tick an item of a folded file (folded, opened from a
fold since the load, hidden, past the cap) on the loaded bytes. The only refusal is unsaved edits:
Snapshot.Drifted for shown lines, and changedFolded for the items of a file folded or opened from a
fold (foldedUnseen; cv.opened stamps an open until the next load), whose own lines cannot drift. A
file changed on disk with no open tab is ticked on the loaded bytes and lapses at the reload
(accepted). changedFolded refuses, never grants.
An item with no head in the painted snapshot (`Snapshot.Head` false) is compared with its open tab
the same way (t3/hidden-tick-nohead): no head means no rows of its own in the snapshot judged (a
hidden section's item, a folded file's item; a reviewed-collapsed Placeholder too, not reachable
from ui), so its lines cannot drift and the tab stands for them. With nothing hidden every item
has a head. Nothing is stored: the snapshot's own segments say it, so a patch or a mid-build hide
cannot leave it stale (a stored `hides` flag copied through splice went stale, 0eec8b21a).
Stricter than a shown item: any change in the hidden file's tab counts, not only in its lines.
The promise holds once a load's snapshot is painted; mid-build the tick refusal holds too. The
head's counts and Summary (progressNow) subtract one set, `lapsedShown`: the items the SHOWN
document holds ticked whose live excerpt drifted in the painted snapshot (at their own lines:
the drift set keeps every live excerpt, whatever its state) or whose file's open tab is not what
the load read (changedFolded: the whole file, for an item with no rows of its own), each once.
The painted document's state is never read, so a tick or an untick whose patch was refused
mid-build counts as the person left it, and the count is never negative (t3/done-same-doc; its
first form counted ticks the painted document lacked and judged the rest by the painted state).
While the painted document is of another load (a sliced reload's build: the old load painted,
the new one shown) the same set is counted, against the shown document (t3/head-one-doc-reload,
2026-12-13): the painted snapshot's drifted ids and its changedFolded ids that the shown document
holds ticked, no special case. Until then the head stood down there and subtracted the painted
document's own ReviewedDrifted from the shown document's counts, so lapses the reload had
already taken were counted twice ("-2 reviewed · 22 open" of 20). Both sources stay in:
changedFolded also marks visible rows (a file opened from a fold, a zero-text item, a copy, a
tab whose format moved), and a first form that left it out for those frames said Done over a
row painted "changed since loaded" (round 1's BIG; the front: a wrong number traded for a false
Done). Known limit, the safe side: changedFolded judges a whole tab by the painted load's text,
so for the frames of that build an untouched ticked item of a folded or hidden file whose tab
already holds the new bytes can read lapsed, then right when the build ends. The head stands
down to the painted snapshot's ReviewedDrifted only with no painted document or a nil ledger
(before the first snapshot). Section and file boxes are still judged by the painted document: a late
mark, never a false tick.
`kgz review text` says the same set (t3/text-lapsed-shown, 2026-12-14): while the review pane is
shown, frames are live and a file tab is open, no line of it says reviewed where the pane says
lapsed, or the reverse. `reviewTextIn` takes `lapsedShown` on the UI goroutine with the rest of
its input (sorted, part of `same`, so a changed set is a new build and a later page of the old
one is refused); both build paths read one derived copy of the rows (`reviewdoc.LapsedNow`): the
item prints "[!]", "changed since loaded" under its title, and its section line counts it out.
The shown document is not changed and nothing is stored. `Workspace.ReviewText` and `ReviewItems`
(the probes' and the demo's reads) keep the document's own text as loaded. Known limit: with no
file tab open the ask takes the one-shot path (`serveReviewText`'s `HasFile` gate) and answers
for what is saved on disk, so an unsaved edit made in the review pane is not in it (round 1's
BIG, pinned skipped: `TestZZTls1CloseLastFileEditInReviewPaneKgzSaysReviewed`). `LapsedNow` is
written for the rows ui lays out (no Placeholder, a section in one run, an item shown once).
The one-shot text (no pane shown, frames not live, or no file tab open) is read from disk and
cannot say per item what unsaved text touched (a whole-file compare would lapse an item for an
edit elsewhere in its file). It says so once, as a second head line under WITHDRAWN or NOT
CHECKED when one is there (t3/oneshot-tabs-head, 2026-12-14): "UNSAVED (edits in a.go, b.go are
not in this answer): reflects what is saved on disk", the first five names then "and N more".
The set is `UnsavedNow` (every open document whose text is not saved or whose save is in
flight, read from the documents under `mu`, any goroutine), taken last, as the answer is made:
an edit typed during the load is named, and a save landing in that instant can leave a file
named though the load read it (the safe side). It names an edit typed in the review pane with
no file tab open too. Item lines and section counts are the disk's and do not change; with
nothing unsaved the text is byte for byte what it was. A later page asked with no version is
refused under any head, as before; when UNSAVED is the only head the refusal says so ("open
files hold unsaved edits that are not in this answer (page 1 names them): …") instead of the
look's sentence, which would be false (round 1's SMALL).

## Call-order layout: a switch relayouts (Host lead 2026-12-09, LEAD-RULINGS)
Order Review by Calls / Order Review by Rank relay the session's current document in memory
(`Session.Relayout`, off the UI goroutine, no disk or mark-store read, cannot fail) and remake the
call order for its rows; the session keeps the layout for every later load. A relayout never runs
beside a load (`fitLayout`): a load in flight at a switch lands first and may show the old layout
for a frame before the relayout replaces it (accepted). Skipped by name as superseded
(`zz_skips_test.go`, files byte-identical), because a switch starts no load, so no stale layout
load exists: Neon round 1 `TestZZCallOrderReviewStaleLoadAppliesCancelledLayout`,
`TestZZCallOrderReviewFailedSwitchRetryNoOp`, `TestZZCallOrderReviewPlacesBinarySplit`,
`TestZZCallOrderReviewOrderRefusalMatchesRank`, `TestZZCallOrderReviewAgentOrderFoldedStopLanding`;
round 2 `TestZZCallOrderReview2StaleFirstLoadErrorSwallowed`,
`TestZZCallOrderReview2StaleLoadFailedFollowupBlocksMarking`,
`TestZZCallOrderReview2StaleTornLoadLeaksMovedBase`. Restated relayout-shaped in
`callorder_relayout_test.go`.
A relayout remakes the call order only while the order in force is of the load shown
(`rv.order.doc.Ledger == rv.load`: poll let that load in whole), so a switch after a torn load, or
during a coarse one read again, leaves the order as poll does. `sessCalls` moves only once
`Relayout` returns; a panic in it puts the choice (`byCalls`) back, so the command can be run again.

## A second process's references list (lookup-elsewhere-walk, host lead 2026-12-09)
- A references answer while another process holds gopls (`wire.NoteRefsElsewhere`) is the index's
  definitions, worded as definitions in every line; its list is titled "definitions of X (refs need
  gopls)". The cue can be cut from a long name's title; the title never reads as references (KNOWN-LIMITS).
- Skipped by name (`zz_skips_test.go`, files byte-identical):
  `TestZZElsewhereReview2RefsPanelTitleKeepsCueForNormalName`, superseded: the cue-first title it asked
  for read as references under the tab label's middle cut (round 3).
  `TestZZElsewhereReview3DefSaysElsewhere/no_definition`, an accepted limit, true before this branch:
  cmd-B with no index definition says "no definition found for x", the reason after " · " cut.
  `TestZZElsewhereReview3DefSaysElsewhere/one_definition`, an accepted limit: a by-name jump's strip
  reads as gopls's, the reason after " · " cut.

## A busy count never outlives its job (t3/lib-name-one-way, host lead 2026-12-09)
- A post that raised a busy count takes `postDone(done, fn)`: done runs first when the job runs, and
  alone when the close gate or Close drops it or it is posted after Close. A file read's landing is
  queued by `queueLand`; dropped or closed, `unland` forgets its flight before discarding it.
- Skipped by name (`zz_skips_test.go`, file byte-identical):
  `TestZZBusyAbortsReviewPanicInEarlierJobLeaksChecks`, the drain known bug (KNOWN-LIMITS, owner Host):
  after a caught panic in one job, `w.drain` drops the rest of the batch, their aborts unrun.

- **TestZZRev2F5StaleGoneTick is skipped by name** (`zz_skips_test.go`, the file kept byte-identical;
  Review lead 2026-12-10, round 2 on t3/f5-deleted-item-ticks). Gone is the last committed look's: a
  file re-created after the look that found it deleted, while the next look is held, can still take
  a tick on its deletion item; when that look lands the tick shows "1 lapsed". [rare] known bug: the
  window is one held look, and it corrects itself without a false tick standing.
- **Old Version Follows Review** (t3/old-follows-review, 2026-12-14; the smallest of four sized
  forms of a side-by-side view, notes/streams/review-split-diff-sizing.md): a palette command with
  no key, off at start, not stored. While on and the keys are in the review, each frame
  (`oldFollowStep`, after the frame's jobs) places the old version of the item the keys are on in
  the other side, as Open Old Version does, without taking the keys: it goes through `openEntries`
  with `rv.oldQuiet` set, which skips `leave` and the focus change and nothing else; the old tab's
  own caret goes to the place (as Open Old Version puts it), the review's caret and keys do not
  move, and a tab carried out of the review's side does not take the keys with it. The step stands
  down, and catches up after, while the review does not have the keys alone (a modal, the keys
  held off, a menu or the crumbs' list open) and while one pane shows (`oldOnePane`: `LayoutFile`,
  or two sides in a window too narrow for both; one side alone in a wide window is not that, the
  old version opens the second): beside the review is the point, and a tab placed unseen lost its place at the
  person's next act; turned on there, the strip says "on (needs two panes)". Known limit: an undo that jumps to another file's item with following on
  loses its post-undo highlight (placing the next old tab goes through `setCur`, which cancels
  it); the undo itself is done. Known limit: the step reads the last frame's layout, so a change
  of item in the very frame the window narrows to one pane places one tab unseen, which then
  opens at its top, not at the change. An item with no old
  version (added, binary, too large) leaves the other side as it is and says why in Open Old
  Version's words. A tab the step made for one file is dropped when it places another's; a tab the
  person opened by Open Old Version (before, or over one the step made) is never dropped. With the
  toggle off nothing here runs: the review pane is byte for byte what it was. Not done on purpose:
  rows of the two sides are not aligned, the sides do not scroll together, the wheel is not
  followed (only the keys' item), and the toggle is not remembered.

## The item step stops at an item with no text (2026-12-14, t3/step-reaches-textless)

A change that adds a file has a "whole file · changed" row with no text item. `itemStep` used to
stop only where a caret can go or at a folded head, so Next and Previous item passed that row:
tick, next, tick ended one row short for each added file, with "No more review items" and the
files' boxes empty (the owner's seat walk: 42 of 45). The step now stops at the head of an item
that has no text item in the snapshot (`hasText`), as at a folded one: the caret in no item, the
aim on that head (`landHead`), so the mark key ticks it and the next step goes on from it. An item
whose text is not built yet is not such an item and is passed as before. A row that cannot be
ticked (repository internals, a nested repository not examined, anything `Unmarkable`) is passed as
before too: the stop is for the mark key (reviewer's round 1). Tests: `itemstep_textless_test.go`,
`zz_srt1_unmarkable_step_test.go`.
## A narrow lane keeps its word (front, 2026-12-14, t3/lane-tabs-keep-word)

- Under `Space.Phone` the lane strip used to show the current lane's name with no count and
  every other lane as a bare number of open items: one pane read "Code" and "34", and nothing
  said what the 34 was (owner's-seat walk, 12-14). Now every lane keeps its word at every
  width; a lane drops its count only when word and count do not both fit
  its segment (measured in the fonts they are painted in). The bar under the word still says
  how far. No middle form (the front's word): no shortened count, no number-only lane.
  The fit rule holds at every width, not only under `Space.Phone` (the front, after round 1): at
  640 and wider with many lanes a count that did not fit was cut mid-number ("1067 of 1…"); it
  now drops. `Space.Phone`, left with no reader, is deleted.

## A search's results say "changed since search" (2026-12-15, t3/results-changed-sign)

A search results tab (`by == bySearch`, the search box's Show) adds " · changed since search" to its
header (`mbTitleOf`) while a file it holds is on disk not as it was when its excerpts were made:
its document's `SeenHash` moved from the one recorded, or a disk change waits or is being brought in
(`StampSure`'s sure is false: raw `SaveDiskChanged` (written and not yet merged, deleted, not a
file, asked about) even where `Status` says `SaveFailed`, or a merge or reload in flight). Asked as
the header is built in each frame that paints the tab, so a hidden tab shown again says it in its
first frame. Not sticky: bytes changed back to the searched ones clear it. Unsaved edits change no
hash: no sign; a save does.

- **Seen at every width** (`mbCounterOf`): the counter is `Warn` with a dot (a notice: search again)
  and shorter forms "changed since search", "changed": narrowed, the counts go first, then the
  name; with no room for its words the key line carries it, as a file's warning, and only for a
  results tab shown on the screen now (its side's body visible): a hidden side's tab never puts
  "changed" under another tab. Not seen: a window
  whose key line has no room for "changed" whole (about 135 px), and while a passing note has the
  key line (its few seconds), as for every carried warning. Also not seen (front 2026-12-16,
  accepted): a window so short (about 150 px wide, 110-160 px tall, or the find bar open there) that
  the header is painted with no room for the sign while the side's body is under `minPane`, so the
  key line does not carry it either. With two changed results tabs on two sides and no header room
  on either (about 270-310 px), the key line says "changed" twice (the second may be cut to "chan…").
- **When the hash is recorded** (`searchMoved`): only from a settled document (sure), at the fill
  for a file already open, when its read lands (the rebuild callback), or at any poll after, shown
  or not. A search run while a file's disk change waits (a cut's settle wait, a read's) records the
  hash the merge lands with, not the one before it: the sign shows until then (the excerpts are the
  live buffer, which is not yet the disk) and goes when it lands. Missed: a write between the
  search's read and the document's read or settling (so a file deleted while the tab's first read of
  it is in flight: the document opens as not on disk with no hash, and no sign shows); and, with no frames at all (none painted, no
  poll), a second write landed before the first poll after the settle.
- **Not seen**: a new file with new hits (no document held), the read-only copies past the
  `MaxFiles` cap.

## Fake clock (testing/synctest) in tests

`testing/synctest` is safe only in `ui` tests that start no subprocess and touch no review, git,
gopls or `embed` rig (in-memory stores and synchronous `surface` frames only, e.g.
`TestR75TheOutsideCountIsSeen` and `TestTheKeysAnswerOnlyThePaintedQuestion` for `view.settleCut`).
Even there trap (c) stays reachable: every `ui` Workspace colours list cells through `view/syntax`
(`ui/workspace.go:582`, `view/list.go:516`), so a GC mid-test can run a cleanup outside the bubble (not
seen: both tests pass `-count=3` under `GOGC=1`; review of mach/synctest-three).
No further `synctest` conversions are made without a new reason (front, 2026-12-17).

Six traps block broader use:
- **(a) `embed` rig no-op invalidates & 3 ms ticker:** `fakeHost.Invalidate`/`InvalidateAt` do nothing (`embed/fakes_test.go:102-103`) while `fakeSurface.loop` runs a `3 ms` ticker (`embed/fakes_test.go:125`), burning ~333 frames per fake second or hanging if removed.
- **(b) `safego.SetUnowned` across bubbles:** global `live` map (`embed/fault.go:118-127`) wakes other editors via `sync.Cond.Signal` (`embed/events.go:207`), which fatally crashes across bubbles.
- **(c) `runtime.AddCleanup` in `view/syntax`:** GC cleanups run outside any bubble (`view/syntax/syntax.go:231,484-505`) and panic when cancelling a bubbled context or stopping a bubbled retry timer.
- **(d) Mutex held across `gopls` write:** `(Front).send` holds `f.mu.Lock` across `AddFolders`/`DidChangeWatchedFiles` (`lookup/front/query.go:180-219`), and mutex waits are not durably blocking so the fake clock never reaches `WriteStall` (`lookup/goplsclient/client.go:701`).
- **(e) 2026 disk timestamps vs bubble year 2000:** `fromgit.go` compares real `lstat` mtime/ctime (2026) against bubble `time.Now()` (2000) in `writtenSince` (`review/changeset/fromgit.go:289,506,713`), marking every file changed during scan.
- **(f) `git cat-file` child blocked in `cmd.Wait`:** `review/gitlist` keeps a long-lived `git cat-file --batch-command` whose goroutine blocks in `_ = cmd.Wait()` (`review/gitlist/blobs.go:155`), an OS syscall that permanently freezes the bubble's fake clock.
