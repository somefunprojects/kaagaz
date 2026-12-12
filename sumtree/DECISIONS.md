# sumtree: decisions

Where this package departs from, or fills a gap in, `notes/design/01-buffer-and-anchors.md` §4.3.

1. **No `Bias` argument to `Seek`/`Split`.** With a monotone predicate over inclusive prefixes the
   bias is already in the predicate: `s.Bytes >= off` lands on the item ending at `off`,
   `s.Bytes > off` on the item starting there. `Bias` lives in `text/rope`.

2. **`Split` and `Splice` take item indexes, not cursors.** A cursor belongs to one tree and would
   need checking against it; an index is what `Cursor.Index` gives anyway.

3. **`Cursor.SeekForward(pred)` searches forward from the cursor, with `pred` applied to the summary
   of the items from the cursor's position on**, not to the whole prefix. A prefix predicate cannot
   express "the next item after this one whose end reaches p" once an earlier item already reaches p;
   a run predicate can. It climbs from the leaf until a sibling's run satisfies `pred`, then
   descends, so each search is O(log n) with no allocation. Added in step 5 for the marker tree, whose
   first version found such items by removing and reinserting them (or by scanning a scratch copy);
   `TestSeekForward` checks it against a linear scan, including the prefix it leaves.

4. **Layout: leaves and branches differ, and branches keep their children's totals.** A leaf is
   items only. A branch holds each child's summary, item count and pointer in parallel arrays, so a
   seek scans one contiguous array per level instead of dereferencing every child, and leaves carry
   no per-child pointer. The root's totals sit behind the `Tree`'s single pointer, which keeps a
   snapshot one word. (The first version used one node type with `{item, child}` entries and each
   node's own summary; a profile of `LineStart` put about 72% of its time in folding full summaries
   with a cache miss per child.)

5. **`SeekBy` with a `Measure`.** Besides `Seek(pred func(S) bool)`, a seek can fold a smaller
   monoid D projected from summaries and items, so that it adds a couple of integers per entry
   instead of whole summaries. The design's closure-over-S API stays for general use. `Source` lets
   one function seek a `Tree` or a `*Mutable` without allocating.

6. **`Mutable`: tokens are frozen, and copies are reported.** Review found that copying a Mutable
   by value, then freezing the original, let the copy edit the frozen tree's nodes in place (the copy
   kept the owner token). Now `Freeze` marks the token frozen inside the shared token object, and an
   edit under a frozen token takes a fresh one, so no copy can edit a frozen tree. A `noCopy` field
   makes `go vet` report copies (`testdata/vetcopy`). An intermediate fix that pointed the token at
   its Mutable leaked memory: surviving nodes kept their token alive, the token its Mutable, and the
   Mutable a whole old tree, once per edit. The token must not point back. `Freeze` leaves the
   Mutable usable; the zero Mutable is an empty tree.

7. **Persistent and transient edits share one code path.** Every edit function takes the owner token;
   persistent operations pass `nil`, which owns nothing, so they copy every node they touch.

8. **`Splice` has a fast path.** An edit inside one leaf with at most 16 new items path-copies (or
   edits in place) root to leaf and rebalances on the way up. Anything else is split, split, build,
   concat, concat: O(log n + k). Split is split-by-join, whose cost telescopes to O(height).

9. **Cursors record at most 12 branch levels** in a fixed array, which keeps them off the heap; 12
   levels at minimum fan-out 8 need over 10^11 items. **`Prev` recomputes the prefix lazily**, since
   summaries have no inverse.

10. **Generic vs specialised (§4.3 gate): stay generic.** Measured on the rope, see
    `text/rope/DECISIONS.md`.

## Provenance

The B+tree with cached monoid summaries and seek-by-dimension is described in the design doc after
Zed's `sum_tree` (GPL-3.0) and xi-editor's rope tree (Apache-2.0). No Zed code was read for or copied
into this package. The algorithms here are textbook: B+tree insertion with split and merge, bulk
loading by even distribution, split by join (as for any balanced search tree), and path copying
with owner tokens for transients (the Clojure / im-rs technique, here implemented from its
description). Names, layout and code are this package's own.
