# history: decisions

Where this package departs from, or fills a gap in, `notes/design/01-buffer-and-anchors.md` §4.8,
§4.12 and §5 (H1-H4). Build step 6. Revised after an independent review (items marked *review*).

1. **A subscriber, not part of the buffer.** `New(b)` subscribes to the log; `Undo`, `Redo`,
   `UndoGroup` and `UndoTurn` compute an inverse and submit it as an ordinary `buffer.Tx`, based on
   the revision it was computed at, so a concurrent edit is rebased like any stale transaction.
   *review:* the entry is marked with a `Note` of an unexported type, so only this history can mark
   an entry as its undo (the first version trusted caller-settable `Kind`/`Undoes` fields: any `Tx`
   could retire a group). Because the buffer may deliver an event after `Apply` returns, an undo
   waits until the history has recorded its own entry before returning; hence the history's methods
   must not be called from a buffer subscriber. *Second review:* doing so hung for good; now
   `Undo`, `Redo`, `UndoGroup` and `UndoTurn` return `ErrInSubscriber` (via `Buffer.Delivering`).
   Also *second review:* the note was readable from the log and could be replayed with another
   edit. A note is now live only from the moment the history submits it until it records the entry
   carrying it, and only for the group's actor; a replayed note is dead and its entry an ordinary
   edit (`TestUndoNoteReplay`).

2. **Conflicts are decided on net changes of runs.** The log after the group's first entry is split
   into the group's own entries and the *runs* of other entries between and after them. Own
   entries are composed into the inverse; each run is applied as one net change
   (`buffer.Snapshot.Net`), checked, and mapped over (`Map(run, false)`). Net runs mean an edit and
   its own undo cancel (type, backspace, Ctrl-Z, Ctrl-Z), and undo shares rebase's rule: text
   changed and changed back does not count.

3. **What conflicts with an undo** (`carry`):
   - a replacement identical to the run's that deletes text: already undone, dropped silently
     (identical pure insertions are not; a fuzzer found the human's restored line break
     swallowed by an agent's identical one);
   - an overlap by `change.Set.Overlaps` (the run touched the group's text, or deleted around where
     the group deleted text);
   - *review (adjacency):* foreign text **glued** to the group's at a word seam: inserted right next
     to text the undo removes, or at the point it restores text, with a letter, digit or `_` on both
     sides. An agent that renamed the human's `foo` to `fooBar` (trimmed to an insertion of `Bar`)
     used to let the human's undo leave `Bar` with no conflict; now it is reported. Text separated
     by a space, punctuation or a line break is independent and stays (`// ` prepended to a line, a
     new line added after the human's). This keeps "undo never surprises" without refusing every
     undo next to someone else's edit. *Second review:* a seam is also glued when it falls inside a
     grapheme cluster: an agent's combining accent on the human's `e` used to stay behind on the
     space when the human undid `e`. This applies the "do not break" rules of UAX #29 to the two
     runes at the seam (`text/internal/grapheme`). What stays heuristic: which characters count as word
     characters (letters, digits, `_`), and the cluster rules are approximated without the Unicode
     property tables (Extend is Mn, Me, ZWNJ, emoji modifiers, variation selectors and tags;
     SpacingMark is Mc; a ZWJ joins whatever follows; regional indicators pair without counting
     parity; Prepend is ignored). `TestUndoTouchTable` checks every single-replacement group
     against every single-replacement later edit on a text of unique runes, against the identity
     oracle and an independent statement of the glue rule.
   - Placement of what is left follows the corrected `change.Map` truth table (*review*: restoring
     `x, ` in front of a word someone replaced gave `f(bx, )`).

4. **Computed without the lock.** *review:* the inverse used to be computed under the history's
   lock, which every `Apply` needs to deliver its event: a keystroke stalled 16.5 ms while a preview
   walked 10k entries. Now the group's state is copied under the lock, the inverse is computed on a
   snapshot, and the cache is stored back if still current. Measured p99 81 µs. Since 2026-11-20
   `TestKeystrokeDuringPreview` proves it by construction instead of timing (no wall-clock
   assertions): `carryHook` runs at every step of the walk, which must find the lock free, and a
   keystroke typed there must commit and be recorded before the walk goes on. Lost: the lock-held
   copy of the group's entries (O(entries of the group), not of the log) is not measured.

5. **Caching.** The walk up to the group's last entry is cached in the group; the run after it is
   recomputed (caching across it would split it and bring back item 2's false conflicts).

5b. **A group whose undo changes nothing leaves the stack.** *Second review:* a turn that deleted
   text and wrote it back has an inverse that rewrites text with itself; undoing it applied
   nothing, left the group on the stack, and reported success forever, so older groups were
   unreachable. Now an undo with no conflicts retires the group whether or not it changed text, and
   `Undo`/`Redo` go on to the next group until one changes the text, reports conflicts, or the
   stack is empty (`ErrNothing`).

6. **An undo that conflicts does nothing and keeps the group.** *Dead-code pass, 2026-11-24:*
   undo used to take a conflict policy, and under `ApplyNonConflicting` it undid the parts that did
   not conflict, marked them done per hunk and sealed the group (fields `done`, `sealed`,
   `partOf`, `partHunks`, `partAt`). No production caller asked for that policy, so it went with
   its state. Now an undo with any conflict reports them and changes nothing; the group stays on
   its stack, `Undo` stops at it rather than skip it, and once the conflict goes away (say the
   human deletes what they typed inside the agent's text) the whole group undoes.

7. **Who an undo belongs to.** The undo entry's actor is the group's actor, whoever asked.
   Its redo goes on that actor's redo stack. A new edit by an actor clears that actor's redo stack.

8. **Bounded memory.** *review:* `groups` and `turns` grew forever. Groups now live only while on a
   stack; each actor's undo and redo stacks hold at most `Options.MaxGroups` (default 1000, the
   design's figure), the oldest falling off; retired and dropped groups leave both indexes.

9. **Invariants as tested.** H1, H3 as designed. H2 as the convergence law against the text before
   the group. H4 in its net form (a human undo deletes only bytes the group wrote), plus the
   reviewer's identity simulation (`identity_test.go`, adopted), which checks with unique runes that
   an undo removes only runes its actor wrote and restores only runes it deleted, and that no agent
   edit is merged silently or misplaced.

10. **Grouping rules** as before: a turn's entries form one group; otherwise an entry joins if it
    is within `GroupDelay`, of the same class and adjacent to the group's last entry; `GroupNew`,
    `GroupJoin` force either way; `GroupJoin` joins the same actor's group only.

10b. **`PreviewTop(actor, redo)`** (stream B, 2026-11-21, for the multibuffer's preview-first
    undo, note 06 §4): the group `Undo`/`Redo` would revert next and its `Preview`, for either
    stack. It walks the stack from the top with the same `inverse` and passes over groups whose
    revert changes nothing, as `top` does (5b), but retires none: it changes no state beyond
    `inverse`'s cache. From a buffer subscriber it returns `ErrInSubscriber`, as `Undo` does (*review*
    552dfdb). `UndoGroup` still refuses redo groups (`Preview(id)`, which did too, had no caller and was deleted on 2026-11-24); undo and redo are
    unchanged. `TestPreviewTopPredictsUndoRedo` checks on random two-actor sessions that the
    prediction (text, conflict, or `ErrNothing`) is what `Undo`/`Redo` then do.

11. **Not implemented:** restoring selections or marker ranges on undo; undoing an open turn while
    the agent keeps editing it (entries that arrive during the undo stay).

## Performance (Apple M4 Pro, Go 1.26.5)

| Benchmark | Before | After | §6 target |
|---|---|---|---|
| Selective undo (20-entry turn) after E = 1k human keystrokes | 0.53 ms | 0.17 ms | |
| same, E = 10k | 7.3 ms | 1.2 ms | ≤ 5 ms |
| Keystroke while another goroutine previews that undo, p99 | 16.5 ms stall | 81 µs | |

## Provenance

Mapping a history's events through other changes follows CodeMirror's `@codemirror/commands`
`history.ts` (`addMappingToBranch`, `mapEvent`; MIT), read from `refs/codemirror_commands`; no code
was ported. The 500 ms group delay is CodeMirror's `newGroupDelay`. The identity-oracle simulation
was written by the independent reviewer. Zed (GPL-3.0) and Helix (MPL-2.0) were not consulted.

## Sequence across histories (R52(1), 2026-11-21; added by the multibuffer builder while stream B is paused)

`GroupInfo.Seq`: one counter (`seqs`) shared by every History of the process, taken when a
group is made, when an entry joins it, and for the group an undo or redo makes; so of two
groups of any buffers the higher `Seq` was added to last. A view's undo across files orders by
it (`view.pickGroup`). Read only (Groups returns copies). Test: `TestSeqAcrossHistories`.

## Session: joins and redo follow the shared order (rev-undo, 2026-11-21)

A Session orders per-file groups; it never makes a group of several files (R60 N1: no group
spans files; the view's linked groups were deleted, view DECISIONS "Undo scoped by the view").
A `Session` (default: one per process; `Options.Session`, `SetSession` for tests run side by
side) keeps per actor the `Seq` it last took and the `Seq` of its newest edit group. (1) An
entry joins its open group by time and adjacency only if the actor took no newer `Seq` in the
session since (an explicit `GroupJoin` still joins): typing x in A, y in B, z next to x in A made
{x, z} newer than {y}, and the view undid x before y (`TestZZRevUndoCrossFileJoinOrder`).
(2) A new edit group drops the actor's redo groups with a lower `Seq` in every history of the
session, lazily, at the next look at that history's stacks (`stacksOf`): no lock is held across
histories. Why and the R51 reading: view DECISIONS "a new edit clears redo session-wide".
**Doubt:** agents' actors follow the same rule; an agent editing B drops its own redo in A.

## What an undo puts back (b-ghost, 2026-11-24)

An undo or redo tells the buffer which of its bytes are, verbatim, text the group's entries
deleted (`buffer.Tx.Restores`), so comments on that text come back (marker DECISIONS 7a).
`inverse` tracks it alongside the inverse it composes: for each own entry, the pieces of its
deleted bytes the inverse keeps (`deletedBy`: split where the composed inverse writes between
them), as positions in the text the inverse produces; carried over other writers' runs through
`run.Map(inv, true)`, the other side of `inv.Map(run, false)` (a span a run touches inside is
dropped). Text the group's own entries put back (their `Restores`: a moved line, an earlier
undo) and that the inverse takes out where it is and puts back elsewhere is claimed as the
inverse's own move (`copies`, Entry 0). A carry that refuses part of the inverse drops every claim; one that drops a part already undone
by another writer moves the claims past it (fix round 1). The positions hold only at the revision the
inverse was computed for: with claims, `revert` submits HeadOnly and recomputes when an edit
slipped in (three times, then without claims). The buffer checks every claim (bytes compared).
