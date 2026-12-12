# rowtree: decisions

What was chosen where `notes/design/05-text-view-rendering.md` §4.5–4.6 left room, where this
package departs from it, and what I am not sure of. Benchmarks are at the end.

## Shape

1. **One item kind for lines, not three.** The design lists `Run`, `Line` and `Hidden` leaves.
   Here a run is `{lines, rows per line, row height, fold depth}` and covers any stretch of lines
   that agree on those and have no blocks between them. A plain line run, a single measured line
   and a folded stretch are the same item with different numbers. Hidden lines keep their wrap
   count and row height, so unfolding restores the layout without re-measuring. A line may also
   have zero rows (see Markdown below).

2. **Canonical form, always.** After every edit there are no empty runs, no two adjacent runs that
   could be one, block groups are sorted, and hidden flags match. The tree is then a function of
   its content, not of the edit history: the randomized test compares the tree's items with a
   rebuild from the model, item for item (design invariant V9). The design's "compaction on idle"
   is therefore not needed. An edit that is undone returns the tree to its old size.

3. **Edits go through a window.** Each edit copies the items for the touched lines plus one line
   on each side into a slice, rewrites the slice with plain slice code, canonicalises it and
   splices it back. Only `cut` (split a run at a line), `canon` and `commit` know about the
   sequence layout; `Splice`, `Fold`, `SetWrap`, `AddBlock` are each a few lines on top. Before
   splicing, `commit` drops the unchanged items at both ends of the window, which keeps most
   edits inside one tree leaf (the tree's fast path).

4. **Heights are two sums.** A summary counts the visible rows at the default height separately
   from the pixels of everything else, so `SetDefaultRowHeight` (zoom) is O(1) and touches no node.

5. **Heights are integers, in 1/64 px** (`units.go`). The first version summed float64 pixels.
   An independent review showed what that costs: float addition is not associative, so a branch
   could promise a y that no prefix inside its child reached, and `At` then answered with the last
   line of the document; and `At(LineTop(i))` came out as line `i-1` for thousands of lines at a
   row height of 17.1. Tolerances cannot fix a wrong branch taken in a seek. Integers close the
   class: sums are the same in any order, so answers cannot depend on tree shape, and `LineTop`
   and `At` are exact inverses. A height is rounded to the grid once, on the way in. The grid is
   1/64 px because that is far below a device pixel at any scale factor and still leaves 2^47 px
   of range under the limit of decision 19. *Consequence for callers:* 17.1 is stored as 17.09375, and a painter must take row
   heights from the tree (`Line`), not from its own font metrics, or its rows drift from the
   tree's by up to 1/128 px each.

6. **Bad heights.** Negative, infinite and NaN heights panic at the API: they are caller bugs
   and there is no sensible layout to make of them. A finite height above `MaxHeight` (2^30 px)
   for one row or one block is taken as `MaxHeight`, and a positive height below one unit becomes
   one unit (so that "positive" survives rounding and zero keeps its meanings: default for a
   row, no height for a block). Every `Side` argument is checked. Sums are a different matter,
   see decision 19: they used to saturate, and no longer can.
   **Doubt:** the cap at `MaxHeight` is the one place left where a number given by the caller is
   changed by more than rounding. It is harmless to the tree (the stored value is what every
   query uses and what `Line` and `Block` report), and a test of the first round pins it, so it
   stays; refusing it like `ErrTooTall` would be more of a piece with the rest.

   The properties are asserted after every operation of the randomized test and the fuzz target
   (`consistent` in `model_test.go`), on heights like 17.1 and 33.33, including against a second
   tree of the same content cut into differently shaped nodes.

## Folds

7. **A fold adds no row.** `Fold(first, last)` hides `first+1..last`; `first` stays as the header
   and the view draws the placeholder at the end of its last row (VS Code and Zed do the same).
   The design's `Hidden{PlaceholderH}` is gone: there is no placeholder height to store.

8. **Fold depth instead of fold ranges.** Each line carries how many folds cover it. Nesting then
   works without the tree knowing any ranges: unfolding an outer fold leaves inner ones folded.
   The cost is that `Unfold` needs the range back from the caller, who has it anyway (the design
   keeps folds in a marker layer). `Unhide(line)` and `HiddenRange(line)` work without a range.
   **Doubt:** if the fold layer and this tree are edited by different rules they can disagree about
   a fold's extent after a splice; `Unfold` of a line that is not hidden does nothing, so a
   mismatch cannot corrupt anything, but a line could stay hidden one level too long. `Unhide`
   always gets out of that. Depth has a limit, `MaxFoldDepth` (65535). The fold that would pass it
   used to be dropped silently, so that as many `Unfold`s later the lines showed one fold early;
   it is now refused with `ErrFoldDepth` (decision 20).

9. **A fold that loses its header opens.** If a splice removes a visible line and the line after
   the gap is hidden, the hidden stretch after the gap is shown. Otherwise text would end up
   hidden under an unrelated line. This also keeps line 0 visible, so every hidden line has a header.
   It opens the whole stretch, including nested and adjoining folds in it. New lines are hidden
   only between two hidden lines, at the smaller depth.

10. **`Fold` and `Unfold` cost O(log n + nodes in the range)**, not O(log n), because each node in
    the range gets its depth rewritten. A 10,000-line fold over plain text is one node.

10a. **A header has a row.** See decision 21.

## Blocks

11. **Blocks are items in the same sequence**, between the runs: Above blocks before their line's
    run, Below blocks after it. A line with blocks therefore starts or ends a run. A block's
    line is not stored; it is where the block is.

12. **Order is `(Order, ID)` per side**, with IDs allocated by the tree in increasing order. It is
    a property of the blocks, not of insertion history, so blocks merged onto one line by a
    deletion have a defined order. **Doubt:** callers with their own IDs (comment thread IDs) must
    keep a map to `BlockID`. Caller-supplied IDs would be an easy change.

13. **Deleted lines never take blocks with them, and blocks never cross a surviving line.** The
    rule is in the package comment. My first rule kept a block's side at all costs, so at the
    start of the window a Below block jumped under the first surviving line. The scroll-stability
    property test caught that: something appeared below a row that had not been touched. Now the
    block stays in the gap and changes side instead. **Doubt:** the design says a marker sync pass
    re-places blocks whose marker moved. That pass may put a block somewhere else than this rule
    did (`MoveBlock` is there for it); until it runs, this rule decides.

14. **With no lines left, blocks stay** in the tree and attach to the next lines inserted. A
    buffer always has a line, so this should not arise; it exists so that "never vanish" has no
    exception and the fuzz target has no forbidden input.

15. **Blocks on hidden lines are kept with zero extent.** They carry a `hidden` flag that
    duplicates their line's state, because an item's summary cannot see its neighbour.

16. **Finding a block by ID uses order labels.** A block's position changes with every splice
    above it, and a persistent tree has no parent pointers, so an ID cannot map to a position.
    Each block has a label that only increases along the sequence; summaries carry the last
    label, which makes a label seekable; a second tree sorted by ID maps IDs to labels. Line
    splices touch neither. New labels go between the neighbours' (at most 2^32 above the
    predecessor, so appending in document order never narrows a gap). When a gap is used up, all
    blocks are relabelled: O(nodes), reached after about 32 insertions into one shrinking gap.
    **Doubt:** that relabel is a pause of a few ms at 100k blocks. A local relabel would bound it; I
    did not build one because the pattern that triggers it (each new block sorting before the
    previous, on the same line) looks rare. The idea of dense order keys in a sum-tree is the one
    the design credits to Zed's anchors; no Zed code was read for this package.

## Markdown (note 07 §3.9)

- **R1, zero-height lines that are not folds: `SetWrap(line, 0)`.** A line with zero wrap rows
  starts no row and has no height. It needed no new state: it is not hidden, so its blocks show,
  `Splice` gives new lines one row (but see decision 22), and none of the fold rules look at it. The one
  thing that assumed "no rows means hidden" was `HiddenRange`, which found the ends of a hidden
  stretch by row arithmetic; it now walks the stretch's nodes, O(nodes in the stretch).
  That "no new state" was half true: the second review found three places where a line without
  rows met something that assumed a row (decisions 21 to 23).
- **R2, hiding a range with its first line:** `SetWraps(first, last, 0)` plus a block Above
  `first`. Not built as a fold on purpose: a fold that hides its header would break "line 0 is
  never hidden" and the header-loss rule would open it whenever the line above was deleted.
  **Doubts:** the lines' wrap counts are forgotten, so opening the widget means laying the lines
  out again (the group does that anyway); and blocks attached to lines inside the range still
  show, below the widget. If they should not, the caller must move or resize them.
  Lines spliced into the range have no rows either (decision 22). The range cannot take in a
  fold header while the fold is closed: that is refused, and the caller opens the fold first
  (decision 21).
- **R3, arbitrary per-line height:** one row with `SetRowHeight`, as before.
- **R4, anchors by byte:** `Anchor{Pos, RowStart, HasRowStart}` with `AnchorAt` and `AnchorY`. The
  tree has no bytes, so both take a function from the caller: one says where a row starts, the
  other which row a byte is in now. The caller moves `RowStart` through buffer edits with a
  marker. **Doubt:** this is a thin convenience; the same can be done with `At` and `Y` alone. I
  kept it thin because the mapping from bytes to rows belongs to the group layouts.
  `AnchorAt` asks for the byte of a row only if the row exists (decision 23).
- **Not added:** a "which lines are estimates" set (R5, the note keeps it outside the tree).

## Scroll positions

17. **`Pos` is both the answer of `At` and the scroll anchor.** It differs from the design's
    `Anchor` in two ways. It has no marker: the tree knows lines, not bytes, so the caller carries
    it through buffer changes with `Pos.Splice` (same right bias as the prototype's `MapEdit`).
    And it can name a block: a view scrolled into a tall comment thread is anchored to the
    thread, which survives the deletion of its line.

18. **What is promised** (`pos_test.go`, `review_pos_test.go`): after any operation confined to
    lines above a `Pos`, the same content is at `Y(pos)` and at every distance below it; after any
    operation on lines below, `Y(pos)` is unchanged. For a `Pos` inside a block only the place
    itself is promised, since a splice can sort other blocks onto the same line next to it.

## No undefined states (second review)

The second review found four things, and they are one thing: states the package could be put in
and had no answer for. The earlier rounds answered such states one reported case at a time, with
a number that stops (saturating sums, a fold depth that sticks at 65535) or a default that names
something that is not there (line 0, row 0 of an empty window). The rule now: **every state a
tree can be in is one for which all the promises in the package comment hold, and an edit that
would lead anywhere else is refused, with an error, and changes nothing.** Nothing is clamped
to get there, with the one exception named in decision 6.

19. **Overflow is impossible, not handled.** A window is at most `MaxTotalHeight` tall: 2^47 px,
    2^53 units. The argument is short. Every edit ends in `Tree.settle`, which refuses a tree
    whose total is above the limit (zoom makes the same comparison in place). While an edit is being computed, sums still stop at the
    int64 maximum (`plus`, `times`), but that is now only how an overflow is noticed: heights are
    not negative, so a total is at least as large as any sum that is part of it, and a sum that
    stopped, or is merely above the limit, puts the total above the limit. So in a tree that has
    left `settle`, every sum any query can form is at most 2^53 and was computed without
    stopping. Hidden lines and blocks are not in any sum; they are counted when an edit shows
    them (`Unfold`, `Unhide`, a `Splice` that removes a header, `MoveBlock` to a visible line),
    and that edit is the one refused. Row counts cannot overflow either: 2^31 lines of 2^31
    rows.
    The limit is 2^53 and not 2^63 so that the float64 forms of the API are exact as well:
    there is then one set of numbers, spelled as `Units` or as pixels (decision 24).
    What it costs: one comparison per edit; and the summary keeps its two-part height, so zoom
    is still O(1), checked against the same limit. `times` now detects overflow with a 128-bit
    multiply instead of a division.
    *The old behaviour and its tests.* `TestHeightsAreOnAGrid` ended by building 2^31 lines of
    2^31 rows of 2^30 px and asserting that ys "stop growing". That is the state the review
    showed to be wrong (`TestZZReview2SaturatedQueriesDisagree`: all lines past the point report
    one top). Those six lines now assert the refusal instead. Two of the review's own tests,
    `TestZZReview2SaturationExact` and `TestZZReview2MaxEverything`, pin the same saturated
    values (they were written as "PASSES: the cap holds") and cannot pass together with the
    failing one by any rule that does not look at the line count; they fail now, and are left
    as they are.

20. **A refusal is an error on the tree, not a second return value.** `Err()` on the result;
    the result is the tree the edit was applied to. Reasons: `ErrTooTall`, `ErrFoldDepth`,
    `ErrHeaderRows`, wrapped in `*EditError{Op, Err, OutOfStep}`. The error is carried by every
    tree made from that one, so `t = t.A().B().C()` can be checked once, and the first refusal
    is the one kept. A tree with an error still takes edits, except after a refused `New` or
    `Splice`: then it no longer has the caller's lines, line numbers mean nothing to it, and it
    refuses everything else too (without looking at arguments, so nothing panics on a line
    number that was right for the text). The caller makes a new tree.
    **Doubt:** Go would have these edits return `(Tree, error)`. They do not because every edit
    is called as an expression by the view and by three test suites that may not be edited, and
    because an error that is returned separately is one `_` away from the silence this round
    is about, while this one stays on the value. But a caller who never asks `Err` learns
    nothing; the view must ask (once a frame is enough).
    More than `MaxLines` lines is a refusal since review 3 (decision 25); rows above MaxInt32
    for one line still panic (an argument, which the view clamps).

21. **A fold's header has a row.** The package said every hidden line has a visible header and
    that the view draws the placeholder "at the end of the header's last row", and then let the
    header have no rows (`SetWrap(h, 0)`, a widget range over a header, `Fold` under a line
    without rows). The invariant now, checked by `consistent` after every random operation: the
    line above a stretch of hidden lines is visible and has at least one row. It is enforced
    in one place, `commit`, on the window every edit already has (`headless`): a window holds
    a line more than the edit touches on each side, so every pair of neighbours that can have
    changed is in it. Refused with `ErrHeaderRows`: zero rows for a header; `Fold(first, ..)`
    when `first` is visible and has no rows; an `Unfold` that would show a line without rows
    and leave the next line hidden. `Splice` cannot break it: where it removes a header the
    fold opens (decision 9); the check is on for it all the same.
    Refusing rather than repairing (opening the fold, as for a lost header) is what the
    review's test asks: after `Fold(2,6).SetWraps(1,2,0)` line 4 must still be hidden.
    **Doubt:** RULINGS R4 lists "folds with zero-row headers" as something flows will need. This
    does not build it and does not close it: it is one check and one error, and the day there
    is an answer to "where is the placeholder of a fold whose header starts no row" (probably:
    on the row the header's text is in, which the flow knows and the tree does not) the check
    goes. Until then a flow that folds must fold from a line that starts a row.
    **Doubt:** a row of height 0 counts as a row. A row height of a line's own cannot be 0
    (decision 6), but a default row height of 0 makes every default row 0 px tall, headers
    included. Then no text shows at all; I did not make that an error.

22. **Lines spliced in between two lines without rows have no rows.** Both neighbours, the line
    before the gap and the line after it, must have zero rows; hidden or not does not matter.
    Anywhere else new lines have one row as before. The reason is that "lines 5..12 are behind
    this widget" is state the tree does not have: it only has per-line zeros, so the one sound
    reading of a line that arrives between two zeros is that it is inside whatever they are
    inside, as a line between two hidden lines is hidden. The caller that made the range gives
    the lines rows when it lays the range out again; R4's "re-lay-before-paint contract after
    Splice" is still the caller's to keep, and this only makes the state in between a sound
    one (no text showing in a widget, no rows appearing in the middle of a flow).
    This reverses what `TestLinesWithoutRows` asserted in the first round ("new lines are
    ordinary lines, even between two lines without rows"); that assertion is changed, and the
    review's model (`z2model.fresh`) still has the old rule.
    **Doubt:** at an end of a range (one neighbour with rows) new lines get a row and show.
    For a widget range that is right or wrong depending on whether the caller thinks the line
    is inside; only the caller knows.

23. **`AnchorAt` asks only about rows that exist.** When nothing has height `At` answers line 0,
    row 0, which is a row only if line 0 has one. `HasRow(line, row)` says so; `AnchorAt` asks
    `rowStart` only then, and the anchor is otherwise by line and row. `At` itself keeps its
    answer (four test suites compare it with `Pos{Dy: y}`), and its comment now says that the
    answer can name a row that is not there. `Exact.At` reports it as `ok == false`.

24. **One contract: `Exact`, in `Units`.** `Units` (int64, 1/64 px) is exported, and
    `Tree.Exact()` has exactly the methods of the view's `Heights`: `Count`, `Top`, `Height`,
    `LineAt`, `Total`, `Rows`, `RowHeight`, `RowTop`, `RowAt` (and an `At` that also gives the
    top). The view's `treeHeights` adapter, which converts float64 pixels back to units, can go:
    with `type Units = rowtree.Units` in the view, `tree.Exact()` is a `view.Heights`.
    The float64 methods stay, because the view calls them and because with decision 19 they
    are exact: the same integers divided by 64. The float32 methods stay only because three
    test suites call them; they are marked as a lossy convenience and nothing uses them.
    *The test that cannot pass:* `TestZZReview2HeightsContractIsStale` asserts that `Tree` has
    `Top(int) float64`, `Height(int) float64`, `LineAt(float64) int`, `Total() float64`: the
    view's contract as it was before commit 9b3ecc3 made it `Units`. The same package's
    `zz_review2_model_test.go` compares `t.Total()` and `t.Top(i)` with `float32` values and
    calls `t.LineAt(float32(y))`, which compiles only if they are float32. No `Tree` satisfies
    both files, and the interface the test names no longer exists.

### What the review's tests say now

Pass: `SaturatedQueriesDisagree`, `AnchorAtAsksForMissingRow`, `FoldHeaderWithoutRows`,
`SpliceInsideZeroRowRange`, `AnchorThroughReflow`. Fail, untouched, each because it asserts
the behaviour one of those four reports as a bug:

| test | what it still asserts |
|---|---|
| `HeightsContractIsStale` | float64 `Top`/`Total`; see decision 24 |
| `SaturationExact`, `MaxEverything` | sums that stop at the int64 maximum; decision 19 |
| `Model`, `ModelDeep` | `rowStart` asked for line 0, row 0 of a window without rows (`asked != (got.Block == 0)`); new lines always one row (`fresh`); zero rows for a fold header accepted |

The package's own randomized model (`model_test.go`, `random_test.go`, and the fuzz target) has
the new rules and is the stronger of the two for them: it applies each `SetWrap`, `SetWraps`,
`Fold` and `Unfold` to a copy of the model, expects a refusal exactly when the copy breaks the
header rule, checks that a refused edit returns the same items, and compares `Exact`, `HasRow`
and the anchors after every operation. `TestRandom` fails if a seed never met a refusal or a
splice between lines without rows (17 to 32 and 4 to 28 of 3000 operations, on the eight
seeds). The review's model, with those three expectations changed in a copy outside the
repository (a diff of 28 lines), passes `Model` and `ModelDeep` against this tree.

## Review 3 (2026-11-20, ruling R17): refuse, never panic; no answer that names nothing

25. **`MaxLines` is refused, not a panic.** `New(lines > MaxLines, ..)` and a `Splice` that
    would hold more return the tree they were given (for `New`, a tree without lines) with
    `ErrTooManyLines`, out of step like any refused `New` or `Splice`. The class: a limit
    is refused when a caller can reach it with arguments that are each right for the text it
    has. That is true of all four named limits now. What still panics is an argument that is
    wrong whatever the tree holds (a negative count, a line past the end, NaN, a row count
    above MaxInt32 for one line). `TestPanics` had the two `MaxLines` cases as panics; they
    moved to `TestTooManyLines`.

26. **No refusal is dropped.** A refused `Splice` took the place of an earlier refusal,
    because it is the one the caller cannot go on from. It now carries the earlier one
    (`EditError.Earlier`), `Unwrap` gives both, and `errors.Is` finds either. The chain has at
    most two links: only an out-of-step refusal replaces, and after it the tree takes no edit.
    **Doubt, the class R11 leaves open:** height is counted only when it shows, so a hidden
    line accepts any height and the refusal lands on the edit that shows it, which can be the
    `Splice` that removes the header. Refusing at the edit that sets the height would need a
    second total (height if everything were shown); not built.

27. **`Exact.RowAt` and `LineAt` name a row that exists whenever the window has one.** For a y
    inside a block they answered the block's line, row 0, which is no row when that line has
    none: the package's own recipe for a widget over a range of lines. Now: the block's line,
    row 0, if that row exists; otherwise the last row above the block (its top is at or above
    y, as for a y inside a row), otherwise the first row below; 0, 0 only if the window has
    no row at all. `model_test.go` has the rule (`rowBeside`) and checks `HasRow` of every
    answer. `Tree.At` is unchanged: it names the block.
    *The test that cannot pass with it:* `TestZZReview2Model` and `ModelDeep` assert
    `Exact.RowAt(y) == (line, row)` of `At` for every extent, blocks on lines without rows
    included (`zz_review2_model_test.go`, the comparison after `Exact.At`). That is the
    behaviour `TestZZReview3RowAtNamesMissingRowInWidget` reports as the bug. They pass up to
    the first such block (seed 1 step 30) and are left as they are; the package's own model
    covers the rest of what they cover, after every operation.
    **Doubt:** for a block above a line that has rows the answer is still that line's row 0,
    whose top is below y: "the row containing y" has no true answer inside a block, and
    `Heights` cannot say "block". A view with widgets needs `Exact.At`, which says it.
    **R21 (front, notes/RULINGS.md):** settled as above. The review-2 comparison now asserts
    exactly this rule for blocks on rowless lines (not skipped), equality with `At` elsewhere.
    The view's `treeHeights.RowAt`/`LineAt` went through `Tree.At` and handed `Editor.hit`
    and `setScrollU` a hidden line; they now use `Exact` (`view/rowat_block_test.go`).

28. **`Y(At(y))` is y for every y at or below the top of the window.** `Dy = y - top` and
    `top + Dy` each round once y is off the tree's grid (2^48 px and more). `At` now looks for
    the Dy that gives y back (`dyTo`: up to four neighbours), and where there is none
    (rounding to even skips y) answers the first place of the window, whose top is 0, so Dy
    is y itself. **Doubt:** "the last place" is thereby not what a y beyond 2^48 px always
    gets; nothing distinguishes rows at that distance. `Exact.At` (units) never had the case.

## Not done

- **Per-row heights within a line** (a prose line whose rows differ). A line has one row height.
- **`maxW`, `Est` and block kinds** from the design's sketch: horizontal extent, estimate
  tracking and kinds are not vertical layout. `estLines` would be one more summary field.
- **A bulk setter of different wrap counts** for a range. `SetWraps` sets one count on a range;
  the wrap refiner, with a different count per line, still pays one edit per line.
- **A transient (batch) editor** on `sumtree.Mutable`, which would cut the per-edit cost several
  times for bursts. Each edit here is persistent.

## sumtree: what was missing

No bugs found; the randomized tests put a few hundred thousand splices through it.

- **No cursor at an item index.** A window keeps two cursors so that it can compare and seek
  later; a `CursorAt(i)` would have been simpler.
- **`Seek` with a wide summary is slow.** A 40-byte summary made a seek cost 530 ns; `SeekBy` with
  a 24-byte measure costs 200 ns. But `SeekBy` leaves the cursor's `Prefix` stale and
  `SeekForward` takes only whole summaries, so the measure has to carry everything the caller
  wants and four measures were needed.
- **Persistent `Splice` allocates in proportion to the summary size**: a branch is 17 summaries,
  1152 bytes here, and an edit copies one per level. This is what the edit benchmarks measure.

## Benchmarks

Apple M4 Pro, Go 1.26, 5,000,000 lines, every position uniformly random, so cache-cold.
`go test -bench . -run xxx`; `go test -run Footprint -v` for the sizes. Read them as ±10%: other work was running on the machine.

Targets: query < 300 ns, single edit < 2 µs, plain file < 1 KB.

| | plain | 1% wrapped | 100k blocks | 10k folds |
|---|---|---|---|---|
| tree nodes | 1 | 98,833 | 199,016 | 20,001 |
| heap held | 0.95 KB | 9.1 MB | 22 MB | 2.6 MB |
| `LineTop` / `RowTop` / `LineHeight` | 53 ns | 215 ns | 240 ns | 173 ns |
| `At(y)` | 54 ns | 226 ns | 252 ns | 182 ns |
| `RowOf` / `RowAt` | 46 ns | 197 ns | 224 ns | 160 ns |
| `Block(id)`, `Y` of a block `Pos` | | | **421 ns** | |
| `Splice` one line in or out | 0.41 µs | **2.1 µs** | **2.25 µs** | 1.9 µs |
| `SetWrap` | 0.44 µs | **2.2 µs** | **2.4 µs** | 1.9 µs |
| `Fold` 30 lines | 0.43 µs | **2.8 µs** | **3.6 µs** | **2.1 µs** |
| `AddBlock` | 0.58 µs | **2.8 µs** | **3.1 µs** | **2.4 µs** |
| `ResizeBlock` | | | **2.4 µs** | |
| `RemoveBlock` | | | **6.4 µs** | |
| `SetDefaultRowHeight` | 2 ns | 2 ns | 2 ns | 2 ns |

These are with integer heights (decision 5), which cost nothing measurable against the float
version: the same within noise, on a quieter machine (load 3 to 5).

Bold misses its target.

- **Queries by line, y or row meet the target.** They did not at first (530–630 ns): see the note
  on `Seek` above.
- **`Block(id)` misses** because it is two seeks, one in the index and one by label.
- **Edits miss, by 0–25% for line edits and more for block edits.** The time does not depend on
  the tree's size (20k nodes cost the same as 200k); it is the allocation of about 6 KB per
  edit, one leaf and four branches of 1,152 bytes copied, at roughly the rate `sumtree`'s own
  persistent splice shows (1.0–1.2 µs for 3–4 KB with a 16-byte summary). Narrowing the summary to
  32 bytes with int32 counts would save about 8%; I judged that not worth a 2^31 row limit. The
  real fix is a batch editor on `sumtree.Mutable` or a smaller fan-out for wide summaries.
  Block edits also pay for the index tree, and `RemoveBlock` merges the runs around the block,
  which often takes the tree's slow path.
- **The plain file holds about 0.95 KB** (one 16-slot leaf of 48-byte items, in the 896-byte size
  class, plus the root's totals). Building it allocates 1,024 bytes.

### After the second review

Same machine, with other agents' work running on it, so the two binaries were run in turn and the
fastest of two or three runs is given. The checks of decisions 19 to 21 are one comparison and
one pass over a window of a few items per edit.

| | before | after |
|---|---|---|
| queries, all four states (`LineTop`, `RowTop`, `LineHeight`, `At`, `RowOf`, `RowAt`, `Block`, `Y`) | 44–412 ns | −5% to +3%; `At` on a plain file 54.9 → 57.6 ns (+5%) |
| `Splice`, `SetWrap`, `Fold`, `AddBlock`, `ResizeBlock`, `RemoveBlock`, all four states | 0.44–6.5 µs | −7% to +5% |
| typing (insert then delete a line, repeatedly) | 0.85 / 3.71 / 3.93 / 3.39 µs | 0.88 / 3.68 / 3.88 / 3.37 µs (+3%, −1%, −1%, −1%) |
| `SetDefaultRowHeight` | 1.8 ns | **7.1 ns** |

Zoom is the one number that moved by more than 10%: it was two instructions, and is now a
comparison of the new total with the limit (when the row grows), on the root's summary. It is
O(1) as before. Allocations per edit are unchanged throughout.

## Comment boxes (ruling R33, 2026-11-20)

The tree is unchanged. `box_test.go` states what R33 leans on, as properties of blocks that
were there but not pinned by a test of their own: a Below block moves no line at or above its
line and every line under it by exactly its height (open, resize, close, on random trees);
blocks under one line stack by `Order`; a block follows its line through splices above and
sits under the last row of a wrapped line; a y inside it is `At`'s block and, for `RowAt`, a
row of its line. **Doubt:** `RowAt` names row 0 of the block's line, not its last row, also
for a Below block; the view's scroll anchor copes (view DECISIONS L10), but "the row just
above" would be the more natural answer for Below.
