# 11. The editor's surface, and the interface the harness sees

Written 2026-11-19 by Claude. Design study, no production code. `ARCHITECTURE.md` and
`RULINGS.md` win where this note disagrees. Read with notes 02, 03, 05, 06, 08, 09.

Evidence labels: **source** = read in `refs/` or on a primary page today (by me or by a survey
agent whose claim I re-checked); **survey** = reported by a survey agent from source, not
re-checked by me; **unverified** = memory or a page that did not load. Zed (GPL) and Helix (MPL)
are cited for ideas and file paths only.

## 0. One screen

**The shape.** At rest the window shows four things: the text, one dim header line
(`path › symbol`), one status strip with at most four counters (session, changes waiting,
comments in the batch, tasks failed), and nothing else. Everything else is summoned by a key
and leaves when used. No tab strip, no always-open tree, no minimap, no toasts, no popups that
were not asked for. The second pane, when present, is a composite document (review, tour,
references, failures, search results): one structure for every "list of places".

| Item | Decision | Replaces the conventional feature with |
|---|---|---|
| Tabs | **Refused** (first release); revisit after two weeks of use | Recent-first switcher, back/forward, one optional split |
| File tree | **In, but not as the default view** | A changes-first panel: "needs you", "yours", "recent", then all files |
| Breadcrumbs | **In**, as one header line | The same `path › symbol` header a composite excerpt has; click opens the symbol picker |
| Syntax highlighting | **In** | tree-sitter (C runtime, cgo) behind our own `syntax` interface; pure-Go runtime as fallback |
| Quick open, command palette, go to line, go to symbol in file | **In**, as one input box with prefixes | - |
| Back / forward | **In** | Marker-based history, shared with note 08's jump list |
| Find and replace in file | **In** | - |
| Project search | **In** (list first; composite at M4) | Results are a composite document, editable in place |
| Splits | **In: two panes at most** | Grid layouts refused |
| Session restore | **In** (views, scroll anchors, unsent batch) | Autosave on idle instead of a hot-exit journal |
| Indent, brackets, comment toggle | **In** | - |
| Format on save | **In for Go** (`go/format`, in process); other languages later | - |
| Gutter diff against a base | **In** | Base is "session start" when attached, else HEAD |
| Running processes | **Linked, not owned** | One counter; failures become a composite document of references |
| Harness port: `Show`, `Resolve`, events | **In** | The harness never drives panes; it asks for a view of something |
| References from chat | **In** (strict extraction plus the turn's structured data) | Fuzzy matching only on request, never by default |
| Folding, expand selection, text objects | Later (right after syntax; small) | - |
| Diagnostics, completion, hover, definition, references, rename | Later (M5, opt-in servers) | Before M5: failures from the processes the agent already ran |
| Blame, file history, merge conflicts | Later | Built on the `review/gitobj` reader |
| Staging and commit UI | **Refused** | Review marks; commit stays with the agent or harness |
| Integrated terminal | **Refused** | The harness owns terminals; the editor links into them |
| Debugger, extensions, settings UI, theme market, minimap, notifications, welcome page | **Refused** | A settings file, two themes, the command table, the harness port |
| Screen reader support | Later, and honestly hard on Gio | Keyboard-complete from the first release |

**The five questions only Piyush can answer** (detail in §9):

1. **Is the harness staying on Fyne?** If yes, the editor is a separate process and "inside the
   chat view" means "in an editor pane beside the chat". Recommendation: accept that now; decide
   after the wow gate whether the chat view moves onto the editor's surface.
2. **No tab strip and a changes-first panel: will you try it?** Recommendation: yes, for two
   weeks on this repo; add a one-row strip only if you miss it.
3. **C code in the editor process for syntax (tree-sitter through cgo)?** Recommendation: yes,
   after a two-day bake-off against the pure-Go runtime behind the same interface.
4. **May the harness tell agents how to cite** (`path:line-line`, and a list of references at
   the end of a turn)? Recommendation: yes. It makes strict extraction enough.
5. **Will the harness emit boundary events** (turn started, turn ended, task started, task
   exited) promptly and expose task output by a stable id and byte span? Recommendation: yes;
   the editor then takes its own snapshots and nothing else is asked of the harness.

## 1. What "zen simple" means here, as rules

The four named pains map to rules that every item below is judged against.

| Pain | Rule |
|---|---|
| Attention fragmentation | **A1.** Nothing appears, moves or changes colour unless he acted, or a state changed that he must act on. State is shown as a count in a fixed place, never as a toast. **A2.** At most four counters in the strip. A fifth needs one removed. |
| Walls of text | **A3.** Every list of places is a composite document with an order that has a stated reason (lane, message order, output order). Prose is bounded and hideable (note 06). |
| Going to chat to act | **A4.** Anything he can react to (code, a review unit, a failure, a reference) takes a comment in place, and the batch goes with one action. |
| Agents writing with impunity | **A5.** Every agent write is visible as a change mark and lands in a ledger he can complete. No surface feature may hide, reorder away or pre-approve a change (R14). |

A consequence the brief does not state: an inventory "far beyond his list" is itself the thing
zen forbids. So the default answer in §2 is *later* or *refused*, and an item gets in only if
the first release is not usable beside an agent without it.

**First usable release** means: Piyush can do a day's work on this repo with the harness beside
it, without opening another editor for anything except language-server features. That is M1 and
M2 plus the surface slices S1 to S5 in §8.

## 2. Inventory and decisions

Columns: decision (**R1** first usable release, **L** later, **X** refused); why; what it rests
on in the engine; what it asks of the harness ("-" = nothing).

### 2.1 Getting around

| Item | Dec. | Why, against zen and agents | Engine | Harness |
|---|---|---|---|---|
| Quick open (files) | R1 | The replacement for tabs and tree; must be instant. Ranks: open buffers, files changed by the session, recent, then the rest. | File index on the server (note 09), fuzzy matcher, picker widget | - |
| Command palette | R1 | What lets everything else stay hidden. Lists the command table with bindings. | Command table (`view/command.go`), `when` contexts (note 08) | Harness commands may register as entries (later) |
| One box, prefixes | R1 | One entry point, not four. Empty = files, `>` commands, `@` symbols in file, `:` line, `#` text in project. VS Code uses `@`, `:`, `#` for symbols, line, workspace symbols (source: `gotoSymbolQuickAccess.ts:50`, `gotoLineQuickAccess.ts:25`, `symbolsQuickAccess.ts:38`); Sublime's Goto Anything is the single-box original (unverified). | Picker | - |
| Go to symbol in file | R1 | Needs the outline from the syntax tree (§3). | `syntax.Outline` | - |
| Go to symbol in workspace | L | Needs the shared symbol index of note 04. | Symbol index keyed by content hash | - |
| Back / forward | R1 | With no tabs, history is how you return. Entries are markers, so agent edits above do not misplace them. VS Code replaces the top entry only for the same editor with an identical selection and caps at 50 (source: `historyService.ts:1483,1805`); Helix records only explicit jumps (survey). We take Helix's rule (a jump is a command flagged as a jump, plus any cross-file move) with VS Code's truncation on push. | Marker layer; note 08 jump history service | - |
| Recent-first switcher | R1 | Ctrl-Tab, hold to cycle. Also lists composite documents. | View registry | - |
| Find / replace in file | R1 | Regexp is Go's RE2: no backreferences, linear time, which is the right trade when a pattern may run on an agent-written 50 MB file. | Rope reader, decoration layer, multi-cursor | - |
| Project search | R1 list, M4 composite | The result is a "list of places", so it is a composite, editable in place. Before M4 it is a picker list with preview. | Server-side search stream (note 09), composite | - |
| Work-queue motions | R1 | Next/previous unreviewed unit, comment, change mark, failure. **This is where "rapid moving around" pays off here**, more than vim parity: with agents most movement is between things that need him. | Ledger, comment book, change-mark layer, composite item kinds | - |
| Vim, emacs, JetBrains keymaps | per note 08 | Unchanged. | - | - |

### 2.2 Structure of the window

| Item | Dec. | Why | Engine | Harness |
|---|---|---|---|---|
| Tabs | X (R1) | A tab strip is N titles and N dirty dots asking for attention, and it tracks "what I opened", which stops being the working set once agents choose the files. VS Code ships `showTabs: none` and Helix defaults to no buffer line; both lean on a picker and history (source: `workbench.contribution.ts`; survey: `helix-view/src/editor.rs`). **Weak point:** tabs give spatial memory ("third from the left"); the switcher does not. If two weeks of use show he misses it, add a one-row strip of pinned views only. | - | - |
| Splits | R1, two panes | Code on one side, a composite on the other, is the whole use. Grids multiply focus targets. | Pane layout (new `ui/`), one `DisplaySource` per pane | - |
| Session restore | R1 | Reopen views, scroll anchors `(item, marker, row, dy)`, the unsent comment batch. The client already holds everything (R5). | Durable anchors (note 01), comment journal | - |
| Autosave | R1 | **Opinion:** a long-lived dirty buffer is the hazard in this workflow, because the agent reads disk, not the buffer. Save on idle and on focus loss through R12's conditional `Replace`; a refused save is a counter, not a dialog. This removes most of the need for a hot-exit journal (VS Code `files.hotExit`, source). | Save state machine (note 10), in-doubt set (R13) | - |
| Unsaved-text recovery after a crash | L | Only if autosave proves insufficient; R8 says no journal unless something reads it. | - | - |
| Minimap | X | Decoration. Scrollbar ticks for change marks, comments and failures carry the information (note 05). | - | - |
| Notifications, welcome page, activity bar, panels that open themselves | X | Rule A1. | - | - |

### 2.3 Code

| Item | Dec. | Why | Engine | Harness |
|---|---|---|---|---|
| Syntax highlighting | R1 | Unreadable without it; see §3. | `syntax` package, per-line colour cache (colour is not in the layout key, note 05) | - |
| Breadcrumbs | R1, one line | VS Code's bar is a row of dropdowns fed by the language server's document symbols (source: `breadcrumbsModel.ts:9`). Here it is the composite excerpt header reused for a file view, fed by the syntax tree, so it works with servers off. Click or key opens `@`. | `syntax.Enclosing(offset)` | - |
| Sticky context lines | X | The header already names the enclosing symbol; a stack of pinned lines is moving furniture. | - | - |
| Indentation, bracket match, auto-pair, comment toggle | R1 | Table stakes. Indent from the previous line plus bracket depth first; tree-based indent queries later. | Buffer, syntax | - |
| Format on save | R1 Go, L others | `go/format` in process costs nothing. Other formatters are external commands run on the server with a conditional write. | Tx from a diff, per-actor undo (actor "formatter") | - |
| Folding | L (S6) | The row tree already holds folded runs. Fold ranges come from the tree. Review lanes already cover the main "hide this" need. | Row tree, `syntax.Folds` | - |
| Expand selection, text objects | L (S6) | Needed by note 08's vim slice and note 06's `]`. | `syntax.Enclosing` | - |
| Diagnostics | L (M5) | **Before M5 the replacement is §6:** the agent already ran the build and the tests; their failures become references. That covers most of what squiggles would say, without a server. | Decoration layer, composite | Task events |
| Completion | L (M5), manual trigger by default | An uninvited popup on every keystroke breaks A1, and in this workflow he types comments and small fixes. | LSP client | - |
| Hover, signature help | L (M5), on key | Same. Shown as a peek item (note 06 §7.4), not a floating box. | Composite peek | - |
| Go to definition | L; syntax fallback at S7 | Fallback: symbol index plus text search (note 04). Result opens as a peek item or pushes history. | Symbol index, LSP | - |
| Find references | L (M5) | Result is a composite. Before M5: `#identifier` project search. | Composite | - |
| Rename | L (M5); **the agent path first** | Comment "rename this to X", send, and the review *proves* the result is rename-only (note 02 verifiers). That is stronger than a server rename nobody checks. | Verifiers | - |
| Code actions, inlay hints, code lens, snippets, emmet | X for now | Each is a new thing on screen. Reconsider one by one after M5. | - | - |
| Debugger | X | A second product. The harness or a terminal owns it. | - | - |

### 2.4 Version control

| Item | Dec. | Why | Engine | Harness |
|---|---|---|---|---|
| Gutter change bars against a base | R1 | Base is the session's start when attached, else HEAD. Separate from "changed since you saw it" marks (note 05). | Line diff on the client (note 09), `gitobj` | Boundary events (Q5) |
| Review of a change set | M2 | The core. | Ledger | - |
| Staging, commit, branches, stash | X | Staging is "which of these changes do I accept", which review marks answer with proof. Commit and branches are the agent's or the harness's job. Later, at most one command: "commit what is fully reviewed", sent to the harness. | - | Would own it |
| Blame | L | One dim line on demand, not a column. Needs history walking in our own reader (R9: no git spawn on the truth path; blame is not truth path, but one reader is simpler). | `review/gitobj` | - |
| File history | L | A composite of diffs, newest first. | Composite Diff mode | - |
| Merge conflict markers | L | Highlight and "take this side" commands. Real merges go to the agent, then to review. Buffer-level conflicts between human and agent are already M1. | Syntax-free scanner, Tx | - |

### 2.5 Files

| Item | Dec. | Why | Engine | Harness |
|---|---|---|---|---|
| Changes-first panel | R1 | **A full tree answers "where is everything". Beside an agent the question is "what needs me".** Sections, in order: *Needs you* (files with unreviewed agent changes, grouped by session, with a count), *Yours* (files you changed), *Recent*, *All files* (the tree, collapsed, listed lazily). Hidden until summoned. No editor surveyed leads with changed files; each keeps them in a separate source-control panel (survey). | Ledger counts, buffer state, history, server directory listing on expand (the attack on note 09 called a full tree mirror over-built) | Session list for grouping |
| Create, rename, move, delete | R1, as commands | From the palette or the panel; each a conditional operation (R13: create and rename have their own retry rules). | Server file ops | - |
| Watch and reload | R1 | Clean buffer: disk change becomes a Tx by actor Disk, with change marks. Dirty buffer: rebase or visible conflict (note 01), never a prompt that blocks. | Buffer rebase, poll plus watch (R5, R13) | - |
| Large files | R1 | Rope handles size. Above a threshold, syntax and wrap are off and the header says so. VS Code uses 20 MB or 300k lines, and skips tokenising lines over 20k characters (source: `textModel.ts:189`, `editorConfigurationSchema.ts:94`); start with the same numbers. | Rope, R2 long-line limits | - |
| Binary files | R1 | Not editable. Shown as a card: size, hash, type. Same as the review's opaque lane. | - | - |
| Encodings | R1: UTF-8 and raw bytes only | Invalid bytes are kept and shown escaped (note 01). A UTF-16 or Latin-1 file opens read-only with a label. Conversion later. | Byte-exact buffer | - |
| Line endings | R1 | Kept as found; shown in the strip only when mixed. | Note 01 | - |

### 2.6 Processes, terminals, tests

| Item | Dec. | Why | Engine | Harness |
|---|---|---|---|---|
| Task list and status | R1 (S5) | One counter; a list in the panel. See §6. | - | Task events |
| Failures as references | R1 (S5) | See §6. | Resolver, composite | Output by id and span |
| Terminal | X | The harness has libghostty-vt terminals. A second terminal here splits attention and duplicates a hard piece of software. | - | `Reveal` |
| Task definitions, run configurations | X | VS Code's `tasks.json` and JetBrains run configurations put process ownership in the editor. Here the machine and the session belong to the harness. | - | Owns them |
| Run test at cursor | L | The editor proposes a command (from a syntax query naming the test); the harness decides where it runs. | `syntax` | `TaskControl(run)` |

### 2.7 Everything else

| Item | Dec. | Why |
|---|---|---|
| Settings | R1: one file, reloaded on save, opened from the palette | A settings UI is a second application. |
| Themes | R1: light and dark, following the OS | Token classes map to about 16 colours. A theme file format later; no market. |
| Fonts | R1: one family and size, zoom keys | Gio has no hinting or subpixel AA (STATE); pick a font that survives that. |
| Accessibility | Keyboard-complete R1; contrast checked; screen reader L | Gio has no desktop screen-reader support (STATE, spot-checked). Real support likely needs the own Cocoa layer. ARCHITECTURE question 8 stays open. |
| Extensions | X | The extension points are the command table, the settings file, the harness port and the `dt` command line. A plugin API freezes internals that are still being attacked weekly. |
| Spell check | L | For comments and prose blocks only. |
| Remote editing | Note 09 | Unchanged. |

## 3. Syntax

### 3.1 What rests on the tree, and what must not

Rests on it: highlighting, the header's enclosing symbol, outline, folds, expand selection, text
objects, indent, excerpt context "symbol" (note 06), test-at-cursor.

Must not rest on it:
- **The ledger.** Structure is annotation only (note 02 point 3, R14). A parser crash or a wrong
  tree may lose colour, never a change.
- **M3's Go symbol units.** `go/parser` and `go/ast` are already planned, are pure Go, and give
  better Go structure than a generic grammar. The brief lists "symbol units" as resting on the
  syntax engine; for Go that is wrong and should stay wrong. Tree-sitter supplies units for
  other languages later.

So the syntax engine is a comfort layer. That lowers the bar for choosing it and sets the rule
for its failure: degrade to plain text for that buffer, say so in the header, never block.

### 3.2 The options

| | tree-sitter C runtime via cgo | Pure-Go tree-sitter runtime | Hand-written per language | Semantic tokens from servers |
|---|---|---|---|---|
| Candidate | `tree-sitter/go-tree-sitter` | `odvcencio/gotreesitter` | `go/scanner` + `go/parser` for Go; own lexers elsewhere | gopls, rust-analyzer, ... |
| Licence | MIT (source) | MIT; default bundle includes four copyleft grammars, excluded by a build tag (source) | BSD (stdlib) / ours | n/a |
| Maturity | C runtime: a decade in Neovim, Helix, Zed. Go binding: 35 commits, small (source) | Created 2026-02; about 5,000 commits in nine months; 585 stars (source). One main author as far as I can tell (unverified). Young. | stdlib is solid; ours would be new | Varies per server |
| Incremental | Yes: edit the old tree, reparse, unchanged subtrees reused | Claimed, with 186 µs for a one-byte edit in its own benchmark (survey of `BENCH.md`); no comparison with C published | No. `go/parser` reparses the file. | gopls: full and range, no delta, off by default because it needs type checking (survey of gopls source and docs) |
| Full-parse speed | Baseline | About 3x to 5x slower (its own figures; four fixtures; some small grammars far worse) (survey) | Go: fast enough off-thread (estimate: tens of ms for a 300 kB file; not measured) | Hundreds of ms after a cold type check (unverified) |
| Broken code (an agent mid-rewrite) | Error recovery keeps a usable tree | Same algorithm, if the port is faithful (not checked) | `go/parser` gives up early; colour would flicker | Often no answer until it parses |
| Grammar supply | One Go module per grammar (`.../bindings/go`), all MIT for the common languages (survey) | 206 bundled, generated from the same `parser.c` tables; 119 external scanners ported to Go by hand (source) | One language at a time, by us | One server per language, each opt-in |
| Queries | Same `.scm` files | Same `.scm` files | n/a | n/a |
| Build | cgo. A C compiler is already needed for Gio on macOS. Cross-compiling needs a C cross toolchain. | `go build` | `go build` | - |
| In-process risk | C parsing agent-written bytes inside the process that holds review marks. Grammar external scanners are hand-written C. Objects need explicit `Close` (source: README) | Memory-safe. Risk is wrong trees, hangs, or abandonment. | None | Separate process |

Query files, since highlighting needs them as much as grammars: the grammar repositories ship
`queries/` under MIT (checked for tree-sitter-go only; survey). nvim-treesitter is Apache-2.0
but uses Neovim-specific predicates. Helix's are MPL and Zed's very likely GPL (unverified):
neither is copied. We write and own the capture-to-theme mapping.

### 3.3 Recommendation

**Primary: the tree-sitter C runtime through the official cgo binding. Fallback: the pure-Go
runtime behind a build tag. Both sit behind our own `syntax` interface, and Go's own parser
stays the source of Go symbol units.**

Reasons:
- Only the C runtime has years of proof at exactly the hard case: incremental reparse on every
  keystroke with broken input.
- The cost that usually argues against cgo (needing a C compiler) is already paid.
- Both runtimes consume the same grammars and queries, so the choice is reversible at the price
  of one adapter (about 400 lines each).
- The server binary (`dtserver`, note 09) must stay pure Go so it can be copied to any machine.
  It does not highlight; if it later indexes symbols for non-Go languages, it uses the pure-Go
  runtime. That is a second reason to keep the fallback alive from the start.

Where this recommendation is weak, plainly:
- C in the client process contradicts the spirit of R9 ("do not execute the reviewed party").
  It parses, it does not execute, and nothing on the truth path reads the tree; but a crash in a
  C scanner takes down the window that holds unsaved review state. Mitigations: marks and
  comments are journalled before any parse; a per-buffer watchdog; grammars with external
  scanners are admitted one by one.
- The pure-Go runtime may already be good enough, and it is memory-safe. I could not judge its
  correctness from a README. **So decide by measurement:** a two-day bake-off on this repo and
  on `refs/` (large TypeScript, generated files): tree equality by s-expression against the C
  runtime after random edit sequences (test T1 of note 01), reparse time per keystroke, memory,
  behaviour on truncated files. If the Go runtime matches trees and stays under 1 ms for a
  one-line edit on a 10k-line file, flip primary and fallback. Sizes: 600 lines of harness.

Refused as the base: semantic tokens (they need a server that is off by default, and gopls has
no delta); they may overlay colours later when a server is on. Refused: hand-written lexers for
many languages (a second project).

### 3.4 Design sketch

```go
package syntax

type Tree interface {                      // immutable; belongs to one buffer revision
    Rev() buffer.Rev
    Spans(r text.Range, emit func(text.Range, Class))   // highlight classes, in order
    Enclosing(off int, emit func(Node) bool)            // innermost first
    Outline() []Symbol                                   // name, kind, range, depth
    Folds() []text.Range
    Errors() []text.Range
}
type Engine interface {
    Parse(ctx context.Context, lang Lang, snap buffer.Snapshot, old Tree, edits []buffer.InputEdit) (Tree, error)
}
```

- One parser goroutine per buffer holds `(tree, rev)`. A Tx emits `InputEdit`s (note 01
  already precomputes them). The goroutine folds pending edits and reparses on an O(1) snapshot.
- **Paint never waits.** A frame uses the newest tree at or before the painted revision. If the
  tree is older, cached colours for unchanged lines are reused and edited lines keep their old
  colours shifted by the edit. Colour may be stale by one parse; geometry never is, since colour
  is not in the layout key.
- **Spans are computed for the viewport only** (a query over a byte range), cached per line by
  tree generation. No marker per token.
- **Agent rewrites.** A whole-file replacement arrives as a diff (the buffer already turns disk
  changes into minimal edits), so reuse stays high. A true rewrite is a full parse: off-thread,
  cancellable when a newer revision lands, with the old colours kept until it finishes. During a
  streamed rewrite the file is broken for seconds; error recovery keeps most colours steady,
  which is the practical argument against `go/parser` for highlighting.
- **Limits.** Over the large-file threshold, or a parse over 250 ms twice running: syntax off
  for that buffer, stated in the header, one command to retry.
- Injected languages (code fences in Markdown, script in HTML): later.

Size: interface, scheduler, caches, theme mapping 1.6k; cgo adapter 0.4k; pure-Go adapter 0.4k;
outline, folds, enclosing, brackets, indent 1.0k; queries for Go, Markdown, JSON, YAML, TOML,
shell first.

## 4. The harness-facing interface

### 4.1 The hard fact first

The brief says the editor may be "a library inside the harness". With the harness on Fyne and
the editor on Gio that is not possible for the window: both own the macOS main loop (STATE,
Gio viability check). **Corrected 2026-11-20: possible on macOS** (Gio's NSView
reparented into the Fyne window; see the spike at the end of this note). Three real arrangements:

| Arrangement | Window | Transport | When |
|---|---|---|---|
| A. Separate process, same desktop | Editor's own window, placed beside the harness | Unix socket, note 09's frame codec | **Now** |
| B. Core as a library, window separate | Harness links `text`, `review`, `comments`, the resolver (no UI) to draw chips and counts itself; views still open in A's window | Go calls for the core, socket for views | When the chat wants resolved chips without a round trip |
| C. One process | Harness UI built on the editor's surface port | Go calls | Only if the harness leaves Fyne (question 1) |

The interface below is the same in all three: Go interfaces whose every argument is plain data,
so the socket form is a mechanical encoding (R5: local mode serialises too). Rendering the
editor off screen into a Fyne image was considered and refused: input methods, focus and
accessibility would all be faked.

### 4.2 Vocabulary: one noun

```go
type Ref struct {
    Workspace WorkspaceID
    Path      string     // workspace-relative; "" when only a symbol or quote is known
    Lines     *LineRange // 1-based, inclusive; nil = whole file or unknown
    Rev       Rev        // what the author saw: snapshot id, blob hash, or zero = unknown
    Symbol    string     // optional
    Quote     string     // optional: the text the author quoted
    Label     string     // <= 80 chars of the citing text, shown dim in the header
    Origin    Origin     // ToolCall | Diff | Output | Prose; plus session, turn, byte span in the source text
}
```

A `Ref` is a claim by someone about a place. It is never trusted: the editor resolves it and
reports what it found (§5.3).

### 4.3 Calls the harness makes on the editor (three)

```go
type Editor interface {
    // Show opens or focuses a view. Idempotent on ShowRequest.ID.
    Show(ctx context.Context, r ShowRequest) (ViewInfo, error)

    // Resolve checks references and returns their states. No UI, no side effects.
    // Text, if set, is extracted first (strict tier unless Fuzzy is set).
    Resolve(ctx context.Context, r ResolveRequest) (Resolution, error)

    // Subscribe delivers editor state. Replays current state first; state, not a log.
    Subscribe(fn func(EditorEvent)) (cancel func())
}

type ShowRequest struct {
    ID     string       // caller-chosen; the same ID focuses the existing view
    Kind   ShowKind     // File | Refs | Review | Tour
    Ref    Ref          // File: open at the range
    Refs   []Ref        // Refs: a composite in exactly this order
    Scope  ReviewScope  // Review/Tour: Session | Turn | Range{Base, Head} | Working
    Order  Order        // Importance (default) | AsPresented | Chronological
    Title  string
    Where  Placement    // Main | Side (default for composites) | Background
}
```

- **Open a file at a range:** `Show{Kind: File}`.
- **Open a composite from ordered references:** `Show{Kind: Refs}`. Misses stay in the list as
  one-line items.
- **"Show me":** `Show{Kind: Review or Tour, Scope: ...}`. The harness turns his words into a
  scope; the editor builds the ledger itself from objects and snapshots it verified (R9). The
  harness names ids; it never supplies the diff. "Sorted" is the lane order (M3); before M3 the
  order is the ledger's and the view says so.
- **Editor events** (all state): `Focus{Ref}` (what he is looking at, so the harness can offer it
  as context), `ReviewProgress{Scope, Reviewed, Total, Blocked}` (a badge on the session),
  `BatchState{Session, Open, Sent, Uncertain}`, `ViewClosed{ID}`.

Deliberately absent: closing views, moving panes, setting selections, scrolling, injecting text.
The harness asks to see something; where and how it appears is the editor's business (A1).

### 4.4 Calls the editor makes on the harness (`agentport.Port`, three additions)

Existing (built): `Sessions`, `Send` (a sealed comment batch, at-most-once, R1), `Subscribe`,
`Answer`. "Receive a batch of comments for a session" is `Send`; nothing new is needed.

Additions:

```go
// Reveal asks the harness to show something it owns: a transcript turn, or a span of task output.
Reveal(ctx context.Context, l Link) error
// TaskControl: Stop | Rerun | Run{proposed command}. The harness may refuse.
TaskControl(ctx context.Context, id TaskID, a TaskAction) error
// Output reads task output by byte span, for extraction only. The editor does not store it.
Output(ctx context.Context, id TaskID, span Span) ([]byte, error)
```

New event kinds on the existing `Subscribe`:

| Event | Fields | Used for |
|---|---|---|
| `TurnStarted`, `TurnEnded` | session, turn | The editor takes a working-tree snapshot at each (question 5). That makes `Rev` real and "since session start" exact (ARCHITECTURE question 3) without the harness doing it. |
| `Task` | id, session, turn, title, command, state, exit code, started, ended, output length, optional structured results | §6 |
| `Refs` | session, turn, ordered `[]Ref` from structured sources (tool-call locations, diffs, resource links) | §5 |

### 4.5 The same thing with no harness

`dt open path:line`, `dt show --review HEAD~3..`, `dt refs < file` speak the same socket to a
running editor. That gives every terminal and script the interface the harness has, and it is
the standalone mode's whole integration story. The port is a `Noop` (note 03 §3.9).

### 4.6 Failure and trust

- Every `Show` and `Resolve` argument is untrusted text that may come from an agent. Paths are
  confined to workspace roots after symlink resolution; nothing is executed; sizes are capped.
- Editor not running: the harness starts it and retries `Show` with the same ID.
- Harness gone: the editor keeps working; the batch is held (note 03); counters show
  "detached", not zero.

### 4.6a The known host profile: keys the harness keeps (2026-11-21, stream D)

Piyush's harness keeps, while the editor has the keyboard: **Cmd-K** (its command palette),
**Cmd-1..9** and **Cmd-Option-1..9** (quick-switch navigation); on Linux the same with Ctrl
(the port's `cmd`). The embedded editor's presets (VS Code, JetBrains; R47) use none of
them; `cmd/miniharness` reserves exactly this set, so the reference host meets the real
collision. A host may still bind any command anywhere else, run any command itself, and turn
capture on for a view to give it every key (the standalone keymap). API: `embed/README.md`,
"Keys and commands".

### 4.7 Left to the harness, on purpose

Sessions and their lifecycle; transcripts and the chat view; machines; terminals and process
lifecycle; permission prompts; turning "show me" into a scope; drawing reference chips in chat;
notifications outside the editor window; anything about cost and usage.

## 5. References from chat

### 5.1 Sources

| Source | What it gives | Precision | Order it implies |
|---|---|---|---|
| ACP `tool_call.locations{path,line}` | Files and lines the agent read or wrote | Exact path; line often a start only | Time |
| ACP diffs `{path, oldText, newText}` | Exactly what changed | Exact, and carries its own quote | Time |
| `resource_link` blocks | Files the agent points at | Exact path | Message |
| Terminal output attached to a tool call | Compiler and test locations | Good with matchers (§6) | Output |
| Prose: `path`, `path:line`, `path:line-line`, `path#L10`, Markdown links | A place the agent wants him to look | Good when the file exists | **Message** |
| Prose: symbols (`pkg.Func`, `Type.Method`) | An intent | Ambiguous without an index | Message |
| Prose: quoted code (inline and fenced) | Its own verifier | Exact when found verbatim | Message |
| Prose: commit ids | A change set | Exact when it resolves uniquely in the object store | Message |
| Prose: test names | A function and maybe a result | Good with the index and task results | Message |

### 5.2 Default and fallback

**Default: order from the prose, precision from the structure.** The message is the agent's
argument, and he wants it "in the order the message presented". So the list is what strict
extraction finds in the message, in text order; each item is then sharpened by the turn's
structured data. Example: the message says `view/wrap.go`; the turn edited lines 120-180 of it;
the excerpt is that hunk in Diff mode, not line 1.

**Fallback, when the message cites nothing:** the turn's structured references, edits first then
reads, in time order, under a header that says "the agent did not cite; these are the places it
touched". For a whole turn (the button on a turn rather than a message) this list is appended
after the cited ones, de-duplicated, so the view is complete for that turn.

**"Fuzzy" is the weak word in the request.** Fuzzy matching opens the wrong code with a
confident face, which is the failure this project exists to avoid. What he wants is tolerance
for sloppy citations, and that is better served by:
1. strict extraction with honest states (below);
2. the citing convention in the system prompt (question 4), which costs one paragraph and
   removes most sloppiness at the source;
3. a "look harder" action on a miss or on the whole message, which runs the loose tier (suffix
   match on paths, case-insensitive symbols, whitespace-normalised quotes) and labels every
   result "approximate".

Extraction patterns: the path-and-suffix forms VS Code's terminal link detector accepts are a
good tested set (`foo:339:12`, `foo(339,12)`, `"foo", line 339`, `foo#339`; source:
`terminalLinkParsing.ts:75-134`, MIT, portable with attribution). It also shows the validation
rule to keep: a candidate is a link only if the file exists (`terminalLinkResolver.ts:51`), with
caps of 10 links per line and 1,024 characters.

### 5.3 Resolution, including "the file changed since"

Each prose reference carries the turn it came from; the turn has a snapshot `Rev` (§4.4).

1. **Find the file at `Rev`.** Not there: try now. Renamed since: follow the ledger's rename
   atom. Neither: state `not found`.
2. **Read the cited lines at `Rev`.** If the message quoted code near the citation, check the
   quote against those lines. A mismatch means the agent's line number was wrong even when it
   wrote it: search the file at `Rev` for the quote; one hit corrects the range (state
   `corrected`), none leaves `unverified line`.
3. **Carry the range to now.** If the buffer's revision log covers `Rev`, map through it
   (exact). Otherwise diff blob-at-`Rev` against now and map through the hunks.
   - untouched: state `exact`, Live excerpt;
   - overlapped by a later edit: state `changed since`, shown in Diff mode against `Rev` with a
     key for Pinned (what the agent saw);
   - range deleted: state `deleted`, Pinned only.
4. **No `Rev` at all** (no snapshot, old transcript): use the line against the current file; if
   the file's hash differs from any known at turn time, state `unverified line`.

Symbols: one definition in the index is `exact`; several is `ambiguous (n)`, ranked with files
the turn touched first, shown as one collapsed item to pick from; none is `not found`.
Quotes: verbatim search in the turn's files, then the workspace; minimum two lines or 24
characters. Commit ids: a header item that opens a review of that commit; not inlined.
Test names: the function, plus the latest task result that names it.

States shown, never hidden: `exact`, `corrected`, `changed since`, `deleted`, `ambiguous (n)`,
`unverified line`, `approximate`, `not found`. These extend note 06's excerpt states.

### 5.4 The composite

- One item per reference, in message order. Adjacent references to overlapping ranges of one
  file merge; non-adjacent repeats stay, because the order is the argument.
- First line of the document: `12 references: 9 exact, 1 changed since, 1 ambiguous, 1 not
  found`. A miss is a one-line item in its place.
- Header per item: `path › symbol`, the state, and the label (the citing phrase, dim). The
  message's prose is not copied in (note 06 §8.4); `Reveal` jumps to it.
- Excerpts are live: he can fix or comment right there (A4). "Keep" saves a `.tour.md`.

### 5.5 In the chat view

The harness draws the button and the chips; `Resolve` tells it the states so a chip can be
honest before anything opens. The multibuffer itself opens in the editor's side pane, not
inside the chat widget (§4.1, question 1). If the chat view ever moves onto the editor's
surface, a transcript is naturally a composite: messages as owned blocks, references as
excerpts between them, each taking comments. That is the strongest answer to "walls of text"
and "going to chat to act", and it is a large decision, not a first-release item.

## 6. Running processes

### 6.1 Own, show, link

| | Editor | Harness |
|---|---|---|
| Starting, stopping, environment, machine | Never. May *ask* through `TaskControl`. | Owns |
| Output bytes, scrollback, terminal emulation | Never stores. Reads spans for extraction. | Owns |
| What is running, and what failed | **Shows**: one strip counter (`2 running · 1 failed`), a list in the panel, per session | Emits `Task` state |
| The output itself | **Links**: every failure item has "open output", which calls `Reveal(task, span)` | Shows it |
| Failures as places in code | **Owns**: extraction, resolution, the Failures document | Supplies structured results if it has them |

His note says this item "would also need some work on how to expose it to harness clearly".
The clear form is the reverse: the harness exposes tasks to the editor as state, and the editor
exposes nothing about processes except a request to stop, rerun or run a proposed command.

### 6.2 Failures and test results as references

Preference order for turning output into `Ref`s:
1. **Structured results**: `go test -json`, JUnit XML, SARIF. Exact test name, status, output
   span. Supplied by the harness in the `Task` event, or parsed by the editor from `Output`
   when the command is recognised.
2. **Matchers**: per-tool line patterns in the style of VS Code problem matchers (its Go pattern
   is `file:line[:col]: message`, relative to the workspace folder; source:
   `problemMatcher.ts:1619`).
3. **Generic path detection** as in §5.2, validated by existence.

The result is a **Failures** composite: one item per failure in output order, an excerpt at the
location, and the message as a small owned block (first lines, with a count and a link for the
rest). Two things worth having early:
- **A stack trace is already an ordered tour.** A panic's frames, top to bottom, with frames
  outside the workspace collapsed into counted placeholders, open as one composite.
- **Staleness is stated.** A task started at a snapshot; a failure whose code has changed since
  is labelled "ran on older text" and resolved like any `Ref` with a `Rev`.

Failures take comments like anything else, so "fix this one, ignore that one" is a batch, not a
chat message (A4). Test status in the gutter and "run test at cursor" come later.

## 7. Where the ideas are weak

The owner's:
- **Tabs, file tree, breadcrumbs** as listed are three always-visible bars. Each is right in
  intent and wrong as furniture; §2 keeps the intent.
- **"All the keybindings for rapid moving around."** "All" has no end (note 08: vim alone is 8
  to 10 thousand lines). The motions that pay here are the work-queue ones.
- **"Fuzzily finding references."** See §5.2.
- **A multibuffer "inside the chat view."** Blocked by the two toolkits today; and a second
  place where code is editable splits attention unless the chat *is* the document.
- **Processes in the editor.** Mostly a harness feature; the editor's part is references.

This brief's:
- **"A build order after the current milestones."** Highlighting, quick open and the harness
  port cannot wait for M5; the loop gate would be judged on an editor nobody could use for a
  day. §8 interleaves.
- **"A library inside the harness."** True for the core, false for the window (§4.1).
- **Six harness capabilities listed as six calls.** They are two calls and some events.
- **"Much else rests on a syntax tree", including symbol units.** Not for Go, and never for the
  ledger (§3.1).
- **An inventory "far beyond his list".** Useful as a checklist of refusals, dangerous as a
  backlog.

Mine:
- No tabs may simply be wrong for him. It is cheap to reverse.
- Autosave on idle will surprise file watchers and running dev servers. It needs a per-workspace
  off switch from day one.
- The changes-first panel depends on the ledger being fast and correct on every repo state; the
  ledger has failed three reviews. Until review 4 passes, the panel shows "cannot review" atoms
  often, and that will look broken.
- The size estimates below are from analogy with code already in this repo, not from a spike.

## 8. Build order

Sizes are lines of Go without tests; tests have run at 1 to 1.5 times that in this repo.

| Slice | After | Contents | Size |
|---|---|---|---|
| S1 Shell | M1 | Two-pane layout, picker widget and matcher, quick open with prefixes, command palette, switcher, back/forward on markers, go to line, status strip, settings file | 3.5k |
| S2 Syntax | M1 (parallel with M2) | Bake-off; `syntax` interface, scheduler, caches, one adapter; highlighting, header line, `@` outline, brackets, indent, comment toggle; Go, Markdown, JSON, YAML, TOML, shell | 3.4k + 0.6k bake-off |
| S3 Find | S1 | Find and replace in file; project search into a list | 1.8k |
| S4 Files | M2 | Changes-first panel, lazy tree, file commands, gutter base diff, autosave, session restore, `go/format` on save | 3.0k |
| S5 Harness port | M2 | `Editor` interface and socket transport on note 09's codec; `dt` commands; `Show` for File and Review; strict extractor and resolver with all states; `Refs` as a plain ordered list until M4; task events, matchers, `go test -json`, Failures list | 5.0k |
| *First usable release* | S1-S5 + M2 | | about 17k on top of the milestones |
| S6 Tree extras | S2 | Folding, expand selection, text objects, test-at-cursor proposal | 1.2k |
| S7 Composite uses | M4 | `Show` Refs, Tour, Failures and project search as real composites; stack-trace tours; "keep as tour" | 1.5k |
| S8 Syntax navigation | M3 | Shared symbol index, go-to-definition fallback, workspace symbols | 2.0k |
| S9 History | M5 | Blame line, file history, conflict markers | 2.5k |
| S10 Server features | M5 | Diagnostics, completion on key, hover as peek, references and rename through servers | in M5's budget |

M3 (ranking) does not depend on any slice. M4 depends on S5 only for where references come from.

## 9. The five decisions

1. **Harness toolkit and where the editor lives.**
   Options: (a) separate process and window now; (b) the same, plus the harness linking the
   editor core for chips and counts; (c) move the harness UI onto the editor's surface so chat
   is a composite.
   Recommendation: (a) now, (b) when the chat needs it, and judge (c) after the wow gate. It
   decides whether "inside the chat view" can ever be literal.
2. **No tab strip; changes-first panel; autosave on idle.**
   Recommendation: accept all three for a two-week trial on this repo. Each is a default that
   can be reversed with a setting; none shapes the engine.
3. **Syntax engine.**
   Recommendation: C runtime through cgo as primary, pure-Go runtime as fallback, chosen by a
   two-day bake-off with the criteria in §3.3. This also answers ARCHITECTURE question 4.
4. **Citing convention for agents.**
   Recommendation: the harness adds a short client system prompt: cite as `path:line-line`
   relative to the workspace root, and end a turn with the list of places worth reading, most
   important first. Free, and it turns reference extraction from guessing into checking. The
   editor still verifies every one.
5. **Boundary events and addressable output from the harness.**
   Recommendation: the harness emits turn and task boundaries within a second and serves output
   by `(task id, byte span)`. The editor takes the snapshots. Without this, "since session
   start", "what the agent saw" and "what the test ran on" are all approximations, and the
   views must say so.

## 10. Not verified

- JetBrains and Sublime behaviour (tab placement none, Recent Files, Goto Anything prefixes,
  hot exit details): documentation pages did not load for the survey; from memory.
- Zed specifics beyond file paths: preview tabs, project panel git colouring, the source of its
  breadcrumbs, per-pane history, runnable queries.
- VS Code's `>` prefix for commands and its `$tsc` and `$gcc` matchers: not located in source.
- `gotreesitter`: every performance figure is its own; authorship and test coverage against the
  C runtime were not examined. Incremental API of the official Go binding: `edit.go` exists, the
  signature was not read.
- Licence of Zed's query files; licences of grammar `queries/` directories other than Go's.
- Parse-time estimates for `go/parser` and latency of semantic tokens: not measured.
- The harness's real API. Everything in §4.4 is a request, not a description.

## Addendum from the front (2026-11-19): references from an agent's explanation

Piyush corrected the study's and the front's emphasis. Tool calls show what the agent read, which
can be half the code base; that is useful for tracing, not for understanding a message. The
message itself selects what matters. His example (pseudo): "the flerkin calls foo function. I
changed it to this other function in other file. This other function didn't have the right
signature, it accepts a single id instead of a slice. Changing it would mean changing 20
references, that makes the blast radius bigger, so I made a new one. New function or changing
signature is your call." His work is then to go and look at those functions and decide.

Direction (front's proposal, not yet confirmed by Piyush):
- The message gives selection and order; the turn (its diff, then its reads) gives the candidates
  that vague mentions ("this other function in other file") resolve against. Tool calls are
  resolution context, never the list shown.
- View: one composite document, one section per claim in message order, each with the excerpts
  that back it. Unresolved or ambiguous mentions are shown as such, never guessed.
- Resolution order: exact identifiers and paths in the text against symbols changed in the turn,
  then files read in the turn, then the workspace index. Vague mentions need either the authoring
  agent to cite (`path:line-line`, asked for by the harness, at write time or on demand for one
  message) or a small model constrained to the turn's candidates.
- Checkable claims get checked: "20 references" becomes a collapsed group of the actual call
  sites with the real count; "accepts a single id" shows the signature. Claim plus evidence, the
  same idea as the ledger's verifiers.
- "Your call" at the end is a queue item anchored to this document.

### Confirmed by Piyush (2026-11-19, later)
- Mentions are usually real names of functions the agent created or edited; the difficulty is
  that the reader does not know the term, not that the text is vague.
- Tier 1 must be instant, no model: exact identifiers and paths from the message, resolved
  against the turn's diff, then its reads, then a workspace symbol index. This needs a symbol
  index that works without a language server (language servers are click-to-enable).
- Tier 2 is a button in the harness ("ask a model what this is about"): a model reads the turn
  and transcript and hands the editor an ordered list of things to show with prose around it.
  That payload is the tour format; one format serves tours, "show me" and this.
- Agents should be told how to write so that parsing is easy (exact names in backticks,
  `path:line-line`), through a skill, tool description or system prompt on the harness side.

## Experiment 2026-11-20: syntax tree bake-off and symbol index

Evidence for §3.3 and ARCHITECTURE question 4; the decision is Piyush's. Harness (about 900
lines, not in the repo) lives in the session scratchpad, `syntax-bakeoff/`. Apple M4 Pro,
12 cores, Go 1.26.5.

**Pure-Go options found (web, 2026-11-20).** `odvcencio/gotreesitter` v0.57.0 (2026-11-08):
a Go re-implementation of the runtime, 206 grammars, the only one with a public incremental
API (`Tree.Edit` + `ParseIncremental`) and queries, so it is the one measured. `msuozzo/bonsai`
v0.4.1: the C runtime plus each grammar compiled to Wasm and translated to Go (wasm2go), so
faithful by construction, but no edit or query API is exposed: unusable for an editor today,
worth watching. `malivvan/tree-sitter`, `ngavinsir/treesittergo` (wazero): pre-release.

**Method.** C side: `tree-sitter/go-tree-sitter` v0.25.0 with grammar modules pinned to the
exact commits gotreesitter generated its tables from (go 2346a3a, typescript 75b3874,
python 26855ea, rust v0.24.2), so differences are runtime, not grammar. 19 real files, 92 to
146k lines (this repo, `refs/golang_tools`, `refs/microsoft_vscode`, zed, helix; CPython's
`typing.py` for a large Python file). Timed regions include reading the root node (the Go
runtime defers work to it). Edit scenarios, each edit = `Tree.Edit` + incremental reparse:
*keystroke* (Enter, then type a 55-byte line one byte at a time, mid-function); *1B* (50
one-byte changes inside words, some break keywords); *stream* (an agent streams a new
definition in 8-byte chunks); *fnReplace* (replace the 5 largest top-level items with
another and back); *rewrite* (file rewritten top to bottom, line by line, into another file
of the language: 2.7k to 7.2k reparses). Every ~15th step: incremental tree vs a fresh parse
(same runtime) and C vs Go, compared as named-node s-expressions with byte ranges. Go runtime
capped at 40 s per scenario. C numbers come from a separate C-only run on a quiet machine.

### Results

| | C runtime (cgo) | gotreesitter (pure Go) |
|---|---|---|
| Full parse, warm median: Go 3.7k lines / TS 2.7k / Py 3.8k / Rust 5k | 8.2 / 7.1 / 7.7 / 12.9 ms | 35 / 20 / 19 / 32 ms (2.4x to 6x slower over all 19 files) |
| Full parse, 146k-line TS / 52k-line Rust | 415 / 126 ms | 1,237 / 311 ms |
| First parse in a process | +0.3 to 0.8 ms | +6 to 13 ms (grammar load) |
| Tree memory, retained after one parse | 18x to 45x source bytes (2.3 MB for 112 KB of Go) | 17 to 33 MB for 110 to 190 KB files (first parse, arenas included); 2.2x to 3.7x C on 0.7 to 1.6 MB files |
| Whole files: same tree as C | reference | 15 of 19 identical; 4 differ (99.97% to 100.00% of nodes agree) |
| Truncated files (25/50/75%): same tree as C | reference | 21 of 57 identical; worst 88% of nodes agree |
| Incremental tree == fresh parse (sampled, all scenarios) | 0 differences in 943 checks | 0 differences in 603 checks |
| Keystroke reparse, median (M and L files) | 0.1 to 1.3 ms | 12 ms to 2.8 s |
| Keystroke: worst; share over 4 ms | 19 ms; 3% (27 of 900, XL files included) | 10 s; 100% |
| Agent stream (8 B chunks): median; worst; over 4 ms | 0.06 to 18 ms; 67 ms; 15% | 12 ms to 10 s; 12 s; 100% |
| Whole-function replace: worst | 8 ms (9% over 4 ms) | 0.95 s |
| Top-to-bottom rewrite: median; worst; over 4 ms | 0.2 to 0.6 ms; 187 ms; 12% of 35k | 16 ms to 2 s; 12 s; 100% (all capped) |
| Clean build with 4 grammars (fresh cache) | 4.1 s (base program 1.4 s) | 6.1 s |
| Incremental build (main touched) | 0.05 s (C objects cached) | 0.06 s |
| Stripped binary added, 4 grammars | +4.9 MB | +8.5 MB (+8.1 MB with `grammar_subset` tags) |
| `CGO_ENABLED=0`; linux or windows from macOS | fails: grammar packages excluded | builds |
| darwin/amd64 from arm64 | builds with `CC="clang -arch x86_64"` | builds |
| A user needs | Xcode CLT (already needed by Gio); a C cross toolchain per foreign target | Go only |

Clean-file differences, both runtimes on identical grammar tables: TypeScript `offset + 1 < len`
in `strings.ts` parsed by gotreesitter as `offset + (1 < len)` (wrong precedence); two span
differences (a Go `statement_list` and a Rust doc comment end one byte later); the fourth is
the 146k-line TS file, which both parse with errors, differing only in the root. On broken input
the commonest difference is the root: C returns `(ERROR ...)`, Go `(source_file (ERROR ...))`.

### What surprised me

1. **gotreesitter's incremental path is slower than its own full parse**, by 5x to 100x+. Its
   profile for a one-byte valid edit to a 577-line file: 18% of bytes reused, 24 ms, against a
   5 ms full parse; a `(` typed there takes 88 ms with one recovery retry. Its published
   186 µs is for a generated file of 500 one-line functions with same-length edits; it does not
   carry to real code. Correctness held (incremental always equalled fresh); speed did not.
   (Not tried: its `GOT_*` tuning knobs and `ParseWorkLimits`.)
2. **The C runtime also misses 4 ms** on 3% of keystrokes and 12 to 15% of agent-stream and
   rewrite steps (Python `typing.py` streaming: 18 ms median). Broken intermediate text is
   expensive for both. "Paint never waits" (§3.4) is required, not optional.
3. The port keeps 95 per-language `parser_result_<lang>.go` files that reshape its output to
   match C, in a 355k-line root package: parity comes from per-language patching, which
   explains both the near-equality and the residual precedence bug.
4. For the index, go/parser beats tree-sitter on Go: 95 ms vs 443 ms for 2.4k files, and it
   finds more (fields, interface methods).

### Part 2: workspace symbol index (prototype, timed)

Shape: `map[name][]Def{file, line, kind, container}` with interned strings, and a per-file
name list for removal; a file change is remove + re-extract that file. Go via `go/parser`
(`SkipObjectResolution`; funcs, methods with receiver, types, fields, interface methods,
top-level vars and consts). Others via our own definitions-only tree-sitter queries (about
40 patterns for TS, Python and Rust; upstream TS `tags.scm` leans on the JavaScript one and
also emits references); the container is the enclosing class, impl or trait. Lookup takes
`Name`, `pkg.Name` or `Type.Method`; the last qualifier filters by container or package.

| Corpus | Files, size | Cold build (12 workers) | Defs / names | Heap | Unique: bare / qualified |
|---|---|---|---|---|---|
| this repo + golang_tools (Go, go/parser) | 2.4k, 16 MB | 95 ms | 35k / 20k | 6 MB | 83% / 96% |
| zed (Rust) | 2.1k, 67 MB | 1.1 s | 78k / 50k | 13 MB | 87% / 98% |
| vscode (TS, `.d.ts` skipped) | 15.7k, 229 MB | 3.5 s (peak RSS 337 MB, transient) | 316k / 163k | 52 MB | 81% / 88% |

Lookup: p50 84 ns, p99 0.46 µs, max 59 µs over 20k random qualified names; the 10 ms target is
four orders of magnitude away. Updating one file: about 1 ms typical, 200 to 230 ms for the
largest (2 MB) file. Cold budget to state: under 5 s for a vscode-sized tree on this machine,
off the UI thread, usable as results stream in. A pure-Go build (gotreesitter at 3 to 7 MB/s)
would take roughly 3x that (estimate, not run).

What it gets wrong, and what the UI should do:
- **Same name in many places.** vscode: `constructor` 13,714 defs, `dispose` 2,720; Go:
  `String` 288; zed: `new` 1,562. Even qualified, 12% of vscode lookups stay ambiguous.
  Show `ambiguous (n)` as one collapsed item, ranked: defined or edited in the turn, read in
  the turn, then same package or directory as the turn's files. Never open the first one.
- **Overloads** (TS signatures, Python `@overload`): several defs, one container, one file.
  Collapse to one item marked "n signatures", not "ambiguous".
- **Re-exports and aliases** (`export { x } from`, `pub use`, Python `__init__` imports, Go
  type aliases, import renames): the index knows only the original definition. A name used
  through an alias is `not found` or resolves to the original; say which.
- **Embedding and inheritance**: `T.M` with M promoted from an embedded type or base class
  finds no def under T; fall back to bare `M` and label it `approximate`.
- **Dynamic definitions** (Python attributes set in `__init__`, TS object-literal members,
  Rust macro-generated items): invisible, so `not found`, with "look harder" (§5.2).
- For non-Go languages the qualifier is the file stem, so `strings.format` matches by file name.

### Recommendation

Keep §3.3, with one change: **do not plan to flip to the pure-Go runtime on measurement; the
measurement is made and the pure-Go runtime fails it.** C runtime through cgo for everything
the editor shows; `go/parser` for Go symbols and the Go part of the index; tree-sitter
definition queries for other languages. For the pure-Go `dtserver`, index with gotreesitter
full parses (indexing needs no incremental parse) and accept its residual tree differences
there, where a wrong tree costs one index entry, not a wrong colour under the cursor. Re-test
bonsai when it exposes edits and queries: it is the faithful pure-Go route.

Strongest argument against: since "paint never waits" is needed anyway (C misses 4 ms on up to
15% of agent edits, worst 187 ms), a pure-Go **debounced full reparse** would give 5 to 45 ms
of colour staleness on ordinary files, with no C in the process that holds review state and no
C toolchain. I still weigh against it: 2x to 6x slower full parses (1.2 s for 146k lines, so
the syntax-off rule bites sooner), 2x to 4x the memory, a young project patched per language,
and a known wrong-precedence tree on clean TypeScript.

### Not measured
- Cancellation latency (`ParseCtx`) during a 200 ms C parse; highlight-query time over a
  viewport; hand-written C scanners under fuzzed agent bytes (the crash risk in §3.3).
- Linux and Windows builds of either; whether Gio on Linux already forces cgo (believed, unchecked).
- gotreesitter tuning knobs; bonsai's speed; grammars beyond these four (Markdown, YAML, ...).
- Index persistence, file watching, multi-root workspaces, the pure-Go index path's memory;
  whether 88% qualified uniqueness holds for names in real agent messages.
- Memory with many open buffers; `go test -race` build time with cgo grammars.

## Spike 2026-11-20: editor views inside a host window

Question: can two of our editor views live in ONE Fyne (GLFW) host window, in the same
process, each opened by one call? Code: `spikes/embed/` (archived at `archive/spikes-embed-2026-11-27`
and removed; was its own Go module; Fyne is NOT in the product's `go.mod`; `backend/giosurface`, `view`,
`port` used unchanged). Gio v0.10.3, Fyne v2.8.2, macOS on a Retina display. Run and human checklist
lived in `spikes/embed/README.md` (in the archive tag).

**Verdict: approach 1 works on macOS. In-process hosting is possible; §4.1's "not
possible" was wrong.** Both toolkits do not need to own the main loop: Fyne owns it, Gio's
window code runs on it through `dispatch_async`, and we never call `app.Main`.

![two editor views in a Fyne window](img/spike-embed-01-two-views.png)

### 1. Reparent Gio's NSView into the host window: WORKS (with one hack)

How: `giosurface.Run` on a goroutine as today. Gio makes an `NSWindow` with its `GioView`
as content view, then calls `makeKeyAndOrderFront:`; the spike swizzles that method, takes
the view out before the window is ever shown (no flash), and adds it as a subview of the
Fyne window's content view (`driver.NativeWindow` gives the `NSWindow`). A Fyne
placeholder widget marks the spot; its renderer's `Layout` sets the view's frame.
`app.ViewEvent` (`AppKitViewEvent{View, Layer}`) also carries the view, but only after the
window exists, so it cannot prevent the flash; the swizzle can.

Self-test, in-process (synthesized `NSEvent`s sent to our own window, IME calls made
directly; 21 PASS, 1 FAIL, the same over 3 runs):

| Check | Result |
|---|---|
| Two views draw, at their slots | PASS |
| Host resize, split moved, restored | PASS: frame = slot to 1 pt, Gio size follows; `Layout` alone kept them placed (0 fixes by a 200 ms reconcile tick) |
| Retina | PASS: backing 2, layer `contentsScale` 2, Gio scale 2, drawable 998x1504 for 499x752 pt |
| Keys into the focused view; Cmd-Z | PASS; the other view untouched |
| Focus moves: view A, Fyne entry ("hi" typed there), click into B, click on host, click into A | PASS: `firstResponder` and the editors' own focus agree |
| Scroll (precise wheel) | PASS (scrollY 372 -> 612) |
| IME: marked text, candidate rect, commit (`にほん` -> `日本`) | PASS: underline drawn, rect at the caret inside the view |
| Close: detach both, Gio `DestroyEvent`, `Run` returns | PASS: 7-8 ms; then the host loop exits, rc 0 |
| **Initial focus** | **FAIL**: before anything is clicked, both views believe they have the keyboard |
| Key -> frame built (synthesized) | 4.5 ms p50 when the display link is warm, ~20 ms when cold (same mechanism as a standalone window; not compared) |

![marked text in view B](img/spike-embed-02-marked-text.png)

What breaks, or bites:
- **Fyne overlays are hidden under our views.** A Fyne dialog is drawn in Fyne's GL
  canvas, below every NSView: it vanished entirely behind the editors (picture). The host
  must hide or shrink editor views while a Fyne dialog, menu or popup is up, or show those
  as native windows. This is a product rule for Piyush's harness, not a bug to fix here.
- **Initial focus** (the FAIL): giosurface asks Gio for key focus on the first frame, and
  Gio delivers it whatever the window's first responder is. Fix in giosurface (about
  20 lines): focus = Gio key focus AND the view is first responder.
- **Lifetime is dealloc**: Gio learns the view is gone only when it deallocates. Two traps
  found and fixed: Fyne's loop has no autorelease pool around `fyne.Do` (every native call
  needs its own, or the view leaks and `Run` never returns), and a view removed while first
  responder stayed alive (hand the keyboard to the host first).
- **Gio window calls hit the host**: `Window.Option` after creation and `Perform(ActionClose)`
  act on `[view window]`, which is now the host's window. giosurface must never call them
  on an embedded view.
- Gio writes through `firstRectForCharacterRange`'s `actualRange` without a NULL check
  (found by the self-test passing NULL; AppKit's input context passes a pointer).
- Fyne still shows its own widget as focused while our view has the keyboard (cosmetic).
- Hover: Gio's view has no tracking area and relies on `mouseMoved:` reaching it; whether
  the I-beam shows over the view that lacks the keyboard is untested (needs a mouse).
- Depends on Gio internals: class name `GioView`, exactly one `makeKeyAndOrderFront:`
  per window, `dealloc` -> destroy. Pin Gio, keep the self-test as a regression check; a
  small upstream Gio option "create the view without a window" would remove the swizzle.

![a Fyne dialog, hidden behind the editor views](img/spike-embed-03-fyne-dialog-hidden.png)

**Needs a human at the display** (README, 10 minutes): real typing and key repeat;
press-and-hold accent popup and dead keys; a real Japanese or Pinyin IME (only ABC-India
and the Character Palette are enabled here, so a real IME is UNTESTED; enabling one is a
settings change I did not make); hover cursor over the unfocused view; drag-select past a
view's edge; trackpad momentum; the red close button and Cmd-Q; a second display with
another scale; VoiceOver.

**Cost of the next step** (make it product): `giosurface.NewView(client, opts)` returning
a handle with `NSView()`, `SetFrame`, `SetHidden`, `Focus`, `Close`; the swizzle and the
autorelease and first-responder rules moved into giosurface's darwin code; the focus fix;
the self-test kept as a test with a build tag. About 3 to 5 days, plus the human checks.
The Fyne `slot` widget (about 60 lines) belongs to the harness. R3's NSEvent monitor is
per-process and unaffected; its callback must now also ask "is the first responder one of
our views?".

### 2. Own view layer (NSView + CAMetalLayer behind the surface port): sized, not built

Not needed for desktop macOS now. It is the fallback if Gio's internals move, and what R3's
"own Cocoa layer" and a UIKit host mean. Scope: an `NSView` subclass (not a window) with a
`CAMetalLayer`, `NSTextInputClient`, key/mouse/scroll/tracking areas, display link; a Metal
renderer for the `port.Canvas` calls (rects, paths, glyph atlas from CoreText or the
current go-text shaper); clipboard and cursor. About 12 to 18 files (ObjC + Go), **4 to 6
weeks** for macOS, then **2 to 3 weeks** for a UIKit twin. Risks: glyph rasterisation
quality (subpixel positioning, emoji colour), the input-method edge cases already solved
once for Gio (R3 doubts), path filling for review decorations, and a second renderer to
keep at parity with the offscreen tests.

### 3. Offscreen render into a Fyne image (test rig only, never product)

Works: `giosurface.Offscreen` -> `canvas.Image`, typed runes forwarded. Typed rune ->
image handed to Fyne: **4.5 ms p50, 5.4 ms p90** at 640x480@2x (frame 0.4 ms, GPU submit
1.2 ms, the rest read-back); Fyne's texture upload and its next paint come on top and were
not measured. No input method, no real focus, no accessibility: as §4.1 said, only a rig.

### Linux, on paper (no code)

- Gio's view event there is `X11ViewEvent{Display, Window}` or
  `WaylandViewEvent{Display, Surface, Toplevel}`; Fyne gives `X11WindowContext.WindowHandle`
  or `WaylandWindowContext.WaylandSurface`.
- **X11**: window ids are server-global, so `XReparentWindow(gioWin, glfwWin)` works across
  Gio's and GLFW's separate display connections; Gio keeps reading its own connection.
  Both must be on X11 (build Gio with `nowayland`; under a Wayland session both go through
  XWayland). Focus via `XSetInputFocus` on click. Gio has no XIM on X11, so **no input
  method on X11**, embedded or not.
- **Wayland**: a subsurface must come from the same `wl_display` connection as its parent;
  Gio opens its own, so its surface cannot become a subsurface of GLFW's. Not possible
  without a Gio change (create the surface as a subsurface of a given parent) or the own
  view layer. Gio's Wayland path does have text-input-v3 (an IME).
- iPhone and Android: one app object owns the run loop (UIApplication, the Activity);
  Gio can build as a library with a `GioViewController` to embed, but inside a Fyne mobile
  app it is unverified. Likely the own view layer (2) is the mobile answer.

### Check of the experiment (2026-11-20)

Re-run from scratch; experiment code was in `syntax/` and `index/proto/` (since tag-archived at
`archive/syntax-2026-11-27` and `archive/index-proto-2026-11-27` and removed). Same versions and
grammar commits; 17 files, 1.3k to 147k lines. Same M4 Pro at **load average 7 to 94** (other
agents), so parse times are thread CPU; builds are wall, hence slow.

| Claim | Reproduced | Verdict |
|---|---|---|
| Pure-Go full parse 2x to 6x slower | 1.6x to 3.6x on 16 files (Py, Rust 1.6x to 1.8x); **15x** on `inline.go` (150 vs 10 ms; note: 35 vs 8 ms) | range off both ways |
| 2x to 4x memory on 0.7 to 1.6 MB files | 3.0x to 4.0x (0.7 to 2.4 MB); 20 to 37 MB on small files, 150 MB for `inline.go` | holds |
| TS `offset + 1 < len` parsed as `offset + (1 < len)` | same tree, `strings.ts`:529 | holds |
| 15 of 19 whole files identical | 14 of 17; a new diff: `import('x').T` as `import_type` | holds |
| Incremental == fresh: C 0 in 943 | C **2 in 1,553** (both on text with errors); Go 0 in 57 | C claim off |
| C over 4 ms on up to 15% of agent edits, worst 187 ms | rewrite 13% of 18.6k, worst 158 ms; stream 20% of 3.8k, **2% to 80% per file**; streaming into `manifest.go` (18.6k lines): **~1 s per 8-byte chunk** | aggregate holds; tail far worse |
| Go incremental: 100% over 4 ms | 100%; CPU medians 31 ms to 1 s | holds |
| Index lookup p50 84 ns, p99 0.46 µs | p50 0.2 to 0.6 µs, p99 0.8 to 42 µs | holds (10 ms target far away) |
| Cold build 95 ms / 1.1 s / 3.5 s | 0.38 / 4.3 / 9.4 s (under load; my queries emit 1.5x the defs) | not confirmed |
| Update one file ~1 ms; 2 MB file 200 to 230 ms | 0.1 to 2 ms median; 1.7 MB 220 to 250 ms | holds |
| Qualified uniqueness 88% (vscode), 96% Go, 98% zed | 82%, 92.5%, 94%; 18% of random vscode lookups ambiguous | lower; depends on query set |
| Stripped binary +4.9 / +8.5 MB | +4.9 / +8.8 MB | holds |
| `CGO_ENABLED=0` cross build: C fails, Go builds | same | holds |

Not measured before, now measured:
- Cancellation (`ParseCtx` mid-parse, files of 47k and 147k lines): median under 1 ms, but up to 74 ms
  under load (the watcher goroutine must be scheduled); gotreesitter's flag: 4 to 60 ms.
- Highlight query (`highlights.scm`) over an 80-line viewport: C 0.09 to 0.36 ms median,
  worst 22 ms; gotreesitter 0.2 to 13 ms median, worst 240 ms.
- Clean build over a no-syntax baseline (fresh cache, loaded machine): C +11 s, pure Go +29 s.
- `go test -race -c`, fresh cache, over baseline: C +12 s, pure Go +42 s; warm rebuild 0.1 s each.

**The recommendation stands.** The deciding facts reproduced: gotreesitter misses 4 ms on
every incremental edit, builds a wrong TypeScript tree, and costs 3x to 4x memory.
Corrections: the full-parse gap is only 1.7x for Python and Rust (helps the debounced-reparse
argument), but one ordinary Go file costs 15x and 150 MB. The C tail is worse than 187 ms
(about 1 s per chunk streaming into a large file): parse off the UI thread, cancellable, with
the last good tree shown. Plan `ambiguous (n)` for one vscode lookup in five, not eight.

## Test rig 2026-11-20: a second surface that paints text

`backend/textsurface` implements the surface port again, into a grid of cells (character,
colours, thin marks) with a deterministic cell shaper (uniseg grapheme clusters: one cell, two
for East Asian wide and emoji, combining marks join their letter; one row per line). Its dump
is the character grid plus a legend of what colour carries (caret, selection, gutter and
comment bars, tinted ranges, the focused pane's underline, warning text). Scenarios
(`testdata/scenarios`, `testrig/`) drive the editor through it; `dt -demo -text DIR` writes a
text frame beside each picture (or alone, without the GPU).

**How much of `port/` and `view/` assumed pixels.** Nothing had to change. The port is in
logical pixels and a cell is a coarse pixel: the surface reports scale 1, the shaper gives
every cluster a whole number of cells, and the canvas decides per fill: a fill covering a
cell's centre colours it (an opaque one hides the text under it); one thinner than half a cell
becomes a mark (caret under 2 px, bar, rule taller than 1.5 rows, underline, tick). The
assumptions found, all absorbed by the surface rather than changed:

- `view`: the row height is `round(1.5 x font size)`, not the shaper's ascent plus descent, so
  the surface must be told the cell height (21 for 14 px). The gutter's numbers stand
  1.5 characters from its edge and the status strip is 24 px with 10 px padding: they land on
  cells by rounding. The caret blink is timed by the wall clock at the last touch and by the
  frame clock at paint; frames therefore use the wall clock plus an offset.
- `ui`: chrome heights (titles 26, hint 26, tray head 24, tray rows 22, padding 4) are not whole
  rows: the tray shows a blank row and the title's underline is attributed to the row above it.
  Colours carry several roles each; a test hook (`ui.ColorNames`) names them for the legend.

The only production edits are additive: `ui/palette.go` (names of colours, never read by the
window) and the `-text` flag in `cmd/dt`. The window build is unchanged and stays the
reference.

**What a text frame proves:** the content shown and where (which line is at which row, what
is cut off, which pane holds what), grid positions of carets, selections, marks and tints, the
state those show (focus, comment state, coverage, warnings), and that pointer events at a
cell reach what is painted there. **What it cannot:** pixels and anti-aliasing, fonts,
fallback glyphs and real shaping (ligatures, bidi, proportional widths), sub-cell geometry
(1-3 px bars and lines are reduced to marks), timing and frame cost, the real window, real
input (key codes, the input method, the platform's click counting and scrolling). Those are
layer D.

**Recorded, not built:** Piyush's idea that variable sizes in a grid could be whole multiples
of a row: chrome, tray rows and, later, block items laid out in row units, so that a text
frame is exact rather than rounded and the window's layout gains a rhythm. It would mean `ui`
sizing in rows (from `view.Editor.LineHeight`) instead of fixed pixels; no port change.

## Linux embedding, 2026-11-20

Question: put the editor view (Gio v0.10.3) inside a Fyne v2.8.2 (GLFW 3.4) window on Linux,
as on macOS. Source read: Gio `app/os_x11.go`, `os_unix.go`, `os_wayland.go`,
`internal/ibus`; Fyne `internal/driver/glfw` (`window_x11*.go`, `wayland_csd_linux.go`,
`scale.go`, `device_desktop.go`); GLFW `x11_window.c`, `platform.c`. Prototype: `spikes/embed/x11/` (Linux only; archived at `archive/spikes-embed-2026-11-27` and removed), run in the test rig's container guest (Ubuntu 24.04 arm64,
Xvfb, Mesa, no window manager), 3 runs, same result each time.

**Verdict: X11 works, in-process, with a hack like the macOS swizzle. Recommend one Linux
path, X11, used on X11 sessions and on Wayland sessions through XWayland.** Native
Wayland needs a Gio change or our own windowing; not now.

### X11: what ran (historically `go run ./x11` in `spikes/embed`, now archived, 12 PASS, 1 FAIL)

| Check | Result |
|---|---|
| Reparent Gio's window into GLFW's, across the two display connections | PASS: `XReparentWindow`; Gio keeps reading its own connection |
| No flash | PASS: Gio calls `XMapWindow` inside window creation, before `X11ViewEvent` exists. The spike defines `XMapWindow` in the executable (ELF interposition; GLFW `dlopen`s libX11 and is not affected): an armed capture reparents the window unmapped instead. 0 maps at the root |
| Draws at the slot | PASS: slot rect (Fyne units x Fyne scale) -> `XMoveResizeWindow`; Gio size = slot, 892x513 |
| Keys to the host (Fyne entry) with the pointer over the view | PASS only with the fix below; the first run sent "hi" into the editor |
| Click into the view takes the keyboard | PASS: X never moves focus on a click; the press reaches giosurface as a pointer event, which calls `XSetInputFocus(view)` |
| Gio's focus tracking | PASS: `FocusIn`/`FocusOut` on its window drive `Focused()` both ways |
| Keys to the view, entry untouched; blur back to the host | PASS |
| Resize, hide (`XUnmapWindow`), show | PASS |
| Close | PASS: `WM_DELETE_WINDOW` sent to Gio's window; Gio destroys it itself, `Run` returns in 17-35 ms |
| Ctrl-Z in the view | **FAIL, not an embedding bug**: on Linux Gio's `ModShortcut` *is* `ModCtrl`, so `giosurface.mods` reports Ctrl+Cmd and the `cmd-z` binding never matches. Hits `cmd/dt` on Linux too. Fix in `gio.go` (cross-platform file, not touched here) |

![view inside the Fyne window, resized; entry typed "hi!"](img/spike-embed-linux-01.png)

Found in the run: **X sends a key to the window under the pointer when that window lies
inside the focus window.** Focusing GLFW's window is therefore not enough to blur: with the
pointer over the view, Gio gets the keys. Fix (spike): while blurred, deselect
`KeyPress|KeyRelease` on Gio's window, on Gio's own `Display*` (from `X11ViewEvent`); the keys
then propagate to GLFW's window. Reselect on focus.

### X11: settled from source, not run

- **Click on the host gives the keyboard back**: giosurface cannot see it. `ButtonPress` on
  GLFW's window is GLFW's (only one client may select it). Either the Fyne pane calls `Blur`
  when a Fyne widget takes focus (it knows), or giosurface selects XInput2 raw button events
  on the root from its own connection (not exclusive). Prefer the pane.
- **Window manager focus** (alt-tab, clicking the title): the WM focuses the top-level, the
  view loses `FocusIn`. giosurface watches `FocusIn` on GLFW's window (its own connection;
  `FocusChangeMask` is not exclusive) and re-asserts the view's focus if it had it. GLFW
  treats focus moving into our child as its window losing focus (`FocusOut` ignores only
  grab modes): Fyne sees the window blur while the view types. In the spike the entry kept
  its focus through the round trip; with a WM: untested.
- **Scale**: Gio = `Xft.dpi`/96, read once at creation, no per-monitor change. GLFW's content
  scale = `Xft.dpi`/96 too, but Fyne ignores it on Linux: Fyne = monitor physical DPI/120
  (rounded to 0.1) x `FYNE_SCALE`/settings. The two can disagree (the editor's text larger or
  smaller than Fyne's). giosurface must take the host's scale (a `ViewOptions` field) and
  convert, since Gio has no API to set its metric. Only scale 1 was run (`xrdb` missing).
- **Input method**: Gio has no XIM on X11 (no `XOpenIM`/`XCreateIC`: confirmed). It does
  speak **IBus over D-Bus** when `XMODIFIERS` contains `@im=ibus`, with the candidate box
  placed by `XTranslateCoordinates` (right for a child window). So the old line "no input
  method on X11" was wrong for IBus users; fcitx5 users get nothing (unless fcitx5's IBus
  emulation answers: unknown). Not run (no IBus in the guest).
- **Clipboard**: Gio owns `CLIPBOARD` and `PRIMARY` on its own window; any window may own a
  selection, so it works embedded. Not run. A copy in the editor also sets `PRIMARY`.
- **Teardown order**: close the views before GLFW's window is destroyed. Gio installs no X
  error handler; if the server destroys Gio's window with its parent, Gio's next request
  gets `BadWindow` and Xlib's default handler exits the process.
- **Cursor**: `XDefineCursor` on Gio's own window; works for a child.

### Under a Wayland session

Fyne's default Linux build has both GLFW backends. On Wayland it goes native **unless** the
compositor lacks server-side decorations (GNOME): then Fyne itself picks XWayland
(`wayland_csd_linux.go`). Gio tries Wayland first, then X11 (`os_unix.go`).

1. **Both on XWayland** (harness sets `FYNE_PLATFORM=x11`; Gio built with `-tags nowayland`):
   the X11 path above, unchanged. Loses: fractional scales are blurry (XWayland windows are
   upscaled; crisp only on GNOME 47+ with `xwayland-native-scaling`, or KDE's "apply scaling
   themselves"); the IME is IBus-only (Gio's Wayland text-input-v3 is not used). Cost: zero
   beyond X11.
2. **Gio change**: a Gio window made as a `wl_subsurface` of a given parent on GLFW's
   `wl_display` (a second connection cannot reference GLFW's surfaces). Needs Gio's objects
   on their own event queue, its keyboard and text-input-v3 fed from the parent's focus (the
   compositor gives keyboard focus to the top-level surface, not the subsurface). A fork or
   an upstream patch to `os_wayland.go`, about 2 to 4 weeks, high risk, kept in sync with Gio.
3. **Own windowing, Gio's renderer kept**: our own subsurface + EGL on GLFW's display, Gio's
   `gpu` and `io/input` driven without its `app` package, text-input-v3 ourselves. About 2 to 3
   weeks for Wayland, lower risk than 2, and the same shape as the macOS fallback (§ Spike,
   2). The full own view layer (own renderer too) is 4 to 6 weeks per platform.

**Recommendation**: build `view_linux.go` for X11 (about 1 to 1.5 weeks: interposed map,
reparent, frame/hide/focus/blur, key-selection toggle, WM refocus, scale field, close order,
a self-test under Xvfb in `scripts/check linux`), and run the harness with
`FYNE_PLATFORM=x11` and `nowayland` everywhere. Revisit native Wayland (option 3) only if
users on Wayland run fractional scaling or a non-IBus input method. Windows: not
started, not ruled out (a child `HWND` via `SetParent` is the X11 shape again).

**The View API**: free of AppKit types; two assumptions to fix when Linux lands (not changed
here): `KeyPress.Code` is the macOS virtual key code (`keyCodeTab = 48` in `view.go`), so
Linux must translate or the field becomes `port.KeyCode`; and frames are in "points", which
on X11 means pixels unless the host's scale is passed. `HostKey` has no pre-IME hook on X11:
giosurface would decide on Gio's key events and pass taken keys to GLFW's window
(`XSendEvent`): about 2 days of the estimate.

### Questions for Linux users (paste the output)

    echo "$XDG_SESSION_TYPE $XDG_CURRENT_DESKTOP W=$WAYLAND_DISPLAY X=$DISPLAY"
    . /etc/os-release; echo "$PRETTY_NAME $(uname -m)"
    echo "IM: XMODIFIERS=$XMODIFIERS GTK=$GTK_IM_MODULE QT=$QT_IM_MODULE"; pgrep -a 'ibus-daemon|fcitx'
    xrdb -query | grep -i dpi                                 # X11 / XWayland scale
    gsettings get org.gnome.mutter experimental-features      # GNOME: fractional / xwayland-native-scaling
    kreadconfig6 --file kwinrc --group Xwayland --key Scale   # KDE

Plus, in words: display scale in Settings (100, 125, 150, 200 %), more than one monitor
with different scales, and whether they type with an input method (CJK, other).

## Attack 2026-11-20: a content-addressed index shared by worktrees (R38)

The front's proposal: per-blob results stored once by content hash, a worktree as a manifest
path -> hash (R22's walk) plus an overlay for dirty files, queries over the worktree's
manifest. Measured with `index/proto/cmd/wtmeasure` (archived at `archive/index-proto-2026-11-27`) (stdlib plus the prototype's extractor), M4 Pro,
12 cores, 24 GB, APFS (case-insensitive, checked), Go 1.26.5, gopls built 2026-11-20 from
x/tools 7594d6f; 1-minute load average 4.4 to 9.2 during the runs. All 41 worktrees of this
repository: the main checkout, 31 under `.claude/worktrees/`, 9 siblings
(`../kaagaz-stream-*`, `../kaagaz-b-*`, others).

| | Measured |
|---|---|
| Files, all 41 worktrees (tracked + untracked not ignored) | 41,182, 905 MB; 436 to 1,188 per worktree |
| Unique blobs (SHA-256) | 2,078, 38.5 MB: 19.8x fewer files, 23x fewer bytes |
| Definition extraction, naive per worktree vs once per blob | 28,605 files, 7.6 s CPU (0.88 s wall) vs 1,540 blobs, 0.51 s CPU (60 ms wall): 15x |
| List (git ls-files, measurement only) + read + SHA-256, all 41 | 0.84 s + 1.14 s; one worktree re-hashed warm: 11 ms |
| Stat-only pass over a known manifest | 0.74 ms per worktree; 17 ms for 21,587 files (vscode, 366 MB) |
| vscode tree: walk; read + SHA-256 | 102 to 115 ms (one goroutine); 441 ms wall, 1.7 s CPU |
| Blobs that sit at a test path in one place and a non-test path in another | 13 |
| Symlinks; case-colliding paths | 0; 0 |
| Naive walk of the main checkout (skips only `.git`) | 74,760 files, 73,552 (98%) inside 51 nested repositories: 31 worktrees, 20 `refs/` clones |
| gopls on one worktree (this one), cold file cache; restart, warm cache | 957 MB RSS, 12 s CPU, 7.9 s to settle; 140 MB RSS, 0.4 s CPU, 5.4 s (lazy: grows on the first workspace-wide query) |

The page cache was warm for every number; a truly cold read needs `sudo purge`, not run.

What breaks or changes:

1. **R22's walk is the wrong walk for a workspace.** It descends nested repositories by design
   (R22.3: a `.git` never stops the walk) and ignores ignore rules (labels only). From the main
   checkout that is 74,760 files, 98% of them other worktrees and `refs/`. `.claude/worktrees/`
   is **not** ignored here (`git check-ignore` says no; `git status` shows `?? .claude/`); git
   hides those trees only because each holds a `.git` file. The prototype's `index.Build`
   walks them today, so it breaks R38 (2) on this repository. Fix, adopted: the workspace walk
   has its own boundary rule (below); it shares the hashing and safe-open code, not the policy.
2. **Class is per (path, blob), and so is language.** 13 blobs are test at one path and not at
   another; the extension picks the language, so token spans are per (language, blob). The
   store caches per (language, blob) facts; the test bit is computed from the path at query
   time. Adopted.
3. **No separate dirty overlay.** A worktree's manifest is path -> (stat key, blob). Before a
   query, a stat sweep (files, and directories whose mtime says entries changed) refreshes it:
   under a millisecond for this repository, about 20 ms for 21k files. Changed stat -> re-read
   and re-hash that file. The "overlay" is just manifest entries whose blob is not yet
   analysed. No watcher per worktree; FSEvents (one stream, many paths) later as an
   accelerator above roughly 100k files, never as the truth.
4. **Stat may be a hint for search, not for the ledger.** Search makes no review claim, and
   every hit shown is checked against the file's current bytes when it is drawn ("moved" or
   "gone" if not). The key includes ctime, which every write moves; a stale hit needs a writer
   that keeps size, inode, mtime and ctime. An idle full re-hash catches it (441 ms for vscode).
   Results carry "checked by stat at T".
5. **Store per repository, not per machine.** Cross-repository dedupe buys little; a machine
   store answers "does any repository here hold this exact file" for any reader, keeps symbol
   names of every private repository in one place, and outlives a deleted repository. Key the
   store by the realpath of git's common directory, under the user cache directory, mode 0700,
   never in the worktree or `.git` (both agent-writable).
6. **Start in memory.** Per-worktree extraction is about 0.2 s CPU per 1k files; the disk
   store matters only for many trees or vscode-sized ones (3.5 s cold, note 11). First build:
   a per-process cache keyed by (language, blob); the disk store when a measured cold start
   hurts.
7. **Concurrency across processes.** Per-blob facts are immutable and content-addressed:
   write to a temp file and rename, no lock; a reader that finds nothing recomputes. Manifests
   have one writer per worktree (reuse `review/ledger`'s flock). GC takes the exclusive lock.
8. **GC.** Live = blobs of the manifests of worktrees that still exist (root present, its git
   directory present). A worktree moved or removed is a new or dead identity. Sweep unreferenced
   blobs older than a day; the store's size is the union of live blobs (here 38.5 MB raw).
9. **Symlinks** are never followed, for files or directories; one into a sibling worktree is
   one entry, its content the target string. Counted in the result as "n symlinks not followed".
10. **Case-insensitive file systems.** Workspace identity is (realpath of root, device, inode of
   root, git directory), so `/Code/Doctalk` and `/code/doctalk` are one workspace. A path from an
   agent's message that matches only case-insensitively resolves with the label "case differs".
11. **Ignored, untracked, generated, vendor.** Untracked-not-ignored files are in (agents forget
   to add, R25). Ignored files are out by default and counted ("n ignored not searched"), in on
   request. Generated Go files (`// Code generated ... DO NOT EDIT.`) and `vendor/` stay in their
   group with a label. Whether they should be a group of their own is ADVICE, not decided here.

## Search and references (2026-11-20, R38)

**Scope.** Text search, Go definitions and Go references by name (tier 1 of the addendum),
over exactly one worktree. Language servers are not here (note 16 decides gopls sharing); every
result names its layer. Main module, no cgo: Go only via `go/scanner` and `go/parser`. The cgo
tree-sitter prototype stays in `index/`; other languages get text search, class "code", and the
result says "no classifier for .ts".

**Packages.**

- `search/workspace`: identity, the boundary walk, the manifest and its stat refresh.
- `search/classify`: per-language rules as data (test paths, token classes).
- `search/blobfacts`: per (language, blob) facts: token spans, definitions, identifier
  occurrences; an in-memory cache now, a per-repository disk store later.
- `search`: queries, grouping, results.

```go
package workspace

type ID struct {
	Root     string // realpath of the worktree's top
	Dev, Ino uint64 // of Root
	GitDir   string // realpath; .git/worktrees/<name> for a linked worktree
}
type Blob [32]byte // SHA-256 of the bytes (R22.4)

func Open(ctx context.Context, dir string) (*Workspace, error)
func (w *Workspace) ID() ID
// Refresh brings the manifest up to date (stat as a hint) and returns an
// immutable view of it.
func (w *Workspace) Refresh(ctx context.Context) (*Snapshot, error)

type Snapshot struct {
	ID       ID
	Files    map[string]Blob // slash paths relative to Root
	Checked  time.Time       // "checked by stat at"
	Skipped  Skipped
}
type Skipped struct {
	NestedRoots       []string // directories holding a .git, not entered
	Ignored, Symlinks int
	Special, Unreadable int
}
```

Boundary rule: walk from the root; never follow a symlink; never enter a directory, other than
the root, that holds an entry named `.git` (any case, any type); skip what `.gitignore` files
in the tree ignore (`review/changeset`'s matcher, read from the tree only, no git process, R9);
read with `gitobj.OpenRegular` and the load budget.

```go
package classify

type Lang struct {
	Name     string
	Exts     []string
	TestPath func(rel string) bool               // Go: *_test.go, any testdata/ segment
	Tokens   func(src []byte) []Span              // nil: unknown, every byte code
}
type Token uint8 // TokenCode, TokenString, TokenComment
type Span struct{ Start, End int; Token Token }
func For(rel string) (Lang, bool)
```

```go
package search

type Layer string
const (
	LayerIndex          Layer = "index"
	LayerLanguageServer Layer = "language server"
)
type Group uint8 // GroupCode, GroupTests, GroupStringsComments, in this order
type Hit struct {
	Path       string // relative to Workspace.Root
	Line, Col  int
	Text       string
	Test       bool           // from the path rule
	Token      classify.Token // from the token at the hit
	Classified bool           // false: unknown language, shown as code
	Group      Group          // Token string/comment -> GroupStringsComments,
	                          // else Test -> GroupTests, else GroupCode
}
type Result struct {
	Workspace    workspace.ID
	Layer        Layer
	Counts       [3]int   // per group, all hits, before any cut
	Hits         []Hit    // grouped, then path, then line
	Unclassified []string // languages with no classifier, "all code"
	Checked      time.Time
	Skipped      workspace.Skipped
	Truncated    bool
}

func Text(ctx context.Context, s *workspace.Snapshot, q Query) (*Result, error)
func Definitions(ctx context.Context, s *workspace.Snapshot, name string) (*Result, error)
func References(ctx context.Context, s *workspace.Snapshot, name string) (*Result, error)
```

`References` is by name (identifier occurrences from `go/scanner`), not by type; the result
says "by name" and keeps `Layer` "index". A language server answer, when one is enabled, is a
separate `Result` with its own layer; the two are never merged silently. Definitions take
`Name`, `pkg.Name` or `Type.Method` as the prototype does.

**Isolation, by construction and by test.** Every query takes a `Snapshot`, and a `Snapshot`
holds only paths under its own root. Blobs are shared; paths never are, so a hit's path comes
from the snapshot, never from the blob cache. Proof obligations:

1. **R38 test, isolation** (`TestR38WorktreeIsolation`): a fixture repository with a main
   checkout, a linked worktree under `.claude/worktrees/x` (not ignored), a sibling worktree, a
   plain nested repository and a symlink from the main checkout to the sibling. Each holds a
   function `Marker` and a unique string; the main checkout and the nested worktree also share
   one identical file. Text, definitions and references from each root return only paths of
   that root, the shared file once at its own path, and `Skipped` names the nested roots and the
   symlink.
2. **R38 test, classes** (`TestR38HitClasses`): one marker in code, in a `_test.go`, under
   `testdata/`, in an interpreted string, a raw string, a line comment, a block comment, the
   same blob at a test and a non-test path, and in a `.xyz` file. Exact groups, order and
   counts; `.xyz` hits are code with `Unclassified: [".xyz"]`.
3. Property: for random trees with nested `.git` entries (file, directory, wrong case), every
   hit's realpath is under the root with no `.git`-holding directory between.
4. Freshness: write a file between two queries (same size) and the second finds the new text;
   a hit whose line changed after the query shows "moved".
5. Identity: the same root opened by two spellings that differ in case is one `ID`; a
   `git worktree move` yields a new `ID`.

**Built first.** (1) `search/workspace` with tests 1, 3 and 5 against fixtures made by our own
writers, not git. (2) `search/classify` for Go, then `search.Text` scanning the snapshot's files
directly with an in-memory (language, blob) span cache, test 2 and 4. (3) Go definitions and
by-name references from `go/parser` and `go/scanner`, giving tier 1 its resolver. (4) Port the
prototype's lookup forms. The disk store, FSEvents and non-Go classifiers wait for a
measurement that asks for them.
