# 01: Text buffer, revisions, anchors, undo (design study)

Status: proposal, 2026-11-18. Scope: the text engine under the code editor (no rendering, no toolkit).

## Summary (TL;DR)

1. **Storage:** write a new persistent **B+tree sum-tree** (Go generics) and build the rope on it. Leaves hold immutable `string` chunks of 128–256 bytes, each with a compact 16-byte summary. The same tree later backs markers, diff hunks and the block document. Do not evolve the existing AVL rope; keep its tests and its summary maths.
2. **Coordinates:** the UTF-8 **byte offset** is the only stored unit. Line/col, UTF-16 (LSP) and rune positions come from summaries in O(log n). Graphemes are computed locally with a segmenter.
3. **Concurrency:** one **central authority with a linear revision log**. Every edit is a `Tx{Actor, Base Rev, ChangeSet}`. A stale patch (agent at an old rev) is *rebased* through the log: one-sided OT, with a single transformer, so the TP2 puzzle cannot arise. Overlap is a **conflict, never a silent merge**. No CRDT.
4. **Anchors:** there are two kinds. *Stamped positions* `(rev, offset, bias)` are mapped through the log on demand, for anything off-thread. *Markers* sit in a gap-encoded interval sum-tree that is updated per edit in O(log m + k), for decorations and comments.
5. **Undo:** each actor gets its own linear undo stack of groups. Undo is **selective**: the inverse of a group is mapped through every later edit, as CodeMirror's history does for foreign changes. An agent turn is one group, so "Undo agent turn" is one operation. When the human edited inside agent text, that is a reported conflict.
6. **Diff bases** are pinned snapshots: git HEAD, turn start, or last save. The display updates from the exact composed log, and a background line diff canonicalises it. Zed's trick gives an "agent-only" view: non-overlapping human edits are folded into the review base.
7. **Durable comments** persist the range, quote, context and *blob hash* of the text they were made on. On reopen they are re-anchored exactly, by diffing the stored or git blob against disk and mapping through that ChangeSet. Fuzzy quote search is the fallback, and an orphan state the last resort.
8. **Line endings are stored raw**, byte-exact with disk and git, because agents read and write disk bytes. Only `\n` breaks lines, matching tree-sitter, and `\r\n` is never split. Internal text is UTF-8 only; anything else is transcoded on load, or opened read-only.
9. **Hooks:** each Tx emits `Event{Before, After *Snapshot, Changes, InputEdits}`. Snapshots cost O(1), so tree-sitter, LSP (UTF-16 deltas), diff and search all subscribe without the buffer knowing them.
10. **Build order:** sumtree, then rope, ChangeSet laws, buffer+log, markers, history, rebase, diff, persistence, then hooks. Each step is property-tested against a naive `[]byte` model before the next one starts.

Licence note: Zed is GPL-3.0/AGPL. Its ideas are described below, and **no Zed code may be transcribed**. Helix is MPL-2.0 (file-level copyleft), so learn from it but don't copy files. CodeMirror (MIT), xi (Apache-2.0), VS Code (MIT) and golang/tools (BSD) are permissive; even so, attribute any algorithm ported closely.

---

## 1. Sources read

All paths are relative to `refs/`. Line numbers are from the shallow clones as of 2026-11-18.

| Ref | Files read (main) |
|---|---|
| Zed | `zed-industries_zed/crates/rope/src/{rope.rs,chunk.rs}`, `crates/sum_tree/src/sum_tree.rs`, `crates/text/src/{text.rs,anchor.rs,locator.rs,undo_map.rs,selection.rs}`, `crates/clock/src/clock.rs`, `crates/language/src/{buffer.rs,syntax_map.rs,diagnostic_set.rs}`, `crates/action_log/src/action_log.rs`, `crates/acp_thread/src/acp_thread.rs` |
| Helix | `helix-editor_helix/helix-core/src/{transaction.rs,history.rs,selection.rs,line_ending.rs,syntax.rs}`, `helix-lsp/src/lib.rs` |
| CodeMirror | `codemirror_state/src/{text.ts,change.ts,rangeset.ts,selection.ts,state.ts}`, `codemirror_commands/src/history.ts` |
| xi | `xi-editor_xi-editor/docs/docs/{rope_science_0*.md,rope_science_1*.md,crdt.md,crdt-details.md}`, `rust/rope/src/{engine.rs,tree.rs,rope.rs}` |
| VS Code | `microsoft_vscode/src/vs/editor/common/model/{pieceTreeTextBuffer/*.ts,intervalTree.ts,editStack.ts}`, `src/vs/editor/common/model.ts` |
| Go | `golang_tools/internal/diff/{diff.go,merge.go}`, `go-text_typesetting/segmenter/segmenter.go`, an earlier prototype's rope |

---

## 2. How the references solve each concern

### 2.1 Text storage and summaries

| | Structure | Leaf | Summary per node | Notes |
|---|---|---|---|---|
| **Zed** | Generic B+tree `SumTree<T>` (`sum_tree/src/sum_tree.rs:213`), node fan-out `TREE_BASE`=6, so 6..12 (`:16-18`). The rope is `SumTree<Chunk>` | `Chunk` holds ≤128 bytes in an inline array, plus four `u128` bitmaps marking char starts, UTF-16 units, newlines and tabs (`rope/src/chunk.rs:13-33`). Counts are popcounts | `TextSummary`: len, chars, len_utf16, lines (Point), first/last line chars, last_line_len_utf16, longest_row (`rope/src/rope.rs:1280`) | Seeking by any `Dimension` uses the same cursor (`sum_tree.rs:95,122`). The tree is reused for fragments, undo map, diagnostics, syntax layers, excerpts |
| **Helix** | `ropey` (external crate, not in refs): a B-tree of chunks counting chars, lines and UTF-16 | n/a | chars, bytes, lines, utf16 | Positions are **char indices** everywhere (`transaction.rs:13-19`, where `Retain/Delete(usize)` count chars) |
| **CodeMirror** | `Text`: a tree of **arrays of line strings**, branch factor 32 (`text.ts:1-6`), with `TextLeaf`/`TextNode` (`:166,:251`) | ≤32 lines per leaf, line separators not stored | length (UTF-16 units, since JS), line count | Line-oriented, so line lookups are cheap. Positions are UTF-16 because JS strings are |
| **xi** | Generic B-tree `Node<N: NodeInfo>`, 4..8 children (`rust/rope/src/tree.rs:23-24`) | String leaf 511..1024 bytes (`rope.rs:34-35`) | Monoid "info" plus `Metric`s: base, lines, UTF-16 (`rope.rs:164,231,277`) | `rope_science_01/02.md` is the clearest write-up of the "monoid summary + metric" idea |
| **VS Code** | **Piece tree**: a red-black tree of pieces pointing into append-only `StringBuffer`s, each ~64 KB with precomputed `lineStarts` (`pieceTreeBase.ts:14,127,143`) | pieces | left-subtree size and line-feed count per node | The tree is mutable. A snapshot copies the piece list in O(pieces) (`pieceTreeBase.ts:159-178`). It works because the buffers are append-only |
| **Existing Go rope** (an earlier prototype) | Persistent AVL binary tree, 4 KB leaves | `[]byte` | bytes, line breaks, runes, utf16, last line bytes and UTF-16 (`:40-47`) | `concat` merges only leaf+leaf ≤4 KB (`:359-373`), so small inserts fragment it. It has no line length, no reverse iteration and no graphemes |

**Takeaway:** a B-tree of fixed-ish chunks with a monoid summary and pluggable dimensions (Zed, xi) is the strongest general design. It gives O(log n) for every metric and cheap persistence, and its one tree type serves many uses.

### 2.2 Snapshots for background work

| | Mechanism | Cost |
|---|---|---|
| Zed | `BufferSnapshot` is cloneable: Arc-shared visible rope, deleted rope, fragments, insertions and undo map (`text/src/text.rs:113-124`). Parsing and diffing run on `background_spawn` with a snapshot (`language/src/buffer.rs:1943-1990`, `action_log.rs:342-362`) | O(1) Arc clone |
| Helix | ropey is persistent (Arc nodes), so `Rope::clone` is O(1) | O(1) |
| CodeMirror | `EditorState` is immutable, so every state is a snapshot | O(1) |
| xi | `Rope` is persistent (Arc) | O(1) |
| VS Code | `PieceTreeSnapshot` copies the piece array (`pieceTreeBase.ts:159`) | O(pieces) |

**Takeaway:** persistent trees make snapshots free, and Go's GC makes structural sharing trivial (no Arc).

### 2.3 Position types and conversions

| | Canonical | Others | LSP UTF-16 |
|---|---|---|---|
| Zed | byte `usize` | `Point{row,col bytes}`, `PointUtf16`, `OffsetUtf16`, `Unclipped<T>` (`rope/src/{point.rs,point_utf16.rs,offset_utf16.rs,unclipped.rs}`). Generic `ToOffset/ToPoint/ToPointUtf16` traits (`text.rs:3429-3583`) | from summary, O(log n) |
| Helix | char index | bytes for tree-sitter (`syntax.rs:706 generate_edits`) | `helix-lsp/src/lib.rs:190-236` converts through ropey's utf16↔char |
| CodeMirror | UTF-16 unit (JS) | line via `Text.lineAt` | native |
| xi | byte | lines, utf16 via metrics | via metric |
| VS Code | (line, column) in UTF-16 plus offset (`getOffsetAt`/`getPositionAt`, `pieceTreeBase.ts:395,418`) | | native |

Graphemes: Zed's chunk imports `GraphemeCursor` (`chunk.rs:6`), Helix has `graphemes.rs`, and xi discusses them in `rope_science_03.md`. All three compute grapheme boundaries **locally on demand**. None stores them in summaries. In Go, `go-text/typesetting/segmenter` (the Gio dependency) or `rivo/uniseg` provide UAX#29.

The LSP check: gopls in this clone never mentions `PositionEncoding` in its server code (`golang_tools/gopls/internal/server/`: no hits). It is therefore effectively **UTF-16 only**, and UTF-16 conversion is mandatory.

### 2.4 Edits, transactions, composition

| | Edit representation | Compose / invert / map |
|---|---|---|
| Zed | `EditOperation{timestamp, version, ranges []Range<FullOffset>, new_text}` (`text.rs:625`): ranges are in "full" (visible+deleted) coordinates. `Transaction{id, edit_ids, start: Global}` (`:135`). `Patch<T>` composes offset edits (`text/src/patch.rs`) | No inversion: undo is a CRDT op (§2.7) |
| Helix | `ChangeSet{changes: Vec<Retain/Delete/Insert>, len, len_after}` (`transaction.rs:73`). `Transaction{changes, selection}` (`:574`) | `compose` (`:163`), `invert(original_doc)` (`:312`) needs the old doc because deletes don't store text. **`map` is `unimplemented!()`** (`:306`): Helix has no OT |
| CodeMirror | `ChangeDesc.sections` = pairs `(lenBefore, insLen or -1)` (`change.ts:18-31`). `ChangeSet` adds the inserted `Text`s | `compose`, `invert(doc)`, `map(other, before)` with the law `A.compose(B.map(A)) == B.compose(A.map(B,true))` (`change.ts:238-251`). Specs inside one transaction are combined by mapping (`:320-330`) |
| xi | `Delta` (inserts + deletes) on top of the engine's union string | transforms via `Subset` algebra (`engine.rs:810-900`) |
| VS Code | `ISingleEditOperation[]` applied by `applyEdits`. Undo stores reverse `TextChange`s (`editStack.ts:24-45`) | no general compose/map |

**Takeaway:** CodeMirror's `ChangeSet` (sorted sections, with compose, invert and map, and stated algebraic laws) is the right primitive for a log-based engine. It is small, easy to test as a law, and enough for rebase.

### 2.5 Position mapping, anchors, bias

| | Anchor | Resolution | Bias / stickiness |
|---|---|---|---|
| **Zed** | `Anchor{insertion timestamp (Lamport), offset within that insertion, bias, buffer_id}` (`anchor.rs:11-28`) | Look up the `insertions` tree by (timestamp, offset), giving a fragment `Locator`, then a fragment position, then the visible offset (`text.rs:2600-2650`). O(log n) **with no work per edit**. Text that has since been deleted still resolves, because fragments remain as tombstones | `Bias::Left/Right` (`sum_tree.rs:189`), with `anchor_before/after` and `anchor_range_inside/outside` (`text.rs:2650-2668`). `Locator` is a dense order key that allows insertion between any two keys (`locator.rs:12`) |
| Helix | plain `usize` positions | `ChangeSet::map_pos(pos, assoc)` (`transaction.rs:518`), and `update_positions` maps a sorted batch in one sweep (`:388`) | `Assoc::{Before, After, BeforeWord, AfterWord, BeforeSticky, AfterSticky}` (`:33-58`). The word variants grow or shrink a range with word characters |
| CodeMirror | plain numbers | `mapPos(pos, assoc, mode)` (`change.ts:120-147`) | `assoc` ±1, plus `MapMode.{Simple, TrackDel, TrackBefore, TrackAfter}` (`change.ts:6-16`), which return null when the context was deleted. Useful for "did my comment's text get deleted?" |
| VS Code | interval tree nodes | eager update per edit, `nodeAcceptEdit` (`intervalTree.ts:416`) | `TrackedRangeStickiness` {AlwaysGrows, NeverGrows, GrowsOnlyBefore, GrowsOnlyAfter} (`model.ts:681-686`), plus `forceMoveMarkers` |
| xi | offsets transformed through engine deltas | | |

### 2.6 Selections and multi-cursor

- Zed: `Selection<T>{id, start, end, reversed, goal}`, with `SelectionGoal::{HorizontalPosition(f64), HorizontalRange, WrappedHorizontalPosition}` (`text/src/selection.rs:6-24`). Selections are stored as anchors, so they survive remote edits for free.
- Helix: `Range{anchor, head, old_visual_position}` (`selection.rs:55-63`). A `Selection` is ranges plus `primary_index`, normalised (sorted, overlaps merged).
- CodeMirror: `EditorSelection{ranges, mainIndex}` (`selection.ts:118`). `SelectionRange` packs goalColumn and bidiLevel into flags (`:53-62,105`). Ranges are mapped through changes with assoc (`:125`).
- Common pattern: a sorted, merged range set; one primary; a goal column kept *visual* (pixels or wrapped column), because layout owns it.

### 2.7 Undo / redo

| | Model | Grouping | Selective / concurrent |
|---|---|---|---|
| **Zed** | `History{undo_stack, redo_stack: Vec<HistoryEntry>}` (`text.rs:153`). Undo emits an `UndoOperation{counts: HashMap<edit_id, undo_count>}` (`:633`). The undo map holds counts per edit (`undo_map.rs:48`). A fragment is visible iff its insertion is not undone and all of its deletions are undone (`text.rs:3151-3154`) | merge entries if they are less than `group_interval` apart (`:294`). Also `group_until`, `merge_transactions`, `push_empty_transaction` for parent transactions (`:1440-1460`) | **Truly selective**: you can undo any transaction regardless of later edits by others (`undo_transaction`, `:1363`). Undo is itself a CRDT op, so it commutes |
| Helix | **undo tree**: `Revision{parent, last_child, transaction, inversion, timestamp}` (`history.rs`, top of file). `earlier/later` by time or steps (`:287-296`), `lowest_common_ancestor` jumps (`:183-213`) | per commit | none (single user) |
| **CodeMirror** | two branches `done`/`undone` of `HistEvent{changes, effects, mapped, startSelection, selectionsAfter}` (`history.ts:158-175`) | `newGroupDelay` 500 ms, joinable user events `input.type`/`delete` (`:28,40,307`), `isolateHistory` annotation (`:14`) | **Remote/foreign changes** (`addToHistory: false`) are **mapped into the history**: `addMappingToBranch` → `mapEvent`, which rewrites stored changes via `changes.map(mapping)` and drops events that become empty (`:276-305`). This is selective undo via OT, in about 30 lines |
| xi | per-edit `undo_group`. `undo(groups)` toggles a set of groups, swapping each group's insert and delete sets (`engine.rs:532`, `docs/docs/crdt.md` §Undo) | caller-assigned group | selective, CRDT-based. `gc` drops old groups (`:569`) |
| VS Code | `EditStack` of `SingleModelEditStackElement`/`MultiModelEditStackElement` (`editStack.ts:149,243,384`). Elements stay "open" for appending until `pushStackElement` | caller-driven boundaries | linear only. Cross-file undo exists via the multi-model element |

### 2.8 Decoration and range storage that tracks edits

| | Structure | Edit cost | Query |
|---|---|---|---|
| Zed | items with **anchor** ranges inside a `SumTree`, e.g. `DiagnosticSet{diagnostics: SumTree<DiagnosticEntry<Anchor>>}` (`language/src/diagnostic_set.rs:22-35`) | **zero** (anchors don't move) | resolve the anchors in the visible range, O(k log n) |
| CodeMirror | `RangeSet`: immutable chunks of sorted `(from, to, value)` with `maxPoint` (`rangeset.ts:102-157,206`), and `startSide/endSide` for bias (`:15-17`) | `map(changes)` maps each chunk start. Untouched chunks are reused, but the walk is O(chunks) | iterate with a heap across sets |
| VS Code | augmented red-black **interval tree** with lazy `delta` per subtree (`intervalTree.ts:154,246,339`) | O(log n + k touched) | O(log n + results) |

### 2.9 Concurrent edits from two actors

| | Approach | What happens on overlap |
|---|---|---|
| **Zed** | **Operation-based CRDT**. Text is a sequence of fragments ordered by `Locator`, each tagged with the inserting Lamport timestamp and a deletion list (`text.rs:569-577`). There are two ropes, visible and deleted (`:113-124`), and version vectors `clock::Global` (`clock.rs:70`). Remote edits carry the `version` they were based on and are integrated in full coordinates (`apply_remote_edit`, `text.rs:957`). Ops whose dependencies are missing wait in `deferred_ops` (`:1276-1310`) | **Silent merge**: both texts survive, ordered by timestamp. Characters deleted by A and retyped by B interleave |
| Zed, for agents specifically | `acp_thread.rs:8209 write_text_file`: the agent sends **full file content**. Zed diffs it against the snapshot recorded when the agent *read* the file (`shared_buffers`), turns the hunks into anchors in that old snapshot, and applies them in one transaction tagged `BufferEditSource::Agent`. The CRDT anchors rebase the stale patch automatically | silent merge, via the CRDT |
| Helix | none (`ChangeSet::map` unimplemented) | n/a |
| CodeMirror | OT with a central authority (the `@codemirror/collab` design, not in refs). `ChangeSet.map` is the transform | positions are mapped. Overlapping deletes cancel. Both inserts survive, ordered by `before` |
| xi | Centralised CRDT engine: `edit_rev(priority, undo_group, base_rev, delta)` accepts an edit **based on an older revision** (`engine.rs:432`), the exact "async plugin" case (`rope_science_10.md`: concurrent indentation plugin vs typing). Merge between engines is at `:654` | priority-ordered merge. The doc concedes cursor movement "doesn't commute" (`rope_science_10.md` l.21) |
| VS Code | single writer. Extensions' edits are validated against the document version and rejected if stale | reject |

### 2.10 Agent edit tracking and review (Zed `action_log`)

This is the reference closest to our needs.

- `TrackedBuffer{diff_base: Rope, unreviewed_edits: Patch<u32>, diff: BufferDiff, ...}` (`action_log.rs:1269`).
- On each **user** edit, `apply_non_conflicting_edits(unreviewed_edits, user_edits, &mut base_text, new_text)` (`:1141`) copies user edits that don't overlap agent hunks **into the diff base**. The diff then shows only the agent's changes.
- When git commits arrive, `keep_committed_edits` (`:390-455`) marks the agent hunks that are now committed as reviewed.
- `keep_edits_in_range` and `reject_edits_in_ranges` (`:641,712`) do per-hunk accept or reject. Reject writes the base text back into the buffer.

### 2.11 Line endings and encoding

| | Line endings | Encoding |
|---|---|---|
| Zed | **normalise to `\n`** on load and remember `LineEnding::{Unix, Windows}` (`text.rs:3616-3700`, `detect` `:3646`, `normalize` `:3663`, regex `\r\n\|\r` `:49`). Mixed files become the detected style | UTF-8 internally (there is an `encoding_selector` crate) |
| Helix | **raw**: the rope keeps CRLF. `LineEnding` includes CR, LF, CRLF, VT, FF, NEL, LS, PS (`line_ending.rs:10-50`), plus `auto_detect_line_ending` (`:128`) | transcoded on load |
| CodeMirror | lines are split on `/\r\n?|\n/` by default, or on the `lineSeparator` facet. Separators are not stored (`state.ts:178-185`) | JS strings |
| VS Code | normalises mixed EOLs on load (`pieceTreeTextBufferBuilder.ts:46,156 normalizeEOL`). Strips and remembers the BOM (`:104`). Keeps flags for RTL, unusual terminators and basic ASCII (`pieceTreeTextBuffer.ts:44-48`) | UTF-16 internally |

### 2.12 Incremental syntax parsing hook

- Zed: `Buffer::reparse` (`language/src/buffer.rs:1943`) first `interpolate`s the old syntax map by `anchored_edits_since(version)`, which converts edits into `tree_sitter::InputEdit` (`syntax_map.rs:422-520`). It then reparses: **synchronously, within `sync_parse_timeout`**, and in the background if that fails, with results stamped by version.
- Helix: `generate_edits(old_text, changeset)` produces `InputEdit`s (`syntax.rs:706`). `Syntax::update` runs after each transaction (`:526`).
- xi `rope_science_11/12.md`: incremental highlighting with minimal invalidation, a state cache per line.

---

## 3. Where our needs differ from every reference

| Need | Gap in the references |
|---|---|
| Human and **N agents** as first-class concurrent writers, with agent patches based on old revisions | Zed's CRDT was designed for networked *humans* and merges silently. Silent merging is wrong for code from an agent that has a stale view. We want **conflicts surfaced to the agent**, which can retry cheaply |
| "Undo the agent's turn" as one op, even after the human typed | Zed has the parts (selective undo plus action_log reject) but builds the feature in the review layer. CodeMirror maps foreign changes but has one undo owner. We need **per-actor histories with turns as groups** |
| Anchors durable **across sessions** | Zed anchors are session-local (insertion timestamps). Nobody persists anchors with a re-anchoring strategy |
| Diff against base (HEAD / turn start / save) with an agent-only view | Zed does it (buffer_diff + action_log), but with full background diffs. We have an exact log and can be cheaper and exact |
| Byte-exactness with disk, because agents and git operate on disk bytes | Zed and VS Code normalise EOLs. That is a source of agent/disk mismatch |
| Same engine for a block document later | Zed's MultiBuffer (excerpts over buffers) is the nearest model |

---

## 4. Recommended design

### 4.1 Shape

```
            human view(s)        agent sessions (ACP)         file watcher / git
                 │  Tx{Human,head}        │ Tx{Agent#k, base=r}       │ Tx{Disk, base=r_disk}
                 ▼                        ▼                           ▼
          ┌──────────────────────── Buffer (single writer, mutex) ────────────────────────┐
          │ rebase(Tx.base→head) ─► conflict check ─► apply to rope ─► append LogEntry     │
          │ update markers (O(log m + k)) ─► history push ─► publish *Snapshot (atomic)    │
          │ emit Event{Before, After, Changes, InputEdits} to subscribers (ordered)        │
          └────────────────────────────────────────────────────────────────────────────────┘
                 │ Snapshot (O(1), immutable): rope + rev + marker trees + lineEnding
                 ▼
      tree-sitter │ LSP sync (UTF-16) │ diff vs bases │ search │ layout/render
```

Packages (proposed): `sumtree`, `text/rope`, `text/change`, `text/buffer` (log, Tx, rebase, history), `text/marker`, `text/anchorstore` (persistence), `text/diffbase`, `text/hooks/{treesitter,lsp}`.

### 4.2 Decisions at a glance

| Concern | Pick | Rejected (why) |
|---|---|---|
| Storage | Persistent **B+tree sum-tree**, `string` chunks of 128–256 B, fan-out 8–16, transient in-place mutation when a node is owned | Evolving the AVL rope: binary fan-out has deep pointer chasing, the concat/rebalance design is what fragments, and it can't host markers or blocks. Piece table (VS Code): needs O(pieces) snapshots and a mutable tree, and gains little in Go. Gap buffer: no cheap snapshots, O(n) metrics |
| Canonical unit | UTF-8 **byte offset** (`int`) | Char index (Helix): O(log n) conversion on every tree-sitter and IO boundary. UTF-16 (CM, VS Code): wrong for Go and tree-sitter |
| Concurrency | **Central authority + linear revision log + one-sided rebase**. Overlap is a conflict | Zed-style CRDT: silent interleaving of overlapping agent/human code edits, tombstones kept for the whole session, two-rope complexity, and anchors still not durable across sessions. It solves a distributed problem we don't have. Reject-if-stale (VS Code): agents would fail constantly while the human types |
| Agent patch conflicts | **All-or-nothing per agent Tx**, returning conflicts with fresh text and rev | Apply-non-conflicting by default: half-applied refactors silently break builds. Fuzzy merge: invisible surprises |
| Position tracking | **Two tiers**: stamped `(rev, off, bias)` mapped through the log, and a **marker interval sum-tree** for live decorations | Zed anchors need the CRDT. CM RangeSet: an O(chunks) walk per edit, painful with 100k+ markers on large files. VS Code mutable RB tree: no O(1) snapshots for background readers |
| Stickiness | per-endpoint `Bias` plus `OnDelete` mode (CM `MapMode` semantics). Presets mirror VS Code's four | Helix word-assoc: put it in the editing layer, not the engine |
| Undo | **Per-actor linear stacks of groups. Selective undo = inverse mapped through later log entries.** Turn = group | Undo tree (Helix): niche, and the log already gives time travel. Global linear stack (VS Code): Ctrl-Z would undo agent edits. CRDT undo counts (Zed, xi): need the CRDT |
| Diff base | **Pinned snapshot**. Exact composed-log diff for immediacy, background line diff (golang/tools `internal/diff` ideas) to canonicalise | Full re-diff on every keystroke (Zed does it debounced in the background, which is fine but loses exactness and attribution) |
| Durable anchors | **Persist range + quote + context + blob hash**. Re-anchor by `diff(storedBlob, disk)` mapping, then fuzzy, then orphan | Line numbers only: break on any edit made outside the editor. Quote search only: ambiguous for repeated code |
| Line endings | **Raw bytes**. Line break = `\n`. Never split `\r\n` | Normalise (Zed, VS Code): agent/disk/git offset mismatch and mixed-file rewrites |
| Encoding | UTF-8 internal. BOM stripped and flagged. UTF-16/Latin-1 transcoded and flagged. **Invalid UTF-8 opens read-only** | Lossy U+FFFD on load: silent corruption on save |
| Syntax hook | `Event` carries `InputEdits` precomputed per Tx. Parser goroutine with a sync budget (~1 ms) then async (Zed pattern) | Parsing inside Apply: unbounded latency |
| Rope API vs existing | **New package**. Salvage the summary maths, error values and test cases | — |

### 4.3 `sumtree`: the one tree

A persistent B+tree. Leaves hold items. Every node caches the summary of each child, so a seek by any monotone dimension costs O(log n).

```go
package sumtree

// Summary is a monoid. Zero value must be the identity.
type Summary[S any] interface {
	Add(S) S // associative: a.Add(b).Add(c) == a.Add(b.Add(c))
}

type Item[S Summary[S]] interface {
	Summary() S
}

type Bias int8

const (
	Left  Bias = -1
	Right Bias = 1
)

// Tree is an immutable value. Zero value is the empty tree. Copying is O(1).
type Tree[T Item[S], S Summary[S]] struct {
	root *node[T, S]
}

func FromSlice[T Item[S], S Summary[S]](items []T) Tree[T, S] // bottom-up bulk build, O(n)
func (t Tree[T, S]) Summary() S
func (t Tree[T, S]) Len() int
func (t Tree[T, S]) Concat(u Tree[T, S]) Tree[T, S] // O(log n), rebalances seam

// Seek: descend while pred(prefix.Add(child)) is false. Returns the item where pred first
// becomes true and the prefix summary before it. Monotone pred required.
func (t Tree[T, S]) Seek(pred func(S) bool, b Bias) (c Cursor[T, S])

func (t Tree[T, S]) Split(pred func(S) bool, b Bias) (left, right Tree[T, S])

// Splice replaces the items in [from, to) cursors with ins; O(log n + len(ins)).
func (t Tree[T, S]) Splice(from, to Cursor[T, S], ins []T) Tree[T, S]

// Mutable gives transient in-place edits: nodes whose owner==m.token are mutated, others copied.
// Freeze returns an immutable Tree; m must not be used afterwards.
type Mutable[T Item[S], S Summary[S]] struct{ /* tree + owner token */ }

func (t Tree[T, S]) Mutable() *Mutable[T, S]
func (m *Mutable[T, S]) Splice(from, to Cursor[T, S], ins []T)
func (m *Mutable[T, S]) Freeze() Tree[T, S]

type Cursor[T Item[S], S Summary[S]] struct{ /* path stack */ }

func (c *Cursor[T, S]) Item() (T, bool)
func (c *Cursor[T, S]) Prefix() S // summary of everything before Item
func (c *Cursor[T, S]) Next() bool
func (c *Cursor[T, S]) Prev() bool
func (c *Cursor[T, S]) SeekForward(pred func(S) bool, b Bias) // amortised, for sorted batches
```

Notes:
- Fan-out: internal nodes hold 8..16 children and leaves 8..16 items. That is cache-friendly, and depth for 100 MB of text is about 5.
- `pred func(S) bool` is a closure, not Zed's `Dimension` trait. It is simpler in Go. Hot paths (the rope) get specialised helper functions, so the closures inline or stay predictable.
- Transients: `Mutable` with an owner token is the Clojure/im-rs trick. A typing burst mutates the uniquely owned path in place. Publishing a snapshot freezes it. This avoids roughly 5 node allocations per keystroke.
- Generics risk: Go stencils by GC shape. Summaries are value structs, so they are effectively monomorphised, but method calls through the constraint may not inline. **Gate:** benchmark the generic rope against a hand-specialised one in build step 2. If it is more than 1.5× slower, specialise the rope only.

### 4.4 Rope

```go
package rope

// Chunk: immutable text, 128..256 bytes (only the last/sole chunk may be shorter).
// Never splits a UTF-8 sequence. Never splits "\r\n".
type chunk struct {
	s   string
	sum chunkSummary // 16 bytes, uint16 fields (chunk ≤ 256 B)
}

type chunkSummary struct {
	bytes, runes, utf16, newlines   uint16
	firstLineBytes, lastLineBytes   uint16
	lastLineUTF16, lastLineRunes    uint16 // flags packed elsewhere if needed
}

// TextSummary is the node-level monoid.
type TextSummary struct {
	Bytes, Runes, UTF16 int
	Lines               int  // count of '\n'
	FirstLineBytes      int  // bytes before first '\n'
	LastLineBytes       int  // bytes after last '\n'
	LastLineUTF16       int
	LastLineRunes       int
	LongestLine         int  // bytes (or runes) of longest line, for h-scroll extent
	LongestLineRow      int
	NonASCII            bool // fast path: if false, UTF16==Runes==Bytes in this subtree
	HasCR               bool // any '\r' present (enables CRLF-aware column clipping)
}

func (a TextSummary) Add(b TextSummary) TextSummary

type Rope struct{ t sumtree.Tree[chunk, TextSummary] }

func FromString(s string) Rope                 // caller guarantees valid UTF-8
func FromReader(r io.Reader) (Rope, error)     // streaming, bulk-built
func (r Rope) Summary() TextSummary
func (r Rope) Len() int
func (r Rope) LineCount() int // Lines+1
func (r Rope) Replace(start, end int, text string) Rope
func (r Rope) Slice(start, end int) Rope // O(log n), shares chunks
func (r Rope) String() string            // O(n), avoid on hot paths
func (r Rope) Chunks(start, end int) iter.Seq[string]
func (r Rope) ChunksReverse(start, end int) iter.Seq[string]
func (r Rope) Bytes(start int) *ByteCursor // fwd/back byte+rune iteration across chunks
func (r Rope) WriteTo(w io.Writer) (int64, error)

// Lines
func (r Rope) LineStart(line int) int
func (r Rope) LineEnd(line int) int        // before '\n' and before a preceding '\r'
func (r Rope) LineLen(line int) int        // LineEnd-LineStart
func (r Rope) Line(line int) Rope

// Conversions (all O(log n); see 4.5)
func (r Rope) OffsetToPoint(off int) Point
func (r Rope) PointToOffset(p Point, b Bias) int // clips col to line, inside-CRLF -> before '\r'
func (r Rope) OffsetToPointUTF16(off int) PointUTF16
func (r Rope) PointUTF16ToOffset(p PointUTF16, b Bias) int // inside a surrogate pair -> per bias
func (r Rope) OffsetToUTF16(off int) int
func (r Rope) UTF16ToOffset(u int, b Bias) int
func (r Rope) OffsetToRune(off int) int
func (r Rope) RuneToOffset(n int) int
func (r Rope) ClipOffset(off int, b Bias) int // to a rune boundary, and not between '\r' '\n'
```

The chunk size 128–256 B was chosen this way. Zed uses ≤128 B with bitmaps (`chunk.rs:13-14`). xi uses 511–1024 B (`rope.rs:34-35`). In Go, a 256 B chunk scans in about 50 ns without SIMD. Immutable `string` chunks share between snapshots for free, and a 16 B packed summary per chunk is ~8% overhead. Zed's bitmaps cost ~50% for 128 B chunks.

Merge rule (the fix for the old rope's fragmentation): after `Replace`, the chunks around the seam are re-packed to `[min,max]` sizes. The B-tree's node splits and merges keep depth uniform. This is a property-tested invariant (§5).

### 4.5 Positions and conversions

```go
type Point struct{ Line, Col int }      // Col in bytes; Line = count of '\n' before
type PointUTF16 struct{ Line, Col int } // Col in UTF-16 code units (LSP)

// Stamped is the cross-thread / cross-time position (tier 1 anchor).
type Stamped struct {
	Rev  Rev
	Off  int
	Bias sumtree.Bias
}
```

- Every conversion seeks by one dimension and reads another off the prefix summary, then scans inside at most one chunk.
- `NonASCII=false` subtrees skip scanning (VS Code's `_mightContainNonBasicASCII` idea, `pieceTreeTextBuffer.ts:39`).
- **Graphemes:** `text/grapheme` has `Next(r Rope, off int) int` and `Prev(r Rope, off int) int`. They walk a `ByteCursor` across chunks with a UAX#29 segmenter, either `go-text/typesetting/segmenter` (already a Gio dependency) or `rivo/uniseg`. `\r\n` is one grapheme per UAX#29, so cursor motion can't land inside it.
- **Display columns** (tabs, East Asian width, wrapping) belong to the layout layer, not the engine.
- **LSP:** negotiate `positionEncoding` (`utf-8` if the server offers it, else `utf-16`). gopls is UTF-16 per §2.3.

### 4.6 ChangeSet (`text/change`)

CodeMirror's algebra, in byte space, as sorted non-overlapping replacements. This is easier to read than sections, and it serialises to agents directly.

```go
package change

type Replace struct {
	Start, End int    // in the pre-change document
	Text       string // inserted
}

// Set: sorted by Start, non-overlapping, non-adjacent-merged, no-op entries dropped.
type Set struct {
	LenBefore int
	Edits     []Replace
}

type MapMode uint8

const (
	Simple      MapMode = iota // always maps
	TrackDel                   // !ok if a deletion spans the position
	TrackBefore                // !ok if the char before is deleted
	TrackAfter                 // !ok if the char after is deleted
)

func New(lenBefore int, edits ...Replace) (Set, error) // sorts, validates, canonicalises
func (s Set) LenAfter() int
func (s Set) IsEmpty() bool
func (s Set) Apply(r rope.Rope) (rope.Rope, Inverse)
func (s Set) Compose(next Set) Set                   // s then next
func (s Set) Map(other Set, before bool) Set         // transform s to apply after other
func (s Set) MapPos(pos int, b sumtree.Bias, m MapMode) (int, bool)
func (s Set) MapSorted(pos []int, b []sumtree.Bias)  // one sweep, O(len(pos)+len(Edits))
func (s Set) Overlaps(other Set) []Overlap           // conflict detection (see 4.9)
func (s Set) Touches(start, end int) bool

// Inverse holds the deleted text so Undo needs no old document (Helix needs it, transaction.rs:312).
type Inverse struct{ Set } // Edits[i].Text = deleted text; coordinates are post-change
```

Laws, property-tested, borrowed from `change.ts:246-251`:
- `Apply(a.Compose(b)) == Apply(b) ∘ Apply(a)`
- `a.Inverse` undoes `a`
- `a.Compose(b.Map(a,false)) ≡ b.Compose(a.Map(b,true))` (same resulting text)
- `MapPos` through a compose equals `MapPos` twice.

Canonicalisation: trim each replacement's common prefix and suffix with the deleted text, and drop identical replacements. This matters for exact diffs (§4.12) and for not reporting false conflicts.

### 4.7 Buffer, revisions, log, snapshots

```go
package buffer

type Rev uint64     // strictly increasing per buffer; 0 = loaded state
type ActorID uint32 // registry: 0 = disk, 1 = human, 2.. = agent sessions
type TurnID uint64
type GroupID uint64

type Actor struct {
	ID      ActorID
	Kind    ActorKind // Human, Agent, Disk, Tool (formatter, LSP code action)
	Session string    // ACP session id for agents
}

type Snapshot struct {
	Text       rope.Rope
	Rev        Rev
	EOL        LineEnding // dominant; used for newly typed newlines
	Encoding   Encoding   // incl. BOM flag; for save
	Markers    marker.Set // per-layer marker trees (immutable)
	ReadOnly   bool       // e.g. invalid UTF-8
}

type LogEntry struct {
	Rev        Rev
	Actor      ActorID
	Group      GroupID
	Turn       TurnID // 0 if none
	Changes    change.Set     // in coordinates of Rev-1
	Inverse    change.Inverse // in coordinates of Rev
	InputEdits []InputEdit    // tree-sitter form, precomputed at apply
	Time       time.Time
	Kind       EntryKind      // Edit, Undo, Redo, Reload
}

type Tx struct {
	Actor    ActorID
	Base     Rev               // revision the Changes were computed against
	Changes  change.Set        // in Base coordinates
	Expect   []Expect          // optional: text that must be at ranges in Base (stale-view guard)
	Policy   ConflictPolicy    // default by actor kind
	Turn     TurnID
	Group    GroupHint         // Join, NewGroup, Auto
	SelAfter *selection.Set    // for the issuing view, in Base coords (mapped on apply)
}

type Result struct {
	Rev       Rev
	Applied   change.Set // in coordinates of Rev-1 (what actually happened)
	Conflicts []Conflict // non-empty => nothing applied (AllOrNothing) or partial (ApplyNonConflicting)
}

type Buffer struct{ /* mu sync.Mutex; cur atomic.Pointer[Snapshot]; log; hist; markers; subs; pins */ }

func Open(r io.Reader, opts OpenOptions) (*Buffer, error)
func (b *Buffer) Snapshot() *Snapshot // lock-free
func (b *Buffer) Apply(tx Tx) (Result, error)
func (b *Buffer) SnapshotAt(rev Rev) (*Snapshot, error) // only if pinned or within retained log
func (b *Buffer) ChangesSince(rev Rev) (change.Set, error) // composed rev→head
func (b *Buffer) Pin(rev Rev, why string) (unpin func())   // keeps rev reconstructable
func (b *Buffer) Subscribe(s Subscriber) (cancel func())
func (b *Buffer) BeginTurn(actor ActorID, label string) TurnID
func (b *Buffer) EndTurn(t TurnID)
func (b *Buffer) Save(w io.Writer) error // re-encodes, restores BOM
```

- **Single writer.** `Apply` takes the mutex: it rebases, applies, updates markers and history, appends to the log, then publishes a snapshot with `atomic.Pointer.Store`. Readers never lock.
- **Snapshot retention.** Every log entry stores both its ChangeSet and its Inverse, so any retained revision can be reconstructed from head by applying inverses backwards. Pinned revisions (diff bases, agent read revisions) also keep their `*Snapshot` directly, which is O(1) through sharing.
- **Events.**

```go
type Event struct {
	Before, After *Snapshot
	Entry         *LogEntry
}

type Subscriber interface {
	// Sync hooks run inside Apply (must be O(edit)): markers, selections of open views.
	// Async consumers (parser, LSP, diff) get Events on an ordered channel; they may coalesce
	// by calling ChangesSince(lastSeenRev) instead of folding entries themselves.
	OnApply(Event)
}
```

### 4.8 Actors, transactions, turns

- **Human:** each keystroke or command is a Tx with `Base = head`, so it never needs rebasing. Grouping follows CodeMirror: join consecutive `type`/`delete` entries within 500 ms (`history.ts:28,307`). A group breaks on a cursor jump, on a different edit kind, or on an explicit boundary.
- **Agent:** `BeginTurn` opens a turn when the agent starts editing (on the ACP prompt turn). Every Tx carries `Turn`, and all of a turn's entries form **one undo group in the agent's history**. `EndTurn` closes it and freezes the "turn start" pin as a diff base.
- **Tool:** formatter and code actions. Grouped with the triggering actor's open group (Zed's "merge into parent transaction", `text.rs:1440-1460`, and VS Code's open stack element).
- **Disk:** the file watcher detects an external change. It computes `diff(lastDiskSnapshot, newDisk)` → Tx `{Actor: Disk, Base: lastDiskRev}`, which is rebased like an agent's. On conflict with unsaved human edits, show a "file changed on disk" merge UI. CLI agents that write files directly come through this path. Attribute them to the agent session if the harness says who wrote the file (open question).

### 4.9 Stale patches: rebase and conflicts

Agent patch sources, all normalised to `Tx{Base: r, Changes}`:

| Source | How Base is known | How Changes are made |
|---|---|---|
| ACP `fs/write_text_file` (full content) | the rev we served at the agent's last `fs/read_text_file` for that path (per session+path; Zed keeps the same, `acp_thread.rs:8209-8240`) | `diff(SnapshotAt(r), content)` with char-level refinement inside line hunks |
| search/replace tool edits | the read rev, as above | resolve `old` in `SnapshotAt(r)`: must match exactly once, else error to the agent |
| direct disk write (CLI agent) | `lastDiskRev` | diff as in 4.8 |

Rebase algorithm (inside `Apply`):

```
L := ChangesSince(tx.Base)                   // composed log tail, canonicalised
check tx.Expect against SnapshotAt(tx.Base)   // agent's view must be what we think it was
for each replacement e in tx.Changes:
    conflict if L has a replacement f with
        e.[Start,End) ∩ f.[Start,End) ≠ ∅            (overlap)
     or e is an insert strictly inside f.[Start,End)   (insert into replaced text)
     or f is an insert strictly inside e.[Start,End)   (human typed inside text agent replaces)
    adjacency is NOT a conflict; inserts at the same point order agent-after-human (bias Right)
if conflicts and Policy==AllOrNothing: return Result{Conflicts}  (nothing applied)
tx' := tx.Changes.Map(L, before=false)          // transform; safe because no overlaps remain
apply tx' at head
```

- This is one-sided OT. Only the authority transforms, against a total order, so TP1 holds and TP2 never arises. That is why CodeMirror-style central collab works without a CRDT.
- `golang_tools/internal/diff/merge.go` (BSD) implements the same "merge two ordered edit lists, fail on conflict" primitive. Read it for edge cases, especially identical edits coalescing (`merge.go:11-19`).

```go
type Conflict struct {
	Hunk       change.Replace // agent's hunk, Base coords
	Against    []LogRef       // which entries (actor, rev) it collided with
	CurrentRev Rev
	Current    string         // current text of the union region at head, for the agent to retry
	Range      Stamped        // where it is now
}

type ConflictPolicy uint8

const (
	AllOrNothing        ConflictPolicy = iota // default for Agent, Disk
	ApplyNonConflicting                       // default for human-initiated selective undo
	ForceMerge                                // CRDT-like: map with Simple mode (never default)
)
```

Why conflicts and not merges: when an agent's hunk overlaps text the human changed after the agent read it, the agent's intent was computed on text that no longer exists. A CRDT will interleave both texts. That yields code neither party wrote, and nobody is told. An agent can retry in seconds using `Current`; a human can't cheaply find a silent interleave. Conflicts are rare (the human and the agent rarely touch the same lines in the same seconds) and cheap to resolve.

> *As built (2026-11-24):* there is no `ConflictPolicy`. Nothing used `ApplyNonConflicting`, so it
> was deleted with partial undo: a conflicting transaction or undo applies nothing. See
> `text/buffer/DECISIONS.md` item 4 and `text/history/DECISIONS.md` item 6.

### 4.10 Markers: live ranges (`text/marker`)

This is the tier-2 anchor: comments, diagnostics, diff hunks, search matches and agent-presence carets.

> *As built (2026-11-24):* the per-layer trees, `Query`, `Apply` and the `Remove` mode below were
> built and then deleted, because every user finds its markers by ID. A `Set` holds only stamps,
> mapped through the log on lookup and re-stamped in the background. See
> `text/marker/DECISIONS.md` items 2 to 4.

```go
package marker

type ID uint64
type Layer uint8 // Comment, Diagnostic, DiffHunk, Search, Selection, Presence, ...

type OnDelete uint8

const (
	Shrink   OnDelete = iota // range collapses as text inside is deleted (default)
	Remove                   // marker removed if its whole range is deleted (search hits)
	Collapse                 // keep as zero-width at deletion point, flag Deleted (comments)
)

type Spec struct {
	Start, End     int
	StartBias      sumtree.Bias // Right = don't grow when inserting at start
	EndBias        sumtree.Bias // Left = don't grow when inserting at end
	OnDelete       OnDelete
	Layer          Layer
	Data           uint64 // handle into owner's table (comment id, diagnostic index)
}

// Presets matching VS Code TrackedRangeStickiness (model.ts:681)
var (
	NeverGrows   = [2]sumtree.Bias{sumtree.Right, sumtree.Left}
	AlwaysGrows  = [2]sumtree.Bias{sumtree.Left, sumtree.Right}
	GrowsBefore  = [2]sumtree.Bias{sumtree.Left, sumtree.Left}
	GrowsAfter   = [2]sumtree.Bias{sumtree.Right, sumtree.Right}
)

// Set is immutable (part of Snapshot); a Buffer owns the mutable successor.
type Set struct{ /* per-layer sumtree.Tree[entry, summary] */ }

type entry struct {
	gap   int // distance from previous entry's start (gap encoding: edits shift by touching 1 gap)
	len   int
	id    ID
	flags uint16 // biases, OnDelete, Deleted
	data  uint64
}

type summary struct {
	span   int // sum of gaps
	maxEnd int // max(start+len) relative to subtree start: interval stabbing queries
	count  int
	layers uint64 // bitmask for layer filtering
}

func (s Set) Get(id ID) (start, end int, deleted bool, ok bool)
func (s Set) Query(start, end int, layers uint64) iter.Seq[Mark] // intersecting, O(log m + k)
func (s Set) Next(pos int, layers uint64) (Mark, bool)          // jump to next comment/hunk
func (s Set) Apply(cs change.Set) Set                           // O(Σ(log m + k_i))
```

- **Edit cost:** for each replacement, split at its start, then adjust only the entries whose interval intersects it (found through `maxEnd`) plus one gap. That is O(log m + k). It is the persistent analogue of VS Code's lazy-delta interval tree (`intervalTree.ts:154,416`). Unlike CodeMirror's RangeSet (`rangeset.ts:134`), the untouched parts cost nothing.
- **Get by id without a mutable index:** the owner keeps `id → Stamped{rev, start, bias}`. `Get` maps the stamp through `ChangesSince(rev)`, which is exact because markers use the same `MapPos` rules. It seeks there and scans the few entries at that position for the id, then refreshes the stamp. Persistent trees can't hold parent pointers; this replaces them.
- **Equivalence invariant:** a marker's position must always equal what you get by mapping its creation stamp through the log with its biases and mode (property test §5). One semantic, two speeds.

### 4.11 Selections and multi-cursor

```go
package selection

type Range struct {
	Anchor, Head int  // bytes; Head is the moving end
	Goal         Goal // visual goal owned by layout (pixels or wrapped col); engine just carries it
	ID           uint32
}

type Set struct {
	Ranges  []Range // sorted by min(Anchor,Head), overlaps merged, at least one
	Primary int
}

func (s Set) Map(cs change.Set, foreign bool) Set // foreign=true uses the bias rules below
func (s Set) Normalize() Set
```

- Selections are per view, not per buffer. Each open view registers a sync subscriber that maps its set through every foreign entry with `MapSorted`, which is O(cursors + edits).
- The view's own edits set `SelAfter` explicitly, as Helix's `Transaction{changes, selection}` and CodeMirror do.
- **Foreign-edit bias** (our rule; the references don't distinguish actors):
  - Caret, empty range: **Left**. Agent text inserted at the human caret appears *after* it, so the human's next keystroke doesn't land in the middle of agent text.
  - Non-empty range: start Right, end Left. A selection never grows from someone else's insert.
- **Agent presence:** each agent's last edit position is a `Presence` marker, which can be rendered as a ghost caret (Zed's `AgentLocation`, `acp_thread.rs:8245`).

### 4.12 Undo and redo: per actor, selective

```go
package history

type Group struct {
	ID        GroupID
	Actor     ActorID
	Turn      TurnID
	Entries   []Rev            // log entries in this group (ascending)
	EndRev    Rev              // rev after last entry
	Inverse   change.Set       // composed inverse at EndRev (lazily advanced, see below)
	InvRev    Rev              // Inverse is valid at this rev
	SelBefore, SelAfter *selection.Set
	First, Last time.Time
	Undone    bool
}

type History interface {
	Undo(actor ActorID, p ConflictPolicy) (Result, error)     // latest !Undone group of actor
	Redo(actor ActorID, p ConflictPolicy) (Result, error)
	UndoTurn(t TurnID, p ConflictPolicy) (Result, error)       // "undo the agent's turn"
	UndoGroup(g GroupID, p ConflictPolicy) (Result, error)     // arbitrary selective undo
	Preview(g GroupID) (change.Set, []Conflict)                // for a confirm UI
	Groups(actor ActorID) []GroupInfo
}
```

The algorithm generalises CodeMirror's `addMappingToBranch`/`mapEvent` (`history.ts:276-305`) from "one owner, foreign changes mapped in" to "N owners, each mapped through the others":

```
inv := g.Inverse at g.InvRev
L   := compose(log entries after g.InvRev, excluding entries of g itself)   // = ChangesSince(InvRev)
conflicts := where L overlaps inv's replacements (same rules as 4.9; L touched text that g inserted)
inv' := inv.Map(L)   (non-conflicting part)
Apply(Tx{Actor: g.Actor, Base: head, Changes: inv', Kind: Undo})
the resulting entry forms a redo group; redo = selective undo of that group
```

- **Ctrl-Z (human)** undoes only the human's groups. Agent edits are mapped through, never undone. This is the human's mental model: "undo what *I* did".
- **Undo agent turn** is `UndoTurn(t, ApplyNonConflicting)`. It first shows a preview listing the conflicts: regions where the human edited inside agent output. Those regions stay as they are and are reported. With no conflicts, the result is exactly "the state before the turn, plus the human's edits mapped". Zed reaches a similar result in the review layer (`action_log.rs:712 reject_edits_in_ranges`).
- **Lazy advancing:** when log compaction (4.15) composes old entries, each group's `Inverse` is advanced to the compaction horizon first, using CodeMirror's `mapped` trick.
- **Linear per actor, no undo tree.** The log already allows "show me the buffer at rev r" (`SnapshotAt`). Helix's earlier/later by time can be done as "restore snapshot as a new Tx", without a tree.
- Selection restore: on undo, set the actor's view selection to `SelBefore` mapped to head (CodeMirror stores `startSelection`/`selectionsAfter`, `history.ts:170-175`).

### 4.13 Diff against a base

```go
package diffbase

type Kind uint8

const (
	GitHead Kind = iota
	TurnStart
	LastSave
	Custom
)

type Base struct {
	Kind  Kind
	Rev   Rev           // for TurnStart/LastSave: pinned rev; for GitHead: Rev at which head text was diffed
	Text  rope.Rope     // base content
	Label string
}

type Hunk struct {
	Base   [2]int    // byte range in base
	Head   marker.ID // DiffHunk-layer marker in head (tracks edits live)
	Kind   HunkKind  // Added, Deleted, Modified
	Words  []WordSpan // intra-line refinement (lazy, on visible hunks)
	Author ActorID   // attribution when derivable from log (TurnStart bases)
}

type Tracker interface {
	SetBase(b Base)
	Hunks(viewport [2]int) []Hunk
	AgentOnly(t TurnID) Tracker // review base = TurnStart + folded-in non-overlapping human edits
	Accept(hunks ...Hunk)       // fold hunk into base (review "keep")
	Reject(hunks ...Hunk)       // Tx restoring base text for hunk (review "reject")
}
```

There are two update paths.
1. **Exact, synchronous.** The base is a rev in our log (TurnStart, LastSave), so `ChangesSince(base.Rev)` *is* the diff. Canonicalise it, expand to line hunks, done. This is O(edits), not O(file). For GitHead, compose `diff(HEAD, loadedText)`, computed once in the background, with `ChangesSince(loadRev)`.
2. **Canonical, background, debounced ~100 ms.** A line diff (histogram/Myers; the ideas in `golang_tools/internal/diff`) on the hunk neighbourhood or the whole file. It replaces composed hunks that drifted, e.g. delete-then-retype artefacts that canonicalisation missed.

**Agent-only view:** adopt Zed's idea (`action_log.rs:1141`), driven by our exact log. Each human entry during or after a turn whose ranges don't overlap the turn's unreviewed hunks is applied to the review base as well. The review diff therefore shows only the agent's work. **Accept** folds a hunk into the review base. **Reject** is a Tx that writes the base text back. When a commit lands, hunks whose text now matches HEAD are auto-accepted (Zed `keep_committed_edits`, `:390`).

Ordering hunks "by importance" (a product goal) is a presentation concern on top of `Hunks`. It is out of scope here.

### 4.14 Durable anchors (comments) across sessions

```go
package anchorstore

type BlobHash [32]byte // sha256 of exact file bytes (after decoding: of our UTF-8 text)

type Persisted struct {
	ID        string    // stable UUID
	Path      string    // repo-relative
	Blob      BlobHash  // text the range refers to
	GitBlob   string    // git blob id of same bytes if known (lets us fetch from git objects)
	Start     int       // bytes in Blob
	End       int
	StartLC   [2]int    // line/col (UTF-16 col) for humans, agents, and fallback
	EndLC     [2]int
	Quote     string    // text of range, capped (e.g. 4 KB, with elision marker)
	Before    string    // ≤ 256 B context
	After     string    // ≤ 256 B context
	Biases    [2]sumtree.Bias
	CreatedAt time.Time
	Thread    []Message // comment payload lives with owner, not engine; shown for completeness
}

type Resolution struct {
	Start, End int
	Quality    Quality // Exact, Mapped, Fuzzy(score), Orphaned
}

type Store interface {
	Save(path string, snap *buffer.Snapshot, anchors []Persisted) error // also stores blob if new
	Load(path string) ([]Persisted, error)
	Resolve(p Persisted, current *buffer.Snapshot) Resolution
}
```

The re-anchoring ladder, cheapest and most exact first:
1. `hash(current) == p.Blob`: **Exact**.
2. The old blob is available, from our content-addressed store (`.doctalk/blobs/<sha>.zst`) or from git (`git cat-file` by `GitBlob`). Compute `cs := diff(old, current)` and use `cs.MapPos(start, bias, TrackDel)`. The result is **Mapped**, and it is exact under the same semantics as live markers. If TrackDel reports the whole range deleted, the anchor falls to step 3.
3. **Fuzzy:** search for `Quote` near the mapped or line-hinted position (bitap or a local diff), scored with `Before`/`After`. Accept above a threshold. Report the score.
4. **Orphaned:** keep the comment and show it in the sidebar with its quote, as GitHub shows "outdated" comments.

- While a file is open, comments are live markers (`Layer=Comment`, `OnDelete=Collapse`, `NeverGrows`). `Save` writes the current positions and blob hash.
- **Sending to an agent:** `{path, rev, range (byte and LSP line/col), quote, before/after, comment}`. The agent's reply patch then uses `Base=rev`, so the anchor and the patch share one coordinate system.
- Blob store cost: one compressed copy per saved version that has anchors. Garbage-collect blobs that no anchor references.

### 4.15 Line endings and encoding

- **Load:**
  1. Detect the BOM (UTF-8, UTF-16LE/BE), strip it and remember it.
  2. UTF-16 or a configured legacy encoding: transcode to UTF-8 and remember it.
  3. Validate UTF-8. If invalid, open **read-only** with a "reopen as…" banner.
  4. Scan line endings: `LF`, `CRLF`, `Mixed`, or `LoneCR` present.
- **Storage is raw.** `\r` stays in the rope. A line ends at `\n`. `LineEnd` excludes a trailing `\r`. `ClipOffset` and `PointToOffset` never return a position between `\r` and `\n`. Chunks never split `\r\n`. Newlines typed by the user insert the dominant ending. Paste converts pasted line endings to the dominant one by default (setting).
- Why raw beats normalising (Zed `text.rs:3663`, VS Code `normalizeEOL`):
  - Agents read and write disk bytes, and so do git and difftools. With raw storage, our offsets, hashes and diffs equal theirs.
  - Mixed-EOL files round-trip unchanged.
  - The cost is one `HasCR` summary flag and careful clipping.
- **Lone `\r`** is not a line break. It renders as a control glyph. This matches tree-sitter and git. LSP technically treats it as a break; such files are rare, and the doc flags this as a known divergence.
- **Save:** re-encode, restore the BOM, write atomically (temp file + rename), and record `lastDiskRev` and the blob hash.

### 4.16 Syntax and LSP hooks

```go
// InputEdit is tree-sitter's struct, precomputed per replacement at Apply time from Before/After.
type InputEdit struct {
	StartByte, OldEndByte, NewEndByte    uint32
	StartPoint, OldEndPoint, NewEndPoint Point // rows by '\n', cols in bytes (tree-sitter's convention)
}
```

- **Tree-sitter:** a parser goroutine per buffer holds `(tree, rev)`. On wake it folds `InputEdit`s of entries in `(rev, head]`, calls `tree.Edit` for each, and reparses against `Snapshot.Text`. Tree-sitter reads the rope through a chunk-callback input, with no `String()`.
  - Budget: the reparse after a keystroke runs synchronously for up to ~1 ms (Zed's `sync_parse_timeout` pattern, `language/src/buffer.rs:1967`), then continues async.
  - Highlights are stamped with rev. Between parses, highlight spans are mapped through the log (Zed's `interpolate`, `syntax_map.rs:422`).
  - Go binding: `tree-sitter/go-tree-sitter` (cgo).
- **LSP:** a subscriber emits `didChange` incremental content changes per entry, with ranges converted to `PointUTF16` via `Event.Before.Text`. This is O(log n) per replacement, with no full-text sync.
  - Server responses (diagnostics, edits) carry the LSP document `version`, which maps 1:1 to our `Rev`, so they become `Stamped` positions mapped forward. Edits from a code action become `Tx{Actor: Tool, Base: rev}`.
- **Search:** results are a `Search` marker layer computed on a snapshot, with `OnDelete=Remove`.

### 4.17 Long sessions: log compaction and memory

- **Retention horizon** = min(oldest pin, oldest group still in an undo stack within its depth limit). Entries older than the horizon are composed into one "pre-horizon" entry, or dropped.
- Undo depth: per actor, by count (default 1,000 groups) and by bytes of inverse text (default 64 MB per buffer). Old groups fall off, as with CodeMirror's `minDepth` (`history.ts:39`).
- Pins:

| Pin | Released when |
|---|---|
| TurnStart diff base | all hunks reviewed or the user dismisses |
| agent read revs | the turn ends |
| parser/LSP last-synced rev | they catch up |
| LastSave | the next save |

- Inverse text references rope slices, so deleted text shares chunks with old snapshots and nothing is copied.
- **Soak test** (build step 11): 1M random edits by three actors with periodic pins and releases. Heap stays flat (±10%) after warm-up.

### 4.18 Later: block document on the same engine

- `Doc = sumtree.Tree[Block, BlockSummary]`, with `Block{ID, Kind, Text *buffer.Buffer (text blocks), Props}`.
- Cross-block anchors are `(BlockID, marker.ID)`.
- A doc-level Tx is a list of `(BlockID, Tx)` applied atomically, plus block insert/move/delete ops. The doc-level rev is the doc log index.
- Code review across files uses a **multi-buffer view**: excerpts that point into several Buffers, as in Zed's `MultiBuffer` (`multi_buffer/src/multi_buffer.rs:74,857`). It is a view, not a storage change.
- Design the `buffer` package so a Buffer can be embedded and driven by a parent log. Concretely: `Apply` must accept an externally assigned `Rev`/clock. Leave that hook in from step 4.

---

## 5. Invariants to property-test

Every package uses Go's `testing/quick`-style random programs or `rapid`, checked against a **naive model**: `[]byte` text, `[]int` positions, `[][]byte` history.

| # | Invariant | Package |
|---|---|---|
| S1 | For random splice sequences, the items equal the reference slice, and `Summary()` equals a fold over the items | sumtree |
| S2 | All leaves are at the same depth. Node fan-out is within [min,max] except the root | sumtree |
| S3 | A frozen tree is unchanged after any number of `Mutable` edits on its successor (persistence) | sumtree |
| R1 | `rope.String()` equals the model after random `Replace`. Include multi-byte, emoji, ZWJ, `\r\n` and lone `\r` in the generators | rope |
| R2 | Every chunk is valid UTF-8, ends neither inside a rune nor between `\r` and `\n`, and has size in [128,256] except the sole/last | rope |
| R3 | `PointToOffset(OffsetToPoint(o)) == o` for every clipped `o`; same for UTF-16 and runes. A UTF-16 position inside a surrogate pair clips per bias | rope |
| R4 | Summary fields equal a brute-force count: lines, UTF-16, longest line | rope |
| R5 | No chunk degradation: after 1M single-char inserts at random positions, the chunk count is ≤ ⌈len/128⌉+1 | rope |
| C1 | `apply(a∘b) = apply(b)·apply(a)`. `apply(inv(a))·apply(a) = id` | change |
| C2 | `a∘map(b,a) ≡ b∘map(a,b,true)` (same text) for every random pair (CM law) | change |
| C3 | `MapPos(a∘b) = MapPos_b ∘ MapPos_a` for every bias and mode. `MapPos` is monotone in pos | change |
| C4 | The canonical form is unique: equivalent sets compare equal after `New` | change |
| B1 | Snapshot isolation: a snapshot's text never changes, whatever is applied later | buffer |
| B2 | `SnapshotAt(r).Text` equals the model text at r for every retained r. `ChangesSince(r)` applied to it gives head | buffer |
| B3 | **Rebase diamond:** for a non-conflicting stale Tx based at r, `head' == merge3(model[r], head, apply(tx, model[r]))`, where merge3 is a naive line-agnostic reference merge | buffer |
| B4 | A conflicting Tx under AllOrNothing changes nothing: no rev bump, and markers and history untouched | buffer |
| M1 | **Two speeds, one semantic:** for every marker, `Get(id)` equals the creation stamp mapped through the log with its biases and OnDelete | marker |
| M2 | `Query(a,b)` equals a brute-force filter of all markers | marker |
| H1 | With one actor, undo of all groups returns the initial text, and redo of all returns head | history |
| H2 | Selective undo of group g when no later entry overlaps it: `text == apply(L', model_before_g)`, i.e. later edits replayed without g | history |
| H3 | `Undo` then `Redo` of the same group is the identity on text, for any interleaving | history |
| H4 | Human Ctrl-Z never changes bytes that were last written by an agent entry | history |
| D1 | Exact-path hunks applied to the base give head. The background diff gives the same text. The agent-only view's base plus agent hunks gives head | diffbase |
| A1 | Save then load with an unchanged file gives an Exact resolution with identical ranges | anchorstore |
| A2 | Apply random edits outside the editor and reload: if the stored blob is available, the resolution equals live-marker mapping of the same edits | anchorstore |
| E1 | Load(bytes) then Save gives identical bytes, for LF, CRLF, mixed, BOM and UTF-16 inputs (golden + fuzz) | buffer |
| T1 | The `InputEdit`s of an entry, applied to a tree for Before, then reparsed, give the same tree as a fresh parse of After (tree-sitter `Tree.Equal`/s-expression) | hooks |

Fuzzing: `go test -fuzz` on `change.New`, the rebase path (two actors' random edits interleaved with random base revs), and the load/save codec.

---

## 6. Complexity and performance targets

n = bytes, m = markers, k = touched markers, E = log entries between revs, H = hunks. These are **targets** for build-step benchmarks (Apple M-series), not measurements.

| Operation | Complexity | Target |
|---|---|---|
| Open 100 MB UTF-8 file (bulk build) | O(n) | ≤ 400 ms, memory ≤ 1.15·n |
| Single-char insert (rope + log + markers, 100 MB doc, no subscribers) | O(log n + log m + k) | p50 ≤ 5 µs, p99 ≤ 20 µs |
| Keystroke → snapshot published, including sync hooks and 3 views | | ≤ 100 µs (leaves frame budget for layout and paint) |
| Offset ↔ Point ↔ PointUTF16 ↔ rune | O(log n) | ≤ 1 µs |
| `LineStart`/`LineLen`/line count | O(log n) / O(1) | ≤ 0.5 µs |
| Snapshot | O(1) | ≤ 50 ns |
| `ChangesSince(r)` | O(E · avg edits) composed | ≤ 1 ms for E=10k |
| Stale agent Tx rebase | O(E + H) after compose | ≤ 2 ms typical |
| Viewport marker query | O(log m + visible) | ≤ 20 µs for m=1M |
| Selective undo | O(E after group) | ≤ 5 ms for E=10k |
| Exact diff refresh (TurnStart base) | O(edits) | ≤ 1 ms |
| Background line diff, 1 MB file | O(n + D²) worst / histogram typical | ≤ 30 ms, off-thread |
| Reparse after keystroke | tree-sitter incremental | sync ≤ 1 ms or async |
| 1M-edit soak | | heap flat ±10% after warm-up |

---

## 7. The existing Go rope: keep, evolve, or rewrite?

**Rewrite on a B+tree sum-tree, and salvage the pieces.**

| Keep | Drop |
|---|---|
| Its summary fields and the last-line UTF-16 combine maths (`rope.go:40-47,466-481`): the same algebra moves into `TextSummary.Add` | Binary AVL (`rope.go:49-55,414-446`): fan-out 2 means depth ~17 for 100 MB and pointer-chasing on every seek |
| Errors (`ErrInvalidRange`, ...) and the API shape: `Apply` returning a `Change`, `Chunks(yield)`, `WriteTo` | `concat` that merges only leaf+leaf (`:359-373`): the root cause of fragmentation. A B-tree with chunk re-packing at seams fixes it by construction |
| Test cases in `rope_test.go`: port them as R-series examples | Recursive `slice` building `[]byte` (`:536`): replaced by chunk iterators |
| | `uint64` everywhere: use `int` like the stdlib (64-bit on our targets) |

Reasons to rewrite rather than evolve:
1. We need the **generic** tree anyway: for markers, the log index, blocks and diff hunks. One well-tested structure beats two.
2. B-tree bulk build and cache behaviour are much better.
3. Transient mutation is natural with a node owner token, and awkward with AVL rotations.
4. The old code is 640 LOC. Its value lies in tests and maths, not structure.

---

## 8. Build order (each step small and verifiable)

| Step | Deliverable | Done when |
|---|---|---|
| 1 | `sumtree`: Tree, Cursor, Seek, Split, Concat, Splice, FromSlice, Mutable/Freeze | S1–S3 pass at 10⁵ random ops. Benchmarks recorded |
| 2 | `rope` on sumtree: chunks, TextSummary, conversions, lines, fwd/rev iteration, ByteCursor | R1–R5 pass. Old rope tests ported. Generic-vs-specialised benchmark decides §4.3 gate. 100 MB load benchmark |
| 3 | `change.Set`: New/canonical, Apply/Inverse, Compose, Map, MapPos (modes), MapSorted, Overlaps | C1–C4 pass. Fuzz target runs 10 min clean |
| 4 | `buffer`: Open/Save (EOL, BOM, encodings, read-only), Rev, log, Tx at head, snapshots, Events, Pins, SnapshotAt, ChangesSince | B1, B2, E1 pass |
| 5 | `marker`: gap-encoded interval tree, Apply, Query, Get-by-stamp; `selection.Set` with foreign-bias rules | M1, M2 pass. 1M-marker benchmark |
| 6 | `history`: per-actor groups, grouping rules, Undo/Redo, UndoGroup, UndoTurn, Preview | H1–H4 pass |
| 7 | Rebase of stale Tx with policies and Conflict payloads. ACP `read_text_file`/`write_text_file` adapter (rev bookkeeping + diff) | B3, B4 pass. Simulation: a human typing bot plus two agent bots writing full-file content for 10 min, with zero invariant violations |
| 8 | `diffbase`: exact path, background canonical diff, AgentOnly review base, Accept/Reject | D1 passes. Visual check in the toolkit spike |
| 9 | `anchorstore`: blob store, git blob lookup, re-anchoring ladder | A1, A2 pass. Corpus test: replay real git history of this repo, anchors on commit N resolved at N+k, report the Exact/Mapped/Fuzzy/Orphan rates |
| 10 | Hooks: tree-sitter subscriber (sync budget + async), LSP incremental sync with UTF-16, stamped LSP results | T1 passes. gopls round-trip on a CRLF file and an emoji-heavy file |
| 11 | Compaction and limits; soak test | Soak target met |

Steps 1–3 are pure data structures with no UI and can proceed before the toolkit decision. A thin toolkit spike (Gio vs Fyne) can start after step 4 using `Snapshot` only.

---

## 9. Open questions for Piyush

1. **How do agents write files in the harness?** Through ACP `fs/write_text_file` (we see the content and know the read rev), or directly to disk (CLI agents; we only see a watcher event and must guess the base and author)? This decides how often we can rebase exactly.
2. **Conflict default for agent patches:** all-or-nothing plus retry (recommended), or apply-non-conflicting? Can the harness feed a `Conflict` back into the agent's turn automatically?
3. **Ctrl-Z scope:** confirm that Ctrl-Z never undoes agent edits, and that only "Undo turn" or per-hunk reject touches them. (Zed puts agent transactions in the same buffer history; I did not verify how its Ctrl-Z behaves across them.)
4. **Undo turn when you edited inside agent output:** keep your edits and report them (recommended), or refuse until resolved?
5. **Where do comments and blobs live?** `.doctalk/` in the repo (shareable with other people via git, but noisy) or per-user app data? Should comments be shareable at all?
6. **Raw line endings:** OK to store CRLF raw and treat lone `\r` as a non-break (diverging from LSP for those rare files)?
7. **Invalid UTF-8:** read-only (recommended), or lossy with an explicit "convert" action?
8. **cgo for tree-sitter:** acceptable for distribution and cross-compiling to other people's machines? (Pure-Go tree-sitter runtimes exist but lag.)
9. **Crash safety / hot exit:** should the log be journalled to disk so unsaved buffers and undo survive a crash?
10. **Size ceiling:** is 100 MB the target, or should we plan for multi-GB logs (would need lazy/mmapped chunk loading)?
11. **Remote agents:** will an agent on another machine ever edit a live buffer over the network (not via files)? The central-authority model extends to that (it is a server), but it changes the API surface (serialisable Tx/Rev).

---

## 10. What I could not determine from the refs

- Helix's text storage is the external `ropey` crate, which is not cloned, so §2.1's Helix row comes from the call sites only.
- The xi author's later retrospective judgement on the CRDT ("too complex for the benefit") is from memory. It is not in `refs/`. The engine's complexity is visible in `engine.rs` (`rebase`, `compute_transforms`, `:810-900`).
- CodeMirror's central-authority collab (`@codemirror/collab`) is not cloned. §2.9's CodeMirror row is inferred from `ChangeSet.map` and the history's mapping of foreign changes.
- How Zed's editor Ctrl-Z treats agent transactions relative to user ones was not traced (`crates/editor`, `crates/agent_ui`).
- No performance numbers here are measured. §6 lists targets to verify in build steps 1–2.
