# 15. The review and the tour as experiences

_Pictures cited as `14-pictures/...` are not in this repository (see note 14)._

Written 2026-11-20 by Claude (stream C, design); second pass after an attack (§7). Read with
note 14 (the visual rules and the pictures), 02 (ledger and lanes), 12 (the review pane as real
code), 13 (tour format). Where this note argues with 02 or 13 it says so and why; rulings and
ARCHITECTURE win until someone rules.

## 0. One screen

- **The eye lands on code.** In a review: the first unmarked Decision, already open, with its
  reasons on one line above it. In a tour: the answer, two lines under the title.
- **"Important first" and "complete" are one strip** (`14-pictures/review-dark.png`): five lanes
  in the order of importance, each with its count; the header gives the total and the claim
  **with its limits in the same phrase**. Nothing else on the page claims either.
- **Three keys do a review**: `space` (marked, next), `c` (say something), `j`/`k` (move). The
  pointer does the same by clicking the box, selecting text, and scrolling. Nothing destructive
  is on a single key.
- **Done goes quiet.** A marked item folds to one grey row. A finished page is the dullest
  thing he sees all day, on purpose.
- **Five minutes does not review 3,000 lines, and the design must not pretend it does.** Five
  minutes gets him: what the change is, the agent unblocked, the three decisions read, 212
  proved changes acknowledged, and a page that says truthfully that 25 items are left (§3).
- **What I cut from notes 02 and 13**: the rail, the chips, the per-item key line, the "seen"
  dot, the tail-check screen, state labels on healthy excerpts, per-block "mark seen" (§5).
- **Needs a ruling**: how an answer to a stopped agent is sent (§4). **Needs building first**:
  a comment anchored to removed lines, which note 12 §4 refuses today; the best review comments
  are about what was deleted.

## 1. What the eye meets, in order

Review:
1. The first Decision's code, top left under the strip, with the focus bar beside it.
2. Its reasons: at most three short facts, the suspicious ones with an amber dot.
3. The strip: how much there is, in what order, how far he is. Read once, then peripheral.
4. The margin: the agent's one sentence about this item, and his own notes. (Ruling R33: his
   notes, the comments, are not in the margin but in a closed box under their range, opened by
   the gutter mark; the same in the review pane.)
5. The header's right side. It holds two things that must not be missed and so are amber when
   they apply: the limits of the claim, and "claude changed 2 since".

Tour: title, answer, then the outline in the margin (five short lines), then stop 1. The outline
is the guard against a wall: before reading anything he knows it is five stops.

## 2. Acting, with keys and with the pointer

The review pane has two states and says which it is in. **Reading** (the default): single
letters act on the list. **Editing**: he double-clicked into code or pressed `i`; the caret is
solid, the header's first word reads "Editing", letters type, `esc` returns. A single click
places a selection for a comment and stays in Reading, so `space` after a click never types
into the file.

| He wants to | Keys | Pointer |
|---|---|---|
| Go to the next or previous item | `j` / `k`, arrows | Scroll; the focus bar follows the item at the reading line (a third down the pane) |
| Say "marked" and go on | `space`: marks, folds, focuses the next unmarked item | Click the box. It does not advance: he is pointing, so he chooses |
| Comment on a line or selection | `c`, in either state, whenever there is a selection or a focused item | Select, then the "Comment" button at the selection's end; or click a line number |
| Edit | `i`, then type | Double-click into the code |
| Open the file there | `enter` | Click the path |
| Undo one of the agent's changes | No single key. `>` "revert this change", with ordinary undo | Select the rows; "Revert" sits beside "Comment" |
| Acknowledge a kind of mechanical change | `a` opens two members at random; `a` again acknowledges | The row's chevron, then its button |
| Unfold context | `z` | Click the fold row |
| Go to a lane | `[` and `]` | Click its segment |
| Take in what the agent changed since | `u` | Click the phrase in the header |
| See it in file order | `F` | `?`, then the row |
| Send what he wrote | cmd-enter | Send, in the tray |
| Answer a question | digits, **only while the question's card has the focus** | Click the option |
| Next thing that needs him, anywhere | cmd-J | Click a needs-you counter |
| See the keys | `?` | The `?` cap in every header |

Rules behind the table:
- **`space` on an item whose rows were not all shown is refused** (note 12, I32): folds open,
  the view goes to the first unshown row, the reasons line reads "14 lines not shown yet".
  "Shown" means in view while scrolling slower than a screen a second; a flick does not count.
  The ledger's word is **marked**, never "read": the editor cannot know he read it, and the
  page's last line must not say so.
- Marking needs no confirmation and is undone by the same key.
- No hover toolbars and no per-item buttons at rest.
- Digits never jump lanes. First pass had `1` to `5` for lanes and for answers; a digit that
  sends an answer cannot mean anything else.
- Every action has a pointer path. A newcomer at a demo uses the mouse.

## 3. Five minutes with a 3,000-line agent change

The change: 240 atoms in 40 files (the pictures' numbers). An agent finished 12 minutes ago.

**0:00.** A header counter shows an amber dot and "1". Nothing else moved. Cmd-J; the queue has
one row: "Review: calls honour their deadline · 240 changes in 40 files · 28 to read · 212
proved". `enter`.

**0:05.** The tour opens first, because the agent wrote one. Title, a 28-word answer, five stops
in the margin. He reads the answer and stops 1 and 2: twenty lines of code, two sentences.

**1:15.** Stop 5 is a question; the agent is stopped on it. He is not ready: he has seen 5 of
240 changes. He leaves it. (If he does answer here, anything he wrote on that card goes with
the answer, and the card says "claude will edit while you review".)

**1:20.** The tour's last line: "Not on this tour: 235 of 240 changes · 28 to read · 212 proved".
Cmd-2.

**1:25.** The review. Decisions 0 of 3, Logic 0 of 9, Tests 0 of 14, Mechanical 212 proved,
Opaque 0 of 2. He knows the job: 28 things, not 240. The header says "complete, within 2
limits" in amber; he opens it once: the base is the commit the session started from, and
ignored files are listed, not diffed. He closes it.

**1:40 to 4:00.** Three Decisions. In the first he sees the too-large check is gone, selects
the removed rows, `c`, one sentence, `enter`; `space`. The second and third: read, `space`.
About 45 seconds each, with one comment. Now he can answer the question: cmd-J, the question,
`1`. It is sent five seconds later; "undo" sat beside it until then.

**4:00 to 4:40.** `]` three times to Mechanical: four rows. "Renamed w to width · 31 places in
12 files · same tokens once the name is mapped". `a` shows two of the 31; `a` again. Three more
kinds. Forty seconds for 212 changes, each with its proof named and two samples seen.

**4:45.** Cmd-enter sends his comment. The tray closes.

**5:00.** He stops. The page's last line: "3 marked · 212 acknowledged in 4 kinds · 25 left".
Finish is disabled. Nothing nags. **Logic and Tests are another ten minutes**, at note 02's own
rate of about 11 seconds an item plus the two he will stop on.

While he was reading, the agent, unblocked at 3:50, edited two files. Nothing on the page
moved. The header reads "claude changed 2 since · u shows them". When he presses `u`: an item
he had marked whose lines changed reopens, lapsed, showing what changed since the mark and why
it lapsed (its lines changed; or a function it calls changed; or the agent re-applied something
he reverted); new items take their place by rank, not at the end.

**The same five minutes when things are worse.**

| If | Then |
|---|---|
| The agent wrote no tour | The review opens directly. He loses the one-minute overview, nothing else |
| The tour is bad or long | Budgets fold it (note 13 §3). He skips it. The review does not depend on it |
| There are no verifiers | Mechanical is empty and Logic holds 221 items. Five minutes covers Decisions and nothing more. **This is the product risk**: the lanes are only as good as the proofs. In a lane of more than 20, items are grouped (same file, same reason) and a group is marked as one, after each member was shown |
| The change is 40 files of real logic | The strip says 180 to read. No design makes that five minutes; the page says so on its first row |
| He comes back tomorrow | Marks are in the ledger and survive. The queue row reads "resume · 3 of 28". Scroll position is not kept by note 12 yet; it should be |
| Two sessions each have a review | The header names the session after "Review"; the queue lists both |

## 4. Where a wall of text would come back, and the guard

| Source of the wall | Guard |
|---|---|
| The claim and the workspace warnings (twelve lines today) | One phrase in the header that includes the number of limits, amber while any applies. The long form opens on request. A failed proof replaces the strip |
| Reasons | One row each, at most three, then "2 more" |
| The agent explaining each item | Two lines in the margin; more folds. Never in the code column |
| A long tour | Note 13's budgets, kept. The outline shows the count before he reads |
| 200 comments, 30 replies | A note is one row closed; a reply is one line until opened; the tray is one row |
| A 600-line new file | The first 40 rows and a fold row, "560 more added lines". `space` opens the fold and is refused until the rows were shown. This is where completeness costs him scrolling, and it should |

**Answering a stopped agent (argues with 13 §4).** Note 13 puts an answer in the batch and
offers "send now" only when nothing else is pending. A stopped agent is the most expensive
state in the system; his drafts are thoughts he has not decided to send. Proposal:
- An answer is sent **alone**, after a five-second hold shown on the card ("sent in 5 s · undo").
  The hold exists because delivery cannot be taken back (R1) and a slip of a digit is a decision.
- Whatever he wrote **on the question's own card** travels with the answer. Other drafts stay.
- If a tour holds a second unanswered question, the card says so, and both go together when the
  second is answered or when he presses send.
- A route that cannot confirm arrival (a terminal agent, R26) says "handed over", not "sent".
  A session that is gone: the card says so and holds the answer (13 §4, unchanged).

The attack agreed this is right from the queue and warned it is wrong as the last stop of a
tour he reads before the review; hence 1:15 in the story, and the sentence on the card.

## 5. Arguments with notes 02 and 13

| Earlier note | Would produce | Instead | The earlier reason, and whether it is answered |
|---|---|---|---|
| 02 C1: a left rail with five counts and two buttons | A second place to look, 200 px wide | The 40 px lane strip | "Counts always visible" (B6.3): kept; the strip never scrolls away |
| 02 C1: chips `[API change][14 callers≈]` | Boxes that all shout equally | One row per fact; only suspicions get a dot | Answered |
| 02 C1: a key line under every item | The key strip, 80 times | `?` | Answered, at some cost to a first-time user; hence the `?` cap |
| 02 C2: a soft "seen" dot after 1.5 s | A third mark nobody acts on | No mark; "shown" is enforced when he marks | The reason was telling looked-at from not. Kept as behaviour, with a speed test instead of a dwell |
| 02 C2: three state axes per unit | Three marks per row | One box; revert is an action; discussion is the note | Answered |
| 02 C3: about twenty single-letter keys, `x` to revert | A cheat sheet, and lost work by a slip | Nine keys, none destructive | Answered |
| 02 B6.7: a tail-check screen with a final confirm | A modal as he leaves | The page's last line and Finish | Partly: Finish must also wait for anything behind `u` |
| 02 B6.4: spot-check on bulk acknowledge | - | Kept, and forced: the first `a` shows the samples | Kept |
| 02 C5: lapsed, context drift, re-applied revert | - | Kept as reason lines on the reopened item | Kept (first pass dropped two of them without saying) |
| 02 B5: "Tests: review each (fast)" | Fourteen identical presses; a reflex | Unsure. Grouping over 20; a verifier for "test only adds cases" would be worth more than any drawing | Not answered |
| 13 §0, §5: every excerpt shows one of eight states | The same word on every block | State named only when not "live and as written" | Answered |
| 13 §3: first screen holds the list of stops | The list, then the headings again | Margin outline when wide; one list when narrow | Answered |
| 13 §4: "mark seen" as an action | A chore | Recorded when a stop was in view; a grey check in the outline; never touches the ledger | Answered |
| 13 §3: `over budget: 9 items, 140 words` in the header | A complaint about the author shown to the reader | The folds say it; the sentence goes to the agent | Answered |
| 13 §2.7: two questions, each with a filled button | Two things shouting | The first unanswered one is filled | Answered |
| 12 §0: the `u` strip | - | Kept, as a phrase in the header | Kept (first pass lost it) |

## 6. Unsure

- **Tour first, then review.** A persuasive tour may make the review a formality. R14 forbids
  demotion without proof, and "the agent told me the story first" is a soft one. The words
  "28 to read" on the tour's last line are the guard. The alternative is to open the review and
  show the tour's answer as its first two lines; I would test both on a real change.
- Reading and Editing as two states in a pane whose point is that the code is live. It is the
  price of single-letter keys. If it feels wrong, the keys move to chords and the states go.
- The five-second hold is a timer on screen, in a design that says nothing runs on a timer. He
  started it, and it ends.
- Whether `space` is too cheap for "marked". The refusal and the speed test are the cost I
  added; a second key press would be a habit within a day.
- Timings in §3 are estimates, not measurements.

## 7. What the attack changed (2026-11-20)

One reviewer who had not seen the design, read-only, told to break the story and the claims.

| Finding | Change |
|---|---|
| A tick and the word "complete" sat beside "2 notices" that limit it | One phrase, amber, with the count of limits (§0, §4) |
| The tour and queue said "3 need reading"; the strip said 28: a demotion by wording | "28 to read · 212 proved" everywhere |
| Answering at 0:50 restarts the agent; the story ignored its edits, and I had dropped note 12's `u` | `u` kept in the header; the story shows it (§3) |
| Finish could be enabled with agent changes still waiting | Finish waits for them (note 14 §7.2) |
| The story's key comment, on removed lines, is refused by note 12 §4 | Named as a prerequisite (§0) |
| Digits jumped lanes and sent answers | Digits only answer, only on a focused card; lanes use `[` `]` |
| `x` reverted with one key, next to `z` and `c` | No single key reverts |
| `space` after a click typed into the file | Reading and Editing (§2) |
| The timings were a fantasy: 12 to 15 minutes, not 5 | The story is retold honestly: what five minutes buys, and what is left |
| "Shown" counted as "read" | The word is "marked"; a flick is not "shown" |
| The answer went before he had reasons | He answers after the Decisions; a card's own notes travel with it (§4) |
| Lapsed items showed only the difference | Reasons for the lapse are kept (§3, §5) |
| `a` acknowledged without the spot-check | Two presses |
| No pointer path to file order, revert, keys; no session name | Added (§2, §3) |

Held under attack: the strip instead of the rail; reasons as sentences; `?` instead of key
lines; the last line instead of a modal; stopping early honestly; a click that does not
advance; states shown only when abnormal; the guards against walls of text.
