# marker: decisions

Where this package departs from, or fills a gap in, `notes/design/01-buffer-and-anchors.md` §4.10
and §5 (M1, M2).

1. **`Stickiness` replaces two raw biases and the preset arrays.** The four VS Code presets are
   exactly the four combinations of start and end bias, so one enum names them all; `Biases()`
   gives the pair. `NeverGrows` is the zero value, the right default for comments.

2. **`OnDelete` is defined precisely.** "Its whole range is deleted" means: one replacement of the
   change deletes every byte of a non-empty marker, or the bytes on both sides of an empty one.
   Replacements of a canonical set are separated by unchanged bytes, so one replacement is the only
   way. `Mark.Map` is the definition (`cs.MapRange` plus that test); the model tests check it
   against an independent mapping. `Collapse` puts the marker before any inserted text and sets
   `Deleted`, which stays set; `Shrink` keeps whatever `MapRange` gives. *Dead-code pass,
   2026-11-24:* the third mode, `Remove` (drop the marker, meant for search hits), had no user and
   was deleted; `Map` no longer reports removal.

3. **Stamps only; no position trees (dead-code pass, 2026-11-24).** The first version kept one
   interval tree per layer, sorted by start and moved on every edit (`Apply`, O((k+1) log m)), so
   that a viewport could `Query` a range, plus the stamps of item 4 for finding a marker by ID.
   Nothing in production ever queried by position: comments, excerpt focus ranges and the scroll
   anchor all find their markers by ID. The trees, `Apply`, `Query` and `Lookup` were deleted
   (their history is in git before this date, with the benchmarks of the old table). A `Set` is now
   only the stamps, so an edit costs the markers nothing and a lookup is what it was.
   *Round 3, same day:* a position query did come back, for one caller: move line refuses to cut
   a comment's line (`view/linecmds.go` `commentIn`, ruling R90(4)). It is
   `buffer.Snapshot.QueryMarkers(layer, start, end)`, the old `Query`'s answers exactly (pinned
   against the trees' answers by `text/history` `TestZZDeadE3QueryMatchesOldTree`). *Round 4:*
   mapping every marker through every pending entry cost 47 ms a query (3 000 comments, 1 023
   entries behind; 379 ms for a move with 8 carets). Now the first query of a layer in a snapshot
   moves that layer's markers in one sorted sweep (`Set.Layer`, the re-stamp's `sweep`) and the
   snapshot keeps the sorted list, so the other carets of the same command only scan it: 0.8 ms
   for a move with one caret, 3.5 ms with eight. A per-frame position query over many markers
   (decorations, diagnostics in the viewport) would still want its own ordered structure.

4. **Get by ID: stamps live in the Set.** The design has the owner keep `id → Stamped`. Here the
   Set keeps, in a sumtree ordered by ID, each marker as it was added and the owner's revision then
   (`Stamp`), so a snapshot is self-contained and old snapshots answer too.
   `buffer.Snapshot.Marker` maps the stamp through the log entry by entry (`Mark.Map`, never a
   composition: see `text/change/DECISIONS.md` item 3). A lookup costs O(E) for E entries since
   the stamp.
   4b. *review:* `Restamp(rev, changeAt)` re-stamps every marker at `rev`, and `WithStamps` merges
   the result into a later set. The buffer runs this every 1024 entries off its write path, so a
   lookup walks at most about that many. *Dead-code pass, fix round (2026-11-24):* a review found
   two faults. (a) `WithStamps` used to install a re-stamp only if no marker had been added or
   removed since; a view re-adds its scroll anchor every few hundred edits, so slow re-stamps were
   thrown away and stamps fell behind the whole session (the old tree code lost the same race about
   half the time). Now it merges by ID: a marker takes the re-stamp's stamp if that one is newer,
   markers added since keep their own, removed ones stay removed. (b) Mapping each marker through
   every entry cost O(m·E). Now markers stamped at the same revision move together (`sweep`): their
   ends are kept sorted, a replacement shifts the ends after it lazily (a Fenwick tree of deltas),
   and only markers with an end inside a replacement go through `Mark.Map`. Per entry O(k log² m)
   plus the touched markers; `TestSweepEqualsMap` checks it against `Mark.Map`. Measured with an
   agent at 50 µs per edit, a scroll every 200 edits, every focus looked up each frame (old tree
   code at 6370abcc → now): 1 000 markers, worst frame 246 ms → 26 ms, lag 3 988 → 1 053 entries;
   3 000 markers, 523 ms → 61 ms, lag 4 015 → 1 017. The interval went from 4096 to 1024 because a
   re-stamp is now cheap; at 512 a writer committing back to back (about 1 µs per entry) outran a
   delayed background goroutine on a loaded machine (2 of 60 runs of the reviewer's test).

7. **Not implemented:** `Next(pos)` and the layer bitmask.

7a. **Ghosts: a comment comes back with its text** (b-ghost, 2026-11-24; replaces the known gap
   that was here). `Mark.Through(Step)` is `Map` plus one rule for `Collapse` markers (comments,
   drafts): an end whose byte an entry deletes keeps a *ghost* naming that byte (the entry's
   revision and the end's offset in the text before it; a start sits on the byte after it, an
   end on the byte before, an empty marker between two). An entry that carries a `Restore`
   ("my bytes [At, ...) are exactly bytes [From, To) that entry X deleted"; X = 0 is the entry
   itself, a moved line) brings back any ghost of X in range, at the same offset. Rules, each
   found by the model test (`text/history/zz_ghost_model_test.go`, unique runes as identity):
   - one entry restoring several, the oldest ghost wins (it is where the end first was);
   - a byte has several names: every time it comes back by a restore, the end keeps its names
     (`origin`), and a later deletion's ghost carries them, so the undo of an older entry (a move
     under a later cut, undone together) still knows it;
   - ends that would come back out of order (a line moved past the line one end is on) wait,
     *live*, on their byte, followed step by step; they take the end back when the order is right
     again (moved back), and become ghosts again if their byte is deleted;
   - a marker an undo brings an end back to is as it was just before the entry undone (shrunk or
     attached; `was`), all back when no ghost is left, and detached when the other end lost its
     byte in the same step, after the revived one (a newer ghost), or was not put back by an entry
     this step restores (`missed`);
   - an end that comes back with a piece the step moves itself (its own Restore) while the other
     end is not in that piece is not brought back: the comment stays detached (fix round 1);
   - an empty marker whose following byte a move or undo takes out (`Step.Moves`, or restores) and
     does not bring along is detached (an empty line's break given to another line);
   - an end keeps at most 1 024 ghosts (fix round 2; 8 before, which shrank a comment after an
     undo of 9 backspaces off its end): past that its oldest give way to one with no name, kept at
     the bottom, and any end that comes back while it is there leaves the marker detached (`lost`):
     never attached on less than it had. A push copies the stack (snapshots share it), so the bound
     also bounds that cost. Ghosts name log entries and live in the marker's stamps: no longer than
     the open file's log (closing the file drops both). Many Restores (an undo of a replace-all) are
     kept sorted by entry and From by the buffer and searched (`restoring`).
   - **Known limit:** a point marker (an empty comment that is not an empty line's, Line false)
     next to a moved line may drift on the undo of the move; the UI never makes one (cmd-K on an
     empty selection makes a line comment).
   Where nothing restores the byte the end stays where `Map` puts it: detached, never on other
   text. Ghosts are not saved; closing the file drops them (the comment stays detached, as before).
   `Map(cs)` is `Through` with no revision: no ghosts. `Restamp` keeps its signature;
   `RestampSteps` (the buffer's) carries ghosts; the sweep moves the marks a restore revives, and
   marks with live ghosts, one by one (Through) and rebuilds its order when they jump.
   **Doubt:** a comment whose text a group typed and then cut in one group comes back only partly
   (the typed part is not restored by the undo): detached, not partial.

7b. **Layer numbers.** *Third review:* packages picked layer numbers by hand. Layers 0-63 are now
   the engine's named layers (`LayerComment`, `LayerDiagnostic`, ...), 64-191 are handed out by
   `NewLayer(name)` (same name, same layer, per process), and 192-255 stay for a package that must
   fix its number at compile time (view's scroll anchor uses 200).

## Provenance

The stickiness vocabulary comes from VS Code's `model.ts` (MIT), as summarised in the design doc; no
code was ported. Collapsing a range whose ends cross follows CodeMirror's range sets (MIT), via
`change.MapRange`. Zed (GPL-3.0) and
Helix (MPL-2.0) were not consulted.
