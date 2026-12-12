# comments: decisions

Written 2026-11-19. Design: `notes/design/03-comments-and-agent-sessions.md` (§3.2 to §3.6) and
the Comments row of `notes/design/ARCHITECTURE.md`. The promises a reviewer can hold the package
to are numbered in `doc.go`; this file says why, where the package departs from note 03, what is
doubtful and what waits on the owner.

## What is here

| File | Contents |
|---|---|
| `types.go` | `Comment`, `Anchor`, `SavedPos`, `View`, `Batch`, `Item`, the state enums, errors |
| `anchor.go` | quotes, fingerprints, line ranges, and `place`: the whole re-anchoring rule |
| `book.go` | `Book`: journal replay, `Attach`/`Detach`/`Checkpoint`, `Add`, `Reattach`, edits, `Compact` |
| `batch.go` | `Draft`, `Seal`, the delivery table (`SetDelivery`, `RetryDelivery`), `ReportOutcome` |
| `journal.go` | `Journal`, `FileJournal` (crash-safe append, torn-tail cut, lock), `MemJournal`, `Locator` |

## Decisions

1. **One record, one meaning.** Every change is a `record` appended to the journal and then
   applied by `Book.apply`, the same function a reload uses. A change is checked (dry run),
   appended, then applied, so a journal error leaves the Book as it was and the Book in memory
   always equals a replay (tests compare the two after every scenario).

2. **Positions are derived, not logged.** While a file is attached a comment's range is its
   marker in the buffer (`marker.LayerComment`, `NeverGrows`, `Collapse`), read when asked.
   Nothing is written per keystroke and the package does not subscribe to the buffer. Positions
   reach the journal only through `Checkpoint`, which the editor calls after a successful save
   with the snapshot it wrote. Consequence: an orphaning that was never saved is not persisted,
   and that is right, because the file on disk still has the text.

3. **Status is four values plus "unchecked".** `current` and `moved` mean the range holds the
   quote exactly (same lines, other lines); `changed` means the marker knows the range and the
   text differs; `orphaned` means the position is unknown, with a reason; `unchecked` means the
   file is not attached so nothing was looked at. The brief says "when the quote no longer
   matches it is orphaned visibly, never guessed". I read that for the case where there is no
   marker (reload). With a live marker a mismatch is `changed`, as note 03 §3.2 and §3.5 have it
   (`<now>` block): the range is known exactly, so nothing is guessed. **Doubt**: if the owner
   meant that any edit inside a commented range orphans it, `view` needs one line changed.

4. **Re-anchoring rule (`place`).** In order: a sticky orphan stays orphaned; the last
   checkpoint's offsets if the text hash equals the checkpoint's hash; the only exact occurrence
   of the quote; with several, the only one whose stored prefix and suffix (up to 200 bytes
   each) also match exactly; with none, the only exact occurrence of the text the range held at
   the last checkpoint (so a `changed` comment survives an external edit elsewhere in the
   file). Anything else is `orphaned` with `quote-not-found` or `quote-ambiguous`. No fuzzy
   matching and no scoring. **Doubt**: a short quote (`}`, `x`) that is unique in the new text
   is accepted wherever it is; so is a short saved text. Note 03 accepts a unique exact match;
   a minimum length or a mandatory context match would be stricter. I kept the rule that can be
   stated in one sentence.

5. **Two kinds of orphan.** `text-deleted` (the whole range was removed in a live buffer) is
   sticky: after an undo, and across reloads once checkpointed, until a human calls `Reattach`.
   `quote-not-found` and `quote-ambiguous` are recomputed at every `Attach`, so a branch switch
   that orphans comments gives them back when the branch returns.

6. **`Add` takes the revision of the selection** and works as if the comment had been made at
   that revision (rewritten after review 1, see F1 below).

7. **Seal is one record** carrying the whole batch (items with quote, lines, status, the text
   now if changed, notes). It moves its comments to `sent`. The batch never changes afterwards
   except `Delivery`, `Target`, `Detail`.

8. **Delivery states live here**, because they must survive a restart: `sealed, held, sending,
   queued, delivered, uncertain, done, failed, rejected, withdrawn`. `transitions` in `batch.go`
   is the whole table. `sending` found on open becomes `uncertain`. `uncertain` goes back to
   `held` only by `RetryDelivery`, which is logged as its own event (a human chose a possible
   duplicate).

9. **Outcomes: first one wins**, per (batch, comment), and only while the comment is still `sent`
   in that batch. Resolved is set only by `Resolve`.

10. **Sidecar format.** JSON Lines, one record per line, `{"v":1,"ev":...,"t":...}`. Events:
    `created, edited, note, deleted, resolved, reopened, excluded, reanchored, moved, anchored,
    sealed, delivery, retry, outcome`, and `comment`/`batch` (whole objects, written by
    `Compact`). A record is committed when its newline is in the file: one `write` of line plus
    newline on an `O_APPEND` descriptor, then `fsync`. On open an unterminated tail is cut off
    and reported; a terminated line that does not parse or apply is skipped and reported, and
    `Compact` then refuses (`ErrSkipped`) so nothing is silently dropped.

11. **One writer.** `FileJournal` takes `flock` on `<file>.lock`; a second opener gets
    `ErrLocked`. On non-Unix builds there is no lock.

12. **Sidecar location is an option.** `Locator` with `PerUser` (default:
    `os.UserConfigDir()/kaagaz/comments/<hash of the absolute root>-<name>/comments.jsonl`) and
    `InWorkspace` (`<root>/.doctalk/comments.jsonl`).

13. **Stdlib only**, plus this repository's `text/buffer`, `text/marker`, `text/rope`.

## Departures from note 03

| Note 03 | Here | Why |
|---|---|---|
| `ContentHash uint64` of the normalized quote | SHA-256 of the exact quote bytes, and of the file text for checkpoints | exact equality is the rule; no normalization to explain |
| `LineHint`, `BaseRev`, `CreatedRev` in the anchor | `Anchor.Lines` (as commented); no revisions stored | buffer revisions do not survive a restart |
| `Status attached/moved/orphaned` stored | derived: `current/moved/changed/orphaned/unchecked` | see decision 3 |
| Fuzzy matching proposes a reattach | not written; `Candidates` lists exact occurrences only | "never guessed"; a fuzzy proposal is UI work |
| "Editing a sent comment creates a note and reopens" | `EditBody` refuses unless open; `FollowUp` adds the note and reopens | two verbs instead of one overloaded one |
| Agent replies are notes, agent comments not planned | `Author` may be `agent` for a comment too | costs nothing; the brief lists author |
| `touched_by_agent`, outcome inferred from a diff touching the anchor | not here; `ReportOutcome(…, Edited, …)` is the hook | needs the agent-edit pipeline |
| Reject of an agent hunk returns the comment to open | `Reopen` is the hook | same |
| Log "compacted on idle" | `Compact()` exists; nobody calls it on a timer | no timers in a core package |
| Human edits diff in the batch | `SealOptions.EditDiff` is carried and rendered; the package does not compute it | needs the batch base per file, an open owner question (note 03 Q10) |
| File rename tracking (fsnotify, git) | `Rename(from, to)` only | the caller knows about renames |
| Orphans "must be reattached or discarded" vs the payload example with an orphan | left out of a batch unless `SealOptions.IncludeOrphaned` | the note says both; default is the safe one |
| Batch order unspecified | creation order | the order the human wrote them |

## Doubts

- **Doubt**: a replacement that starts exactly at a comment's start moves the start past the
  inserted text (the marker's `NeverGrows` start is right-biased). Selecting `foo` at the start
  of a comment on `foo()` and typing `bar` leaves the comment on `()`. That is the marker
  package's rule, not mine; it surprised me and may surprise the owner. See the request below.
- **Doubt**: the journal is fsynced while the Book's lock is held, so readers wait a few
  milliseconds during a write. Fine for a UI that reads on its own thread after edits; not
  measured.
- **Doubt**: `Compact` keeps every batch for ever. Batches are small; pruning needs a rule for
  what "no longer needed" means.
- **Doubt**: `PerUser` keys the sidecar by the workspace's absolute path. Moving the workspace
  directory loses the association (the file is still there).
- **Doubt**: `Attach` reads the whole text as one string to search it. For a 100 MB file that is
  a 100 MB copy per attach.
- **Doubt**: an append that fails and cannot be cut back stops the journal (F11). The call that
  failed may then be found applied after a restart. The user was told it failed; the UI should
  say "saving comments failed, restart to see what was kept" rather than nothing.
- `Canonical` remembers each component's spelling (2026-11-27). Measured: the full
  listing of every ancestor on each call was 75% of an editor swap's CPU, 30-45 ms per call
  under a 21,122-entry parent, ~4.5 ms under a 300-entry one. Now an answer from a parent's
  listing is kept against the parent's (device, inode, ctime, mtime), taken by Lstat before the
  listing, and used only while that stamp is unchanged: any add, remove or rename in a directory
  (case-only and normal-form renames included) moves its ctime, which no program can set back.
  Each call still Lstats every component; a cached call is ~0.08 ms on both fixtures. A miss
  looks for the exact name before Lstatting other entries (crowded miss ~25 ms, normal ~3 ms).
  Chosen over "list only when the spelling may differ": on the default APFS (case-insensitive)
  every name with a letter may differ, so it would save nothing where the cost was. Bounded at
  4096 answers, then it starts over. Not darwin/linux: nothing kept. Tests:
  `zz_canonical_cache_test.go` (case spellings, case and form renames between calls, a renamed
  or deleted-and-recreated ancestor, a retargeted symlink), each against the uncached algorithm;
  they fail if the stamp check is removed.
- **Doubt**: the stamp is trusted to move on every entry change. True on APFS and ext4 (ns
  timestamps); a network or FUSE volume that fakes or coarsens ctime and mtime could keep a
  stale spelling after a case-only rename there. Two changes inside one timestamp tick with
  this call's Lstat and listing between them would also go unseen (not reproduced).
- **Doubt**: machine text with invalid bytes is changed (U+FFFD), so an agent's note quoting a
  Latin-1 file is not byte-exact. The alternative (escaping losslessly) would show escapes to
  the human. Visible replacement seemed the lesser evil.

## Requests to other packages (not made)

- `text/buffer`: `AddMarkerAt(spec, rev)` adding a marker whose offsets are of a given revision,
  atomically, moved by the buffer itself. Today `pin` maps the mark through
  `Snapshot.Entries` with `marker.Mark.Map` and loops on "did the head move". It also needs the
  log back to `rev`; if the buffer ever trims its log, `Snapshot.At` fails and `Add` returns
  `ErrRange` (refused, not guessed).
- `text/marker`: a stickiness (or documented choice) for a replacement that begins exactly at a
  marker's start, so the inserted text can stay inside a comment. See the first doubt.
- `text/marker` decisions item 7: a marker collapsed by a deletion stays collapsed after undo. If
  history ever restores marker ranges, promise 3 here (sticky orphan) should be revisited.

## Fix round after review 1 (2026-11-19)

For each finding: what made the whole class possible, and what now makes it impossible.

**F1. A comment could be made on text the human never saw.**
*Possible because* `Add` read the quote and the context from the head of the buffer after
mapping two bare offsets forward. Any edit between "the human looked" and "Add ran" could
change what was quoted, and a deleted selection collapsed to a point that looked like a
deliberate point comment.
*Impossible now because* `pin` never reads the head's text. The anchor (quote, prefix, suffix,
lines, file hash) comes from `Snapshot.At(sel.Rev)`. The position is a `marker.Mark` made at
that revision and moved through every log entry since by `Mark.Map`, the same rule that moves
live comments, so "added late" equals "added then and carried" by construction
(`TestModelAddAtOldRevision` checks it on random edits). Deleted text gives a comment born
orphaned with its quote; `Reattach` to deleted text is refused. `Selection.Quote` lets a caller
assert what it showed (`ErrQuote`).

**F4. Memory could differ from the journal.**
*Possible because* a record was applied from the Go value while the journal got its JSON
encoding, and `encoding/json` rewrites what it cannot carry (invalid UTF-8). The test helper
compared two JSON encodings and so could not see it.
*Impossible now because* `commit` applies the record decoded again from the very line it
appends, so the Book is literally a replay; and `commit` refuses any record holding a string
that is not valid UTF-8 (`stringsValid`, by reflection over every field, so a field added
later is covered). One rule for strings: machine text (agent notes, delivery detail, settle
evidence) is made valid at the boundary with U+FFFD, visibly; everything else is refused
(`ErrUTF8`). `dump` in the tests now fails on any invalid string in the Book.
`TestEveryStringEntryWithHostileAndRandomBytes` and `FuzzEveryStringEntry` put arbitrary bytes
into every string argument of every method.

**F5 (this package's half). A journal could bring in ids and values the Book would never write.**
*Possible because* replay checked only that ids were non-empty and treated enums as strings.
*Impossible now because* `apply`, the single path for live and replayed records, validates
every id against one form (`ValidID`: a letter or digit, then up to 39 of letters, digits, `_`,
`-`) and every state, outcome, status, reason and author against its declared values; a record
that fails is skipped and reported. Generated ids go through the same check (`newID`), so a
custom `Options.NewID` cannot break it either.

**F7 (this package's half). A batch could be given to a second session.**
*Possible because* the binding lived in each Outbox's memory and the sidecar's `Target` was
overwritten by whoever wrote last.
*Impossible now because* the Book sets `Target` once and refuses another (`ErrBound`), in
`SetDelivery` and in `apply`. Any number of Outboxes, windows or restarts go through it.

**F2/F3/F13 (this package's half).** `Batch.Order` records the order batches were first handed
over, so a new Outbox can keep it. `BatchNow` returns a batch with its items as they stand now
and what was sealed (`Item.Since`), which is what gets rendered at send time; nothing of it is
stored, the sealed batch stays as sealed. `SettleDelivery` records the agent side's word about
an uncertain batch as its own event (`settled`).

**F9. Returned values shared memory with the Book.**
*Possible because* copies were made field by field where someone remembered.
*Impossible now because* nothing a caller passes in is kept (the decoded record is applied,
F4), and everything handed out is deep-copied in three places (`viewSnap`, `copyBatch`,
`Report`). `TestNothingReturnedIsSharedWithTheBook` overwrites, by reflection, everything
reachable from every getter's result and from the journal's `Load`, then compares the Book.

**F10. One workspace could get two sidecars.**
*Possible because* the sidecar was named after the spelling of the path.
*Impossible now because* `Canonical` gives the directory's identity: absolute, symbolic links
resolved, each component spelled as its parent lists it (so letter case and Unicode form do not
matter on volumes that ignore them). Both locators use it. A path that does not exist cannot be
canonicalised and is only cleaned. Hard links to directories and bind mounts of the same tree
under two names are not unified.

**F11. The journal's failure paths were untestable, and one was wrong.**
*Possible because* `FileJournal` called `os` directly, so no test could fail a step.
*Now* it goes through `FS` (`FileOptions.FS`), and `TestJournalSurvivesAFaultAtEveryStep` puts
four kinds of fault (one error, errors from then on, a crash, a power loss that drops unsynced
bytes) at every step of a session with every record kind and two compactions (192 runs). It
checks: a failed call changes nothing; after a passing fault the Book equals its replay; after
a crash the replay holds every acknowledged record and all or nothing of the call in progress,
skips nothing, and leaves no temporary file. Two defects it would have caught were fixed while
writing it: `Rewrite` reopened the journal after the rename (a failure there left appends going
to an unlinked file; it now keeps appending through the file it renamed), and a failed append
whose undo also failed let later appends land after a record reported as failed (the journal
now stops, `ErrBroken`).

## Fix round after review 2 (2026-11-19)

**R2-1. The claim to send was not exclusive.** The delivery table allowed Sending -> Sending,
so any number of callers could "record Sending first" for one batch. Now Held -> Sending is the
only way into Sending and the check and the record happen under the Book's lock: of any number
of callers exactly one wins (`TestSendingClaimIsWonOnce`); the rest get `ErrTransition`.
Promise 12a. Across processes, promise 16 (one Book per sidecar) carries it.

**R2-4. A new sidecar's directory was never synced.** Its file was fsynced, its name was not,
so a power loss could take a sidecar full of acknowledged comments. Class rule (13a): every
name the package creates on disk is made durable before it is relied on. All create/rename
sites (grep of `OpenAppend`, `MkdirAll`, `Rename` in comments/ and agentport/; agentport writes
no files): `OpenFileJournal` now syncs the directory of a sidecar it created and the parent of
every directory it created (`mkdirDurable`, using the new `FS.Stat`); `Rewrite` already synced
after its rename. The lock file and Rewrite's temporary file are exempt. The fault test now
injects faults from after the open; `TestOpenFailsWhenTheNewSidecarCannotBeMadeDurable` covers
the open.

**R2-5. Agent text was stored with control characters.** `machineText` now also applies
`internal/display.Safe` (idempotent; escapes controls, format/bidi characters, separators), so
notes, delivery detail and evidence are stored and returned escaped (promise 14a). A journal
written before this change can still hold raw characters: displays must escape too, with the
same function.

## Routes fix round (2026-11-20)

**`Batch.Taken`.** A HandedOver batch is final, but "a human said it was taken" gates the next
hand-over on the text route and must survive a restart (as `sending` -> `uncertain` does,
promise 12). It is recorded by `SetDelivery` with `DeliveryUpdate.Taken` (journal event
`taken`, batch id only): the one change a final state accepts, only on HandedOver, idempotent.
Done through `SetDelivery` so the `agentport.Sink` interface (and ui's wrapper of it) did not
change. A replayed `taken` for a batch that is not HandedOver, or a compacted batch with
`taken` and another state, is skipped (14b). Promise 11b.

## Not done

- Fuzzy reattach proposals; whitespace-insensitive matching.
- Outcome inferred from an agent's edit touching the range; reopening on a rejected hunk.
- Computing the human's own edits since the last turn.
- Idle-time compaction; pruning of old batches.
- Any UI state (gutter marks, the pill).
- A lock on non-Unix systems.

## Depends on the owner

| Behaviour | Waits on |
|---|---|
| Default sidecar location (`PerUser` now; `InWorkspace` is one argument away) | ARCHITECTURE question 5, note 03 Q8: repo or per-user data |
| Whether comments sync across machines | note 03 Q8 |
| Whether an edit inside a commented range means `changed` (now) or `orphaned` | the brief's wording against note 03 §3.2; see decision 3 |
| Whether orphans may be sent (`IncludeOrphaned`, off by default) | note 03 §3.3 against §3.5 |
| What goes in `EditDiff`, and from which base | note 03 Q10 |
| Whether `Resolve` may also happen implicitly when all of an agent's hunks are kept | note 03 §3.3, and ARCHITECTURE question 7 (who applies agent edits) |
| Markdown and notes files: are byte-range markers enough, or CRDT positions | note 03 Q9 |
| Whether comment bodies and quotes may be logged by a harness | note 03 Q12 (the sidecar itself holds them in clear text) |

## Comments on removed lines (stream B, 2026-11-20)

Note 15 §0 needs a comment on what a change deleted; note 12 §4 refused it until this
package had a base anchor. Additive: no existing record, field or status changed meaning.

- **Shape.** `Comment.Base *BaseSide{Base, Label}` (journal: `base_side`): `Base` is the
  review's base id (`reviewdoc.Scope`, the full base manifest SHA-256), `Label` how a reader
  names it. `Path` is the base path, `Anchor` (quote, prefix, suffix, lines) is of the base
  file, `Saved` is `{FileHash: SHA-256 of the base file, Start, End}`. `Item.Base` carries it
  into a batch. A record that claims a base side without that position is refused.
- **`AddBase(path, BaseSelection, body, author)`** takes the whole base file (`Text`, from
  `reviewdoc.Item.BaseFile`) and a range in it, with the quote as shown (`ErrQuote`
  otherwise). No marker, no buffer: the base never changes.
- **Status, by the same `place` rule (decision 4).** `AttachBase(path, base, text)` gives the
  base the review shows now; `DetachBase` forgets it. Not attached: `unchecked`. Same base
  file (hash): `current` at the saved range. Another base: the quote's only exact
  occurrence (prefix and suffix break ties), `current` or `moved`; otherwise `orphaned`
  (`quote-not-found`, `quote-ambiguous`). Never `changed`: a base text does not change. Only
  presence in the base is checked; whether the lines are still removed is the review's to
  show (**Doubt**: an agent that restores the lines leaves the comment `current` on lines
  that are now in the file too).
- **Kept off the working file.** `Attach`, `Rename` and its conflict check skip base
  comments (a rename in the tree does not move the base). `List` leaves them out, since
  their `Start`/`End` are base offsets and a file tab would paint them in the wrong text;
  `ListBase` lists them. `Reattach` and `Candidates` refuse them (`ErrState`): **Doubt**,
  reattaching a base comment to another range of the base is not built.
- Tests: `base_test.go` (every status, refusals, kept off the file through attach, list,
  checkpoint, rename, compaction and reload; sealed with its base side, not shared with the
  caller; `BatchNow` after the base is detached; a bad record refused).

## Fix round after the review-pane review (stream B, 2026-11-20)

Class: a base comment's anchor lives in its own base's coordinates, is never touched by
records about a file's text, survives compaction, and whatever is reported about it names
the base it is true of.

- **File records leave base comments alone on replay.** An `anchored` record's mark for a
  base comment is ignored, and a `reanchored` record for one is a no-op (not an error, so a
  journal holding one still compacts; the comment keeps the position it was made at). The
  live API writes neither (decision above).
- **The base Now is of is named.** `View.NowBase`, `Item.NowBase` (`now_base`),
  `AsSealed.NowBase`: the base attached (`AttachBase`) that `Status`, `Start`, `End`, `Now`
  are of, set whenever one is attached. It may differ from `Base.Base`, the base commented on,
  which `Anchor` is in. `BatchNow` reports a change of it in `Since`.
- **A label is required.** `AddBase` refuses an empty `Label` (`ErrInvalid`) and replay
  refuses a base side without one (`validBase`); a sealed item with a base side needs both,
  and `now_base` only with a base side (`validBatch`).

## Send gates in the Book (stream B, 2026-11-20)

`SetDelivery` to Sending refuses (`ErrGated`, `*GateError`) while another batch bound to the
same target is HandedOver and not taken, Sending, or Uncertain: the gate is read from the one
sidecar every window shares, in the step that claims the batch, so no window's memory can let
a batch through another window's gate. `SendGate` reads it without claiming. (`WatchDelivery`,
below, was deleted 2026-11-24: no Sink the product builds forwarded it; see agentport DECISIONS
"Unused agent-wire code removed".) `WatchDelivery`
calls a func after each delivery record (state, retry, settlement, taken), with the Book's lock
held (it must not block or call the Book), so every Outbox hears a gate open. See agentport
DECISIONS 15. Test: `fix_prompt_test.go`.

## Exported anchor rule (stream B, 2026-11-21)

`MakeAnchor(text, start, end, maxQuote) (Anchor, error)` and `Place(text, a, saved)
(start, end, reason, ok)` export decision 4 for the multibuffer's rebind (note 06 §1), so it
does not grow a second re-anchoring mechanism. Both wrap the functions the Book uses (`place`
now calls `placeAnchor` over `c.Anchor, c.Saved`); no rule changed. `maxQuote <= 0` means the
Book's default. *Review (552dfdb):* `MakeAnchor` refuses what `Book.Add` refuses (`ErrRange`:
outside the text, inside a rune, between `\r` and `\n`) instead of panicking; `Place` hashes
the text itself rather than take a caller's hash, so a stale or empty one cannot make it return
saved offsets in another text. Adds nothing to the RISK row: no new state, record or path in the Book; a
caller gets the same "exact or orphaned" answer, including decision 4's doubt about short
quotes. Test: `place_test.go`.

- **`PlaceLines` line ends include CRLF** (rev-undo2, 2026-11-21). The buffer keeps CRLF raw, so
  a quote without a final newline (an excerpt at a file's last line) ends a line before `\n`,
  `\r\n` or the end of the text; the check was `\n` only, so in a CRLF file the excerpt went
  Gone once the person ended that line (`TestZZRevUndo2PlaceLinesCRLFLastLine`). A lone `\r` is
  not a line end (the buffer does not break lines there).

## A comment's place is never another line (job G, R84, 2026-11-23)

- `Attach` places by quote (rule 4b, 4c) only where one whole side of the stored context stands
  too: of two lines with one text, the commented one deleted while the file was closed was
  placed on the other as "moved". `Place` is unchanged (other callers rebind excerpts with it).
- A range emptied piece by piece is orphaned (text-deleted), as one deleted whole.
- `Anchor.Line` (additive; old journals load): a point that is an empty line. Its marker holds
  the line break, so lines put in right above move it. Typed on or joined to a neighbour it is
  orphaned: joined, it would have read "changed" on the other line.
- `cleanPath` keeps a backslash: it is a legal byte of a file name, and turning it named a/b.go
  for a\\b.go. **Doubt:** a journal written before holds such a path already turned.
- `SealOptions.Except` leaves drafts open that the caller could not check.
- **Doubt:** which of two identical adjacent lines an edit deleted cannot be told; the marker
  follows the merge's choice.
- **Doubt:** an edit that moves a file's line more than the 200 stored bytes on both sides, while
  the file is closed, now orphans it (refused and said) where it used to be found.

## Where a draft came from (job F, R77 amendment, 2026-11-23)

- `Comment.Via` is set once, by `AddVia`, on a draft that came through the control socket
  (`kgz comment`): the program's first word ("dt" when none), at most `MaxVia` bytes, untrusted
  (the UI shows it escaped, "via dt", in Text: neither You nor Agent). The comment is otherwise
  the person's draft (Author Human): edited, sealed, sent and deleted as before; a batch item does
  not carry Via. Older journals have no "via" and load as before; a record over `MaxVia` is
  refused like any invalid value.
- **Doubt:** the range tint and gutter dot of a sent comment stay in You: they say the state
  ("with the agent"), not the author, for every comment.

## One limit on a comment's text (h5-drafts, 2026-11-24)

- `comments.MaxText` (64 KiB) is the one limit: the Book's default `MaxBody` (bodies, notes,
  a batch's note), the comment box's `view.Editor.MaxLen` (ui reads `Book.MaxBody`, so a host's
  Book with its own limit is the box's limit too) and the box's display bound (`boxMaxText`).
  64 KiB, not 16: the Book has taken 64 KiB since its first version, so no draft an older build
  kept is over it; the box showed only 16 KiB of such a draft before.
- The box refuses, as it is typed or pasted (or put by an input method), any edit that would
  leave its text over the limit and longer than it is; whole, never cut (so never inside a
  character). The box's head says the limit (wrapped to show whole in a narrow box), and so
  does the strip; enter on a box left empty by the refusal says it again. Shortening a text
  over the limit is allowed. Undo and redo only revisit texts the box held.
- A draft over the limit can only come from another writer (an older journal edited by hand,
  a Book with a larger `MaxBody`): replay never checks lengths, so it is kept whole and shown
  (the display cut says so). `Book.TooLong` counts them; the editor says one line at open.
  `Draft` marks them Blocked "too long" and `Seal` leaves them, so no batch carries a body over
  the limit; send says why. `EditBody` takes a body over the limit no longer than the draft's
  own: the person can shorten it in steps, and Close keeps what the box shows.
- Close keeps the box's text as a draft (as before). If the Book still refuses it (a journal
  that cannot be written), the text goes to the log and `Workspace.NotKept` says so after the
  close: embed's `Err` wraps `ErrDraftNotKept`, dt's `Loop.Close` returns it (logged). Before,
  the close path "put it on the clipboard" of a host that had none, and said nothing.
- `kgz comment` (AddVia) over the limit is refused; the answer names the limit. An agent's note
  (ReportOutcome) is folded to one line and cut at 2000 bytes with "…", as before: the agent's
  text, not the person's.
- (fix round) A batch has no total cap: chosen over capping or splitting at Send, which would
  need the rendered text's exact size (quotes, context and notes make it larger than the
  bodies). Said plainly in embed/README.md section 3: a route with a smaller bound refuses or
  holds the batch, never cuts it. Twenty drafts at the limit seal into one batch, whole.
- **Comments come back with undo, redo and move** (b-ghost, 2026-11-24): status is still
  computed in `viewSnap` from the marker; a marker brought back (marker DECISIONS 7a) is Current
  only if its bytes hold the quote. `pin` walks a new comment's selection with `Mark.Through`
  too: text deleted after the person looked and put back by an undo is the text seen. Ghosts are
  not saved: a reopened file shows a cut comment detached, as before.
