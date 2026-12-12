# buffer: decisions

Where this package departs from, or fills a gap in, `notes/design/01-buffer-and-anchors.md` §4.7-4.9,
§4.15, §4.17, §5 (B1-B4, E1) and §6. Build step 4 and the rebase half of 7. Revised after an
independent review (items marked *review*).

## Shape

1. **Packages.** `buffer` is the authority: log, transactions, rebase, snapshots, markers, file
   format. Undo lives in `text/history`, which subscribes to the log and submits inverses as
   ordinary transactions. Selections are `text/selection`.

2. **Snapshots are opaque.** Fields are unexported with accessors, so immutability is guaranteed
   rather than a convention. A snapshot also holds its log (a view of the entries up to its
   revision), so readers answer history questions without the lock: `Entry`, `Entries`, `At`,
   `ChangesSince`, `Net`, `Resolve` (stamped positions) and `Marker` (markers by ID).

3. **The log is a chunked, append-only array** (`log.go`): blocks of 256 entries shared by all
   snapshots, so appending never copies old entries (a single slice copied ~140 MB at a million
   entries). Only the head's view is appended to, at its own length, which no other view reads.

4. **`Tx` differs from the design.**
   - No `Expect`, `SelAfter` or `ForceMerge` (no user yet; see the first version of this file).
   - No actor registry and no conflict policy: a transaction with a conflict applies nothing.
     *Dead-code pass, 2026-11-24:* `ConflictPolicy` had a second value, `ApplyNonConflicting`
     (apply the parts that do not conflict), that no production caller used; it, `Tx.Policy` and
     the partial-apply path were deleted.
   - *review:* no `Kind`/`Undoes`. They let any caller pass an edit off as an undo and retire a
     group. A `Tx` now carries an opaque `Note`, copied to its entry; the history marks its entries
     with a value of an unexported type, which no other package can forge.

5. **Every transaction is refined against its base before anything else** (`refine.go`).
   *review:* the first version only trimmed (`change.Set.Trim`), so an agent's whole-file write that
   changed lines 1 and 4 was one replacement spanning line 3 and conflicted with the human's edit
   there, contradicting what this file claimed. Now each multi-line replacement is split by a line
   diff (Myers' greedy algorithm on whole lines, bounded at 512 differing lines and 100k lines),
   then trimmed. `review/diffcore` has a fuller differ but `text` must not import `review`; callers
   with better hunks can submit them as separate replacements, which refine never merges. The same
   refinement is applied to `L` (below), so text restored in the middle of a multi-line rewrite
   does not count. Restorations in the middle of one line (L rewrote `abc` to `aXc`, keeping `c`'s
   neighbourhood) still count as changed: tightening that needs a character diff, judged not worth
   it: in the identity simulation (3,000 seeds), 0.25% of stale patches get a conflict the identity
   rule would not report (the reviewer measured 0.4% before refinement), and none the other way.

6. **Untrusted input is refused with errors**: base revision, set length and rune boundaries
   (`change.Set.Check`), policy and hint values, the turn, offsets in `Resolve` and `AddMarker`.
   *review:* `Resolve` accepted an offset inside a rune at the stamped revision when a later edit
   swallowed it; it now checks the deleted text (carried by each inverse) whenever the position is
   strictly inside a replacement, and the head text otherwise.

## Rebase (§4.9)

7. **Algorithm.** `L`, everything since the base, is composed and refined against the base text. A
   replacement conflicts with `L` by `change.Set.Overlaps`; touching is not a conflict; the rest is
   mapped with `Map(L, false)`.
   *review:* the most severe finding was in `change.Map`: a stale insertion at the start of a range
   someone replaced landed after the new text (`f(a)`, human `a→b`, agent inserts `x, ` before `a`:
   `f(bx, )`, no conflict). The rule now orders meeting texts by start, then end; the full truth
   table is in `text/change/DECISIONS.md` item 7, and `TestRebaseTouchTable` checks every pair of
   single replacements on a text of unique runes against an identity oracle
   (`text/internal/idoracle`) that knows nothing of `change`. The first model test (`merge3`) had the
   bug's rule built in, which is how it passed; it now shares the corrected rule, and the identity
   oracle is the independent check.

8. **Coalescing.** *review:* identical replacements used to coalesce silently, so two agents each
   appending `x++` got one line, and the second's result looked like "nothing to do". Now only
   replacements that *delete* text coalesce (same bytes deleted, same text inserted: the intent is
   already there, like `golang.org/x/tools`'s `diff.Merge`), and they are reported in
   `Result.Coalesced`. Pure insertions are never coalesced.

9. **Rebasing without the lock, and always as one rebase.** *review:* a keystroke waited 51 ms
   behind a stale transaction rebased under the write lock, so the rebase moved off the lock and,
   when the head moved meanwhile, rebased over the new entries in stages. *Second review:* staging
   broke the central promise: an insertion at the join of two deletions made in different stages
   touched each and conflicted with neither (a silent merge, 16 of 300 racing runs). Now the
   outcome is by construction that of one rebase against the composition of everything since the
   base (`prepared.oneShot`). A later stage only maps over the entries since the previous one when
   they touch, in the current coordinates, none of: the transaction's replacements, a conflict
   region, where a coalesced deletion was, or the text of any change since the base that meets the
   transaction. Then every replacement of the composition that meets the transaction is unchanged,
   so conflicts, coalescing, refinement and placement are too, and the rest only shifts; otherwise
   the stage rebases from the base again, without the lock unless four rounds have failed.
   `TestStagedRebaseEqualsOneShot` compares staged and one-shot results exactly (change, conflicts
   with payloads, coalesced hunks) on 3,000 random logs split at random revisions, under both
   policies, with both paths exercised (about 1,900 carried stages, 1,200 redone); dropping either
   kind of guard region makes it fail. The identity-oracle tables (`TestRebaseTouchTable`) and the
   reviewer's identity simulation check the one-shot rule itself. Keystrokes during worst-case
   stale rebases measured p99 under 100 µs. The test counts instead of timing (2026-11-20,
   Piyush's rule: no wall-clock assertions): `TestKeystrokeNeverWaitsOnStaleRebase` sees every log
   read through `logReadHook` (compositions and replays report their size) and commits a keystroke
   wherever the lock is free; a keystroke at the head reads no log, a stale transaction reads the
   log since its base off the lock and under it only the one-entry tail, SnapshotAt replays off
   the lock, and the one read from the base under the lock is the fallback after four touching
   overtakes, at most once per Apply. Lost against the timing test: the lock-held work that is
   not a log read (commit, carry's mapping) is bounded by reasoning, not measured.

9b. **Trimming does not shrink the conflict footprint inside a word.** *Third review (the view's
    randomized test):* with `f(abc)`, a human typing X between `a` and `b`, and a stale agent
    rewriting `abc` as `ade`, the agent's change trims to `bc`→`de`, which X only touches: the merge
    gave `aXde`, a word neither side wrote, with no conflict. Rule now (the front's promise "two
    edits inside one word conflict", and the manager's ruling of 2026-11-24 after rev-h8): a newer
    edit conflicts with a stale replacement if it overlaps the trimmed change, or if it lies within
    the replacement's *stated* range (as submitted, before refinement and trimming) or touches it,
    and lies in one word with the trimmed change: every seam from the one to the other, the base
    text between them included, is inside one word (a run of letters, digits, marks and `_`) or one
    grapheme cluster of the base text (`wordConflicts`, `oneWord`), whether or not the two touch.
    So `foobar` restated as `fooBAZ` conflicts with the human's `foo`→`qux` (independent review; the
    earlier test was "strictly inside") and with `fo`→`q` (rev-h8: it gave `qoBAZ`). An edit in
    another word of a large stated range (a whole function restated to change one line), or across
    a word's edge from the change, does not conflict; a replacement that was not trimmed keeps the
    truth table of `text/change` (touching is not a conflict). The staged rebase carries a stage
    only if the tail misses each hunk widened to its word (`wordAround`), else redoes it from the
    base; a conflict's actors are found from its whole region (hunk and what of L it meets), not the
    hunk alone. I considered the simpler "inside the stated range" (no word test); it refuses an
    agent's restated line whenever the human typed anywhere on it, which defeats trimming; the word
    test is the smaller footprint that still captures "the same piece of text". Remaining hole,
    accepted: a seam between two words that are one identifier only by convention (`foo.bar`, `a-b`
    in a language where `-` joins names) is not inside a word. `TestRebaseRestatedTable` covers
    every stated range, core and newer single edit on a text of unique runes against the identity
    oracle; the staged-equals-one-shot test carries stated ranges.

10. **`Conflict` payload.** `{Hunk{Base, Replace}, Head, Start, End, Current, By}`. The hunk is the
    replacement *as Apply saw it*: refined and trimmed, so it can be smaller than what was
    submitted. `Start, End, Current` are the contested region at `Head`; `By` the actors who
    touched it since `Base`.

10a. **`Tx.HeadOnly`: at this revision or not at all (2026-11-20, review 3 of the disk merge).**
    A transaction computed from the whole text (a three-way merge by lines, a reload, a
    whole-document replacement) means something only against that text. Rebased, it is joined by
    byte overlap with edits its rule never saw (a keystroke and an agent's rewrite inside one
    line), or conflicts and applies nothing. The view worked around the missing policy with
    "check the head, apply, look, take back", which published the joined revision to every
    subscriber and could fail to take it back. Class: an operation that must be atomic at one
    revision cannot be built on a log that publishes every step; it has to be one commit.
    With `HeadOnly`, Apply never rebases: under the commit lock, if the head is still `Base` the
    refined change commits as `Base+1`; if not, nothing happens (no entry, no event, no marker
    moves) and `Result.Stale` is set with `Rev` the head. Stale is not a conflict: `Conflicts` is
    empty, and the caller computes again from the new head. It is a field, not a
    conflict policy (there was one until 2026-11-24), because a policy says what to do with an
    overlap after a rebase and this says there is no rebase. A marker-only publish does not move the head (same revision).
    `TestHeadOnlySequentialProperty` (at the head it equals the plain Apply; behind it nothing
    changes, also where a plain Apply would have rebased cleanly) and
    `TestHeadOnlyConcurrentProperty` (against concurrent typing every committed head-only entry
    is its unrebased change on exactly the text before it, and exactly the applied ones are
    published and logged).
    A head-only transaction already behind the head when Apply is entered is refused before any
    work (review 4, `TestZZReviewHeadOnlyStaleOnEntryDoesNoWork`): it used to rebuild its base by
    replaying the log, keep that snapshot in `Buffer.recent`, check and line-diff the whole change,
    and only then compare revisions, so the view's usual stale case cost work in proportion to the
    log and the change and left a rebuilt text behind. Class: what cannot apply refuses before
    doing work that only applying needs. Only the set's length is checked then (against the
    `LenBefore` of the log entry that left `Base`, O(1)), so a set that fits no revision is still
    an error and not a retry; an offset inside a UTF-8 sequence of the old text is not found (it
    would need that text) and is reported Stale, which the caller recomputes from the head anyway.
    - **Doubt:** refinement and the base check run before the lock, so a head-only transaction
      over a large text is stale whenever anything commits during that time; a caller that
      retries can starve under continuous edits (the view retries a reload 8 times, then says it
      did not load). No fairness is attempted.
    - **Doubt:** `text/history` still submits undo as an ordinary rebased transaction; it reports
      conflicts itself, and its callers check them. Not changed.

11. **`Net(from, to)`** is the composition trimmed without the text, by `change.Set.TrimWith` with
    the composed inverse. *review:* the first version had its own copy with a silent fallback that
    never fired; `TrimWith` lives in `change` and panics if its argument is not an inverse.

## Events, pins, snapshots of the past

12. **Each Apply delivers its own event, and only that.** *review:* subscribers ran under the write
    lock (re-entrant calls deadlocked). The first fix drained a shared queue on whichever goroutine
    found it idle; *second review:* a keystroke then delivered an agent's 1,000 queued events to a
    slow subscriber (629 ms). Now an Apply waits until every earlier event has been delivered, calls
    the subscribers with its own event on its own goroutine, and returns; it never runs subscribers
    for another goroutine's entry (`TestApplyDeliversOnlyItsOwnEvent` counts this, in events rather
    than time). Fully asynchronous delivery would also avoid the wait for earlier events, but then
    `Apply` could return before its subscribers (the history among them) have seen its entry, and
    every caller that reads state derived from events would need a separate barrier; ordered,
    synchronous own-event delivery keeps "after Apply returns, every subscriber has seen the entry".
    A subscriber may call any method, `Apply` included: that entry's event is handed to the
    delivering goroutine, which delivers it after the current one; these are the only events an
    Apply delivers beyond its own, and its own subscribers caused them. Recognising a call from
    inside a subscriber needs the goroutine's identity, which Go does not expose: the dispatcher
    reads it from the stack header (`goid`, 1.3 µs, paid by an Apply only when there are
    subscribers to call).
    `Delivering()` (new, additive) exposes the same test; the history uses it to refuse an undo
    from a subscriber (it used to hang). A subscriber that panics is cancelled, the event reaches
    the others, and the panic is raised again in the delivering goroutine as a `SubscriberPanic`.
    *Second review:* a subscriber calling `runtime.Goexit` (as `t.Fatal` does) stopped delivery for
    good; now the delivery resumes on a new goroutine from the next subscriber, keeping the events
    handed to the old one, and the subscriber stays subscribed. A subscriber must not wait for
    another goroutine's `Apply`, which waits for the current delivery.

13. **`SnapshotAt`** returns a pinned snapshot or the last one rebuilt, or rebuilds from the
    closest pinned or current snapshot, without the lock. Rebuilt snapshots have no markers. The
    last saved revision stays pinned.

14. **Revisions are dense log indexes.** §4.18's externally assigned revision is a seam.

15. **Markers.** Adding one publishes a snapshot with the same revision (no entry, no event).
    *review:* finding a marker by ID mapped its stamp through every entry since it was added, and
    `RemoveMarker` did that under the lock. Now markers are re-stamped on a background goroutine
    (every 1024 entries since the 2026-11-24 fix round; 4096 before), swept without the lock and
    merged by ID into the head's markers (`text/marker` DECISIONS 4b), which bounds the walk. *Dead-code pass, 2026-11-24:* the marker set no longer keeps
    position trees (`text/marker` DECISIONS item 3): a commit carries the set over unchanged, and
    `RemoveMarker` removes by ID under the lock in O(log m), with no mapping.

16. **Composition cache.** `ChangesSince`, `Net` and rebase compose ranges of the log. Compositions
    of aligned blocks of 256, 4096 and 65536 entries (forwards and as inverses) are cached, shared
    by all snapshots of a buffer, up to 2M replacements; a range then costs a few block
    compositions plus at most 255 single entries at each end.

16b. **Marker cost per edit.** *Dead-code pass, 2026-11-24:* none. The set holds stamps only
    and an edit does not touch it, whatever the number of markers or how they nest. The cost
    moved to the background re-stamp (see `text/marker` DECISIONS 4b).
    Before that pass an edit cost O(log m) plus O(log m) per marker whose length changed (1 million
    markers covering the caret: 0.39 s a keystroke), a seam that is now gone.

## File format (§4.15)

17. **Encodings: UTF-8 and UTF-16 LE/BE**, decided by a byte order mark, else by
    `Options.Encoding`. Latin-1 and other legacy encodings are a seam.

18. **Invalid input opens read-only**: the snapshot keeps the original bytes, its text shows each
    undecodable byte (or UTF-16 unit) as U+FFFD, edits are refused, and `Save` writes the original
    bytes back, so E1 holds for any input.

19. **Line endings are scanned, not normalised**; `Format` reports the dominant terminator, mixed
    and lone-CR flags at open.

20. **IO behind `io.Reader`/`io.Writer`**; `OpenFile`/`SaveFile` add an atomic temp-file-and-rename.
    *Third review:* `Save(w)` records the saved revision when the write to `w` succeeds, which is too
    early for a caller that writes a temporary file and then renames it. `MarkSaved(snapshot)`
    (new, additive) records it when the caller confirms; such a caller uses `Snapshot.Encode` and
    then `MarkSaved`. `Save` keeps its behaviour for writers that complete in `Write`.

21. **Not implemented here:** tree-sitter `InputEdits` (step 10), the ACP adapter (step 7),
    compaction (step 11; memory measured at 227 bytes per single-character entry for the log
    alone, 514 with the history).

## Performance (Apple M4 Pro, Go 1.26.5; before → after the review fixes)

| Benchmark | Before | After | §6 target |
|---|---|---|---|
| Keystroke end to end, 100 MB, 0 / 10k / 1M markers, p50 (before the dead-code pass removed marker trees) | 2.5 / 4.6 / 5.6 µs | 2.6 / 4.7 / 5.8 µs | ≤ 5 µs |
| same, p99 | 9.5 / 13 / 21 µs | 9.1 / 12.9 / 15.7 µs | ≤ 20 µs |
| 1 MB, 1M markers (~20 covering each position), p50 | 27 µs | 13.6 µs | ≤ 100 µs to snapshot |
| Keystroke under contention (stale rebases running), p99 | 51 ms stall | 94 µs | |
| `Snapshot()` | 0.1 ns | 0.1 ns | ≤ 50 ns |
| Rebase, 10 hunks, E = 1k / 100k | 0.38 / 57 ms | 0.13 / 8.5 ms | ≤ 2 ms typical |
| `ChangesSince`, E = 1k / 10k scattered keystrokes (warm cache) | 0.37 / 5.2 ms | 0.08 / 0.35 ms | ≤ 1 ms at 10k |
| Marker by ID, 10k / 100k entries later | O(E) | 20 µs / 19 µs | |

The cache figures are warm: the first composition of a range fills it at roughly the old cost. With
1M markers on a 100 MB text the p50 is 5.8 µs against a 5 µs target that excludes subscribers; the
benchmark includes the history and a view's selection.

## Provenance

The design doc is the main source. The one-sided transform against a central log follows
CodeMirror's collab design as described there (MIT). Coalescing identical deletions follows
`golang.org/x/tools/internal/diff/merge.go` (BSD), read for its behaviour; no code ported. The line
differ implements Myers' 1986 algorithm from the paper's description. Zed (GPL-3.0) and Helix
(MPL-2.0) were not consulted for this package.

## TestRestamp waits without a clock (2026-11-20, stream B)

It polled the background re-stamp with a 5 s deadline. It now polls with no
deadline; a re-stamp that never happens shows as the test binary's timeout,
not a wall-clock failure under load.

## -short (2026-11-20, stream B, R30)

`TestKeystrokeNeverWaitsOnStaleRebase` runs under -short (0.2 s; it counts,
it does not time). `TestZZReviewHeadOnlyRandomInterleavings` (reviewer's)
stays out: a randomized soak. `TestLogModel` runs 20 seeds there.

## Restores (b-ghost, 2026-11-24)

`Tx.Restores` claims that text the Tx inserts is, byte for byte, text an entry deleted (Entry 0:
the Tx itself, a moved line). The buffer keeps a claim only when the Tx applies at its Base
unrebased, cut to the parts the entry inserted (Apply trims an undo's text that rewrites
itself), and only where those bytes equal the deleted ones (`restores`); Entry 0 becomes the
entry's revision. `Entry.Step()` is what markers walk (`Snapshot.Marker`, the re-stamp via
`marker.Set.RestampSteps`). A claim never moves text; a wrong one dropped only leaves a comment
detached.

Fix round 1: a Tx with `Moves` (a move line, or one claiming its own deleted text) or with
Restores is not refined into line hunks unless refining empties it: a line diff of a move or an
undo changes which bytes moved, and a comment would stay on the other line's text (review: two
carets over lines sharing a prefix). Only replacements that rewrite text with itself and are not
claimed by any `Tx.Restores` (neither deleted by an `Entry: 0` restore nor inserted into by any
restore) are dropped (`withoutNoops`): a multi-cursor move across identical lines merges one
block's deletion with the next block's insertion into a textual no-op that still moves comments.
`Entry.Moves` reaches markers as `Step.Moves`.

- **Fixed buffers** (2026-12-02, R75 #6 amended): `Fix` marks the current snapshot read-only at
  the same revision (`roFixed`, beside `roBytes` for undecodable files), with `raw` its own encoded
  text. Every gate that asks `ReadOnly` (Apply, Exec, reload, merge, save) then refuses; no other
  state. Used for outside files a lookup opened.
