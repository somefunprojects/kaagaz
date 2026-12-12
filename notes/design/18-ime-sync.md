# 18. Input-method sync (h7)

**TL;DR.** Gio hears the editor only at a submitted frame, so stop converting the platform's offsets. Keep its exact picture, one per surface, and reach the editor only by identity: its selection, composing range, or last insertion. A change a composition cannot survive ends it; whatever is sent for it afterwards lands nowhere.

## (a) The rule

> The editor tells the platform the truth at the end of every frame with no composition open in it, and at no other time. While one is open it repeats the platform's own picture. Any change the composition cannot survive ends it in the editor when it happens.

"Before the next input event" cannot happen mid-frame in Gio, so the "or else" branch, narrowed (b), is the rule.

**Single point:** a gate, `view/imegate.go`, one per surface. It is the client the backend holds; routers become resolvers. Every `port.TextInputClient` call enters `gate.enter`, which compares **(target editor, its revision)** with the picture's **(target, rev)**:

- Equal: offsets are used as given.
- Otherwise identity only:
  - the platform's selection means plain typing at the editor's selection;
  - its composing range, or runes inside it, means the marked range;
  - a mark of its last insertion marks what that typed at the main cursor;
  - the exact last keystroke means press-and-hold at every cursor;
  - anything else is refused with one line.
- A call that names a composing range the target has no marked range for is dropped.

`gate.report` (`Selection()`): with no marked range in the target, the picture's text, selection, target and rev become the truth, but its composing range stays until the platform clears it (Gio's `updateState`). That catches the fourth case: a commit sent during Gio's discard, naming the box's range after the code was reported. While composing, nothing changes, so Gio never discards because of us.

## (b) Changes under a composition

Agreed for changes from elsewhere (cancel, nothing lands, one line); not for the person's own moves (2).

| cause | ending |
|---|---|
| agent edit touching the marked text; reload | cancel (R7: originals back at every cursor), line |
| window stops showing it | cancel (as `dropHiddenComposition` does) |
| refused update or commit | cancel if edits are allowed, else as typed; refusal's line |
| agent edit elsewhere | none |
| the person's press (either button; the menu takes the primary path), command (undo/redo), Escape | as typed (`endComposition`) |
| keys move: file, other side or tab, comment box, find/quick-open/go-to slot, review-pane excerpt | as typed in the editor losing them; nothing reaches the one gaining them |

No path needs its own exception, so `HandOver` and the menu's let-through go. The box class opened with 9491d42f (non-modal box).

**Against cancelling everywhere:**

1. Agents stream edits, so cancelling on every edit means a composition never finishes (R84 rejected the same rule). With one cursor, Gio already discards here today.
2. When the person leaves, macOS keeps the marked text, as `endComposition` does; cancelling deletes visible typing beyond undo. One ending is taste.

**Open doubt (hand check):** an input method that commits *after* Gio's discard clears the range types at the new caret, like a key. If seen, add one field: drop the first insertion equal to the ended composition's text, until the next report.

**Needs a ruling:** h5's rv2 suite expects a composition to survive a refusal; here a refused first key or commit lands nothing.

**nav-ime cd14a87c** has the right shape: one picture, an owner, a drop. But it is ui-only, keeps per-editor `plat` and `HandOver`, and commits in place after a same-file click. The gate subsumes it; its tests carry over.

## (c) State

**Before**, per Editor, 7 pieces: `imeSnap`, `plat.sel`, `plat.main*`, `plat.diff`, `plat.lost*`, `markS/E`, `susp`+`suspMain`; plus `HandOver`.

**After**, 3 pieces:

| piece | owner | lifetime |
|---|---|---|
| picture: text rope, sel, compose, last insertion, target, rev (Gio's `editorState` replayed) | gate, per surface | the surface; truth at each report |
| `markS/E` | Editor positions | the composition |
| slots: what the last plain key typed and replaced at each cursor; while composing, the suspended ranges | Editor positions | keystroke to next own action |

## (d) Tests

Skipped; `h7Gio` makes Gio's calls and discards at a frame when contradicted. Today:

- view `TestH7…`, failing: AgentEditThenUpdate, WindowMovedBeforeFirstKey ×2, AgentEditUnderComposition, AgentEditElsewhereKeepsComposition, UndoThenLateCommit, ReloadThenLateCommit (**new BIG**: deletes "CC\n") and FocusMovedThenLateCommit (**new BIG**: lands in another file). RefusedKeysThenComposition and WindowDropsCompositionThenLateCommit pass (guards).
- ui `TestH7…`: BoxCommitAfterPressAndFrame and BoxCommitAfterPressSameDrain fail ("にckage"). FindSlotCommitAfterPress passes (guard).

The builder adds a property test against giosurface's copy of Gio's `editorState`, rv2 per the ruling, and nav-ime's tests.

**By hand, macOS:**

1. An input method answering Gio's discard by committing after Gio cleared the range (the open doubt): compose in the comment box, click into code, watch for the kana arriving as typing. Not promised (front).
- Kotoeri: convert, commit, candidates at the caret, Escape.
- Kotoeri in the comment box, then click and right-click into code: nothing lands, and the kana does not come back as typing.
- Kotoeri while an agent streams edits.
- Dead keys (⌥E, ⌥U at three cursors) and press-and-hold.
- Pinyin (numbers, Shift); emoji picker.

## Size and risk

About 300 lines new and 450 deleted (`ime.go`, `state.go`), plus 150 changed in the routers. One builder, two review rounds.

**Riskiest:** answering from the picture during a composition: drift from Gio (an upgrade, ibus) is invisible to editor tests; the property test guards. Next, the open doubt. Wayland is out of scope.

**Built (h7, 2026-11-24).** A cancel takes back only what is left of the composition's own text, so an agent's text inside it stays. Fix round 1 (manager's ruling): an agent edit touching any composing cursor's range, suspended ones included, cancels, as the table first said; a composition is known by its name, not its offsets; a rebuilt editor takes the composition or cancels it. See view/DECISIONS.md. Final round: the gate reaches an editor only by identity, never by the platform's offsets (one rule, `classify`); the nudge is gone.
