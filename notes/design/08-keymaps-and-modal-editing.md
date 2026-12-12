# 08 — Keymaps and modal editing: vim, emacs, VS Code, JetBrains

Written 2026-11-19 by Claude. Design study, no production code. It reads `view/` as it stood
that afternoon (`command.go`, `input.go`, `motion.go` had just landed) and proposes changes to it.

Path shorthand used in citations:

- `VS/` = `refs/microsoft_vscode/src/vs/`
- `CMV/` = `refs/codemirror_view/src/`, `CMC/` = `refs/codemirror_commands/src/`
- `ZED/` = `refs/zed-industries_zed/` (GPL: ideas only)
- `HX/` = `refs/helix-editor_helix/` (MPL: ideas only)
- `GIO/` = `~/go/pkg/mod/gioui.org@v0.10.3/app/`

Claims marked **(unverified)** come from memory or from a web fetch that did not return the
primary page. Everything else was read in `refs/`, in our own code, or on the cited page.

## Summary of decisions (one screen)

1. **Three keymaps are tables; vim is a second editor.** VS Code and JetBrains are data files
   plus about 25 commands we lack. Emacs is a data file plus about 400 lines of state. Vim is
   8 to 10 thousand lines and drives almost every core requirement below. Plan for that
   asymmetry; do not design "four equal keymaps".
2. **The core is seven things**, all small:
   a command table with declared arguments and a result;
   motions and text objects as pure functions that can fail and that carry a kind;
   one `Stroke` type carrying physical key, logical key and produced text;
   a key/value context with a small boolean `when` language;
   layered keymap sources with exact conflict detection;
   an input-layer interface that gives the layer a host (read text, run commands, group undo);
   five shared services (registers, edit sessions, marks and jump history, selection shape,
   command recorder).
3. **Vim is a native Go layer. We do not embed Neovim.** Our buffer is a revision log that agents
   write into, with per-actor undo. Neovim would be a second owner of text and undo, which is
   exactly where vscode-neovim's worst bugs live. Neovim is used as a **test oracle** instead.
4. **The keyboard path is the real risk, not the keymap.** Gio on macOS gives us no physical key
   code, sends every key to the text system first, and delivers a letter twice (once as text,
   once as a key). Vim normal mode, option-as-meta, non-Latin layouts and dead keys all need a
   hook that runs **before** the input method. This needs a Gio patch or our own Cocoa layer.
5. **Input-method rule:** while a composition is open, no keymap or layer sees any key. Outside
   one, bound strokes are resolved before the input method, unbound ones go to it.
6. **Agent edits mid-command:** layer state never holds byte offsets across events, only markers
   or nothing. Human commands should be computed on the revision the human last saw painted, so
   the buffer's existing conflict rule refuses a delete that overlaps text the agent just changed.
7. **Order:** core changes now (about 1.5k lines), then mac default plus VS Code preset, then
   the first vim slice with the oracle harness, then JetBrains, emacs, the second vim slice.
8. **Refused:** embedded Neovim, vimscript or `init.lua`, vim's regex dialect, vim's undo tree,
   elisp, the user's `DefaultKeyBinding.dict`, a plugin API for input layers, a Helix layer.

Where the brief's framing is weak:

- "Smallest core that makes all four possible" hides that one of the four sets the size.
- "Vim as an input layer, not a keymap" is right but not enough: a layer that only returns
  command names (today's `InputLayer`, `view/input.go:31`) cannot implement an operator.
- "Prove a vim layer correct" overstates what differential testing gives. It gives agreement
  with Neovim on a generated subset. The subset's grammar is the limit of the claim.
- "Users will each want their own bindings" is an assumption. The issue trackers show
  people abandoning emulations over undo, latency and input-method bugs, not missing bindings.
  Ask the actual first users which of the four they use (question 1 at the end).

---

## 1. What the references do

### 1.1 VS Code: resolver and context keys (MIT)

- **Commands are string ids with untyped args.** A rule is `{id, args?, when}`
  (`VS/platform/keybinding/common/keybindingsRegistry.ts:44-61`). Dispatch is
  `executeCommand(id, args)` (`abstractKeybindingService.ts:386-392`). Argument checks are
  optional metadata (`VS/platform/commands/common/commands.ts:48-54`).
- **Resolution: last match wins.** Defaults are followed by user rules
  (`keybindingResolver.ts:79`), and the lookup scans from the end for the first rule whose
  `when` holds (`keybindingResolver.ts:416-428`). Defaults are sorted by weight tiers
  (`keybindingsRegistry.ts:70-77`: editor core 0, editor contrib 100, workbench 200,
  built-in extension 300, external extension 400).
- **Removal rules.** A user rule whose command starts with `-` removes a default; matching uses
  "is this `when` entirely included in that one" (`keybindingResolver.ts:92-130`). This is a
  heuristic, not a decision procedure.
- **Chords.** Results are `NoMatchingKb`, `MoreChordsNeeded`, `KbFound`
  (`keybindingResolver.ts:12-34`). Chord mode ends after 5 s or on focus loss
  (`abstractKeybindingService.ts:175-191`). The status bar says "(X) was pressed. Waiting for
  second key of chord..." (`:202`). A wrong second key is **swallowed** with a message
  (`:344-352`).
- **Prefix conflicts are silent.** If `ctrl+k` and `ctrl+k ctrl+c` both match, whichever was
  added later wins and the other is unreachable (`keybindingResolver.ts:213-247`).
- **Context keys.** Grammar: `||`, `&&`, `!`, `==`, `!=`, `<`, `<=`, `>`, `>=`, `=~`, `in`,
  `not in` (`VS/platform/contextkey/common/contextkey.ts:96-114`). Editor keys include
  `editorTextFocus`, `editorReadonly`, `editorHasSelection`, `editorHasMultipleSelections`,
  `editorColumnSelection`, `isComposing`, `editorLangId`
  (`VS/editor/common/editorContextKeys.ts:16-78`).
- **Physical versus logical keys.** Two chord types: `KeyCodeChord` and `ScanCodeChord`
  (`VS/base/common/keybindings.ts:79,139`). On macOS and Linux the default is to dispatch on
  the scan code (`VS/platform/keyboardLayout/common/keyboardConfig.ts:36-43`). Physical
  bindings are written `[KeyZ]` (`VS/workbench/services/keybinding/common/macLinuxKeyboardMapper.ts:424`).
- **Input methods.** A composing key event is turned into a sentinel key code
  (`VS/base/browser/keyboardEvent.ts:156-162`) and the dispatcher drops it
  (`abstractKeybindingService.ts:230-238`).
- **Modifier-only chords** (shift shift) are a separate mechanism (`abstractKeybindingService.ts:250-304`).

### 1.2 CodeMirror (MIT)

- **Bindings are data**: `key`, `mac`, `win`, `linux`, `run`, `shift`, `scope`, `preventDefault`
  (`CMV/keymap.ts:31-75`).
- **Commands return a boolean.** `false` means "not handled, try the next binding"
  (`CMV/extension.ts:16`; `CMV/keymap.ts:230-239`). This gives fall-through for free.
- **A key that is both a binding and a prefix is a load-time error** (`CMV/keymap.ts:160-166`).
  Prefix timeout is 4 s (`:154`). A wrong second key is swallowed (`:222-228`).
- **Non-US layouts.** Try the produced key name first. If nothing matches and a modifier is
  held, retry with the US base name for that key code. Skip the retry for AltGr on Windows and
  for Alt alone on macOS, because those type characters (`CMV/keymap.ts:248-267`).
- **Composition.** All key events are dropped while composing (`CMV/input.ts:171-184`).
- **The macOS default keymap includes the emacs-style control keys** as mac-only bindings
  (`CMC/commands.ts:973-989`, appended at `:1058`).
- There is **no vim or emacs package under `refs/`** (the replit `codemirror-vim` repo was not
  cloned). Nothing in this note relies on its source.

### 1.3 Zed (GPL: ideas only)

- **Context is a stack**, from window down to the focused element. Predicates have identifiers,
  `key == value`, `!`, `&&`, `||` and a descendant operator `a > b`
  (`ZED/crates/gpui/src/keymap/context.rs:170-195`).
- **Precedence**: deeper context wins, then later-defined wins, and user bindings load last
  (`ZED/crates/gpui/src/keymap.rs:154-160`).
- **Pending keys time out after 1 s and are replayed**, first as shorter bindings, then as typed
  text (`ZED/crates/gpui/src/window.rs:1444`, `:6680-6695`, `:6906-6936`). This is what makes
  `j k` → escape usable in insert mode.
- **Layouts.** A stroke matches a binding by physical key or by the character it types
  (`ZED/crates/gpui/src/platform/keystroke.rs:70-110`). A per-group flag remaps bindings for
  non-US layouts (`ZED/crates/gpui/src/platform/keyboard.rs:16-23`).
- **Vim is about 49,000 lines of Rust** in `ZED/crates/vim/src/` (motions 5.7k, text objects
  4.1k, ex commands 3.8k, a Helix mode 5.0k, tests 3.4k). The keymap file is 1,322 lines
  (`ZED/assets/keymaps/vim.json`). Bindings are data; behaviour is code.
- **What the editor core gives vim**: clip the cursor at line ends, cursor shape, turning text
  input off, undo grouping across transactions
  (`ZED/crates/vim/src/vim.rs:1019-1027`, `:1302`).
- **Visual block is multiple selections** kept rectangular by a horizontal goal
  (`ZED/crates/vim/src/visual.rs:291`).
- **Dot repeat records resolved actions and inserted text**, not keys
  (`ZED/crates/vim/src/state.rs:1039`; `normal/repeat.rs:101`). Macros reuse it (`repeat.rs:185`).
- **Counts are split** into one before and one after the operator, so `3d2w` works
  (`ZED/crates/vim/src/state.rs:250-289`).
- **Tests replay recorded Neovim sessions.** With a build feature on, tests drive a real `nvim`
  and write one JSON file per test; without it they replay the file. 309 recordings
  (`ZED/crates/vim/src/test/neovim_connection.rs:41-48`, `:485`, `:502`). Compared: text with
  selection marks, and mode (`neovim_backed_test_context.rs:36-63`).
- **Other presets are small**: emacs 203 lines, JetBrains 240, VS Code 91
  (`ZED/assets/keymaps/macos/`). Emacs mark and kill ring are core editor actions
  (`ZED/assets/keymaps/linux/emacs.json:33-68`).

### 1.4 Helix (MPL: ideas only)

- **The keymap is a trie** with labelled nodes and "sticky" nodes that stay active after a match
  (`HX/helix-term/src/keymap.rs:23-31`, `:307-350`).
- **Pending keys show a popup listing every continuation** (`HX/helix-term/src/keymap.rs:57`;
  `HX/helix-term/src/ui/editor.rs:973`).
- **Motions are pure functions from a range to a range**
  (`HX/helix-core/src/movement.rs:168`; `HX/helix-core/src/textobject.rs:71`). One function
  serves both move and extend (`HX/helix-term/src/commands.rs:728`).
- **Count and register travel in the command context** (`HX/helix-term/src/commands.rs:104-112`).
- **Macros are key text in a register**, replayed through the normal key path with a recursion
  guard (`HX/helix-term/src/commands.rs:6915-6984`).

### 1.5 JetBrains (public documentation)

- A keymap is a named set of shortcuts per action. Predefined macOS keymaps: "macOS" (default),
  "IntelliJ IDEA Classic", "macOS System Shortcuts"
  (jetbrains.com/help/idea/configuring-keyboard-and-mouse-shortcuts.html).
- Shortcuts can have a second stroke. Actions can also have mouse shortcuts and abbreviations.
- The settings page warns on conflicts and can find actions by shortcut (same page).
- A custom keymap stores only its differences from its parent **(unverified, from memory)**.

### 1.6 What users say the vim emulations get wrong

| Emulation | Most-cited problems | Source |
|---|---|---|
| VSCodeVim | Undo: #2007 "u will undo all the stack", #1490 undo stack not in sync with the host. Speed: #2021, #2216 (unusable in insert mode on large files), #3957. Config: #463 `.vimrc` support. | github.com/VSCodeVim/Vim issues sorted by reactions |
| vscode-neovim | #2117 phantom cursor, #2267 lockups in insert mode ignoring Esc, #459 undo tree, #58 folding, #983 scrolling. README: dot repeat differs, jump list is the host's, other extensions block start-up. | github.com/vscode-neovim/vscode-neovim |
| IdeaVim | Undo follows the IDE and differs from vim. Macros against completion (VIM-2712). Stray carets after block-visual undo (VIM-4112). | JetBrains help "Using IdeaVim"; YouTrack |
| Zed | Docs: "does not replicate Vim one-to-one"; no `:map`; different regex engine; block mode is multi-cursor. Issue numbers not retrieved. | zed.dev/docs/vim |
| CodeMirror vim | Not retrieved. | (unverified) |

What this says about scope:

- **The complaints are about the seams, not the feature list.** Undo that disagrees with the
  host, typing latency, cursors that desynchronise, input methods, folds. These come from
  bolting vim onto an editor through an extension API or a second process.
- We own both sides, in one process. Undo, cursor and latency are right by construction if
  the layer uses the core's own selection and history.
- So the scope rule is: **a smaller command set that is exactly right, with the seams designed
  first**. A long feature list with soft seams repeats their mistakes.
- The one demand we cannot meet is `.vimrc` and plugins. Say so in the docs on day one.

---

## 2. The command model

### 2.1 What is there now, and what has to change

`view/` already has the right shape: a command table (`view/command.go:22-39`), motions as pure
functions (`view/motion.go:33-45`), a data keymap (`view/input.go:53-62`) and an `InputLayer`
interface (`view/input.go:31-40`). Seven things would have to be torn up later if left as is:

| # | Today | Problem | Change |
|---|---|---|---|
| 1 | `Run func(e, h, a)` returns nothing (`command.go:25`) | No fall-through, no "stop the macro when a command fails", no way for an operator to see that its motion failed | Return a result: done, failed, or not applicable |
| 2 | `Motion.Fn(c, pos) int` (`motion.go:35`) | Cannot tell "already there" from "failed"; no kind; no argument | Return `(pos, ok)`; add kind and argument (§2.3) |
| 3 | `Args{Count, Text}` (`command.go:13-17`) | Vim needs register and character; emacs needs the prefix flag | Declared parameters per command (§2.2) |
| 4 | `Context` is four booleans (`input.go:13-18`) | Layers, panes and review views cannot add keys | Key/value set (§2.4) |
| 5 | `InputLayer.Key` returns invocations (`input.go:31-40`) | A modal layer must read text and selections to decide | Give the layer a host (§2.7) |
| 6 | `port.KeyEvent{Key, Rune, Mods}` (`port/port.go:146-152`) | No physical key, no produced text, no repeat flag | `Stroke` (§2.5) |
| 7 | "First match wins" in one list (`input.go:60`) | No user overrides, no presets, no conflict report | Ordered sources (§2.6) |

Two smaller notes on the current code:

- `select.*` and `selection.*` are two namespaces for one idea (`command.go:171-178`). Merge them.
- `lineCopy` (`view/commands.go:289-291`, `:322`) is a one-entry register with a "linewise"
  kind. Generalise it into the register service (§2.8) instead of growing more special cases.

### 2.2 Commands: names, arguments, result

- **Names** are `namespace.verbNoun`, lower camel case, stable for ever: `cursor.wordLeft`,
  `line.moveUp`, `comment.addOnSelection`, `review.nextChange`.
- **One registry for the whole app**, not one per view. The palette, the keymap loader, the
  recorder and the docs all read it.
- **Aliases.** Keep a table from VS Code and JetBrains ids to ours
  (`editor.action.moveLinesUpAction`, `EditorDuplicate`). It costs about 150 lines of data and
  lets a user paste bindings they already have. Optional, but cheap once names are stable.
- **Declared parameters.** Each command lists what it reads:

  ```go
  type Param struct { Name string; Kind ParamKind; Optional bool }  // Int, String, Rune, Bool, Enum
  type Command struct {
      Name, Doc string
      Params    []Param
      Flags     CmdFlags // Edits, Motion, Quiet, Repeatable, Jump
      Run       func(cx *Ctx, a Args) Result
  }
  type Result uint8 // Done, Failed, NotApplicable
  ```

  `Args` stays a small struct (`Count`, `Text`, `Register`, `Char`, `Prefix`, plus a string map
  for the rare rest). The keymap loader rejects an argument the command does not declare. This
  is the VS Code metadata idea (`commands.ts:48-54`) made mandatory.
- **Count is universal.** A command that declares `Count` handles it. For one that does not,
  the dispatcher repeats it. That single rule serves vim counts and the emacs universal argument.
- **`Result` matters three ways**: binding fall-through (CodeMirror's boolean), macros stopping
  on the first failure, and an operator doing nothing when its motion fails (`dfx` with no `x`).
- Weak point: a fixed `Args` struct is not extensible by third parties. There are no third
  parties and no plugin API is planned, so this is the right trade today.

### 2.3 Motions and text objects

```go
type MotionKind uint8 // Exclusive, Inclusive, Linewise
type Motion struct {
    Name  string
    Kind  MotionKind
    Jump  bool                                        // records the jump history first
    Fn    func(c *MotionCtx, pos int) (to int, ok bool)
    // Vertical, Collapse, Page as today
}
type TextObject struct {
    Name string
    Fn   func(c *MotionCtx, r Range, inner bool) (Range, bool) // takes a range so repeats grow it
}
```

- `MotionCtx` gains `Arg` (the character for find, the pattern for search, the mark name) and
  the existing view hooks.
- `ok == false` also means "fell off the end of this item", which a composite document uses to
  move to the next item (§6.5).
- The three generated families stay: `cursor.X`, `select.X`, `delete.X` (`command.go:169-177`).
  Vim's operators are a fourth consumer of the same table, not a parallel one.
- Text objects registered by the vim layer (`inner brackets`, `a paragraph`) become ordinary
  `selection.select…` commands for everyone.

### 2.4 Context and `when`

- **Context is a flat map of string to string or bool**, built per dispatch from three
  contributors: the focused view (focus, read-only, has selection, cursor count, item kind,
  column mode), the pane (`view == editor | review | tour | commentDraft | palette`), and the
  active layer (`vim.mode`, `vim.pending`, `emacs.mark`, `prefixArg`).
- **Grammar**: `!`, `&&`, `||`, `==`, `!=`, parentheses. Nothing else.
  - No regex match, no `in`, no numeric comparison. VS Code has them
    (`contextkey.ts:96-114`); they exist mainly for extensions.
  - No context stack or descendant operator (Zed, `context.rs:170-195`). A flat map with a
    `view` key covers our pane depth. Revisit if panes nest three deep.
- **Unknown keys are a load error**, as the current loader already does (`input.go:172-174`).
- **Because the language is this small, conflicts can be decided exactly** (§2.6).

### 2.5 Strokes, the OS and input methods

This is the hardest part of the note and the least visible.

**What a stroke must carry**

```go
type Stroke struct {
    Code   KeyCode // physical position, named after the US key: KeyA, Digit1, BracketLeft
    Key    rune    // what this position types in the user's ASCII-capable layout, unshifted
    Text   string  // what the OS would insert for this press, if anything
    Mods   Mods    // shift, ctrl, alt, cmd; with left/right for alt
    Repeat bool
}
```

- **Default match is on `Key`**: `cmd-z` means "the key that types z". On AZERTY that is the key
  labelled Z, which is what the user expects.
- **Physical match is opt-in**: `cmd-[KeyZ]` binds a position (VS Code's syntax,
  `macLinuxKeyboardMapper.ts:424`). Use it for position-meaningful keys such as `hjkl`, only if
  a user asks.
- **Non-Latin layouts** (Russian, Greek): `Key` comes from the user's ASCII-capable layout
  (macOS keeps one: `TISCopyCurrentASCIICapableKeyboardLayoutInputSource`), so shortcuts and
  vim normal mode work without switching layout. This is vim's `langmap` problem solved once.
- **Shifted symbols**: bind what is typed. `cmd-?` and `cmd-shift-/` are the same stroke on a
  US layout and different on a German one. Normalise to "character typed, plus non-shift
  modifiers" when the character is not a letter, as CodeMirror does (`CMV/keymap.ts:248-267`).

**The dispatch rule**

1. **A composition is open** (marked text exists): the stroke goes to the input method and
   nowhere else. No keymap, no layer, no exception for Escape. The context key `composing` is
   for the status strip only.
2. **Otherwise the backend asks the input layer first**, synchronously, before the text system:
   "is this stroke yours?"
   - Bound (or the layer is in a mode that takes raw keys): run it; the text system never sees it.
   - Prefix of a sequence: hold it; show the pending state.
   - Neither: hand the event to the text system. It may insert text, start a composition, start
     a dead key, or call back with a command selector.
3. **Text from the text system** arrives through `ReplaceText` as today and reaches the layer's
   `Text` method only for plain typing (`view/ime.go:84-91`). Composition and dead-key
   replacements are applied as asked and are never commands (`view/ime.go:95`).

Zed dispatches bindings before the input method for the same reason
(github.com/zed-industries/zed/issues/20425). VS Code and CodeMirror run in a browser, where
the browser makes the same split for them.

**What each OS feature needs**

| Feature | Behaviour | Needs |
|---|---|---|
| IME composition (Japanese, Chinese, Korean) | Rule 1. Enter, arrows, Escape, Backspace go to the candidate window. | Backend must not emit strokes while marked text exists |
| Vim normal mode with an IME on | The layer is in "raw" mode: step 2 claims every stroke, so `j` moves down and never starts a composition. Insert mode returns to normal text input. | Pre-IME hook |
| Dead keys (`^` on German, option-e on US) | Unbound: the text system composes them. In vim normal mode the raw path translates without dead-key state, so `^` is "first non-blank" at once. | Pre-IME hook; translation with dead keys off |
| Option as meta | Setting per side (left, right, both, none), default **none**: option types characters, which non-US users need. With it on, `alt-f` is a stroke with empty `Text`. Independent of the setting, an alt stroke that **is bound in the current context** runs the binding; unbound, it types. | Pre-IME hook; left/right alt in `Mods` |
| Press-and-hold accent popup | Shown by the text system, so raw mode never shows it and `hjkl` repeat. In insert mode it stays unless the user turns it off. VSCodeVim and vscode-neovim both tell users to disable it globally (their READMEs). | Nothing extra once the hook exists |
| Cocoa text key bindings (ctrl-a, ctrl-e, ctrl-k, ctrl-y, ...) | We bind them **as data in the mac base keymap**, as CodeMirror does (`CMC/commands.ts:1058`). ctrl-k and ctrl-y use the kill ring, not the clipboard, as in Cocoa **(unverified detail)**. | Kill ring service |
| The user's `DefaultKeyBinding.dict` | **Not honoured.** Gio discards the selector the text system resolves and re-emits the key (`GIO/os_macos.go:622-640`). Honouring it means mapping about 100 selectors to commands. | Refused for now |
| Modifier-only taps (JetBrains double shift) | Needs modifier press and release as events. | Port addition; deferred |
| System shortcuts (cmd-tab, cmd-space, cmd-h) | Never reach us. The conflict checker warns when a binding uses one from a known list. | A list |

**The Gio problem, stated plainly**

- `GIO/os_macos.m:138-141` reads `charactersIgnoringModifiers` on key down and never passes the
  key code. There is no physical key.
- `GIO/os_macos.go:592-596` calls `interpretKeyEvents` for **every** key down before anything
  else. There is no pre-IME hook.
- A plain letter then arrives twice: as inserted text and as a key event (`os_macos.go:599-617`).
  Our backend avoids the duplicate only because it filters for named keys and four shortcuts
  (`backend/giosurface/gio.go:165-173`).
- On a Russian layout `charactersIgnoringModifiers` is Cyrillic, so `cmd-c` probably does not
  match **(unverified; experiment 1)**.

So items 4 and 5 of the summary cannot be built on unpatched Gio. Note 05 already says keys
during composition are "not verified at runtime" (`05-text-view-rendering.md`, §4.10). This is
the first risk in §9.

### 2.6 Keymap sources, overrides, conflicts, pending state

**Sources, highest priority first**

1. User file (`keymap.toml` or JSON; format is a detail).
2. The chosen preset: `vscode`, `jetbrains`, `emacs`, or `vim` (vim's non-modal part).
3. The product's own bindings (comments, review, agent) for that preset.
4. The platform base (`MacKeymap` today, `view/input.go:240-312`).

- Across sources, higher wins. A user entry with an empty command unbinds.
- Within one source, two bindings with the same keys and overlapping `when` are an **error**,
  not an ordering question. This replaces both "first wins" and "last wins".

**Exact conflict detection**

- With only boolean operators over a finite set of keys, "can both `when` clauses hold at once"
  is decidable by enumeration: the keys mentioned in the two clauses, each over the values
  mentioned plus "other". In practice under 1,000 assignments.
- The loader reports three things, with source file and line:
  - **Ambiguous**: same keys, overlapping `when`, same source.
  - **Shadowed**: a binding that can never fire because a higher source covers its whole `when`.
  - **Prefix conflict**: `ctrl-k` bound where `ctrl-k ctrl-c` is also reachable. CodeMirror
    makes this an error (`CMV/keymap.ts:160-166`); VS Code lets one silently win
    (`keybindingResolver.ts:213-247`). We make it an error in keymap sources.
- The existing `MacKeymap` already has one pattern this catches as harmless duplication: two
  `escape` bindings to the same command under different conditions (`input.go:302-303`), which
  `||` would express as one.

**Sequences and pending display**

- Sequences are a trie of any length (emacs needs three: `ctrl-x r t`).
- **No timeout** for keymap sequences. Escape, a pointer click or focus loss cancels. VS Code
  uses 5 s, CodeMirror 4 s, Zed 1 s; a timeout only matters when a prefix is also a binding,
  which we forbid.
- A wrong continuation is **swallowed** with a message naming the keys, as VS Code and
  CodeMirror do. `KeymapLayer` already does this (`input.go:227`).
- The status strip shows the pending keys at once (already wired, `view/editor.go:582`).
  After about 400 ms a small list shows every continuation and its command name (Helix's
  popup, `HX/helix-term/src/keymap.rs:57`). The trie makes it free and it teaches the keymap.
- The one case that needs timeout and replay is a **typed sequence in insert mode** (`j k` for
  escape). That belongs to the vim layer, which shows the `j`, waits, and either removes it or
  leaves it. It is not a keymap feature.

**User-facing tools** (cheap, and what makes custom bindings bearable)

- "What does this key do here": press a key, see every binding that matched and why the winner won.
- "Where is this command bound": palette shows the binding next to every command.
- Reload on save, with errors shown in the status strip and the old keymap kept on error.

### 2.7 The input-layer interface

```go
type InputLayer interface {
    // Claims reports, before the input method sees the stroke, whether the layer wants it.
    Claims(s Stroke, cx Context) Claim // No, Yes, Prefix
    Key(s Stroke, h LayerHost)         // only called when Claims said Yes or Prefix
    Text(text string, h LayerHost)     // plain typing, outside a composition
    Pending() PendingInfo              // keys so far, and continuations for the popup
    Context(set func(key, value string))
    Reset()                            // focus loss, pointer click, document switch
}

type LayerHost interface {
    Exec(name string, a Args) Result
    Snapshot() TextView                  // text and selections at the painted revision
    SetSelections(sel selection.Set)
    Motion(name string) (Motion, bool)
    Registers() *Registers
    BeginEdit(label string) EditSession  // one undo group until End
    SetCursorStyle(CursorStyle)          // bar, block, underline, hollow; clamp at line end
    SetRawKeys(on bool)                  // layer takes every stroke before the input method
    Marks() *Marks; Jumps() *Jumps
    Message(string)
}
```

- `KeymapLayer` implements this in about the lines it has now. It never calls `Snapshot`.
- Layers are **per view**, created from a per-app factory. A comment draft box gets its own
  vim state and starts in insert mode.
- The layer never touches the buffer directly. Everything goes through `Exec` or an edit
  session, so the recorder, read-only checks and conflict rules apply to vim as to everyone.

### 2.8 The five shared services

| Service | What it is | Who uses it | Size |
|---|---|---|---|
| **Registers** | Named slots. An entry is a list of strings (one per cursor) plus a kind: characterwise, linewise, block. Slots: system clipboard, a ring of recent entries, named letters. On macOS the kind rides along as a private pasteboard type. | vim registers, emacs kill ring, VS Code per-cursor paste, today's `lineCopy` | 300 |
| **Edit sessions** | A token that makes every human transaction until `End` one undo group. Today there are only per-transaction hints (`text/buffer/buffer.go:44-49`). | vim insert session, `cw`, macro as one undo step, IME composition, snippet expansion | 150 |
| **Marks and jump history** | Named positions and a back/forward list, stored as buffer markers so agent edits move them. | vim marks and ctrl-o, JetBrains and VS Code Back/Forward, emacs mark ring | 250 |
| **Selection shape** | `selection.Set` gains `Shape`: `Free` or `Block`. A block set is **derived** from one anchor corner, one head corner and a pixel-x goal; it is rebuilt after every mapping. | vim ctrl-v, VS Code column select, JetBrains column mode, emacs rectangles | 250 |
| **Recorder** | An observer on `Exec` that sees each invocation and result. | vim dot repeat, emacs keyboard macros, a generic "repeat last command", bug reports | 100 |

One gap the recorder exposes: an IME commit is not a command (`view/ime.go:95`), so the recorder
must be told the committed text as a synthetic `edit.insert` or dot repeat loses it.

---

## 3. Vim

### 3.1 Why it is a layer with state, and what the state is

- Vim's grammar is `[register] [count] operator [count] (motion | text object)`, plus modes.
  That is a parser over strokes with memory. A table of bindings cannot hold "the `d` typed two
  strokes ago".
- The table still exists: `w` → motion `vim.wordForward`, `d` → operator `delete`. Zed keeps
  1,322 lines of such data and the grammar in code (§1.3). We do the same.
- Layer state, all free of byte offsets:
  - mode: normal, insert, replace, visual, visual line, visual block, operator-pending, command line
  - pending: register, count before, operator, count after, partial key
  - last change (for `.`): operator, motion or object, counts, register, inserted text
  - last find (`;` `,`), last search, last substitute
  - macro being recorded; the insert session token

### 3.2 Feature by feature: layer or core

| Feature | Lives in | Core support needed |
|---|---|---|
| Modes | layer | cursor style; clamp at line end; raw keys (§2.7) |
| Operators × motions × objects | layer, over the shared motion table | motion kind and `ok` (§2.3) |
| Counts | layer | `Args.Count` |
| Registers | layer picks the name | register service with kinds; `"+` is the clipboard |
| Dot repeat | layer | recorder; edit session to learn the inserted text |
| Macros | layer: strokes stored as text in a register, replayed through the layer | `Result` to stop on failure; one edit session per replay |
| Marks | layer names them | marks as buffer markers |
| Visual, visual line | layer | none: the selection is the visual area |
| Visual block | layer | selection shape `Block`; ragged right edge for `$` |
| Jump list, change list | layer keys | jump history; change list from the human's undo groups |
| Search `/ ? n N * #` | layer UI and keys | core find service shared with cmd-F; RE2 syntax, smart case |
| Ex commands | layer parser; the palette is the command line | each ex command maps to a core command |
| Undo `u`, ctrl-r | layer keys | the human's history; undo must return what it changed so the cursor can go to the start of the change, as vim does |
| Insert-mode keys (ctrl-w, ctrl-u, ctrl-r, ctrl-o) | layer | none |
| Scrolling (ctrl-d, ctrl-e, zz, zt) | layer keys | view scroll commands with the anchor model of note 05 |

**The cursor question.** Vim's normal-mode cursor sits **on** a character; ours sits between
bytes. Keep the core half-open. The layer treats "on character c" as the caret before c, draws
a block cursor, and clamps the caret off the line terminator. Visual mode selects through the
character under the cursor by extending one grapheme when it builds the range. Zed does the same
with a clip flag (`ZED/crates/vim/src/vim.rs:1025`).

**Undo granularity.** One insert session is one group. `cw` is one group: the delete and the
typed text share the session. A macro replay is one group. `3.` is one group. These need the
edit-session token, because the history's automatic grouping (`GroupAuto`) is time and adjacency
based and would split them.

### 3.3 Embedding Neovim as the engine

What it would mean: run `nvim --embed`, speak msgpack-RPC, mirror our buffer into Neovim, send
it keys, apply the edits it reports back (`nvim_buf_attach`), and mirror cursor and mode. This
is vscode-neovim's design, with the host owning insert mode (its README).

**Do not do it here.** Reasons, strongest first:

1. **Two owners of the text.** Our buffer is a revision log that agents write into at any
   moment, with rebase and "overlap is a conflict" (ARCHITECTURE.md, decisions table). Neovim
   would hold a second copy that is always slightly behind. Every agent edit would have to be
   pushed into Neovim between keystrokes, while Neovim may be mid-command and blocking on
   input (`nvim_get_mode` reports `blocking`). vscode-neovim's phantom cursors (#2117) and
   insert-mode lockups (#2267) are this class of bug with one writer; we have several.
2. **Two owners of undo.** Per-actor selective undo is a headline feature. Neovim's undo tree
   knows nothing of actors. Either `u` goes to Neovim and can undo an agent's text, or it goes
   to us and Neovim's tree is wrong. Undo is already the top complaint in both VS Code
   emulations (§1.6).
3. **It is not a buffer to Neovim.** Reviews and tours are composite documents with positions
   of (item, offset) (note 06). Neovim has no such thing.
4. **Insert mode would be ours anyway**, for IME, completion and latency. Then dot repeat and
   macros cross the process boundary, and vscode-neovim documents that they differ.
5. **A runtime dependency** on the user's installed `nvim` and its version, plus process
   supervision and a restart command (vscode-neovim ships one).

What we give up: the user's `init.lua` and plugins. That is the real reason people choose
vscode-neovim. We cannot serve it either way without the problems above. People who need their
plugins have Neovim in the harness terminal.

What we keep: Neovim as the **oracle** in tests (§7), which uses its fidelity without its state.

### 3.4 The two slices

**Slice 1 (daily editing; ships first)**

- Modes: normal, insert, visual, visual line, replace (`r` only).
- Motions: `h j k l`, `w b e W B E ge`, `0 ^ $ g_`, `gg G`, `{ }`, `%`, `f t F T ; ,`,
  `H M L`, `/ ? n N * #`, `gj gk`, ctrl-d, ctrl-u, ctrl-f, ctrl-b.
- Operators: `d c y > < = gu gU g~`, doubled forms (`dd`), `D C Y`, `x X s S`, `J`, `~`, `r`,
  `p P`, `o O`, `i a I A`.
- Objects: `iw aw iW aW`, `ip ap`, brackets and quotes (`i( a( i[ i{ i< i" i' i``), `it at` later.
- Counts, registers (unnamed, `0`, `a-z`, `+`, `_`), dot repeat, `u` and ctrl-r, `zz zt zb`.
- Ex: `:w :q :wq :x :e :{number} :noh`.

**Slice 2**

- Visual block with `I A c $`; macros `q @ @@`; marks and `'` `` ` ``; ctrl-o and ctrl-i; `g; g,`.
- `:s` with ranges, `:g`, `:d :m :t :sort :normal`; `&`; `gv`; `gi`; `ctrl-a ctrl-x`.
- Surround (`ys cs ds`): not vim proper, but expected by nearly every vim user.
- Insert-mode `j k` style mappings with timeout; user `map`-style entries in the keymap file.

### 3.5 Explicitly not vim

- No vimscript, `init.lua`, autocommands, plugins.
- No vim regex dialect: RE2 with smart case. Zed made the same call (zed.dev/docs/vim).
- No undo tree (`g- g+ :earlier`), no `U`.
- No digraphs, no `q:` window, no `:!` filters at first.
- Window commands (`ctrl-w …`, `:sp`) map onto our panes later, as plain bindings.
- Folding commands wait until the view has folds.

---

## 4. Emacs

**What it needs beyond a table**

- **Prefix keys**: `ctrl-x`, `ctrl-c`, `escape` as meta. All are trie sequences (§2.6). With
  `escape` as a prefix, a lone escape cannot be bound; emacs users use ctrl-g, and three
  escapes cancel, as the VS Code emacs extension does (github.com/whitphx/vscode-emacs-mcx).
- **Meta** is option. Emacs is unusable unless option-as-meta is on for at least one side. The
  preset turns it on for the left option key and says so.
- **Mark and region.** The mark is the selection's anchor. "Mark active" is a layer flag that
  makes every `cursor.X` run as `select.X`. One rewrite rule, no duplicate bindings. Zed
  puts set-mark in the core (`ZED/assets/keymaps/linux/emacs.json:33`).
- **Kill ring.** The register service's ring. Consecutive kills append to the top entry. Yank
  inserts the top; yank-pop replaces the text just yanked, which needs "the last command was a
  yank" and the yanked range as markers. Both are layer state.
- **Universal argument.** `ctrl-u` and digits fill `Args.Count` (4, 16, or the number). The
  bare-prefix-as-flag use (`ctrl-u ctrl-space` pops the mark) is a `when: prefixArg` binding.
- **ctrl-g** cancels pending keys, deactivates the mark, and collapses multiple cursors.
- **meta-x** opens the palette.
- **Rectangles** (`ctrl-x r k`, `ctrl-x space`) map to the block selection shape, which is a
  better model than emacs's own.

**What breaks against multiple cursors**

| Emacs idea | Problem | Ruling |
|---|---|---|
| One mark per buffer | Each of our ranges has its own anchor | Each cursor has its own mark. `ctrl-x ctrl-x` swaps anchor and head on every range. |
| Mark survives while inactive (kill-region works on an unhighlighted region) | Needs a dormant anchor per cursor; cursors merge and split, so the pairing is lost | Dormant mark for the **main cursor only**, kept as a marker. With several cursors, region commands need active selections. |
| Mark ring | Same pairing problem | Main cursor only. |
| Kill ring entry is one string | Ours is one string per cursor | Yank with the same cursor count distributes; otherwise each cursor gets the joined text. This is the existing paste rule (`view/commands.go:328-333`). |
| Appending consecutive kills | Cursor count can change between kills | Append only when the count is unchanged; otherwise start a new entry. |
| Yank-pop | Must replace at every cursor | Fine: the yanked ranges are the selection after yank. |
| Negative arguments, recursive edits, minibuffer semantics | No counterpart | Refused. |

What users report in the VS Code emacs extension: IME input overwritten (#115), the mark moving
on word motion (#775), bindings not applying in other panes (#2074), and sequences limited to
two strokes (its README). The first and last come from VS Code's extension API. The pane issue
is a warning for us: the emacs motion keys must work in the comment draft box and the palette.

---

## 5. VS Code and JetBrains

Both are tables. The work is the commands they assume.

### 5.1 Commands that must exist

VS Code macOS defaults are read from source; file and line are given. JetBrains macOS defaults
are **from memory (unverified)**: check them against the IntelliJ keymap reference card before
writing the table.

| Our command | Exists | VS Code macOS | Source | JetBrains macOS (unverified) |
|---|---|---|---|---|
| `selection.addCursorAbove/Below` | yes | cmd-alt-up/down | `VS/editor/contrib/multicursor/browser/multicursor.ts:50-59,102` | option option+arrow (no plain default) |
| `selection.addNextOccurrence` | yes | cmd-d | `multicursor.ts:729-734` | ctrl-g |
| `selection.skipOccurrence` | no | cmd-k cmd-d | (unverified) | — |
| `selection.removeLastOccurrence` | no | cmd-u (cursor undo) | `VS/editor/contrib/cursorUndo/browser/cursorUndo.ts:133-136` | ctrl-shift-g |
| `selection.addAllOccurrences` | no | cmd-shift-l | `multicursor.ts:803-808` | ctrl-cmd-g |
| `selection.cursorsAtLineEnds` | no | shift-alt-i | `multicursor.ts:154-159` | — |
| `selection.expand` / `shrink` (by syntax) | no | ctrl-shift-cmd-right/left | `VS/editor/contrib/smartSelect/browser/smartSelect.ts:153-160,181-188` | option-up / option-down |
| `selection.column*` (block extend) | no | cmd-shift-alt-arrows | `VS/editor/browser/coreCommands.ts:478-584` | column **mode** toggle: shift-cmd-8 |
| `line.moveUp/Down` | no | alt-up/down | `VS/editor/contrib/linesOperations/browser/linesOperations.ts:196-224` | option-shift-up/down |
| `line.copyUp/Down`, `line.duplicate` | no | alt-shift-up/down | `linesOperations.ts:81-109` | cmd-d |
| `line.delete` | no | cmd-shift-k | `linesOperations.ts:511-516` | cmd-backspace |
| `line.join` | no | ctrl-j | `linesOperations.ts:900-906` | ctrl-shift-j |
| `line.insertBelow/Above` | no | cmd-enter / cmd-shift-enter | (unverified) | shift-enter / option-cmd-enter |
| `comment.toggleLine` (code comment) | no | cmd-/ | `VS/editor/contrib/comment/browser/comment.ts:84-89` | cmd-/ |
| `cursor.matchingBracket` | no | cmd-shift-\ | `VS/editor/contrib/bracketMatching/browser/bracketMatching.ts:32-37` | ctrl-m |
| `nav.gotoLine` | no | ctrl-g | `VS/workbench/contrib/codeEditor/browser/quickaccess/gotoLineQuickAccess.ts:73-84` | cmd-l |
| `nav.back/forward` | no | ctrl-- / ctrl-shift-- (unverified) | — | cmd-[ / cmd-] |
| `statement.moveUp/Down` | no | — | — | shift-cmd-up/down |
| fold, unfold | no | cmd-alt-[ / ] | `VS/editor/contrib/folding/browser/folding.ts:639-646,722-729` | cmd-minus / cmd-plus |

Notes:

- **A naming collision of our own.** "Comment" in this product means a note sent to an agent
  (note 03). `comment.toggleLine` above is a code comment. Use `code.toggleLineComment` and
  keep `comment.*` for agent comments, or users will bind the wrong one.
- **Expand selection by syntax** is the command JetBrains users lean on most. Without a syntax
  tree it degrades to word, brackets, line, paragraph, file. Ship that fallback first and say
  so; it becomes real with Go symbol units (M3) or a parser.
- **Column selection** differs in kind: VS Code has commands; JetBrains has a mode in which
  shift-arrows select a block. The mode is a context key (`columnMode`) plus the same rewrite
  trick as the emacs mark.
- **Language commands** (go to declaration, rename, reformat, next error) get bound in both
  presets but exist only when a language server is on (note 04). Unavailable commands say why.
- JetBrains "complete current statement" is refused: it needs per-language knowledge.

### 5.2 How the two differ on macOS

The same key, opposite meanings. A user switching presets will hit every one of these.

| Key | VS Code | JetBrains (unverified) |
|---|---|---|
| cmd-d | add next occurrence | duplicate line |
| ctrl-g | go to line | add next occurrence |
| cmd-l | select line (unverified) | go to line |
| cmd-backspace | delete to line start | delete line |
| option-up/down | move line | expand / shrink selection |
| option-shift-up/down | copy line | move line |
| shift-cmd-up/down | select to document start/end | move statement |
| cmd-b | toggle sidebar (unverified) | go to declaration |
| cmd-e | use selection for find (unverified) | recent files |
| shift-enter | newline | start new line below, leaving the caret's text |

- Our current base map agrees with VS Code on cmd-d and cmd-alt-up/down (`view/input.go:266-267`,
  `:301`). That is the right default: it is the larger audience and matches macOS text habits.
- Linux and Windows defaults differ again in VS Code (for example add-cursor is shift-alt-up on
  Linux, `multicursor.ts:56-59`). Each preset is a file per platform, as in Zed
  (`ZED/assets/keymaps/macos/`, `linux/`).

---

## 6. What is special here

### 6.1 Product commands need a home in every preset

- New commands: `comment.addOnSelection`, `comment.sendBatch`, `comment.next/prev`,
  `review.nextChange/prevChange`, `review.nextUnit/prevUnit`, `review.markSeen`,
  `hunk.accept/reject`, `agent.undoTurn`, `agent.nextEdit/prevEdit`.
- New context keys: `view` (editor, review, tour, commentDraft, palette), `item` (code, prose),
  `commentAtCursor`, `agentTurnOpen`, `batchPending`.
- Source 3 in §2.6 exists for these: one small file per preset.
- Vim gets the most natural fit. `]c` and `[c` already mean next and previous change in vim's
  diff mode. A **comment operator**, for example `gC{motion}`, makes "comment on this paragraph
  for the agent" `gCip`. No other editor has that and it costs one operator.
- The other three presets need a chord nobody uses. The choice is the owner's (question 4).

### 6.2 Agent edits arriving mid-command

- **Operator pending** (`d` typed, motion not yet): the layer holds an operator name and a
  count. No positions. The agent's edit changes nothing in the layer. When the motion arrives
  it is computed on the text of that moment.
- **The invariant**: layer state holds markers or nothing, never byte offsets, across events.
  Visual mode's anchor is in the selection set, which the view already maps through every
  change (`text/selection/selection.go:91`). Marks, jump entries and "last insert position"
  are markers. Dot repeat stores an operator and a motion, which are position-free.
- **Block selection** is why shape must be derived (§2.8). If an agent inserts a line inside a
  block, a stored list of cursors gets a hole. A block rebuilt from two corners does not.
- **Multi-step commands** (`cw`, `3.`, a macro): each step re-reads the selection. An agent
  edit between steps is the same as one between two keystrokes.
- **The real hazard is not vim-specific**: the user sees a paragraph, types `dap`, and an agent
  edit lands in it one frame earlier. The delete removes text the user never saw. Operators
  make this more likely because they act on larger ranges.
  - Today `Exec` syncs to the head revision before running (`view/command.go:66`) and commits
    against it (`view/commands.go:55`).
  - Proposal: compute human commands on the **last painted revision** and submit with that
    base. The buffer then rebases, and its existing rule refuses an overlap: "your edit met a
    change made at the same moment; nothing was applied" (`view/commands.go:59-60`).
  - This reuses machinery that exists. It needs the feel test in §9 (risk 2) because a refusal
    during fast typing next to a streaming agent could be more annoying than the hazard.

### 6.3 Undo by actor

- `u`, ctrl-/, cmd-z all undo the **human's** last group and never the agent's. This is already
  how `edit.undo` works (`view/commands.go:338-343`).
- A vim user will press `u` right after an agent edit and expect it gone. The message must say
  what happened and name the key for `agent.undoTurn`. ARCHITECTURE.md question 7 is still open.
- When an agent has overwritten text from the user's group, undo is refused whole
  (`view/commands.go:364-366`). In vim that reads as "u did nothing"; the message matters.
- Vim's change list (`g;`) lists the human's changes. Agent changes get their own pair of keys.

### 6.4 Markdown live editing

Note 07 is still being written, so this is a list of constraints for it, not a design.

- **Motions act on the buffer text, never on the rendered form.** Hidden markup is revealed on
  the cursor's line, so no position is unreachable.
- **`j` and `k` are logical lines** in vim. In prose with soft wrap that jumps a paragraph.
  Offer `j` → `gj` in prose items as a setting; many vim users set this themselves.
- **Block selection in a proportional font**: the pixel-x goal (§2.8) already handles it, since
  the existing vertical motion uses pixels, not columns (`view/editor.go:82`).
- **Linewise operators on table rows** act on the source line. `dd` in a table removes a row,
  which is what the user sees. The separator row is the edge case for note 07.
- **`item == prose`** lets a preset bind cmd-b to bold in prose and to go-to-declaration in code.

### 6.5 Composite documents

- A motion sees one item's text. A vertical motion that returns `ok == false` at an item's edge
  is the view's signal to move to the neighbouring item.
- **Operators never cross items.** `dG` stops at the end of the item. A delete spanning two
  files in one keystroke is not something to do implicitly.
- Marks carry their document. Zed keeps marks per multibuffer and per buffer
  (`ZED/crates/vim/src/state.rs:291`), which is the same split.

---

## 7. Testing

### 7.1 Differential testing against headless Neovim: assessment

**How it would work**

- A generator produces short key sequences (up to about 12 keys) from a weighted grammar of the
  keys we support, over small buffers taken from real files.
- Each case runs in `nvim --clean --headless` with pinned options and a pinned version, and in
  our layer. Compare text, cursor, mode and the unnamed register.
- Cheapest harness: write cases to a file, run one Lua script inside Neovim that feeds each
  case and prints JSON. No msgpack dependency in Go. About 500 lines in total.
- Failures are shrunk by deleting keys until the mismatch disappears.
- Failing cases and a fixed corpus are saved as recordings and replayed in CI **without**
  Neovim installed. This is Zed's mechanism (§1.3).

**Verdict: do it. It is the best value test in this note.** Limits to keep in view:

- It shows agreement on the grammar's subset, nothing more. Keys outside the grammar are untested.
- Intended differences need an exemption list with a reason each: cursor after undo, regex
  dialect, clipboard, indentation settings. IdeaVim keeps such a list as an annotation with
  reason codes **(unverified source)**. If the list grows past a page, the layer is drifting.
- Neovim blocks on incomplete commands. Every generated sequence must end complete, or end
  with escape.
- It cannot test what Neovim does not have: several cursors, agent edits, composite documents.

**What covers the rest**

- Property tests on the layer alone, with random strokes interleaved with random agent edits:
  no panic; selections valid; escape twice always reaches normal mode with nothing pending;
  the layer holds no offsets (checked by construction: the state struct has no integer positions).
- Undo tests: after any sequence, pressing `u` until empty restores the human's text exactly.
- `vimtutor` as an acceptance script: its lessons complete without surprise.

### 7.2 Tests for every keymap

- Every preset loads with zero unknown commands (the loader already fails on these,
  `view/input.go:157-159`), zero ambiguous, zero shadowed, zero prefix conflicts.
- A golden table per preset and platform: stroke → command, in each context.
- **Layout fixtures**: recorded `(Code, Key, Text)` triples for US, German, French AZERTY,
  Russian, and Japanese IME on. The golden table is checked under each.
- An input-method test that fails if any layer method is called while marked text exists.

### 7.3 Conformance lists

| Keymap | Bar |
|---|---|
| Vim slice 1 | `vimtutor` lessons 1 to 6; every key in §3.4 slice 1 under the oracle with at most 10 exemptions |
| Vim slice 2 | lesson 7; macros and block mode under the oracle; `:s` and `:g` table tests |
| Emacs | every command the built-in tutorial teaches, up to but excluding windows and frames; kill, yank, yank-pop; mark; `ctrl-x` file commands; `ctrl-u` |
| VS Code | the "basic editing", "multi-cursor and selection" and "navigation" sections of the official macOS shortcut sheet |
| JetBrains | the "editing" and "navigation" sections of the macOS keymap reference card |

---

## 8. Recommendation

### 8.1 Order and size

Sizes are Go lines without tests; tests are roughly the same again. They are estimates from
the reference sizes in §1 and should be read as plus or minus 40%.

| # | What | Lines | Why here |
|---|---|---|---|
| 0 | Core changes of §2.1, the interface of §2.7, the services of §2.8, loader with conflict check | 1,300 to 1,800 | `view/` is days old; this is the cheapest moment |
| 0b | Keyboard spike: physical key, pre-IME hook (experiment 1) | spike: 200 | Decides Gio patch versus own Cocoa layer |
| 1 | Line and multi-cursor commands of §5.1; mac base cleaned up; VS Code preset | 1,200 to 1,500 | Largest audience; commands are needed by everyone |
| 2 | Vim slice 1 plus oracle harness | 4,000 to 5,000 + 500 | Vim users cannot use the editor at all without it |
| 3 | JetBrains preset; column mode; expand-selection fallback | 500 to 700 | A table once step 1 exists |
| 4 | Emacs preset and layer state; kill ring; transpose, case, zap | 900 to 1,200 | macOS control keys already cover the basics |
| 5 | Vim slice 2 | 3,000 to 4,000 | Driven by what slice 1 users ask for |

- Zed's vim crate is about 49,000 lines including a Helix mode and tests (§1.3). Our 8 to 10
  thousand for both slices assumes we refuse what §3.5 lists. If that list erodes, so does the
  estimate.
- JetBrains and emacs users can work on the mac base map from step 1. Vim users cannot. That
  is why vim comes before two much cheaper presets.

### 8.2 Explicitly refused

- Embedding Neovim as the engine (§3.3).
- Vimscript, `init.lua`, `.vimrc` sourcing, vim plugins; elisp.
- Vim's regex dialect and undo tree.
- The user's `DefaultKeyBinding.dict`.
- A plugin API for third-party input layers. The interface is internal and may change.
- A Helix or Kakoune layer. The design allows one; Zed spent about 5,000 lines on theirs.
- JetBrains mouse shortcuts and abbreviations; "complete current statement".
- Modifier-only bindings (double shift) until the port reports modifier taps.
- Importing VS Code extensions' keybindings. Importing a user's own `keybindings.json` through
  the alias table is a possible later nicety, not a promise.

### 8.3 The three riskiest unknowns

1. **Can the backend give us keys the way §2.5 needs?**
   Unknown: whether Gio can be patched to pass the key code and call a filter before
   `interpretKeyEvents`, and what breaks when it does.
   Experiment (half a day): patch a vendored copy at `GIO/os_macos.m:138` and
   `GIO/os_macos.go:592`. Print `(Code, Key, Text)` for a fixed script of presses under US,
   German, Russian and Japanese input. Check: `j` in raw mode starts no composition; option-f
   bound versus unbound; `^` on German; held `j` repeats; cmd-c on Russian.
   Outcome decides between a small Gio fork and bringing forward our own Cocoa layer, which
   ARCHITECTURE.md already lists as "later, if forced".

2. **Does "commands run on the painted revision" feel right?**
   Unknown: how often the conflict rule refuses an edit when an agent is streaming nearby, and
   whether rebase cost shows up under the keys. The second buffer review found a 629 ms
   keystroke stall in a rebase path.
   Experiment (half a day): in the existing harness, an agent actor edits every 5 ms within 20
   lines of the cursor while a recorded key script replays. Count refusals and measure latency,
   with head-based and painted-based commands. Then type against it by hand for five minutes.

3. **Is slice 1 the right slice?**
   Unknown: whether 4 to 5 thousand lines keep a vim user past the first ten minutes.
   Experiment (one day of passive logging): two vim users log their normal-mode keys
   in Neovim for a working day (`vim.on_key`). Histogram the commands. Slice 1 is whatever
   covers 99% of the mass; the histogram also becomes the weights for the oracle's generator.
   This tests the list in §3.4, which today is my guess.

---

## 9. Questions only the owner can answer

1. Which of the four do the first five users actually use, and how many are vim users?
   The order in §8.1 assumes at least one vim user among them.
2. Is a patched or forked Gio acceptable for the keyboard path, or does this bring the Cocoa
   backend forward?
3. Is "no `.vimrc`, no plugins, no Neovim inside" acceptable to say to vim users?
4. Which chord do comment-on-selection and send-batch get in the non-vim presets? It must be
   free in both VS Code's and JetBrains' maps.
5. Should `u` or cmd-z ever offer to undo the agent's last turn when the human has nothing to
   undo (ARCHITECTURE.md question 7)?
6. Should refused human edits (the painted-revision rule) be on by default, or only for
   deletes above a size?
7. Linux and Windows presets: now, or when there is a backend for them?
