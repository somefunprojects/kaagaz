# 24. Hidden ranges: lines that exist but are not shown

2026-12-02, Claude, for the lead to rule on. Code cited is `editor` at `9db85c13b`.
Folding in file tabs, table typing-in-grid (23 L4), R114's start-folded files, the pinned file
header and the review's hide all need text that is present and not drawn. This note asks what one
mechanism would carry that.

## 1. What broke, grouped by the assumption it broke

All of R114 broke the review `List` (`view/list.go`, `ui/codeview.go`): a folded file was an
item of zero height. Form B and one-view broke the file `Editor` by hiding bytes. **No attempt has
hidden `Editor` lines yet**, so line numbers and find have never failed: they are untested, not safe.
The 16 BIGs (landing 2: 4; landing 3: 7 + 5; the status notes said 13 for landing 3, its rounds add to 12) fall
into two classes: walks that step past a fold one row at a time (A), and aims that land on a hidden
row (C). The table's last column says whether section 3's mechanism prevents a class by
construction (**built in**) or still needs a rule (**rule n**).

| Class: the assumption hidden rows broke | Broken by (finding) | Holder today | Under §3 |
|---|---|---|---|
| A. Every row costs work, so walking row by row is fine | R114 `FoldSkipperScrollTo…`, `CrossFromSkipsFoldedFile`, landing 2 `HugeFoldedMultiHunk…` (1.44M ticks a frame) | `view/list.go:610` scrollTo, `:2062` crossFrom, `:2315` itemNow | built in: the row tree skips a fold in one node |
| B. Distance between rows is their index gap | R114 r2 `ApplyHoldAcrossLargeFoldedFile` | `view/list.go:1104` applyHold | built in: row numbers come from the tree |
| C. A target (caret, hold, scroll, jump) names a visible row | R114 `FoldFileFromInside…`, `GitSwapPickedFoldedFile…`; form B `ClickAndPageLandOnDelim` | `ui/codeview.go:884` aimHead; `view/wrap.go:1268` prosePageMove | rule 1 |
| D. Every byte is a caret stop | form B `HomeEndAndDocStartEscapeRow`; one-view `KeyboardEntersGridOff` | `view/editor.go:417` snapOff; `view/wrap.go:1161` offAtRowX | built in for whole lines; rule 1 at the edge |
| E. A selection covers only what you see | form B `ShiftRightInvisiblePipeDelete`; one-view `SelectLastRowHidesSelection` | `view/state.go:335` commit | rule 2 |
| F. Acting on a head acts on what is under it | R114 `MarkKeyOnFoldedFileHead…` | `ui/codeview.go:1288` markFocused | built in: the header is an ordinary line |
| G. A comment's row can be reached | R114 `JumpToBaseCommentOpensFoldedFile` | `view/box.go:75` syncBoxes; `ui/basecomments.go:266` | rule 4 |
| H. Hidden text does not change (agent edit, undo, drift) | R114 `TickedStartFoldedOpensOnLiveDrift`; form B `R110UndoJoinMarkMissing`; `AgentEditInGrid` | `ui/codeview.go:677` dropDriftedFolds; `view/viewundo.go:355` | rule 3 |
| I. A press maps to bytes by painted geometry | form B `GridAimAfterColumnShift`; one-view `PressJitterSelectsSource` | `view/editor.go:803` hit; `view/painted.go:95` Aim | built in: hit → `Heights.RowAt` |
| J. SeenAsIs: painted means every byte in order | form B `WideTableClippedStillClaimedSeen` | `view/painted.go:280`, `:514` seenLines | built in: a range over a fold is not seen |
| K. Heights come from a line's own text and do not jump (scroll anchor) | one-view `FlipJumpsScroll`, settle tests | `view/lines.go:1087` lnAt; `view/wrap.go:1374` anchorRow | built in for heights; rule 5 for the anchor |
| Line numbers, find | never broken (never tried) | `view/editor.go:~1290` gutter loop; `view/decor.go:174` RevealOffset | built in (one loop); rule 1 |

## 2. How the editors in refs/ carry it

- **VS Code**: folds are line ranges plus a collapsed bit per editor (`foldingRanges.ts:63`),
  flattened into hidden areas; one projection per model line with a visible flag and prefix sums
  (`viewModelLines.ts:61,896`) maps model ↔ view. The caret is not atomic: any selection end that
  lands in hidden lines unfolds (`folding.ts:366`), so find and go-to need no code of their own.
  Edits: ranges grow at edges; a multi-line edit recomputes ranges and carries collapse state over.
- **CodeMirror**: a fold is a replace decoration (offsets) per view; the height map holds a
  replaced span as one block (`heightmap.ts:627`). A separate `atomicRanges` set snaps the caret to
  the edge in the motion's direction (`cursor.ts:140`); ranges map through changes and vanish when
  deleted. Unfold-on-search belongs to the fold extension, not the view.
- **xi, floem, gio, gvcode**: no folding. floem and xi have a visual-line mapping for wrap only.

## 3. The smallest mechanism

**It is mostly built.** `view/rowtree` already folds: `Fold`, `Unhide`, `HiddenRange`
(`view/rowtree/edit.go:453,484`, `tree.go:185`), with fold depth per line, hidden lines keeping
their measured heights, splices following folds, and "a fold that loses its header opens"
(rowtree DECISIONS 7–10). Nothing outside the package calls them. The tree is per `Editor`
(`view/wrap.go:54`) and `hit`, `rowAbove`, `Heights` already go through it.

**Stored thing:** none new. The per-view hidden set *is* the tree's fold depth. **Mapping:** the
tree's, one for all. **Mechanisms leaned on:** the tree, the `settle`/`revealCaret` funnel that
every caret change passes (`view/wrap.go:1572,1489`). **Places to change:** the frame's line loop
(`view/editor.go:1023`), which paints and numbers `first..last` one by one and must jump hidden
runs; `rowStep`/`motionLines` (`wrap.go:1200`, `motion.go:214`), which step by a line's own rows
and must step by tree rows; `resetTree` (`wrap.go:238`, nine call sites), which drops folds.

**Rules every feature inherits:**
1. The caret never rests on a hidden line. Up/down skip by construction. A caret placed by
   anything else (find, go-to, undo, an agent's selection, a horizontal motion) opens the fold it
   lands in, in `settle`. Line numbers stay the document's.
2. A selection may span a fold; both ends are visible; deleting it deletes the hidden lines.
3. A splice that touches a hidden line opens its stretch; the person's own edits never do (rule 1).
4. A comment card on a hidden line marks the header; revealing it opens the fold.
5. Folding moves a scroll anchor inside it to the header.
6. `resetTree` carries folds over when the line count is unchanged; otherwise they open.

**Cost:** state none; mechanisms two existing; special cases six rules, of which 1 and 3 do most
of the work; concepts one ("a header line and the hidden lines under it"). Windowed (review) editors
take no folds. Not for 23 L4: hiding bytes inside a line is another mechanism (caret stops,
CodeMirror's atoms); this one is whole lines only. Not the review `List`: that keeps its own
heights (`view/heights.go`).

## 4. First user: a gutter caret in file tabs

Fold ranges: `internal/godecl` already gives top-level declarations with `Line, End`, parsed by
go/parser, memoised per document (`view/document.go:77`, used by the sticky header). `goscan`'s parse
(`classes.go:31`) is discarded after classing and exposes no blocks; nested blocks and import groups
would need that parse kept, or brace scanning (`view/smartselect.go`) for other languages.

**Fallback if it is too big:** drop rules 3, 4 and 6 for one broader rule: *any edit to the file,
by anyone, and any tree reset opens every fold*. Folding becomes a reading aid that never survives
a change. It deletes the edit and comment questions; it keeps the loop, the step and rule 1.

**Honest folding without it:** none found. The nearest is a narrowed view of one declaration via
the existing `Window{First, Last}` (`view/window.go:31`): honest, already built, but it is "show
only this", not folding.
