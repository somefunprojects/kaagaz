# 23. A table component: structure and content kept apart

2026-12-01, Claude, for the lead. Third form, after two attacks (end of note). Code cited is
`editor`, and form 0 (`md-table-oneview`, `796dd1cc8`, being built): a table with no caret in it
is drawn as a grid in place of its source; a caret in it shows the source.

## 1. What he asked for

> "what if we made structure and content as separate things in these components? I'm imagining a
> relatively clean interface of the editor more or less handing off view and control of what happens
> within the component to its own code. so... table component maintains the structure and knows how
> to render and edit within its view, adding rows or columns is a thing it exposes and controls,
> produces the markdown for the document to replace the text."

Rules of feel: (1) a selection from before to after a table deletes the whole table; (2) + on a
column and + on a row; (3) insert row, insert column; (4) a selection inside runs left to right
through the rows like text and does not delete structure if the row has anything in it; held
Backspace goes from the rightmost column to the leftmost, and an empty row goes on the next press;
(5) deleting a column is a button on the header, columns never go by themselves; (6) rows and
columns can be re-ordered; (7) cells allow markdown: links, backticks, lists.

## 2. What he gets, rule by rule, and the trade

| Rule | Where | How |
|---|---|---|
| 1 whole-table delete | today | a selection over all of a table's bytes deletes them; nothing to build |
| 2 + row, + column | L3a | + drawn on the resting grid on hover; a press runs L2's command |
| 3 insert row, column | L2, L3a | commands and keys (above, below, left, right); + between rows on hover |
| 4 selection, held Backspace | today, L2 | byte order is already row by row; L2's guard keeps pipes and drops an emptied row |
| 5 header delete button | L3a | an × on a header cell of the grid on hover; never automatic (L2's guard) |
| 6 re-order | L2 | move row (existing `moveLines`, `view/linecmds.go:118`) and move column; drag is cut |
| 7 markdown in cells | today | links, code, emphasis styled in source and grid (form 0 lays cells out with the line's spans); **lists: not at all** (GFM cells are inline) |

**The trade, plainly.** L1–L3a give every rule but 7's lists, with every byte drawn and no new
editing mode. They do **not** give "the component owns editing": while he types, he types in
lined-up source; the grid is the resting view, and its + and × only run commands. Editing inside the
grid itself is L4, a bet: it is where form B failed, and its census is large (5). Both attackers
judged form 0 + L1 + L2 the smaller promise; I agree, and add L3a so rules 2 and 5 do not wait for L4.

## 3. The lead's pokes (answers)

**a. One truth — agreed.** Text is the truth; structure is a parse per revision (`mdstyle.Cells`,
`view/mdstyle/block.go:176`, which skips `\|`). Each action is one transaction of the smallest
edits, never a regeneration or re-pad: Apply already splits and trims replacements
(`text/buffer/buffer.go:266-273`), but re-padding changes every row, so git diffs and agent edits in
the table would collide (`Conflict`, `buffer.go:131`). Table commands start a new undo group (as
`cut` does with `GroupNew`, `view/commands.go:784`), so "add row" never merges with typing. One
history only: VS Code notebooks keep a structure undo stack beside per-cell stacks and must glue
them (`notebookTextModel.ts:139-167` in Gemini's read); we never do that.

**b. The caret — a byte offset, agreed.** With pipes drawn as glyphs (L1–L3a) no caret stops are
needed. Stops matter only in L4, and then at every place a caret is made (`snapOff`,
`view/editor.go:417`; word and line motions; the press; the input method; an agent's selection).

**d. A selection across one edge — overturned again.** The last form broke the table (deleting the
break before it merges a paragraph into the header; attack 1). Now: deleting a selection that
crosses one edge deletes only the part outside the table, keeps the break at the edge, leaves the
table as it was, and says "table kept: select all of it to delete it". CodeMirror treats a replaced
block as one atom for outer edits (`atomicRanges`; Gemini's read); this is the same without atoms.

**e. Lists in cells — not built.** Lists mean `<br>` hacks or leaving GFM. Ask him only if he pushes.

**f. Structure guard (L2), at one funnel.** Every edit the person makes goes through `e.commit`
(`view/state.go:335`; 18 callers: typing, Delete, Backspace, cut, paste, word deletes). The guard
there, not per key, rewrites an edit that would remove an unescaped pipe or a delimiter-row byte of
a table: the cell texts it covers are cleared, the pipes stay; a body row it leaves with only blanks
and pipes goes whole; Backspace at a cell's start steps to the previous cell's end; the header row
never goes this way. Inserted text with a line break inside a table line becomes a space and the
status says so; Enter in a table line adds a row below. Agents' edits, undo, redo and a whole-text set
(`view/editor.go:359`) are not guarded; the input method and find-replace are (`view/ime.go`, `replace.go`).
Ragged rows: missing cells draw empty, extra cells draw in the last column (form 0's `gridCells`).
Add column at index k inserts at the k-th cell boundary of every row; a row short of k cells first
gets empty cells up to k; an outer pipe a row lacks is not added. "Even out rows" is the repair.
A command whose parse does not hold at the current revision does nothing and says so; a command
whose transaction conflicts with an agent's edit since (`Conflict`) does the same, never a retry loop.
Copy is the bytes. Several carets: typing works; table commands refuse with one line.

**g. Pointer — exists in parts.** `PointerMove` (`view/pointer.go:137`), cursor shape on hover
(`view/sticky.go:230-235`), hover over gutter marks (`view/list.go:2186`), press routing past the
caret (form 0's `offAtRowX` branch, `796dd1cc8:view/wrap.go:1166`). Nothing drags an object; cut.

**h. A diagram — its own design.** It needs one picture over many lines, drags that write on every
move with one undo at the end, and selection that is not reading order. Not this socket.

## 4. Lined up like tabs (L1), checked against the code

Each mechanism wants a byte in a drawn box: the seen mark (R84/R93, `view/painted.go:331`), the undo
mark (R110, `view/viewundo.go:355`), selection paint (`SelSpans`, `view/layout.go:230`, skips
`Adv <= 0`), aim (`view/painted.go:227`). Form B (`8e624b59f`, 8 BIG on `a9362e3e7`) hid bytes and
built rows one part per cell, which the row model does not allow (`rowRef.partAt`, `view/wrap.go:716`).

A tab is one byte with a box to the next stop and no glyph run (`view/layout.go:450-455`), drawn by
`paintTabs` (`view/tabs.go:76`); every mechanism above works on it untouched. In a table line each
pipe gets the same: a box from the end of its cell's text to the **column stop**, its `|` drawn dim
at the box's right edge. No hidden bytes, no stops, no ruling change: R83(c) as amended 2026-11-30
allows "drawn gaps (like tab stops)". A press in the gap goes to the nearer side, as on a tab
(`HitTest`, `view/layout.go:48-56`): left half, the cell's end; right half, after the pipe, where
the next cell starts. `layoutKey` (`view/layout.go:266`) is a map key and cannot hold a slice, so it
gains the stops as a string (like `md`, the run signature). Stops are measured from each line's own
layout, cached by the table's text and the width. Not lined up: RTL in a line (`hasRTL` shapes it
plainly, `layout.go:395`), or wider than the pane. Link URLs and folds want zero width, which fails
those mechanisms; they need a "hidden until the caret comes" ruling. Parked.

## 5. Landings, smallest first

Each sits on form 0; form 0's source is every landing's fallback, for limits (256 rows, 1024 cells,
list or quote, raw mode) and for text that does not parse as a table, never for "a mechanism the
code does not answer": a landing answers all of them before it merges.

- **L1 — source lined up while he edits.** ~150 GUESS. Promise: every byte drawn, editing exactly as
  source. Fallback: unaligned source. Rulings: none.
- **L2 — commands, keys and the guard.** ~400 GUESS: pure functions in `view/table` (text in, edits
  out, tested headless) ~200; the guard in `commit` ~120; commands and keys ~80. Promise: one
  transaction and one undo per command, smallest edits, never re-pads; the person's keys never
  remove a pipe. Fallback: a command refuses with one line. Rulings: R83 part 2 ("selection, copy and
  seen unchanged") gains "except that inside a table the person's edits keep its pipes".
- **L3a — + and × on the resting grid.** ~150 GUESS. Hover regions on form 0's grid, cursor shape,
  a press on a control runs L2's command (the caret then lands in the new cell, showing source).
  Promise: a control press is one command, one undo. Fallback: the controls are not drawn (commands
  remain). Rulings: none (controls are not characters).
- **L4 — editing inside the grid (a bet; only if L1–L3a are not enough for him).** ~1500 GUESS, design
  review first. The grid stays while the caret is in it; pipes as borders; cells wrap.
  Needs: a third kind of line beside short and long, and `.long` has **73 references in 8 files** of
  `view` (39 in `lines.go`, 18 in `wrap.go`; counted 2026-12-01, not "about 20"), each to answer;
  one rowtree row per grid line (form 0 splits the grid height over the line's wrap rows,
  `796dd1cc8:view/lines.go:1092`, which breaks caret paint and anchors once a caret is in a cell);
  comment boxes of table lines placed under the table, with `RevealBox` (`view/box.go:207`) revealing
  there; gutter marks on the grid row of their line. The socket, as CodeMirror's widgets have it
  (Gemini's read): editor → component: byte ranges (selection, find, comment, undo mark, composing
  text), carets, width, theme, hover; component → editor: per-line height known at layout time (not
  lazily; CodeMirror's heightmap rule), paint, byte → rect, point → byte as painted, caret stops,
  key commands that return edits or "not mine". Rulings: R83(c) allows a character drawn as chrome in
  its own box; R93 counts it as shown; R110 marks in a table are the component's.

## 6. What I would cut

Lists in cells. Drag re-order. Tab-separated copy. Partial-edge clearing (3d). A socket shaped for
diagrams. Column alignment from `:-:`. Retries after a conflict.

## Recommendation

Keep the file's text the only truth and grow tables on form 0 in small landings: L1 lines the source
up like tab stops while he edits (~150, no ruling change); L2 gives the table its own commands and a
guard in the one commit path so his keys never remove a pipe, one undo per action (~400); L3a draws
+ and × on the resting grid that run those commands (~150). That covers his rules 1–6, and 7 for
inline markdown, with every byte drawn. It does not give what he literally described, a component
that owns editing: he still types into lined-up source, and the grid is how the table looks at
rest. That is L4 (~1500, a new kind of line with 73 places to answer), and I would build it only if,
after using L1–L3a, he says typing in source is the thing that is wrong. Lists in cells are cut (not
GFM); drag re-order is cut (commands move rows and columns).

Three worst holes that stay open: (1) the look still flips between grid and lined-up source on every
entry and exit (cells wrap in one, not the other); (2) the guard changes what keys do inside tables,
and a `|` he types in a code span is structure under GFM, so it splits the cell; (3) agents' edits
are unguarded and can still break a table, which then shows as source.

What would show this is wrong: he uses L1–L3a and still says "I want to type in the grid" (then L4 is
the work, and the guesses above are too small to plan on); or L2's commands touch lines the action
did not name.

Attacked by Gemini twice and a fresh Claude once; Gemini read other editors. Changed: drawn
gaps instead of hidden bytes; L3 cut to the bet L4 and controls moved to L3a; the `.long` census
corrected to 73; poke d no longer breaks the table; "agent in flight" replaced by the parse at the
current revision and the buffer's `Conflict`; the guard moved into `commit`; ragged add-column
specified; `layoutKey` stops as a string; the L4 height model; line guesses raised.
