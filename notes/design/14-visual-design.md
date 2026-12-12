# 14. The visual language of the window

_The pictures cited as `14-pictures/...` are not in this repository; `go run ./proto/design` draws most of them again._

Written 2026-11-20 by Claude (stream C, design). No product code. Every picture here is a real
render: `proto/design` draws mock screens through `port.Canvas` and `port.Shaper` on the
offscreen backend, with real fonts and code from `wire/`. Regenerate with
`go run ./proto/design` (pictures land in `notes/design/14-pictures/`; `-contrast` prints §3's table).
The mock content is one invented change ("calls honour their deadline"); the numbers in it are
made up but consistent. Note 15 covers the review and the tour as experiences.

## 0. One screen

**Before and after** (today's `dt -demo -shots` on the left): `14-pictures/before-after-review.png`,
`14-pictures/before-after-file.png`.

**Why today's window reads as a terminal**, in order of weight:
1. One face, one size, one weight for code, labels, counts and sentences.
2. Structure typed as characters: `==`, `[x]`, `[!]`, `@@`, `+-`, `why:`.
3. A permanent strip of key hints and a status line: two rows that are always talking.
4. Syntax colours leaking into sentences (`type`, `if`, numbers in prose turn purple and orange).
5. Twelve lines of legal text before the first change.

**The language in seven rules.**
1. **Three voices.** Code is monospace. The interface is a proportional sans. Sentences (comments,
   reasons, tour prose, the agent's words) are the same sans at reading size. Monospace appears
   only where the text is code, a path's line number, or a hash.
2. **Shapes are drawn, not typed.** Checkbox, disclosure, plus and minus, the progress strip,
   state dots: all paths. No bracket, equals sign or pipe is ever structure.
3. **Colour means one of five things** and nothing else: you (blue), the agent (violet), needs
   you (amber), added (green), removed or failed (red). Each also has a shape: your marks are
   round, the agent's are square. Importance is never a colour: it is position and weight.
   Done is never green: finished things go grey and small.
4. **Code is pastel; saturation belongs to state.** Syntax uses five low-chroma tones so the
   five meanings above are the only strong colours on screen.
5. **One row of chrome.** A pane has a 40 px header and nothing else fixed. No status line, no
   key strip, no tab strip, no borders around panes. Counters sit in the header and vanish at
   zero. The only hint at rest is one `?` key cap at the header's right end.
6. **One filled button per view**, for the one thing that sends or decides.
7. **Nothing moves that he did not move.** Agent edits land without animation; state changes
   show as a count in a fixed place.

**Attacked once** by a reviewer who rendered 80 hostile screens (§11). It broke the header, the
margin notes and the lane strip; all three were redrawn and the pictures here are the second
pass. His verdict on the first pass: "a competent, calm dark-theme editor", not yet a surprise.
I think the second pass is closer and that the surprise will come from the review working on a
real change, not from the drawing.

**Most unsure of** (detail in §10): the Go typeface as the interface face (it is what the port can
load today); right-to-left and CJK text, where the prototype's own layout fails
(`14-pictures/known-failure-rtl-tour.png`); the screens at 720 and 320 wide that were not redrawn.

**Port gaps this design ran into** (§8): no way to load a bundled or variable font; no stroke,
rounded rectangle or shadow primitive (all done here with polygons, which is fine); no OpenType
features (tabular figures).

## 1. Type

Evidence: `14-pictures/probe-fonts.png` draws every candidate through the real shaper.
Findings: the macOS system face (SF) is **not reachable** by name through Gio's font lookup (it
falls back silently); SF Mono resolves but only in one thin weight (variable font, default
instance); New York resolves in a display cut. Faces that load with real weights: Go, Go Mono
(both embedded, BSD licence, same on every platform), Helvetica Neue, Avenir Next, Menlo,
Charter, Georgia.

| Voice | Face | Why |
|---|---|---|
| Code | **Go Mono** 13 on 20 | Embedded, identical everywhere, pairs with the sans by design. Question 1 offers Menlo. |
| Interface | **Go** (the sans) 13 on 18 | The only proportional face with weights that the port can load on every platform today. Humanist, wide apertures, reads well at 11 to 13. |
| Sentences | **Go** 15 on 24 in documents, 13 on 18 in notes | One family keeps the window calm. Question 2 offers a serif (Charter) for tours. |

Honest note: with a font-loading call in the port I would test Inter and SF for the interface.
Go is a good face and a defensible identity for a Go editor, not a compromise I am hiding.

| Token | Size / line | Weight | Used for |
|---|---|---|---|
| `title` | 22 / 30 | 600 | One per document: a tour's title |
| `head` | 15 / 22 | 600 | Lane name, stop heading, panel title |
| `prose` | 15 / 24 | 400 | Tour answer and prose, a question's text |
| `ui` | 13 / 18 | 400; 500 for a button or a row's title; 600 for the file name in a header | Everything in the interface |
| `small` | 12 / 16 | 400; 500 for an actor's name | Counts, reasons, paths, state words |
| `micro` | 11 / 14 | 400 | Key caps, line numbers (mono), a note's state word |
| `code` | 13 / 20 | 400 | Code. Never bold, never italic (except a markdown file's headings, strong and emphasis, R83; never its code spans or fences) |
| `code-in-prose` | 13.5, on the prose line | 400 | A name inside a sentence, written in backticks |

Rules:
- Weight 600 at most once per row. No capitals for labels, no letter-spacing, no italics.
- A path is drawn as dim directory + strong name: `wire/` in tertiary, `client.go` in primary.
  When it must shrink, the directory is cut from its **head** (`…ng/enough/`), the name never.
  A name too long for its row is cut in the middle.
- Numbers that change in place (counters) are right-aligned so digits do not shift the label.
- Sentences are sentences: a full stop, no trailing colon, no ALL CAPS warnings.

## 2. Space and rhythm

A 4 px unit. Steps: 4, 8, 12, 16, 20, 28, 40.

| Thing | Value |
|---|---|
| Pane side padding | 20 |
| Pane header | 40 high, baseline at 25 |
| Code row | 20 |
| List row | 28 (tray), 32 (summon box, review item header), 40 (a kind in Mechanical), 56 (two-line queue row) |
| Lane heading | 36, 12 above the first item |
| Between review items | 12; between lanes 16 |
| Control height | 26 (button), 16 (checkbox), 18 (key cap) |
| Corner radius | 4 checkbox and key cap; 6 button, field, selected row; 8 excerpt and card; 12 floating panel |
| Hairline | 1 px, only between a pane and a tray, under a header strip, and inside floating panels |
| Margin column | 300 wide, 20 from the code column and from the window edge |
| Reading column (tour) | 760, centred when the window is at least 1280 wide |

Gutter of a code pane, from the pane's left edge: 8 | line numbers right-aligned at 44 | change
bar 52 to 55 | code at 68. In a diff the sign is centred at 64 and code starts at 76.

## 3. Colour

Values are sRGB, `0xRRGGBB`. Tints are given already composited over the canvas.

| Role | Dark | Light | Meaning |
|---|---|---|---|
| canvas | 17181B | FCFCFA | Where text lives |
| panel | 1D1E22 | F4F4F1 | Tray, excerpt, fold row |
| floating | 25262B | FFFFFF | Summon box, queue, comment box |
| hairline / control border | 2B2D32 / 44464D | E5E5E0 / C4C4BE | |
| text / secondary / tertiary | E4E4E1 / A6A7A4 / 8F918F | 1E1F21 / 55575A / 6E7073 | Tertiary never carries a fact alone |
| line number | 64666A | 8E9093 | |
| **you** | 6AA6FF | 1D62D6 | Caret, selection, focus, your comments, the one filled button |
| **agent** | AE93F2 | 6B43C7 | The agent's name, its words, lines it changed |
| **needs you** | E2AA4C | 9A5A00 | A question, a lapsed mark, a notice, a suspicion |
| **added** | 62BD7E | 1E7B3D | Sign and tint of added rows only |
| **removed / failed** | EB7068 | C0362D | Sign and tint of removed rows; a failed task or refused save |
| added tint / emphasis | 14 % / 32 % of added | 10 % / 26 % | Row background / changed words inside the row |
| selection | 30 % of you | 20 % | |
| comment wash | 10 % of you | 8 % | Rows a comment is anchored to |
| selected row / hover | 7 % / 4 % of text | 6 % / 3.5 % | |
| syntax: keyword, string, comment, number, type | 9FB2DA, A9C79C, 989C9A, D6B88F, 8FC7C1 | 3D5CA6, 38743A, 65686B, 8A5B00, 1B7472 | |

Contrast (WCAG 2, computed by `go run ./proto/design -contrast`, 56 pairs, none fails): text on
canvas 13.9 dark and 16.1 light; secondary 7.3 and 7.1; tertiary 5.6 and 4.8; every syntax tone at
least 5.4; code comment on an added tint 5.0 and 4.8; text on any tint at least 7; line numbers
3.1 (decorative; the caret and the header carry position).

Rules:
- Colour is never the only carrier. Every state also has a shape or a word: a draft's rule is
  dashed, a lapsed box holds a dot and a sentence, a removed row has a minus sign.
- A dot is 6 px. At most one dot per row.
- Blue and violet are 24 apart for normal vision and 4 apart for a protanope (measured by the
  attack). So the actor is never told by hue alone: your marks are round (ring while a draft,
  disc once sent), the agent's are a 7 px square, its gutter bar is two thin lines, its
  scrollbar tick is wide and flat, and its words always carry its name.
- A blue vertical bar means one thing: the item the keys act on.
- Reviewed, sent-and-answered, acknowledged: grey. They are finished, and green would make a
  finished page the brightest thing in the window.
- Red and green never mean bad and good outside a diff, with one exception: a failed task's dot.

## 4. Controls

All drawn in `proto/design/controls.go`; each function is the specification.

| Control | Geometry | States |
|---|---|---|
| Checkbox | 16 x 16, radius 4 | open: 1.5 px border (control border; secondary on hover). done: filled tertiary, check in canvas colour. lapsed: 1.5 px amber border, 5 px amber dot. partial: tertiary border and dash. cannot be marked: hairline border and a slash, with the reason in words beside it. focus: 2 px ring of you at 55 %, 3 px out |
| Button | 26 high, radius 6, 12 side padding, `ui` 500; optional key in `micro` at 62 % | primary: filled you, label 0E1420 dark or white light; hover lightens 12 %; pressed darkens 18 %; disabled: hairline fill, tertiary label. quiet: 1 px control border; hover and pressed fill like a row. bare: secondary text; hover fill |
| Key cap | 18 high, radius 4, 1 px border, `micro` | Inside the summon box, a button, a box he opened; and the one `?` in each pane header |
| Disclosure | 8 px chevron, 1.5 px stroke, right when closed, down when open | Tertiary; primary on hover |
| Text field | radius 6, 10 side padding | rest: 1 px control border. focus: 1.5 px you. Caret 2 px, you, the height of the line |
| List row | 28 or 32 | selected: rounded fill inset 6 or 8 px from the panel edge. hover: weaker fill. Never a border |
| Pane header | 40 | **Laid out from the right first**: `?`, then counters 20 apart (at most three; each gone at zero; a state he cannot act on, such as "claude · working", is tertiary words with no dot). The path gets what is left. Giving way, in order: the symbol goes; the directory is cut from its head; the directory goes; the name is cut in the middle |
| Marks | 8 px | yours: ring (draft), disc (sent). the agent's: 7 px square, radius 1. needs you: amber disc, or amber ring for a comment that lost its place. failed: red disc |
| Scrollbar | 12 px lane at the pane's right edge; thumb 6 wide, radius 3 | Thumb always there: text at 12 % at rest, 22 % while scrolling or under the pointer. Ticks always shown at the lane's right: yours 3 x 3, the agent's 6 x 2, needs-you 3 x 3 amber |
| Gutter bar | at x = 52, full row height | the agent changed this line since you last looked: two 1 px violet lines 1 px apart. you changed it: 3 px tertiary. a lapsed mark covers it: 3 px amber |
| Focus bar | 3 px, you, at the pane's left edge, the height of the focused item | The item the keys act on. One per pane. Nothing else is a blue bar |
| Note, closed | one 20 px row: mark at 5, first line of the text from 18 in secondary, cut with an ellipsis | The default. One note per code row fits exactly |
| Note, open | panel-colour card, radius 6, 6 px outside the text; text in primary, wrapped; then the state word in `micro`, or the agent's square, name and reply in `small` | Open only for the note whose lines hold the caret or the pointer. It may cover closed notes below it. Its lines carry the comment wash |
| Fold row | 22 high, panel colour, chevron and count | "12 unchanged lines" |
| Floating panel | radius 12, 1 px control border, shadow of eight stacked fills | The window behind is **not** dimmed: he may be deciding about the code under it |

## 5. Motion

| What | How long | Curve |
|---|---|---|
| A floating panel opens or closes | 120 ms, opacity and 4 px rise | ease-out |
| Disclosure, fold row opening | 120 ms height | ease-out |
| Jump to a place more than one screen away | none: cut, then the target row holds a selected-row fill for 600 ms | linear fade |
| Jump within the screen | 140 ms scroll | ease-out |
| Scrollbar thumb | fades out over 200 ms after 800 ms of rest | linear |
| A mark is set | none; the item collapses in 120 ms and the focus bar moves | ease-out |
| An agent's edit arrives in view | no movement of his caret row (note 05's anchor); changed rows get the agent wash, which fades over 1.2 s to the gutter bar | linear |
| Caret | solid while typing; blinks at 530 ms after 500 ms of rest; stops, solid, after 10 s | |

Never moves: text under his caret, a list he is reading (new items wait behind a count), a counter's
position, anything on a timer. No spinner anywhere: "working" is a word beside a violet dot.

## 6. Deliberately absent

Key-hint strip (click the `?` cap, or type `?` in the summon box: `summon-modes-dark.png`), status line (line and column
are in the `:` box), tab strip, file tree at rest, minimap, toasts, badges with filled colour,
icons beyond the eight drawn marks (check, chevron, cross, plus, minus, dot, ring, bar), borders
around panes, a dimmed backdrop behind panels, zebra rows, tooltips that open by themselves, any text in capitals, any animation
that loops.

## 7. The five screens

Breakpoints are per pane, not per window, and inclusive at the lower bound: **wide** 1100 and up
(margin column shown), **medium** 600 to 1099 (notes go under their lines), **phone** under 600.
Two panes side by side on a 13-inch screen (1440) are two medium panes. The tour has two more
(§7.4) because it has three columns.

Layer order on a code row, back to front: diff tint, inner-change emphasis, comment wash,
selection, text, caret.

### 7.1 A file, its comments and the tray

Pictures: `file-dark.png`, `file-light.png`, `file-compose-dark.png` (comment box, tray open),
`file-narrow-dark.png`, the first frame of `sheet-phone.png`. Under load:
`after-attack-notes-200-1440.png`, `after-attack-path-file-1440.png`.

- Header: `?`, "4 to review" (amber dot), the session's state in tertiary words; then the path.
- **Amended by ruling R33 (2026-11-20):** comments are not in the margin at any width. A
  commented range shows a quiet highlight and its gutter mark; the text is in a box under the
  last row of the range, closed until he clicks the mark (or uses its key), and opening never
  moves the line pointed at. The right margin is kept for per-line annotation such as blame.
  The two bullets on margin notes below describe the superseded design; the "medium and phone"
  bullet is now the rule everywhere, except that the caret alone no longer opens a note.
- A comment is a **closed note** in the margin on the first row of its range: mark and first
  line. Notes never overlap; a later note is pushed down one row. The note whose lines hold the
  caret is **open**: full text, state or reply, on a card; only its lines carry the wash.
- Code runs to the pane's edge. It gives way to the margin only on rows that hold a note. A
  line cut by either edge fades over its last 24 px.
- Medium and phone: a note sits under the last row of its range, 20 right of the code edge, at
  most 560 wide, closed unless the caret is in its lines; the code below moves down.
- The comment box opens 4 px under the last selected row, 460 wide, never wider than the pane
  minus 16. Its three keys are shown inside it.
- The tray is the unsent batch. **Closed (the default) it is one 40 px row**: chevron, "3
  drafts", in how many files, and Send with the count: the view's one filled button. Open, it
  lists the drafts (rows of 28: ring, place, text), four at most, then scrolls. No drafts: no
  tray. Sent and answered comments are not in it; they are the notes themselves.
- A place in the tray (`client.go:192`) is cut in the middle, never at the head.
- Phone: gutter 8 px narrower, counters reduce to the needs-you count, long lines scroll sideways.

Survives, with pictures: 200 comments, one per line; a 110-character path with a 60-character
name. Not drawn: a comment of 40 lines when open (rule: an open note is at most 12 lines, then
"more"); two notes that start on the same row when the pane is full of notes (rule: after a push
of more than 3 rows, the row's note reads "3 comments").

### 7.2 The review

Pictures: `review-dark.png`, `review-light.png`, `review-tail-dark.png` (Mechanical, Opaque and the
end), `review-narrow-dark.png`, the second frame of `sheet-phone.png`. Under load:
`after-attack-strip-3-vs-5000-1440.png`, `after-attack-path-review-720.png`.

- Header, left: "Review", the total and what it is against in words ("240 changes since the
  session began"), the base hash in mono. Right: `?`; then **the claim with its limits in one
  phrase**, "complete, within 2 limits", with an amber dot while any limit applies (a grey check
  and the one word only when none does); then, when the agent has changed things since this list
  was built, its square and "claude changed 2 since · u shows them" (note 12's strip, in a fixed
  place; the list does not move until he asks). The phrase opens the long form of the claim.
- **The lane strip**, 40 px: five **equal** segments, 8 px apart, in the order of the page. Each
  has its name, its count as text ("1 of 3", "212 proved"), and a 4 px bar of its own progress:
  filled = marked, amber = lapsed, dotted = proved and not yet acknowledged. The current lane's
  name is strong. Click a segment to go there. Under 640 wide: the current lane's name, and for
  the others the number left.
  (First pass drew widths by size. The attack showed a lane of 5,000 beside a lane of 3 crushes
  the lane that matters. Equal widths, counts as text.)
- If the completeness proof fails, the strip is replaced by one amber sentence and every box
  becomes "cannot be marked" (note 12 §8).
- Lane heading: name, then one tertiary phrase saying what the lane is and what is asked.
- Item header (32): checkbox at 20; `+n −n` right-aligned and laid out first; then the path by
  the header's rule (symbol goes first, then the directory's head).
- Reasons: each has a mark: amber dot and primary text for a suspicion, grey check for a proof,
  a 4 px grey dot for a plain fact. All on one 18 px row if they fit, otherwise one row each.
  Never chips. More than three: the three with evidence, then "2 more".
- Code: real line numbers for rows that exist. **Removed rows have no number**: they are not a
  place. Inner changes get the emphasis tint with a 2 px radius.
- A comment in a review is the same note as in a file; its rows carry the wash over the tint.
- The agent's own sentence about an item sits in the margin under its name in violet, at most
  two lines; more folds. The editor's reasons and the agent's words never share a line.
- A marked item collapses to its header in secondary text. A lapsed item opens again showing
  **what changed since the mark**, under one amber sentence, with "show all" beside it.
- Mechanical: one 40 px row per kind of proof: box, chevron, name, count, check and proof
  sentence (dropped under 900 wide). The focused kind shows "Acknowledge 31". The first press
  opens two members picked at random; the second acknowledges (note 02 B6.4).
- The page ends with the count sentence and Finish, disabled until nothing is left **and nothing
  from the agent is waiting behind `u`**; the sentence says which.
- Medium: no margin; notes and the agent's sentence go under their rows.

Not redrawn after the attack: the tail at 720 and at 320 (the first pass overprinted the
Acknowledge button there; the rule above fixes the cause, no picture proves it).

### 7.3 The summon box

Pictures: `summon-dark.png`, `summon-light.png`, `summon-modes-dark.png` (six states), frame five of
`sheet-phone.png`.

- 640 wide, 88 from the top, centred; on a phone the pane's width minus 16. Input row 48 with
  `prose` text; rows 32; at most 8 rows, then it scrolls. Nothing behind it dims.
- Empty: what needs him first (a mark and a phrase on the right), then recent. A hint row of
  five key caps is shown **only while the input is empty**.
- Typed letters are shown by weight in the name, not by colour. Directory after the name, in
  tertiary, cut from its head.
- `>` commands with their keys as caps on the right. `@` symbols in the code face with a kind
  letter in a 16 px box and the line on the right. `:` shows the three rows around the target.
  `?` lists the keys for where he is. Nothing found: one sentence.

### 7.4 A tour

Pictures: `tour-dark.png`, `tour-light.png`, `tour-end-dark.png`, frames three and six of
`sheet-phone.png`.

- Header: "Tour", who wrote it, the session; on the right `?`, the stops and how many he has seen.
- **1440 and up**: three columns: the outline, the 760 reading column (centred), the 300 note margin.
  **1280 to 1439**: outline and reading column; notes go under their blocks.
  **600 to 1279**: one column from x = 56; the stops are listed once under the answer with their
  place on the right. **Phone**: column from 20.
- The outline: stops 26 px apart; the current one is strong (weight only); a grey check once seen.
- Title, then the answer in `prose`, primary. Then stops: number in tertiary hanging left of the
  heading, one paragraph, then blocks. A name in backticks is set in the code face.
- A code or diff block: one `small` line (path in secondary 500, range in tertiary), then the
  code on the panel colour, radius 8. **Its state is named only when it is not "live and as
  written"**: then an amber dot and a phrase on the right of that line.
- A claim: a panel-colour card. First line: the agent's name in violet with "says", then the
  claim. Second line: what the editor could check (grey check) and what it could not (amber dot),
  in words. A chevron opens the evidence.
- A question: a card on the needs-you wash with a 2 px amber rule. The first option is the
  page's one filled button; options carry digit keys, which work only while the card has the
  focus. Under them one line says what answering does (note 15 §4).
- The tour ends with a hairline and "Not on this tour": how many changes, how many **to read**
  (every lane that is not proved, not only Decisions), how many proved; and a quiet button to
  the review.

### 7.5 Waiting for you

Pictures: `queue-dark.png`, `queue-light.png`, `queue-empty-dark.png`, frame four of `sheet-phone.png`.

- The same floating panel as the summon box, 720 wide, nothing dimmed. It is opened by a key or
  by clicking a needs-you counter. It is never open by itself.
- Order: agents that are stopped on him first, oldest first; then by age. The rule is printed in
  tertiary at the top right, because an order without a stated reason is a wall.
- A question is answerable in the row: who asks (violet), which session, how long it has been
  stopped (amber), the question in `prose`, the options as quiet buttons with digit keys, and
  "Look first".
- Other rows are 56 high: mark, title in `ui` 500, one line of detail; age and source on the
  right. A review's detail line counts what is to read and what is proved, in those words.
- At most five rows. The rest are one line: "3 more that can wait", with what they are.
- Empty: one sentence. No illustration.
- Phone: full width, options stack.

## 8. What the port needs for this (for the builders)

| Need | Today | Ask |
|---|---|---|
| Load a font we ship, and reach the system face | Family names only; SF falls back silently; variable fonts give one weight | `Shaper` accepts font bytes (or the backend registers a bundled collection); variation axes later |
| Rounded rectangle, ring, line, disc | `FillPath` with a polygon works and looks right at 2x | Nothing urgent. Keep the helpers in `ui`, not in the port |
| Shadow | Eight stacked translucent fills | Nothing urgent |
| Tabular figures | Not expressible | Font features on `FontSpec`, later |
| Mixed faces in one line | `FontRun` already does it | - |
| Images | "To come" | Not needed by any screen here |

## 9. Five questions for Piyush, as pictures

Each file shows A on the left and B on the right. My pick is stated so he can disagree quickly.

| | Picture | A | B | I would pick |
|---|---|---|---|---|
| 1 | `q1-code-face.png` | Code in Go Mono | Code in Menlo | A: one family, same on every machine |
| 2 | `q2-prose-face.png` | Tour prose in the sans | Tour prose in a serif (Charter) | A; B makes a tour feel like a document, and is the one place a second family could earn its keep |
| 3 | `q3-syntax.png` | Pastel syntax | Today's vivid syntax | A: the five state colours stay the loudest things |
| 4 | `q4-notes.png` | Comments in the margin | Comments under their lines | A when wide; B is what a narrow pane gets anyway |
| 5 | `q5-hints.png` | Only the `?` cap at rest | One quiet line of four keys | A; B if the first week shows he hunts for keys |

## 10. Unsure, and not shown

- **Face.** Go as the interface face is the best the port can load, not the best I can imagine.
- **Right-to-left and CJK fail in the prototype** (`known-failure-rtl-tour.png`): Hebrew and
  Arabic are laid out left-aligned with runs in the wrong order, a bold title in Arabic renders
  as boxes (the fallback face has no 600 weight), and CJK without spaces does not wrap. These
  are faults of the prototype's 40-line paragraph code, but the real `ui` text layout must be
  shown to pass the same picture. Rules: paragraph direction from the first strong character;
  break CJK per character; when the fallback face lacks a weight, use 400; code never mirrors;
  the margin stays on the right.
- **Not redrawn at 720 and 320** after the attack: review tail, queue, tour end. The first pass
  overprinted there (attack pictures, scratch only).
- **Hover, pressed and focus states** are specified in §4 and drawn only for buttons and boxes.
- **No key strip.** Zen says remove it; a first-time user may be lost. The `?` cap is the
  compromise; question 5.
- **Light theme** was checked for contrast and looked at in four pictures, not used.
- **Motion** is specified from experience, not prototyped.
- Pictures are 2x renders. The attack rendered 1x and 1.5x: bars, dots, hairlines and dashes
  held. I did not look at those myself.

## 11. What the attack changed (2026-11-20)

One reviewer who had not seen the design, told to break it, with the prototype to render hostile
content (`proto/design/attack.go`; `go run ./proto/design -only atk-` renders its screens).

| Finding | Evidence | Change |
|---|---|---|
| A 110-character path overprinted the header's counters and an item's `+n −n` | first-pass render | Right side is laid out first; symbol, then directory, then name give way (§4) |
| 200 comments: the eleventh note sat 740 px from its line; every row was washed | first-pass render | Notes are one row closed; only the caret's note is open and washed (§7.1) |
| The strip's rule and its picture disagreed; by the rule a lane of 5,000 took 86 % | first-pass render | Equal segments, counts as text (§7.2) |
| You and agent differed by hue only: 4 apart for a protanope | measured | A shape per actor (§3, §4) |
| "3 drafts" was said four times; the tray took 19 % of the height | count | The tray is one row; the header counter is gone |
| A blue bar meant focus, anchor, sent note and current stop | reading | It means focus |
| Long lines were cut by the margin with no sign | first-pass render | Code runs under an empty margin; cut lines fade |
| Wrapped reasons read as one sentence | first-pass render | A mark on each; one row each when they do not fit |
| Breakpoints disagreed (1100 against 1280), a tour note overflowed | reading, render | §7 and §7.4 state them once |
| A dimmed backdrop hid the code he was deciding about | argument | No dimming |
| A scrollbar with ticks and no thumb loses position | argument | Faint thumb at rest |
| Right-to-left and CJK | render | Not fixed; §10 |
| Review tail, queue and tour end overprint at 720 and 320 | render | Cause fixed for the tail; not redrawn; §10 |

Held under attack: 1x and 1.5x scale, the light theme for every meaning, long paths in summon
rows, diff signs for colour-blind readers. Judged right for this user, not merely fashionable:
grey "done", pastel syntax, no status line.
