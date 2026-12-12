# 19 — Markdown Direct Prose Editing: Architecture & Rollout Plan

Status: **Approved for Phase 1 (1A then 1B)**, 2026-11-25. Branch `md-prose-plan`.
Builds on: `ARCHITECTURE.md`, `RULINGS.md` (R78, R83, R84, R86, R87, R88, R90, R91), `05-text-view-rendering.md`, `07-markdown-live-editing.md`, `13-tour-format.md`, `14-visual-design.md`, `18-ime-sync.md`, `markdown-parsing.md`, and the live codebase (`view/mdstyle/`, `view/`, `ui/`, `port/`, `backend/giosurface/`, `comments/`, `text/`).

> **RULINGS (Piyush, 2026-11-25, via lead):**
> 1. **Syntax visibility:** **Dimmed always-visible syntax (iA Writer style)** — show all syntax marks, make prose look great with dimming, proportional `"Go"` prose, `"Go Mono"` code/tables, 3 heading sizes (H1–H3), blockquote bars/HR/code cards, and smart list `Enter`. **Do NOT build Phase 2 inline marker hiding (`ColMap`).** Tables get deeper thought later as their own pass.
> 2. **Wrap & column width:** Keep source line breaks as-is, and **soft-wrap to the width of the view** (with clean breathing margins — do **not** hard-clamp prose to a narrow fixed `72ch` or `760px` column when the view is wider).
> 3. **Fenced code block coloring:** **Enable `view/highlight.go`'s heuristic highlighter right away** inside fenced code blocks (in `"Go Mono"` with language badge; cap per-line runs on very wide lines to protect Gio's 1,000-entry `pathCache`).

---

## 0. Executive Summary (One Screen)

1. **Goal:** Make `.md` files in `kaagaz` read and edit like a calm, high-craft native prose editor (iA Writer / Bear 2 feel) while preserving **100% lossless raw Markdown**, **concurrent coding-agent co-editing**, **R84 range comments**, **R91 IME sync**, and a clean path to **Note 13 code tours**—in native Go + Gio, with **zero HTML/JS** and **no second editor**.
2. **Core architectural bet:** Prose Mode is a **read-only visual projection over `text/buffer`** inside the existing `view.Editor`, gated by an explicit `ed.Prose bool` on **file tabs only** (never on `view.List` review/multibuffer excerpts, which keep R83 monospace styling). No AST-to-Markdown serializer, no separate preview pane, no parallel editor widget.
3. **What we already have (post-R83):**
   - `view/mdstyle/` (876 non-test lines): CommonMark/GFM block + inline scanner wired into `view/markdown.go` (128 lines) and `ui/workspace.go`.
   - `view/rowtree/` (1,858 lines): sum-tree already supporting lazy per-line `SetRowHeight(line, h)` in 1/64 px `Units` and `SetWrap(line, n)`.
   - `backend/giosurface/`: proportional `"Go"` (Regular, Bold, Italic, Bold Italic) + `"Go Mono"` already loaded, `cellFit` already skips proportional fonts, and `ShapeLine` already supports mixed runs.
   - `text/buffer`, `comments/`, and `view/imegate.go`: pure UTF-8 byte-offset truth, rebase/per-actor undo, marker-based comment anchoring, and single-gate IME sync.
4. **Two decisive scoping cuts (reinforced by all 3 adversarial reviews):**
   - **Keep 1 source line → N soft-wrapped visual rows (no paragraph reflow in v1)**, respecting R83 (*"Keep lines like the file. Np. For longer lines, line wrapping to the rescue?"*). Use Note 14's **`760 px` (~95–100 proportional `"Go"` chars)** prose measure so hard-wrapped repo docs (`ARCHITECTURE.md`, `notes/design/*.md`) sit on 1 row without sawtooth orphans, while letting code fences and tables expand up to `paneW - margins`.
   - **Ship Phase 1 (iA Writer always-visible dimmed syntax) as the complete v1/v2 prose architecture; defer Phase 2 inline concealment (`ColMap`) unless explicitly demanded by Piyush.** All three independent reviewers found that inline concealment violates R84 (hidden URLs can be mutated by an agent while passing `SeenAsIs`), creates double-click/IME/URL-navigation traps, costs **1,500–2,500+ LOC** across 25+ `view/` sites, and risks thrashing Gio's hardcoded 1,000-entry `pathCache`.
5. **Revised rollout & realistic complexity budget:**
   - **Phase 1A (Engine, Incremental Parser & Variable Heights, ~900–1,150 non-test LOC):** Sound, zero-alloc synchronous incremental `mdstyle` (gap-buffer/chunked `[]Line`, delete `Line.first`, `rope.Chunks` streaming, fix 2 live O(N²) bugs in `inline.go`, content-keyed byte-bounded inline LRU); migrate the **133** `lineH`/`met`/`charW`/`mono`/`Font` sites across 17 `view/` files to per-line metrics + lazy `rowtree.SetRowHeight`; add per-line `RowH`/`TextTop`/`TextBot` to `PaintedLine` (R84 `Aim`/`whole()`), fix R91 `CaretGeom`, and pin scroll to caret while typing.
   - **Phase 1B (Prose Typography, Block Visuals & Smart Editing, ~600–850 non-test LOC):** Proportional `"Go"` body + x-height-matched `"Go Mono"` code/tables, centered `760 px` prose measure (`contentLeft()` separate from `gutterW()`), **3 heading sizes** (H1–H3; H4–H6 = body Bold/Muted, staying under Gio's 32-face HarfBuzz cache), top-level `# ` outdenting when wide, blockquote bars, HR, tinted code-fence cards, styled monospace tables, `ProseGutter` (hides line numbers without breaking `+` comment button/scrollbar), smart `Enter` list/quote continuation + disable auto-bracket in prose.
   - **Phase 2 (Optional, Gated on Piyush Decision, ~1,500–2,500+ LOC):** Inline delimiter concealment (`ColMap`, never hiding semantic URLs, with R84 reveal-before-comment refusal).
   - **Phase 3 (Later, Demand-Driven):** Unfocused formatted table preview, `port.Canvas.Image` + async local image decode, and Note 13 fenced tour blocks (`code`, `diff`, `claim`, `log`, `question`).

---

## 1. Prior Art & Hard Lessons Learned

### 1.1 Repo Reality (What Exists and What Actually Blocks Us)

| Layer | Already Built | Exact Blockers for Direct Prose Editing |
|---|---|---|
| **Parser** (`view/mdstyle/`, 876 LOC) | CommonMark/GFM block + inline scanner (74.6% spec exact / 93.8% excluding dropped HTML/ref-links/linkify; 99.58% bytes; 99.99% `notes/` lines). | 1. Whole-file reparse (`whole := t.String()`) on every `buffer.Rev`: 50 KB = 0.26/1.3 ms, 200 KB = 1.1/2.9 ms, 1 MB = 7.1/12.5 ms.<br>2. Two live O(N²) bugs in `inline.go` (`emphasis()` allocates `prev` sized to `len(ds)` on every `]`; `linkEnd()` lacks `noCloseParen` short-circuit).<br>3. `Line.first` stores absolute line indices; `Line` is 52 bytes (`[]Line` splice = 2.6 MB memmove on 50k lines); no `longLineBytes` cap in `block.go` and unbounded paragraph concat in `doc.go`. |
| **Row Tree** (`view/rowtree/`, 1,858 LOC) | Lazy RLE sum-tree supporting per-line `SetRowHeight(line, h)` in 1/64 px `Units`, `SetWrap(line, n)`, `Above`/`Below` blocks, `RowAt(y)` O(log N). | `Editor` never calls `SetRowHeight` today; `SetDefaultRowHeight` only scales `h == 0` nodes (R78 zoom must reset custom heights); `measureDown`/`measureUp` hardcode `e.rowU()`. |
| **View** (`view/*.go`) | Soft-wrap with hanging indent (`mdLine.hang`), scroll anchoring by `(anchorOff, row, dy)`, R84 `PaintedLine` / `SeenAsIs`, R91 `IMEGate`. | 1. **133 sites** across **17 files** referencing global `e.lineH`, `e.met`, `e.charW`, `e.mono`, `e.Font`.<br>2. `PaintedLine` / `paintedState.aimH` / `Aim()` / `whole()` / `SelectionFits` assume scalar `aimH`/`lineH` (breaks R84 on tall headings).<br>3. `e.textLeft()` is overloaded as both `gutterW()` and content `x = 0`.<br>4. `view/list.go:384` sets `ed.Markdown = true` on review excerpts (must isolate `ed.Prose` from `ed.Markdown`).<br>5. `Editor.CaretGeom()` uses global `e.met` (misplaces R91 IME window on headings).<br>6. `commands.go:180` auto-brackets (`[`/`]`, `(`) misfire in Markdown prose; `detectIndent` can pick `\t` from Go fences.<br>7. `Cluster.Byte` assumes 1:1 buffer byte offset across 25+ sites (only blocks Phase 2 concealment). |
| **Port & Gio** (`port/port.go`, `backend/giosurface/`) | `"Go"` (proportional, 4 styles) + `"Go Mono"` loaded; `cellFit` skips proportional; `ShapeLine` supports mixed runs. | 1. `ShapeLine` sets `out.Metrics` from `gg.glyphs[0]` instead of max `Ascent`/`Descent`.<br>2. Gio hardcodes `pathCache` = **1,000 entries** (`text/lru.go:166`) and `SetFontCacheSize(32)` (`text/gotext.go:263`).<br>3. `port.Canvas` has no `Image` draw op (Phase 3 only). |
| **Comments & Buffer** (`comments/`, `text/buffer/`) | Pure UTF-8 byte/quote anchoring (`comments/anchor.go`), rebase + per-actor undo (`text/buffer/`). | Fully decoupled from visual layout; only R84's `PaintedLine` visibility check (`whole()`, `SeenAsIs`) interacts with variable heights. |

### 1.2 External Editor Postmortems (What Breaks in the Wild)

From studying Obsidian Live Preview (CodeMirror 6), Typora, Bear 2, iA Writer, Ulysses, Notion, Logseq, ProseMirror/TipTap, Zed, Neovim (`conceallevel`/`render-markdown.nvim`), and Emacs (`org-modern`):

1. **Never use an AST-serialized WYSIWYG model (Typora, Notion, ProseMirror/TipTap):** Serializing an AST back to Markdown destroys syntactic invariance (normalizes `*`↔`-`, re-pads tables, rewrites indentation/frontmatter), causing full-file dirty diffs, broken `git blame`, invalid byte-anchored comments, and oscillating format wars with coding agents.
2. **Always-visible dimmed syntax + hanging prefixes (iA Writer) vs. Hide/Reveal (Obsidian/CM6):** Hiding syntax introduces the click-before-reveal race, double-click shift bugs, conceal-wrap mismatch, URL arrow-key traps, IME composition splits, and (uniquely fatal for `kaagaz`) **R84 comment-truth violations** when hidden link URLs change unseen. Dimmed syntax keeps 1:1 buffer truth with zero jitter.
3. **Height-Estimate Scroll Jumps (CM6 `HeightMap`):** Estimating off-screen variable heights and repairing `scrollTop` in a measure loop causes infinite jump loops in Obsidian. Kaagaz owns its shaper and keeps `rowtree` 100% lazy with structural `(anchorOff, row, dy)` anchoring.
4. **2D Table Widgets Are the #1 Complexity Sink (Obsidian 1.5):** Embedded 2D table widgets cause cursor desync, keymap wars (`Tab`/`Enter`/arrows), undo fragmentation, and scroll-snap bugs. Keep tables lossless monospace with clean visual styling in v1.

---

## 2. UX & Feel Model

### 2.1 How Direct Prose Mode Looks and Feels in `kaagaz`

When opening a `.md` / `.markdown` file in a **file tab**, `kaagaz` renders it in **Prose Mode** (`ed.Prose = true`) by default, with a one-key toggle to **Raw Source Mode** (`ed.Prose = false`, keeping R83 monospace styling) on the exact same buffer, caret, and scroll anchor:

- **Typography & Measure:**
  - Body prose uses proportional **`"Go"`** (already bundled in `gofont.Collection()`).
  - Inline code, fenced code blocks, indented code, and GFM tables use **`"Go Mono"`** scaled to match `"Go"`'s visual x-height (~0.92× of prose size, calibrated once per font pair).
  - **Prose measure:** Prose lines wrap at `min(paneW - margins, 760px)` (matching `14-visual-design.md`, ~95–100 proportional `"Go"` chars), centered horizontally when the pane is wide (`contentLeft()`) and left-aligned with calm padding when narrow (e.g., 800 px split). This prevents sawtooth orphan wrapping on hard-wrapped repo docs (`ARCHITECTURE.md`, `notes/design/*.md`).
  - **Wide blocks:** `FenceBody`, `ICode`, and GFM table rows (`THead`, `TDelim`, `TRow`) expand up to `paneW - margins` (rather than clamping inside the prose column), so ASCII diagrams and wide tables stay readable without needing per-block horizontal scroll (which `view/editor.go:944-945` does not support when `wrapW > 0`).
  - **3-level heading scale (R78-scaled):** Limit distinct heading font sizes to **3** (keeping Gio's active `(face, ppem)` count ~14, safely below Gio's hardcoded 32-face HarfBuzz cache):
    - H1: `1.60×` Bold
    - H2: `1.35×` Bold
    - H3: `1.15×` Bold
    - H4–H6: `1.00×` Bold (H5–H6 muted color)
    - Heading row height uses symmetric `SetRowHeight` (generous line height, zero `rowtree` internal changes, zero `Above` spacer blocks, zero dead click zones).
  - **Prose gutter (`ProseGutter`, NOT `NoGutter`):** Hides line numbers for a calm page while **preserving** the `+` comment button, agent change marks, and scrollbar marks. Blank canvas to the left of `contentLeft()` returns `UnderNothing` (arrow cursor, per R87).

- **Block Visuals (Native `port.Canvas`, Zero Concealment in Phase 1):**
  - **Top-level `# ` heading outdenting:** Only top-level ATX `# ` prefixes outdent left of `contentLeft()`, and **only** when `contentLeft() - gutterW() >= prefixW + pad` (falling back to inline dimmed `# ` on narrow splits). Nested list/blockquote container indents (`md.Pre` split into container indent vs leaf marker) indent **rightward** from `contentLeft()`, preserving nested list hierarchy and keeping all cluster X coordinates positive for `seenBytes`/`Aim`.
  - **All inline syntax always visible, dimmed:** `**`, `*`, `` ` ``, `~~`, `[`, `](url)` stay 1:1 in the buffer stream, styled in quiet muted/tertiary tokens (calm URL dimming so prose reads cleanly while every byte remains visible for R84).
  - **Blockquotes:** Crisp vertical accent bar(s) per nesting level in the left indent, subtle muted text tint.
  - **Thematic breaks (`---`):** Drawn as a clean horizontal hairline rule across the prose measure, with dimmed `---` text visible on the line.
  - **Task lists (`- [ ] ` / `- [x] `):** In Phase 1, `[ ] ` / `[x] ` stays 1:1 visible (no 3-byte→1-atom mini-concealment!). Optionally paint a small clickable toggle icon in the left margin/slot (firing on `PointerRelease` with `Clicks == 1`, no drag, no mods, after `Aim`, `!ReadOnly`, hand cursor per R87) applying a 1-byte `' '`↔`'x'` transaction.
  - **Fenced code blocks:** Drawn on a subtle tinted surface card with `"Go Mono"` layout and a quiet language badge on the opening fence. *(Honest v1 limit: syntax coloring inside fences either stays clean monochrome or uses `view/highlight.go` only as a clearly labelled placeholder heuristic, capped on wide lines; real language-aware tree-sitter injection via `syntax/` is deferred so we don't introduce misleading `#`-comment coloring in JS/CSS/Rust.)*
  - **Tables (v1):** `"Go Mono"` with subtle header bottom rule, dimmed `|` pipes (capped past 128 pipes/line to protect Gio's `pathCache`), and muted delimiter row. 100% lossless.

- **Smart Prose Editing (Minimal-Byte, Predictable):**
  - **Disable code auto-brackets in prose:** Bypass `openerBefore`/`closerAfter` (`view/commands.go:180-186`) in Markdown outside `FenceBody`/`ICode` so `Enter` inside `- [| ]` or after `(` never splits checkboxes or inserts 4-space `ICode` indents.
  - **Force space indentation in prose:** Never let `detectIndent` (`view/commands.go:257`) pick `\t` from a Go code fence and insert raw tabs into prose lists.
  - **Smart `Enter` + `Backspace`:** `Enter` continues list/quote prefixes (`- [x] ` continues as `- [ ] `); `Enter` on an empty list item clears the prefix / outdents one level; `Shift+Enter` inserts a plain newline; `Backspace` removes an empty auto-inserted prefix in one press; leaving an untouched auto-inserted prefix strips it cleanly (extending R87 `autoLine`).
  - **Symmetric `Home` / `Cmd+Left`:** Keep `motionLineStartTo` symmetric for both `cursor.lineStart` and `select.lineStart` (wrapped row start → `md.Pre` content start → byte 0).
  - **`Cmd-C` / `Cmd-V`:** Always raw Markdown (`text/plain`). Drop Smart URL Paste from v1 (avoids URL-over-URL and code-fence corruption).

### 2.2 Coexistence with Code Files, Agent Edits, Comments, and Tours

| kaagaz Feature | How Prose Mode Coexists |
|---|---|
| **Review / multibuffer (`view.List`)** | `ed.Prose` is **always `false`** in `view/list.go`. Review excerpts keep R83 monospace-in-place so added/context lines align cleanly with monospace removed rows and `List` height math. |
| **Splits (`cmd-\`, R88)** | Prose Mode is per-tab (`ed.Prose`). One side can show Prose Mode and the other Raw Source Mode (or Go code) on the same `view.Document` without thrashing `mdstyle.Doc`. |
| **Concurrent agent edits** | `text/buffer` rebases on UTF-8 bytes as today. While the user is actively typing (`focused` + caret visible), scroll stability pins to the **caret's row** (in addition to viewport-top anchoring when scrolling) so even an agent opening an unclosed fence above the viewport never jumps the user's active line vertically. Per-actor undo ensures `Cmd-Z` never undoes an agent's prose edit. |
| **Range comments (R84, R90)** | `comments/` anchors to UTF-8 buffer byte ranges + quotes. `PaintedLine` stores per-line `RowH`, `TextTop`, `TextBot` (replacing scalar `aimH`), so `Aim()`, `whole()`, `visibleY()`, and `SelectionFits()` are exact on tall headings. With Phase 1 dimmed syntax, **100% of bytes are painted on screen**, preserving R84's core promise with zero exceptions. |
| **IME composition (R91)** | `view/imegate.go` operates on buffer runes unchanged. `Editor.CaretGeom()` returns the **caret line's own baseline/ascent/descent** so macOS Kotoeri/Pinyin candidate windows sit accurately under H1–H3 headings. |
| **Future Code Tours (Note 13)** | Note 13 `.tour.md` files reuse the exact same `view.Editor` + `rowtree` prose renderer; Phase 3 only adds `rowtree` block renderers for the 5 tour fence kinds. |

---

## 3. Architecture (Native Go + Gio, No Second Editor)

### 3.1 Single-Pipeline Data Flow

```
text/buffer.Snapshot (UTF-8 bytes, rev, markers)
       │
       ▼
view/mdstyle.Doc (synchronous incremental block parse via rope.Chunks + content-keyed inline LRU)
       │ per visible line i: Line{Kind, Level, ContIndent, MarkerLen} + Spans(i)
       ▼
view/layout.go (ShapeCache — single-font segments, preserved 95% cache reuse)
  └─ LineLayout: clusters (1:1 buffer bytes in Phase 1), per-line Metrics{Ascent, Descent}
       │
       ▼
view/rowtree.Tree (existing lazy RLE sum-tree in 1/64 px Units — ZERO internal changes)
  ├─ off-screen lines stay coalesced (rows=1, h=0)
  └─ visible/measured lines: SetRowHeight(line, lineRowH) + SetWrap(line, wrappedRows)
       │
       ▼
view/editor.go Painter (gutterW vs contentLeft, per-line PaintedLine{RowH, TextTop, TextBot})
       │
       ▼
port.Canvas (Fill, FillPath, Glyphs) → backend/giosurface
```

### 3.2 Key Architectural Decisions (Revised After Reviews)

1. **Per-Line Metrics Across All 133 `view/` Sites:**
   - Add `e.lineMetrics(i) lineMetric` (`{rowH, ascent, descent, baseOff, textTop, textBot}`) backed by a tiny 5-slot table (body, H1, H2, H3, code) derived from `e.Font.Size` (auto-scaled on R78 `cmd-=`/`cmd--`).
   - Systematically migrate all **133 sites** across 17 `view/*.go` files (`editor.go`, `wrap.go`, `lines.go`, `painted.go`, `ime.go`, `scrollbar.go`, `commentbutton.go`, `decor.go`, `marks.go`, `pointer.go`, `sticky.go`, `tabs.go`, `under.go`, `viewundo.go`, `window.go`, `command.go`, `markdown.go`).
   - Update `PaintedLine` with `RowH`, `TextTop`, `TextBot`, replacing scalar `paintedState.aimH`.
   - Keep `rowtree` internals **100% untouched** (no `padTop`/`padBot` in `rowtree.item`, no `Above` heading spacer blocks). Use symmetric `SetRowHeight` on H1–H3 lines.
2. **Separate `gutterW()` from `contentLeft()`:**
   - `gutterW()` remains the clip edge, `SelectedRow` / `CutFade` left bound, and gutter hit-test boundary.
   - `contentLeft()` (`= max(gutterW(), centeredOriginX)`) is used by `viewX`, `hit`, `aimAt`, and `wrapW`.
   - Separate `ed.Prose` from `ed.Markdown`, and add `ProseGutter` (hides line numbers while keeping `+` button and scrollbar) instead of reusing `ed.NoGutter`.
3. **Keep Single-Font Segment Shaping in `ShapeCache.Get`:**
   - `giosurface.ShapeLine` already iterates per `FontRun` internally (no cross-run kerning across font switches in Gio). Keeping single-font segment keys `shapeKey{text, font}` (split at face/font boundaries via `cutFaces`) preserves ~95% segment cache reuse on edits.
   - Store per-line `Metrics{Ascent, Descent}` on `LineLayout` computed as `max(Ascent)` / `max(Descent)` across its chunks (and fix `backend/giosurface/render.go:426` to do the same in `ShapeLine`).
   - Raise or soften `longLineBytes` for `ed.Prose` (at minimum keep proportional prose font on `longLayout` lines so typing byte 4,097 never flashes a paragraph to monospace).
4. **Explicit v1 Non-Goals:**
   - No inline syntax concealment (`ColMap` deferred to optional Phase 2).
   - No multi-line paragraph reflow.
   - No 2D interactive table grid widget.
   - No `port.Canvas.Image` / remote URL fetching / HTML rendering / math / Mermaid.
   - No per-block horizontal scroll inside wrapped editors.
   - No AST-to-Markdown serializer.

---

## 4. Performance & Scaling (Hardened After Angle 3 Review)

### 4.1 Hard Budgets

| Metric | Target Budget | How Achieved |
|---|---|---|
| Keystroke + `Frame()` (50k-line / 1 MB `.md`) | **≤ 2 ms p99**, **≤ 50 KB allocs/op** | Synchronous incremental `mdstyle` (<0.05 ms normal), gap-buffer/chunked `[]Line`, `rope.Chunks` streaming, single-font `ShapeCache` |
| Cold open to first frame (50k lines) | **≤ 50 ms**, `rowtree.items.Len() ≤ 200` | Zero-alloc `Chunks` block scan (~3–6 ms for 1 MB) + **100% lazy `rowtree`** (no eager off-screen estimates) |
| Split-divider resize sweep (60 widths, 1 MB) | **≤ 2 ms/frame** | Lazy `rowtree` rewraps only visible lines |
| R78 zoom (`cmd-=`/`cmd--`, 1 MB) | **≤ 3 ms/step**, zero stale heights | Reset custom heights/wraps in O(visited nodes) inside `reshape()` |
| Streaming agent edits (30 tx/sec at line 0) | **≤ 2 ms p99**, **0 px** caret drift | Caret-row scroll pin + monotonic `mdstyle.Doc` (no rev ping-pong) |
| Split view (Prose + Raw, 1 MB, real Gio) | **≤ 6 ms p99** frame+submit, stable RSS | 3 heading sizes (≤14 active faces < 32 limit), capped pipe/highlight runs (<600 runs/frame < 1,000 `pathCache`) |
| Memory (50k lines) | **≤ 4 MB** for `mdstyle.Doc` | Gap-buffer/chunked `[]Line` (~2.6 MB) + 512 KB byte-bounded inline LRU |

### 4.2 Sound, Zero-Alloc Synchronous Incremental `mdstyle`

Addressing every failure found in Angle 3 (BIG-1 through BIG-4):

1. **Delete `Line.first` completely:** Never store absolute line indices in `mdstyle.Line`. Compute paragraph bounds `[a, b]` on demand for visible lines by walking `joined(k)` outward, capped at `maxInlineUnitBytes = 16 KB` / `maxInlineUnitLines = 64` (larger paragraphs fall back to line-local inline parsing for lines ≤ 4 KB).
2. **Avoid O(N) 2.6 MB slice splice:** Store `mdstyle.Line` in a **gap buffer** (or chunked `sumtree` of 64-line chunks) so consecutive newlines at line 0/1 cost O(1) instead of `copy`-ing 50k × 52-byte structs.
3. **Sound restart & convergence rules (fixing `setext` and `THead`):**
   - Restart at the first line of the enclosing `Para` / setext-`Heading` / `THead` block ending at `max(0, L0 - 1)`.
   - **Never stop** while `newEnd.para > 0` (must reach the end of any open paragraph so trailing `===`/`---` or `|---|` re-triggers), and never stop before `line > L1' + 1` (1-line lookahead for `Underline`/`TDelim`).
4. **Zero-alloc `rope.Chunks` streaming (NOT `snap.Line(i)`):** Stream bytes from a single `r.LineStart(startLine)` via `r.Chunks(startOff, r.Len())`, slicing directly inside 512-byte rope chunks with zero allocations (scratch `[]byte` only for boundary-straddling lines). Replace `Cells(rest)` allocation on every `Para` line with allocation-free `countCells`, and cap `block.go` per-line scanning at `longLineBytes` (clamping `Pre` to `uint16`).
5. **Stay 100% synchronous on the UI goroutine (drop background parsing in Phase 1):** With zero-alloc `Chunks` + `countCells`, normal edits take **<0.05 ms** and even a pathological unclosed fence at line 1 of a 1 MB file scans in **~3–6 ms** synchronously—eliminating all `Document.md` data races, `mdMemo` staleness, and post-convergence viewport jumps. Keep `Document.md` monotonic (tiny 2-rev ring or head-only update so split tabs / excerpts never trigger backward full-file reparse ping-pong).
6. **Fix the two live O(N²) bugs in `view/mdstyle/inline.go`:**
   - `emphasis()` (`inline.go:310`): size `prev` to `len(ds) - bottom` instead of `len(ds)` (kills 400 MB/keystroke blowup).
   - `linkEnd()` (`inline.go:263`): track `noCloseParen` so unmatched `]((` never rescans to `len(s)` (kills 75M-byte quadratic scan).
   - Key the inline cache by **paragraph content** (hash + exact string equality, **never `rev`**), bounded by **512 KB** total bytes.
7. **Keep `rowtree` 100% lazy & protect Gio caches:**
   - Never eagerly populate off-screen `estRowH`. Fix `measureDown`/`measureUp` (`view/wrap.go:1238`) to subtract `hs.RowHeight(line)` instead of `e.rowU()` (prevents R84 `ForgetPainted` loop). Dampen `scrollGrip.reaim` (`view/scrollbar.go:344`).
   - 3 heading sizes (H1–H3) stay well below Gio's `SetFontCacheSize(32)`. Cap per-line styled runs on wide tables (>128 pipes) so one row never blows Gio's 1,000-entry `pathCache`.

---

## 5. Phased Rollout, Complexity Budget & Mandatory Gates

| Phase | Scope | Revised Non-Test LOC | Mandatory Verification Gates | Kill-Switch |
|---|---|---|---|---|
| **Phase 1A: Engine, Incremental `mdstyle`, Variable Heights** | Incremental `mdstyle` (gap-buffer/chunked `Line`, delete `Line.first`, `rope.Chunks`, fix 2 O(N²) bugs, content-keyed 512 KB inline LRU); 133 `lineH`/`met`/`charW` sites migrated; `PaintedLine{RowH, TextTop, TextBot}` + R84 `Aim`/`whole()`; R91 `CaretGeom`; `measureDown`/`measureUp` fix; caret-pin scroll on agent edits; `ed.Prose` isolated from `ed.Markdown` (`view.List` untouched). | ~900–1,150 LOC | `FuzzMdIncrementalEqualsFull` (≤20 lines rescanned on 50k doc); `TestMdAdversarialLinearity` (<5 ms, <4 MB on O(N²) + 10k-line para + 500-col table); `BenchmarkMdProseKeystroke1MB` (≤2 ms p99, ≤50 KB/op, cold open ≤50 ms, `rowtree.items.Len() ≤ 200`); R84/R91/zoom/resize/agent-stream tests. | `ed.Prose = false` bypasses all prose metrics. |
| **Phase 1B: Prose Typography, Block Visuals & Smart Editing** | Proportional `"Go"` + x-height `"Go Mono"`, centered `760 px` measure (`contentLeft()`), wide fences/tables, 3 heading sizes (H1–H3, R78-scaled), top-level `# ` outdenting when wide, `ProseGutter`, blockquote bars, HR, code-fence cards, styled monospace tables, disable auto-brackets/tabs in prose, smart `Enter`/`Backspace`. | ~600–850 LOC | Visual PNG review of `ARCHITECTURE.md` & `RULINGS.md` in real file pane + 800 px split; `TestMdSplitMemoryAndPathCache` (Prose + Raw 1 MB, ≤6 ms p99, stable RSS). | Per-tab `Prose ↔ Raw Source` toggle (one key). |
| **Phase 2 (Optional / Escalated): Inline Concealment** | Per-line `ColMap` across 25+ `view/` sites, paired styling delimiters only (`**`, `*`, `` ` ``, `~~`, **never** URLs), drag/double-click/IME freeze, R84 refuse-and-reveal on concealed bytes. | ~1,500–2,500+ LOC | `hit(caretRect(off)) == off`; double-click stability; `BenchmarkPhase2CaretWalk2KB` (≥80% segment cache hit rate, ≤2 ms p99); R84/R91 concealment tests. | 3-state visibility toggle (`Conceal` / `Dimmed` / `Raw`), defaulting to `Dimmed`. |
| **Phase 3 (Later): Tables, Images, Tours** | Unfocused formatted table preview; `port.Canvas.Image` + async local image decode; Note 13 tour fence blocks (`code`, `diff`, `claim`, `log`, `question`). | Separate sizing per feature | Scoped after Phase 1 daily-driver use. | Per-feature flags. |

---

## 6. Independent 3-Angle Adversarial Review Synthesis

Three independent reviewers audited Draft v1 against the live codebase (none saw the others' reviews). Below is every BIG finding, how Draft v2 resolved it, and the open trade-offs for Piyush.

### 6.1 Angle 1 — UX & Feel (Gemini, high)

| Finding | Summary | Action in Draft v2 |
|---|---|---|
| **BIG-1 (P0, R84)** | Phase 2 URL concealment lets an agent mutate `[approve](url)` while the rendered line stays pixel-identical, passing `SeenAsIs` so the user comments on unseen bytes; interior concealed spans & half-link drag selections corrupt `cmd-K`/`Cmd-C`. | **Revised:** Recommend dropping Phase 2 concealment for v1/v2; if ever built, never conceal URLs and require `SeenAsIs` to refuse-and-reveal on any concealed byte in `[from, to)`. |
| **BIG-2 (P0)** | `72ch` measure without paragraph reflow creates sawtooth orphans on 80–100 col repo docs (`ARCHITECTURE.md`, `notes/design/*.md`), crushes ASCII diagrams/tables, and `view/editor.go:944` locks `scrollX = 0` when wrapped (no per-block horizontal scroll). | **Revised:** Adopted Note 14's `760 px` (~95–100 proportional chars) prose measure; let fences & tables expand to `paneW - margins`; removed per-block horizontal scroll claim from v1. |
| **BIG-3 (P0)** | Outdenting `0..md.Pre` flattens nested lists/quotes (`      - `), collides with `+` button on 800 px splits, breaks `seenBytes` on negative X, and leaves blank left margin showing I-beam (violating R87). | **Revised:** Split `md.Pre` into container indent (rightward) vs leaf marker; only outdent top-level `# ` when wide enough; return `UnderNothing` in blank left margin; keep all cluster X positive. |
| **BIG-4 (P0)** | Phase 2 double-click misses words (click 1 release reveals `**`, shifting word right before click 2); arrow-walk explodes URLs; concurrent agent edits during R91 IME desync frozen `revealMask`. | **Revised:** Eliminated by deferring Phase 2; documented exact `aimRows`/position-mapped fixes if Phase 2 is ever chosen. |
| **BIG-5 (P1)** | Heading `padTop` folded into `rowH` causes R60a `cmd-K` refusal loops and giant lopsided carets; `Above` blocks create dead click zones; scalar `e.aimH` misfires clicks during agent streams; `view/list.go:384` leaks Prose Mode into review excerpts. | **Revised:** Added `RowH`/`TextTop`/`TextBot` to `PaintedLine`, symmetric `SetRowHeight` on headings, and isolated `ed.Prose` from `view.List`. |
| **BIG-6 (P1)** | Inline `[ ]` checkbox in Phase 1 is mini-concealment; Smart URL Paste corrupts URLs/code; existing `commands.go:180` auto-brackets break `- [| ]` and prose `(`; `detectIndent` picks `\t` from Go fences; asymmetric `Shift+Home` breaks `motion.go`. | **Revised:** Keep `[ ]` visible in Phase 1 (optional margin click icon on `PointerRelease`), drop Smart URL Paste, disable auto-brackets & tabs in prose, keep `motionLineStartTo` symmetric. |
| **BIG-7 (P1)** | Agent opening an unclosed fence above viewport collapses headings and jumps the user's active typing line (since `anchorOff` pins viewport top); 4 KB `longLineBytes` cliff flashes long paragraphs to monospace. | **Revised:** Pin scroll stability to caret row while actively typing; keep proportional prose font on `longLayout` lines in Prose Mode. |

### 6.2 Angle 2 — Neat, Maintainable Architecture (Gemini, medium)

| Finding | Summary | Action in Draft v2 |
|---|---|---|
| **BIG-1** | `view/list.go:384` sets `ed.Markdown = true` on all review excerpts; `ed.NoGutter` disables `+` comment button and scrollbar. | **Revised:** Separate `ed.Prose` (file tabs only) from `ed.Markdown`; add explicit `ProseGutter`. |
| **BIG-2** | `PaintedLine` + `paintedState.aimH` + `Aim()` + `visibleY()` + `SelectionFits()` hardcode scalar `aimH`/`lineH`. | **Revised:** Per-line `RowH`/`TextTop`/`TextBot` on `PaintedLine`. |
| **BIG-3** | Modifying `rowtree` internals for `padTop`/`padBot` breaks `sameRun`/`rowTop`/`at`/tests; `Above` spacer blocks risk `relabelAll` churn. | **Revised:** Keep `rowtree` internals untouched; use symmetric `SetRowHeight` on headings in v1. |
| **BIG-4** | `e.textLeft()` is overloaded as both `gutterW()` and content `x = 0`. | **Revised:** Split `gutterW()` (clip/gutter) from `contentLeft()` (prose origin). |
| **BIG-5** | `ShapeLine` already iterates per run in `backend/giosurface/render.go:394`; multi-run `ShapeCache` adds complexity without cross-run kerning. | **Revised:** Keep single-font `ShapeCache.Get`; store max `Ascent`/`Descent` on `LineLayout`. |
| **BIG-6** | `view/highlight.go` is a single hardcoded heuristic (`#` comments everywhere); `Document.md` is shared across split tabs and not thread-safe. | **Revised:** Stay honest about `highlight.go` (defer real fence highlighting or keep monochrome); keep `mdstyle.Doc` synchronous and monotonic. |
| **LOC Audit** | 133 `lineH`/`met`/`charW`/`mono`/`Font` sites across 17 `view/` files (not 66); Phase 2 `ColMap` is 1,500–2,500+ LOC across 25+ sites (not 650–900). | **Revised:** Updated Phase 1 to ~1,500–2,000 LOC and Phase 2 to ~1,500–2,500+ LOC. |

### 6.3 Angle 3 — Performance & Scaling (Gemini, high)

| Finding | Summary | Action in Draft v2 |
|---|---|---|
| **BIG-1** | Incremental `mdstyle` early-stops on `setext`/`THead` retroactive overwrites; `Line.first` absolute index panics or forces O(N) renumber; flat 52-byte `[]Line` does 2.6 MB memmove per newline. | **Revised:** Deleted `Line.first`, fixed stop rule (`para == 0` & `line > L1'+1`), switched to gap-buffer/chunked `[]Line`. |
| **BIG-2** | `snap.Line(i)` does 150k sumtree descents + 100k persistent rope splits on 50k lines (20–50× slower than `t.String()`). | **Revised:** Stream via `rope.Chunks(startOff, r.Len())` with zero allocs; replace `Cells()` with zero-alloc `countCells`. |
| **BIG-3** | Background `mdstyle` races on shared `Document.md`, leaves `e.mdMemo` stale, and `rev`-keyed inline cache has 0% hit rate. | **Revised:** Synchronous UI-thread incremental scan (<0.05 ms normal / ~3–6 ms 1 MB worst case); content-keyed 512 KB inline LRU; monotonic rev handling. |
| **BIG-4** | Two live O(N²) bugs in `view/mdstyle/inline.go` (`emphasis()` 400 MB/keystroke, `linkEnd()` 75M byte scans) + 10k-line paragraph concat (11 MB/keystroke) + missing `longLineBytes` cap in `block.go`. | **Revised:** All four fixes are mandatory in Phase 1A + gated by `TestMdAdversarialLinearity`. |
| **BIG-5** | Eager off-screen `estRowH` shatters `rowtree` RLE into 40k nodes (50 ms open, freezes resize); R78 zoom leaves custom heights stale; `measureDown`/`measureUp` hardcode `e.rowU()` (triggers R84 `ForgetPainted` loop); `scrollGrip.reaim` oscillates. | **Revised:** 100% lazy `rowtree`, O(visited) zoom reset, `hs.RowHeight(line)` in `measureDown`/`measureUp`, dampened `reaim`. |
| **BIG-6** | Multi-run `ShapeLine` destroys 95% segment cache reuse; Phase 2 caret walk shifts `splitSegments`; Prose + Split + 6 heading sizes risks blowing Gio's hardcoded 32-face HarfBuzz cache and 1,000-entry `pathCache`. | **Revised:** Keep single-font segment shaping, cap to **3 heading sizes** (H1–H3), cap pipe/highlight runs on wide lines, and add `TestMdSplitMemoryAndPathCache` gate. |

### 6.4 Open Trade-Offs & Top 3 Concrete Decisions for Piyush

Before any build starts, only **3 decisions** need Piyush's call:

1. **Always-visible dimmed syntax (iA Writer style, Phase 1) vs. inline marker hiding (Obsidian style, Phase 2)?**
   - *Recommendation:* **Ship Phase 1 (dimmed syntax) as the complete v1/v2 prose architecture** and do not build Phase 2 `ColMap` concealment unless daily-driver use demands it. Dimmed syntax + proportional `"Go"` + H1–H3 + code cards delivers ~90% of the calm prose feel while keeping 1:1 R84 comment truth (no hidden URL mutations), zero R91 IME collisions, zero cursor jumps, and saving ~1,500–2,500+ LOC.
2. **Prose column width for hard-wrapped repo docs (`760 px` / ~95–100ch vs. narrow `72ch` vs. paragraph reflow)?**
   - *Recommendation:* Keep source line breaks (R83, no reflow) and default to **Note 14's `760 px` (~95–100 proportional `"Go"` chars)** so kaagaz's own hard-wrapped design docs and READMEs sit cleanly on 1 row without sawtooth orphans, while code fences and tables expand to full pane width.
3. **Fenced code block coloring in Phase 1: monochrome monospace card vs. heuristic `view/highlight.go` vs. wiring `syntax/` (tree-sitter)?**
   - *Recommendation:* **Clean monochrome `"Go Mono"` card with language badge in Phase 1** (honest, zero misleading `#`-comment coloring in JS/CSS/Rust, zero `pathCache` run explosion), and wire real language-aware `syntax/` highlighting for Go/TS/Py/Rust fences as a focused follow-up once Phase 1 lands.
