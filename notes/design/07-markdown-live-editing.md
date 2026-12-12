# 07 — Markdown live editing: one view that reads like a document and edits like source

Status: design study, 2026-11-19. No production code. Builds on 01 (buffer, markers, rebase),
05 (text view, row tree, surface port) and 06 (composite document). Read against
`view/rowtree/` as it stands today (`doc.go`, `item.go`, `tree.go`) and `view/layout.go`.

Licences: Zed `crates/editor`, `crates/markdown`, `crates/markdown_preview` are GPL and Helix is
MPL, so they are described in my own words only. CodeMirror and VS Code are MIT. Paths are
relative to `refs/`.

How the evidence was gathered: three sub-agents read the refs and the web; I spot-checked the
line numbers marked ✓ myself. Web research was partial (discuss.codemirror.net rate-limited the
fetches). Anything marked **(unverified)** is from memory or a search snippet and must be
checked before it is relied on.

---

## Summary of decisions (one screen)

1. **The buffer holds plain markdown and nothing else.** There is no serializer anywhere, so the
   editor cannot normalise a file. Typing changes only the bytes typed. Structured commands
   (toggle checkbox, add table row, indent list item) are ordinary transactions that touch the
   fewest bytes they can, and each is property-tested for that.
2. **Markup falls into three classes with three reveal rules.**
   - *Line prefixes* (`#`, list markers, `>`, checkbox, fence lines) live in **fixed-width
     slots** in the indent. Showing the raw text in the slot never moves the content.
   - *Inline delimiters* (`**`, `` ` ``, `[`…`](url)`) are hidden and **revealed when a caret
     touches their node**. Reveal can shift text on the caret's own row; it never moves the row
     vertically, never happens under a held pointer, and never during IME composition.
   - *Replaced blocks* (image, math block, diagram, folded directive) open and close **on
     intent** (Enter, double-click, Esc), not because a caret walked past.
3. **A caret is always a real source byte offset, and reveal follows the caret.** We never snap
   a caret out of hidden markup; a caret that lands there (search hit, agent edit, undo) reveals
   the node. So a caret never crosses or sits in text the person cannot see.
4. **The line-keyed row tree is kept as the vertical index, but the line is the wrong unit of
   layout.** Layout is done by **groups**: a *flow* (a paragraph, possibly several source lines,
   wrapped as one), a *table*, a *code grid*, a *folded widget*. A group lays out its line
   range and reports one height per source line to the tree. The tree needs three additions
   (§3.9): zero-height lines that are not folds, a fold that hides its header line too, and
   scroll anchors on a row's first byte instead of `(line, row)`.
5. **Tables fit the tree vertically because a GFM row is exactly one source line.** What the tree
   cannot hold is the two-dimensional part: column widths, cell geometry, cell-to-cell caret
   movement. That lives in a table group. Column widths are **latched while the caret is in the
   table**; they resolve only at commit points. Table source is never re-aligned automatically.
6. **We write our own parser.** Block structure is parsed eagerly and incrementally into a
   persistent tree with relative extents; inline structure is parsed lazily per leaf near the
   viewport. Reparse restarts at the leaf before the edit and stops at the first block start
   whose container state matches the old parse. Link reference definitions are handled with a
   global map plus a generation check on cached inline results, never a full reparse.
7. **View state hangs on markers, not on parse nodes.** Latched column widths, open widgets,
   measured image sizes and per-block horizontal scroll survive any reparse and any agent edit
   because they are keyed by a marker at the block's start.
8. **A durable document is one markdown buffer; its interactive items are fenced blocks.** This
   overrides part of note 06 (which gives each prose item its own small buffer). Live state
   (agent status, comment text) never lives in the file; the file holds references.
9. **Budgets:** same 2 ms p99 view CPU per keystroke as code. A fence typed at the top of a
   50,000-line document is the worst case: the synchronous part stays under 1 ms and the rest
   converges in the background.
10. **Three riskiest unknowns:** whether touch-reveal feels calm; whether flows over a line-keyed
    tree stay correct and cheap; whether the restart-and-converge rule for incremental block
    parsing is actually sound. Each has an experiment that costs days, not weeks (§10).

Where this brief's assumptions are weak, said plainly:
- "No mode switch" cannot be absolute. A table has an "edit as source" toggle per table, and
  there is a per-document "show all markup, dimmed" setting. Both are states of the same view,
  not a second editor, but they are switches.
- "We render no HTML" is softened to a whitelist of about six inert tags (§3.12), because
  `<br>` in table cells and `<img width=…>` are everywhere in real markdown.
- "Every caret position maps to a source byte offset" is true. The converse is not: not every
  source offset is a caret stop while its node is hidden.
- Native math and Mermaid have no good browser-free renderer today. The honest first version
  shows both as styled source.

---

## 1. What other editors do, what to take, what to refuse

### 1.1 The table

| Editor | Model | Take | Refuse | Complaints users make |
|---|---|---|---|---|
| **Typora** | Own rich model; markdown is produced by a serializer. Inline spans expand to source when the caret enters; tables are a grid UI; raw text only in a separate source mode ([reference](https://support.typora.io/Markdown-Reference/)) | Expand-on-enter for inline spans. Grid editing for tables. | The serializer. Source mode as a second editor. | Release notes list fixes for "editing bugs on links and math" and for caret and scroll not restored across the mode switch ([notes](https://typora.io/windows/dev_release)); a default file-size limit near 2 MB ([third-party post](https://dev.to/l1u7/fixing-the-file-is-too-large-to-render-in-typora-by-increasing-the-file-size-limit-hnc)). That it rewrites formatting choices on save is widely said but **(unverified)** here. |
| **Obsidian Live Preview** | CodeMirror 6: source text stays the document; decorations hide syntax and replace ranges with widgets | Source as truth with decorations over it: the same architecture as ours. | Height estimates corrected by a measure loop. Widgets that open and close as the caret passes. Tables as one widget per table that takes over editing. | Scroll jumps in long notes with embeds, down to CodeMirror's own "measure loop restarted more than 5 times" log ([thread](https://forum.obsidian.md/t/scrolling-unusable-when-document-has-transclusions-large-jumps-up-down-and-infinite-jump-loops-with-viewport-failed-to-stabilize-measure-loop-restarted-more-than-5-times/112103)); wrong landing position from outline or search ([thread](https://forum.obsidian.md/t/jumping-to-the-wrong-viewport-position-in-live-preview-from-outline-search-etc/41107)); caret misplaced when clicking at line edges next to hidden markers ([thread](https://forum.obsidian.md/t/incorrect-unexpected-cursor-placement-when-clicking-tapping-at-the-begin-or-end-of-lines-with-markdown-markers-bold-italics-etc/114024)); selecting from the start of a heading also selects the `#` ([thread](https://forum.obsidian.md/t/in-live-preview-selecting-the-beginning-of-a-heading-line-should-only-select-the-text-not-the/56084)); the caret cannot move through a rendered image ([thread](https://forum.obsidian.md/t/unable-to-use-vim-mode-to-edit-the-markdown-of-previewed-images/117839)); the 1.5 table editor: page scrolls when entering a large table, focus jumps to the table top, poor performance ([1](https://forum.obsidian.md/t/table-editor-in-1-5-12-is-a-hot-mess/82615), [2](https://forum.obsidian.md/t/page-scrolls-down-when-entering-edit-mode-on-a-large-table-with-live-preview-enabled/41322), [3](https://forum.obsidian.md/t/improve-table-performance-in-live-preview/90957)); notes over 1 MB ([thread](https://forum.obsidian.md/t/improve-support-for-very-large-markdown-files-greater-than-1-mb/114238)). |
| **Zed** | A separate preview pane. Whole document re-parsed with pulldown-cmark on a background task, 200 ms after an edit (`zed-industries_zed/crates/markdown_preview/src/markdown_preview_view.rs:63,681` ✓); one element tree, not virtualised (`:1950-1954`) | Checkbox click writes exactly the `[ ]` byte range back to the buffer (`:1187-1233` ✓). Keeping the old tree on screen until the new parse lands. | The second pane, the debounce, the full reparse. | Math events are dropped (`crates/markdown/src/parser.rs:731` ✓). Table column widths are left to a min/max-content grid (`crates/markdown/src/markdown.rs:3113-3145`). No in-place editing; a maintainer cites the non-web architecture as the limit ([discussion](https://github.com/zed-industries/zed/discussions/26077)). |
| **VS Code** | Separate webview preview, synced by `data-line` attributes (`microsoft_vscode/extensions/markdown-language-features/src/markdownEngine.ts:20-28`, `preview-src/scroll-sync.ts:55,89,212`). Notebook markdown cells toggle between rendered and editing (`src/vs/workbench/contrib/notebook/browser/notebookBrowser.ts:894-906`) | Line-keyed sync is the degenerate form of our line-keyed tree. | Two surfaces; the toggle. | The toggle itself: you cannot fix a typo without flipping the cell. |
| **Notion-style block editors, ProseMirror** | A tree of typed blocks is the truth; markdown is import/export | Blocks as atomic units for vertical caret travel. Slash-style structure commands. | The tree as truth. A ProseMirror document can hold things markdown cannot say, and its serializer changes source ([issues](https://github.com/ProseMirror/prosemirror-markdown)); a real case of markers dropped and backslashes multiplying per round trip: [GitLab issue](https://gitlab.com/gitlab-org/gitlab/-/issues/607833). | Selection across blocks was long impossible in Notion because blocks were separate editable islands ([forum](https://discuss.prosemirror.net/t/help-marquee-selection-selecting-multiple-nodes-for-dragging/2569)); partial fix in 2022. Mark Text: "lexer does not preserve the source" ([issue](https://www.github.com/marktext/marktext/issues/2189)). |
| **Bear 2** | Hides markup when not editing | — | — | Some users want markup always visible, headings especially ([feedback](https://community.bear.app/t/feedback-markdown-visibility/325)). This is why decision "show all markup, dimmed" exists as a setting. |

### 1.2 The CodeMirror mechanics worth understanding

CodeMirror is the closest prior art, so its limits are the most instructive.

- **Four decoration kinds**: mark, widget, replace, line (`codemirror_view/src/decoration.ts:231,237,247,262`).
  A replace decoration does hiding, folding and inline widgets with one mechanism. We keep the
  idea but split it by what it costs: line-local (our `LineMap`) versus cross-line (the row tree).
- **Only directly provided decorations may change vertical layout.** Decorations computed from
  the viewport run after the viewport is fixed, so they may not add block widgets or replace
  line breaks (`codemirror_view/src/editorview.ts:1055-1066` ✓; enforced by a thrown error at
  `buildtile.ts:517-519` ✓). The lesson is general: **anything that changes heights must be
  computable without knowing the viewport.** Our block parse is eager for exactly this reason;
  only inline parsing is lazy, and inline results may change heights only through wrap, which is
  already an estimate-then-refine quantity.
- **Atomic ranges** make cursor motion skip replaced ranges (`cursor.ts:140-153` ✓, applied in
  `editorview.ts:678,685,719`), but "does not prevent direct programmatic selection updates from
  moving into such regions" (`editorview.ts:1085-1095`). That gap is where carets get lost inside
  hidden text. Our rule 3 (reveal follows the caret) closes it by construction.
- **Heights are guessed, then measured** (`heightmap.ts:12-62`), and the scroll position is
  repaired after measuring, restarting up to five times (`editorview.ts:446-450` ✓, `486-498`).
  The Obsidian scroll-jump threads are this loop failing. Note 05 already replaces it with a
  structural anchor; markdown raises the stakes because estimates are worse for prose, images
  and tables than for code.
- **Widgets are opaque to the editor**: events inside are ignored by default
  (`decoration.ts:146` ✓), caret geometry inside is the widget's problem (`decoration.ts:153`),
  and selection drawing around block widgets uses what the source calls a kludge
  (`layer.ts:158-160`). This is why an Obsidian table is a separate little world. We refuse
  opaque widgets for anything that contains document text: a table cell is document text and
  must be laid out, hit-tested and selected by the same code as a paragraph.
- **Bidi**: its own UBA implementation with isolates supplied by a facet (`bidi.ts:116-118,396-403`);
  replaced ranges are not isolates unless declared. Visual motion admits unreachable positions
  (`bidi.ts:410-422` ✓).

Other refs:
- Zed's block map has a `Replace` placement that covers a row range, and the caret is clipped
  out of it (`zed-industries_zed/crates/editor/src/display_map/block_map.rs:163-172` ✓, `~2523`).
  Inlays carry a bias that decides which side of them a buffer offset lands
  (`display_map/inlay_map.rs:940-975`). A fold placeholder can render any element
  (`display_map/fold_map.rs:26-38`). Ideas taken: replace-range blocks, bias on every mapping.
- VS Code injected text has explicit cursor stops: both sides, left, right or none
  (`microsoft_vscode/src/vs/editor/common/model.ts:329-374` ✓). View zones sit between lines and
  have a pixel height (`src/vs/editor/browser/editorBrowser.ts:36-87`).
- Helix tells line annotations when text is concealed so they can skip anchors inside it
  (`helix-editor_helix/helix-core/src/text_annotations.rs:95-115`).
- No lezer or `lang-markdown` source is in `refs/`. `@lezer/markdown` is incremental and its
  README says it does not validate link references against definitions
  ([repo](https://github.com/lezer-parser/markdown)); how it reuses nodes is **(unverified)**.

---

## 2. Presentation model

### 2.1 Three classes of markup

| Class | Examples | Hidden form | Reveal trigger | What moves on reveal |
|---|---|---|---|---|
| **A. Line prefix** | `## `, `- `, `12. `, `> `, `- [ ] `, list indentation, ` ```go `, `---`, setext underline | Drawn as an ornament in a fixed-width slot left of the content (bullet, ordinal, quote bar, checkbox, language chip, rule) | Caret on the line and at or inside the prefix | **Nothing.** The slot is sized for the raw text of the widest sibling, so the raw text replaces the ornament in place. |
| **B. Inline delimiter** | `*`, `**`, `~~`, `` ` ``, `[`, `](url "t")`, `[ref]`, `\` escapes, entities, `$…$` | Zero width (delimiters) or a rendered atom (entity, inline math, inline image, footnote number) | A caret (any selection head or anchor) touches the node: is inside it or adjacent to either end | Text to the right on the caret's row; the row count of that flow if wrap changes. |
| **C. Replaced block** | Image-only paragraph, `$$` block, diagram fence, directive fence (§7), HTML comment block, front matter | Source lines take no height; a block is drawn in their place | Intent: Enter or double-click on the block; Esc or "fold" closes. Closes by itself only when it is off screen and holds no caret. | Content below the block. |

Tables and code fences are neither hidden nor replaced: they are **laid out differently** (§3.5,
§3.6), and their source bytes stay caret-addressable all the time.

### 2.2 The rules that prevent jumping

These are the whole point, so they are numbered and each becomes a test (§10).

- **J1. The anchor row never moves vertically.** While the person is acting, the scroll anchor is
  the caret's visual row (note 05 §4.6). Every reveal, wrap refinement, image load and agent
  edit is applied around it.
- **J2. Reveal is latched while a pointer button is down.** A click is hit-tested against the
  layout the person saw. The caret's source offset is fixed by that hit test. Reveal is applied
  on button-up. Drag-selection therefore runs on stable geometry from start to end.
- **J3. Reveal is latched during IME composition.** The marked range must not move under the
  candidate window.
- **J4. Hover never reveals.** Pointer position changes cursors and shows a link chip after
  300 ms; it changes no layout.
- **J5. Class A never shifts content.** Slot widths are a property of the list (or the heading
  level), not of the caret.
- **J6. Class B reveals the smallest node the caret touches, plus its ancestors, and nothing
  else.** Not the whole line. A caret in `**bold**` inside a link reveals both; the italic span
  three words away stays rendered.
- **J7. Only selection ends reveal.** A node wholly inside a selection stays rendered. Select-all
  does not explode the document.
- **J8. Vertical caret travel keeps its goal x in pixels and never re-derives it after reveal.**
  Otherwise the column drifts as each landing line reveals something.
- **J9. Class C blocks are atomic for Up and Down.** The caret stops *on* the block (drawn as an
  outline, like a node selection in ProseMirror); typing replaces nothing; Enter opens it. This
  removes the most common jumpiness in Obsidian, where walking the caret down a page makes
  every embed open and shut.
- **J10. Wrap changes caused by reveal are damped.** If revealing would change the row count of
  the caret's flow, the flow is re-broken, but rows *above* the caret row within the flow keep
  their breaks where the text allows (break opportunities before the first changed byte are
  reused). The caret row is the anchor, so what moves is below it.

What is still weak after these rules: a Class B reveal shifts the text right of the opening
delimiter by the delimiter's width, and revealing a long URL can add a row. Typora has the same
shift. I do not think it can be removed without reserving blank space for hidden delimiters,
which would make rendered prose look wrong. The experiment in §10.1 measures how often it
happens on real documents and lets the owner judge it.

### 2.3 Typing

- A node being typed stays revealed because the caret touches it. Typing `**bold**` shows every
  character as typed; the delimiters fold away when the caret moves off the node.
- Smart Home: first press goes to the start of content, second to column 0 (inside the prefix).
  Shift+Home selects content only. This answers the heading-`#` selection complaint.
- Input rules are source edits in one transaction, each undoable as one step: Enter continues a
  list or quote; Enter on an empty item outdents; Tab and Shift+Tab at an item start re-indent
  the item and its children; typing ` ``` ` then Enter inserts the closing fence too.
- No smart punctuation. Typora shows curly quotes and saves ASCII
  ([SmartyPants](https://support.typora.io/SmartyPants)); a display that differs from the bytes in
  ways reveal does not explain is refused.

### 2.4 The reveal policy setting

Per document, one key cycles: **Reveal at caret** (default) → **All markup visible, dimmed**
(iA Writer style; zero reveal motion; prefixes still in slots) → back. Same view, same layout
code, only the "revealed set" differs (touched nodes versus all nodes).

---

## 3. Layout

### 3.1 Groups: the unit of layout

A **group** is a contiguous range of source lines laid out by one layouter. The block tree
(§5) says where groups are. A group:

- takes its lines' *content ranges* (each line minus the prefixes of its containers: quote
  markers, list indentation);
- produces geometry (clusters, rows, cells) in its own coordinates, inset by the container slots;
- reports **one height per source line** to the row tree, some of them zero;
- answers `caretRect(byte)`, `hit(x, y) → (byte, affinity)`, `selectionRects(a, b)`.

| Group | Lines | Height per line |
|---|---|---|
| **Flow** | A paragraph, heading or list-item paragraph; one or many source lines | The rows that *start* in the line; zero if the line starts mid-row |
| **Table** | Header line, delimiter line, body lines | Header and body: tallest cell. Delimiter: a 1 px rule |
| **Code grid** | Opening fence, code lines, closing fence | One fixed row each; the closing fence a half row |
| **Folded widget** | All source lines of a Class C block | Zero while folded; the widget is a row-tree block |
| **Plain** | Anything else (HTML block, reference definitions, front matter body when open) | Wrapped monospace rows, as in a code file |

### 3.2 Flows, and why the line is the wrong unit for prose

Agents and people often hard-wrap markdown source at 80 or 100 columns; this repository's notes
do. CommonMark renders a single newline inside a paragraph as a space. If each source line
wraps on its own, a paragraph in a view narrower than the source width is a ragged mess of short
second rows, and in a wider view it does not fill the measure. CodeMirror is line-based, which
is why Obsidian's Live Preview shows source line breaks as breaks **(unverified, from memory)**.

Decision: a **flow** joins the paragraph's lines. The newline displays as a space (the two
caret positions on either side of that space are the two source offsets around `\n`). A hard
break (two trailing spaces or a backslash) forces a row break and shows a dim `↵` when revealed.

Consequences:
- Rows no longer align with source lines. The row tree is told: line *i* has the height of the
  rows whose first cluster is in line *i*. A line that begins mid-row has height zero.
- The gutter cannot show "this line changed" beside a line. Change marks are drawn beside the
  rows that contain changed bytes.
- A scroll anchor of `(line, row)` is meaningless inside a flow that re-breaks. The anchor
  becomes a marker on the **first byte of the anchor row** plus `dy`.
- Flow size is capped (200 lines or 32 KB). Beyond it the paragraph falls back to per-line
  layout. A pasted 40,000-line log with no blank lines must not become one layout unit.

Shaping reuses `view/layout.go`'s segment cache (segments cut at word starts near 96 bytes,
`layout.go:91-95,125`), keyed by text and font run, so a keystroke reshapes one segment and re-breaks
the flow. Line breaking is ours (UAX #14 opportunities over clusters); the port's `Shaper`
already says "no wrapping: wrap is a pipeline stage" (note 05 §5).

Fonts and sizes: headings are flows with a larger `FontRun` and a row height that includes
space above and below. Blank source lines are real lines with a small fixed height (the
paragraph gap). Three blank lines make a taller gap, which is honest to the source and keeps a
caret stop on each.

### 3.3 The line map (hidden, replaced and injected ranges)

Note 05's `LineMap`/`ColMap` generalises to a per-flow **display map**: a sorted list of
segments over the flow's source bytes.

| Segment | Source bytes | Display | Caret stops |
|---|---|---|---|
| `Text` | n | the same n bytes | every cluster boundary |
| `Hidden` | n | nothing | none while hidden; revealed → becomes `Text` with a dim style |
| `Atom` | n | a box of width w, height h (checkbox, entity glyph, inline math, inline image, footnote number) | before and after only |
| `Inject` | 0 | display-only text (bullet glyph, ordinal, the space for a joined newline, bidi isolates) | none; bias decides the side (VS Code's cursor stops, Zed's inlay bias) |
| `Break` | 0 or n | forced row break | — |

It is produced from the inline parse (§5.4) plus the revealed set, cached with the flow layout,
and keyed by (flow text, inline result, revealed set, width). It never crosses a group.

### 3.4 Lists, quotes, checkboxes, rules, headings

- **Lists.** Depth *d* gives a content inset of `d × indentUnit + markerSlot` pixels. Source
  indentation (two spaces, four, tabs) is part of the prefix and is not drawn as spaces.
  The marker slot is right-aligned and as wide as the widest raw marker in that list, so `9.`
  and `10.` align and reveal moves nothing. Ordered items show the rendered ordinal
  (start + index, which is O(log n) from the tree), and the raw number when revealed.
  Wrapped rows hang under the content start. Continuation paragraphs, nested lists, fences
  and tables inside an item are groups with the item's inset.
- **Tight and loose** lists differ only in whether blank lines exist between items, and blank
  lines already have their own height. No extra rule.
- **Block quotes.** One bar per nesting level in a slot; `>` shown raw in the slot on reveal.
  Lazy continuation lines (no `>`) are in the same flow. GitHub alerts (`> [!NOTE]`) get a
  tinted bar and a label; this is a GitHub extension, not in the GFM spec.
- **Task checkbox.** `[ ]` or `[x]` is an atom in a slot as wide as the raw three characters.
  A click is a one-byte human transaction (space ↔ `x`), undoable, visible to agents as a normal
  edit. Zed does the same through its preview (`markdown_preview_view.rs:1187-1233`).
- **Thematic break.** The line keeps a normal row; a rule is drawn; the raw `---` shows on reveal.
- **Setext headings.** The underline line gets a fixed small row with a rule; raw text on reveal.

### 3.5 Code fences

A fence is a code grid embedded in the document: monospace, fixed row height, syntax colours
from the same highlighter as code files, selected by the info string.

- The opening fence line is a full row that shows a language chip; with the caret on it, the raw
  text, in the same row. The closing fence line is a half-height row that always shows a small
  dim ` ``` `. **No fence line ever changes height**, so entering or leaving a code block moves
  nothing.
- Code lines do not wrap. If the block is wider than the column, the **group scrolls
  horizontally** on its own (per-group `scrollX`, stored on the block's marker, §6). Hit testing
  adds the group's scroll offset. The same mechanism serves wide tables.
- An indented code block is the same grid without fence rows.
- **An unclosed fence** makes everything after it code. That is what the spec says and the
  parser follows it. The damage is limited three ways: typing a fence auto-inserts its closer;
  styling is lazy, so only visible lines are restyled; the reparse beyond the first screen runs
  in the background (§5.3).

### 3.6 Tables

**Is a line-keyed tree the wrong base for tables? Vertically, no.** In GFM a table row is one
source line and cannot span lines. So "a source line whose height is its tallest cell" is
exactly `SetRowHeight(line, h)` with one row, and y ↔ row lookup, scroll anchoring and agent
splices come for free, including for a 2,000-row table.

**It is not enough in five ways**, each handled by the table group:

1. **Column widths belong to the table, not to a line.** State: per column `{min, max, width,
   align}` where *min* is the widest unbreakable word and *max* the unwrapped width. A sum-tree
   over the rows with a per-column max in its summary gives the table-wide values in
   O(columns × log rows) after a one-cell change, never O(rows).
2. **A row's height depends on every column's width.** Widths are **estimated** for all rows
   from byte counts in one linear pass (no shaping), measured exactly for rows near the
   viewport, and refined in budgeted slices. Row heights off screen are estimates in the row
   tree like unwrapped prose.
3. **Geometry inside a line is two-dimensional.** A table line's layout is a list of cells, each
   a small flow with its own rows. Up and Down move by row inside a wrapped cell, then to the
   same column of the next table row, keeping the goal x. Left and Right at a cell edge cross
   the pipe and padding, which are hidden ranges. Tab and Shift+Tab select the next and previous
   cell's content; Tab in the last cell appends a row (one inserted source line).
4. **Selection.** Source-order selection across cells would paint "rest of this row, the pipes,
   start of the next row", and deleting it would wreck the table. So: a drag that stays in one
   cell is a text selection; a drag that crosses a cell boundary becomes a **cell rectangle**,
   which is a multi-range selection (one range per cell; note 01 already has selection sets).
   Delete on a rectangle clears cell contents and keeps the pipes. Copy yields a valid table.
   A selection that begins outside the table and passes through it takes whole table lines.
5. **Width.** If the sum of column minimums exceeds the column measure, the table scrolls
   horizontally as a group; revealing the caret scrolls it. The header row sticks to the
   viewport top while a long table scrolls (it is one cached line layout painted twice).

**Editing a cell without the grid reflowing on every keystroke.** Column widths are latched
while any caret is inside the table. Typing wraps inside the latched width; only that row's
height can change, and it is the anchor row. Widths resolve at commit points: the caret leaves
the table, the view width changes, a column is added or removed, or the person asks. A column
grows mid-edit in exactly one case: an unbreakable word no longer fits.

**Source is never realigned automatically.** Typing in a cell changes that cell's bytes and no
others, so diffs and agent rebases stay minimal. "Align table source" is an explicit command.
Typora writes formatted table source itself; that is the behaviour refused.

Smaller rules:
- Alignment comes from the delimiter row. The delimiter line is drawn as a 1 px rule; "edit as
  source" for the table shows it (and every pipe) as plain monospace text. This per-table toggle
  is the escape hatch for anything the grid cannot do.
- Typing `|` in a cell inserts `\|`. Splitting a cell by typing would reflow the grid under the
  caret; inserting a column is a command. This is the one place typed input is transformed.
- GFM ignores cells beyond the header's count. We must not hide content, so a row with extra
  cells shows an overflow chip ("+2 cells ignored") that opens the source. Short rows show empty
  cells.
- `<br>` inside a cell is a row break (§3.12). There is no other way to break a line in a GFM cell.
- Tables inside quotes or list items work because groups see content ranges, not raw lines.

Where this is weak: multi-line-per-row table syntaxes (pandoc grid tables) and HTML tables are
not GFM and are shown as source. The estimate pass assumes proportional widths correlate with
byte counts, which is poor for CJK and for cells full of links (hidden URLs); the refinement
pass corrects it, at the cost of one anchored width change when a table first becomes visible.

### 3.7 Images

- An image-only paragraph is Class C: a block in place of its source line. An image inside a
  sentence is a Class B atom whose row is taller.
- **The port has no image call today** (`port/port.go` has `Fill`, `FillPath`, `Glyphs` and
  clips). It needs `Canvas.Image(handle, dst)` and a host service that decodes off the UI
  goroutine and returns handles. This is a required change.
- Height before decode: from `{width= height=}` attributes if present, else from a per-user size
  cache keyed by path and modification time, else from a header probe (dimensions without
  decoding), else a 16:9 placeholder. The real size arrives as `ResizeBlock`, around the anchor.
- Decoded images live in an LRU bounded by bytes, downscaled to display size. Only images within
  about one viewport of the screen are decoded.
- Remote URLs are **not fetched by default**. Agent-written markdown can carry tracking URLs.
  A placeholder offers "load" per image or per document.
- Animated images show the first frame (note 05's zero idle wake-ups).
- SVG needs a rasteriser. `srwiley/oksvg` is BSD-3 but unmaintained; `tdewolff/canvas`
  **(unverified licence)**. Start without SVG.

### 3.8 Diagrams, math, links, footnotes

- **Diagrams.** A diagram fence is a code grid plus, when a renderer for its language exists, a
  rendered block below it. The code can be folded (Class C). Rendering is asynchronous and
  produces a paint list for the port. Mermaid needs a JavaScript engine, which is refused; D2 is
  written in Go **(licence unverified, MPL-2.0 from memory)** and Graphviz and Pikchr are native.
  Agents mostly write Mermaid, so the honest first version shows Mermaid as code with a chip
  saying no native renderer exists. See the owner questions.
- **Math.** `$…$` and `$$…$$` are a GitHub extension. A pure-Go TeX math layout exists
  (`go-latex`, BSD-3, [docs](https://pkg.go.dev/codeberg.org/go-latex/latex)) but covers a
  subset. First version: math as tinted monospace source. Second: render what the library
  supports, fall back to source per formula, never show a wrong rendering. Zed's preview drops
  math entirely (`crates/markdown/src/parser.rs:731`).
- **Links.** Text styled, `[` and `](url)` hidden, revealed on touch. Click places the caret;
  Cmd-click follows; hover shows the URL in a chip without revealing. Reference links hide
  `[ref]` only when a definition exists; an undefined reference is literal text, as the spec
  says. Definition lines are shown as dim source. They are not hidden: they are content.
- **Footnotes.** The reference is a superscript atom; the definition renders **where it is in
  the source**. The view never reorders source, so footnotes are not collected at the end. A
  peek popover and a jump key cover the reading case.

### 3.9 What the row tree must gain

Read against `view/rowtree/doc.go` and `item.go` today: a line has wrap rows × one row height
and a fold depth; a fold always keeps its header line visible; blocks attach above or below a line.

| # | Need | Why | Change |
|---|---|---|---|
| R1 | A line with **zero height that is not folded** | Flow continuation lines; source lines of a folded widget | A per-line "joined" state distinct from fold depth (no placeholder, no unfold-on-header-loss rule); `Splice` resets joined lines to default so the group re-lays them |
| R2 | **Hide a whole range including its first line**, with a block in its place | Class C blocks. Today `Fold(first,last)` hides `first+1..last` only | Falls out of R1 plus a block Above the first line; or a `Replace` block kind as in Zed's block map |
| R3 | **Arbitrary per-line height** | A flow line whose rows differ (inline image); a table row | Already possible as one row with a custom height. But then `Pos.Row` (`tree.go:163-176`) carries no meaning, so… |
| R4 | **Anchors by byte, not `(line,row)`** | A flow re-breaks; row numbers are unstable | The view's anchor becomes a marker at the anchor row's first byte plus `dy`; `rowtree.Pos` stays for blocks. Changes note 05 §4.6's `Anchor{…Row…}` |
| R5 | **Which lines are estimates** | The refiner needs a work list | Keep outside the tree: an interval set in the view. The tree stays small |
| R6 | **Blocks that contain a caret-enterable window** | Live excerpts, comment threads | Already intended in note 05 §4.5; the block's height is its inner tree's total |

Horizontal extent per group (R7) and per-group scroll are view state, not tree state.

### 3.10 Front matter and plain groups

YAML front matter (`---` at byte 0) is a Class C block shown as a "properties" chip; open, it is
a code grid. Reference-definition runs and HTML blocks are plain groups: monospace, dim, wrapped.

### 3.11 Raw HTML: what is shown

There is no HTML engine. Block HTML is a plain group with an "HTML" chip: you see the source.
Inline HTML is literal dim text. HTML comments are a small "comment" chip, revealed on touch.

### 3.12 The whitelist

Six inert tags are mapped to native constructs, because real documents depend on them:
`<br>` (row break, needed in table cells), `<img src alt width height>` (an image),
`<kbd>`, `<sub>`, `<sup>` (styled runs), `<details><summary>` (a fold; later). Everything else
is source. This softens the brief's "we render no HTML"; the alternative is tables full of
literal `<br>`.

---

## 4. Hit testing and caret geometry

### 4.1 Pipeline

`point → item (note 05) → row tree: line or block → group → group.hit(x, y)`.
A flow resolves row, then cluster by x (`view/layout.go:43` `HitTest`, unchanged), giving a
display position; the display map turns that into a source offset and an affinity. A table
resolves column by x (binary search over column edges plus group scroll), then delegates to the
cell's flow.

### 4.2 Hidden ranges

Unrevealed `a **b** c` displays as `a b c`. Source offsets 2 (before `**`) and 4 (after it) have
the same x.

- **Pointer.** The half of the glyph that was hit decides: trailing half of the space → outside
  the node (offset 2); leading half of `b` → inside (offset 4). At a line start, a click in the
  slot or margin is outside; a click on the first glyph's leading half is inside. This is
  deterministic and it is what the person pointed at. It addresses the Obsidian line-edge
  misplacement complaint.
- **Keyboard.** The ambiguity cannot arise. Moving the caret to offset 2 touches the node, so by
  the time the caret is adjacent the delimiters are visible, and each further key press moves
  over a visible character. "Am I typing inside the bold or after it" is always answered by what
  is on screen. This is the main reason to prefer touch-reveal over never showing markup.
- **Programmatic placement** (search, go-to, undo, an agent edit mapping the caret) into a hidden
  range: the node is revealed, since the caret touches it. The caret is not moved.

### 4.3 Atoms and blocks

- An atom has two stops. A click on its left half goes before, right half after. Touching
  reveals it as source, except a checkbox (click toggles; the keyboard reveals).
- A Class C block: click selects the block; double-click or Enter opens. A caret arriving by
  Up or Down stops on the block as a whole. Left from the line after it lands on the block,
  then on the end of the line before it.
- Blocks with an inner window (excerpt, comment thread): the hit goes to the inner view, as
  note 05 §4.4 already describes for items.

### 4.4 Bidirectional text

- Bidi is resolved on the **display string** of each flow (after hiding and replacement), with
  the paragraph direction taken from the first strong character of the content, not of the
  prefix. `view/layout.go` already shapes right-to-left lines whole (`hasRTL`, `:105-120`).
- Atoms enter the display string as U+FFFC (a neutral), so they sit where the surrounding text
  flows. Revealed URLs and code spans are wrapped in injected isolates (FSI…PDI as `Inject`
  segments) so a left-to-right URL does not reorder the Arabic around it. CodeMirror requires
  the same thing to be declared by hand (`editorview.ts:1097-1104`).
- Revealing delimiters changes the neutrals next to strong text and can therefore reorder a
  row. This is correct but can look like a jump in mixed-direction lines. Weak point; flagged.
- Caret motion is logical by default (Left = previous source cluster in a left-to-right
  paragraph). CodeMirror's strictly visual motion admits unreachable positions
  (`bidi.ts:410-422`); logical motion over revealed markup has none.
- Selection rectangles: per row, per bidi run, as in note 05 §4.9. In a table, per cell.
- Slots mirror: in a right-to-left paragraph the list marker slot is on the right.

### 4.5 The caret-in-hidden-markup rule, in one sentence

**A caret's offset is never changed to make it visible; visibility is changed to follow the
caret; and motion commands move through display positions, so they only ever land on offsets
that were visible or become visible by landing.**

---

## 5. The parser

### 5.1 Why our own

`goldmark` (Go, MIT) is CommonMark-compliant but not incremental, and it does not record byte
ranges for every marker (list markers, emphasis delimiters, link destinations) **(from memory,
unverified)**. Hiding markup needs the exact range of every marker byte. pulldown-cmark, which
Zed uses, reparses everything (hence Zed's 200 ms debounce). tree-sitter-markdown is incremental
but its own README says it has many inaccuracies and is meant for highlighting
([repo](https://github.com/tree-sitter-grammars/tree-sitter-markdown)). So: our own parser, with
goldmark as a test oracle. This also matches the owner's standing rule against inheriting a
library's limits.

Dialect: CommonMark 0.31.2 ([spec](https://spec.commonmark.org/)); GFM 0.29 tables,
strikethrough, task lists, extended autolinks ([spec](https://github.github.com/gfm/)); plus
footnotes, `$` math, alerts, front matter and `{#id key=val}` attributes on fences (note 06
needs them). Each extension is a switch.

### 5.2 The block tree

- A persistent tree. Containers: document, quote, list, item. Leaves: paragraph, heading, fence,
  indented code, HTML block, table, thematic break, definition run, blank run.
- Every node stores **relative** extents (line count, byte length), so an edit above shifts
  nothing. A container's children are a sum-tree when large (a 5,000-item list) and a slice when
  small. Summaries carry lines, bytes, "has blank line between children" (list tightness) and
  definition counts.
- Each leaf records its marker ranges at block level (heading hashes, fence lines, the pipes of
  each table row) and, per line, the byte length of the container prefix. Content ranges follow.
- Snapshots are immutable and tied to a buffer revision: `tree(r+1) = reparse(tree(r), changes)`.
  A painter reads one snapshot while the next is built, as with the row tree.

### 5.3 Incremental reparse

**Claim** (my derivation; it is risk 3 and is tested before anything is built on it): the block
parse of everything from line L onward is a function of the *state at L* and the remaining
lines, where the state is (a) the chain of open containers with their parameters (quote; list
type, delimiter and start; item content indent) and (b) the open leaf, if any, with its
parameters (fence character, length and indent; HTML block kind; paragraph text so far).

**Restart.** Find the leaf that contains the first edited line, or the leaf just before it.
Restart at that leaf's first line with the leaf's ancestors as the open chain and no open leaf.
"Just before" matters because an edit can change the leaf above it: a setext underline, a table
delimiter row, a paragraph continuation, a lazy continuation into a quote. I checked the
CommonMark backward dependencies I know (setext, paragraph continuation, lazy continuation,
list item continuation after blank lines, table header, indented code cannot interrupt a
paragraph, HTML kind 7 cannot interrupt a paragraph) and each reaches back at most to the
preceding leaf. That list is from the spec as I remember it, not from a proof.

**Converge.** After the last edited line, whenever the parser is about to start a new leaf at
line L, look at the old tree (mapped through the edit): if an old leaf starts at L with an
ancestor chain equal in parameters, stop. The old nodes from L on are reused by pointer under
the new containers (split and concatenate on the child sequences, O(log n)).

**Fast path.** Most typing is inside a paragraph, fence or cell. If neither the old nor the new
text of the edited lines can open, close or interrupt a block under the current chain (tested
with the block-start recognisers on those lines only), the edit is leaf-internal: adjust
extents, invalidate that leaf's inline cache. No parsing.

**Cost bounds.**

| Edit | Work |
|---|---|
| Typing inside a leaf | O(edited lines) recognition; O(depth × log n) extent update |
| Structural edit | O(size of the leaves from the restart point to convergence), normally two or three leaves |
| Inside one huge leaf (a 10,000-line fence) | Fast path, or a rescan of that leaf's lines for its closer |
| A fence opened or closed with later fences present | O(rest of document): every later fence flips. This is what markdown means, not a parser weakness |

**The unbounded case.** Parse synchronously until the new frontier passes the viewport or
0.5 ms elapses. Publish a tree made of the reused prefix, the new part, and the **stale old
suffix mapped through the edit**, flagged unconverged. Continue on a worker; publish again on
convergence. The view draws stale structure below the frontier for a few frames. Zed keeps the
old tree on screen in the same way while its full parse runs (`crates/markdown/src/markdown.rs:1064-1085`).
With fence auto-close for people, and agents writing balanced fences in one transaction, this
path should be rare. It must still be correct.

### 5.4 Inline, lazily

- Inline parsing runs per leaf, on demand: when the leaf nears the viewport, or when a query
  needs it (outline, link check). Results are cached in an LRU of a few thousand leaves, keyed
  by leaf text.
- The result is a flat list of spans with marker ranges and content ranges, which is exactly
  what the display map (§3.3) consumes. Emphasis uses the spec's delimiter-stack algorithm with
  the standard bounds against quadratic input.
- Off-screen heights do not need inline results. Estimates use byte counts.
- A table leaf parses inline per cell, lazily per visible row.

### 5.5 Things that depend on distant text

| Construct | Dependency | Handling |
|---|---|---|
| **Link reference definitions** | `[foo]` is a link only if `foo` is defined anywhere; the first definition wins | Definitions are found at block time (they are stripped from paragraph starts, a local decision). A global map: label → definitions in document order. Each cached inline result lists the labels it looked up, hits and misses, with the winner it saw. A global generation number bumps when any winner changes. On use, a cached result with an old generation re-checks its own few labels and re-parses only if one changed. No reverse index, no full reparse. `@lezer/markdown` simply does not resolve references; pulldown-cmark collects them in its first pass ([RefDefs](https://docs.rs/pulldown-cmark/0.13.1/pulldown_cmark/struct.RefDefs.html)). |
| **Unclosed fences, HTML blocks** | Forward only | Convergence continues to the end if it must; §5.3's frontier bounds the synchronous part |
| **Lazy continuation lines** | The line belongs to the paragraph above, inside containers it does not name | The restart point is the preceding leaf with its chain, so the paragraph is re-parsed whole |
| **List tightness, ordinals** | Aggregate over siblings | Sum-tree summaries; O(log n) |
| **Footnote definitions** | Like link definitions | Same map and generation |
| **Heading ids, outline** | Document-wide list | A summary over headings; duplicates resolved in order |

Block structure never depends on *earlier* distant text beyond the open chain, and never on
later text. Only inline results depend on distant text, and only through the two maps.

### 5.6 Proving it correct

1. **Spec suites.** Every example of CommonMark 0.31.2 (652, from memory; the count is whatever
   `spec.json` holds) and the GFM extension examples, through a test-only HTML writer.
2. **Range invariants on every test input.** Leaves tile the document. Every byte is exactly one
   of: container prefix, block marker, inline marker, content, line ending. The bytes at each
   marker range are what the marker kind allows. Children nest inside parents.
3. **Differential testing against goldmark** in process, on (a) every markdown file under
   `refs/` (thousands of real READMEs and docs), (b) this repo's notes, (c) fuzz inputs. Compare
   normalised HTML. Keep a short, reviewed list of deliberate differences. cmark-gfm as a second
   oracle from the command line where installed.
4. **Incremental equals full**, as a Go fuzz target and a seeded model test in the style of the
   existing `text/*/fuzz_test.go` and `view/rowtree/random_test.go`: a generator biased toward
   trouble (`>`, list markers, backticks, tildes, blank lines, indentation, pipes, `[x]: y`,
   `===`), random edit sequences including agent-shaped multi-range transactions, and after
   each edit a deep comparison of the incremental tree with a from-scratch parse, including
   tightness, the definition maps and the unconverged-frontier path.
5. **A reuse assertion** beside (4): bytes rescanned must stay within the §5.3 bound for the
   edit's class. Without it an "incremental" parser that quietly reparses everything passes
   every correctness test.
6. **Lazy inline equals eager inline**, including after definition edits far from the leaf.
7. **Structured commands** (checkbox, list indent, table row and column operations, align):
   after each, the reparse shows the intended structure, and every byte outside the declared
   ranges is unchanged. This replaces round-trip testing, which we do not need because nothing
   serialises.
8. **Pathological inputs** from cmark's and commonmark.js's regression lists (deep nesting, long
   delimiter runs, many open brackets): time-bounded tests.

---

## 6. Concurrency with agents

Scenario: the person is typing in a table cell at line 1,000. An agent (a) inserts 300 lines at
line 200, and (b) rewrites the table.

### 6.1 What holds still, and by what mechanism

| Stable thing | Mechanism |
|---|---|
| The caret's source position and its cell | The caret is a selection in the buffer; it maps through every transaction (note 01) |
| The caret row's screen y | The scroll anchor is the caret row while the person is acting (note 05 §4.6). `Splice(200, 0, 300)` adds 300 lines above; y is re-derived from the anchor; no pixel moves (`view/rowtree/doc.go`, "Scroll positions") |
| Heights of the 300 new lines | They start as estimates and are refined later. They are above the anchor, so refinement moves only off-screen content |
| The table's column widths | Latched while a caret is in the table (§3.6), and stored on a **marker** at the table's start, not on the parse node |
| Reveal state | Latched to the caret; an agent edit elsewhere does not change the revealed set |
| Open widgets, image sizes, code-block scroll | Marker-keyed view state, re-attached after reparse by "a block of this kind starts at this marker" |
| Parse state of the table | The 300-line insert converges before the table; the table subtree is reused by pointer |
| The person's undo | Per-actor undo (note 01): their Cmd-Z never undoes the agent |
| IME composition | Hooks are debounced until commit (note 05 §4.10); the marked range maps through the insert |

Marker-keyed view state is the new piece. Markers go only on **stateful** blocks (a table with
latched widths, an open widget, a measured image, a scrolled code block), not on every block.

### 6.2 The agent rewrites the table

Note 01's rule stands: a stale agent patch is rebased; overlap with a human edit is a conflict,
never a silent merge.

- **The person typed first; the agent's patch is stale.** `text/buffer/refine.go:20-29` splits the
  agent's whole-table replacement into line hunks. Hunks on rows the person did not touch apply.
  The hunk on the person's row overlaps and becomes a conflict, shown as a review block under
  that row. The person's cell is untouched and so is the caret.
- **The agent landed first; the person keeps typing.** Rows the agent did not change keep their
  bytes, so the caret's cell is intact. If the agent changed the caret's row, the caret maps by
  the buffer's rules (possibly to the hunk start) and the row gets a "replaced" flash and a
  change mark (note 05 §4.11).
- **Weakness: refinement is by whole lines.** A table row is one line, so an agent editing cell 5
  and a person typing in cell 2 of the same row conflict, although the edits are disjoint.
  `refine.go:26-28` already invites callers to submit finer hunks. A **cell-level refiner** for
  table lines (split the line hunk at pipes) belongs in the markdown layer and feeds the same
  conflict rule. It is an addition, not a change of rule.
- **Structural caret repair.** When a replacement swallows the caret and the new text parses as
  the same kind of block, re-place the caret by structure (same row key and column, offset
  clamped) rather than at the hunk start. Only when the buffer has already collapsed the caret;
  never to override a mapping that survived.
- **Columns added or removed by the agent.** The grid changes; new columns take estimated widths;
  existing latched widths stay. Content right of an inserted column moves right. If the table is
  in horizontal-scroll mode, its `scrollX` is adjusted so the caret's cell keeps its screen x.
- **Row heights elsewhere in the table change.** Around the anchor row, as always.

### 6.3 What the agent sees

Plain markdown, at a revision. No hidden state, no ids it must preserve except the `{#id}`
attributes on directive fences (§7), which are in the text.

---

## 7. Interactive elements beyond markdown

### 7.1 The model: one buffer, items derived from it

Note 06 §4.4 gives each prose item its own small buffer and has agents edit through block
patches, "never by raw text offsets into the doc file". This brief says the markdown file is
the single truth and agents edit it as text. They cannot both hold for a durable document.

**Ruling proposed:** a durable document (`*.doc.md`, `*.tour.md`, any `.md`) is **one buffer**.
The view parses it; fenced directive blocks become items. An excerpt's source lines are a
Class C range whose block hosts a nested window onto *another* buffer. Note 06's model stays for
transient composites (review projections, search results), which have no file. What is gained:
one rebase and conflict mechanism, one undo history, comments anchored in one coordinate space,
agents that need no special protocol. What is lost: note 06's guarantee that an agent cannot
damage document structure by raw edits. A validator on agent transactions (unknown fence
fields, deleted ids) replaces it, as note 06 §8.2 already validates tours.

### 7.2 Representation rules

1. An item is a **fenced code block** whose info string is `kind {#id key=val}`. It is ordinary
   CommonMark; no grammar is added.
2. The body is line-oriented, one fact per line, in a stable key order, so diffs are by line.
3. An unknown kind renders as a plain code block, here and everywhere else.
4. Fields the editor writes go below a `# stamped` line (note 06 §8.2), and only change when the
   resolution changes.
5. **Live state never lives in the file.** The file holds a reference; the state comes from its
   owner at render time. Otherwise every status tick is a diff and a rebase hazard.
6. No binary, no base64. Images are files.
7. Inline interactive things are links with a custom scheme, which are valid markdown.

| Element | In the source | Where its state lives | Shown as |
|---|---|---|---|
| Live code excerpt | ` ```code {#k1} ` with `path`, `symbol`, `lines`, `expect`, `view` (note 06 §8.2, unchanged) | The target file's buffer | A nested, editable window on that buffer; folded source |
| Comment thread | **Nothing** | The sidecar log (note 03), anchored by markers, quote and hash | A row-tree block below the anchored row |
| Agent status | ` ```agent {#a1} ` with `session: <id>`, or nothing at all for transient status | The harness session | A block with live status; the fence body never changes |
| Diagram | ` ```d2 `, ` ```dot `, ` ```mermaid ` | The fence body is the diagram | Code grid plus rendered block |
| Question card | ` ```question {#q1} ` with YAML fields (note 06 §9) | The fence body (the answer is content) | A card widget |
| Symbol or file mention | `[cache.Key](kaagaz:symbol/cache.Key)` | — | A chip; Cmd-click jumps |
| Free-form canvas (later) | ` ```canvas {#c1} `, one object per line | The fence body | An embedded canvas (note 05 §4.12) |

Weak points: on GitHub a `code` fence shows its parameters, not the code; a "snapshot on export"
command is the remedy, not a snapshot kept in the file. `{#id}` on a heading shows literally on
GitHub; ids should be added only when something refers to the heading.

---

## 8. Performance budget and the benchmarks that prove it

Reference machine and method as in note 05 (M4 Pro, headless, view CPU per frame). Test
documents: the CommonMark `spec.txt` repeated to 50,000 lines (real, varied markdown); a
generated 2,000-row × 8-column table with mixed cell lengths; a document with 500 local images
of mixed sizes; and a hard-wrapped prose file (this repo's notes, concatenated).

| Benchmark | Budget | What it proves |
|---|---|---|
| `MdParseFull/50k` | ≤ 30 ms, ≥ 80 MB/s block-only | A cold open can parse off the first frame |
| `MdOpenFirstFrame/50k` | ≤ 100 ms to first frame; first screen parsed synchronously in ≤ 1 ms | Same gate as code files (note 05 step 1) |
| `MdIncr/TypeInParagraph` | ≤ 20 µs block; ≤ 50 µs inline for a 1 KB paragraph | The fast path is real |
| `MdIncr/SplitParagraph`, `/ToggleListItem`, `/SetextUnderline` | ≤ 100 µs; reuse ≥ 99.9% of bytes | Restart and convergence are tight |
| `MdIncr/FenceAtTop/50k` | Synchronous part ≤ 1 ms; converged ≤ 40 ms; no frame over 4 ms | The unbounded case is contained |
| `MdFrame/TypeInFlow` | ≤ 2 ms p99 view CPU | Reveal, re-break and paint fit note 05's keystroke budget |
| `MdFrame/TypeInFlow32KB` | ≤ 3 ms | The flow cap is set correctly |
| `MdFrame/ScrollProse` | ≤ 1 ms steady; ≤ 4 ms for a cold screen, else spread over frames | Proportional text does not break scrolling |
| `MdFrame/CaretWalk` (1,000 arrow presses through real prose) | ≤ 2 ms p99; **reports** rows changed per 1,000 moves | Puts a number on reveal jitter |
| `MdTable/2000/Open` | Column estimate ≤ 3 ms | No shaping at open |
| `MdTable/2000/Frame` | ≤ 1.5 ms (about 320 visible cells, cached) | |
| `MdTable/2000/TypeInCell` | ≤ 1 ms; **zero** column passes, one cell reshaped | Latching works |
| `MdTable/2000/ResolveColumns` | ≤ 5 ms from summaries | O(columns × log rows), not O(rows) |
| `MdTable/2000/AgentRewrite` | Reparse ≤ 10 ms off the UI goroutine; frame ≤ 2 ms; caret cell's screen position unchanged (asserted) | §6.2 |
| `MdImages/500/Open` | Zero decodes before first frame | |
| `MdImages/500/Fling` | No frame over 8.3 ms; decoded bytes ≤ the cap throughout | Decode never blocks paint; memory is bounded |
| `MdAgentStream` (10 transactions per second above the viewport while typing) | Anchor row moves 0 px (asserted); ≤ 2 ms p99 | §6.1 |
| `MdIdle` | Zero wake-ups with images and an agent status block on screen | Note 05's calm rule |
| Memory, 50k lines | Block tree ≤ 4 MB; inline cache bounded by its LRU | |

Every number is a target, not a measurement. The parser throughput figure in particular is a
guess from what line-oriented scanners usually reach.

---

## 9. Build order

Each step is small, lands with tests, and shows one thing. Steps 1 to 3 need no change to the
view at all.

| # | Step | Demonstrates |
|---|---|---|
| 1 | `md` package: full block and inline parser with exact marker ranges; spec suites; range invariants; differential test against goldmark over `refs/` | The parse is correct, and every marker byte is located |
| 2 | Simulated incremental parse: re-run the full block parser on a line sub-range seeded with a chain, apply §5.3's restart and convergence rules, fuzz against full parse | **Risk 3 answered** before the real incremental tree exists |
| 3 | Persistent block tree with relative extents; real incremental reparse; reuse assertions; benchmarks `MdParse*`, `MdIncr*` | Bounded reparse on 50k lines |
| 4 | Display map with `Hidden`/`Atom`/`Inject`; caret motion, hit-test and reveal rules J1–J8 as pure functions over a fake shaper; conceal in the **existing monospace view** (bold, italic, code, links, heading weight; no wrap, no slots) | **Risk 1**: the owner can feel touch-reveal in the current prototype within days |
| 5 | Row tree R1–R4; soft wrap (note 05 step 6); flows with joined lines in monospace | **Risk 2**: flows over the line-keyed tree, model-tested |
| 6 | Proportional fonts (note 05 step 11): headings, prose rows, paragraph gaps | The document reads like a document |
| 7 | Slots: lists with hanging indents, quotes, rules, checkboxes; input rules | Class A reveal moves nothing (asserted) |
| 8 | Code grids with highlighting; per-group horizontal scroll | Fixed grid inside prose; fence rows never change height |
| 9 | Tables, read-only: column estimate, wrap, row heights, wide scroll, sticky header | 2,000 rows scroll within budget |
| 10 | Tables, editing: cell caret, latched widths, cell-rectangle selection, structure commands, "edit as source" | Typing in a cell never runs a column pass |
| 11 | Marker-keyed view state; cell-level refiner; scripted agent stream tests | §6 holds under test |
| 12 | Port `Canvas.Image` and image host; image blocks with the size cache | 500 images within budget |
| 13 | Class C framework: block-atomic caret, open and close on intent; front matter; math and diagrams as styled source | No open/shut flicker on caret travel |
| 14 | Directive fences: excerpts as nested windows (with note 06), comment blocks, agent status | The interactive document |
| 15 | Native math subset; one native diagram language | Only after the owner answers §11 |

---

## 10. The three riskiest unknowns, and a cheap experiment for each

### 10.1 Does touch-reveal feel calm?

The whole presentation model rests on Class B reveal being tolerable. Rules J1–J10 are
arguments, not evidence. Typora and Obsidian users tolerate horizontal shift; whether the owner
does is a matter of feel.

**Experiment (step 4, about three days).** In the current monospace view, add conceal for
inline markup only, with a key that cycles three policies: node-touch reveal, whole-line reveal
(Obsidian-like), all markup dimmed. Each policy gets an hour of editing this repo's notes.
Alongside, `MdFrame/CaretWalk` reports how many caret moves change a row's width and how many
change a row count, per policy, on real documents. A decision and two numbers come out.

### 10.2 Do flows work over a line-keyed tree?

Joining source lines into one layout unit while the vertical index stays keyed by line is the
study's main structural bet. The risks: zero-height lines confusing `At`/`Y` and splices; anchors
drifting when a flow re-breaks; re-break cost on large flows; and whether the reflowed result is
what the owner wants when change marks no longer sit beside source lines.

**Experiment (part of step 5, about four days).** With the fake shaper: a model test in the
style of `view/rowtree/model_test.go` over random paragraphs and edits, asserting that
`hit(caretRect(p)) == p` for every offset, that y is monotone in offset, and that an anchor's
screen y is unchanged by any edit or width change above it. A benchmark re-breaks a 32 KB flow.
And two offscreen renders of `ARCHITECTURE.md` (the prototype already renders offscreen, commit
`da89c43`), one reflowed and one with source line breaks kept, for the owner to choose between.

### 10.3 Is restart-and-converge sound?

§5.3 is my derivation from the spec's block rules. If a backward dependency reaches further
than the preceding leaf, or state equality misses a parameter, the incremental tree silently
diverges from the truth, and every layer above is wrong in ways that are hard to see.

**Experiment (step 2, about two days after step 1).** No incremental data structure is needed.
Instrument the full parser to record, at each leaf start, the chain parameters. For millions of
fuzzed (document, edit) pairs: re-run the full parser on only the lines from the restart point,
seeded with the recorded chain, stop at the first matching state, splice, and compare with a
full parse of the edited document. Every counterexample either fixes the rule or disproves it.
If it cannot be made sound, the fallback is coarser and still acceptable: restart and converge
only at document-level block boundaries, with a background parse for giant containers.

Runners-up: column latching feel in tables (covered by step 10's own tests); native math and
diagram rendering (deferred behind owner questions); image drawing cost through Gio's port.

---

## 11. Questions only the owner can answer

1. **Hard-wrapped paragraphs:** reflow them as one paragraph (recommended; §3.2), or keep source
   line breaks visible? §10.2 produces the two pictures.
2. **One buffer per document** with fenced items (§7.1), overriding note 06's per-item buffers
   and block-patch protocol for durable documents? This decides whether agents edit `.doc.md`
   as plain text.
3. **Mermaid.** Agents write it by default. Options: show as code; ask agents for D2 or dot
   instead; or fund a native Mermaid subset (flowchart and sequence), which is a project of its own.
4. **Math.** How much do you need it (ML notes suggest a lot)? A subset renderer with source
   fallback, or wait for something complete?
5. **Remote images:** never fetch without a click (recommended), or fetch within a workspace?
6. **The HTML whitelist** (§3.12): acceptable, or strictly none?
7. **Typing `|` in a cell** inserts `\|`, and table source is never auto-aligned. Both fine?
8. **"All markup visible, dimmed"** as a per-document setting: wanted, or is one behaviour enough?

## 12. What I could not determine

- Obsidian's exact reveal granularity, whether its table editor rewrites pipe alignment, and
  whether Typora normalises more than punctuation on save. The forum threads show the symptoms,
  not the mechanism.
- Statements by CodeMirror's author on hiding markdown syntax and on tables: the forum blocked
  fetching; the threads are [hide markdown syntax](https://discuss.codemirror.net/t/hide-markdown-syntax/7602)
  and [nested editors](https://discuss.codemirror.net/t/nested-editors-kind-of/4654), unread.
- How `@lezer/markdown` reuses block nodes. Worth reading before step 3; it is MIT.
- goldmark's position coverage, the CommonMark example count, and the licences of D2,
  `tdewolff/canvas` and MicroTeX: all from memory.
- Nothing here was run. Every budget in §8 is a target.
