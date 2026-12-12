# How the review's "proof" works today (R81, step one)

Written 2026-11-23 for Piyush, at editor b748ea2b, before anything is deleted. Nothing here
changes code. It explains what the review checks, which code does it, what each piece costs,
and what each piece catches when bugs are planted on purpose.

## Words used here

- **Change set**: every difference between the base (where the agent started) and the working
  tree, found by our own file walk and diff. A **hunk** is one run of changed lines in one file.
- **Item**: one entry in the review list (usually one hunk, or one Go declaration's hunks).
- **Document**: the review as data: the list of items with their text, lanes, marks and labels
  (`review/reviewdoc`). `dt review text` prints it.
- **Pane** (or **composite**): what the review pane draws from the document: headers, and live
  windows onto the real files with the removed lines drawn in between (`ui/reviewcomp`).
- **Checker**: a second piece of code that reads what the first built and says whether it is
  right. "Independent" here means it was written separately and is not allowed to call the
  builder's functions (a test enforces that), so one mistake would have to be made twice.
- **Mark**: the person saying "I reviewed this item". **Receipt**: the record that every row of
  an item was actually painted on screen before the mark; without one a mark is "marked, not read".
- **Planted bug** (the code calls it a mutant): a small deliberate break in the builder, for
  example "show only the first two lines of a side". If no check notices it, that check could
  not have caught the real bug either.

## What is checked today, by which code

| # | Check | What it says it proves | Code (lines) |
|---|---|---|---|
| 1 | Diff self-check, `review/diffcore/verify.go` | each diff, applied to the old file, gives exactly the new file | 165 |
| 2 | Ledger round trip, `ledger.Verify` + `changeset.Verify` (`apply.go`) | base + all changes = the working tree, path by path, byte by byte; every change is in exactly one unit | ~440 of 887 |
| 3 | Document checker, `review/reviewdoc/check.go`, `check_go.go`, `check_repeat.go` | every change is in exactly one item with its exact bytes; the item text decodes back to those bytes; marks, lapsed marks and counts add up; every "format only", "line endings only", "comments only" and "same text as N" label is true; lanes and order (a hint, reported apart) | 4,599 |
| 4 | Pane checker, `ui/reviewcomp/compcheck/check.go` | the pane shows the document: every row, every part exactly once with its bytes, mark controls, reasons, fold headers ("N lines") | 670 |
| 4b | Binding guard, `compcheck.CheckBound` (inside 4) | a live window onto a file really holds the item's new bytes and draws its removed lines; if not, the item is shown as a read-only copy instead | ~100 of the 670 |
| 5 | Text-view checker, `review/reviewdoc/docview/check.go` | the plain-text pane shows every row of the document | 133 |

What happens when 3, 4 or 5 fails: a "NOT PROVED" banner, and (today) the document refuses every
mark (this is the R55 conflict R81 settles).

Things that look like proof but are a different job (R81 does not touch them):

| Piece | What it does | Lines |
|---|---|---|
| Content manifests, `changeset/manifest.go` | the truth of what changed: every path with size and SHA-256 | 383 |
| Torn reads / "changed during scan" | a file that changed while being read is shown and never counts as covered | in `walk.go` |
| R61 withdrawal, `changeset/asloaded.go` | after a load, the tree changed: the claim is withdrawn, "changed since loaded" | 117 |
| Seen receipts, `ui/reviewcomp/seen.go`, `receipt.go`, `reviewdoc/shown.go` | "reviewed" only if every row was painted | 771 |
| Escaping, `reviewdoc/escape.go` | invisible and look-alike characters drawn visibly | 346 |
| Repetition and Go "format only" builders, `repeat.go`, `gounits/format.go` | find the labels; R81 keeps them as guesses | 1,452 + 141 |

One catch: the receipts trust the pane. In a scratch copy, a planted bug that dropped an item's
removed lines left the item markable as "reviewed" when 4b was off; with 4b on, the item fell back
to a read-only copy that showed them. So 4b is what keeps "reviewed" honest about removed lines.

## The replay: 57 planted bugs

The repository's own list holds 255 planted bugs. 65 break the checker itself, 1 no longer
applies, 3 crash the test fixture before anything is checked, 32 only change order (a hint), and
97 are caught by no runtime check (only by ordinary tests, or by nothing). That leaves **57 that
the full checker (3) catches when the review is built**. Each was replayed in a scratch copy of
b748ea2b, on the repository's probe documents and on a real pane (one line changed in a Go file).

Result, by check:

| Check | Caught of 57 |
|---|---|
| Document checker (3) | 57 (all, by definition) |
| Pane checker (4) | 0: it takes the document as the truth, so a wrong document passes |
| Binding guard (4b) | 0 |
| Ledger round trip (2) | 0: these bugs are all after the ledger |
| Simple test: "every hunk is in exactly one item" | 2 |
| Byte compare (each item holds its hunk's exact bytes) | 2 (the same two) |
| **Simple test + the three cheap pieces (2, 4b, byte compare)** | **2 of 57** |

The three cheap pieces still matter, for bugs outside these 57 (measured separately, scratch copy
at f3e365db): the byte compare caught "a hunk's new bytes cut in half", which the simple test
passes (the bug crashed the probe fixture, so it is not among the 57); the ledger round trip
alone caught "the diff lost a whole changed file"; the binding guard alone stopped the false
"reviewed" above. The pane checker (4), on six bugs planted in the pane builder, caught four
(item dropped, code window missing, mark control showing "reviewed", warning pills dropped); none
of those four is caught by anything in the simple version.

The ordinary test suite still catches most of the 57 when the tests run (48 of 57, measured at
f3e365db with the checker cut out): what is lost is the check on every real review, on input the
tests never saw.

### The 55 the simple version misses

(a) A claim the simple version no longer makes (labels become guesses, order is a hint, nothing
folds): 32.

| Bugs | What goes wrong |
|---|---|
| G08, G09, H01, F04, F07, D04 | a "format only", "comments only" or "line endings only" label that is false |
| RP01, RP14, RP16, RP18, RP19, RP70, RP71, RP90, RP91, RP111, RP116, RP117 | wrong "same text / same edit as N" groups or label wording |
| RP43, RP112, RP113, RP114, RP27, RP40, RP51, RP53 | repetition labels or its notice say the wrong thing |
| RP44, RP115 | marks recorded while an item was folded (before R37) |
| M13, N01, N02 | a suspicious item lands in the quiet lane (order) |
| H21 | the base row states one promise instead of two |

(b) A real hole: a change a person would not be shown, or would be told was reviewed: 9.

| Bug | Example of the mistake no longer caught |
|---|---|
| M07 | an item's text shows only the first two lines of a side (`dt review text`, read-only copies) |
| N21 | the hex dump of a binary file drops its last line |
| M17 | the line with mode and blob facts is left out: a `chmod +x` is not shown |
| N04 | a no-break space is drawn as a plain space: a swapped space is invisible |
| N05 | a backslash is not doubled: two different lines look the same |
| N06 | CR LF drawn like LF: a line-ending change is invisible |
| M03 | a mark ignores the file mode: after `chmod +x`, the item still shows "reviewed" (and folds) |
| N10 | a mark ignores where the hunk sits: a moved change still shows "reviewed" |
| M05 | a mark ignores the bytes: an item changed by the agent still shows "reviewed" |

N04 to N06 and M07, N21 are about the text the document prints; the pane draws live code from the
file, so its code windows are not affected (its read-only copies and fact lines are).

(c) Shown, but with wrong counts, marks or words: 14. M01 (excluded-files row missing; those files
are unchanged), M06 (half the marks forgotten: items show unreviewed again), M09 and NH1 (content
that cannot be shown becomes markable), M16, N08, N15 (a lapsed mark not shown where it belongs),
N13 (a line without its +/- sign), HX2 (hex lines claim to be the bytes), NH2 (content not held
is not named by its SHA-256), N16 (lane header counts), G18 (workspace facts row missing), G20
(the "outside this worktree" sentence missing), R08 (base row missing: the pane breaks, so it is
loud).

(Counts: 2 caught + 32 + 9 + 14 = 57.)

## What it costs

At b748ea2b: checkers 3 + 4 + 5 are 5,402 lines of code, plus about 370 lines of wiring (banners,
"NOT PROVED", the mark refusal, the claim words). Their tests: about 2,840 lines that test only the
checkers, and about 4,550 more lines of tests that call the checker on the way and would need
editing. Building a 20,000-hunk review took 216 ms with the checker and 91 ms without
(f3e365db).

## Where the cheap pieces are worth keeping

- Binding guard (~100 lines): the only thing that stops "reviewed" when the pane lost removed lines.
- Byte compare (~14 lines): catches an item holding part of its hunk.
- Ledger round trip in the editor (`VerifyLedger`, ~20 lines of wiring; the code stays as the
  test oracle `changeset.ChangeSet.Verify` and `ledger.CheckPartition` since `dtreview` was
  retired, 2026-11-24): catches a diff that lost a file.
- A wrong "format only" guess must not soften warnings: today a proved "format only" lowers a
  suspicion's weight (`review/reviewdoc/rank.go`, the `formatOnly` cases); as a guess, a
  `//nolint` added to a test file moved from the attention lane to the quiet one in a probe.
- The marks' content id (M03, N10, M05) is not a checker piece: it stays. But nothing at runtime
  would notice it breaking; only its tests.

## Option M, the middle (measured 2026-11-23 at 77138c01)

M stops making the claims and keeps the checks on bytes, marks and words:
- Folds are display only. "format only", "comments only", "line endings only" and "same text
  as N" become labelled guesses. Order is a hint. The checker stops re-proving any of them.
- It keeps: every change in exactly one item with its exact bytes; the item's text decodes back
  to those bytes (escaping); content ids, markability, marks and lapsed marks; row counts and the
  base row's words; the pane checker (compcheck) except its fold rules; the text-view checker.

Measured in a scratch copy: `Check` with the label, lane, order, careless-agent and repetition
re-derivations cut out, then the same 57 planted bugs replayed.

**Lines (non-test).**

| Piece | Deleted | Kept |
|---|---|---|
| `check_go.go` (Go rules, careless-agent rules, mechanical proofs) | 1,570 | 13 (the worktree sentence) |
| `check_repeat.go` (repetition re-derived) | 1,317 | 0 |
| `check.go` (lanes, order, promise wording, repetition notes) | 133 | 1,566 |
| compcheck fold rules (`FoldedLines`, 26, moves to the pane) | ~55 | ~590 |
| docview check | 0 | 133 |
| Proof wording in `review/claim` and the builder's "proved" labels | ~30 | |
| **Total** | **~3,100** | **~2,300** |

The builders of the guesses (`repeat.go`, `gounits/format.go`) stay, as label makers.

**Bugs caught: 27 of 57.** That is the 2 the simple test catches, all 9 real holes, all 14
"shown but wrong" bugs, and RP44 and RP115 (marks recorded while folded, before R37). The 30 it
misses are exactly the claims M no longer makes: G08, G09, H01, F04, F07, D04 (false mechanical
labels), M13, N01, N02 (order), H21 (the two-promise wording), and 20 RP bugs (repetition groups,
labels and notice). No real hole is left.

**Is the second, independent checker still needed?** Yes. A one-pass version of M (the same
checks, reusing the builder's own functions where it has one: its content hash, its markability,
its place index, its excerpt maker, and its own text instead of decoding it back) catches 12
of 57. 15 bugs are caught only because the checker has its own code:
- 8 of the 9 real holes: M03, N10 (content hash skips mode or place), M07, N21 (text drops
  lines), M17 (fact line missing), N04, N05, N06 (escaping that makes two different texts look
  alike);
- M09, NH1 (content that cannot be shown becomes markable), N13 (+/- sign missing), N15 (lapsed
  mark not shown where it belongs), HX2, NH2 (hex and digest lines), RP115.
M05 (a mark that ignores the bytes) is caught either way.
Why: if the check calls the builder's hash or encoder, a mistake in it is made once and agreed
with. The independent decoder is what notices that two different byte strings print the same.

**Can a failure be one warning line that blocks nothing?** Yes, cheaply. The pane already shows
one line by default when the check fails (R77; the list of failures is behind More). What still
blocks is the session refusing every mark while the document is not proved (`markable` in
`reviewdoc/session.go`, 3 lines). Removing them failed one test in a scratch run
(`TestHostileLensGivesIncompleteDocument`, which asserts the refusal); the ui, dtreview and
embed tests passed. So that a mark made under the warning is not called "reviewed", the receipt
check (`shownOf` in `ui/codeview.go`) also needs "and the document checked", one line; today
it only looks at the pane's check. Cost: about 5 lines and one test. The line could say:
"Check failed: this review may be missing or misstating changes. Marks count as not read. More".

## Option N, sort and do not fold (measured 2026-11-23 at 50fdae4a)

Piyush: "the simplest version is to just sort and not fold". The pane orders items
important-first (one short reason each) and shows every change in full. No "same as" groups, no
"format only" / "comments only" / "line endings only" labels, not even as guesses. The only fold
is R69a: an item he marked reviewed collapses to "N lines". The run-time checks are M's.

**Lines (non-test), from a scratch cut that compiles.** 4,977 deleted, 51 added.

| Piece | Deleted | Kept |
|---|---|---|
| Checker: Go and careless-agent rules, repetition, lanes, order, promise wording (`check_go.go`, `check_repeat.go`, part of `check.go`) | 3,038 | 1,561 (`check.go`) |
| Repetition builder (`repeat.go`) and its wiring (Options.Repeat, notices, labels, the "mark all N" button) | ~1,590 | 0 |
| Mechanical labels (`gounits/format.go`, the class in `signals.go`, `rank.go`'s class and proof code, `errpath.go`'s whole-file compare) | ~350 | 0 |
| Pane checker (compcheck), with its fold rules: they now guard the one fold left | 0 | 670 |
| Text-view checker | 0 | 133 |
| **Total** | **4,977** | **2,364 of checking code** |

**Bugs caught.** 28 of the 57 are in code N deletes (20 repetition, 6 mechanical labels, N01 a
proof outranking a suspicion, H21 the two-promise wording): those mistakes can no longer be made.
Of the 29 left, N catches 27, all 9 real holes among them. It misses M13 and N02, where a test
path or a documentation path ranks a suspicious item lower: order is a hint, and still unchecked.

Also lost with the labels: the "mark all N" button for a "same edit" group (R55(2)), and the
suspicion on a Go file whose line-ending change the tokens could not prove (a lone CR, which can
hide a real edit). Every line-ending change becomes a plain "line endings changed".

**What does the second checker still buy, with no folds or claims left?** The 15 bugs it alone
catches are all drawing or mark bugs that exist whether or not anything folds (RP115 excepted:
marks made while folded, before R37). Replayed against the test suite with the run-time checker
switched off:

| Bug | Caught by a plain test (fixed input, asserted output) | Only by tests that borrow the checker's code |
|---|---|---|
| M03, N10 content id skips mode or place | TestContentIDCoversEveryShownFact | |
| M07 text drops lines | TestTextShowsEveryByte and 3 more | |
| M17 fact line missing | TestMetaKinds | |
| N04 no-break space raw | TestReview1_InvisibleCharactersAreNotEscaped, 1 more | |
| N05 backslash not doubled | TestTabsStayBytes | |
| N06 CR LF like LF | TestExactMeansTheBytes and 3 more | |
| N13 line without its sign | TestMetaKinds and 3 more | |
| N21 hex dump drops a line | TestBinaryIsShownAsFarAsItCanBe | |
| M09 unshowable content markable | TestZZReviewHide3GitUnitIsMarkedByItsDigest | |
| NH1, NH2 content not held | TestMetaKinds | |
| N15 lapsed mark misplaced | 3 lapsed-mark tests | |
| HX2 hex lines claim to be bytes | none | TestTextIsInjective and 2 more (they use the checker's decoder) |
| RP115 mark made while folded | none | one test; the code can go with N |

So plain tests already hold 13 of the 15; 20 of them, 730 lines, all exist today. Replacing the
run-time document checker (1,561 lines) with tests costs about 185 test lines: one new HX2 case
(~20) and moving the checker's decoder (~165) into a test helper, because the escaping tests use
it to read text back.

The pane checker is similar: with it off at run time, each of the six pane bugs planted earlier
still fails some ui test. But "a mark control shows reviewed when the item is not" fails only
tests that call compcheck themselves; without compcheck it needs one plain test (~25 lines).

What a plain test does not do: it catches a bug only on the inputs someone wrote. N04 is caught
because one test holds a no-break space; the same bug for another invisible character, a new fact
added to an item that the content id forgets (M03, N10), a new kind of content that cannot be
shown (M09, NH1), or a new escape in the hex form (N21, HX2) is caught only if someone writes
that exact case. The run-time checker reads back every line of every real review, so it catches
those on the agent's actual change, at a cost of 216 against 91 ms per 20,000 hunks.

## Side by side

| | Lines of checking code (non-test) | Bugs caught of 57 | Real holes left (of 9) | What a person loses |
|---|---|---|---|---|
| Today | 5,402 (plus the mark refusal) | 57 | 0 | nothing caught is lost; a failed check blocks every mark (the R55 conflict) |
| M | ~2,300 (~3,100 deleted) | 27 | 0 | warnings when a "format only" or "same text" label, or the order, is wrong: these become guesses, so a wrong guess can still lower a warning's place in the list |
| Simple | ~130 (coverage test, byte compare, binding guard, ledger wiring; ~5,700 deleted) | 2 | 9 | the 9 holes (a change not shown, a mode change hidden, a stale "reviewed" after the agent edits) and the 14 wrong counts, marks or words |
| N (sort, do not fold) | ~2,364 kept (4,977 deleted, with the repetition and label builders) | 27 of the 29 still possible (28 can no longer happen) | 0 | "same edit" groups and their "mark all N" button; "format only" and "comments only" labels; the flag on an unproved Go line-ending change; order mistakes go unwarned |
