# 06 — The composite document (multibuffer, tours, reviews, references, block docs)

Status: design study, 2026-11-18. Nothing here is implemented yet. It builds on 01 (buffer, markers, durable anchors), 02 (Ledger/Lens review) and 03 (comments, agent seam).
Licence: Zed is GPL-3.0/AGPL-3.0. This document describes Zed's *ideas and mechanisms* in our own words, with file references. **No Zed code may be transcribed.** VS Code and CodeMirror are MIT; attribute anything ported closely.

Owner's input (verbatim): "In the editor few things from the UI were experimental-ish but interesting. The multibuffer, we probably didn't get it right and I think Zed's implementation isn't the best either but it's a pretty useful thing. Diffs multibuffer, tour multibuffer, agent references to files etc, multibuffer."

## Summary (10 lines)

1. **Verdict on the hypothesis:** it holds for *structure, identity, rendering, navigation and persistence*. One `composite.Doc` (an ordered tree of items, each either an owned block or a live **excerpt**) serves tours, reviews, reference lists, search, diagnostics and the block document. It **breaks** in three places, and each becomes a policy on the doc rather than a separate type:
   - **Structure authority:** a review is a *projection* of the Ledger. Its items cannot be deleted, so doc 02's I7 invariant holds. A tour or block doc is *authored*.
   - **Content ownership:** typing in an excerpt edits a source file; typing in a block edits the doc. Saves and undo split along this line.
   - **Non-text items:** diagrams and question cards have no text coordinates. That rules out Zed's "one flat text" model.
2. **Coordinates are two-level, never flattened.** A position is `(ItemID, offset)`, where the offset is the buffer's own byte offset. Every language feature therefore speaks real-file coordinates and needs no mapping layer. Zed maps through a global multibuffer offset space with a second diff-transform tree. We do not.
3. **No singleton tax.** The editing and rendering unit is a `Window` (a buffer plus a marker range). A file tab is one `Window` over the whole buffer; a composite is a list of Windows and blocks. The composite layer sits *above* the editor, not under it. Zed's singleton special case touches 376 sites (grep in this checkout).
4. **Order is explicit:** stable `ItemID`s plus fractional order keys. Order never comes from paths. Nesting gives tour chapters and review lanes. The same range may appear twice. Merging is a generator option, not an invariant.
5. **An excerpt** has these fields:
   - `buffer`
   - a window marker pair and focus ranges
   - a context policy: lines, syntax node, symbol or file
   - a mode: Live, Pinned (rev) or Diff (base)
   - a durable anchor (quote + blob hash, as in 01 §4.14)
   - a visible state: live, changed-since, deleted or orphaned. It is never silently clamped.
6. **Editing:**
   - Edits never cross item boundaries; a cross-item selection is copy-only.
   - Multi-cursor across buffers becomes one `DocTx`, applied all-or-nothing.
   - One **composite undo group** points at per-buffer groups, reusing 01's per-actor selective undo.
   - Cmd-S saves the dirty buffers this doc touched, plus the doc file if it is durable. A deleted file is never resurrected.
7. **Ergonomics (zen):**
   - Headers are one dim line (`path › symbol`); actions appear on hover or key.
   - Expanding (`+`/`-` by lines, `]` by syntax node, `z` for the whole file) happens *in place*. Esc shrinks back.
   - Go-to-definition opens an inline **peek item** in the same doc, not a new tab.
   - The scroll anchor is `(item, marker, dy)`.
8. **Tours** are `*.tour.md`: Markdown plus `code` fences. The editor validates them, **stamps** durable anchors into them, and checks coverage against the Ledger. The same file format persists any durable composite and shares it via git.
   - **Authoring quality is a separate design problem from the mechanism (§8.3).** A change tour starts as a **deterministic skeleton** built from the Ledger and its lanes. With zero model input it is already a complete, correctly ordered review.
   - The model may only add notes within hard word budgets, reorder inside bounds, and promote items.
   - The editor rejects tours that break budgets or coverage, with precise errors the agent can fix.
   - One key (`p`) hides all prose.
9. **Performance:**
   - Items live in a sum-tree with summaries (rows, estimated height, counts by kind and state).
   - Excerpt windows are markers on the `Excerpt` layer of each buffer's marker tree.
   - Buffers resolve lazily as they near the viewport.
   - Diff rows are a *per-item* local merge of head lines and base hunks.
   - Target: 5,000 excerpts over 500 buffers, under 4 ms per frame.
10. **First useful version:** a transient doc of live, editable excerpts built from a list of `(path, range)`, which is how agent citations open. It has calm headers, in-place expansion and scroll anchoring. Step two adds the Diff mode, and that becomes doc 02's review list.

---

## 1. Sources read

| Source | What | Where |
|---|---|---|
| Zed `multi_buffer` (checkout 9636213, 2026-11-18) | excerpt sum-tree, PathKey ordering, diff transforms, anchors, transactions | `refs/zed-industries_zed/crates/multi_buffer/src/{multi_buffer.rs (8,497 lines), path_key.rs (933), anchor.rs (556), transaction.rs (546)}`, plus 7,381 lines of tests |
| Zed editor and builders | display-map stack, headers as blocks, expand/open excerpts, project search, diagnostics, references, project diff, agent diff | `crates/editor/src/{display_map.rs, display_map/block_map.rs, element.rs, element/header.rs, navigation.rs, editor.rs}`, `crates/search/src/project_search.rs`, `crates/diagnostics/src/diagnostics.rs`, `crates/git_ui/src/diff_multibuffer.rs`, `crates/agent_ui/src/agent_diff.rs`, `crates/acp_thread/src/diff.rs` |
| VS Code | multi-diff editor (a virtualised list of diff editors), peek references, notebook cell list, search editor, chat editing review | `refs/microsoft_vscode/src/vs/editor/browser/widget/multiDiffEditor/`, `.../gotoSymbol/browser/peek/referencesWidget.ts`, `.../workbench/contrib/notebook/`, `.../searchEditor/browser/`, `.../chat/browser/chatEditing/` |
| CodeMirror 6 | no multibuffer. Hidden ranges via replace decorations, `collapseUnchanged`, MergeView (two synced views) | `refs/codemirror_view/src/editorview.ts`, `refs/codemirror_merge/src/{deco.ts, mergeview.ts}`, `refs/codemirror_state/src/state.ts` |
| Helix, Lapce, xi | picker with preview (Helix), doc shared by many views (Lapce, xi); no multibuffer | `refs/helix-editor_helix/helix-term/src/ui/picker.rs`, `refs/lapce_floem/src/views/editor/text.rs`, `refs/xi-editor_xi-editor/rust/core-lib/src/view.rs` |
| An earlier prototype | its design records for code tours and a code-tour renderer | not in this repository |
| Web | Zed issues and discussions, Zed blog, CodeTour, Codemaps | URLs inline in §3 |

Not researched: JetBrains (Find Usages preview, diff viewer across many files). Search came back thin and I did not chase it further.

---

## 2. How the references do it

### 2.1 Zed (the full multibuffer)

**Model (current checkout).** `ExcerptId` and `Locator` are gone. Older blog posts and our 01 note describe them, so beware. An `Excerpt` (`multi_buffer.rs:857`) holds:
- `path_key`
- `buffer_id`
- `range: ExcerptRange{context, primary}` as `text::Anchor`s (`:875`)
- a cached `TextSummary`
- a synthetic trailing newline that acts as the separator

`MultiBufferSnapshot` (`:694`) holds:
- `excerpts: SumTree<Excerpt>`
- `buffers`
- an append-only `path_keys` IndexSet (`PathKeyIndex` is a stable u64)
- `diffs`
- `diff_transforms: SumTree<DiffTransform>`

**Ordering is global and lexicographic by `PathKey{sort_prefix, path}`** (`path_key.rs:18-59`), and `ExcerptSummary::add_summary` debug-asserts it (`multi_buffer.rs:~7627`). Each PathKey holds exactly one buffer. Inside a key, excerpts are in buffer order, and overlapping or adjacent ranges are merged (`merge_excerpt_ranges`, `:1841`; Zed PR #52364 "Require multibuffer excerpts to be ordered and nonoverlapping"). Callers who want another order encode it in fake keys. Project diff, for example, uses `sort_prefix` 1, 2 or 3 for conflict, tracked or new files (`git_ui/src/diff_multibuffer.rs:982-1033`).

**Diff hunks** live in a *second* sum-tree layered over the excerpt tree:
- `BufferContent` passes text through.
- `DeletedHunk` has empty input and outputs base text (`:7562-7577`).
- So there are two coordinate spaces, `ExcerptOffset` and `MultiBufferOffset`.
- `recompute_diff_transforms_for_edit` (`:2840`) re-queries hunks inside each edited excerpt. It skips the work when no hunks are expanded.

**Anchors** (`anchor.rs:17-35`) are `Min | Excerpt{text_anchor, PathKeyIndex, diff_base_anchor?} | Max`.
- A removed excerpt never invalidates an anchor. A missing path resolves to where its key *would* sit (`anchor.rs:279`). An out-of-excerpt anchor clamps to the nearest excerpt (`:4841`). With the buffer gone, `cmp` returns Equal (`anchor.rs:131-139`).
- `is_valid` (`:228`) is opt-in.

**Editing:**
- **Spanning edits** (`:1612-1729`): the new text goes into the first excerpt's buffer, the middle excerpts are *cleared*, and the head of the last excerpt is cleared.
- **Edits inside deleted hunks or read-only buffers** are silently skipped.
- **Excerpt changes** are forbidden inside a transaction (`assert_eq!(transaction_depth(), 0)`, `path_key.rs:386`).
- **Undo** (`transaction.rs:457-488`) calls `undo_to_transaction` on each buffer. That rolls the buffer back to that point, *including edits made through other editors*.
- **Singleton** (`:1259`): one excerpt over the whole buffer, history routed straight to the buffer (`transaction.rs:265`). Repo-wide there are 376 `as_singleton`/`is_singleton` sites in 80 files.

**When the underlying buffer changes:**
- Sync is lazy (`:2540-2699`), and excerpts follow their anchors.
- **A fully deleted range collapses to a zero-length excerpt and stays.** Nothing reconciles it.
- Builders such as diagnostics and project diff re-run their range builders and *skip dirty buffers* to avoid jumpiness (`diagnostics.rs:332`, `diff_multibuffer.rs:609`).

**Editor stack** (`display_map.rs:1-55`): MultiBuffer, then Inlay, Fold, Tab, Wrap, Block. File headers and excerpt boundaries are display-layer **blocks** (`block_map.rs:377`, `1212-1297`). They are not content: they cannot be addressed, edited, undone or persisted. Expand buttons dispatch `ExpandExcerpts`, which re-runs `set_excerpt_ranges_for_path`, so expanded neighbours auto-merge (`path_key.rs:226-320`). `open_excerpts_common` (`editor.rs:10549`) maps a selection back to buffers and opens tabs.

**Builders:**
- Project search streams `set_anchored_excerpts_for_path` per buffer, in batches of 64, capped at 5,000 files or 10,000 ranges (`project/src/project_search.rs:166`).
- Diagnostics are debounced per path, with messages as `BlockPlacement::Near` blocks.
- References are built once.
- Project diff and agent diff use `update_excerpts_for_path` over hunk ranges.
- LSP requests run only for *visible buffers* (`editor.rs:11593`, `register_visible_buffers`).

### 2.2 VS Code (a list of real editors)

| Surface | Mechanism | Lesson |
|---|---|---|
| Multi-diff editor | A hand-built virtualised list where each row is a full `DiffEditorWidget`. Each row is drawn at most one viewport tall and scrolled *inside* to make up the rest (`compressedVirtualizedScrollLayout.ts:83-135`). Editors are pooled per template (`virtualizedItemManager.ts:95-126`). Heights are remembered while off-screen. Scroll anchoring uses `createAnchoredSizeEditBatch` with an anchor at the viewport top, bottom, a logical position or an item. Collapse and selections are persisted per document key. | The scroll and anchoring engineering is good and worth copying. But text models are not pooled (`multiDiffEditorInput.ts:~242`), and nothing crosses items: no selection, find or multi-cursor across them. |
| Peek references | A tree on one side and *one* embedded editor on the other, with `setModel` on selection (`referencesWidget.ts:~558-605`). | Master/detail beats a full multibuffer when results are many and small. That is Zed users' #1 complaint (§3). |
| Notebook | A list of cell editors, each cell its own `TextModel`. Notebook-wide undo comes from mapping every cell URI to the notebook in the undo service (`notebook.contribution.ts:322-345`). Global find uses a prefix-sum over cells (`findModel.ts:62,196`). Selection is at the cell level only. | This is the closest existing thing to "owned blocks + global undo". A per-item model with doc-level grouping works. |
| Search editor | A dead text snapshot (`# Query:` header lines, `path:` lines, `  12: text` lines). Ranges are tracked decorations. Saved as `.code-search`. Edits are never written back (`searchEditorSerialization.ts`). | Cheap and serialisable, but it is not live. Its header-plus-body text format is a good precedent for our file format. |
| Chat editing review | Reuses the multi-diff editor. Each file keeps an `originalModel` snapshot. Keep or undo per hunk copies text between the models (`chatEditingTextModelChangeService.ts:413-445`). | Review base = pinned snapshot, the same as our 01 §4.13. |

### 2.3 CodeMirror (no multibuffer, so people fake it)

- **Option 1: one document with hidden lines.** `Decoration.replace({block:true, widget})` hides the lines between "excerpts", `atomicRanges` skips them, and `changeFilter` (`state.ts:~411`) makes them read-only. This gives real cross-excerpt selection, find and undo, but only within one file.
- **`collapseUnchanged`** (`codemirror_merge/src/deco.ts:~281-298`) is exactly this trick for diffs. The earlier prototype's later buffer-diff code used it correctly.
- **Option 2: N views kept in sync.** `MergeView` (`mergeview.ts:~61-170`) dispatches through one function so both views update together. Apps that need several files usually build one `EditorView` per excerpt. Selection, find and undo then stop at each view's edge.

### 2.4 Comparison

| | Zed composite text | VS Code editor list | CM hidden ranges | Owner's 2026-06 tour | **Ours** |
|---|---|---|---|---|---|
| Order | lexicographic PathKey | caller-given list | buffer order | markdown order | explicit fractional keys, tree |
| Same range twice | no (merged) | yes | no | yes | yes |
| Non-code items | display blocks, not content | other widgets in list | widgets | `{@html}` prose | first-class owned items |
| Cross-item selection | yes (flat text) | no | one file only | no | copy yes, edit no; multi-cursor yes |
| Undo | per buffer, rolls back others' edits | per model | one file | per CM instance | composite group of per-actor selective groups |
| Diff rendering | global diff-transform tree | diff editor per row | merge decorations | none | per-item local row merge |
| Stale handling | clamp or zero-length, silent | n/a | n/a | line numbers, silent | explicit states + durable re-anchor |
| Single file | singleton multibuffer (tax) | plain editor | plain doc | plain editor | plain `Window` (no tax) |
| LSP in excerpt | per visible buffer via offset mapping | real model | real doc | offset shift by window | buffer coordinates natively |
| Persistable | no | view state only | no | markdown with line refs | `.tour.md` with stamped anchors |

---

## 3. Criticisms of Zed's multibuffer (code and users)

| # | Problem | Evidence | Our answer |
|---|---|---|---|
| Z1 | Order is forced by path, so callers fake sort keys; no prose or narrative order | `path_key.rs:18-59`; `diff_multibuffer.rs:982-1033` | explicit order keys (§4.2) |
| Z2 | A range can't appear twice, and neighbours always merge, even in places where you would want them apart | `merge_excerpt_ranges` `multi_buffer.rs:1841`; PR #52364, #26739 | merge is a generator option (§4.2) |
| Z3 | Anchors fail silently after an excerpt is removed (clamp, or compare Equal) | `anchor.rs:131-139,279`; `:4841` | `DocPos` resolution returns an explicit `Gone` (§5) |
| Z4 | A collapsed excerpt sits there as zero length; stale buffers linger in search | `sync_from_buffer_changes`; zed#28398 (closed 2026-08) | visible `Deleted`/`Orphaned` states (§6.4) |
| Z5 | Saving recreated a deleted file; the conflict dialog doesn't say the file was deleted | zed#9101, #20743 | deleted = read-only placeholder; never written (§6.6) |
| Z6 | An edit spanning excerpts clears the middle excerpts | `multi_buffer.rs:1612-1729` | cross-item edits refused (§6.2) |
| Z7 | Undo rolls each buffer back to a point, taking foreign edits with it | `transaction.rs:457-488` | per-actor selective groups (§6.3) |
| Z8 | Singleton special case everywhere (376 sites); history behaves differently for one file | grep; `transaction.rs:265` | `Window` under both views (§5.3) |
| Z9 | Headers, diagnostics and spacers are display blocks, not content: not addressable, persistable or undoable | `block_map.rs:377` | owned items (§4.1) |
| Z10 | Coordinate confusion: "copy location" copied the multibuffer row, not the file line | zed#54250 (fixed 2026-07, PR #60781) | positions *are* buffer offsets (§5) |
| Z11 | Tab churn: references and rename open tabs; navigating back doesn't reopen them | zed#12422 (67👍, 2024-26), #17889, #5117 (224👍) | peek items + in-place zoom (§7) |
| Z12 | Go-to-definition opened a one-excerpt multibuffer tab | zed#6730, #44203 (fixed via dedupe, PR #38707) | single target = jump; several = peek item (§7.4) |
| Z13 | Expansion ergonomics: asked for in 2022, landed in 2024, still no shrink; context-lines setting; headers eat space | zed#5377 (28👍), #12915, #17283 (37👍) | `+`/`-`/`]`/`z` in place; one-line headers (§7) |
| Z14 | Keyboard stepping between excerpts and hits came late and is inconsistent across views | zed#5129, discussion #13132 (a maintainer called for "multibuffer controls plus an iteration API") | one `Next(kind)` over the item tree (§7.3) |
| Z15 | Couldn't collapse files until PR #22046 (2024-12); collapse-all still buggy | zed#4925 (44👍) | `Collapsed` is an item field, persisted (§4.1) |
| Z16 | Perf with thousands of changes: hover lag at ~1,460 hunks (WSL), degradation during live external edits | zed#52410 (open, assigned 2026-11-02), #56376 | lazy resolution, per-item diff rows, budgets (§10) |
| Z17 | Agent review moved to the multibuffer only (`single_file_review` off by default), and users miss in-file review | zed#49856 (closed not planned 2026-04) | review state lives in the Ledger and renders in both (doc 02 C1) |
| Z18 | No review comments on local diffs (163👍, the "weakest part") | zed#59157 (open) | doc 03 comments on any item |

Design rationale from Zed's own writing:
- [Hidden Gems Part 4](https://zed.dev/blog/hidden-gems-part-4): one editable surface for search, diagnostics and git; the Outline panel is offered as the overview.
- [Split Diffs, 2026-02-18](https://zed.dev/blog/split-diffs): split view = two multibuffers; spacers recomputed on every keystroke; must scale to thousands of files.
- [This Week at Zed #1](https://zed.dev/blog/this-week-at-zed-1): excerpts built in the background because the main thread blocked.
- I found no stated regrets.

**What Zed got right, and we keep:**
- Edits in an excerpt are real buffer edits.
- Excerpts follow anchors live.
- Multi-cursor across files.
- Headers and expansion as editor affordances.
- Background construction and streaming.
- LSP only for visible buffers.

---

## 4. Data model

### 4.1 Items

```
Doc ── Item tree (ordered) ─────────────────────────────────────────────────────────
  Group  "Decisions" (lane) / "Chapter 2: the write path" (tour)   collapsible
    Prose   owned text block (small buffer.Buffer, markdown inline)
    Excerpt buffer=cache/key.go window=[m1,m2] focus=[f1,f2] mode=Diff(base=HEAD)
    Excerpt buffer=cache/key_test.go ...
    Widget  question card / diagram / class row ("whitespace-only: 31 atoms") / placeholder
  Group ...
```

| Kind | Content owner | Text coords | Editable by | Notes |
|---|---|---|---|---|
| `Excerpt` | a source buffer | buffer bytes | human, agents (as buffer Tx) | see 4.3 |
| `Prose` | the doc (own small `buffer.Buffer`) | block bytes | human, agents (block patches, kaagaz loop) | markdown inline subset |
| `Heading` | the doc | block bytes | same | level 1-3; groups render their title as a heading |
| `Widget` | the doc (props, typed) | none | per widget kind | question card, diagram, class row, coverage tail, placeholder count |
| `Group` | the doc | none | structure ops | lanes, chapters, "results for X"; can be collapsed |

**Why a tree and not a flat list with heading levels:**
- Lanes, chapters and per-file folding need O(1) collapse and counts per subtree.
- A flat list would rescan to find a group's extent.
- The tree is stored *flattened* in one sum-tree in pre-order. Each entry carries `depth`, and a `Group` carries its subtree size in its summary, so collapsing is a seek past the subtree.

### 4.2 Identity, order, provenance

- **`ItemID`:** a 64-bit random id, persisted as 11-char base32. It never changes, even when the item is moved or its excerpt is re-anchored.
- **`Order`:** a fractional index string, as in Figma or Linear ordering. Inserting between any two items is always possible without renumbering. Agents say `after: <id>`; the doc picks the key.
  - Rejected: integer positions, because every insert renumbers and merges get noisy.
  - Rejected: paths (Z1).
- **Provenance** (on every item): `{Actor (human | agent session), Source (Hand | Tour | Ledger | Query | Citation | Peek), QueryRef?, Turn?, Created}`. It drives three things:
  - **Refresh:** `Query` items are owned by their query. Re-running it reconciles *only those items* and leaves hand-added items and user expansions alone.
  - **Trust display:** the narrative is from an agent; coverage is from the Ledger (doc 02 B10).
  - **Cleanup:** `Peek` items vanish on Esc or on leaving the doc.
- **Merging is a generator option.** Search and diagnostics generators merge overlapping windows *of their own items* (Zed's behaviour, which is right for search). Tours, citations and hand-built docs never merge. The same range may appear twice, for example once early as "here's the type" and later as "here's the bug in it".
- **Doc kinds** are a fixed `Profile`, not a subtype. It sets four policies (see §9 for which uses get which):

| Profile | Structure authority | Persist | Default excerpt mode | Item delete |
|---|---|---|---|---|
| `Review` | **Projection** of the Ledger + Lens | review state in the Ledger; the doc is derived | Diff(base) | not allowed (hide = collapse; I7) |
| `Tour` | Authored (agent or human) | `.tour.md` | Live (Diff if the tour covers a change set) | yes |
| `Results` | Query | transient; "Keep" exports a `.tour.md` | Live | yes (dismiss) |
| `Citations` | Agent turn | transient; "Keep" exports | Live | yes |
| `Notes` (block doc) | Authored, co-edited | `.doc.md` (same format) | Live | yes |

### 4.3 Excerpt

| Field | Meaning |
|---|---|
| `Buffer` | `BufferRef`: workspace path + lazily resolved `*buffer.Buffer`. A pinned-snapshot excerpt holds a `diffbase.BaseRef` instead |
| `Window` | marker pair (`Layer=Excerpt`, `NeverGrows` for *foreign* edits, `OnDelete=Collapse`): the lines shown. Whole lines always |
| `Focus` | zero or more marker ranges inside the window: the cited or matched or changed bytes (highlighted; the target for "next hit") |
| `Context` | how the window was derived from the focus: `Lines(n)`, `Node(kind)`, `Symbol`, `File`. Used on (re)resolve and as the "shrink back" target |
| `Mode` | `Live` (head, editable) · `Pinned{Rev}` (read-only snapshot, "N changes since" chip) · `Diff{Base}` (head with base hunks interleaved; head lines editable, base lines read-only) |
| `Durable` | `anchorstore.Persisted` for window and focus (01 §4.14: path, blob hash, git blob, byte range, line/col hint, quote head and tail, before/after) |
| `Symbol` | optional `SymbolPath` ("cache.Key"): the most stable anchor for code, and an alternative resolution route |
| `State` | `Unresolved` (buffer not loaded) · `Live` · `Changed{sinceRev}` · `Deleted` (file gone) · `Orphaned` (range gone; quote kept) · `Mapped`/`Fuzzy` (resolution quality, shown as a faint mark) |
| `Collapsed` | header only |
| `HeightHint` | last measured height in px (and the line count) for virtualised scrolling of unresolved items |

**Window vs focus.** This is Zed's `context`/`primary` split. We keep focus as live markers, though, not just a highlight, so "next hit", coverage and the scroll target survive edits.

### 4.4 Owned blocks

- Each `Prose`/`Heading` item owns a small `buffer.Buffer`, driven by the doc's log. This is the hook 01 §4.18 asks for: `Apply` accepts an externally assigned clock.
- Widgets hold typed props: `QuestionCard{prompt, options, answer}`, `Diagram{lang, source}`, `ClassRow{class, atomIDs}`, `CoverageTail{unitIDs}`.
- Agents edit owned content only through doc-level block patches, the kaagaz loop's propose → auto-apply mechanical → queue judgement. They never edit by raw text offsets into the doc file.

---

## 5. Coordinates and anchors

### 5.1 Positions

```
DocPos   = (ItemID, Off)        Off = byte offset in the item's buffer (excerpt) or block (owned); none for widgets
DocStamp = (ItemID, Rev, Off, Bias)   for off-thread work; Rev is the item buffer's revision
Row      = display row in the doc (derived; never stored)
```

- **No flat composite offset is stored.** Zed's `MultiBufferOffset` exists because everything above it, from the display map to selections, is one text. Ours is a list of text surfaces plus non-text items. Ordering two `DocPos`es is "compare item order, then `Off`", which takes O(log n) via order keys.
- **Excerpt positions are absolute buffer offsets.** For hover, definition, completion, diagnostics, comments or "copy location", the code reads `(item.Buffer, Off)`, with no translation (Z10). The excerpt only constrains `Off ∈ Window`.
- **Two excerpts over the same bytes are different `DocPos`es:** same buffer offset, different item. Selections and carets belong to one item. An edit through either changes the buffer, and both re-render.
- **Resolution result** is `Live | Gone(reason) | Moved(newItem)`. It is never a clamp (Z3). A caret whose item is removed goes to the nearest surviving item at the same depth, *and the UI says so* (a faint flash on the header).

### 5.2 Row mapping (rendering, scrolling)

- `composite.Snapshot` is a `sumtree.Tree[itemEntry, itemSummary]` with these summaries:
  - `rows`: estimated until laid out
  - `heightPx`
  - `count`
  - `countByKind`
  - `countByState` (reviewed or unreviewed, from a Ledger callback)
  - `subtreeSize`
- Row/y → item takes O(log n). Within an item, the row maps to a buffer line through the item's local row map:
  - **Live:** window start line + row.
  - **Diff:** merge the head lines of the window with the base-hunk markers inside the window (01 §4.13). That is O(log h + visible rows), computed **per item** and cached by (item, head rev, base id).
- This replaces Zed's global `diff_transforms` tree. A diff only ever needs to be interleaved inside one item, so a global second coordinate space buys nothing. A whole-file Diff excerpt is the worst case, and it is the same per-item walk over hunk markers that the single-file editor does anyway.

### 5.3 Decision: a file tab is a plain `Window`, not a degenerate composite

The key object is `Window{Buffer, Range markers, Mode}`. Both views are built from it:
- **File view** = one `Window` with an open-ended range and no header. No `composite.Doc` exists.
- **Composite view** = a virtualised list of `Window`s and owned-block views, with headers.
- Selection, editing, layout, highlighting, gutter, LSP and comments all target `Window`. A `Window` never knows whether it sits in a doc.

**Why not "everything is a composite" (Zed's uniformity):**
- Zed's multibuffer layer is ~10k lines of logic. It pays off for cross-file *flat text*, which we have chosen not to have. With a two-level coordinate system, the composite holds no text state of its own, so there is nothing to make uniform.
- The singleton branches are measurable debt: 376 sites and different history semantics.

**Costs we accept:**
- Two scroll containers: the single-window scroller and the composite list scroller. Mitigation: the composite scroller is generic over item renderers, and the file view uses it with exactly one item and the header off. That is *one* list implementation and *one* text renderer, without composite *data* overhead.
- Cross-item features (find across items, multi-cursor across buffers) live only in the composite layer. That is acceptable: they make no sense in a single file.

**Measurement plan** (step 1 of the build, before committing further):
1. Implement `Window` and the generic item list. Bench a file view directly against a 1-item composite: open a 100k-line file, keystroke-to-paint p99, scroll a 10k-row fling (frame p99), and memory.
2. Gate: if the 1-item composite costs < 3% more on every metric, keep the plan.
3. Code metric: grep for `IsSingleton`-like branches in feature code. Target 0; CI fails above 5.

---

## 6. Editing semantics

### 6.1 Typing inside an excerpt

- Typing produces a `buffer.Tx{Actor: Human, Base: rev, Changes, SelAfter}` on the real buffer. Every other view of that buffer (file tab, other excerpts, other docs) updates through markers.
- **The window grows for the window's own edits.** The `Window` markers are `NeverGrows`, so another view's insert at the edge doesn't pull text in. When the view's own edit touches its window edge (Enter on the last line, typing at the first column of the first line), the view extends its window explicitly in the same Tx callback.
- **Diff mode:** head lines are editable and base lines are read-only (the caret skips them like an atomic range). After an edit the per-item row map is recomputed from the diffbase update, which is exact on the composed log (01 §4.13).
- **Pinned mode** is read-only. Typing shows a one-line hint, "pinned to rev N; Enter to edit live".

### 6.2 Boundaries

| Action | Rule | Why |
|---|---|---|
| Backspace at window start, Delete at window end | no-op, with a faint edge pulse | never join into hidden text or the next item (Z6) |
| Selection dragged across items | allowed, **copy-only** (copies with `// path:line` separators, a setting) | reading flow |
| Typing or deleting with a cross-item selection | refused; a hint offers "split into cursors" (one caret per item at the selection ends) | Zed's "clear the middle excerpts" is a data-loss trap |
| Arrow down at window end | moves to the next item's first editable line (crossing headers) | uniform reading |
| Edit that would move text across buffers (cut in A, paste in B) | two Txs in one `DocTx` (6.3) | atomic |

### 6.3 Multi-cursor, transactions and undo across buffers

- A doc selection is a list of `(ItemID, selection.Range)`. An edit command produces one `buffer.Tx` per affected buffer, wrapped in a **`DocTx`**, together with any structural ops (insert or move items) and owned-block edits.
- **Atomic apply across buffers:**
  1. Lock the involved buffers in `BufferID` order.
  2. Rebase each Tx and check for conflicts (01 §4.9).
  3. If all are clean, apply all. Otherwise apply none (AllOrNothing) and report.
  4. Unlock.

  This is two-phase within one process. No distributed protocol is needed, because buffers share one authority process.
- **Composite undo group:** `{ID, Actor, Parts: [(target: buffer or doc, buffer.GroupID)]}`, pushed onto the *doc's* history for that actor.
- **Ctrl-Z in a doc** undoes the actor's latest composite group by calling `UndoGroup` on each part, under the same locking, with selective semantics. Foreign edits (an agent, or another view) are mapped through, never rolled back (fixes Z7).
- **Ctrl-Z in a file tab** undoes the human's latest group *in that buffer*. If that group belongs to a multi-buffer composite group, the hint reads "part of a 3-file edit · ⇧⌘Z here undoes all". **Decision:** local by default, because the file tab's mental model is "this file".
- Structural ops are undoable and grouped like text: insert, move or delete item; collapse is *not* undoable, being view state. Expansion of a window *is* undoable, because it changes what you see, and the undo-expansion reflex is common.

### 6.4 When the underlying range is edited elsewhere

| Event | Live excerpt | Pinned/Diff | UI |
|---|---|---|---|
| Edit inside the window (agent or other view) | text updates; window grows or shrinks via markers | Pinned: chip "changed since rev N (+3 −1)"; Diff: hunks recompute | faint left bar on changed lines since *this doc was opened* (one per doc, cleared on "seen") |
| Insert at the window edge | not included (`NeverGrows`) | — | none. If the user expected it: `+` expands |
| Window entirely deleted | `State=Orphaned`: header + quote shown dimmed, "range removed by <actor> · Restore? · Re-anchor" | same | never vanishes, never clamps (Z4) |
| Huge growth (agent inserts 300 lines inside) | shows all of it; an internal height cap (40 rows, setting) adds an inner "⋯ 260 more lines" fold | same | cap is per item, so the doc stays readable |
| File deleted on disk | `State=Deleted`, read-only, last text kept from the snapshot | same | "file deleted · Restore · Remove item" |
| File renamed | follow (fsnotify + git rename detection, doc 03) | same | header path updates |
| External rewrite while unloaded | resolved on load via the durable ladder (01 §4.14) | — | `Mapped`/`Fuzzy` mark; `Fuzzy` asks before committing (doc 03 rule) |

**No automatic split.** If an edit makes the focus discontiguous, the item keeps one window. Splitting is a user or generator action. Automatic splits change item identity under the reader.

### 6.5 Overlaps

- **In one doc:** allowed and rendered independently. Typing in one updates the other at once, since both read the same buffer. A faint "also shown in item 3" hint appears only while the caret is in an overlapping window.
- **Across docs:** no coordination is needed. Each doc's items are markers in the buffer's `Excerpt` layer, with `Data=(docID, itemID)`, so per-edit cost is O(log m + k) no matter how many docs are open.

### 6.6 Save

- **Cmd-S in a doc:** save every dirty buffer referenced by an item *of this doc*, plus the doc file if it is durable and dirty.
- **Buffers dirtied only by other views are not saved from here.** Zed saves all dirty underlying buffers; ours is a narrower blast radius.
- **Deleted files are never written** (Z5). Saving skips them and the item says why.
- **Save-all** is the global command, as usual.
- Durable-doc dirtiness comes from structure, owned blocks or stamped anchors. Anchors are re-stamped on save (§9).

---

## 7. Excerpt ergonomics ("zen simple")

### 7.1 Headers

- **A file header** is one line at 80% size in dim ink, with no box or background: `internal/cache/key.go › func Key`. Diff mode adds a `+12 −3` counter. A dirty buffer gets one dot.
  - In review profiles, review state is a single hollow or filled ring at the right edge.
  - Actions show only on hover or when the caret is in the item: open (`o`), zoom (`z`), collapse (`⇥`), remove (`⌫` on the header, if allowed).
- **A second excerpt of the same file directly after the first** gets no header. A gap line `⋯ 40 lines` sits between them, and clicking it or pressing `+` there fills the gap. This is what Zed's `ExcerptBoundary` does too.
- **Owned prose has no chrome.** It is text in a slightly wider measure, so a tour reads like an article with code in it.
- **Sticky:** the current item's header pins to the top while scrolling inside a tall item (the enclosing symbol line in Diff mode, doc 02 C1).
- **The one accent colour is reserved for the agent pill** (doc 03). Nothing in the composite uses accent except focus highlights.

### 7.2 Context growth

| Key | Effect | Stored as |
|---|---|---|
| `+` / `-` (with count: `5+`) | grow or shrink the window by N lines at the caret's nearer edge (`⇧+` both edges) | window markers moved (undoable) |
| `]` / `[` | grow to the next enclosing syntax node (tree-sitter; on Go: block, then statement, then func, then type) / shrink back one step | window markers + a node-history stack |
| `z` | **zoom in place**: window becomes the whole file, caret and viewport kept; `Esc` or `z` restores the previous window and scroll | the previous window saved on the item (one level) |
| `⋯ N lines` gap click | fill the gap between adjacent same-file items (the items stay separate unless the user presses `J` join) | markers |

Zoom in place answers "jump to the file and lose my place" (Z11) without tab churn. `o` still opens a real file tab at the same buffer offset, with the same viewport offset relative to the caret, and pushes `(doc, item, DocPos, dy)` onto the nav stack. `⌃-` (back) returns to the doc at the exact item and offset, even if items above changed height.

### 7.3 Navigation

- `n` / `N` go to the next or previous *focus* range. One iterator covers every profile: search hits, diagnostics, references, review units, tour excerpts (Z14).
- `⌘↓` / `⌘↑` go to the next or previous item header. `⌥⌘↓` goes to the next group.
- **Outline rail** (optional, hidden by default): the item tree with counts. It is the same data as the doc and answers Zed's "use the Outline panel".

### 7.4 Go-to-definition inside a doc

- **Single target:** if the target is already inside an item of this doc, jump there. Otherwise insert a **peek item** right after the current item: an excerpt with `Source=Peek`, tinted. `Esc` removes it; `⏎` on its header makes it permanent. Several targets become several peek items under one peek group.
- This is VS Code's peek widget expressed in our primitive. It never opens a tab, and it fixes the one-snippet-tab problem (Z12).

### 7.5 Scroll anchoring

- The viewport anchor is `(ItemID, marker at the first visible buffer line or block offset, dy px)`.
- On any height change (expansion above, agent edits in an item above, async highlight relayout, a lazily resolved item replacing its `HeightHint`), the list re-derives scrollTop from the anchor. The rule is VS Code's anchored size-edit batch (`compressedVirtualizedScrollView.ts:~42,280`).
- **The item under the caret is the anchor** when the caret is visible; otherwise the topmost visible item.
- **Tall items** use VS Code's "compressed" trick: an item taller than the viewport scrolls inside a bounded box, so a single 20k-line Diff excerpt doesn't produce a giant layout region.

---

## 8. How each use is expressed

### 8.1 Review (doc 02)

The review doc is a **projection**: `ReviewDoc = Project(Ledger, Lens.Ordering)`.
- Each `Lane` becomes a `Group`, and each logical change group becomes a nested `Group`.
- Each `Unit` becomes an `Excerpt{Mode: Diff{Base}, Window: the unit's symbol range + 3 lines, Focus: the atoms' head ranges, Symbol}`.
- Each mechanical class row becomes a `Widget(ClassRow)`. The "Not covered by tour" tail becomes a `Widget(CoverageTail)` followed by excerpts.
- Deleted-file units are `Excerpt{Buffer: base snapshot, Mode: Pinned}` showing every line as removed.
- **The item ID is derived from the `UnitID`** (content fingerprint, doc 02 C5). After the agent re-edits, re-projection keeps unchanged units' items, scroll and expansion. Changed units return as interdiff items.
- **Projection rules:**
  - The user can collapse, expand, reorder within a lane (stored in the Lens as a user override), comment and mark reviewed.
  - The user *cannot* delete an item.
  - `Enumerate(doc) ⊇ Ledger.Atoms()` is checked on every re-projection (I7).
- Reviewed state is in the Ledger, not the doc. The editor gutter reads the same state (fixes Z17).

### 8.2 Tour

- A tour is an authored `Tour` doc: Prose and Heading items interleaved with excerpts, grouped into chapters, in data-flow order chosen by the agent.
- If `covers:` names a change set, its excerpts default to `Diff` mode and coverage is computed:
  - **covered** = Ledger units overlapped by some tour excerpt focus;
  - **uncovered** units are appended as an auto-generated `CoverageTail` group (projection rules apply to the tail only).
- The validator returns the uncovered list to the agent, so it can extend the tour or say why not (doc 02 B10).

**Agent-facing format** (`*.tour.md`; the same file is the persistence format, §9):

````markdown
---
kaagaz: tour/1
title: How a request reaches the cache
covers: changeset:turn-42        # optional; enables coverage + Diff mode
base: git:3f9c2e1                # optional; default = working tree
---

# The write path {#ch-write}

Requests enter at the handler, which builds the tenant-scoped key.

```code {#k1}
path: internal/http/handler.go
symbol: Handler.ServeHTTP        # preferred anchor
lines: 40-58                     # hint; agent may give only this
expect: "key := cache.Key("      # optional: a line that must be inside
context: symbol                  # lines:N | symbol | node:block | file
view: diff                       # live | diff | pinned
```

The key now includes the tenant, so two tenants can't collide.
````

- **Agent input is lenient:**
  - `path` plus at least one of `symbol`, `lines` or `expect`.
  - The short form `path=internal/x.go#L10-L20` from the earlier prototype is accepted.
  - So is a bare `internal/x.go:10-20` on its own line inside a ` ```code ` fence.
- **Validate:** each block must resolve to exactly one range.
  - When `symbol`, `lines` and `expect` all agree, the anchor is **firm**. When they disagree, the editor reports which signals disagree, with a short excerpt of each candidate, as a structured diagnostic the agent can read: `{"block":"k1","error":"symbol and lines disagree","candidates":[...]}`.
  - Unknown fields are errors; this keeps agents honest.
  - Validation costs no model call.
- **Stamp:** on accept, the editor writes resolved durable fields back into the fence, below a `# stamped` line:
  ```
  # stamped
  blob: git:a1b2c3d   range: 1204-1980   lc: 40:1-58:2   quote: sha256:9f1e…   first: "func (h *Handler) ServeHTTP("
  ```
  It is human-diffable and one line. The agent never needs to write it.
- **Rejected alternatives:**
  - JSON (CodeTour's `.tour`, https://github.com/microsoft/codetour): line-number anchors with no repair, and prose in JSON strings is miserable to diff.
  - A custom DSL: agents write Markdown fluently.
- Item IDs are `{#id}` attributes, optional on input and added on stamp, so references and comments can point at items.

### 8.3 Tour authoring quality (separate from the mechanism)

**The owner's lessons from his deleted Zed-clone attempt:**
- Patching tours into Zed's multibuffer was hard.
- The Rust build cost and a buggy extension that could not be debugged made iteration too slow.
- "A tour is really a judgement call and ordering right information in minimal words." The model of the time wrote poor tours.

The mechanism (§8.2) therefore must not *depend* on the model being good. The design splits a change tour into a layer that is always right and a layer that is optional:

| Layer | Made by | Guarantees | If it is bad |
|---|---|---|---|
| **Skeleton** | deterministic, from Ledger + Lens (doc 02 B2-B8): chapters = lanes, sections = groups, excerpts = units in Lens order | complete (I7), correctly ordered by importance, verified-mechanical collapsed into class rows, zero model calls | cannot be bad; it *is* doc 02's review list |
| **Narrative** | the agent (or a human): notes, chapter titles, bounded reorders, promotions | budgets, coverage and bounds enforced by the validator | `p` hides all prose; `R` resets the order to the skeleton. You are back at the skeleton in one key |

**What the model may and may not do** (enforced, not suggested):
- **Notes:** at most one note before each excerpt and one per chapter intro.
- **Reorder within bounds:**
  - Units may move only *within their lane*. Data-flow order inside "Logic" is fine; moving a Decision below Tests is not.
  - Groups stay contiguous.
  - A reorder is expressed as an ordered list of unit ids per lane. The validator checks it is a permutation.
- **Promote, never demote** (doc 02 B1/B6):
  - The model may move a unit to an earlier lane, with a reason chip.
  - It cannot collapse, hide, ack or drop anything.
  - Omitted units are appended by the coverage tail anyway.
- **Merge into a chapter:** allowed when the units are in one Lens group, which matches the "units linked by def→use" rule.

**Hard budgets** (front-matter defaults; the user can tighten them, the agent cannot loosen them):

| Budget | Default | Why |
|---|---|---|
| words per note | 40 | "minimal words"; a note says *why* or *what to check*, not what the code says |
| words per chapter intro | 60 | |
| excerpts per chapter | 7 | working-memory-sized; more means split the chapter |
| chapters | 8 | |
| total prose words | 400 | a tour over 80 units still reads in about 2 minutes |
| notes that restate code | flagged | heuristic: > 60% of note tokens appear in the excerpt; warning only |

**Validation errors are precise and machine-readable.** Each error carries a code, a location and a fix hint, so the agent can repair in one turn:

```json
{"ok":false,"errors":[
 {"code":"note.too_long","block":"k3","words":71,"max":40},
 {"code":"order.cross_lane","unit":"u:7f3a","from":"Tests","to":"Decisions","hint":"promote with reason, or keep in lane"},
 {"code":"coverage.missing","units":["u:91c0","u:a2e4"],"hint":"add to a chapter or leave for the auto tail"},
 {"code":"anchor.ambiguous","block":"k5","candidates":[{"lines":"40-58"},{"lines":"112-130"}]},
 {"code":"unit.unknown","block":"k6","hint":"range overlaps no ledger unit; use view: live for context excerpts"}]}
```

- **Missing coverage is a warning, not a rejection.** The tail exists for it.
- **Budget, bounds and anchor errors reject.** The tour is not shown until fixed, and the skeleton is shown meanwhile.
- **Retries:** after 2 failed rounds the editor stops asking and shows the skeleton with whatever notes validated. A partial narrative is better than a stalled loop.

**The agent's job becomes small and checkable.** Its input is the skeleton, as a compact listing of unit ids, symbols, lanes and groups. Its output is a patch: `notes{unit→text}`, `order{lane→[unit…]}`, `promote{unit→reason}`, `chapters{title, units}`. The editor renders the `.tour.md`, so the agent never hand-writes fences for a change tour.
- Free-form tours (codebase onboarding, "how X works") have no Ledger. They use the §8.2 fence format with the same budgets, minus the lane bounds.
- That case is where model quality matters most. It is labelled "narrative, unverified" in the header.

**Fixing a tour by hand is all keystrokes on items, with no Markdown editing required:**

| Action | Key | Stored as |
|---|---|---|
| move an item or chapter up or down (within bounds for change tours) | `⌥↑` / `⌥↓` | order key change |
| delete a note | `⌫` on the note | struct op |
| edit a note | just type (Prose item) | owned block edit |
| add an excerpt here | `a` then a path/symbol picker, or drag a selection from any editor into the doc | insert op, `Source=Hand` |
| promote a unit | `!` | Lens override, with the reason prompt optional |
| hide all prose / reset order | `p` / `R` | view state / drop order overrides |

- All of these are undoable. The `.tour.md` re-renders minimally (§9).
- **Quality feedback loop (later):** record which notes the human deleted or edited and which reorders they reverted. That is a free, honest signal for prompt tuning, and it can be fed back into the authoring skill.

**Why this was hard in Zed** (from the source, §2.1):
- Order is lexicographic by `PathKey`, and one buffer sits at one key (`path_key.rs:18-59`, `404-425`). An author's data-flow order, or the same file at two points in the narrative, needs fake keys, and those still can't interleave two buffers' excerpts.
- Prose can only exist as display-map blocks (`block_map.rs:377`). Those are not content: they can't be edited, undone or saved with the excerpts, and they are re-placed by anchor on every change.
- Overlapping or adjacent ranges are merged (`multi_buffer.rs:1841`), so authored windows don't survive.
- Excerpts can't change inside a transaction (`path_key.rs:386`), so "add a note + excerpt" can't be one undo step.
- Every change touches a 17.9k-line crate under 376 singleton call sites, in Rust with long builds.

### 8.4 Agent references

- **Sources:**
  - ACP `tool_call.locations{path,line}`.
  - `resource_link` content blocks.
  - `path:line(-line)` patterns in the agent's message text: a strict regex, plus a check that the file exists.
- **Clicking one** opens a `Citations` doc in the side surface. It holds one excerpt per cited range in *citation order*, with `Context=symbol` when tree-sitter knows the language and `Lines(3)` otherwise.
- **Several citations in one message** become one doc. Its title is the message's first line, and the prose between citations is *not* copied in (the transcript stays in the harness, doc 03).
- **"Keep"** exports it as a `.tour.md` with `Source=Citation` provenance, and that is the tour-authoring path for humans.
- **Excerpts are live and editable.** Fix the thing the agent pointed at, right there.

### 8.5 Search, diagnostics, references, call hierarchy

- Each is a `Results` doc owned by a `Query{Kind, Params}`.
- **Refresh reconciles by a stable key:**
  - search: `(path, match quote hash, ordinal)`
  - diagnostics: `(path, code, message hash)`
  - references: `(path, symbol)`

  Matching items keep identity, expansion and scroll. New items are inserted at their sort position. Vanished items show as `Gone` (dimmed) until the next refresh or `d` (fixes the stale lingering of Z4).
- **Sort:**
  - search: by path (here path order *is* the right default)
  - diagnostics: severity, then path
  - references: definition first, then same file, same package, tests last
  - call hierarchy: a nested `Group` per caller level (lazily expanded, query per level)
- **Merge** overlapping windows within a file (generator option).
- **Many small results: compact mode.** A doc above 200 items starts in compact mode: each excerpt collapsed to its focus line plus the header, the master/detail feel of VS Code peek and Zed#5117, inside the same structure. `⏎` expands one item, and `⇧⏎` expands all.
- **Re-run triggers:** diagnostics on publish (debounced 300 ms). Search and references on demand, plus a "results may be stale" dot when buffers in the doc changed since the run. Never auto-rerun while the caret is inside the doc (that caused Zed's dirty-buffer skipping).

### 8.6 The block document (testing the hypothesis hardest)

The block doc (kaagaz loop) is a `Notes` doc: Prose, Heading and Widget items (diagram, question card), with live excerpts where code is discussed.

**Where it fits:**
- one item tree, ordering, ids, provenance, persistence format, scroll and navigation;
- excerpts embed with the same semantics;
- comments anchor to `DocPos` exactly like file comments.

**Where it strains, and the resolution:**

| Strain | Resolution |
|---|---|
| Agents co-edit owned content through *proposals* (block patches with an accept queue); excerpts are edited through buffer Txs | edit routing by item kind: owned → doc patch pipeline; excerpt → buffer Tx with the agent's actor id. Both appear in the same composite undo group if issued together |
| Prose flows: a selection across three paragraphs plus an excerpt is a normal prose gesture | prose-to-prose selection *is* continuous (owned blocks share the doc's coordinate run); it stops being editable only when it crosses an excerpt or widget |
| Markdown structure (lists, nested quotes) inside prose | stays inside one Prose item's own little markdown; item granularity = paragraph-ish block (ProseMirror's block level), not inline |
| Diagrams and question cards have state, not text | Widget items with typed props; their changes are doc structural ops |
| A doc's saved form must stay pleasant Markdown | the same `.md` format, with fences for non-prose items |

**Conclusion:** one structure with per-profile policies. Forcing them into one *behaviour* would lose either review completeness (I7) or prose fluidity. The common core is roughly 70% of the code: tree, ids, order, list rendering, scroll anchoring, excerpt windows, persistence, navigation, comments.

---

## 9. Persistence

**One format: Markdown, with fenced items and `{#id}` attributes.** Files:
- `*.tour.md` for tours and kept results or citations;
- `*.doc.md` for block docs.

The default location is `.doctalk/tours/` and `.doctalk/docs/`, committed to git so others on the project can open them.

**Mapping:**

| Item | Markdown |
|---|---|
| Heading / Group | `#`..`###` heading with `{#id}`. A group's extent runs to the next heading of the same or higher level (chapters, lanes) |
| Prose | paragraphs (owned text verbatim) |
| Excerpt | ` ```code {#id} ` fence: agent fields + `# stamped` line (§8.2) + optional `collapsed: true`, `focus: 1300-1342` |
| Widget | ` ```question {#id} ` (YAML: prompt, options, answer), ` ```diagram {#id} lang=d2 `, etc. |
| Provenance | `by: agent:<session>` / `query: refs cache.Key` on the fence; omitted for human hand-written items |

**Durable anchors across machines:**
- The stamp holds `blob: git:<id>` (the git blob of the file version the range was stamped on). Another person's editor resolves it through the 01 ladder:
  1. hash equal → **Exact**;
  2. `git cat-file` that blob, diff it against the current file, and map → **Mapped**;
  3. `symbol` lookup, then `quote sha` plus the `first:` line fuzzy search → **Fuzzy** (asks before committing);
  4. otherwise **Orphaned**, showing `first:` and the path.
- **Uncommitted blobs:** if the stamped blob isn't in git, as with a tour over working-tree changes, step 2 fails on another machine and step 3 carries the load. The editor warns on share ("3 excerpts reference uncommitted text").
- Not persisted in the doc: review state (Ledger store), scroll and expansion state beyond `collapsed` (per-user view state in app data, keyed by doc id + item id).
- **Diff-friendliness rule:** re-stamping only touches the `# stamped` line of a block whose resolution changed. Item order changes move whole fenced blocks, which git shows as moves.

---

## 10. Language features, syntax and performance

### 10.1 Language features inside excerpts

- The LSP always sees the real, whole file, because an excerpt is a window onto the real buffer. Requests use `(buffer, Off)` → UTF-16 via 01's summaries, with no excerpt-relative maths. The owner's old `offsetPointForLineRange` and Zed's `range_to_buffer_ranges` both go away.
- **LSP is click-to-enable.** In a doc with LSP off:
  - go-to-definition falls back to tree-sitter plus workspace symbol search (ctags-like index);
  - hover shows the enclosing symbol signature from tree-sitter.
- **When LSP is on,** open `didOpen` only for buffers with items in the viewport ± 1 screen (Zed's visible-buffers rule), with idle eviction after 60 s. A doc with 500 files must never open 500 LSP documents.
- **Diagnostics in excerpts** are buffer markers. They render in excerpts automatically and never create items unless the doc is a diagnostics `Results` doc.
- **Find inside a doc** (`⌘F`) searches the item windows plus owned blocks, in doc order. The match count comes from per-item counts summed through the item sum-tree. That is the notebook prefix-sum idea, kept in the tree summary.
- **Rename** from inside an excerpt is a normal LSP rename: a multi-buffer `DocTx`, one composite undo group.

### 10.2 Syntax highlighting with partial context

- An excerpt's buffer is fully loaded and parsed: tree-sitter on the whole file, one parse per buffer shared by every window. Correct context is free; there is no "parse just the slice" mode. Excerpt-local parsing gives wrong highlights at the edges (an unclosed string or comment), and loading the buffer is needed for editing anyway.
- **Pinned and Diff base text** come from a `diffbase` snapshot. Its parse is cached by blob hash and shared across items and docs.
- **Unresolved items** (not yet loaded) render as plain text from the stamped `first:` line plus a `HeightHint` skeleton until they resolve (≤ 1 frame for files under 1 MB from the page cache).
- **Very large files (> 10 MB):** parse in the background; the excerpt is plain until it is ready. This is the same rule as the file view.

### 10.3 Data structures and targets

| Structure | Holds | Op costs |
|---|---|---|
| `composite.Tree` (sumtree, pre-order flattened) | items with order key, depth, kind, state, height hint | seek by row, y, order key or index: O(log n). Insert or move: O(log n). Collapse: O(log n) via subtree size |
| `id → orderKey` map | identity | O(1) |
| buffer marker layer `Excerpt` | window and focus markers, `Data=(doc,item)` | per buffer edit O(log m + k). Affected items are found in the same query, so only they are invalidated |
| per-item row map cache | Diff interleave, wrap rows | rebuilt for affected items only |
| `BufferRef` table | path → lazily loaded buffer, refcount by item | load when within ±2 screens; unload with no visible items and not dirty after 5 min idle |

Targets (Apple M-series; to be checked in the build):

| Scenario | Target |
|---|---|
| Build a 5,000-excerpt / 500-buffer doc from a hit list (files cached) | < 150 ms to first paint (first screen resolved, rest from hints) |
| Scroll frame with mixed items | p99 < 4 ms |
| Keystroke in an excerpt → paint (3 other docs show the same range) | p99 < 8 ms |
| Agent edits 200 hunks in a buffer with 300 items over it | < 5 ms of item invalidation |
| Refresh-reconcile of 10,000 query hits | < 50 ms, off the UI thread |
| Memory per unresolved item | < 400 B (excluding the buffer) |
| Open a 1,000-unit review doc | < 300 ms (Ledger build excluded) |

---

## 11. Go interface sketches (signatures only)

```go
package composite

type ItemID uint64
type OrderKey string // fractional index
type Kind uint8      // Excerpt, Prose, Heading, Widget, Group
type Profile uint8   // Review, Tour, Results, Citations, Notes
type Mode uint8      // Live, Pinned, Diff
type ExcerptState uint8 // Unresolved, Live, Changed, Deleted, Orphaned
type Quality uint8   // Exact, Mapped, Fuzzy, Orphaned

type Provenance struct {
	Actor   buffer.ActorID
	Source  Source // Hand, Tour, Ledger, Query, Citation, Peek
	Query   *QueryRef
	Turn    buffer.TurnID
	Created time.Time
}

type ContextPolicy struct {
	Kind  ContextKind // Lines, Node, Symbol, File
	Lines int
	Node  string
}

type Excerpt struct {
	Buffer   BufferRef
	Window   [2]marker.ID
	Focus    [][2]marker.ID
	Context  ContextPolicy
	Mode     Mode
	Base     diffbase.BaseRef // Mode==Diff
	PinRev   buffer.Rev       // Mode==Pinned
	Symbol   string
	Durable  anchorstore.Persisted
	State    ExcerptState
	Quality  Quality
	Height   HeightHint
}

type Item struct {
	ID        ItemID
	Order     OrderKey
	Parent    ItemID
	Kind      Kind
	Excerpt   *Excerpt
	Block     *Block  // Prose/Heading: owned buffer; Widget: typed props
	Group     *Group  // title, lane, chapter
	Prov      Provenance
	Collapsed bool
}

type DocPos struct {
	Item ItemID
	Off  int
}

type DocStamp struct {
	Item ItemID
	Rev  buffer.Rev
	Off  int
	Bias sumtree.Bias
}

type Resolution struct {
	Pos    DocPos
	Status ResolveStatus // Live, Gone, Moved
	Reason string
}

type Snapshot struct{ /* sumtree.Tree[itemEntry,itemSummary]; immutable */ }

func (s *Snapshot) Item(id ItemID) (Item, bool)
func (s *Snapshot) Children(id ItemID) iter.Seq[Item]
func (s *Snapshot) Walk(from ItemID, dir Dir, filter KindMask) iter.Seq[Item]
func (s *Snapshot) AtY(y float64) (ItemID, float64)       // item + offset within
func (s *Snapshot) Compare(a, b DocPos) int
func (s *Snapshot) Resolve(p DocStamp) Resolution
func (s *Snapshot) Enumerate() iter.Seq[ItemID]            // pre-order, includes collapsed
func (s *Snapshot) Counts(id ItemID) Counts                // subtree counts by kind and state

type StructOp interface{ isStructOp() } // Insert{Item, After}, Move{ID, After, Parent}, Delete{ID}, SetWindow{ID, Start, End}, SetMode, SetCollapsed...

type BufferTx struct {
	Buffer BufferRef
	Tx     buffer.Tx
}

type DocTx struct {
	Actor   buffer.ActorID
	Struct  []StructOp
	Buffers []BufferTx
	Owned   []BlockTx
	Group   buffer.GroupHint
	SelAfter *Selection
}

type Doc struct{ /* mu; cur atomic.Pointer[Snapshot]; profile; log; history; subs */ }

func New(p Profile, opts Options) *Doc
func (d *Doc) Snapshot() *Snapshot
func (d *Doc) Apply(tx DocTx) (DocResult, error) // all-or-nothing across buffers
func (d *Doc) Undo(actor buffer.ActorID, p buffer.ConflictPolicy) (DocResult, error)
func (d *Doc) Redo(actor buffer.ActorID, p buffer.ConflictPolicy) (DocResult, error)
func (d *Doc) Subscribe(s Subscriber) (cancel func())
func (d *Doc) SaveTouched(ctx context.Context) ([]SaveResult, error) // dirty buffers of this doc + doc file

type Selection struct {
	Ranges  []ItemRange // each within one item
	Primary int
}

type ItemRange struct {
	Item ItemID
	R    selection.Range
}

type CompositeGroup struct {
	ID    uint64
	Actor buffer.ActorID
	Parts []GroupPart // {Target: BufferRef or DocSelf, Group buffer.GroupID}
}

// ---- generators (projection and query)
type Query interface {
	Key() string                                           // "refs:cache.Key"
	Run(ctx context.Context, ws Workspace) iter.Seq2[Hit, error]
}

type Hit struct {
	Path      string
	Focus     []ByteRange
	StableKey string
	Sort      []string
}

func Reconcile(s *Snapshot, owner QueryRef, hits []Hit, o MergeOptions) []StructOp // keeps identity
func ProjectReview(l *ledger.Ledger, o rank.Ordering, prev *Snapshot) []StructOp     // item ids from UnitIDs

// ---- window (shared by file tabs and composite items)
package window

type Window struct {
	Buffer *buffer.Buffer
	Range  *[2]marker.ID // nil = whole buffer (file tab)
	Mode   composite.Mode
	Base   diffbase.BaseRef
}

func (w *Window) Rows(snap *buffer.Snapshot) RowMap  // per-item local row map (Diff interleave)
func (w *Window) Clamp(off int) int
func (w *Window) Grow(lines int, edge Edge) composite.StructOp
func (w *Window) GrowToNode(tree *syntax.Tree) composite.StructOp

// ---- tour
package tour

type Diag struct {
	Block      string
	Code       string
	Msg        string
	Candidates []Candidate
}

func Parse(r io.Reader) (*File, []Diag)                             // lenient agent input
func Validate(f *File, ws Workspace) []Diag                         // exactly-one resolution per block
func Stamp(f *File, ws Workspace) (*File, []Diag)                   // writes # stamped lines
func Load(f *File, ws Workspace) (*composite.Doc, []Diag)           // resolution ladder
func Write(w io.Writer, d *composite.Snapshot) error                 // stable, minimal-diff output
func Coverage(d *composite.Snapshot, l *ledger.Ledger) (covered, uncovered []ledger.UnitID)

// change tours: deterministic skeleton + bounded narrative patch (§8.3)
type Budgets struct{ NoteWords, IntroWords, ExcerptsPerChapter, Chapters, TotalWords int }
type NarrativePatch struct {
	Notes    map[ledger.UnitID]string
	Order    map[ledger.Lane][]ledger.UnitID // must be a permutation within the lane
	Promote  map[ledger.UnitID]string        // reason; earlier lane only
	Chapters []Chapter                       // title + units from one Lens group
}
func Skeleton(l *ledger.Ledger, o rank.Ordering) *File                    // zero model input, complete
func ApplyNarrative(sk *File, p NarrativePatch, b Budgets) (*File, []Diag) // rejects on budget/bounds
```

---

## 12. Invariants to property-test

Run all of these against a naive model: a list of `(path, [start,end))` over `[]byte` files.

1. **Edit equivalence:** applying an edit through any excerpt gives the same buffer bytes as applying the same `buffer.Tx` directly.
2. **Window ⇔ log:** after random edits by three actors, every item's window equals its creation stamp mapped through the log with `NeverGrows`/`Collapse`, plus the view's own explicit extensions (extends 01 §5's marker equivalence).
3. **No cross-item edit:** no `DocTx` produced by any editing command changes bytes outside the windows of the items holding its selections.
4. **Atomicity:** for a `DocTx` over k buffers with one injected conflict, either all k buffers advance or none do.
5. **Composite undo:** undo then redo of a composite group restores every touched buffer to (pre-state + foreign edits mapped). Foreign groups are untouched (compare against the per-buffer selective undo oracle from 01).
6. **Order keys:** total order, insertion between any two adjacent keys always succeeds, keys round-trip through the `.md` file, and 10k random inserts keep key length O(log n) amortised.
7. **Resolve never lies:** `Resolve(stamp)` returns `Live` only if the item exists and the offset is inside its window; otherwise `Gone` or `Moved`. Never a clamped `Live`.
8. **Projection completeness:** for any Ledger and any sequence of user ops in a Review doc, `atoms(Enumerate(doc)) ⊇ Ledger.Atoms()` (doc 02 I7).
9. **Reconcile idempotence:** `Reconcile(Reconcile(s, hits), hits)` yields no ops. Items with unchanged stable keys keep their ids, windows and collapse state.
10. **Persistence round trip:** `Load(Write(doc))` preserves items, order, ids and windows when files are unchanged (all `Exact`). With random disk edits, `Mapped` results equal the live marker positions from (2).
11. **Scroll anchor:** for random height changes to items other than the anchor item, the anchor's screen y is unchanged.
12. **Row map:** for a Diff item, the head lines in its row map, read in order, equal the window's text. Base rows equal the base hunks' deleted lines.
13. **Same range twice:** two items over the same bytes always render identical text after any edit.

---

## 13. Build order (each step small and verifiable)

| # | Step | Check |
|---|---|---|
| 1 | `window.Window` over a buffer (whole or ranged) in the file view; generic virtualised item list with one item | §5.3 measurement gate; invariant 1 |
| 2 | Headless `composite` model: item tree, order keys, ids, `StructOp`, snapshots | invariants 6, 7 |
| 3 | Composite view: Live excerpts + Prose items, calm headers, `+`/`-`/`z`, scroll anchoring, `n`/`⌘↓` navigation | invariants 2, 11, 13; manual zen review |
| 4 | **First useful release:** `Citations` docs from ACP locations and `path:line` in agent text; "Keep" writes `.tour.md` (no stamping yet) | dogfood on this repo for a week |
| 5 | Diff mode (per-item row map over diffbase) → `ProjectReview` → doc 02's review list | invariants 8, 12 |
| 6 | `DocTx`, multi-cursor across items, composite undo, `SaveTouched` | invariants 3, 4, 5 |
| 7 | Tour: `Skeleton` from the Ledger, `ApplyNarrative` with budgets and bounds, `p`/`R`, hand-fix keys; then `Parse`/`Validate`/`Stamp`/`Load`/`Write` and the coverage tail | invariant 10; property: any patch accepted by `ApplyNarrative` keeps lane order and I7; agent round-trip test (patch, diags, fixed patch, at most 2 rounds) |
| 8 | Query docs: search, diagnostics, references, call hierarchy; `Reconcile`; compact mode; peek items | invariant 9; 10k-hit perf |
| 9 | Notes profile: Widget items (question card, diagram), the kaagaz block-patch pipeline on owned items | — |
| 10 | Perf pass against the §10.3 table; lazy buffer resolution and eviction; LSP visible-buffer gating | benches in CI |

**Simplest useful first version (steps 1-4):** agent-cited ranges open as one scrollable stack of live, editable excerpts with symbol context, expandable in place, kept as a Markdown file. It is valuable on day one, because agents cite files constantly. It exercises the whole core (windows, items, anchoring, scroll, persistence) before the higher-stakes review projection lands on it in step 5.

---

## 14. The owner's earlier implementations

**The main attempt was a Zed clone (since deleted; not studied).** Per the owner:
- Tours were hard to patch into Zed's multibuffer.
- Rust build times and resource use were too heavy.
- A Zed extension written for it was very buggy, and the Rust could not be debugged.
- The model of the time struggled to author good tours.

The source-level reasons patching was hard are at the end of §8.3. The lessons drive three choices:
- Go, with a small composite layer that sits above the editor (§5.3);
- prose items as first-class content (§4.1);
- authoring quality treated as its own problem, with a deterministic skeleton (§8.3).

**The smaller, surviving attempt is an earlier prototype (June 2026).**

**What it did** (one change, June 2026; never touched again):
- Two design records: code tours as agent-authored documents, and a rich markdown editor (Milkdown + CodeMirror, ` ```code-ref ` fences, `path=src/foo.ts#L10-L20`).
- A 252-line module regex-scanned the fences.
- The tour component rendered prose with a hand-rolled markdown subset via `{@html}`.
- **Each excerpt was its own full CodeMirror instance** (a 324-line component) over a *string slice* of the file's draft. Edits rebuilt the whole file with `replaceLineRange`, and `documentSync` re-diffed it.
- Anchors were raw line numbers. There were no diffs in tours and no agent-reference excerpts; references were a flat list.

**Where it went wrong:**

| Failure | Evidence | Fixed here by |
|---|---|---|
| Excerpts were copies keyed by line numbers, not views. An edit above a window from another view silently shifted the shown lines | `visibleWindow` adjusts only for its own edits; its own sample tour already pointed at the wrong lines | marker windows (§4.3), durable stamps (§9) |
| Outside updates replaced the whole CM doc, disturbing undo, selection and scroll | the editor component replaced the doc `{from:0,to:len}` | one buffer, many windows (§5.3) |
| O(file) work per keystroke per excerpt; N full editors per tour | `replaceLineRange` + whole-file diff | buffer Tx + per-item invalidation (§10.3) |
| Clamping with no stale state | out-of-range lines silently clamped | explicit states (§6.4) |
| The tour bypassed the rich editor: prose not editable once a file had a code-ref | the page that hosted the tour | owned Prose items are editable (§4.4) |
| Never used for real work; the effort moved elsewhere | no follow-up commits | step 4 ships something used daily |

**Worth keeping:**
- Tours as plain Markdown that any agent can write with file tools.
- The short `path=…#Lx-Ly` input form.
- One shared document per file with one dirty, save and conflict path.
- Gutter numbers that match the file.
- His later buffer-diff code (decorations over one shared document, positions mapped through changes) had the right instinct.
- His notes on Zed's architecture already described the correct target. The implementation diverged from them.

---

## 15. What I rejected (one line each)

- **Flat composite text (Zed):** can't host widgets; forces global diff transforms and singleton special-casing; its spanning-edit semantics lose data.
- **A list of independent editors (VS Code multi-diff, the prototype's excerpt component):** no cross-item multi-cursor, find or undo, and N editor instances. We keep its scroll-layout ideas only.
- **Path-sorted order:** buries decisions (doc 02 framing) and can't express narrative.
- **Auto-merging overlapping excerpts everywhere:** destroys authored structure. Kept as a generator option.
- **Line-number anchors (CodeTour, the old tour):** drift with no repair.
- **Excerpt-local parsing:** wrong highlights at edges; the buffer is loaded anyway.
- **Opening a tab per navigation result:** the #1 user complaint about Zed. Replaced with peek items and in-place zoom.
- **Saving every dirty buffer from any multibuffer:** too wide a blast radius.

---

## 16. Open questions for the owner

1. **Ctrl-Z in a file tab** for an edit made as part of a multi-file doc edit: undo just this file's part (my default) or the whole group?
2. **Cross-item selection:** copy-only (my default), or should typing over it be allowed per item like multi-cursor? It's convenient but surprising.
3. **Where do tours and docs live:** `.doctalk/tours/` committed to the repo (shareable, my default), or outside the repo per user?
4. **Review doc reordering:** may the reviewer drag units within a lane (stored as a Lens override), or is the Lens order final?
5. **Does the harness's agent prompt include the tour format** (§8.2), so agents author tours unprompted at the end of big turns? Or only on request?
6. **Height cap per excerpt** (40 rows default, with an inner fold): fine, or do you want full-height excerpts always?
7. **Tour budgets** (40 words per note, 7 excerpts per chapter, 400 words total): are these about right for "minimal words", and should cross-lane reorders ever be allowed, for example to put a test right after its subject?
8. **Fyne specifics:** can Fyne's scroll container accept externally driven scrollTop at frame rate for anchoring, or do we need our own scroller widget? (Probably our own. To verify in build step 1.)

## 17. What I could not determine

- **JetBrains** approaches (Find Usages preview, multi-file diff) were not researched. Neither were Cursor's or Claude Code's 2026 walkthrough features. Codemaps (https://cognition.com/blog/codemaps) does not say how it anchors code.
- **Zed's rationale for removing `ExcerptId`/`Locator`** (they are absent in this checkout). I saw the result, not the discussion. Likewise the reasoning behind making the multibuffer-only agent review the default (zed#49856; the reasoning was in a screenshot).
- **Whether Zed's perf issue zed#52410** is the multibuffer or WSL remote. A later tester couldn't reproduce it.
- **No user reports found on Zed's cross-buffer undo** behaviour (Z7 comes from code reading only). Treat its user impact as unverified.
- **All §10.3 numbers** are targets, not measurements. Fyne's ability to hit 4 ms frames with mixed items is unverified.
- **Fractional-index key growth** under adversarial agent insertions ("always insert after the same item") needs the invariant-6 test to confirm the O(log n) claim; rebalancing on save may be needed.

## Requirements added 2026-11-20 (Piyush, via the lead; R40)
- Consumers of the one mechanism: tours (note 13), project search results (grouped per R41),
  references from an agent's message, and the review view.
- Each code excerpt is a full view into the real buffer, not a reduced widget: expand context in
  place, cmd-click / go to definition, comments, selection, undo; edits change the file. Every
  editor command that makes sense on a range works inside an excerpt.
- Following a reference from inside a multibuffer must not lose the reader's place.
- First milestone: excerpts from two or more files in one view, each a full view into its real
  buffer (edit, undo, comment, expand context), provable in the no-display rig.
- Zed is a reference for behaviour only; never copy from refs/zed (GPL).

## Plan, 2026-11-21, revised after review (wins over §4-§13 where they differ)

Revised the same day after a non-author review (Opus and a second model: "build with changes") and
Piyush's answers in R47. The changes from the first version: undo goes through `OwnEdit`; review
keeps its own `Snapshot` and wraps a builder; buffer lifetime is spelled out; one rebind function
over an exported comments API; consecutive same-file items are clipped; expansion no longer
reads as drift; following a reference opens a second view or swaps (no peek); folding is in scope.
Amended the same day after the scoped Fable review: undo in an excerpt previews first and does
nothing unless the group is wholly inside its window (§4, step 4); a live Deleted focus only flags
the header, and rebind runs only after Release/reacquire (§1, step 7).

Most of a multibuffer is already built and reviewed, for the review pane (note 12 Revision
R1-R8, view DECISIONS L1-L13):
- `view.List` hosts one windowed, embedded `Editor` per excerpt on the file's own `Document`, so
  each excerpt has the file's buffer, history, save state and comments.
- `view/composite.Excerpt` is focus markers plus two context counts.
- Carets cross items. Boxes and gutter marks are told which item asks.
- `List.PaintedItems` reports what a frame showed.

What is missing is an API, not a mechanism: only `ui/reviewcomp` can build one today. The plan
lifts that code into a builder every consumer calls, and adds what the requirements name and the
pane lacks: expand and fold in place, gone and rebind, undo that keeps the window right, and a
place that survives following a reference.

### 1. Data model

**Excerpt** (unchanged from note 12 R1): a buffer, focus markers (`composite.focus`,
`NeverGrows`, `Collapse`; one per hit or part) and `Before`/`After` line counts. Shown lines are
derived per revision. There is no window marker, so nobody's edit can widen a window (B1).

How ranges change:
- **Grow or shrink.** Only the reader changes the counts: his own edits and undos (L3, §4),
  expand, shrink and zoom. Foreign text at an edge stays out. Foreign text inside pushes context
  out and never grows the item (I2').
- **Overlap.** The model never merges. A consumer that wants hits merged puts them in one
  excerpt's focus list (search: hits of one file whose windows meet). At render, an item whose
  *immediately preceding* Code item is on the same buffer shows only lines after that item's last
  shown line. This is computed in `window()` each snapshot, never stored, so counts and markers
  are untouched. When the two runs meet, the separator row goes. If the clip leaves no line, the
  item shows one row, "shown above", whose focus is still highlighted in the item above.
  Non-consecutive copies (a tour quoting one function twice, far apart) are not clipped.
- **Vanish.** Never silently. In a live buffer, a focus that becomes `Deleted` only flags the
  item header ("text deleted", the bind-time quote kept); the window stays at the collapse point
  and no rebind runs. Rebind runs only after Release and reacquire (below); if that fails, the
  state is `Gone(reason)`. The item stays, dim, with the quote kept at bind time. A deleted file
  is `Gone(file-deleted)`, read-only, with its last text.
- **Fold** (R47.6): the person may collapse any item to its header with one key or a tap. That is
  view state, kept per item key, and never set by the editor.

**Item:** `{ID, Key, Kind: Head | Code | Prose}`, in an ordered slice the consumer hands over
whole. `ID` comes from the consumer's `Key` through `composite.IDs` (exists), so a rebuild keeps
identity, counts, folds and scroll.

| Consumer | Key |
|---|---|
| Review | ContentID slot (exists) |
| Search | path + hit quote hash + ordinal |
| References | message id + citation index |
| Tours | block id |

**Identity across reloads and rebind.** A disk reload is a refined Tx
(`text/buffer/refine.go`), so focus markers follow it like any edit. Two cases lose them: a
refine past its limits collapses the focus, and a released buffer drops its markers.
- **Live buffer (amended after the scoped Fable review, 2026-11-21).** A collapsed (`Deleted`)
  focus only flags the header: "text deleted", quote kept, window at the collapse point. No
  `Place` runs. Why: `Place` on a live Deleted focus can re-bind it to another copy of the quote,
  so the item silently shows different code under the old label.
- **Released, then reacquired.** Only here does `rebind(x)` run: `comments.Place` per excerpt
  span, against one whole-line anchor per span, accepted only if the quote was unique in the file
  at bind time and is unique now; then re-add markers. Otherwise
  `Gone(quote-not-found | quote-ambiguous | text-deleted)`, with the quote.
- The anchor is stamped at bind time with `comments.MakeAnchor` over the span's whole lines, so it
  has quote, Prefix and Suffix, plus a flag "unique at bind time".
- Stream B owns `comments/` and must export these two (R40(b): no second mechanism):

```go
func MakeAnchor(text rope.Rope, start, end, maxQuote int) Anchor               // today makeAnchor
func Place(text, textHash string, a Anchor, saved *SavedPos) (start, end int, reason string, ok bool) // today place, over a *Comment
```

**Binding** a consumer's range (bytes or lines of the disk text) to a dirty buffer uses note 12
R2's map: disk text, then a line diff into the buffer. Review keeps its own extra check on top
(`Part.New` equals the disk bytes).

### 2. Buffer lifetime

- `Buffers` gets a second method, `Release(path)`. The workspace refcounts a `Document`: a file
  tab is one holder and each multibuffer with an item on the file is one more.
- **Loading** is generic, not review's: `Acquire` returns `errLoading` and calls the
  multibuffer's `Rebuild` hook once the read lands. Today this hook clears `w.rv.code.doc`.
- **Closing a file tab** drops only the tab's hold. The excerpts keep working on the same
  Document, and their header shows the dirty dot with a Save cell. Releasing the last holder of
  a dirty Document follows the same rule as closing a dirty tab; there is one rule, not a second.
- **Cap:** at most 64 files are held live per multibuffer (today's `MaxFiles`). Items of further
  files are read-only copies from a disk read, headed "not live · Open". A copy becomes live when
  it is scrolled within two screens and a clean file outside two screens can be released (LRU).
- **Editors:** `List.scrollTo` builds an editor for every item it crosses. It must cross items
  on their estimated heights and materialise only those in view ±1 screen. Step 2 benchmarks it.

### 3. Rendering: one List, N windowed editors (the Editor split is retired)

- `List` owns the scroll position `(item, row, dy)`, focus, the input-method client and the
  header rows.
- Each materialised Code item is an embedded windowed `Editor` (LRU 64).
- Every command a file tab has works in an excerpt by construction: selection, multi-cursor,
  input method, comments, and cmd-click once it exists. Find in a file is not built yet; when it
  is, it is the focused excerpt's find.
- The file tab paints through the same `Editor.Frame`.
- Prose items (tours) are a Code item over an owned, locked `Document` with wrap on, as `Flow`
  already does for boxes. There is no third text path.

This closes L1's **Doubt**. The split would buy only a selection across items, which §4 gets at
the List.

### 4. Caret, selection, commands and undo

**Crossing.** Up or Down at a window edge crosses to the next Code item (exists,
`List.cross`). Left at the window start and Right at its end will do the same (new). Headers are
skipped. A press or tap on any item focuses it.

**No edit crosses an item.** `inWindow` already refuses Backspace at the window start and
Delete at its end. Kept.

**Span** (after the milestone). The List holds `span{anchor, head DocPos}`. Each editor in
between gets a paint-only range. It is copy-only, with a `path:L1-L2` locator per piece; edits
are refused with "selection spans N items: copy only". Multi-cursor across items is not planned.

**Undo: superseded by R51 and R52 (2026-11-21).** cmd-Z in a multibuffer undoes the person's
latest edit among its files (highest `history.GroupInfo.Seq`), through that file's history. In
sight: one press. Out of sight: the first press goes there (scroll, grow an excerpt a little,
or enter the file) and highlights the range; the second undoes. No note, no flash. Built as
`view.List.undo`, `ui/mbuf` DECISIONS 42-46. The text below is step 4 as first built.

**Undo** (default, open question 1). There is one history per buffer, the `Document.Hist` the
file tab holds. cmd-Z in an excerpt is that buffer's human undo, and redo likewise, so a file tab
and an excerpt see one stack.
- **Preview first (amended after the scoped Fable review, 2026-11-21).** cmd-Z (or redo) in an
  excerpt first previews the top group of that buffer's human stack. If the group's changes are
  not wholly inside this excerpt's shown window, nothing is undone: the header shows "last change
  at line N · Open" (Open goes to the file tab at line N). There is no partly-mapped undo and no
  growth. Why: undoing onto text the reader cannot see, then one keystroke, clears the redo stack
  and the change is lost unseen.
- **History API needed (stream B owns `text/history`; named here, not built here).**
  `Preview(id)` refuses redo groups today (`undoable` rejects `KindUndo`). Step 4 needs
  `func (h *History) PreviewTop(actor buffer.ActorID, redo bool) (GroupID, Preview, error)`:
  the group `Undo`/`Redo(actor, …)` would revert next and what it would do now, for either stack.
- **Window counts.** An undo or redo issued in this excerpt, and wholly inside its window, is an
  own edit: it goes through `OwnEdit` as typing does (L3) and moves the counts. Only undo issued
  in that excerpt does. Undo or redo from the file tab or from a sibling excerpt on the same
  buffer is foreign to this excerpt and mapped like any foreign edit (it never grows it).
- **Refusal.** An undo can be refused: if an agent's edit overlaps the group since, the history
  returns a conflict (`AllOrNothing`). The notice says so ("the agent changed these lines; not
  undone"), and nothing changes.

### 5. Comments, marks and "seen"

**Comments and marks.** The mechanism is unchanged (R33, L10, L11, R47.7):
- `boxesOf` and `marksOf` are told which item asks.
- **Which copy gets the box.** `Snapshot.Home`'s rule moves verbatim: the excerpt whose change
  is nearest the range, the first if two are as near. For consumers without changes, "nearest"
  is measured from the focus. The default is a box under one copy only (open question 2).
- **Marks** show in every item that shows the line.
- **The comment button** appears in the gutter on pointer-over, as in a file tab.
- **Opening a box** keeps the pointer's row in place (`listHold`).

**Receipts and seen stay review's.** `reviewcomp.Seen`, `Receipt` and `compcheck` read
`List.PaintedItems` (generic) and map items to units through the builder's `ID(key)` and
`Focuses(key)`.
- **Expansion in review** (fixes `shown.holds`). Today `holds` calls an item drifted when
  `Before`/`After` differ from build time, so any expansion would block the mark. New rule:
  drift means the bytes the review read changed, judged by the byte check of the built
  `pre`/`mids`/`post` around the focuses; the count comparison is dropped.
  - An own edit inside the built context still fails the byte check.
  - Expand, shrink, zoom and fold never drift.
  - `Unseen` already counts heads, focus lines and removed rows, not context lines (seen.go
    `Unseen`), so lines gained by expansion neither block nor count.
  - A folded item cannot be marked: its rows are not painted.

**Seen for other consumers.** Any consumer can read `Painted()`, so a tour can count "seen 7 of
9" (note 13 §4) without importing review code.

### 6. API

`ui/mbuf` imports `view`, `view/composite` and `comments`, and nothing of review. Review keeps
`reviewcomp.Source` and `*reviewcomp.Snapshot` as its `DisplaySource` (`ui/shown.go`
type-asserts it) and builds its items with an `mbuf.Builder`. Other consumers use `mbuf.MB`, a
`Source` made of the same Builder.

```go
type Buffers interface {
	Acquire(path string) (*view.Document, error) // errLoading until read; Rebuild hook fires then
	Release(path string)
}
type Entry struct {
	Key   string
	Head  *view.HeadRow // or
	Code  *Code         // or
	Prose string
}
type Code struct {
	Path          string
	Ranges        []Range // focus, in disk text: bytes, or lines (1-based, inclusive)
	Before, After int
	Locked        string
	Blocks        func(*buffer.Snapshot) []view.RowBlock // review's removed lines
	Decor         func(*buffer.Snapshot, int, int) []decor.Span
}

// Builder: what review wraps
func NewBuilder(bufs Buffers, book *comments.Book, rebuild func()) *Builder
func (b *Builder) Build(es []Entry) []view.Item // reconcile by Key; binds, rebinds, clips
func (b *Builder) ID(key string) (view.ItemID, bool)
func (b *Builder) Focuses(key string, snap *buffer.Snapshot) ([]composite.Focus, bool)
func (b *Builder) Home(path string, snap *buffer.Snapshot, first, last int) (view.ItemID, int, int, bool)
func (b *Builder) State(key string) (State, string) // Live | Changed | Gone(reason) | Copy
func (b *Builder) Expand(key string, above, below int) // negative shrinks; zoom = whole file, restore
func (b *Builder) Fold(key string, on bool)
func (b *Builder) Close()                           // releases every buffer

// MB: what tours, search and references use
func New(bufs Buffers, book *comments.Book) *MB
func (m *MB) Set(es []Entry)
func (m *MB) List() *view.List         // the view; a host places it (R27)
func (m *MB) Place() Place              // (key, stamped offset, dy)
func (m *MB) Restore(p Place) bool      // false if the item left; then nearest (note 12 §3.3)
func (m *MB) Painted() []view.PaintedItem
```

How each consumer builds its entries:

| Consumer | Entries |
|---|---|
| Review | `reviewcomp` builds Entries from `reviewdoc` and adds its header rows and its checks |
| Search | one Head per R41 group, with its count; then one Code per file, with merged hits |
| Agent references | a `path:line` list, in citation order |
| Tours | note 13 blocks, in order |

**Following a reference** (R47.2). Cmd-click or go-to-definition opens the target in a second
view beside the multibuffer when two views fit. Otherwise the current view swaps to the file,
with `Place()` pushed on the back stack; back calls `Restore`, which lands on the exact item,
byte and dy. No peek.

**No hover, no keyboard needed.** Every action is a header cell or a gutter target: Expand
above, Expand below, Zoom, Fold, Open, Save.

### 7. First milestone: two files, edit, undo, comment, expand (scenario rig, no display)

Each step is one builder and one commit, with its proof in the lowest layer that can show it
(R30).

| # | Step | Proves |
|---|---|---|
| 1 | Move excerpt binding, `window`, `decor` and `Home` (rule verbatim) out of `reviewcomp` into `mbuf.Builder`; `reviewcomp.Source` wraps it | No behaviour change: the existing review tests pass, and `code-view.txt` frames are byte-identical |
| 2 | `MB.Set`, reconcile by key; `Release` refcount and generic loading; `scrollTo` crosses on estimates; rig verb `mb-open path:L-L ...` | Two files in one scroll; a second `Set` keeps IDs and the anchor row (scenario). Benchmark: 500 excerpts over 200 files, jumping to the last item creates at most the editors in view ±1 screen, frame p99 < 8 ms |
| 3 | Edits from three sides; consecutive same-file clipping | Typing in excerpt A shows in A's file tab. A plain process writes file B above B's excerpt and at its edge: the excerpt follows, and the edge text stays out (scenario). I2' holds under random three-actor edits; clipping is a function of the snapshot (layer A) |
| 4 | §4's undo rules (preview first; needs B's `History.PreviewTop`); Left and Right crossing | cmd-Z in A, then redo in A's file tab, use one stack; A's counts follow only A's own undo, and the file-tab redo is foreign to A. An undo whose group is not wholly inside A's window does nothing and shows "last change at line N · Open". An agent-overlapped undo is refused with its notice (scenario) |
| 5 | Comments | The gutter button in B comments; the box goes under the range in one item; the mark shows in the file tab too (scenario) |
| 6 | Expand, shrink, zoom and fold via header cells; the `holds` rule | Counts change and markers do not. The reader's row holds. In review, an expanded item is still markable and an own edit in the built context still drifts (layer A + scenario) |
| 7 | `rebind` (after B exports `MakeAnchor` and `Place`) | In a live buffer, deleting B's focus on disk (or a rewrite past the refine limits) only flags the header "text deleted" with the quote, and the window stays at the collapse point; a second copy of the quote elsewhere is never picked up. Release then reacquire rebinds by the whole-line anchor if unique at bind time and now, else `Gone` with the quote (scenario + layer A) |

The milestone is done when steps 1-7 are green and a reviewer who did not build them has
attacked steps 3, 4 and 7, the three that touch other people's text.

### 8. Complexity budget (R42)

**No new RISK.md row.** Nothing in `ui/mbuf` can lose text or hold a promise:
- a failed bind or rebind shows as `Gone`;
- an undo goes through the existing history;
- save is row 2's, unchanged.

Row 9 (review seen and marks) keeps its promise and loses lines: the excerpt code leaves
`reviewcomp` for `mbuf`, and `holds` loses its count rule. The two places that touch other
people's text and need the step-3/4/7 attack are `rebind` and undo-through-`OwnEdit`.

**Removed, or never written:**
- `reviewcomp`: `excerpt.window`, `excerpt.decor`, the disk-to-buffer map in `bind`,
  `fileText.toBuffer`, `Snapshot.Home` and `liveAt`, which become `Builder` calls.
- `ui/codeview.go`: `wsBuffers`' review-only loading hook, `excerptOf` and `rangeLines`.
- These move once, so tours, search and references do not each grow a copy. The owner's June
  attempt died of exactly that copy.
- Note 12 §3's Editor split (a scripted rewrite of 21,000 lines) and its I5-I7 gates.
- From this note:
  - §4.1's item sum-tree and `Group` nesting, and §4.2's fractional order keys: the consumer
    hands an ordered slice.
  - §5.3's second measurement gate.
  - §6.3's `DocTx` and composite undo groups.
  - §7.4's peek items (R47.2).
  - §11's `composite.Doc` sketch.

### 9. Rejected

| Option | Why not |
|---|---|
| The Editor split (note 12 §3) | It buys only cross-item selection, which a List-held span gives for paint and copy; it is a 21,000-line rewrite |
| A window marker pair (§4.3) | A coarse agent write turns every window into the whole file (note 12 B1) |
| Growing an item to show an undo outside it | It moves the reader's text under him for a change he cannot see. A notice with Open instead |
| A multibuffer undo stack across files (§6.3) | Two histories of one edit (file tab and doc) disagree the first time either is used alone |
| Replacing `reviewcomp.Snapshot` with a generic one | `shown.go`, `Seen` and `Receipt` are typed on it; a builder it wraps moves less |
| Auto-merging items (Zed) | It destroys authored order and identity. Clipping consecutive copies is display only |
| Peek items (§7.4) | R47.2 |

### 10. Open questions for the owner (defaults chosen; building goes ahead on them)

1. **cmd-Z in a multibuffer.** The default undoes in the focused excerpt's file, on the same stack
   as the file tab. The alternative is to undo the last edit made anywhere in this multibuffer.
2. **A commented range shown by two non-consecutive excerpts.** The default puts the box under
   one copy only (by `Home`'s rule); marks show in both. The alternative is a box under both.
