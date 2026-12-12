# Markdown parsing for in-place styling (study, 2026-11-23)

Sources: CommonMark 0.31.2 (spec.commonmark.org, latest, 2024-01-28; 652 examples in spec.json),
GFM spec 0.29-gfm (github.github.com/gfm), goldmark v1.8.2 source (claims CommonMark 0.31.2).
Section numbers: CM = CommonMark 0.31.2, GFM = the GFM spec. Measured corpus: this repo's
notes/ (44 files, 18,076 lines), parsed with goldmark+GFM and grep.

## 1. Block rules that change styling
- Two passes (CM Appendix "A parsing strategy"): blocks first, line by line; inlines second, per
  paragraph/heading/cell. Inline spans never cross a block boundary, but do cross lines inside one.
- Indentation: "0-3 spaces" everywhere; 4+ means indented code or continuation. Tabs count to the
  next multiple of 4 (CM 2.2). All columns below are relative to the enclosing container.
- ATX heading (CM 4.2): 1-6 `#` then space/tab or end of line. `#5` is a paragraph. One line.
- Thematic break (CM 4.1): 3+ of one of `- * _`, spaces/tabs between, nothing else. Beats a list
  item (`* * *`, `- - -` are breaks, CM 5.2).
- Setext heading (CM 4.3): a `===` or `---` line (0-3 indent) directly under paragraph lines turns
  the WHOLE paragraph above (possibly several lines) into a heading. With no paragraph above,
  `---` is a thematic break. Not after a lazy line or inside a list item's other container.
- Indented code (CM 4.4): 4+ columns past the container's content column, and it CANNOT interrupt
  a paragraph (an indented line after text is a continuation line). Ends at a less-indented
  non-blank line; blank lines inside belong to it.
- Fences (CM 4.5): 0-3 indent, 3+ backticks or 3+ tildes. Backtick info string may not contain a
  backtick (so ``` ``x`` ``` inline is not a fence). Close: same char, at least as long, 0-3 indent,
  only spaces after. Unclosed: runs to the end of its container (list item / quote) or document.
  Can interrupt a paragraph. Content lines lose up to the opener's indent.
- HTML blocks (CM 4.6): 7 kinds. A line starting `<div`, `<!--`, `<pre`... or (kind 7) a complete
  tag alone on its line. Ends per kind (often at a blank line); no inline styling inside. Kind 7
  cannot interrupt a paragraph. We do not style HTML, but must not apply emphasis inside it.
- Link reference definitions (CM 4.7): `[label]: dest "title"`, may span lines, cannot interrupt
  a paragraph. Not styled as text; their existence decides whether `[label]` elsewhere is a link.
- Paragraph (CM 4.8) ends at a blank line or at a block that may interrupt it (heading, fence,
  break, quote, bullet item, ordered item starting at 1, HTML kinds 1-6, GFM table).
- Block quote (CM 5.1): `>` at 0-3 indent, one optional space after. Lazy continuation: a
  paragraph line without `>` still continues the quoted paragraph (never a fence or list).
- List item (CM 5.2): marker `- + *` or 1-9 digits + `.`/`)`, then 1-4 spaces; content column =
  marker width + spaces (5+ spaces: content column is marker+1, rest is indented code). Following
  lines belong to the item if indented to the content column, or are lazy paragraph lines, or
  blank. Empty item (marker alone) cannot interrupt a paragraph; an ordered item can interrupt a
  paragraph only if it is `1.`/`1)`. A list (CM 5.3) continues while the marker type (same bullet
  char, or same `.`/`)` delimiter) stays; changing `-` to `*` starts a new list.

## 2. Inline rules that change which bytes get which style
- Precedence (CM 6, 6.1): code spans, autolinks and raw HTML bind first, left to right; then
  links; emphasis last. A backtick run of length n opens a span closed by the next run of exactly
  n; unmatched runs are literal text. Backslashes do NOT escape inside code spans.
- Emphasis (CM 6.2): a delimiter run is a maximal run of `*` or of `_`. Left-flanking: not
  followed by Unicode whitespace, and (not followed by punctuation, or preceded by whitespace/
  punctuation/line start). Right-flanking mirrors it. `*` opens if left-flanking, closes if
  right-flanking. `_` additionally may not open/close inside a word (snake_case never emphasis).
  "Rule of 3": if one side can both open and close, lengths summing to a multiple of 3 do not
  match unless both are multiples of 3. Matching uses the delimiter-stack algorithm (CM Appendix,
  "process emphasis"); strong takes 2 delimiters, emphasis 1; leftovers are literal. Do not
  approximate with regex: copy the algorithm, it is ~150 lines and per-paragraph.
- Links (CM 6.3): inline `[text](dest "title")`; reference `[text][label]`, `[label][]`,
  `[label]` only when a definition exists. Brackets in text must balance; links cannot nest;
  `]` followed by `(` with a bad destination falls back to literal text. Images (CM 6.4) = `!` +
  link form. Link brackets bind before emphasis: `*[a*](u)` is a link, the `*` literal.
- Autolinks (CM 6.5): `<scheme:...>` (scheme 2-32 chars, no spaces/`<`) or `<email>`.
- Raw HTML (CM 6.6): `<file>` or `<id>` is an open tag, i.e. raw HTML, not text (16 hits in notes/).
- Backslash escapes (CM 2.4): `\` + ASCII punctuation makes it literal (kills a delimiter, a
  pipe, a bracket). Entities (CM 2.5): `&ast;` is never a delimiter. Style-wise: escape and entity
  bytes are plain text, the char after `\` is not a marker.

## 3. GFM extras
- Tables (GFM 4.10): a header line, then a delimiter row of cells `:?-+:?` split by `|`; header
  cell count must equal delimiter cell count, else no table. Header = only the last line of a
  paragraph (earlier lines stay paragraph; goldmark does the same as a paragraph transformer).
  Body rows continue until a blank line or another block start; rows need no pipe at all; extra
  cells dropped, missing ones empty. Cells split on every unescaped `|`, EVEN inside backticks
  (`\|` is the only way; goldmark checks this byte by byte). Leading/trailing pipe optional.
- Strikethrough (GFM 6.5): one or two `~` with emphasis-like flanking; opener and closer the same
  length; 3+ is literal. Single tildes count: one notes file has two accidental strikes (`~+122 ..`).
- Task list (GFM 5.3): `[ ]`, `[x]`, `[X]` + whitespace at the start of a list item's first
  paragraph. Style the 3 bytes.
- Extended autolinks (GFM 6.9): `www.`, `http://`, `https://` (and bare emails) at line start or
  after whitespace or `* _ ~ (`. Trailing `?!.,:*_~` stripped, a trailing `)` only if unbalanced,
  a trailing `&entity;` stripped, `<` ends it. Not inside code spans or links.

## 4. Where line-at-a-time goes wrong, ranked by how often it bites in notes/
Corpus counts (goldmark): 3,563 list items, 7,190 code spans, 2,554 emphasis, 265 tables (2,133
rows), 74 fences (1,827 lines inside = 10% of all lines), 945 headings, 9 indented code blocks,
62 inline spans that cross a line, 0 setext headings, 1 block quote, 0 ref definitions.
1. Fence state. 10% of lines are fence bodies; misreading one flips every later line. Carry
   (in fence?, char, length, indent, container depth). Cheapest correct: per-line end state; after
   an edit, re-scan forward until a line's end state equals the stored one.
2. List containers. 3,066 indented continuation lines, 614 nested items, 6 fences inside items.
   Carry a stack of content columns (and quote depth). Decides continuation vs nested item vs
   indented code vs new paragraph. Same convergence rule as 1; the stack is the state.
3. Tables. Header row is only known from line 2 (one line of lookahead); rows end at a blank
   line, not at a line without pipes. Carry (in table?, column count). 8 notes rows have a pipe
   inside backticks that GitHub also splits; match that, do not "fix" it.
4. Inline spans across lines (62 here: 44 emphasis, 18 code spans; plus accidental ones).
   Carry nothing per line; instead run inlines per paragraph (block from item 1-3 gives the
   paragraph's line range). Re-run only the edited paragraph. Cheap and exact.
5. Flanking and intraword `_` (496 lines with snake_case, ~2,200 `**` lines). Line-local but needs
   the real rules plus the delimiter stack, not a regex; regex fails rule-of-3 and nesting.
6. Paragraph-sensitive starts: indented code cannot interrupt a paragraph; `2.` cannot; `---`
   under text is a setext heading, not a rule (81 `---` lines here, all after a blank today).
   Carry one bit: "previous line is an open paragraph" (and its first line, for setext restyle).
7. Lazy continuation (28 lines after a list item, quotes rare). Same paragraph bit as 6.
8. Reference links: `[x]` is a link only if `[x]: ...` exists. Keep a doc-wide label set; restyle
   bracket spans when it changes. 0 definitions here. Then raw HTML/escapes (<20 lines, line-local).

## 5. Measuring against goldmark
- Run both on each spec.json example (652) plus GFM's extension tests (goldmark
  extension/_test/{table,strikethrough,tasklist,linkify}.txt) plus every notes/*.md file.
- Block level, per source line: the innermost leaf kind (paragraph, heading level, setext,
  thematic break, fence-open/body/close, indented code, HTML block, table header/delimiter/row,
  blank) plus the container path (quote depth, list depth). Compare as a string per line.
- Inline level, per byte: one style set per byte from {code, emph, strong, strike, link-text,
  link-dest, autolink, html, marker}. goldmark gives start Pos() on most nodes and exact Text
  segments; derive a node's span as [Pos, end of last Text descendant + closing marker length].
  Mark marker bytes (`*`, backticks, `[`, `](...)`) as "marker" on both sides so delimiters count.
- Score: % of examples fully equal and % of bytes equal; report HTML blocks, raw HTML, entities
  and image alt text separately (we don't style them).
- Realistic targets (estimates, not yet measured) for a simple parser with real block containers, the CM delimiter algorithm
  and per-paragraph inline runs: ~85-90% of spec examples exact (the misses cluster in HTML blocks,
  link refs, odd list/tab cases), >99.5% of bytes, 100% of notes/ lines at block level. A purely
  line-local regex styler lands near 55-65% of examples; that gap is the case for real containers.

## 6. goldmark as a test-time oracle
- Licence MIT; CommonMark 0.31.2 compliant; GFM (tables, strikethrough 1-2 tildes, task list,
  linkify) built in; pure Go, v1.8.2 already in the module cache.
- Positions: block Lines() segments are exact; inline Text segments exact; other nodes have a
  start Pos() only (ends derived), so the per-byte comparison needs a small adapter.
- Fit: yes, as oracle only; where it and GitHub disagree, follow GitHub and log the case.

## 7. What was built (R83, ruling (c), 2026-11-23)
- Whole-file reparse per revision; no incremental state. Measured at d193cc8e: 74.6% of spec
  examples exact (517 of 693), 99.58% of bytes, 99.99% of notes/ lines. A keystroke with its
  frame: 50 KB 0.26 / 1.3 ms (median / p99), 200 KB 1.1 / 2.9 ms, 1 MB 7.1 / 12.5 ms.
- Dropped, shown as plain text: HTML blocks (a paragraph: tags plain, emphasis may form among
  them), link reference definitions and reference links (plain, brackets undimmed), GFM extended
  autolinks (bare www./http(s):// URLs plain; `<https://...>` still a link). The review's
  removed rows are not styled.
- The 176 examples missed, by family (from the oracle's per-example output):

| Family | Missed | Why |
|---|---|---|
| Reference links (Links 40, Images 14, definitions 20) | 74 | dropped by the ruling |
| HTML blocks | 42 | dropped by the ruling |
| GFM extended autolinks (linkify) | 17 | dropped by the ruling |
| List items and lists | 11 | lazy and blank-line edge cases, empty items |
| Code blocks (fenced 4, indented 3) | 7 | blank lines at a block's ends |
| Emphasis | 7 | which byte of a run is left over |
| Inline links and images | 4 | bad destinations taken as links, nested images |
| Autolinks (e-mail) | 4 | not styled |
| Escapes and entities | 4 | an escaped byte inside a destination or label |
| Other (tabs, headings, quotes, table, strikethrough) | 6 | single edge cases |

- Why the estimate (~85-90%) was off: it assumed HTML blocks, reference links and linkify were
  parsed. The 133 examples those three account for are 19% of the suite; without them the rest
  would be 650 of 693 (93.8%), above the estimate.
