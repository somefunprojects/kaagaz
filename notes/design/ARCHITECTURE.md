# Architecture

Written 2026-11-18 by Claude. This is the short map; the numbered notes beside it hold the
reasoning and the reference reading. Where this file and a numbered note disagree, this file wins.

## What we are building

A native code editor for people who work with coding agents all day, in Go, no HTML or JS.
Three things it must do better than anything else:

1. Edit code alongside agents: both write the same buffers, nothing merges silently.
2. Comment on a range and send the batch to the active agent session with one click.
3. Review changes in a view that shows every change in full, important parts first, and says so in one line when its check finds a change missing or shown twice.

One structure, the composite document, carries reviews, tours, agent references and (later)
block documents. The quality bar is "an experienced developer is surprised this exists".

## Layers

```
 harness (separate app: owns agent sessions)               language servers (opt-in)
        │ agentport (ACP v1/v2 adapters or harness IPC)             │ lsp (click to enable)
        ▼                                                           ▼
 ┌───────────────────────────── editor core (no toolkit imports) ─────────────────────────┐
 │ review/     ledger of changes, verifiers, lanes, ranking, tours        (note 02)        │
 │ composite/  ordered items: owned blocks | live excerpts                (note 06)        │
 │ comments/   anchors, batches, outcomes, sidecar store                  (note 03)        │
 │ text/       buffer: revision log, rebase, per-actor undo, markers      (note 01)        │
 │ text/rope, text/change, sumtree                                        (note 01)        │
 ├─────────────────────────────────────────────────────────────────────────────────────────┤
 │ view/       DisplaySource → row tree → layout → paint lists; input     (note 05)        │
 │ ui/         panes, tabs, tree, palette: written only as the editor needs them            │
 ├──────────────────────────── surface port (Go interfaces) ───────────────────────────────┤
 │ backend/giosurface   Gio low layers only: window, draw ops, shaper, IME                  │
 │ (later, if forced)   own platform layer: Cocoa + Metal                                   │
 └─────────────────────────────────────────────────────────────────────────────────────────┘
```

Rule: nothing above the surface port imports a UI toolkit. The prototype in `proto/textview`
(since tag-archived at `archive/proto-textview-2026-11-27` and removed) already held to this;
in product code, Gio appears only under `backend/giosurface`.

**The diagram is the design. Checked against the code on 2026-11-26, it differs in these places:**

- `agentport` has one ACP adapter, for version 1 (`agentport/acp`). Version 2 and a harness IPC
  client are not built; the other ports are `agentport/fake` and `agentport/textsink`.
- There is no tour code in `review/`. Tours are not built; the only tour file is the design mock
  `proto/design/screen_tour.go`.
- There is no top-level `composite/`. The package is `view/composite`, in the view layer, and holds
  excerpts and stable ids only. The ordered items of a multibuffer and of the review live in
  `ui/mbuf` and `ui/reviewcomp`. There is no `composite.Document` type.
- The toolkit rule holds for the editor core, `view` and `ui`, and
  `backend/giosurface/imports_test.go` enforces it for Gio. `embed/fyne` and `cmd/miniharness`
  import Fyne by design: they are the host side.

## Decisions that shape everything

| Area | Decision | Note |
|---|---|---|
| Toolkit | Gio's low layers behind our own port; our own UI layer grows out of the editor | 00, 05 |
| Text storage | One persistent B+tree sum-tree; the rope, markers and row tree are built on it | 01 |
| Positions | UTF-8 byte offsets stored; line, UTF-16 and rune positions derived | 01 |
| Human + agent edits | Linear revision log per buffer; stale agent patches are rebased; overlap is a conflict, never a silent merge; no CRDT | 01 |
| Undo | Per actor and selective; an agent turn is one undo step | 01 |
| Diff truth | Being moved to git-first (`review/gitlist` for file list, stats, renames; our `diffcore` for raw-byte diffs per shown file, R103/R104). "Proved complete / hostile-proof" wording is withdrawn (R25, R104); coverage claim is "as git reports it" | 02, R103 |
| Ranking | Fixed lanes with plain-word reasons; demotion proofs were deleted on `editor` (R81) | 02, R81 |
| Comments | Owned by the editor in a sidecar log; anchored by live markers plus quote and file hash; orphaned visibly, never guessed | 03 |
| Sending | Queue, never interrupt; if the agent cannot queue, the editor holds the batch | 03 |
| Composite document | Ordered tree of items; a position is (item, byte offset in the real buffer); never flattened into one text | 06 |
| Tours | Deterministic skeleton from the ledger; the model adds short bounded notes; one key hides prose | 06 |
| Scrolling | Position is (item, marker, row, dy), not pixels, so edits above never move the view | 05 |
| Language servers | Off by default, per language per workspace, with visible cost and a kill switch | 04 |

## Where the notes disagreed, and the ruling

- **Single file view.** Note 06 says a file tab is not a composite; note 05 says everything
  renders through one `DisplaySource`. Both hold: a file tab is a one-item `DisplaySource`
  (a plain text window), not a `composite.Document`. One render path, no composite overhead.
  Gate: the one-item path costs at most 3% more than a direct view in benchmarks.
- **Tall items.** Note 05 asks to drop note 06's "compressed scroll box" for tall items.
  Ruling: dropped. Tall items scroll at natural height.
- **Old rope.** The review of an earlier prototype suggested reusing its rope; note 01 says write a
  new one on the sum-tree. Ruling: new one; port the old tests.
- **Toolkit wording.** Notes 01 and 06 mention Fyne in places. Read those as "the backend".

## Gates (when Piyush judges, and what stops the project)

1. **Feel gate.** Typing, selecting and scrolling in the real text view feel as good as a
   native text field. First artefact: `proto/textview` (archived at `archive/proto-textview-2026-11-27`). Fail = stop or change backend.
2. **Loop gate.** One real task on this repo: edit, comment, send to a real agent, review
   its change in the ledger view. Fail = the interaction design is wrong, engine survives.
3. **Wow gate.** An experienced developer is shown a review of a large agent change with lanes, proofs and
   a tour, and reacts the way Piyush wants.

## Build order

| Milestone | Contents | Proves |
|---|---|---|
| M0 (in progress) | `sumtree`, `text/rope`, `text/change`; `review/diffcore` + `dtdiff` (archived); `proto/textview` (archived) | Foundations are correct by test; first feel check |
| M1 | `text/buffer` (log, rebase, history, markers); view on the real rope; selection, clipboard, undo, save | Feel gate |
| M2 | Changeset from git; ledger; unified review list with coverage; comments and batch send through `agentport` | Loop gate |
| M3 | Go symbol units, verifiers, lanes, repetition detection | "Important first" |
| M4 | Composite document, tours, agent references, saved `.tour.md` | Wow gate |
| M5 | Language servers (opt-in), gopls worktree work, syntax for other languages | Daily-driver depth |
