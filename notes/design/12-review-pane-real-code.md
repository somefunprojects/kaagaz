# 12. The review pane as real code: first slice of M4

Design only, 2026-11-20. Nothing here is built. It replaces the flat text of cmd-2
(`docview.NewFlat`, ui DECISIONS 5) with the composite document of note 06, cut down to what a
review needs. Invariants are numbered `I1..I33` and written so a test can fail them.
Departures from earlier notes are listed in §11.

## 0. What a reviewer sees

The second pane is one scrolling document: a lane title, a file header, one short header per
review item (mark box, place, reasons), then the code. The code is the real file: syntax
colours, real line numbers, a caret. He types in it and the file tab beside it changes; the
agent writes the file and the lines change here. Removed lines sit above as read-only rows. A
mark box flips to `[~]` the moment the lines under it change, and a strip at the top says
`agent changed 3 items (2 you reviewed) · 1 new · u`. The list does not move until he presses
`u`. The first line still states the base and the limit of the promise (`review/claim`).

Out of scope: tours, citations, editable prose, saving a composite, multi-cursor across items,
side-by-side, folds. No owned text is editable and nothing is persisted, so R4.2 is not assumed.

## 1. Packages and seams

| Package | Holds | Imports (beyond std) |
|---|---|---|
| `syntax/` (new) | `Tokens`, `Source`, `Service` (§6) | `text/buffer`, `internal/safego` |
| `syntax/goscan/` (new) | interim Go token source on `go/scanner` | `syntax` |
| `composite/` (new) | nodes, excerpts, snapshots; knows nothing of reviews (§2) | `text/{buffer,marker,rope}` |
| `review/reviewcomp/` (new) | `Feed` (§7), `Project`, `check.go` (§8) | `composite`, `review/claim`; one file imports `reviewdoc` |
| `composite/compview/` (new) | adapter to `view.DisplaySource`; binds buffers (§2.5) | `composite`, `view`, `syntax` |
| `view/` (changed) | `Editor` becomes a list of windows (§3); `Item` grows | as today + `syntax` |
| `ui/review.go` (changed) | wires Feed → Project → compview → Editor; strip; keys | as today |
| `backend/giosurface/` | unchanged: no new port call | - |

Rejected: the projection inside `reviewdoc/docview` (a parallel builder is editing that tree);
`composite` importing `view` (`compview` is the one bridge, as `docview` is today).
`docview.NewFlat` stays as the fallback the pane offers when the composite's proof fails (`F`).

## 2. Data model

### 2.1 Nodes

A snapshot is a flat, ordered slice of nodes in pre-order with a depth (note 06 §4.1's
flattened tree; the sum-tree waits until §9 needs it).

```go
package composite

type Kind uint8  // Notice, Lane, File, ItemHead, Text, Gap
type Role uint8  // of a Text node: New, Old, Copy, Meta
type State uint8 // of a Text node: Unbound, Live, Removed

type Node struct {
	ID    uint64   // stable for the life of the Doc
	Kind  Kind
	Depth uint8    // Lane 0, File 1, ItemHead 2, Text and Gap 3
	Item  int      // index of the review item it belongs to, -1 for none
	Head  []Cell   // every Kind but Text: an owned row, not buffer text
	Text  *Excerpt // Text
}
type Cell struct{ Text string; Role CellRole } // MarkBox, Title, Place, Chip, Count, Dim
type Excerpt struct {
	Role    Role; State State
	Buf     *buffer.Buffer // New and Live: the real file's buffer; else an owned read-only buffer
	Win     marker.ID      // window marker in Buf; 0 = the whole buffer
	Focus   []marker.ID    // New: one per part of the item shown in this window
	BindRev buffer.Rev     // revision at which the window's text was verified
	BindSum [32]byte       // SHA-256 of the window's shown text at BindRev
	Line0   int            // Old: base line of the first row, for the gutter
}
func (d *Doc) Publish(nodes []Node, keys []string) *Snapshot // immutable; assigns IDs by key
```

- **IDs.** The Doc maps a full-length key to a counter; a key seen before keeps its ID. Keys:
  lane number; `file|lane|path`; `item|ContentID`; `text|ContentID|role|n`. No hash prefixes
  (R22.4). **I1:** no two nodes of a snapshot share an ID; a key keeps its ID across publishes.
- **Header rows** are nodes with `Head`: no byte offsets, no caret, hit-tested by cell.
  Rejected: rowtree blocks above a window's first line (note 05 §4.4: headers are items).
- **Every text row is a window on a buffer**, removed lines and fallbacks included: an owned,
  read-only `buffer.Buffer` made from ledger bytes, never saved. One painter, one caret and
  selection model. Rejected: old lines as blocks (not selectable, a second painter).

### 2.2 The four text roles

| Role | Buffer | When | Editable |
|---|---|---|---|
| New, Live | the real file's buffer | every new line of the part is shown byte for byte (`Line.Exact`) and the bytes were found in the buffer (§2.5) | yes |
| New, Unbound | owned copy of the part's new bytes | until bound, or binding refused (the reason is a chip) | no |
| Old | owned copy of the part's old bytes, when every old line is `Exact` | removed side of a hunk; a deleted text file | no |
| Copy | owned buffer of the row's own lines (`RowLines`), escapes and all | a side with any line that is not `Exact`: hidden characters, look-alikes, binary, digests | no |
| Meta | owned buffer of the row's fact lines (`mode`, `rename`, `why:`, `tags:`) | when the row has such lines | no |

A side with one inexact line is shown whole as Copy. That keeps P7 (unambiguous text) without
glyph substitution in the layout. Rejected for now: escapes as atomic chips in a live window.

### 2.3 Excerpt bounds

Window marker: layer `marker.NewLayer("composite.window")`, `AlwaysGrows`, `OnDelete: Shrink`.
Focus markers: layer `composite.focus`, `NeverGrows`, `OnDelete: Collapse` (a comment's spec:
the bytes a mark is about). At projection a window is `[S, E)`: `S` a line start, `E` the start
of the line after the last shown line, or the end of the text: the part's new lines plus 3
context lines each side, clipped to the file.

**The line rule.** What a window shows is derived, never stored: for marker `[s, e)` at any
revision, the whole lines from the line holding `s` to the line holding `e-1`; for an empty
marker, nothing (state Removed). **I2:** at every revision the shown text equals that line range
of the buffer and the window's row tree has exactly that many lines (against a brute-force
`[]byte` model after random edits by three actors; the tree is spliced, never rebuilt).

Caret range: `[s0, eT]`, from the first shown line's start to the end of the last shown line
without its terminator. The final terminator cannot be selected.

| Edit (by anyone) | Marker | Shown |
|---|---|---|
| inside | grows, shrinks | the edit |
| insert exactly at `s` or at `e` | grows | the text joins the window; at `e` the line it lands on is pulled in whole |
| delete across a bound | shrinks to the survivor | the first or last shown line is the joined line, whole |
| one replacement covers `[s, e)` and inserts text | spans the inserted text | the replacement |
| every byte deleted, nothing inserted | empty | Removed: a Gap row `all N lines removed by <actor>` and the reviewed bytes as an Unbound copy |
| text inserted later at an empty marker (undo of the deletion) | grows again | Live again; drifted unless the bytes match (§5) |

Why `AlwaysGrows` + `Shrink`: the reader's own Enter, paste, or select-the-excerpt-and-type at
an edge must stay in the window with no extra step. Rejected: note 06 §6.1 (`NeverGrows`, the
view extends the window): a marker cannot be moved, and remove-and-add at a stamped revision is
a retry loop with a fallback (view DECISIONS 3) on the keystroke path. Cost accepted: an agent's
insertion exactly at a bound joins the window as context, and trips drift. Stickiness is a
field of the excerpt so a later profile can choose otherwise.

**Overlap and touch.** Parts of one item whose windows overlap or touch become one window with
several focus markers. Windows of different items are never merged or trimmed: a context line
may show in two items, and text inserted at a shared bound shows in both until the next Update.
**I3:** two nodes over the same bytes paint the same text for them in every frame. Rejected:
merging across items (each must stay separately markable and may sit in another lane).

### 2.4 What an item becomes

A `Lane` node per lane; a `File` node when the path differs from the item before it in the lane
(reviewdoc orders by file group); per item one `ItemHead` (`[ ]`, a place such as `func Key` or
`@@ base line 41`, `+a −b`, reason chips), a Meta node if needed, then per part or merged group
an Old node and a New node. Every other row of the feed becomes a Notice node with its text.
Collapsing stays `Session.SetOptions`; a collapsed item cannot be marked (P5).

### 2.5 Binding a New node to the real buffer

Ledger offsets are of the file on disk when scanned; the buffer may hold unsaved text.
`compview` binds and never guesses (the rule of `comments.Attach`):

1. `Buffers.Acquire(path)` returns the workspace's `*view.Document` (the file tab's: one buffer,
   history and save state) and its disk-equal revisions, `(rev, SHA-256)` at open, save and
   clean merge (API request: `Document.DiskRevs()`).
2. If one has the target manifest's SHA: stamp the part's target range there, `Resolve` to head.
3. Else: the only exact occurrence of the part's new bytes with its context lines.
4. Either way, Live only if `text[focus] == Part.New` at the bind revision; else Unbound with
   the chip `buffer differs from the reviewed file`.

**I4:** a New node is Live only if at `BindRev` every focus range equals its part's new bytes.
A wrong offset can cost a live view; it cannot show wrong bytes as the reviewed ones.

## 3. One render path: `Editor` is a list of windows

Today `Editor` holds one buffer's state and paints `Item(0)` (view DECISIONS D1). Decision: the
per-buffer fields (`positions`, `wrapState`, `lines`, `long`) move into an unexported `window`;
`Editor` keeps the list (heights index, scroll anchor, focus), chrome, input and the port. A
file tab is the same `Editor` with one window, `Window == 0`, no header. No second view type.

```go
type Item struct {
	ID       ItemID
	Kind     ItemKind         // TextWindow, Header
	Buffer   *buffer.Snapshot
	Window   marker.ID        // 0 = whole buffer
	Target   EditTarget       // nil = read-only; else Buf() *buffer.Buffer, Hist() *history.History
	Lines    LineStyler       // nil = plain; else per line: class (Added, Removed, Meta), gutter text
	Head     []HeadCell       // Kind == Header
	EstLines int              // height estimate until the window is materialised
}
type SourceSnapshot interface {
	Rev() uint64                 // equal Rev ⇒ identical item list
	Len() int
	Item(i int) Item
	Index(id ItemID) (int, bool)
} // a hit test returns Hit{Item, Region (Text, Gutter, Header, Below), Off, Cell}
```

Build tactic: `Editor` embeds the focused `*window`, so `e.sel` and `e.rev` keep meaning "the
focused window's" and white-box tests compile; paint and layout functions take the window as
receiver. **I5:** the existing `view` suite passes with no test file edited. **I6:** no code in
`view` outside `source.go` branches on the item count (source scan, target 0; note 06 §5.3).
Rejected: a pane of N `view.Editor`s (N input method clients and scroll anchors, no caret across
items; note 06 §15 refuses it). Rejected: one editor per file with the rest folded (rowtree
never hides line 0).

### 3.1 Positions (R6)

A position is `DocPos{Item, Off}`, `Off` a byte offset in that item's buffer, never flattened.
Each materialised window owns one `positions` at one revision of its buffer; `advance` stays
the only function that moves it. List state holds no offsets: the anchor (§3.3), focus (an
`ItemID`), a span (two `ItemID`s; its byte ends live in those windows' `positions`). **I7:** the
R6 checker passes with `window.positions` and `listState` added to its allow-list, nothing else.

### 3.2 Caret, selection, multi-cursor, copy

- One window has carets (the focus) unless a span exists; leaving a window drops its selection.
  **I8:** at most one window has a non-empty selection, or a span is set; never both.
- Down on a window's last row goes to the first row of the next text node, keeping the goal x;
  Up, Left and Right cross likewise. Header and Gap nodes are skipped. Read-only text nodes
  take a caret (select, copy).
- **Span.** Shift-motion or a drag across a node bound makes `span{anchor, head DocPos}`,
  painted per node and full width on headers between. Copy-only: an edit command is refused
  with `selection spans N items: copy only` (06 §6.2). A plain motion collapses it to the head.
- **Multi-cursor** inside one window works as in a file tab; `addBelow/Above` stop at the
  window's edge; add-next-occurrence searches the window. Across items: not here (06's `DocTx`).
- **Select all:** the focused window's caret range; pressed again, a span over the document.
- **Copy:** inside one node, exactly the selected bytes (**I9**). For a span: each text node's
  selected bytes in order, each piece ending in a newline and preceded by a locator line
  (`path:L1-L2`; `path (base):L1-L2` for Old; none for Copy and Meta). Headers are not copied.

### 3.3 Scroll anchor

`(ItemID, marker.ID, row, dy)`: the item whose row is first in the viewport; for a text item a
marker (layer `view.scroll`, as today) at the start of that row's line, the wrap row, and `dy`
units into the row; for a header item no marker and row 0. No y is stored.

- **I10:** a height change of any other item, and any edit outside the anchor row's line, moves
  no pixel of the anchor row (W6, across items).
- Marker's line no longer shown: the nearest shown row of the same item; `anchorMoved` counts
  it and the item header flashes once (R17: no quiet fallback).
- Anchor item gone after a new snapshot, in order: (1) an item of the same buffer whose shown
  range holds the marker's offset; (2) the nearest later item of the old order that still
  exists; (3) the nearest earlier; (4) the top. **I11:** in case (1) the anchor byte paints at
  the same y as the frame before. The anchor stays W6's first visible row.

## 4. Editing in place

**One choke point.** Every own edit of a window goes through `window.commit(change.Set)`.
**I12:** every replacement `[a, b)` satisfies `s0 ≤ a ≤ b ≤ eT` at `positions.rev`, or the whole
command is refused: nothing applied, an edge pulse, the reason in the strip. Backspace at `s0`,
Delete at `eT`, join-lines on the last line and move-line past an edge are no-ops by this one
rule. A read-only window refuses every edit (`old side`; `copy: o opens the file`).
**I13 (no cross-item edit):** every entry the pane commits at revision r lies inside the closed
marker range of the committing window at r-1, also after the buffer rebased it over an agent's
entries (property test with an interleaved writer). **I14 (edit equivalence):** the buffer
after an edit through an excerpt equals the buffer after the same `buffer.Tx` applied directly.

**Undo** is per actor through the buffer's own `history.History`, shared with the file tab.
cmd-Z acts on the focused window's buffer: take the human's top undo group, `Preview` it, and
run `UndoGroup(id, AllOrNothing)` only if every range the inverse touches lies inside some
window of this pane on that buffer; else refuse with `last edit to <path> is at line N, outside
what this pane shows: o opens it`. **I15:** cmd-Z and redo in the pane change no byte that no
window of the pane shows. **I16:** when allowed, text and selection afterwards equal the file
tab's cmd-Z. Agent turns are not undone from here (ARCHITECTURE question 7).
Rejected: a pane-level undo stack (two orders for one file; 06 §6.3's composite group arrives
with `DocTx`). Rejected: plain `Hist.Undo` (it can revert a line the reader cannot see).

**Input method (R7, R24).** One marked range in the pane, in the focused window; `Editor`
forwards `TextInputClient` to it, in that buffer's coordinates as a file tab does.
**I17:** at most one window has a marked range.
- Composed text at an edge is an own edit and joins the window (§2.3); no special case.
- Focus moving to another window ends the composition first and resets the platform's picture
  (`plat`, `imeSnap`), as a focus loss and gain. Suspended cursors exist only inside the
  focused window, so R24's slots are unchanged.
- An agent edit that empties the window during a composition ends it (marked text replaced);
  the caret moves to the nearest surviving item, with a flash. Update (§5) waits for the end.

**Save.** cmd-S saves the focused window's Document only. **Comments.** `c` on a selection in a
Live node calls `Book.Add(path, Selection{Rev, Start, End, Quote}, body)` with the window's
revision and offsets, as a file tab does (`Buffers.Acquire` attaches the buffer to the Book);
the per-window `Decor` hook draws ranges, so a comment shows in both panes. On Old, Copy and
Unbound nodes `c` is refused with the reason, until `comments` has a base anchor.

## 5. The agent edits under an open review (02 C5)

Content and structure change at different times.

- **Content is live.** An agent's write reaches the buffer (`MergeDisk`); every Live window on
  it paints the new text next frame, as the file tab does. The anchor row holds (I10).
- **Structure is frozen.** The pane shows one snapshot. A reload builds the next off the UI
  goroutine and holds it as `pending`. **I18:** between two Updates the sequence of node IDs
  painted is constant (binding and drift change nodes in place).
- **Drift, at once.** A window is drifted when the SHA-256 of its shown text differs from
  `BindSum`; recomputed lazily, at paint and at mark time, for windows an entry touched. Its
  item's box reads `[~]` with the chip `changed since loaded` and by whom (the entries' actors).
  **I19:** an item with a drifted window cannot be marked. Drift never touches a stored mark;
  only a reload lapses one (reviewdoc P3, P4).
- **The strip** has a fixed height in the pane's chrome, so it never shifts text:
  `agent changed 3 items (2 you reviewed) · 1 new · 1 gone · u`. **I20:** its numbers are set
  differences of ContentIDs, and of states, between the shown and the pending document.
- **Update** (`u`, a click, or by itself when the pane does not have the keyboard): swap in
  `pending`, resolve the anchor (§3.3), keep the caret if its node survived, else move it by
  the same rule with a flash. Re-ranking happens only here. **I21:** after Update no item whose
  bytes changed is drawn reviewed. **I22:** the progress line is `Feed.Progress()` of the shown
  document; drift is a separate, labelled number.
- Marks go to the session's newest document; a mark for an item it no longer holds fails
  (`ErrNotShown`) and the strip says to update.

The reader's own edit in an excerpt is the same case: the item drifts, and after save and
reload it is a new item whose earlier mark lapsed. Rejected: 02 C5's folding of the user's
edits into the base (the ledger is a difference of two content manifests, R22; it knows no
author). Rejected: re-ranking live (jumps); appending to the old order (R14: promotion).

## 6. Syntax colours

```go
package syntax

type Class uint8 // Plain, Keyword, String, Comment, Number, Punct, Name
type Span struct{ From, To int; Class Class }
type Tokens interface { // immutable, of one revision
	Rev() buffer.Rev
	Spans(from, to int, emit func(Span)) // ordered, disjoint, inside [from, to); gaps are Plain
	Note() string                        // "" or the limit in force, shown in the file header
}
type Source interface {
	Handles(path string) bool
	Scan(ctx context.Context, snap *buffer.Snapshot, prev Tokens) (Tokens, error)
}
func (s *Service) Tokens(b *buffer.Buffer) Tokens // newest finished scan, rev ≤ head; never blocks
```

- The `Spans` third of note 11 §3.4's `Tree`: either tree-sitter runtime implements `Source`.
- **Paint never waits.** A frame takes the newest `Tokens`. Lines no entry touched since
  `Tokens.Rev()` use its spans, shifted; touched lines use today's per-line stand-in
  (`view.HighlightLine`) until the next scan lands. **I23:** colour is in no layout or shape
  cache key (`LineLayout` builds spans from the line text today; that moves out). **I24:** a
  `Source` that blocks, errors or panics leaves every frame on time and the text plain.
- **Interim Go source:** `go/scanner` over the whole file at one revision, off the UI goroutine,
  cancelled when a newer revision exists. Limits, said in `Note()`: lexical only (a name is not
  known to be a type or a function); a full rescan per revision; after an unterminated string
  or comment the rest is one token; over 1 MiB, or 50 ms twice running, it turns off. Old and
  Copy nodes are scanned alone (`colours of a fragment`); other languages keep the stand-in.
- **Colour never carries meaning alone.** Added and removed: gutter sign `+`/`−`. Mark state:
  box text `[ ]`, `[x]`, `[~]`, `[!]` (lapsed), `[-]` (cannot be marked), `[?]` (not proved).
  Drift, binding and syntax limits: chips with words. **I25:** with a theme whose colours are
  all equal, any two item states, line classes or roles still differ in the painted glyphs.

## 7. Lanes and reasons: the `Feed`

`reviewcomp` sees the review document only through `Feed`. One file, `feed_reviewdoc.go`,
implements it over `*reviewdoc.Session` and alone imports `reviewdoc`; new units and reasons
arrive as data.

```go
type Feed interface {
	Rev() uint64                   // changes iff the document changed
	Claim() claim.Claim; Progress() string
	Proved() (ok bool, why string) // the document's own proof (reviewdoc.Check)
	Rows(yield func(Row) bool)     // presentation order
	Mark(id, receipt [32]byte) error; Unmark(id [32]byte) error
}
type Row struct {
	Kind  RowKind  // Banner, Base, Notice, Lane, Item, Placeholder, Excluded, Lapsed
	Text  []string // the row's own lines (RowLines); a Lane's title
	Count int
	Item  *Item
}
type Item struct {
	ID            [32]byte // ContentID
	Path, OldPath string
	Place         string   // "func Key", "@@ base line 41": a label, never parsed
	State, Why    string   // "unreviewed", "reviewed", "lapsed", "cannot be marked"; why
	Reasons       []Reason // Signal, Evidence, Proof string; Suspicion bool
	Tags, Meta    []string
	Parts         []Part
}
type Part struct {
	Old, New           []byte
	OldExact, NewExact bool     // every line of that side is shown byte for byte
	OldText, NewText   []string // the row's lines for each side
	BaseLine, TargetOff int     // TargetOff from the ledger atom's hunk: a hint only (I4)
	TargetSHA          string   // manifest SHA-256 of the target file
}
```

**I26:** `reviewcomp` holds no string literal that is a signal's or a lane's name (source scan).
Reasons are painted as `Signal: Evidence`, so untracked, ignored, generated, off-task and
unpushed reasons need no change here; a reason about the whole change is a Notice row. A symbol
unit is an item with several parts and a `Place`.

## 8. Completeness

Three proofs in a chain; none trusts the next.

1. `reviewdoc.Check` (exists): the document holds every atom of the ledger and its row text
   decodes to the bytes (P1). `Feed.Proved` reports it.
2. `reviewcomp.Check(feed, snap)` (new): the composite shows the document.
3. Mark-time equality (I4, I19): what is on screen now is what the document says.

`Check` reads the snapshot only through `view.SourceSnapshot`, as the view does, and proves:
- **I27:** the feed's rows and the snapshot's node groups correspond one to one, in order.
- **I28:** for every item and part: each focus range of a Live New node holds exactly
  `Part.New` (read from `Item.Buffer`); an Unbound New node's text is `Part.New`; an Old node's
  is `Part.Old`; a Copy node's lines are `OldText` or `NewText`; the Meta node's lines are
  `Meta`; every line of a non-item row is in its Notice node. No Text node is unaccounted for.
- **I29:** every Lane, File and Placeholder header shows the feed's count.
- **I30:** `check.go` calls nothing of `reviewcomp`'s builder files or of `compview` (parse
  test, as `TestCheckSharesNoCode`); defects planted in `Project` and in binding with
  `go test -overlay` are each noticed by Check or the suite, none survives.

A snapshot that fails shows a Banner node first, boxes read `[?]`, marks are refused and `F`
shows the flat text (P2 carried over). Check runs where the snapshot is built, off the UI
goroutine. **I31:** the first node's text is `claim.Short` (after `b`, the long form) of
`Feed.Claim()`; the pane has no claim words of its own (R23).

**Seen before marked.** The view records which rows of which items were inside the viewport in
a painted frame (`Editor.Seen(ItemID) (from, to int)`), reset for a window when its text
changes. **I32:** `m` calls `Feed.Mark` only if every row of every Text node of the item was
seen; otherwise it scrolls to the first unseen row and says how many remain (the doubt of
reviewdoc DECISIONS 4: "a caller can compute a receipt without painting").

## 9. Performance and the 3% gate

Virtualised: a `window` (row tree, line cache, positions, spans) exists only for text nodes
within two screens of the viewport, the focus and the ends of a span; LRU cap 64. Any other
text node is `EstLines × lineH` (exact with wrap off; corrected on layout, the anchor absorbs
it). Buffers are acquired within two screens and released five minutes after their last window
unless modified. Tokens: painted rows only. Heights index: a Fenwick tree over nodes.

Targets (M4 Pro, fake shaper as view W11; corrected to measured numbers in DECISIONS per R17):

| Case | Target |
|---|---|
| Keystroke + frame in an excerpt, 1,000 items over 100 buffers | ≤ 0.2 ms (file tab today 0.07 ms) |
| Scroll frame, mixed nodes | ≤ 0.3 ms |
| Agent rewrites 200 hunks in a buffer with 300 windows on it | ≤ 5 ms on the UI goroutine |
| Update: swap a 20,000-item snapshot built and checked off-thread | ≤ 2 ms on the UI goroutine |
| Project + Check, 20,000 one-line items | ≤ 0.3 s off-thread |
| Memory per unmaterialised node; per-edit work | ≤ 300 B; no growth with nodes seen or history (R17) |

**The 3% gate.** D1 records that no direct path is left to compare with, so the gate runs
against history: `BenchmarkKeystroke`, `BenchmarkWidthChange1M`, `BenchmarkWrapOff1M` and the
three `BenchmarkZZReview2Small*`, at the parent commit of slice 3 and at its head, alternated
ten times on a quiet machine, compared with `benchstat`. **I33:** time/op of the one-item path
is at most 3% over the parent on each, and allocs/op is not higher on any (also pinned by a
test, since time gates flake under load). On failure fix the list path; never fork the renderer.

## 10. Build plan

| # | Slice | Packages | Ships | Tests |
|---|---|---|---|---|
| 1 | Token seam and Go source, in file tabs | `syntax`, `syntax/goscan`, `view` (spans out of `LineLayout`), `ui` | context-aware Go colours in cmd-1; the limit in the header | I23, I24; truncated and broken files; cancel on a newer rev; stale-line fallback |
| 2 | Headless composite and its proof | `composite`, `review/reviewcomp` | a text dump of the composite of this repo's history; no window | I1-I3, I26-I31 with overlay mutants; §2.3's table row by row |
| 3 | The window: one bounded item | `view`, `composite/compview` | a file pane showing one editable excerpt | I5-I7, I12-I14, I33; random edits by three actors against the model |
| 4 | The list: many items, read-only | `view`, `compview`, `ui/review.go` | cmd-2 is the composite: headers, live coloured code, old rows, marks; `F` falls back | I4, I8-I11, I18, I25, I32; headless frame dumps; the loop demo |
| 5 | Editing and the agent underneath | `view`, `compview`, `ui` | typing, cmd-Z, input method in an excerpt; drift, strip, `u` | I15-I17, I19-I22; IME traces at both edges; monkey test with the stand-in agent |
| 6 | Comments and budgets | `ui`, `compview`, `comments` (base anchor, if agreed) | `c` in an excerpt, shown in both panes | §9's table as benchmarks and bounded-growth tests |

Slices 1 and 2 touch disjoint packages and can run in parallel. Slice 3 is the risky one and
changes nothing a user sees, so it stands alone. Slice 4 is the one to show. API requests:
`view.Document.DiskRevs()` (slice 4); a base-side anchor in `comments` (slice 6, if agreed).

## 11. Where this departs from ARCHITECTURE, a ruling or an earlier note

1. **Note 06 §6.1** (windows `NeverGrows`, extended by the view): `AlwaysGrows` + `Shrink` and
   a derived line rule (§2.3). ARCHITECTURE's Composite row is unaffected.
2. **Note 02 C5** (own edits fold into the base): impossible under R22; they become review
   items (§5). Question 1.
3. **reviewdoc P5** binds a receipt to the row's text "as the caller displayed it"; for exact
   parts the pane displays the bytes instead. The digest is kept and the proof of display
   becomes I28 + I32: not weaker, but P5's wording no longer describes the mechanism.
4. **ARCHITECTURE's 3% gate** names a direct view as baseline; none exists. §9 uses the parent.
5. **Note 06 §8.1** (review state in the ledger, ids from unit ids) and **note 05 §4.6** (anchor
   the caret row): reviewdoc DECISIONS 2-3 and view W6 already ruled otherwise; followed here.
6. **R4.2** is not assumed: prose as one buffer would be a Text node with a new role, prose as
   block patches an owned node like a header. Not a conflict; stated because M4 starts here.

## 12. Where this design is weakest (worst first)

1. **The `Editor` split (slice 3).** 21,000 lines assume one buffer. Embedding keeps tests
   compiling and lets `e.sel` silently mean the focused window inside code painting another
   one; no invariant here catches that class, and it shows only with two items on screen.
2. **Binding (§2.5).** A file with unsaved text and no disk-equal revision falls back to
   read-only copies; after a merge into unsaved text no such revision may exist. So "live" may
   hold mainly for files the human has not touched.
3. **`AlwaysGrows` windows.** Text inserted at a shared bound shows in two items, and an edit
   to the line after a window pulls it in. Right for a review, I think; not designed for tours.
4. **Inexact sides are copies.** One zero-width character makes a whole side a read-only
   escaped copy: safe (R14), and it looks like a regression exactly on the suspicious items.
5. **Drift is lazy and provisional.** It covers materialised windows only. Between an agent's
   write and the reload, an item whose bytes still match can be marked and lapse a second later.
6. **Seen-before-marked (I32)** is a floor ("was in the viewport"), not proof of reading, and
   may be too strict for a 2,000-line new file.
7. **Undo can refuse two ways** (I15, and `AllOrNothing` of view E3), each with only a line in
   the strip. **Old-side text** is a fragment: colours may be wrong, comments refused for now.
8. **`go/scanner` colours:** lexical, rescanned whole; 50 ms and 1 MiB are guesses. The seam
   may prove too small for folds and symbol headers, which need the rest of note 11's `Tree`.
9. **§9's numbers are targets**; the Fenwick rebuild per `Rev` and a `Publish` per bound node
   will change first. **Not designed:** sticky item header, context growth (`+`/`-`/`z`),
   collapsing a file group, find across items.

## 13. Questions only Piyush can answer

1. A line you fix inside the review becomes a change you must then mark like any other (R22
   leaves no other honest reading). Accept, or should the ledger learn who wrote what?
2. While you read and the agent writes: the code under your eyes changes at once; order, lanes
   and marks change only on `u`. Right, or should the code freeze too until `u`?
3. May an item be marked reviewed if some of its lines were never on screen? (I32 says no.)
4. Are lexical-only Go colours good enough to show other people before the tree-sitter decision?
5. cmd-Z here refuses when your last edit to the file is outside the pane. Right, or jump there?
6. Three context lines around a change, growing when the agent writes next to them: right?
   And comments on removed lines and deleted files need a new anchor in `comments`: wanted now?
7. R4.2 (who stores owned prose) is still open. This slice does not need it; tours do.

## Attack 2026-11-20

Read against `view/` (source.go, external.go, merge3), `text/marker`, `text/buffer`,
`review/reviewdoc` (Decls, Task, WorkspaceRow, P5), `port/`, R14, R22-R26, 02 C5, 06 §6.1. Two
new facts: views embed in a host (desktop, later phones: read, tap a line, comment, send; no
keyboard, hover or local disk), and "your GUI is practically a TUI". **B** breaks a promise,
**U** undefined, **T** taste.

### B1. A coarse agent write turns every window into the whole file (§2.3; weak decision 2)
`merge3.Merge` reports a middle larger than `maxCells` (4M cells) as one replacement. A 200k-line
file has 300 windows; the agent edits lines 10 and 190,000; `MergeDisk` applies one replacement
over ~190k lines. Windows are `AlwaysGrows` + `Shrink`, so by §2.3's row "one replacement covers
[s, e)" each now spans the inserted text: 300 drifted copies of 190k lines, the anchor item 190k
lines tall. `gofmt` or a regenerated file does the same at smaller scale. I2 holds; the pane dies.
**Fix:** no window marker. A window is its focus markers (`NeverGrows`, `Collapse`) plus two
integers, context lines before and after, changed only by `window.commit` by the lines its own
edit adds or removes at an edge. Shown lines stay derived. Agent text at an edge stays outside; a
focus whose bytes were all replaced is `Deleted` and the item says "rewritten by <actor> ·
Update". No marker is ever moved, so 06 §6.1's retry loop is gone too. Restate I13 on that range.

### B2. The reader's unsaved edit disappears on Update (§2.5; weak decision 3)
He types a fix in an excerpt and does not save; the agent writes another file; he presses `u`.
The ledger reads disk, step 4 finds the buffer differs, the node becomes an Unbound copy of the
disk bytes, and the line he typed is gone from the pane. §0's "he types in it" lasts one Update.
Worse: after any `MergeDisk` into unsaved text no disk-equal revision exists (external.go keeps
`ext.base` as a string for exactly that reason), so touched files rarely bind at all.
**Fix:** bind on disk text, then map. Find the part in the Document's disk text (TargetSHA must
match), map the range into the buffer through a line diff disk→buffer (merge3's `diff`).
Restate I4: Live only if the disk range equals `Part.New` and the buffer range differs from it
exactly by the reader's unsaved hunks, shown at once as drift with `your unsaved edit` (I19 then
refuses the mark: honest). API request `Document.DiskText() (text, sha)`, not `DiskRevs`.

### B3. Removed lines of a merged group get wrong numbers and lose their place (§2.4)
Parts at base lines 41, 45, 49 touch within 3 context lines and merge. §2.4 gives the group one
Old node with one `Line0`: rows numbered 41, 42, 43 for lines 41, 45, 49, all stacked above the
window, far from what replaced them. This is the first thing a reviewer reads.
**Fix:** removed lines inline where each part starts: a rowtree block in the live window whose
content is an owned line run painted by the same `LineLayout`, with its own base numbers;
select and copy per block. Fallback for slice 4: one Old node per part with its own `Line0`, and
parts with removed lines never merge (context repeats; accept).

### B4. The checker trusts the builder's adapter (§8, R14)
`reviewcomp.Check` sees the document only through `Feed`, built by builder-side
`feed_reviewdoc.go`. `RowKind` has no Workspace kind; a `default: continue` in the adapter
drops `*WorkspaceRow` (UNCOMMITTED, unpushed: R25's main careless-agent facts) and Check
passes. Item heads are unchecked (I29 is counts only): a rename under the wrong path, or an atom
with no parts (mode change, empty file added) whose only display is the head, goes unnoticed.
**Fix:** `check.go` reads `reviewdoc.Doc` rows and `RowLines` itself (importing the truth is
allowed; sharing the builder is not), proves every row line is painted by some node, head
cells included, and every `AtomID` is in exactly one item group. Mutant: adapter drops a kind.

### B5. Lazily bound nodes are proved Live by the code that bound them (§8, §9)
Buffers are acquired within two screens, so most New nodes are Unbound at Check and bind later
through compview's own I4 test: the builder checks itself (R14). **Fix:** check.go exports
`CheckBound(feedItem, view.Item) error`; compview calls it at every bind (extend I30's parse test).

### B6. I20 cannot produce "changed" (§5)
ContentIDs hash content: a changed item is one gone plus one new, so set differences give only
`new` and `gone`. **Fix:** "changed" = gone and new sharing path and first `Decl` (base line for
non-Go); "you reviewed" = pending items carrying a `Lapsed` mark (reviewdoc pairs by Place).

### B7. The pane assumes a keyboard; on a phone three promises break (§4, §5)
(a) "Update by itself when the pane does not have the keyboard" is always true on a phone, so
items re-rank under the thumb; use 02 C5's rule: only when no reviewed item is affected and the
viewport has been still 2 s. (b) `m u c F b o` are keys only and `c` needs a selection: make each
a view command with a pointer target (mark control in the head, Update button in the strip, tap
a gutter = comment on that line). (c) Comments on Old lines wait for slice 6, yet "tap a line,
comment" on a removed line is the common phone case: move the base anchor into slice 4. `port`
requests: pointer kind (touch, mouse), long press, show/hide soft keyboard.

### U1. Two windows of one buffer at different revisions in one frame (I3)
Each window advances its own `positions`; nothing makes them agree. Rule: per frame one
`Snapshot()` per buffer, and every materialised window on it advances to that revision first.

### U2. Others
- Removed state: are the Gap and copy new nodes (breaks I18) or one node changing in place? Say
  in place.
- Buffer release after five minutes drops the focus markers; on reacquire the node rebinds by
  §2.5 and may be Unbound. Say so; keep its ID.
- Seen (I32) resets for a whole window on any change: one agent edit to a context line of a
  2,000-line new file sends him back to scroll it all. Reset only rows whose lines changed.
- I16: when the undone group lies in another window, focus and caret go where? Say: there.
- `Buffers.Acquire` returns workspace Documents: does a 2,000-file review open 2,000 tabs and
  watchers? Make `Buffers` a port the host supplies (remote worktrees, R25; no disk on a phone);
  Check reads bytes off-thread; Documents open only when shown.
- At phone width wrap is on, so `EstLines × lineH` is wrong for unmaterialised nodes; the anchor
  absorbs it, the scrollbar thumb does not. State it as accepted.

### T1. It still looks like a TUI (§0, §6)
§0 and §6 specify `[ ]`, `[x]`, `[~]`, `· u`, `@@ base line 41`: the look he rejected. I25 is
right and is met by shape, not ASCII. Proposed look, to write into §0 before slice 4:
- Code in mono; lane, file, item heads, chips and strip in the UI sans font (`port.FontSpec`):
  lane 15 semibold; path 13 semibold, directory in the secondary colour; place 13 regular.
- Mark control drawn (`Canvas.FillPath`): ring (unreviewed), filled check (reviewed), ring with
  a dot and the word "changed" (drift), struck ring with its reason (cannot mark).
- Reasons as rounded pills with words; `+3 −1` as coloured numerals, signs kept.
- Removed lines inline on a tinted band with `−` in the gutter (B3); no `@@` text.
- Spacing carries structure: 8 px between items, 24 px and a rule between files; the file
  header sticks while its items scroll.
- Strip is a banner with a button: "The agent changed 3 items, 2 you reviewed  [Show]".
- No key-hint strip in a view: hints in tooltips and the command list; none on phones. Heads at
  least 44 pt tall on touch. So heads need their own height and font: `EstLines` → `EstHeight`.

### T2. Smaller points
- Inexact side as whole Copy (weakness 4): keep, but highlight the offending character so the
  suspicious item reads as "here is why", not as a regression.
- C5: folding is impossible under R22, agreed. Cheaper honest help: paint ranges the buffer log
  attributes to the human as "yours" within an item. Annotation only, never placement (R14).
- P5: make the receipt the digest of `RowLines` rebuilt from the bytes the window shows at mark
  time (bound buffer snapshot), not from `Part.New`. Then `MarkDisplayed` fails when the screen
  shows other bytes and P5's wording describes the mechanism again.
- I33 "against the parent" compounds: five slice-3 commits at 2% each pass and cost 10%. Tag the
  commit before slice 3, record its numbers in view DECISIONS, gate every later commit on it.

### Weak decision 1: `Editor` as a list with the focused window embedded
Direction right (one view type is also what embedding in a host wants); tactic wrong. Embedding
exists only to satisfy I5, and it keeps compiling exactly the feared bug (`e.sel` while painting
another window). **Instead:** no embedding; per-window fields move to `window`, every use becomes
`w.`, white-box tests are rewritten by a recorded script (`gofmt -r` lines checked in) in a commit
of its own. I5 restated: the suite passes after only that rewrite. Add a source test: a function
with a `*window` receiver or parameter reads no per-window field through `e`. Also move chrome
and the keymap (`NewKeymapLayer(DemoKeymap, MacKeymap)` in the constructor) out of `Editor`: the
host supplies them, so a phone pane has none.

### Performance
- 5,000 items: ≈20k nodes are cheap; binding is the cost (B5, U2: bytes for Check, Documents only
  when shown).
- 200k-line file excerpted many times: fine per window after B1; over 1 MiB `goscan` is off, so
  it is uncoloured: say so in the file header.
- Agent rewriting a file under the review: B1 is the failure; after it, drift is one SHA per
  touched focus per settled merge, not per frame.

### Build plan
Slice 1 is small, shippable and visible: keep. Slice 2 keep, with B4's checker. Reorder for what
is shown and used on a phone: slice 4 ships read-only excerpts, marks, the T1 look, pointer
targets (B7) and comments on new and removed lines; editing (slice 5) after. Cut from the first
showable version: spans across items, multi-cursor in excerpts, cmd-Z policy, select-all-twice,
`F` as a key (a banner button instead).

### Verdict
Build with the listed changes, after redesigning two parts: §2.3 window bounds (focus plus
own-edit context counts, B1) and §2.5 binding (disk text, then map, B2). §8's checker reads
`reviewdoc` rows itself (B4, B5). §0 and §6 describe the T1 look before slice 4.

## Revision 2026-11-20 (after the attack; this section wins over §1-§10 where they differ)

**R1. Window bounds (replaces §2.3; B1).** No window marker. An excerpt is its focus markers
(layer `composite.focus`, `NeverGrows`, `OnDelete: Collapse`; one per part) plus two integers,
`Before` and `After`: context lines above the first focus and below the last. Shown lines are
derived at every revision: `[line(first focus start) - Before, line(last focus end) + After]`,
clipped to the file; never empty (a collapsed focus still names a line). Only the reader's own
edit changes the counts: `window.commit` keeps the window's first line and moves its last line
by the net lines the edit added (I13 restated: every own replacement lies inside the shown lines
at the revision it was computed on). Anyone else's text at an edge stays outside; text they put
between context and focus pushes context out, it never grows the window. **I2':** shown lines
≤ focus lines + Before + After at every revision (random edits by three actors). A focus whose
bytes were all replaced is collapsed: the head says `rewritten · Show` and the item cannot be
marked. No marker is moved, so 06 §6.1's retry loop is not needed.

**R2. Binding (replaces §2.5; B2).** `Document.DiskText()` returns the text the file is taken to
hold (the saved revision's, or the merge base kept beside unsaved text). A part's target offset
is its base offset plus the size change of the file's earlier hunks; it is Live only if the disk
text there equals `Part.New` (else: the only exact occurrence; else Unbound, with the reason).
The disk range is mapped into the buffer through a line diff disk→buffer; identity when the
buffer is not modified. Unsaved text inside a focus is shown live, at once drifted (`your
unsaved edit`), never a read-only copy. **I4':** Live ⇒ the disk range equals `Part.New`.

**R3. Removed lines (B3).** Inline, as row blocks of the live window (`rowtree` blocks above the
first line of each part's focus; below the last line for a removal at the end of the file):
owned lines with their own base line numbers, `−` in the gutter, a tinted band, painted by the
same `LineLayout`. Parts of an item therefore merge freely. Not selectable yet.

**R4. Checker (B4, B5).** Package `ui/reviewcomp/compcheck` imports `reviewdoc`, `composite` and
`text/buffer`, nothing of the builder. It walks `Doc.Rows` itself: every row has its node group
in order (a `WorkspaceRow` included); every `RowLines` line of a non-item row is a head line;
an item's head carries its paths, state and every reason; every part's new bytes are the focus
text (Live), or the copy's, and its old bytes the block's; every `AtomID` is in exactly one
group. `CheckBound` runs at every late bind. Mutants: dropped row kind, wrong path, swapped part.

**R5. Render path (replaces §3's tactic; weak decision 1).** Not `Editor` as a list of windows,
and no embedding. `view.List` is the composite's view: it owns the one scroll position
(item, row, dy), focus, the input-method client and the header rows, and hosts one **windowed
`Editor`** per materialised text item (`Editor.Window`: shown line range and row blocks, asked
for the snapshot each advance; `Editor.embed`: no own scroll, status or background). Text rows
of a file tab and of an excerpt are painted by the same `Editor.Frame` loop; nothing is forked.
§3 rejected "a pane of N editors" for N input clients, N scroll anchors and no caret across
items: the List has one of each and moves the caret across items itself. Why not the split:
two other builders edit `view/` now, and a scripted rewrite of 21,000 lines would collide with
both; this is additive (new files, five hooks in `Editor`). Cost, stated: per materialised item
an `Editor` (≈ 2 kB + its line cache), LRU 64; spans across items are not possible until the
split. **Doubt**, first in the list for the next attack. I5 holds trivially (no test edited).

**R6. Look and pointer (T1, B7; finer look rulings later).** Every size, colour and font of the
pane comes from one `view.ListStyle` value (named tokens: `LaneFont`, `PathFont`, `PlaceFont`,
`ItemGap`, `FileGap`, `HeadH`, `Pill*`, `Mark*`, `Removed*`, `Banner*`); structure code holds
no literal. Drawn controls (`Canvas.FillPath`), four shapes: mark (ring, filled check, ring with
dot, struck ring), pill, button, gutter mark. Heads are owned rows hit-tested by cell; a cell
may be a control with an action name. Every action is a pointer target: mark control, `Show`
(update) and `Plain text` buttons in the banner, gutter tap = comment on that line. Keys are
shortcuts for the same actions (cmd-chords, since letters type into the code). Nothing assumes
hover (hover only repeats what a tap shows), a keyboard, a resizable window or local files
(`Buffers` is supplied by the host). Heads are `HeadH` tall (44 on touch, a token).

**R7. Gutter comment marks (Piyush, 2026-11-20).** The gutter has a mark column. Every line that
carries a comment shows a drawn mark whose *shape* says the state: draft (hollow diamond), with
the agent (filled dot), answered (check), changed (ring with dot), orphaned (struck ring, at its
last known line). The commented range is tinted only while the caret is on a marked line, the
pointer is on the mark, or the comment's tray row is selected or under the pointer. A tap on the
mark selects the comment in the tray; a tap on the tray row selects its range (exists). Marks
are placed through the comment's anchor each frame, so they move with the text. The hook is
`Editor.Marks(snap, from, to) []decor.Mark`; file tabs and excerpts share it.

**R8. Packages and slices as built.** `view/syntax`, `view/syntax/goscan` (§6 unchanged);
`view/composite` (nodes, excerpts, R1; imports no `view`); `view/list.go`, `view/window.go`
(R5); `ui/reviewcomp` (project, bind) and `ui/reviewcomp/compcheck` (R4): under `ui/` because
`review/**` belongs to another stream. Slice 1': token seam, colours in file tabs and excerpts,
gutter marks. Slice 2': composite, windowed editor, List, projection, binding, checker, the
pane (flat text stays behind the `Plain text` button and as the proof-failed fallback).

**Not in these slices:** spans and copy across items; the cmd-Z policy of §4 (cmd-Z is the
buffer's own undo, the caret clamped after); seen-before-marked (I32); §5's pending/Update
split (a reload swaps the snapshot, keeping IDs and the anchor; a banner counts what changed);
sticky file header; comments on removed lines; touch events (`port` has none: B7's requests
stand); §9's 20,000-item budgets. As built: view DECISIONS L1-L8, ui DECISIONS (2026-11-20).
