# change: decisions

Where this package departs from, or fills a gap in, `notes/design/01-buffer-and-anchors.md` §4.6, §4.9
and §5.

1. **Fields are unexported.** The design's `Set{LenBefore, Edits}` would let any caller build a
   non-canonical set. `New` is the only constructor; `Edits()` returns a copy.

2. **One semantics for positions: a replacement is a closed region.** A position anywhere in
   `[Start, End]` (either end included) collapses to the insertion point and goes before the
   inserted text with `Left` bias, after it with `Right`. Replacements that touch are one region, so
   `New` merges them. This makes the canonical form unique (C4) in the strong sense: two sets with
   the same effect on every text and the same `MapPos` for every position, bias and mode are equal.
   `TestCanonicalExhaustive` checks that over every set of up to three replacements on a 3-byte text.

3. **C3 as written cannot hold; a weaker law is tested.** No list of replacements can make
   `MapPos(a∘b) == MapPos_b ∘ MapPos_a` for every position and bias. Counterexample, text
   `0123456789`: `a` replaces `[5,9)` with `"PQ"`, `b` (on a's result) replaces `[2,6)` with `"Z"`,
   i.e. it deletes `2,3,4` and the `P`. Step by step, with `Right` bias, position 3 ends up after `Z`
   (offset 3), but position 7 ends up after `ZQ` (offset 4); with `Left` both end up before `Z`. The
   composition is one replacement, `[2,9)` → `"ZQ"`, and a single replacement can only send its
   interior to its two ends. CodeMirror's sections have the same limit (it states no such law).
   Tested instead, exactly: outside the replacements of `a∘b`, mapping through `a∘b` equals mapping
   through `a` then `b`; inside one, the step-by-step result lies within that replacement's inserted
   text. `MapPos` is monotone, and `Left <= Right`.
   An independent review reached the same ruling. **Consequence for step 5:** M1 ("marker position equals the creation stamp mapped through the log")
   cannot use one composed `ChangesSince` set; stamps must be mapped entry by entry (O(E)), or markers
   must accept the weaker law at positions inside rewritten text.

4. **Tracking modes are about the original bytes next to the position.** `TrackBefore`: the byte before
   was deleted; `TrackAfter`: the byte after; `TrackDel`: both. They are checked against exactly that
   definition. Like Simple mode they do not compose step by step (after a deletion a position's
   neighbours are different bytes). When `ok` is false `MapPos` still returns the Simple position.

5. **Text-based canonicalisation is `Trim(doc)`, not part of `New`.** Trimming the common prefix and
   suffix of deleted and inserted text needs the document, which `New`, `Compose` and `Map` do not
   have. `Trim` cuts on rune boundaries. It changes `MapPos` (positions inside the trimmed text no
   longer collapse), which is the point: an agent's whole-file rewrite should not swallow the human's
   caret.

6. **`Apply` returns the inverse as a plain `Set`.** There is no separate `Inverse` type: the inverse
   is a change set like any other, with the deleted text as its insertions, in post-change
   coordinates.

7. **`Map` orders meeting texts by the ranges they replace: start, then end, then `before`.**
   This is CodeMirror's order (start, then length, then side). The first version ordered by start
   and then `before`, arguing that length had no meaning for rebase; an independent review showed it
   does. With text `f(a)`, a human replacing `a` with `b` and a stale agent inserting `x, ` before
   `a` merged into `f(bx, )` with no conflict. The agent's insertion sits at the *start* of the
   range the human replaced, so it belongs before the human's text. Truth table for two changes
   `s` and `o` to one text that touch but do not conflict (`before = false`, as rebase uses it:
   `o` is what happened since, `s` is the stale change):

   | `s` | `o` | where they meet | result |
   |---|---|---|---|
   | insert at p | insert at p | same point | `o`'s text, then `s`'s (`before` decides) |
   | insert at p | replace [p, q), q > p | `s` at the start of `o`'s range | `s`'s text, then `o`'s |
   | insert at q | replace [p, q), q > p | `s` at the end of `o`'s range | `o`'s text, then `s`'s |
   | replace [p, q), q > p | insert at p | `o` at the start of `s`'s range | `o`'s text, then `s`'s |
   | replace [p, q), q > p | insert at q | `o` at the end of `s`'s range | `s`'s text, then `o`'s |
   | replace [p, q) | replace [q, r) | ranges touch | position order: [p, q)'s text first |
   | delete [p, q) | insert at p or q | deletion next to insertion | the insertion survives where it was |
   | identical ranges, both non-empty | | they share bytes | a conflict for `Overlaps`; `Map` orders by `before` |
   | insert strictly inside the other's range | | | a conflict for `Overlaps`; `Map` keeps both texts |

   | a newer edit within (or touching) a stale replacement's *stated* range, in one word with its trimmed change | | | a conflict, decided by the buffer, which knows the stated range (`text/buffer` DECISIONS 9b) |

   Only the first row is a guess (two insertions at one point say nothing about each other); every
   other row follows from where the texts sit in the original. `TestMapOrdersInsertions` pins the
   rows; the dense model (`modelMerge`) sorts by the same key; the buffer tests the table
   exhaustively on small texts against an identity oracle (`text/buffer/touch_test.go`).

8. **`Overlaps` returns index pairs** (`Overlap{Edit, Other}`) in order, by the conflict rule of §4.9:
   a shared deleted byte, or an insertion strictly inside the other side's deleted range. Two sides
   making the identical change are reported as overlapping (for deletions) or not at all (identical
   insertions at one offset, which `Map` would then insert twice). Whether identical changes coalesce,
   as `golang.org/x/tools/internal/diff/merge.go` does, is a rebase policy for step 7.

9. **`MapPos` is O(len(s)).** Single positions scan; batches use `MapSorted`, one sweep.

10. **Untrusted input is rejectable without a panic.** `New` rejects inserted text that is not valid
    UTF-8 (`ErrInvalidText`). Whether offsets fall on rune boundaries depends on the document, so
    `Check(doc)` reports a set that does not fit (`ErrMismatch`: wrong length, or an offset inside a
    UTF-8 sequence). `Apply` still panics on a set that fails `Check`; sets made by `Compose`, `Map`
    and `Apply`'s inverse from checked sets fit by construction. `FuzzUntrusted` drives arbitrary
    bytes through `New`, `Check` and `Apply`.

11. **`MapRange` defines what happens when a range's ends cross.** Mapping both ends of a range with
    the non-growing biases (start `Right`, end `Left`) inverts a range that exactly covers replaced
    text. `MapRange` returns the empty range at the earlier end (before the inserted text) and
    `collapsed = true`; the marker layer decides whether to keep it (comments) or drop it (search
    hits; CodeMirror's range sets always drop).

12. **`TrimWith(inv)`** is `Trim` with the deleted text taken from the inverse instead of the
    document, for callers that hold a log (inverses) but not old texts (`buffer.Snapshot.Net`).
    Replacements of a set and of its inverse correspond one to one; `TrimWith` checks that and
    panics otherwise, since a mismatch means the caller passed something that is not an inverse.

13. **Compose and Map fast paths** (from the buffer review). Both preallocate their output and
    return early when either side is empty, and Compose copies a group made of one replacement
    without assembling its text. Most of the `ChangesSince` speed-up is the buffer's cache of composed
    log blocks (`text/buffer/DECISIONS.md`), which these make cheaper to fill.

## Provenance

The change-set model and its laws (compose, invert, map with a `before` flag, map modes) follow
CodeMirror's `@codemirror/state` `ChangeSet` (MIT), whose `change.ts` was read. No code was ported:
CodeMirror works on interleaved sections, this package on sorted replacement lists with
closed-region semantics, and `Compose`, `Map`, `MapPos` and `Overlaps` are sweeps written here for
that representation. The conflict rule is the design doc's (§4.9). Helix's transaction code
(MPL-2.0) and Zed (GPL-3.0) were not consulted.

- **Apply in one pass for many edits** (keys-replace, 2026-11-24): from 4096 edits `Apply` copies
  the text once and builds a new rope (`applyWhole`) instead of splicing each edit: a replace all
  of 218k matches in 10 MB went from ~400 ms to ~10 ms here. Same result and inverse.
  Fix round: the inverse copies only the deleted bytes (it pinned the whole old text per undo
  step), and `Check` checks 4096+ offsets in one pass.
  Round 2: `Trim` reads the text once for 4096+ edits (compared only, never kept).
