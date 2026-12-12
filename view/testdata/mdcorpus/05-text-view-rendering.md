# 05 — Text view rendering: display pipeline, surface port, Gio prototype

Status: design study + compiled prototype, 2026-11-18. Builds on 01 (rope, markers, revisions), 02 (review), 03 (comments), 06 (composite document).
Prototype: `/tmp/textview-proto` (scratchpad: copy it somewhere durable if you want to keep it). It builds, vets and passes its tests. It was **never launched** (the sandbox has no GUI), so feel, IME behaviour and trackpad scrolling are unverified.

Licences (checked from each clone's LICENSE file, 2026-11-18). **Zed `crates/editor` is GPL-3.0** (`crates/editor/LICENSE-GPL`): ideas only, never transcribed. Zed `crates/gpui` is Apache-2.0. Helix and Unison are MPL-2.0 (file-level copyleft): learn from them, don't copy files. Everything else is MIT or Unlicense. Full table in §1.

## Summary (10 lines)

1. **Pipeline input is a `DisplaySource`, not a buffer.** A source is an ordered list of items: text windows (a buffer plus a window marker pair, mode Live/Pinned/Diff), owned blocks, headers and gaps. A single file is a one-item source. Coordinates are two-level, `(ItemID, buffer byte offset)`, and never flattened. This matches 06.
2. **Per text window, one row tree replaces Zed's five layered maps.** Tabs and inlays are line-local, so they live in a cached per-line `LineMap`. Only line-crossing state (folded runs, wrap row counts, block heights) goes in a sparse **sum-tree keyed by buffer line** with pixel heights. That gives y↔line in O(log n) for millions of lines, and runs of default lines collapse into one node, like CodeMirror's `HeightMapGap`.
3. **Scroll position is never pixels.** It is `Anchor{Item, marker(byte, right bias), row, dy}`. When an agent edits above you, the anchor moves with the text and nothing jumps. Unmeasured heights (lazy wrap, unresolved items) only shift content that is off screen.
4. **Layout is per visual line, cached in two frame generations, keyed by text, font runs and device ppem.** Colour is not in the key: recolouring never reshapes. Off-screen geometry uses estimates (exact for monospace ASCII). A time-budgeted background pass refines wrap counts near the anchor.
5. **Paint is in fixed z-layers decided by decoration kind, not provider order.** Backgrounds, range fills, text, text decorations, carets, then blocks/widgets. The gutter is drawn per item. Decorations come from 01's marker layers, and each line is resolved into style runs by a sweep.
6. **The surface port is small and toolkit-free.** `Shaper` (line → clusters plus opaque glyphs), `Canvas` (fill, path, glyph range, clip, affine), input events, a **pull-style `TextInputClient`** (NSTextInputClient-shaped; Gio's push model is adapted in the backend), and `Host` (invalidate, invalidate-at, clipboard, cursor, focus). Units are logical px; the backend owns device scale.
7. **Agent-aware by construction:**
   - **Change marks.** A marker layer records "changed since you saw it", per actor and revision. Marks clear on dwell, appear as gutter bars and scrollbar ticks, and an "↑ 3 changes above" pill counts the ones off screen.
   - **Blocks for review and comments.** Review hunks, deleted base lines and comment threads are blocks with measured pixel height. The caret can enter them.
8. **Latency target:** keypress to submitted frame ≤ 2 ms p99 of CPU on a 100k-line file, and keypress to photons ≤ 1 vsync plus the compositor. Measure in-app (event timestamp → submit) now. Measure photons later with presentedTime (own backend) or a 240 fps camera.
9. **The prototype is the first build step.** It is 2.5k lines of Go: a line-array doc, an editor view behind the port, and one Gio file. Measured headless on an M4 Pro, view CPU plus Gio op recording per frame:
   - steady scroll: **0.45 ms**
   - a typed character: **0.40 ms**
   - a jump to a cold region: **1.9 ms** (38 lines shaped from scratch)
   - a cold ~100-char line: **29 µs**
10. **Next:** move the view onto the real rope; add the row tree with blocks, then selections and decorations, the gutter, wrap, the composite source, agent marks, prose items, the canvas transform, and finally an own macOS backend behind the same port.

---

## 1. Sources read

Reading was split across five sub-agents (Zed, CodeMirror, VS Code, Helix+Gio+gvcode, MyGo+go-edit+go-glyph+Unison). I spot-checked these claims myself against the source:
- Zed `ScrollAnchor` (`scroll.rs:35`), the wrap budgets (`wrap_map.rs:36,336,453`) and `SUBPIXEL_VARIANTS_X=4` (`gpui/src/text_system.rs:50`).
- CodeMirror `Margin=1000` and `MaxDOMHeight=7e6` (`viewstate.ts:53,59`), and the scroll anchor (`viewstate.ts:231-238`).
- VS Code `LinesLayout` (`linesLayout.ts:83,486`).
- Helix anchor helpers (`position.rs:190,360`).
- MyGo `measureWraps` (`ui/editor/view.go:1325`).
- Gio `SelectionCmd` (`io/key/key.go:46`), the glyph order in `widget/index.go:133-200`, and the `Shape` origin (`text/gotext.go:554,579`).

Paths are relative to `refs/`.

| Ref (clone) | Licence (file) | Read | Use |
|---|---|---|---|
| `zed-industries_zed` crates/editor | **GPL-3.0** (`crates/editor/LICENSE-GPL`) | display_map/*, element.rs, scroll.rs, input.rs, blink_manager.rs | ideas only |
| `zed-industries_zed` crates/gpui, gpui_apple | Apache-2.0 (`crates/gpui/LICENSE-APACHE`) | text_system/line_layout.rs, scene.rs, gpui_apple/text_system.rs | ideas; porting allowed with attribution |
| `codemirror_view` | MIT | heightmap.ts, viewstate.ts, decoration.ts, layer.ts, cursor.ts, gutter.ts, input.ts, domobserver.ts | ideas, algorithms portable |
| `microsoft_vscode` | MIT (`LICENSE.txt`) | viewModel/*, viewLayout/linesLayout.ts, viewLineRenderer.ts, viewLines, mouseTarget.ts, viewCursors, editContext, minimap | ideas, algorithms portable |
| `helix-editor_helix` | MPL-2.0 | doc_formatter.rs, text_annotations.rs, position.rs, ui/document.rs, view.rs | ideas only |
| `gioui_gio` (v0.10.3+, commit 2c50760) | Unlicense OR MIT | text/shaper.go, gotext.go, widget/editor.go, text.go, index.go, io/key, io/pointer, app | first backend, reference |
| `oligo_gvcode` | MIT | internal/layout, painter, gutter, textstyle/decoration | ideas |
| `egoist_mygo` ui/editor + internal | MIT | display.go, view.go, paint.go, editor.go, input.go, internal/darwin/surface.go, internal/inputlatency | strongest Go reference |
| `go-gui-org_go-edit` | MIT | edit/* | weak, cautionary |
| `go-gui-org_go-glyph` | MIT | layout_query.go, composition.go, atlas.go, fallback_fit_puregoft.go | query API shape, composition model |
| `go-gui-org_go-gui` | MIT | (located only) | — |
| `richardwilkes_unison` | MPL-2.0 | text.go, field.go, internal/cocoa/view_darwin.go, window.go | ideas only |

---

## 2. How the references structure the view

### 2.1 Coordinate spaces and the buffer→display pipeline

| Ref | Stages | Data structure | Notes |
|---|---|---|---|
| Zed | buffer → Inlay → Fold → Tab → Wrap → Block → Display (`display_map.rs:3-15,557-565`) | a SumTree of transforms per layer (isomorphic or replacement), input/output TextSummary (`display_map.rs:17-47`). TabMap is stateless (`tab_map.rs:21`) | each `sync` turns lower-layer edits into own-layer edits (Patch compose/invert). Point types per layer, `clip_point(Bias)` per layer. Very general, very heavy. |
| VS Code | model line → projection (wrap, injected text, hidden) → view line (`viewModelLines.ts:61`, `modelLineProjection.ts:70,263,353`) | per-model-line projection objects + `ConstantTimePrefixSumComputer` of view-line counts | inlays are "injected text" merged into the line string (`viewModelLines.ts:324`). Without wrap a fast identity path (`viewModelLines.ts:1138`). |
| CodeMirror | doc → decorations (mark / widget / replace / line, block flag) → heightmap | RangeSet of decorations, numeric side ordering for inclusivity (`decoration.ts:171-184`) | replace decorations do folding *and* inlays. Only static decoration sets may affect height (`buildtile.ts:515`). |
| Helix | chars → `DocumentFormatter` iterator (graphemes, virtual text, wrap) (`doc_formatter.rs:208,432`) | none persistent: layout recomputed from the block before the anchor | inline annotations, overlays, line annotations (virtual lines) as sorted layers with a cursor (`text_annotations.rs:15,68,115`) |
| MyGo | lines → display (wrap rows, inlays, folds, blocks) (`ui/editor/display.go:8-90`) | **sparse**: Fenwick tree of wrap rows, sorted blocks with prefix sums, hidden spans (`display.go:78,326,336`) | per-line `display()` builds the display string plus a seg map (`view.go:790,895,946`) |
| Gio widget.Editor | whole text → `glyphIndex` (`widget/text.go:487`, `index.go:134`) | flat arrays for the whole doc | O(doc) per edit. Not reusable. |
| gvcode | paragraphs → TextLayout, clean-prefix reuse (`internal/layout/text_layout.go:113-186`) | whole-doc positions | an edit at the top costs O(doc) |

**Takeaway:**
- Zed's layer stack is right for a flat display-text space, which we do not have (06 §5).
- MyGo and VS Code show that line-local transforms (tabs, inlays) need no tree. Only cross-line state needs one: row counts, hidden runs, blocks.

### 2.2 Heights: variable lines, blocks, millions of lines

| Ref | Structure | Estimate vs measure | Huge docs |
|---|---|---|---|
| CodeMirror | balanced tree of Text / Block / **Gap** leaves (`heightmap.ts:146,257,301,345,473`). A Gap is an unmeasured run with only total length and height. | `HeightOracle` estimates from line length and char width (`heightmap.ts:12-60`). The DOM measures visible lines (`updateHeight :80`). A height is kept if the line length changes by fewer than 10 chars. | cost scales with *materialised* lines. A scaler for heights above 7e6 px (`viewstate.ts:59,695`), needed only because of DOM limits. |
| VS Code | uniform line height + sorted custom-height lines (`lineHeights.ts:73`) + sorted "whitespaces" (view zones) with lazy prefix sums (`linesLayout.ts:90-91,388`) | zone heights are given by the caller | `y→line` is a binary search over the forward function, O(log N · log W) (`linesLayout.ts:570`) |
| Zed | the BlockMap counts heights in **rows** (`block_map.rs:282-291`). Pixel-measured blocks are rounded up to whole rows (`element.rs:3505-3516`). | blocks are measured at layout. The wrap map interpolates until the background rewrap lands (`wrap_map.rs:513`). | the SumTree handles size |
| MyGo | Fenwick of wrap rows, prefix sums of blocks | wrap rows are measured lazily under a 4 ms budget near the anchor (`view.go:1325`, called at `paint.go:101`) | arithmetic per query |

### 2.3 Viewport virtualisation and overscan

- **CodeMirror:**
  - 1000 px margin split by scroll direction (`viewstate.ts:53,391`).
  - The viewport is kept until it fails to cover the screen (`viewportIsAppropriate :425`).
  - Extra one-line viewports around off-screen selections (`:195`).
  - Long lines get horizontal "line gaps" beyond ±2000 chars (`:455`).
  - Most of this exists because DOM building is expensive.
- **Zed:** no overscan. Rows are `floor(scroll)` to `ceil(scroll+height)` (`element.rs:8746-8756`). The frame cache makes overscan unnecessary.
- **VS Code:** DOM lines are reused across frames (`viewLayer.ts:43,382-542`). `stopRenderingLineAfter` defaults to 10000 columns (`viewLineRenderer.ts:481`).
- **Helix:** layout starts at the anchor's block and stops after the viewport rows (`ui/document.rs:63,110-120`).
- **Verdict for a GPU/immediate renderer:** overscan 0 for painting. Use the frame cache for warmth and a long-line cap at the shaping stage, not the DOM tricks.

### 2.4 Layout and shaping caches

| Ref | Cache | Key | Invalidation |
|---|---|---|---|
| GPUI | `LineLayoutCache`, previous/current frame maps, swapped in `finish_frame` (`line_layout.rs:476-600`) | text, size, **font runs (len, font_id) only**, wrap width (`:779-784`) | unused for one frame ⇒ dropped. Font-database generation clears everything (`:730`). |
| MyGo | `lineCache` by line number + `shapeCache` by (text, spans), two-frame (`view.go:114-205,579-652`) | — | pruned above 512 entries. Re-checked when tokens change. |
| Gio text.Shaper | LRU of 1000 paragraphs (`text/lru.go:166`), keyed by ppem, width, font, string. Path cache keyed by glyph hash. | — | LRU |
| VS Code | rendered DOM lines + per-line char-offset caches (`viewLine.ts:359,484`) | — | per-line events |
| go-glyph | hash map with timestamps, full-scan prune (`glyph.go:34,160,262`) | — | time-based (weak) |

### 2.5 Scrolling, momentum, anchoring

| Ref | Scroll state | Anchoring when content above changes |
|---|---|---|
| Zed | `ScrollAnchor{Anchor, offset}` (`scroll.rs:35-57`); written at `:317-376` | **automatic**: the anchor is a buffer anchor |
| CodeMirror | pixel `scrollTop` + `scrollAnchorPos` / `scrollAnchorHeight` (`viewstate.ts:231,602`) | a correction pass in the measure loop (`editorview.ts:479-500`), only while the user is interacting or focused |
| VS Code | pixel `Scrollable` with smooth animation (`scrollable.ts:225,293,307`) | `StableViewport` for some changes (`viewModelImpl.ts:268,455`). For view zones above, the caller must compensate (not found built in). |
| Helix | `ViewPosition{anchor char, vertical_offset rows}` (`view.rs:135`) | automatic (char anchor) |
| MyGo | anchor = line + offset, re-applied every frame (`editor.go:658-672`) | automatic |

- **Momentum:** every native-ish ref relies on OS inertia; Zed only locks the axis per gesture (`gpui/src/gestures.rs:43-103`).
- **Gio's `pointer.Event` has no scroll phase**, so we cannot tell momentum from finger scroll.

### 2.6 Caret, multi-cursor, selection, bidi, wrapped lines

- **Zed:**
  - Selections are rounded `Path`s (`element.rs:11187-11229`).
  - The cursor shapes are bar, block, hollow and underline; the block cursor repaints its glyph (`:11060-11173`).
  - Optional spring caret animation, 125 ms (`cursor_animation.rs`).
  - Blink uses an epoch counter that invalidates stale timers and pauses 500 ms after typing (`blink_manager.rs:46-54`).
- **CodeMirror:**
  - Selection rects come per bidi span per visual line (`layer.ts:102,145`). Wrapped lines are found by `coordsAtPos` plus `posAtCoords` at the edges (`:91`).
  - Blink is a CSS animation that is restarted on change (`draw-selection.ts:87,99`).
  - Its own UBA implementation is in `bidi.ts:396`, with `moveVisually` at `:425`.
- **VS Code:** one DOM node per cursor; smooth caret via CSS transition (`viewCursors.ts:37,133,315-336`).
- **gvcode:** rounded selection polygons (`painter/polygon.go`).
- **MyGo:**
  - Merged range rects (`view.go:1607-1660`).
  - Blink is computed from `frameNow - blinkStart`, with **one `After(next toggle)` wake-up**, not a timer loop (`paint.go:15,141-146`).
  - Damage rects redraw only the caret (`internal/gpu/damage.go`).

### 2.7 Hit testing

| Ref | y → line | x → column | off-screen |
|---|---|---|---|
| Zed | `row = y/line_height + scroll` (`element.rs:10836-10882`) | `ShapedLine.index_for_x` and `closest_index_for_x`; inlays and folds return both left and right valid points (`PointForPosition`, `:8289-8317`) | n/a (visible only) |
| VS Code | layout (`getLineNumberAtVerticalOffset`) | a DOM `caretRangeFromPoint`, then `CharacterMapping` (`mouseTarget.ts:732,953-1010`). Monospace ASCII fast path: `col × charWidth` (`viewLine.ts:211-217,359`) | model-derived estimate |
| CodeMirror | heightmap | DOM rects (`cursor.ts:224`) | `posAtCoordsImprecise`: x / charWidth plus wrapped-row index (`cursor.ts:38`) |
| Gio | binary search on line y | linear scan of positions, with per-rune interpolation inside clusters (`index.go:134-200,302`) | — |
| MyGo | `lineAt` bisection | `lay.IndexAt` with an ASCII fast path; special-cases the wrap-end caret (`editor.go:535-563`, `view.go:1438`) | — |

### 2.8 Gutter

- **CodeMirror:**
  - Gutter elements are placed from the *same* block list as the text, with explicit heights.
  - So the gutter can never drift from wrapped lines or widgets (`gutter.ts:188,289`).
  - Gutter markers are RangeValues (`gutter.ts:12`).
- **Zed:** the gutter paints in its own passes:
  - line numbers, diff hunks (`element.rs:5398`), fold and crease toggles, breakpoints (`:5617`);
  - blame between them.
- **gvcode:** `GutterProvider{ID, Priority, Width, Layout}` plus a manager with click hit testing (`gutter/gutter.go`).

### 2.9 Decoration layering and syntax spans

- **VS Code** (`lineDecorations.ts:63,101,209`, `viewLineRenderer.ts:962`):
  - Decorations are flattened per line into non-overlapping segments, each with a stack of classes.
  - Tokens are split at decoration boundaries.
  - z-order comes from CSS.
- **CodeMirror:** precedence comes from facet order plus numeric sides (`extension.ts:289-295`, `docview.ts:491-510`).
- **Helix:** syntax and overlay highlighters are two cursors merged on the fly, and `syntax.patch(overlay)` gives the final style (`ui/document.rs:327-333,492-581`).
- **Zed:**
  - Text runs carry colour, background, underline and strikethrough. Only font runs affect shaping.
  - Decoration runs are painted per run (`text_system.rs:672-714`, `line.rs:590-610,768-781`).
  - Paint order is fixed in `element.rs:10080-10196`.

### 2.10 IME

| Ref | Model | Composition rendering | Candidate window |
|---|---|---|---|
| Zed / GPUI | pull `InputHandler` (`gpui/src/platform.rs:2379`). Editor at `editor/src/input.rs:2799-3136`, UTF-16 offsets. Marked text is inserted into the buffer as a highlighted anchor range. | text highlight | `bounds_for_range` returns one em-wide cell (`input.rs:3088`) |
| VS Code native EditContext | `textformatupdate` events become composition decorations (`nativeEditContext.ts:196,518-546`) | normal decoration pipeline | `updateControlBounds` / `updateCharacterBounds` (`:560-622`) |
| CodeMirror | DOM composition is protected from re-render (`buildtile.ts:68`). EditContext is used only on Android (`domobserver.ts:83`). | DOM | browser |
| Gio | push: `EditEvent` / `CompositionEvent` / `SnippetEvent` / `SelectionEvent` in; `SnippetCmd` / `SelectionCmd{Range, Caret, CompositionBounds}` out (`io/key/key.go:46`, `widget/editor.go:363-490,651,709`). **Rune offsets**, absolute. The composing text lives in the document. | `paintComposition` underline (`editor.go:811`) | `Caret{Pos, Ascent, Descent}` |
| MyGo | NSTextInputClient through purego (`internal/darwin/surface.go:1510-1590`), editor side `TextInputClient` (`ui/editor/input.go:653-860`) | — | the real caret rect, converted view → window → screen (`surface.go:1559`) |
| Unison | NSTextInputClient with a `markedText` ivar | — | **the whole view's bounds** (`view_darwin.go:131-141`): crude |

### 2.11 Animation and idle CPU

| Ref | Redraw policy |
|---|---|
| MyGo | display link paused unless needed (`internal/darwin/surface.go:138-148,419-437`). `AnimationFrame()` only for autoscroll or unfinished wrap. Damage rects. |
| Unison | mark dirty, then one coalesced wake-up (`window.go:1473-1495`); no damage tracking |
| Gio | immediate mode; a frame only on `Invalidate` / `InvalidateCmd{At}`. Whole-window redraw (I found no partial-present path; **not verified**). |
| VS Code | one rAF per window, a four-phase read/write render (`browser/view.ts:525,596-690`) |

### 2.12 Fonts: fallback, ligatures, variable width, HiDPI

- **GPUI/macOS:**
  - CoreText shapes a whole line with one font attribute per run.
  - Adjacent runs get a size nudged by `next_up` so CoreText cannot form a ligature across a run boundary (`gpui_apple/text_system.rs:550-585`).
  - Fallback is CoreText's own.
  - Glyph quads use 4 horizontal subpixel bins (`text_system.rs:50`) and come from a CG-rasterised atlas.
- **MyGo:** CoreText through purego, CG rasterisation into mask and colour atlases, Metal batches (`internal/text/coretext_darwin.go`, `raster.go:72-143`). It respects the font-smoothing preference.
- **go-glyph:**
  - Fallback faces are scaled by a cap-height ratio (`fallback_fit_puregoft.go`).
  - Caret stops avoid mandatory ligatures but allow stops inside "fi" (`layout_ft.go:~706`).
  - Weak spots: one gamma table, FreeType on macOS.
- **Gio:**
  - go-text HarfBuzz port; fallback by rune coverage (`text/gotext.go:291,314`).
  - **One font per `Layout` call.**
  - **No hinting and no subpixel AA:** glyphs are vector outlines filled on the GPU.
  - `text.Glyph` has **no cluster index**, only `Runes` on the last glyph of a cluster. Glyphs arrive in logical order with visual X (`widget/index.go:133-200`).
- **HiDPI:** every ref works in logical units and scales at the platform layer. VS Code and CodeMirror snap through the browser. GPUI scales the glyph origin to device px and then picks a subpixel bin (`window.rs:5248-5320`).

### 2.13 Frame budget and instrumentation

- **GPUI:** `debug_overlay.rs` paints frame stats into the scene; `profiler.rs` records the dirty → present timing.
- **MyGo:** `internal/inputlatency` measures **event → presented frame through CAMetalLayer `presentedTime`**. Its benchmarks cover scroll, typing, open and wrap on 100k lines (`ui/editor/bench_test.go`).
- **VS Code:** the minimap repaints only dirty rows via row signatures (`minimap.ts:2141-2325`). I found no typing-latency tool in `src/vs/editor` (not ruled out elsewhere).
- **Zed:** the only explicit budgets are the wrap map's 1 ms and 5 ms timeouts.

---

## 3. Where our needs differ from every reference

1. **A second writer is in the buffer while the human reads.** Agents land whole transactions above, below and inside the viewport.
   - Scroll anchoring must be structural and unconditional. CodeMirror only corrects while you interact; VS Code leaves zones to callers.
   - "What changed since I looked" must be first-class view state, not a diff you open.
2. **Review and comments live inline:**
   - deleted base lines;
   - hunk headers with actions;
   - comment threads that grow as replies arrive.
   These are tall, variable-height blocks between lines, and they change height asynchronously. Zed rounds block heights to whole rows (`element.rs:3505`). We need exact pixels, because comment threads are prose.
3. **The source is a composite** (06): excerpts of many buffers, prose blocks, headers, and mixed fonts. Positions stay `(item, byte)`.
4. **One view must also render a block document** (proportional prose, headings, code blocks), and **live inside a zoomable canvas** behind an affine transform. That rules out pixel-grid assumptions in the view and hit testing that ignores transforms.
5. **The toolkit must stay replaceable.** Gio first, then Cocoa+Metal+CoreText through purego. No Gio type may leak above the port, and the IME contract must fit Cocoa's *pull* model, not just Gio's push model.
6. **Calm UI:** no constant redraw. The idle editor must reach **zero wake-ups**.

---

## 4. Recommended design

### 4.1 Shape

```
 rope Snapshot(s) (01)      marker layers (01 §4.10): folds, inlays, diagnostics, search,
        │                    syntax spans, diff hunks, comments, change-marks, presence
        ▼                                  │
 DisplaySource (06): items[ TextWindow{buf, window markers, mode, fontClass} | Block | Header | Gap ]
        │ per TextWindow                   │
        ▼                                  ▼
 RowTree (sparse sum-tree by buffer line: hidden runs, rows, px heights, blocks)   ◄─ wrap refiner (budgeted)
        │ visible lines only
        ▼
 LineMap (folds+inlays+tabs, per line)  → shaping runs → ShapeCache (2 gens) → LineLayout{rows, clusters}
        │                                                                     ▲ port.Shaper
        ▼
 Painter: z-layers (bg, ranges, text, text-deco, carets, blocks) + per-item gutter → port.Canvas
        ▲                                                                       │
 Input: port events → hit test (Item, BufPos, affinity) → commands → Tx (01)    ▼
 IME:   port.TextInputClient (pull) ◄── backend adapter (Gio push / Cocoa pull)  backend
```

Packages (proposed):
- `view/port`: interfaces only.
- `view/display`: DisplaySource adapter, RowTree, LineMap, Anchor.
- `view/layout`: caches, LineLayout, hit testing.
- `view/paint`: layers, decoration merge, gutter.
- `view/editor`: commands, carets, IME client.
- `view/backend/gio`, and later `view/backend/mac`.

Only `backend/*` imports a toolkit. A CI check fails if anything else imports `gioui.org`; the prototype already satisfies this (`go list -deps ./view ./port | grep gioui` is empty).

### 4.2 Decisions at a glance

| Concern | Pick | Rejected (why) |
|---|---|---|
| Pipeline input | **`DisplaySource`** (item list). A single file is a one-item source through the same list code (06 §5.3). | A buffer-only view with the composite bolted on: two renderers. A flat multibuffer text like Zed's: we chose two-level coordinates in 06. |
| Display transforms | **Line-local `LineMap`** (folds-in-line, inlays, tabs, control chars), computed at layout and cached with the line. **One `RowTree`** for cross-line state. | Zed's five layered SumTrees with patch propagation: built for a flat display-offset space. Their cost: ~5 trees to keep in sync per edit, and every DisplayPoint op walks them. |
| Height units | **Pixels** (float32 logical), per row and per block | Rows (Zed): wrong for prose and comment threads; they round. |
| Unmeasured content | **Estimate, then refine**: exact for monospace ASCII; char-count estimate otherwise; a time-budgeted refiner near the anchor (MyGo 4 ms, Zed 1/5 ms) | Measuring everything up front: O(doc) on open. |
| Scroll state | **`Anchor{Item, Marker(byte, right bias), Row, Dy}`**; pixel y is derived every frame | Pixel scrollTop plus correction (CodeMirror, VS Code): correction is conditional and racy. |
| Overscan | **0 for paint**; a ±1 viewport *shape* prefetch on idle frames only | CodeMirror's 1000 px: exists for DOM cost. |
| Shape cache | **Two frame generations** keyed by `(display text, font runs, device ppem)`, plus an LRU "cold tier" of ~2k lines so jumps back are warm | Line-number keys: break on every edit above. Keys with colour: reshape on every highlight change. |
| Layering | **Fixed z by decoration kind**; providers cannot reorder | CodeMirror-style precedence by registration order: surprising when plugins compose. |
| Selection shape | per visual row, per bidi run rects, merged into a rounded path (Zed/gvcode look) | per-line rects: ugly, and wrong for bidi |
| IME contract | **Pull `TextInputClient`** in the backend's unit (runes or UTF-16), composing text *in the buffer* in a `Composing` tx | Text outside the buffer as an inlay: impossible with Gio (its snippet must contain it). Push events in the port: wrong shape for Cocoa. |
| Units | logical px above the port; backend owns scale, snapping and device ppem | device px in the view: breaks fractional scale and the canvas transform |
| Idle | blink with one `InvalidateAt(nextToggle)`; **solid caret after 15 s idle**; no timers otherwise | a ticker or display link left running |
| Single file vs composite | **through the item list, no bypass**, gated by a benchmark (§4.4) | a hand-rolled fast path: two code paths (06 measured Zed's singleton tax at 376 sites) |

### 4.3 Coordinate spaces

| Space | Type | Owner | Notes |
|---|---|---|---|
| Buffer | `int` byte offset; `Point{Line, Col bytes}` | rope (01) | the only stored unit |
| Doc position | `DocPos{Item, Off}` | DisplaySource (06) | never flattened |
| Display column | `int` byte in the line's display string | `LineMap` | after folds-in-line, inlays, tabs |
| Visual row | `(Line, Row)` | `LineLayout` | after wrap; `Affinity` disambiguates wrap ends and bidi boundaries |
| Content y | `float32` px from the item top / source top | RowTree + item tree | derived from the anchor |
| View point | `port.Point` logical px in the view | painter | gutter and text area |
| Surface / device | logical → device px through the backend affine | backend | the canvas zoom composes here |

Conversions (all O(log n) plus one cached line):
- `DocPos → (item top y) + RowTree.Top(line) + LineLayout.RowOf(dispCol).y`
- `x = Cluster X`

The reverse is the hit test (§4.9).

### 4.4 Display source (composite-ready)

```go
package display

type ItemID uint64
type ItemKind uint8 // TextWindow, Block, Header, Gap, Widget
type FontClass uint8 // Code (monospace), Prose (proportional), UI

// Source is what a View renders. Implementations: SingleBuffer (one TextWindow
// over a whole buffer, no header) and composite.Doc (06).
type Source interface {
	Snapshot() SourceSnapshot // O(1), immutable
}
type SourceSnapshot interface {
	Items() ItemTree                       // sum-tree: count, heightPx (est/measured), kind counts
	Window(id ItemID) (WindowSpec, bool)   // for TextWindow items
	Render(id ItemID) ItemRenderer         // for Block/Header/Widget items (owned content)
	Changes(since SourceRev) []ItemChange  // inserted/removed/resized items, for anchors
}
type WindowSpec struct {
	Buffer   *buffer.Snapshot
	Start, End marker.ID      // window markers (whole buffer for a file view)
	Mode     Mode             // Live | Pinned(rev) | Diff(base)
	Font     FontClass
	Gutter   GutterSpec       // which columns; line numbers are buffer lines, so they restart per excerpt
}
```

- **Item tree:**
  - It is a sum-tree whose summary holds `heightPx`, `count` and `estimated` (06 §5.2).
  - Each TextWindow item owns a `RowTree` for its lines. Item height = header (if any) + the RowTree total.
  - y → item → line takes O(log items + log lines).
- **Headers and gaps are items, not blocks inside a window.** Their height is measured and they are sticky-capable (Zed's sticky buffer header, `block_map.rs:442`).
- **Mixed fonts.** `FontClass` per item picks the font set and the line-height policy:
  - Code: a fixed line height.
  - Prose: per-row heights from shaping.
  - The RowTree stores px, so both coexist.
- **Per-item gutter.**
  - The gutter is painted per item, by the item renderer, from the item's own spec.
  - Excerpt line numbers are real buffer line numbers (they restart per excerpt).
  - Prose items show only change marks and comment markers.
  - Gutter width is the max over *visible* items, with hysteresis so it doesn't jiggle while scrolling.
- **Caret and selection across items.**
  - The caret is `DocPos`. Up and Down at a window's last row go to the next text item's first row, skipping headers and gaps, keeping the preferred x. Left and Right at a boundary also cross.
  - Selections may span items for **copy only** (06 §6.2). Edits never cross items.
  - Selection painting is per item, with full-width fill on the header rows between.
- **Hit testing returns** `Hit{Item, Region, Pos DocPos, Affinity, BlockID}`. Region is one of Text, Gutter(column), Header, Block, Widget, Below.
- **Single-file bypass?** No. A file view is `SingleBuffer`: one TextWindow item, no header, the same item list.
  - That costs one extra O(log 1) descent and an interface call per frame. The data overhead is nil, because no `composite.Doc` exists.
  - **Measure** with the same setup in both configurations (`BenchmarkFrameScroll`, `BenchmarkFrameType`, `BenchmarkFrameJumpCold` from the prototype, plus open-100k-file and memory):
    - (a) the view bound directly to a `TextWindow`;
    - (b) through `SingleBuffer`;
    - (c) through a 1-item `composite.Doc`.
  - Gate: (b) costs at most 3% more than (a) on p99 frame CPU and allocations, the same gate as 06 §5.3. If it fails, optimise the list path; don't fork the renderer.

### 4.5 Display pipeline stages and data structures (per TextWindow)

| # | Stage | Input → output | Structure | Incremental rule |
|---|---|---|---|---|
| S0 | **Snapshot** | rope + markers at rev r | O(1) snapshot (01) | — |
| S1 | **Fold / conceal** (cross-line) | buffer lines → hidden runs + placeholder | marker layer `Fold` (01) → RowTree `Hidden{n, placeholder}` nodes | map through the ChangeSet; a fold whose range is edited unfolds if the edit touches its boundary (VS Code / Zed behaviour) |
| S2 | **LineMap** (line-local): in-line folds, inlays (hints, ghost text, inline-diff deleted words), tab and control expansion, long-line cap | buffer line bytes → display string + `ColMap` + inlay spans | computed at layout, cached with the LineLayout (key includes the inlay set hash) | recomputed only for lines whose text or markers changed: free via the cache key |
| S3 | **Shaping runs** | display string + syntax/style runs → `[]port.FontRun` (font changes only: bold/italic/inlay font) + colour runs | slices | colour runs never reach the shaper |
| S4 | **Shape + wrap** | → `LineLayout{rows []Row{start,end,y,h}, clusters, glyphs}` | ShapeCache (two gens + cold LRU) | estimate rows for unshaped lines (§4.6) |
| S5 | **Rows and blocks** (cross-line) | lines → px heights, blocks between lines | **RowTree** | O(log n + k) per edit (below) |

**RowTree:**

```go
type node =                     // leaf kinds (sum-tree items)
	Run    {Lines int; LineH float32}                 // n default lines (unmeasured or uniform): CM's Gap
	Line   {Rows int; H float32; Est bool; MaxW float32}
	Hidden {Lines int; PlaceholderH float32}          // folded run
	Block  {ID BlockID; Side Above|Below; H float32; Est bool; Kind BlockKind}
type summary struct { lines, rows int; height float32; maxW float32; estLines int; blocks int }
```

- **Queries:**
  - `Top(line)`, `LineAt(y)`, `Rows(line)` and `BlocksIn(range)` are each O(log n).
  - `maxW` drives the horizontal scroll extent; it is an estimate for unshaped lines.
- **Edits.** For each ChangeSet entry: split at the start line, replace the k affected line nodes with a `Run` (estimated), adjust the line counts, then re-anchor any blocks whose markers moved. CodeMirror does this in `applyChanges` (`heightmap.ts:~170`).
- **Measurement.** `SetMeasured(line, rows, h)` replaces part of a `Run` with a `Line` node. Runs re-merge when adjacent default lines match (compaction on idle).
- **Blocks are anchored to markers** (01 §4.10) with stickiness. A comment thread sticks to the end of its range: Below, bias left. The sync pass re-places a block when its marker's line changes.

**Block kinds:**

| Kind | Content | Height | Caret can enter? |
|---|---|---|---|
| `BaseLines` (inline diff deleted lines) | read-only text rows from the *base* snapshot, rendered by the same text renderer, with a red line background | rows × lineH (exact) | **yes**, read-only: copy and comment |
| `HunkHeader` | review unit chip, lane, reviewed state, actions on hover | measured | no (keyboard actions only) |
| `CommentThread` | prose (Prose font class), replies, input box | **measured px**, changes async | yes, it is its own text item |
| `Widget` | anything else: test output, image, diagram card | measured | per widget |
| `Spacer` | split-diff alignment | given | no |

A block's height change is just a RowTree leaf update. The anchor keeps the view still (§4.6).

### 4.6 Viewport, scroll anchoring, estimates

```go
type Anchor struct {
	Item ItemID
	Mark marker.ID // Scroll layer, byte at the start of the anchor row's line, right bias
	Row  int       // visual row within that line (wrap)
	Dy   float32   // px from the row top to the viewport top (>= 0)
}
```

- **Every frame:** `y = itemTop(Item) + RowTree.Top(line(Mark)) + RowTop(Row) + Dy`. Nothing stores y.
- **Choice of anchor.** If the caret is visible and the human acted in the last 2 s, anchor the caret row (so typing never shifts). Otherwise anchor the first row whose top is at least 8 px below the viewport top (CodeMirror's choice, `viewstate.ts:602`).
- **Anchor row deleted** (an agent rewrote the paragraph you're on): the marker collapses to the edit start (OnDelete=Collapse), so the view lands at the start of the replacement. A one-shot "replaced" flash marks it.
- **Estimates change** (wrap refined, item resolved, comment grew):
  - above the anchor, they shift only off-screen content;
  - below the anchor, they change the scrollbar thumb but not pixels.
- **Scrollbar honesty.** While `estLines > 0`, the thumb uses estimated totals. It snaps smoothly, interpolated over 150 ms, never mid-drag.
- **Scroll input:**
  - Trackpad deltas are applied 1:1. OS momentum arrives as events: no app-side physics.
  - Wheel notches animate 100 ms ease-out. PageUp and PageDown animate 120 ms.
  - Reveal-caret jumps under one viewport animate; larger ones cut.
  - Animation advances only while targets are pending, via `InvalidateAt(now+frame)`.
- **Gio limit:** no scroll phase, so momentum can't be cut short on a new gesture. Momentum is applied as delivered.
- **Scroll-past-end:** the last line may reach the viewport top (the prototype's `MaxScroll`).
- **Viewport:** paint lines `LineAt(y)..LineAt(y+H)`. Prefetch-shape ±0.5 viewport only on frames with spare budget (`build < 2 ms`).
- **5M-line files:** all maths is in the tree. `float32` px is exact to 2^24 px, which is ~800k lines at 21 px. **Use float64 for content y** above the port and convert to view-relative float32 at paint. The prototype's float32 `Uniform` passes its 5M-line `LineAt(Top(l))` test, but float32 resolution near 1e8 px is 8 px, so sub-line positions there are wrong. The real tree must use float64.

### 4.7 Layout and caches

- **`LineLayout`** = display string, `ColMap`, rows (wrap breaks), `[]Cluster` (logical order, grapheme-cut) and backend glyphs. The key is `(display text, font runs, device ppem, wrap width bucket)`.
- **Two generations:** entries used this frame or last survive (GPUI). Add a **cold tier**, an LRU of ~2k entries, so jumping back is cheap. Gio's own 1000-paragraph LRU already gives part of this for free.
- **Edits:** the edited line's text changes, so its key changes and only that line reshapes. Lines above and below hit. Nothing is keyed by line number.
- **Syntax re-highlight** changes colour runs only, so no reshape, unless a style flips bold or italic.
- **Monospace fast path:**
  - The view keeps a per-font ASCII advance table. Gio Go Mono gives uniform advances, which the prototype test checks.
  - Wrap estimates and off-screen x are exact for ASCII-only lines without shaping (VS Code `FastRenderedViewLine`, `viewLine.ts:359`).
  - Lines containing non-ASCII, tabs-after-wrap or inlays use the shaper.
- **Long lines:** cap shaping at ~10k display bytes per line with an "…N more" inlay (VS Code `stopRenderingLineAfter`). Horizontal virtualisation of a single giant minified line is out of scope for v1.
- **Font changes** (size, family, monitor scale) clear both tiers. The prototype does this on a scale change.
- **Background work:**
  - The wrap refiner runs on the UI goroutine in ≤ 2 ms slices per frame, near the anchor first (MyGo). Gio's Shaper is not goroutine-safe.
  - With the own backend, shaping moves to a worker pool with per-worker shapers; the cache becomes a concurrent map keyed the same way.

### 4.8 Paint: layers, decorations, syntax spans

Fixed z-order inside each text item. The gutter, carets and overlays are separate:

| z | Layer | Contents | Source |
|---|---|---|---|
| 0 | background | view bg, item bg, diff line bg (add/del), block bg, current-line, **change-since marks (faint)** | RowTree blocks, marker layers |
| 1 | range fills | search matches, references, bracket match, selection (rounded path), IME composition bg, agent presence selections | marker layers, selections |
| 2 | text | glyphs; colour = syntax ⊕ overrides (inline-diff word colour, dimmed unreachable, inlay colour) | syntax spans + marker layers |
| 3 | text decorations | underline, squiggle (diagnostics), strike (deleted words), dotted (unused), IME underline | marker layers |
| 4 | carets | own carets (bar/block), agent presence carets with a name chip | selections, presence layer |
| 5 | blocks and widgets | rendered by their own renderers in their RowTree slot | blocks |

- **Per line,** a **sweep merge** (Helix's cursor pattern, VS Code's normaliser) walks the sorted boundaries of every active layer and emits `StyleRun{from, to, fg, bg?, deco flags}`. It is O(spans) per visible line; decoration queries are `marker.Set.Query(lineStart, lineEnd, layerMask)`, O(log m + k).
- **Batching:** paint calls go one per (line, colour) through `Canvas.Glyphs`. Gio's cost is one `Shape` + clip + paint per call. A port refinement: `Canvas.GlyphRuns(l, []ColorRange, origin)`, so a backend can batch all ranges of one colour, which an atlas backend does trivially.
- **Gutter** (per item, columns left to right): change marks (actor colour) | diff bar (add/mod/del) | line numbers | fold arrows (hover only, zen) | comment markers.
  - Elements are placed from the RowTree rows and blocks, never from text positions, so they cannot drift (CodeMirror `gutter.ts:289`).
  - Line numbers are shaped once and cached.
- **Overview ruler / scrollbar:** ticks for change marks, diagnostics, search and comments, drawn from marker-layer summaries (counts per bucket). No minimap in v1: zen.

### 4.9 Carets, selections, hit testing

- **Caret stops are clusters.** The backend cuts HarfBuzz clusters at grapheme boundaries. A caret can stop inside "->" or "fi" ligatures (x interpolated) but never inside an emoji ZWJ sequence or a combining mark. This is done in the prototype (`backend/giosurface/gio.go: shapeRun`) and tested on real Gio output.
- **Affinity** on every caret: at a soft-wrap boundary, Upstream means end of row k and Downstream means start of row k+1; at a bidi run boundary it picks which run's edge. Up and Down keep a sticky preferred x per caret.
- **Selection geometry:** for each visual row in range, for each bidi run, take `[min x, max x]` of the covered clusters (CodeMirror `layer.ts:145`), then merge the row rects into one rounded path per selection (Zed / gvcode look). Empty-line selections get a half-em stub.
- **Multi-cursor:** a caret set from 01 §4.11. Each caret is painted at z4. Presence carets come from the agent sessions layer.
- **Hit test** in the view's local coordinates. The canvas applies the inverse affine before the event reaches the view:
  1. Item tree: y → item.
  2. RowTree: y → line | block.
  3. Row within the line.
  4. `HitTest(clusters in row, x)`: leading half → before the cluster, trailing half → after; RTL mirrored; beyond the row → nearest edge with affinity.
  5. `ColMap.ToBuf` snaps inside an inlay or tab to the nearer edge (Zed `PointForPosition` previous/next valid).
- **Blink:** 530 ms phase from `blinkStart`. Reset on any caret change. One `InvalidateAt` per toggle. Solid after 15 s idle (prototype). Optional smooth caret move: 80 ms ease-out, off by default.

### 4.10 IME

- **The port exposes the pull interface** (`TextInputClient`, §5). The Gio backend adapts it:
  - `EditEvent` → `ReplaceText`
  - `CompositionEvent` → `SetMarkedRange`
  - `SelectionEvent` → `SetSelection`
  - `SnippetEvent` → `TextForRange`
  - After paint, `SelectionCmd{Range, Caret, CompositionBounds}`, and a `SnippetCmd` of caret ±256 runes, sent only when changed.
- **Cocoa backend later:** NSTextInputClient maps onto the same methods 1:1; `setMarkedText` = `ReplaceText` + `SetMarkedRange`.
- **IME offsets:**
  - Offsets are in the backend's unit (runes for Gio, UTF-16 for Cocoa), counted over the client's **exposed document**.
  - Single file: the whole buffer. Rope summaries give rune and UTF-16 counts in O(log n); the prototype uses a Fenwick tree.
  - Composite: the caret's **item** only. IMEs never see across items, and the exposed document switches when the caret changes item (send a fresh snippet and selection).
- **Composing text sits in the buffer** (Gio requires it):
  - It is in a `Composing` transaction: one undo group, collapsed at commit.
  - Hooks (LSP didChange, agent-visible snapshots, change marks, autosave) **debounce until commit**, so an agent never reads half-typed pinyin.
- **Render:** a z3 composition underline over the marked range (prototype) plus the selected-clause emphasis when the backend gives clauses (Cocoa attributes; Gio gives none).
- **Candidate window:** `CaretGeom` is the real caret (x, baseline, ascent, descent) in view coords. The backend maps it through the canvas transform to window or screen coordinates. Unison's whole-view rect is the anti-pattern.
- **Keys during composition:** Return, Backspace and arrows must reach the IME first. In Gio this is the platform layer's job: **not verified at runtime**.

### 4.11 Agent-aware view

- **Change marks:**
  - A marker layer `ChangedSince` records the ranges of every non-human Tx (actor, rev).
  - It is painted at z0 (faint) and in the gutter (actor colour bar).
  - A mark clears when its rows were **visible ≥ 1.5 s while the window was focused** (dwell), or on "mark all seen".
  - Marks off screen feed a pill ("↑ 3 changes above · ↓ 1 below") that jumps on click. It is calm: no animation, no toast.
- **No auto-follow by default.** Optional "follow agent" mode reveals each agent Tx, rate-limited to one jump per 2 s, and never while the human typed in the last 5 s.
- **The caret is never moved by others.** Human carets map through agent Txs with right bias. Edits overlapping the caret line are reported as conflicts by 01.
- **Presence:** an agent's current target range (from ACP `tool_call.locations`, 03) is shown as a dim caret with a name chip.
- **Review hunks and comment threads:** blocks (§4.5), so the caret flows into a thread: Down from the commented line enters the thread's reply box. Comment-thread growth is anchor-stable.

### 4.12 Prose items, block documents, canvas embedding

- **A prose item** is a TextWindow (or owned block) with `FontClass=Prose`:
  - mixed font runs per line: headings, bold, italic, inline code;
  - wrap at item width, per-row heights;
  - the same clusters, hit testing and decorations.
- **Gio shapes one font per call,** so the backend concatenates runs. Kerning across a run boundary is lost; acceptable, since kerning matters within runs.
- **Block document** = composite source with owned blocks (06 §8.6). Nothing new in the view; only new item renderers (table, image, diagram).
- **Canvas embedding:**
  - The canvas calls `PushTransform(affine)` and then `View.Frame` in the item's local coordinates.
  - Input is inverse-transformed by the canvas.
  - Shaping is keyed by **device ppem** = font size × scale × zoom. While zoom animates, the backend draws cached outlines scaled (Gio's vector glyphs scale cleanly), and reshapes at rest.
- **LOD for the canvas:** below ~4 device px per em, draw lines as "greeked" bars (minimap-style). Below 1 px, draw the item as one rect.

### 4.13 Fonts, HiDPI, rendering quality

- **Defaults:**
  - Gio backend: the code font is Go Mono (embedded, no system scan; ~fast start). `-sysfonts` allows Menlo or SF Mono.
  - Own macOS backend: CoreText for discovery and fallback.
- **Fallback:**
  - Gio uses go-text coverage-based fallback.
  - Scale fallback faces by a cap-height ratio for icons and CJK in code (go-glyph `fallback_fit_puregoft.go`) **(later; needs our own backend or a Gio patch)**.
- **Ligatures:** on by default (calt and liga), with a setting to disable. Caret stops inside ligatures are interpolated.
- **HiDPI and fractional scale:**
  - Logical px above the port. The backend shapes at device ppem, so glyphs are crisp.
  - The backend snaps rect edges to device pixels (prototype `devRect`).
  - Line height is rounded in logical px. Baselines are snapped to device px in the backend.
  - The scale is re-read every frame; on change, the caches flush.
- **Quality ceiling with Gio:**
  - Gio fills vector outlines with grey AA and no hinting.
  - At 2× on macOS this is acceptable; macOS dropped subpixel AA anyway.
  - At 1× it will look softer than CoreText.
  - The own backend fixes that: CoreText/CG rasterisation into an atlas with 4 x-subpixel bins (GPUI, MyGo).

### 4.14 Scheduling and frame structure

- **One frame:** drain events → apply commands → sync anchors → layout visible → paint → IME sync → submit. Events are applied **in the frame that delivers them**, so a keypress costs no extra frame (prototype `drain` before `Frame`).
- **Invalidate rules:**
  - Calls during event dispatch are no-ops (the frame is already being built). The prototype does this, avoiding Gio's extra-frame trap.
  - Animations use `InvalidateAt`.
  - The idle state schedules nothing.
- **The frame budget at 120 Hz is 8.3 ms.** View CPU should take ≤ 2 ms p99. The rest goes to the backend (Gio encode + GPU) and slack.
- **Where time goes** (prototype, 38 visible lines, ~25 colour spans per line, headless, M4 Pro):
  - Steady scroll is **0.45 ms**. Over half is Gio `Shape` lookups plus clip/paint op recording per colour span (pprof: `Glyphs` 55% cum, `text.Shaper.Shape` 23%), plus 1–2 lines newly shaped (~11%).
  - **0.95 MB allocated per frame** is the next thing to cut (op recording and path-cache hashing).
  - The per-colour batching refinement (§4.8) is the first optimisation.

---

## 5. The surface port (Go, signatures only)

The prototype's `port/port.go` is the compiled version of this, minus `GlyphRuns`, `Stroke` and the clause hook.

```go
package port

type Point struct{ X, Y float32 }           // logical px
type Rect struct{ Min, Max Point }
type Color uint32                           // 0xRRGGBBAA, sRGB, non-premultiplied
type Affine struct{ A, B, C, D, E, F float32 }

// ---- text
type FontSpec struct { Family string; Weight int; Italic bool; Size float32; Features string /* "calt=0" */ }
type FontRun struct { Len int; Font FontSpec }          // shaping-relevant only; no colour
type Metrics struct { Ascent, Descent, LineGap, CapHeight float32 }
type Cluster struct { Byte, Len int32; X, Adv float32; RTL bool } // logical order, grapheme-cut
type ShapedLine struct {
	Text     string
	Width    float32
	Metrics  Metrics
	Clusters []Cluster
	Glyphs   any // backend-private; valid only for the backend that shaped it
}
type Shaper interface {
	ShapeLine(text string, runs []FontRun) *ShapedLine // no wrapping: wrap is a pipeline stage
	FontMetrics(f FontSpec) Metrics
}

// ---- drawing (immediate mode, one frame)
type ColorRange struct { From, To int; Color Color }
type Canvas interface {
	Fill(r Rect, c Color)
	FillPath(poly []Point, c Color)
	Stroke(poly []Point, width float32, c Color)              // squiggles, outlines
	Glyphs(l *ShapedLine, from, to int, origin Point, c Color) // origin = left baseline
	GlyphRuns(l *ShapedLine, runs []ColorRange, origin Point)  // batched by the backend
	PushClip(r Rect)
	PushTransform(a Affine)
	Pop()
}

// ---- input
type Event interface{ isEvent() }
type KeyEvent struct { Key Key; Rune rune; Mods Mods }              // non-text keys and chords only
type PointerEvent struct { Kind PointerKind; Pos Point; Mods Mods; Clicks int; Time time.Duration }
type ScrollEvent struct { Delta, Pos Point; Precise bool; Phase ScrollPhase /* Unknown on Gio */ }
type FocusEvent struct { Focused bool }
type PasteEvent struct { Text string }

// Pull-shaped IME contract (NSTextInputClient-like); offsets in the backend's
// IME unit over the client's exposed document.
type TextInputClient interface {
	Len() int
	TextForRange(start, end int) string
	Selection() (start, end int)
	SetSelection(start, end int)
	MarkedRange() (start, end int, ok bool)
	SetMarkedRange(start, end int)
	ReplaceText(start, end int, text string)
	CaretGeom() (CaretGeom, bool)
	SetClauses(cl []Clause) // optional styling of composition segments (Cocoa); Gio: never called
}
type Clause struct{ Start, End int; Selected bool }
// Key, Mods, PointerKind, ScrollPhase, Cursor: small enums, as in the prototype's port.go
type CaretGeom struct{ X, Baseline, Ascent, Descent float32 }

// ---- host
type Host interface {
	Invalidate()
	InvalidateAt(t time.Time)
	WriteClipboard(text string)
	RequestPaste()
	SetCursor(c Cursor)
	RequestFocus()
}
type FrameInfo struct { Now time.Time; Size Point; Scale float32; PrevSubmit time.Duration }
type Client interface {
	Event(h Host, e Event)
	Frame(h Host, f FrameInfo, c Canvas, s Shaper)
	TextInput() TextInputClient
}
```

Port rules:
1. No toolkit types cross it. `Glyphs any` is opaque.
2. Colour never reaches `Shaper`.
3. Every coordinate is logical px.
4. The backend may drop draws outside the clip.
5. `Frame` is called at most once per backend frame, after all `Event`s of that frame.
6. The IME unit is fixed per backend and declared at construction.

---

## 6. Invariants to property-test

Tests marked ✓ exist in the prototype, under `view/view_test.go` and `backend/giosurface/gio_test.go`.

| # | Invariant | How |
|---|---|---|
| V1 ✓ | `HitTest(CaretX(b)) == b` for every caret stop b (LTR, bidi hand-built, and real Gio shaping incl. combining marks, emoji, CJK, Hebrew) | table + real-shaper test |
| V2 ✓ | clicking at `CaretGeom()` of every column leaves the caret unchanged (editor level, line with tabs) | `TestClickAtCaretIsIdentity` |
| V3 ✓ | `ColMap.ToBuf(ToDisp(b)) == b` for all buffer rune starts; positions inside an expansion snap to an edge | `TestTabsRoundTrip`; extend to inlays and folds |
| V4 ✓ | backend clusters tile the line in logical order and never split a grapheme | `TestShapeLineClusters` |
| V5 ✓ | `RuneOffset(PosAtRune(r)) == r`, and the doc equals a naive string model after 2000 random edits | `TestDocModel`; for the rope add UTF-16 |
| V6 ✓ | **anchor stability:** after any edit wholly before the anchor line, the painted text of every visible row is unchanged; with anchoring disabled it changes | `TestAgentEditKeepsViewport`; generalise to random edits, block height changes, wrap refinement |
| V7 ✓ | only visible lines are painted (count ≈ H/lineH), and canvas push/pop is balanced | `TestOnlyVisibleLinesPainted` |
| V8 ✓ | shape-cache generations: reuse within one frame of disuse, eviction after | `TestShapeCacheGenerations` |
| V9 | RowTree incremental == rebuild from scratch after random edits, folds, block inserts and measurements; `Top(LineAt(y)) ≤ y < Top+H`; Σheights == Total | randomised vs a naive array |
| V10 | `DocPos → (y, x) → hit → DocPos` identity for every caret stop in every visible item, incl. wrap ends with affinity, inlay edges and block interiors | randomised composite with mixed fonts |
| V11 | paint with the cache == paint without the cache (recorded op streams equal) | recording canvas |
| V12 | decoration merge: style runs partition each line; each byte's style = z-ordered fold of the active decorations; independent of provider registration order | randomised spans |
| V13 | IME: snippet text == doc text over the snippet range; `ReplaceText` then `Selection()` == end of insertion; marked range stays inside the doc | fuzz the adapter with random event sequences |
| V14 | idle: no input and caret idle > 15 s ⇒ zero `Invalidate`/`InvalidateAt` per frame | fake host counter |
| V15 | composite: Up/Down from the last row of item k lands in the first text row of the next text item; it never rests in a header | scripted |
| V16 | transform: hit-testing a point under `PushTransform(A)` equals hit-testing `A⁻¹(point)` without it | random affines |

---

## 7. Latency budget and how to measure it

| Segment | Budget (p99) | Measured where |
|---|---|---|
| OS event → app receives (Gio event loop) | ≤ 1 ms | own backend only (NSEvent timestamp vs `mach_absolute_time`) |
| apply command + Tx on the rope + marker updates | ≤ 0.3 ms | Go benchmark |
| view build (anchor, layout of changed line, paint record) | ≤ 1 ms. Prototype: **0.40 ms** typing, 0.45 ms scroll, 1.9 ms cold jump | `BenchmarkFrame*` (headless, real Gio ops) |
| backend submit (Gio `e.Frame`: GPU encode) | ≤ 2 ms | `FrameInfo.PrevSubmit`, shown in the overlay |
| GPU + compositor + scanout | 1 vsync + compositor (≈ 8–17 ms at 120/60 Hz) | presentedTime (own backend) or camera |
| **Total keypress → photons** | **≤ 1 refresh interval + compositor**: target ≤ 16 ms at 120 Hz, ≤ 25 ms at 60 Hz | camera, Typometer-style |

How to measure, in three tiers:
1. **In-app, now.** Stamp `time.Now()` when the backend drains a key or text event. Stamp again after `e.Frame` returns. Keep an HDR histogram and show p50/p99 in the overlay; the prototype shows build and submit per frame already. Gio key events carry no timestamp, so this misses OS → Gio queueing.
2. **Presentation, own backend.** MyGo's `internal/inputlatency` approach: CAMetalLayer drawable `presentedTime` minus the NSEvent timestamp. Gio does not expose presentation time, so this tier must wait for our backend.
3. **End to end.** A 240 fps phone camera over the keyboard and screen. Repeat 30 keypresses and count frames from key-down to glyph. Run it against Zed, VS Code and TextEdit as calibration. Do this once per backend milestone.

**Regression gate:** CI runs the headless frame benchmarks. Fail on > 15% p50 regression or any p99 over budget.

---

## 8. Build order (small, verifiable steps)

| # | Step | Done when |
|---|---|---|
| **0** | **The prototype (done, compiled):** open a file, type (IME path), Backspace/Enter/Tab, arrows/Home/End/PgUp/PgDn, click to place the caret, pixel scroll, gutter, 6 syntax colours, frame overlay, F2 "agent inserts above", F3 anchoring on/off | **the user launches it and judges the feel** (§9). Fix what he hates before step 1. |
| 1 | Move the prototype view onto the real rope (01 steps 1–4) as a `TextWindow` over a `SingleBuffer` source; float64 y | V1–V8 pass on the rope; open a 100k-line file in < 100 ms |
| 2 | RowTree with `Run`/`Line`/`Block` nodes (fixed-height blocks first); anchor = marker | V6, V9 at 5M lines; inserting a 300 px block above the viewport doesn't move pixels |
| 3 | Selections + multi-cursor painting (rounded paths, per bidi run), keyboard model, word moves, clipboard | V1, V10 on wrapped and bidi lines (wrap comes in step 6; bidi now) |
| 4 | Decoration layers from markers: tree-sitter spans, search, diagnostics squiggles, bracket match; style-run sweep; `GlyphRuns` batching | V11, V12; scroll frame ≤ 0.3 ms |
| 5 | Gutter columns: line numbers, diff bars, change marks, fold arrows, comment markers; hysteresis width | gutter never drifts (V10 variant) |
| 6 | Soft wrap: estimates + budgeted refiner + affinity | anchor stable while the refiner runs (V6); no visible jump during a fling |
| 7 | Folds and inlays (hint chips, ghost text) | V3 extended; click on an inlay edge |
| 8 | Measured blocks: `BaseLines` (inline diff), `CommentThread` (simple prose), `HunkHeader` | the caret enters a deleted-lines block read-only; thread growth doesn't move the view |
| 9 | Composite source (with 06): headers, gaps, per-item gutters, cross-item caret, IME per item; the **1-item vs direct benchmark gate** | V15; gate ≤ 3% |
| 10 | Agent awareness: change marks with dwell clear, above/below pill, presence carets, follow mode | scripted agent edit stream at 10 Tx/s while scrolling: no jump, marks correct |
| 11 | Prose items: mixed fonts, per-row heights, proportional hit testing | V1/V10 with proportional fonts |
| 12 | Canvas embedding: transform, inverse-transformed input, LOD | V16; zoom animation at 120 Hz without reshaping |
| 13 | Own macOS backend spike (purego Cocoa + Metal + CoreText atlas) behind the same port; latency tier 2 | prototype runs unchanged on both backends; presentedTime histogram |

---

## 9. The prototype

**Run it** (macOS; Go 1.26 installed):

```sh
cd /tmp/textview-proto
go run . refs/gioui_gio/widget/editor.go
# options: -size 15   -font Menlo -sysfonts   -spin (redraw every frame: throughput)
go test ./...                      # headless tests
go test -run x -bench . ./...      # frame and shaping benchmarks
```

**Keys:**
- Typing, Backspace, Delete, Enter (keeps indent), Tab, arrows, Cmd+arrows, Home/End, PageUp/PageDown, click, and trackpad or wheel scroll.
- Cmd-V pastes. Cmd-C copies the current line (there is no selection yet).
- F2 simulates an agent inserting 3 lines a few lines above the viewport top. With anchoring on, nothing on screen should move. F3 toggles anchoring off, so the next F2 jumps the view.
- The overlay (top right) shows: frames drawn in the last second (0 when idle, by design), view build ms (and the worst in 1 s), the previous Gio submit ms, and lines shaped this frame.

**Layout:**

| File | Lines | Role | Imports Gio? |
|---|---|---|---|
| `port/port.go` | 239 | the surface port | no |
| `view/view.go` | ~470 | the editor: frame, events, commands, IME client | no |
| `view/layout.go`, `tabs.go`, `highlight.go`, `viewport.go`, `doc.go`, `stats.go` | ~660 | caret stops / hit test / shape cache, ColMap, toy highlighter, heights/anchor/reveal, line-array doc with a Fenwick rune index, overlay stats | no |
| `backend/giosurface/gio.go` | ~620 | **the only Gio file**: window loop, event drain, IME push adapter, `Shaper` over `text.Shaper` (with grapheme-cut clusters), `Canvas` over op/clip/paint with device-pixel snapping and an affine stack | yes |
| `main.go` | 33 | flags, wiring | no |
| tests | ~540 | view: fake shaper/canvas/host; backend: real Gio shaping and headless frame benchmarks | test only |

**Composite-ready:**
- `view.Editor` is what becomes a `TextWindow` item renderer.
- `Heights` is the interface the RowTree implements.
- `Anchor` gains `Item` and a marker.
- `port` already carries everything composites need (mixed fonts via `FontRun`, transforms, clipping).

**What it proves:**
- The port is sufficient for a real Gio backend, including IME, clipboard, focus and cursor.
- `view` and `port` compile with no Gio dependency.
- Gio's `text.Glyph` (no cluster index) can still yield exact byte-accurate grapheme caret stops, because glyphs arrive in logical order.
- Frame CPU sits well inside budget.

**What it does not prove:**
- Feel, IME on real input methods, scroll units and sign on a trackpad, Gio's GPU time, or present latency. **None of it was run.**

Known prototype shortcuts:
- A line-array doc with O(n) line-count edits.
- A toy lexer.
- Uniform line heights, no wrap, no selection.
- The IME exposes the whole document in runes.
- One `Glyphs` call per colour span.
- CRLF is normalised on load (the real engine keeps raw bytes, 01 §4.15).

---

## 10. Open questions and what I could not determine

1. **Not run:** the sandbox cannot launch a GUI. Unverified at runtime:
   - IME with real input methods (Pinyin, Japanese, dead keys);
   - whether Return and Backspace reach the IME first during composition under Gio's macOS layer;
   - scroll delta sign and magnitude on a trackpad;
   - first-frame time with `-sysfonts`;
   - actual GPU and present time.
2. **Gio redraws the whole window each frame?** Not verified in source. If so, a blinking caret costs a full-window repaint (in GPU, not CPU; the CPU side is ~0.4 ms). MyGo's damage rects avoid this; our own backend should too.
3. **Gio exposes no scroll phase and no present timestamp.** Both block parts of §4.6 and §7 until our backend exists.
4. **Disagreement with 06 §7.5** (VS Code's "compressed" scroll box for tall items): that trick exists for DOM height limits. With a sum-tree and virtualised rows, tall items need nothing special. **I recommend dropping it**; needs 06's author or the user to agree.
5. **Not read:**
   - Zed `element/mouse.rs` (click and drag semantics) and how Zed styles deleted-hunk rows;
   - MyGo's `benchmarks/results.json` latency numbers and `paintLine` layer order;
   - go-gui's macOS IME `.m` file.
6. **Open for the user:**
   - change-mark dwell time (1.5 s?) and whether marks should persist across sessions;
   - "follow agent" default (proposed: off);
   - ligatures on by default?
   - is a minimap wanted at all? (proposed: no, scrollbar ticks only)
