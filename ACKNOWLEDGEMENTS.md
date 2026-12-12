# Acknowledgements

kaagaz draws on ideas, algorithms, ported code, and libraries from the projects below.

## 1. Studied for ideas (no code taken)

Before publication an independent review compared this source with Zed and Helix (comments, identifiers, and function bodies of the text, rope, sum-tree and diff packages) and found no copied code. Some public names in `text/rope` follow Zed's rope API (`TextSummary`, `Bias`, `PointUTF16`); the code behind them is our own.


- **Zed** (GPL-3.0 `crates/editor`; Apache-2.0 `crates/gpui`) — sum-tree rope, multibuffer excerpts, display-map layers, keymap context, action-log tracking, and Markdown preview trade-offs.
- **Helix** (MPL-2.0) — transactions, undo trees, keymap trie and continuation popup, selection model, and histogram diff usage.
- **xi-editor** (Apache-2.0) — rope-science write-ups on persistent B-trees with monoid summaries and metrics, and CRDT trade-offs.
- **Lapce / Floem** — shared document across multiple views and visual-line wrap mapping.
- **gvcode** (`oligo/gvcode`, MIT) — Go/Gio text layout, gutter provider design, and selection painting.
- **CodeMirror 6** (MIT):
  - `@codemirror/state` — `ChangeSet` position mapping, `MapMode`, and selection representation.
  - `@codemirror/view` — decoration kinds, `HeightMap` trade-offs, and viewport measurement lessons.
  - `@codemirror/merge` — chunk-based diff model and `collapseUnchanged`.
  - `@codemirror/commands` — selective undo by mapping foreign edits through history (`history.ts`).
- **difftastic** (`Wilfred/difftastic`, MIT) — structural diff limits and tricky-cases analysis.
- **Visual Studio Code** (MIT) — piece tree, multi-diff editor, `hideUnchangedRegions`, quick-access prefixes, diff view model, and the VS Code keybinding preset (`PresetVSCode`).
- **JetBrains IDEs** — the JetBrains keybinding preset (`PresetJetBrains`) and undo scroll/highlight behaviour.
- **Obsidian** (Live Preview), **Typora**, **Bear 2**, **iA Writer**, and **ProseMirror** — Markdown live-editing models, dimmed always-visible syntax, and scroll/table trade-offs.
- **Neovim** — modal-editing design study and conceal trade-offs.
- **MyGo** (`egoist/mygo`), **go-edit** / **go-glyph** (`go-gui-org`), **Unison** (`richardwilkes/unison`, MPL-2.0), and **Cogent Core / Cogent Code** (`cogentcore/core`) — Go native UI, text shaping, and platform IME survey.
- **Ayu** (`ayu-colors`) — Ayu Dark colour palette used in `cmd/miniharness`'s optional `-look ayu-dark` theme.

## 2. Algorithms reimplemented

All reimplementations below are in Go under `review/diffcore/`:

- **Visual Studio Code diff heuristics** (`heuristicSequenceOptimizations.ts`, MIT):
  - `joinBySliding` (`review/diffcore/heuristics.go`) — follows `joinSequenceDiffsByShifting` (with `maxSlide = 100`, matching `shiftSequenceDiffs`'s `maxShiftLimit`).
  - `mergeTrivialGaps` (`review/diffcore/heuristics.go`) — follows `removeVeryShortMatchingLinesBetweenDiffs`, restricted to trivial lines and single-pass sizing.
  - `innerDiffer.slideTokens` (`review/diffcore/inner.go`) — applies `shiftSequenceDiffs` at token granularity.
  - `innerDiffer.mergeShortGaps` (`review/diffcore/inner.go`) — simplified form of `removeVeryShortMatchingTextBetweenLongDiffs`.
- **Michael Haggerty's indent heuristic** (as in `git --indent-heuristic`):
  - `slide` and `splitPenalty` (`review/diffcore/heuristics.go`) — prefers hunk boundaries after blank lines and before less indented lines.
- **Myers O(ND) linear-space diff, `diff-match-patch` bisection, and `xdiff` cutoff**:
  - `myers.diff` and `myers.split` (`review/diffcore/myers.go`) — Eugene Myers' 1986 section 4b algorithm, edit-graph bisection bookkeeping following Neil Fraser's `diff-match-patch` (Apache-2.0), and square-root cost cutoff as in git's `xdiff`.
- **Histogram diff** (git / JGit):
  - `histogram.anchor` (`review/diffcore/align.go`) — anchors regions on runs of least-frequent keys, falling back to Myers when all common lines are frequent.

## 3. Code ported with its notice

- **sha1dc (`sha1collisiondetection`)** — Copyright 2017 Marc Stevens, Dan Shumow (MIT License), as vendored in `libgit2`:
  - `review/gitobj/sha1cd/ubc.go` — mechanical Go port of `ubc_check.c` (disturbance vector table and unavoidable bit-condition checks); original MIT notice preserved at the top of the file.
  - `review/gitobj/sha1cd/sha1cd.go` — Go port of `sha1.c` collision-detection logic (`sha1_process`, `sha1_compression_states`, `sha1recompress_fast_58/65`); original MIT notice preserved at the top of the file.

- **Gio** (`gioui.org`, Unlicense OR MIT) — `backend/giosurface/gio_ime_copy_test.go` copies unexported declarations of Gio's `app/ime.go` so a test can check our model of Gio's input-method rules against Gio itself; taken under the Unlicense.

## 4. Built on

### Direct Go module dependencies (across all five `go.mod` files)

- **Gio** (`gioui.org` v0.10.3) — low-level window, GPU draw ops, and input surface (root `go.mod`; imported only in `backend/giosurface/`).
- **go-text/typesetting** (`github.com/go-text/typesetting` v0.3.5) — font scanning, shaping, and text metrics (root `go.mod`).
- **uniseg** (`github.com/rivo/uniseg` v0.4.7) — Unicode grapheme cluster segmentation (root `go.mod`).
- **golang.org/x/image** (v0.26.0), **golang.org/x/sys** (v0.39.0), **golang.org/x/text** (v0.32.0) — embedded Go fonts, OS syscalls, and Unicode utilities (root `go.mod`, `cmd/miniharness/go.mod`).
- **Fyne** (`fyne.io/fyne/v2` v2.8.2) — Fyne host widget adapter and test hosts (`embed/fyne/go.mod`, `cmd/miniharness/go.mod`, `testrig/resizelag/host/go.mod`).
- **fyne-io/terminal** (`github.com/fyne-io/terminal`) and **creack/pty** (`github.com/creack/pty` v1.1.21) — terminal widget and PTY support in the example host (`cmd/miniharness/go.mod`).
- **goldmark** (`github.com/yuin/goldmark` v1.8.2) — CommonMark/GFM differential test oracle (`view/mdstyle/oracle/go.mod`).

### Runtime tools

- **gopls** (`golang.org/x/tools/gopls`) — Go definitions, references, implementations, and rename.
- **git** — diff review file listing, merge-base resolution, and blob reads.

<!-- Verification citations (one file:line per entry):
Zed: notes/design/01-buffer-and-anchors.md:28
Helix: notes/design/08-keymaps-and-modal-editing.md:149
xi-editor: notes/design/01-buffer-and-anchors.md:31
Lapce / Floem: notes/design/06-multibuffer.md:57
gvcode: notes/design/05-text-view-rendering.md:49
@codemirror/state: notes/design/01-buffer-and-anchors.md:30
@codemirror/view: notes/design/05-text-view-rendering.md:45
@codemirror/merge: notes/design/06-multibuffer.md:56
@codemirror/commands: text/history/DECISIONS.md:119
difftastic: notes/design/02-diff-review.md:70
VS Code (studied): notes/design/05-text-view-rendering.md:46
JetBrains: ui/keymap.go:116
Obsidian: notes/design/07-markdown-live-editing.md:83
Typora: notes/design/07-markdown-live-editing.md:82
Bear 2: notes/design/07-markdown-live-editing.md:87
iA Writer: notes/design/19-markdown-prose-plan.md:7
ProseMirror: notes/design/07-markdown-live-editing.md:86
Neovim: notes/design/08-keymaps-and-modal-editing.md:32
MyGo: notes/design/05-text-view-rendering.md:50
go-edit: notes/design/05-text-view-rendering.md:51
go-glyph: notes/design/05-text-view-rendering.md:52
Unison: notes/design/05-text-view-rendering.md:54
Cogent Core / Cogent Code: notes/design/00-go-ui-foundations.md:28
Ayu: cmd/miniharness/look.go:12
VS Code joinSequenceDiffsByShifting (joinBySliding): review/diffcore/heuristics.go:81
VS Code removeVeryShortMatchingLinesBetweenDiffs (mergeTrivialGaps): review/diffcore/heuristics.go:242
VS Code shiftSequenceDiffs (slideTokens): review/diffcore/inner.go:122
VS Code removeVeryShortMatchingTextBetweenLongDiffs (mergeShortGaps): review/diffcore/inner.go:231
Michael Haggerty indent heuristic (slide / splitPenalty): review/diffcore/heuristics.go:83
Myers / diff-match-patch / xdiff: review/diffcore/myers.go:9
Histogram diff (git / JGit): review/diffcore/align.go:142
sha1dc ubc_check.c port: review/gitobj/sha1cd/ubc.go:3
sha1dc sha1.c port: review/gitobj/sha1cd/sha1cd.go:1
gioui.org: go.mod:6
go-text/typesetting: go.mod:7
rivo/uniseg: go.mod:8
golang.org/x/image: go.mod:9
golang.org/x/sys: go.mod:10
golang.org/x/text: go.mod:11
fyne.io/fyne/v2: embed/fyne/go.mod:6
fyne-io/terminal: cmd/miniharness/go.mod:8
creack/pty: cmd/miniharness/go.mod:7
yuin/goldmark: view/mdstyle/oracle/go.mod:7
gopls: lookup/goplsclient/client.go:104
git: review/gitlist/run.go:130
-->
