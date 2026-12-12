# review/ decisions

> **dtreview is gone.** The `dtreview` command, `review/view` and the ledger's marks were retired
> on 2026-11-24 (see "dtreview retired" at the end of this file). Passages below that name them
> describe code that no longer exists; they are kept as the record of why things are as they are.
<!-- retired-ok: dtreview -->

Decisions taken while implementing build-order steps 1 and 2 of
`notes/design/02-diff-review.md` (byte text, `diffcore`, sliders, inner diff),
where the design was ambiguous or where we departed from it. Each entry says
what we did and why.

## Package layout

**`review/bytetext`, not `review/text`.** The editor's buffer package `text/`
is being built at the same time. Two packages named `text` in one module force
import aliases on every file that uses both, which the review UI will. The
package holds raw bytes with a line index, so `bytetext` says what it is.

## Data model

**Hunks are self-contained.** A `Hunk` carries `Old` and `New` (slices of the
input texts, not copies) plus their offsets, and `Apply(src, hunks)` needs no
target argument. The sketch had `Apply(base, hunks, target)` reading new bytes
from the target. With self-contained hunks the round-trip law
`Apply(target, Invert(d)) == base` checks something real (it uses only `d`),
a hunk can be re-applied to a working tree (revert, step 6), and `Invert` is
local. `Apply` refuses a hunk whose `Old` does not match the source.

**No stored byte ranges or kind.** `BaseBytes()`, `TargetBytes()` and `Kind()`
are methods derived from the offsets and bytes, so they cannot disagree with
them. The sketch had `BaseBytes, TgtBytes` and `Kind` as fields.

**Inner edits are relative to their hunk** (offsets into `Old` and `New`), not
to the file. Hunks stay self-contained and `Invert` just swaps the ranges. File
offset = hunk offset + range.

**Results are canonical, and `Verify` enforces it.** Hunks are maximal runs
of changed lines with no context (the CLI adds context). Besides I1-I4,
`Verify` rejects empty and no-op hunks, modifications that start or end with
a byte-equal line pair, hunks that touch (they should be one), and inner edits
that touch or split a valid UTF-8 sequence. A final linear pass (`trimEdges`)
guarantees the edge rule. Splitting a hunk at a declaration boundary (A8) will
happen at the Ledger's atom level, not in `diffcore.Result`. `Apply` and
`Verify` return errors, never panic, on any hunk values (`FuzzApplyVerify`).

**`Result.Fallback` records a verification failure; `Diff`'s error is only for
a done context.** The design says "log and fall back". A library should not
log, so the failure travels with the result, which is still verified.
`Precision` is `Coarse` whenever a fallback was used.

**Deferred: `Options.Interner` and `Result.Moves`.** Sharing one interner across
a change set only pays off for cross-file move detection (A5), a later step.
Without it each diff gets dense ids, so histogram indexes arrays instead of hash
maps. `bytetext.Interner` exists (and interns inner-diff tokens too), but it is
not safe for concurrent use; a change-set-wide one is a decision for A5.

## Budget

**`Options.Deadline` zero means no deadline,** not "coarse immediately" as
D2 says. The zero value of `Options` should be a sensible default.

**Added `Options.MaxCost`, a deterministic work budget** in abstract steps. A
wall-clock deadline makes results depend on timing (the I10 exception), which
also makes fuzz failures irreproducible. With `MaxCost` the I11 fuzz target
(`FuzzDiff`, arbitrary cost) and the budget sweep test are deterministic.
"Coarse immediately" is `MaxCost: 1`.

**One budget per diff, spent left to right, by every stage.** Regions are
refined in file order; when the budget runs out, each remaining region is
trimmed of equal leading and trailing lines (linear) and emitted as one
replacement, so coarseness stays local to the unresolved regions, as A2 asks.
The presentation passes after alignment (sliders, gap merging, inner edits)
spend from the same budget and stop when it is gone. Only the linear,
mandatory passes (exactness, edge trimming, verification) run regardless.
`Precision` is `Coarse` whenever the budget ran out at any stage.

**Texts are limited to 2^32 lines together** (`Diff` returns an error
beyond), because interned ids are `uint32`. Histogram positions are `int`.

## Line alignment

**Lone CR is a line terminator** (as A1 says). Line numbers therefore differ
from git's for files containing lone CRs, and a unified patch cannot carry a
lone-CR line; `dtdiff -raw` output is a valid `git apply` patch for every other
file (tested).

**The alignment key trims ASCII whitespace only.** U+00A0 and other Unicode
spaces stay significant: rare in code and suspicious when they appear. A UTF-8
BOM is left out of line 0's key, so adding or removing one shows as a
modification of line 0 instead of a delete plus insert.

**Histogram anchor choice follows git and JGit:** a run replaces the best so
far if it is longer, or if its rarest line is rarer. Cutoff 64 occurrences,
as in git. A region whose sides share no key is a replacement (exact, not
coarse); a region whose shared keys are all frequent goes to Myers. Common
leading and trailing lines are trimmed in every region, not only at the top.

**Myers is linear-space divide and conquer, splitting at the forward point**
where the searches meet, with diff-match-patch's bookkeeping for diagonals that
leave the edit graph. Written fresh; `TestMyersMinimal` checks the result
against a dynamic-programming LCS on 20,000 random inputs (edit distances
below the cutoff).

**Myers has a cost cutoff, as git's xdiff does.** When a search passes
max(256, sqrt(N)) edits without meeting, it splits at its furthest-reaching
forward point. The result stays exact and verified, slightly longer than
minimal, and the worst case drops from O(N*D) to about O(N*sqrt(N)): 100k
fully changed lines of three distinct values now align in about 0.3 s instead
of hitting the 2 s deadline and coming back as one whole-file replacement.
This is the "best-effort partial result": common ends and every split already
made are kept, and only a subproblem still open when the budget runs out
becomes one replacement. Tested by `TestMyersCutoff` (event hook).

**Fallback chain on a verification failure:** Myers alignment plus exactness
(no sliders, no gap merge, no inner edits), then one hunk replacing everything
between the common leading and trailing lines. Each is verified.
`TestFallbackPaths` damages the refined result, then also the plain one, then
all three, through `testHookCorrupt`, and asserts through `testHookEvent` which
fallback produced the result (or that `Diff` errors). `FuzzDiff` has mode bits
that do the same. The histogram-to-Myers hand-over (only frequent shared lines)
is proved by `TestHistogramFallsBackToMyers` and seeded into `FuzzDiff`. (An
earlier version of this file claimed these paths were tested when only the
first fallback was; coverage showed it.)

## Heuristics (step 2)

**The slider score is our own,** inspired by Haggerty's indent heuristic but
not transcribed from git's `xdiffi.c` (GPL). For a boundary before line p:
+30 if line p-1 is not blank, +10 if line p is blank, + the indentation (in
columns, tabs to 8) of the next non-blank line, +20 if that line is more
indented than the previous non-blank line (splitting a block header from its
body). File edges score 0. Ties go to the bottom-most position, git's default.
Sliding is limited to 100 lines each way (VS Code's limit). Before scoring, an
edit that can slide all the way into a neighbour is merged with it (VS Code's
`joinSequenceDiffsByShifting`).

**Sliding compares raw bytes, not alignment keys.** It runs after exactness is
restored, so every position it can choose keeps unchanged lines byte-equal.

**Gap merge (A2 step 5)** joins two hunks separated by at most 2 lines when
every gap line is at most 32 bytes and blank or only brackets and separators
(`{}()[];,`, at most 3 bytes besides whitespace), and either hunk *as aligned*
touches more than 5 lines on both sides together (VS Code's size rule).
Keyword closers such as `end` are not trivial. The first version judged the
growing merged hunk, repeating passes like VS Code: one large edit then
swallowed a whole file of small edits separated by `}` lines, in quadratic
time (128k lines: 3.9 s, one hunk, reported Exact). Judging the original edits
in one pass makes it linear and bounds what it absorbs: at most two lines per
merge next to an edit of six or more, so absorbed lines never exceed changed
lines (`TestGapMergeAbsorbsLittle`, `TestLinearScaling`).

**Inner diff is token-level Myers.** Tokens are words (letters, digits, `_`,
Unicode letters and marks), runs of horizontal whitespace, line terminators
(`\r\n` is one token), and single other characters. The design says "runs of
punctuation"; single characters give `foo(a{+, b+})` instead of replacing `)`.
Because tokens are whole words, VS Code's word-extension pass is unnecessary.
Polish, in order: a token edit that can slide into its neighbour merges with
it (`x{+, y+} int`, not `x{+,+} {+y +}int`; the same pass as for lines);
remaining pure insertions or deletions slide to boundaries after whitespace or
at line edges (`a, {+x, +}b`); an insertion or deletion that spans a line
break is split at its last terminator equal to the one after it, so
`1{+ + x\nnew line+}` becomes `1{+ + x+}` plus a whole added line; two edits
separated by at most 2 bytes on one line merge when both touch at least 4
bytes.

**Inner-diff cap:** skipped when the hunk's old plus new bytes exceed
`InnerMaxBytes` (64 KiB default, as in A3) or when Myers would need more than
2^20 steps for the hunk. A3's other cap, "k*m lines > 400", is dropped: with a
token diff over the whole hunk the cost is not proportional to k*m, and the
step cap bounds it directly. A reindented 50-line block keeps its inner edits.

## CLI

**`cmd/dtdiff`** (the task's name; D5 says `dt diff`). Exit status follows
diff(1): 0 equal, 1 different, 2 trouble, including a failed `-verify`, which
re-runs `Verify` and both applications against the files as read. Human
output escapes C0 and C1 controls, invalid UTF-8, bidi controls, zero-width
characters, U+2028/2029 and tag characters, in file names too, and spells out
a changed line terminator inside the change marker. Inside a modified hunk a
line whose content (indentation aside) is entirely added or removed prints as
a plain `+`/`-` line; markers appear only on lines edited in place. `@@`
headers carry the enclosing section: for Go the last top-level
`func`/`type`/`var`/`const` line, otherwise git's default (last line starting
with a letter, `_` or `$`). `-raw` prints exact bytes for `git apply`.

## Test corpora

The git differential and `git apply` tests use Go files from `GOROOT/src`,
which every Go installation has, so they never skip for lack of a corpus;
`refs/` (git-ignored) is an optional second corpus. They skip only when
`git` is missing.

# Steps 3 and 4: change set, Ledger, file-order view, `dtreview`

Restructured three times after independent reviews. The first found seven
ways to read "100% covered" while something was hidden. The second found
eleven more with one pattern: wherever git's interpretation of the repository
decided what the ledger showed, the agent under review, who can configure all
of it, could hide a change; so git was demoted to "classifier". The third
broke that too (a submodule path that hid changes, an object-format swap, a
filter driver named `x=y` that ran, FIFOs that hung git), each time because
git was still asked something. Ruling R9 ends it: **the ledger asks git
nothing.** The principle for every decision below: when in doubt, show it and
count it.

## The structure: bytes in, no git

**No program is run.** `review/changeset`, `review/ledger`, `review/view`,
`review/gitobj` and `cmd/dtreview` cannot reach `os/exec`: `TestNoExec` lists
their import graph and fails if `os/exec` is in it, and scans their sources
for the system calls that start a program. There is no git process to
configure, redirect, stall or feed a filter name to. (Tests still use git, to
build fixtures and as an oracle. `review/changeset/changesettest`,
`review/mutate` and `review/reviewdoc` are outside the check: fixtures, a
development tool, and a client package owned elsewhere that `cmd/dtreview`
does not import. `review/reviewdoc/rank.go` does import `os/exec`.)

**Base: our own object reader, `review/gitobj`.** It reads loose objects and
packs (index versions 1 and 2, offset and reference deltas, large offsets)
through a small `Supplier` interface (open a file of the object directory by
name, list a directory), so a remote server can later supply the same bytes
(note 09) and be exactly as untrusted as the local `.git` is now.

- *The id format is the caller's.* 40 hexadecimal digits are SHA-1, 64 are
  SHA-256, decided by the length of the base id the reviewer passes. The
  repository's configuration is not read for it. A store of one format never
  returns an object for an id of the other (`TestFormatIsTheCallers`,
  `TestZZReview3_ObjectFormatSwap`). A full id is never looked up as a ref
  name.
- *Every object is hashed and compared with the id it was asked by* before
  it is used. The index, the offsets and the delta chains are therefore
  hints: a lying pack can only make a read fail (`TestDamageIsAnError` flips
  bytes all over a pack and checks that every read is right or an error).
  Replace refs, grafts and promisor remotes do not exist for this reader.
  Alternates are followed (five levels) as further suppliers, verified the
  same. A multi-pack-index is not read: the per-pack indexes it summarizes
  are, and an object only it could find is "missing", which is visible.
- *SHA-1 with collision detection* (`review/gitobj/sha1cd`): the digest
  comes from `crypto/sha1`; every block also gets the "unavoidable bit
  conditions" check of Stevens and Shumow, and a flagged block is recompressed
  with the disturbance vector's message difference, as git's sha1dc does. A
  detected attack makes the object unreadable (`ErrCollision`) and gives a
  file on disk an id that equals nothing. We implemented it rather than add
  a dependency, because fetching a module needs the network and the user's
  consent, which this work did not have; the condition table and check are a
  mechanical port of sha1dc's `ubc_check.c` (MIT, notice kept), verified
  against the C reference on 2^18 inputs and against the definition of the
  disturbance vectors. **Doubt:** no real collision file (shattered-1.pdf)
  was on this machine, so the positive path has never seen a real attack
  block; `SHA1CD_VECTORS=dir go test ./review/gitobj/sha1cd` runs that test
  when the files are supplied. Until then the detection is "ported and
  cross-checked", not "demonstrated". Swapping in `github.com/pjbgf/sha1cd`
  is a ten-line change in `gitobj.Hasher` if the user prefers a known
  implementation. Cost: about 800 MB/s against 3400 for plain SHA-1.
- *Trees are parsed strictly* (`gitobj.ParseTree`): only the modes git
  writes; no empty name, `.`, `..`, slash, or `.git` in any ASCII case; no
  two entries with one name, whatever their types; entries in git's order.
  A base whose root tree fails is refused (`TestZZReview3_DuplicateTreeEntries`).
  **Decided:** names that differ only in case or Unicode normalization are
  accepted. They are distinct to git and exist in real history; rejecting
  them would refuse legitimate bases. On a Mac disk that holds the one file under
  one of the base's two spellings, git compares each entry with it, and one whose
  blob differs is shown as modified (TestNFDBaseBothFormsInBase).
- *Limits end in something visible.* An object over 1 GiB (which also bounds
  every inflation: a compression bomb stops at the declared, checked size), a
  delta chain over 4096, a tree nested over 512 directories or holding over
  8 million files: the read fails with a typed error.

**What a failed read becomes.** The base commit or its root tree missing,
damaged or malformed: `Load` fails (there is nothing to compare with).
Anything below that (a subtree or blob that is missing, as in a shallow or
partial clone, or damaged, oversized, or not handed over in time) is a
`KindUnreadable` change at its path: shown, never reviewable, never covered,
and `Verify` reports `ErrUnverifiable`. Disk paths below a base directory that
could not be listed are not compared (their base is unknown); the directory
is the atom (`TestMissingBaseObjectsAreAtoms`, `TestObjectsAreVerified`,
which before R9 expected a `Load` error).

**Working side: our own walk, which cannot be made to block.** `walk.go`
walks the directory the reviewer named (its repository found by looking for
`.git` upward) and records every entry by the name the directory listing
returns, byte for byte. Only the top-level `.git` is skipped. Files and
directories are opened non-blocking and without following a symlink, and the
type is checked on the open descriptor (`gitobj.OpenRegular`), so a FIFO,
socket or device is never read, not even when swapped in between listing
and open; they are `KindSpecial` atoms. Every listing, file read and object
read also runs under a time limit (`gitobj.Guard`, 20 s) and a timeout is an
unreadable atom. The same safe read is used for every file the ledger opens
for a label (`.git` files, `HEAD`, refs, `.gitignore`, `info/exclude`,
configuration), which is what closes `mkfifo .gitignore` and `mkfifo d/.git`
(`TestZZReview3Oracle_Fifo*`). Files are hashed as a stream; a file over
1 GiB that differs from the base is an unreadable atom carrying its size and
id. The walk retries while the directory changes and otherwise marks the
load Torn, as before.

**No index, no attributes, no conversion.** The bytes on disk are compared
with the bytes of the base. What this removes, on purpose:

- skip-worktree, assume-unchanged, intent-to-add, sparse patterns: a file
  absent from disk is a deletion, an edited one a modification, whatever the
  index says;
- line-ending and `$Id$` conversion, filters, working-tree encodings: a
  `core.autocrlf` checkout shows one `KindEOL` change per converted file
  (bytes differ; that is the truth) instead of a labelled "checkout" change.
  Cost accepted: a real edit in such a file is shown as a whole-file hunk
  with inner edits, not a one-line hunk. `Change.Rule` and `FileChange.Note`
  are never set;
- `core.fileMode`, `core.symlinks`, `core.ignorecase`,
  `core.precomposeunicode`: the mode and name on disk are what is compared.
  A case-only rename is a rename; `KindName` is never produced. A name the base holds in the
  other Unicode form (NFD committed on Linux, NFC as a Mac's git reads the disk), the same
  single-linked object on disk, is the base's file under the base's name: no row unless its
  bytes or mode changed. A name that also differs in case is not folded (as before). The form step runs
  only on darwin, whose disks (APFS, HFS+) fold forms; never on Linux or elsewhere.

This is why review 3's `FileModeFalseWithConversion`,
`SubmoduleFilesInOuterIndex` and `UnreadableIgnoredBaseFile` cannot recur:
they were disagreements between two descriptions of one file, and now there
is one.

**Submodules: a gitlink is an entry like any other.** Its working side is
what is on disk at its path. Nothing there: a deletion. A file or symlink:
a type change. Unreadable: an unreadable atom. An empty directory: a
submodule not checked out, unchanged. A directory with content: its files
are compared with the files of the commit the base records, *if* that commit
and all its trees can be read, verified against the recorded id, from the
repository on disk at that path; otherwise with nothing, so every file is
shown. The pointer shown is the commit that repository's `HEAD` names (read
from its files, checked to be a commit there); if it has none, the gitlink
is shown as deleted and its files as added. The nested store is the agent's
and is believed only as far as hashes reach, like the outer one.

**Labels, read as plain files, never as truth.** Three things the agent can
write still shape the *presentation*: ignore files (which new files are
grouped and labelled "ignored"; our own gitignore matcher, `ignore.go`),
nested `.git` entries (which new files are grouped as a nested repository),
and refs (what a *name* such as `HEAD` resolves to, flagged `Rev.ByName`; a
nested repository's pointer). A path the base holds is never labelled
ignored. A lie there moves a new file between "added" and a counted group;
`Verify` rebuilds the directory from the base and all changes and compares it
with the walk path by path, and the review 3 oracle does the same with its
own reader. **Doubt:** our matcher is not git's; where they differ a label
differs (never a byte).

**Ignore sources are git's (ignore-rules-complete, 2026-11-26; amends R22's
"nothing in .git is read" for labels only).** Until this date the note above
said the global `core.excludesFile` was read; the code never set it: only
`.gitignore` files labelled. Now labels and the search walk
(`changeset.IgnoreRules`, index/workspace) use git's sources and precedence:
`.gitignore` files (deeper first; on a case-insensitive file system any
spelling of the name), then `info/exclude` (common directory), then
`core.excludesFile` (default `$XDG_CONFIG_HOME/git/ignore` or
`~/.config/git/ignore`), matched with `core.ignorecase` (unset is false, as
git; manager's ruling, fix round 1) and `core.precomposeUnicode` on macOS (names composed to NFC).
`ignoresrc.go` reads them as plain files with `gitobj.ReadRegular` (no FIFO
opened, time limit, 4 MiB per excludes file, 1 MiB per config file, 64
config files), runs nothing, and skips what it cannot read with one line,
once: in the review's `ChangeSet.Warnings` and the search's
`Skipped.IgnoreNotes` (part of `Skipped.Short`). An `include.path` with no
value, which git refuses, is noted and the rest read. Config files read: `GIT_CONFIG_GLOBAL` or
(`$XDG_CONFIG_HOME/git/config` then `~/.gitconfig`), the repository's
`config`, `config.worktree` when `extensions.worktreeConfig`; a walk below the top (`Options.Confine`, a
snapshot of a subdirectory) also reads the `.gitignore` files between the
top and it (not followed if a symlink, as git); `include.path`
followed (relative to the including file, 10 deep). Not supported: the
system config, `includeIf`, `~user/` and `%(prefix)/` paths,
`GIT_CONFIG_COUNT`. The matcher's wildmatch follows git's quirks under
`core.ignorecase` (escaped letters and bracket members are not folded; an
unclosed `[` matches nothing). Checked against `git ls-files -o -i
--exclude-standard` on random trees (`TestIgnoreOracle`). Sources are read
when the matcher is built (each Refresh, each Load): no watching.

**The cross-check** (`ChangeSet.CrossCheck`, run by `dtreview verify`) is no
longer git's opinion: it is a second, deliberately simple recount (its own
store, its own walk, "same mode and id or not") compared with the change
set. It runs no program. It does not recount inside submodules; `Verify`
does.

## Why this closes the class and not the cases

Every finding of the three reviews had the form "git, steered by something
the agent wrote, answered a question whose answer the ledger used". The fix
each time removed one answer or one steering wheel. Now the set of questions
put to git is empty, and that is checked mechanically (`TestNoExec`), so a
future edit that reintroduces one fails a test rather than waiting for a
reviewer. What the agent can still influence is enumerable: (a) bytes of
objects, which are hashed; (b) bytes and types on disk, which are the thing
under review and are read without trust in type, size or timing; (c) three
kinds of label files, which the rebuild in `Verify` shows cannot remove a
change. A new attack has to be against hashing, against the walk, or against
our own parsers, not against a configuration surface we do not control.

## Resource bounds (the 200,000-file case)

Budget, measured on this machine (M4 Pro, APFS) with golang/tools plus
200,000 new 60-byte files in 200 directories below a base directory, base
given as a full id: `status` 7.8 s cold and 5.0 s warm (stat cache), `list`
5.8 s, `verify` 15.9 s (it loads twice, for determinism, and recounts);
peak memory 1.2 GB for status and 1.9 GB for verify. Review 3 measured 13 s,
over 100 s and 2 GB. Bounds, each ending in something visible:

- a directory tree absent from the base over 20,000 files or 1 GiB is one
  `KindUnexamined` atom (unchanged policy, now for every new tree, since
  there is no index to say "git would commit this");
- the bytes of changed files held in memory are bounded
  (`Options.LoadBytes`, 2 GiB): past it a changed file is an atom that says
  its content was not loaded;
- more than `Options.MaxNewFiles` (1,000,000) new files examined one by one
  is a refusal naming the limit, not an out-of-memory crash.

**Doubt:** this is "no file content beyond the budget", not "streaming":
one entry per file on disk and per base path is held (about 150 bytes each),
and about 5 KB per new file once it is a change with hunks and ledger atoms.
A hostile tree of a million files dumped into existing directories costs
several GB and minutes before the refusal or the result. Truly streaming
would need the ledger's atoms to be lazy, which changes the API that
`review/reviewdoc` is built on; not done here.

## Policies

**Fingerprints are content hashes.** An atom's fingerprint covers its paths,
kind, modes, bytes, and the blob ids of a change outside the view (which may
carry bytes by id only), plus a hunk's base offset. A mark dies when any byte
of its atoms changes (`TestFingerprintCoversIDs`,
`TestReview2HoleIgnoredDirMarkSurvives`). A unit groups the atoms of one
ignored entry or one nested repository (`FileChange.Grouped`); its id hashes
its atoms' ids, so it changes when any of them does.

**Views count what they collapse.** `view.UnitRow.Count` is the number of
atoms a row stands for, `view.Check` verifies it, and `dtreview list` prints
it for every unit of more than one atom ("31 atoms as one unit ...";
`TestListCountsGroups`). Review 3 found a grouped unit shown as its first
atom alone.

**The stat cache cannot report a false "unchanged".** Unchanged from the
second revision: keyed by (device, inode, size, mode, mtime, ctime) to the
nanosecond, stored only when ctime is more than two seconds older than the
read (`TestStatCacheCannotBeFooled`, `TestStatCacheGrace`). What defeats it:
root, a clock set back, a file system without a real ctime, or an agent that
can write the cache file (which is why it lives with the state).

**Huge trees.** See "Resource bounds". An unexamined tree cannot be marked
reviewed; coverage stays below 100% until the reviewer waives it
(`dtreview waive`), and the waiver is its own counted state. A waiver accepts
whatever the tree holds, then and later: the unit's id names the path, not
content that was never read.

**Objects git cannot store** (FIFOs, sockets, devices, empty directories)
are `KindSpecial` changes, reviewable like any other; a nested repository's
are grouped with it.

## Review state and its threat model

The agent under review can run `dtreview mark`, rewrite refs, write the
object store, and write any file it can reach. So the ledger takes its trust
anchors from the caller:

- **the base id**: pass the full id of a commit the reviewer recorded
  (`dtreview snapshot` writes it into the state directory and prints it); a
  revision name resolves through refs and is flagged. Names are resolved by
  our own reader (`HEAD`, full refs, tags, branches, `~N`, `^`); abbreviated
  ids are not accepted;
- **the state location**: `ledger.StatePath(dir, cs)` and
  `changeset.Options.CacheFile` take a directory from the caller, by default
  outside the repository. The reviewer's client must hold it where the
  reviewed agent cannot write.

A state file records the base tree and the target, and `Restore` refuses a
mismatch. What remains possible with access to the state directory: writing
marks, deleting state, replaying an old state file for the same base and
target. What remains possible without it: nothing that hides a byte, but
denial of service that is visible: damaging objects (unreadable atoms, or a
refused base), keeping the tree changing (Torn), huge new trees (waiver or
refusal). Signing marks is left out by design here.

`Snapshot` writes its objects and its ref as files. `DefaultBase` computes
the merge-base by walking commits with the same reader (bounded at 200,000
commits); it is a convenience through refs and is flagged as such.

## Exported API changes in this revision

- `changeset.Options`: new fields `LoadBytes`, `MaxNewFiles`; new constants
  `DefaultLoadBytes`, `DefaultMaxNewFiles`.
- `view.UnitRow`: new field `Count`, which `view.Check` requires to equal
  the unit's atoms.
- Behaviour behind unchanged signatures: `Load` returns `KindUnreadable`
  changes where it returned errors for missing or damaged blobs and
  subtrees; `KindName`, `Change.Rule` and `FileChange.Note` are never set;
  `KindWorktree` no longer appears for line endings, file modes or absent
  files, only for files outside the view; a file absent under skip-worktree
  is `Deleted`; revision names that only `git rev-parse` understood
  (abbreviated ids, `@{...}`, `:path`) are refused; `CrossCheck` recounts
  without git and its error text changed; `Excluded` rules come from our
  matcher.
- New package `review/gitobj` (and `review/gitobj/sha1cd`).

## Not attacked yet, and what we think of each

Pack tricks, alternates, shallow and partial clones, deep trees, hostile
names: covered by hashing, strict parsing and limits as above, with tests.
**Doubts**, for the next reviewer:

- *Walk races.* Intermediate path elements are not opened relative to a
  directory descriptor: an agent that swaps a parent directory for a symlink
  during the walk can make the walk read files outside the tree. The final
  re-listing and re-stat then differ (Torn), so nothing is accepted, but we
  did read foreign files. `os.Root` would close it.
- *Mounts.* A mount point inside the tree is walked like a directory; a dead
  network mount is bounded only by the 20 s guard per call, and each timed-out
  call leaks a goroutine. Not tested (ruling R10).
- *Threshold splitting.* Many new trees just under 20,000 files are all
  examined; `MaxNewFiles` is the only bound.
- *Waiver reuse* and *replayed state* are as described above: by design, with
  the state directory as the boundary.
- *`review/view` beyond file order* does not exist yet; the count rule is
  enforced by `view.Check` for whatever is added.
- *The oracle's reach.* The review 3 oracle agrees with us on what a readable
  submodule is because both read all of the recorded commit's trees; a
  submodule store missing only blobs is expanded by us and not by the oracle.

## Other decisions (unchanged)

**Renames and copies** are detected here, by whole-line byte similarity, 50%
and 70%, exact first, empty files never paired. **Copies are additions.**
**EOL and BOM meta changes** are narrow. **Reverted** is refused until
reverting exists. **Concurrent writers** take an flock-based lock.
**Carry-over**: a unit keeps its state iff its fingerprint is unchanged.
**The state file** is indented JSON plus a SHA-256 line, versioned, written
atomically.

## Tests

- `zz_review3_*_test.go`: the third review's tests and its independent
  oracle (240 random hostile repositories, two real ones), unmodified.
- `TestNoExec`: no path to `os/exec` or a process-starting system call.
- `review/gitobj`: every object of a repository read loose, packed, through
  index version 1, a linked worktree and an alternate, compared with git;
  damage, bombs, FIFOs, chain limits, strict trees.
- `TestAdversary`, `TestGeneratedRepositories`, `review2_test.go`: kept.
  Changed with R9, each with a comment at the place: assertions about
  skip-worktree labels, the "checkout" rule, filter notes and `KindName`
  (now: deletion, `KindEOL`, nothing, rename); `TestObjectsAreVerified` and
  `TestTruncatedObjectFailsLoudly` (an unreadable atom, not a `Load` error);
  the generator stores what is on disk (no eol attributes) and has a
  `DiskTree` model for renames and absences that only the directory has.
  Removed: `convert.go` and `TestConvertMatchesGit` (nothing is converted).
- `go run ./review/mutate`: removes each defence in turn and reports whether
  a test notices. The list was rewritten for the new defences (the git
  hardening mutants have nothing left to mutate). Result of this revision:
  38 mutants, 37 killed, 1 survivor listed as redundant ("id format of the
  wrong length accepted": the object found is hashed with the store's own
  format and fails as corrupt). Not mutated, because no test here can kill
  it: turning SHA-1 collision detection off (see the doubt above).

# After review 4 (ruling R16): status of this revision

Review 4 broke the claim again, without git. This revision was cut short by
a budget ruling; what follows is exact about what is closed and what is not.

**Closed**

1. *The base commit's message was believed* (`kaagaz-extra-tree:` trailer).
   Class: content of an object read as an instruction. Now the base is a
   tree: `Load` reads nothing from a commit message. The extra tree of a
   snapshot is returned by `TakeSnapshot` (`Snap.Extra`) and comes back only
   through `Options.BaseExtra`, which `dtreview` keeps in its state directory
   next to the commit id and passes only when the base is that commit.
   `Snapshot` no longer writes the trailer. Honest limit for local mode: the
   state directory is on the reviewed machine; an agent that can write it
   can name an extra tree (and can write marks anyway). `status` and `verify`
   now name the changed paths, not only counts. Not done: the property test
   with a hostile-content generator ("no content of any file or object
   removes an atom"). The remaining places where repository bytes steer
   presentation are ignore files, nested `.git` entries and refs for names,
   as listed above; none was re-audited in this round.
2. *The stat cache gave a false "unchanged"* (mmap on APFS). Class: stat data
   taken as evidence of sameness. The cache is gone; every load hashes every
   file. `Options.CacheFile` is ignored. Limit that remains: the walk's
   stability check (stat before and after a read, and the final re-stat)
   still uses stat data to decide "not torn"; a mapped store during the walk
   is seen only if it lands before the file is hashed. The 200,000-file
   timings were **not re-measured** in this round; without the cache a warm
   load costs what a cold one did (7.8 s there).
3. *Silent hangs.* Class: loops over agent-written data without a global
   bound. `gitobj.Budget` is the one deadline (10 minutes by default) and
   work budget of a load; object reads, inflation, tree entries, directory
   listings, file hashing and ignore matching draw on it, and every guarded
   call is cut at the budget's deadline, not 20 s each. Exhaustion adds a
   `KindUnreadable` change at `changeset.BudgetPath`. The ignore matcher
   remembers failed (pattern, name) positions, so it is O(len(pattern) x
   len(name)), with pattern lines over 1024 bytes dropped and its own step
   limit. Tree listing remembers subtrees that hold no file, so the 2^depth
   bomb costs depth visits; a nested repository's summary reads at most
   50,000 entries. A chain of reference deltas now counts the bytes it
   holds across levels. Not done: the test that inspects every exported
   entry point for a budget or context; a non-zero exit on exhaustion for
   `status` and `list` (see 5).

**Partly closed**

4. *Terminal escapes.* Pack names are quoted inside gitobj errors and the
   base line is escaped where it is built, which is what the two tests
   exercise. Not done: one printing function enforced by a distinct type
   for untrusted text, `quote()` for C1 and bidi characters, and the test
   that no fmt verb in `cmd/dtreview` prints such a string raw.

**Open (not started)**

5. Exit codes: `status` and `list` still exit 0 with unreadable atoms
   (`TestZZReview4_StatusAndListExitZeroWithUnexaminedAtoms` fails).
6. `show` re-reads with `os.ReadFile` (`TestZZReview4_ShowRereadBlocksOnFifo`
   fails); `cmd/dtreview` and `review/ledger` still call `os.ReadFile`
   directly for state files.
7. `mark` accepts a short prefix of a unit never shown; a NUL byte makes a
   diff opaque in `show`. The line in `status` saying that the top-level
   `.git` (hooks, config) is outside the claim is not printed yet.

**Next, in order:** 5 (one function deciding the exit status from the
ledger, used by every command), 6 (route every read through
`gitobj.ReadRegular` and add the source test), 4 (typed untrusted text), the
two inspection tests of 3, the property test of 1, then 7, then the mutation
run, whose list was only adjusted (cache mutants removed), not rerun.

**Exported API changes in this round:** `changeset.Options.BaseExtra`,
`MaxTime`, `MaxWork`; `changeset.TakeSnapshot`, `changeset.Snap`,
`changeset.BudgetPath`; `Options.CacheFile` ignored; `Load` no longer reads
a snapshot's extra tree from the commit (pass `BaseExtra`). `gitobj`: new
`Budget`, `NewBudget`, `ErrBudget`, `Store.Budget`; a `*Budget` is now the
first parameter of `ReadRegular`, `GitDirAt`, `OpenRepo`, and a parameter of
`NewStore`; `Guard` is a method of `Budget`; `DirSupplier` is a struct.

# Review-4 fix round, second part: items 4, 5, 6 and part of 7 above

All five tests of `cmd/dtreview/zz_review4_cli_test.go` pass, unchanged.

**Closed**

- *5, exit codes.* One definition, `unexamined(ledger)` in `cmd/dtreview`:
  a torn load, every `KindUnreadable` atom (the budget atom included), every
  `KindUnexamined` atom, waived or not. Every command that loads (status,
  list, show, ignored, mark, waive, verify) exits 1 when it is not empty
  and names what on stderr; `show` adds a file it could not read again, and
  then does not record the unit as seen. `snapshot` now fails when its
  budget was used up (it used to record a partial tree with exit 0).
  Test: `TestEveryCommandExitsNonZeroWhenNotEverythingWasExamined`.
- *6, blocking reads.* Every file read on the truth path goes through
  `gitobj.ReadRegular` (non-blocking open, no symlink at the name, fstat
  check, deadline): `show`'s re-read, the state file (`ledger.ReadState`,
  `WriteState`'s check, new `ledger.ReadFile`), the session record and
  `last-head`. Writes of the session record and `last-head` go through
  `ledger.WriteFileAtomic` (temp + rename: a FIFO at the name is replaced,
  never opened). The flock lock file opens with `O_NONBLOCK|O_NOFOLLOW`
  and an fstat check; the state directory sync uses `gitobj.OpenDir`;
  `DirSupplier.List` checks it opened a directory. The unused
  `changeset.objectsDir` (an `os.ReadFile` of `commondir`) is gone. Tests:
  `TestNoBlockingOpenOnTheTruthPath` (source: no `os.ReadFile`, `Open`,
  `OpenFile`, `WriteFile`, `Create`, `ReadDir` in changeset, ledger,
  gitobj, view or cmd/dtreview outside a listed set of non-blocking or
  `O_EXCL` sites), `TestStateFilesAreNotOpenedBlocking`,
  `TestStateReadsRefuseFIFOs`. Both behaviour tests were checked to fail
  (not hang) with the old `os.ReadFile` put back.
- *4, typed untrusted text.* `cmd/dtreview` prints only values of type
  `text`, numbers, enumerations and byte arrays; `esc` is the one function
  that makes a `text` from a string, and only `esc`, `escLines`, `tf`,
  `join`, `hexOf`, `bar`, `clip` may convert to `text`. `TestOnePrinter`
  type-checks the package and enforces this for every fmt call, `tf`,
  writes to writers and `os.Stdout`/`os.Stderr`; `TestOnePrinterCatches`
  plants ten violations and requires each to be found. Errors are escaped
  line by line where printed. `run` also wraps stdout and stderr in
  `safeWriter`, which escapes any control, C1, bidi or invisible character
  and invalid UTF-8 that still arrives (flag messages). `changeset.quote`
  now quotes anything `strconv.IsPrint` refuses (C1, bidi, format
  characters), not only C0 and DEL.
- *7, mark prefixes.* `ledger.LookupMark`: `mark` and `waive` take at
  least as many hex digits as `list` prints, and `ShortIDs` prints at least
  `MarkPrefix` = 16 (64 bits; an agent can grind content to match an 8-digit
  prefix in seconds, not a 16-digit one). Ambiguous prefixes and non-hex
  input are refused. `show` still takes 4 digits (it only reads and prints
  the full id). `status` now prints the line that the top-level `.git` is
  outside the claim.

**Doubts, for the next reviewer**

- Waived unexamined trees keep the exit status at 1 forever: strict reading
  of R16 ("examined"), but a script cannot gate on a review that waived
  something. If that is wrong, the change is one line in `unexamined`.
- `mark` and `waive` write the marks and then exit 1 when something else is
  unexamined; a script reading only the status may think the mark failed.
- The type rule trusts the `String` methods of our enumerations and treats
  any integer-kinded named type as safe; `%s` on a byte array would print it
  raw (no verb analysis; only `%x` is used today).
- `safeWriter` assumes a rune is not split across two `Write` calls (true
  for fmt); on its fallback path it also doubles backslashes already
  escaped.
- Still open from 7: a NUL byte makes a diff opaque in `show` (binary is
  shown as size and hash). Still open from 3 and 1: the budget inspection
  test and the hostile-content property test. `review/reviewdoc/filestore.go`
  still uses `os.ReadFile` (package outside this round's scope).
- `snapshot` still exits 0 when it leaves a too-large tree unrecorded (it
  shows as a change against the snapshot later, so nothing hides).
- The 200,000-file timings and the mutation run were not redone.

**Exported API changes:** `ledger.LookupMark`, `ledger.MarkPrefix`,
`ledger.ReadFile`, `ledger.MaxStateBytes`, `ledger.WriteFileAtomic`;
`ShortIDs` prints at least 16 digits (was 8).

# Ruling R22: the truth path compares content manifests

Five reviews broke "always correct" because the promise was stated over git
structures (trees, gitlinks, refs, the index's view). R22 restates it over
content, and this revision rebuilds the truth path to match. **Where the
sections above describe gitlinks as entries, a view beside the disk,
`KindWorktree`, `Options.BaseExtra`, snapshot commits, `DefaultBase`,
16-digit mark prefixes or 128-bit ids, they are superseded by this one.**

**One comparison.** A manifest (`changeset/manifest.go`) lists every path
with its type (file, symlink, `.git` unit, special, empty directory, not
examined, unreadable, changed during scan), mode, size and full SHA-256, and
has a hash of its own. The working side is a manifest from our walk; the
base is a manifest from one of two sources; `finish` in `load.go` diffs the
two and builds the change set, with bytes only where hunks are shown. There
is no second tree beside the directory: `view.go`, `extra.go`, the snapshot
commit writer, `DefaultBase`/merge-base and the stat-based "stable" check
are deleted. `Verify` rebuilds the target from the base and the changes and
checks, against both manifests, that every differing path is mentioned and
nothing else; `CrossCheck` recounts the disk with a separate simple walk.

**Two base sources, named on the first output line of every command.**

- *(A) session snapshot* (`dtreview snapshot`, `changeset.TakeSnapshot`):
  the manifest of the whole tree plus every file up to `HugeBytes` stored by
  SHA-256 in a state directory the caller names, refused if it is inside the
  tree. Every read of it is verified by hash. Against it the claim is
  complete for an honest, careless agent (R25; the hostile-agent promise of
  R22.2 was deleted with RISK row 8, see the end of this file).
- *(B) a commit read from the repository* (`-base`, `changeset.Load`): every
  blob is read with `review/gitobj`, verified against its id, and hashed with
  SHA-256 into a manifest. **(B) is not hostile-proof**: an agent that can
  write the object store and refs decides what a name resolves to, and what a
  commit id it prepared holds. The claim is "complete as far as this
  repository's object store is honest", and neither wording nor exit status
  claims more. Refs are never a default: without a snapshot or `-base`
  every command refuses (exit 2).

**Nested repositories and submodules are directories of files.** Every name
`.git` (any ASCII case) below the top is one opaque unit, hashed whole in
(A) (`walker.metaSum`), never parsed, never a reason to stop, skip or
redirect the walk; its siblings are walked as files. In (B) a gitlink's
files are read from the first store that holds the recorded commit (the
submodule's own `.git` *directory*, or the superproject's
`modules/<path>`; a `.git` file is not followed); if none does, the
directory is one unreadable atom. A `.git` unit at a gitlink the base
records is listed as outside (B)'s claim (`ChangeSet.Unclaimed`, printed by
status and list); anywhere else it is an added atom. The top's own `.git` is
outside every claim, as before, and said so.

**Read once, check after.** Each file is read once into the hasher and, when
small enough to be shown, into memory (`walker.hashFile`). After the walk
every directory is listed again and every entry checked again: lstat data
(type, size, ctime, inode) and a second hash. Any difference makes the path
a "changed during scan" atom (`KindUnreadable`, Detail "changed during
scan", `ChangeSet.Torn`): unmarkable, exit 1. Stat never decides equality.
The walk is repeated up to three times while anything changed. The review 5
mmap test (payload moved between two files mid-walk, no stat change) is
caught by the second hash.

**Identity is full SHA-256.** Atom and unit ids are 32 bytes; `mark` and
`waive` take only the full 64-digit id (`ledger.LookupMark`), `list` prints
it; `show` still takes a prefix (it only reads). State files are keyed by
the base manifest's hash and a full SHA-256 target key
(`marks-<manifest>-<target>.json`, format version 2). State from before R22
(`state-*.json`, version 1) is refused with `ledger.ErrOldState`, never
migrated.

**Bounds.** One `gitobj.Budget` per load, as R16. New: a reference delta
whose base id is already being resolved fails at once, and an id whose
resolution failed fails again at once (`gitobj.readState`), so the review 5
pair of self-delta packs costs linear work; tree listing remembers failed
trees per id and reports each directory holding one (review 5's second
directory with the same missing tree); `.git` units are hashed under the
budget and `maxMetaEntries`.

**Tests.** Review 5's eleven tests pass unchanged; `units()` in
`cmd/dtreview/main_test.go` now returns the ids of a list that exits 1
(printed, not all examined), which one of them needs. Earlier reviewers'
tests rewritten for R22 are listed in the commit and in RULINGS R22; the
review 3 oracle now expands submodules into files (from the same stores we
use, a linked worktree's common directory included) and counts `.git`
units as one atom. `TestPropertyNoUnshownChangeAtExitZero` builds random
trees, takes a snapshot, mutates before and during the walk (same-size
writes, deletions, planted `.git` directories and files, symlinks, NFD/NFC
spellings, FIFOs, a payload flipped and restored) and checks that every
load that would exit 0 recorded exactly the disk as counted by a separate
walk; disabling the recheck makes it fail.

**Doubts, for the next reviewer.**

- (B) reads every base blob each load (no cache). Not re-measured on large
  trees; a snapshot doubles disk use for files up to `HugeBytes`.
- The snapshot's state directory is on the reviewed machine by default;
  (A) is only as strong as the agent's inability to write it (R13's open
  question stands).
- Ignore labels come from git's sources (the tree's `.gitignore` files,
  `info/exclude`, `core.excludesFile`); they group added files and can move
  one between "added" and a shown, counted group.
- The walk opens paths by name (no `os.Root`); a parent swapped for a
  symlink mid-walk is caught only by the recheck's inode comparison of
  directories.
- In (B), a submodule not checked out, or one whose store lacks its commit,
  is an unreadable atom: honest, and noisy for fresh clones without
  `--recurse-submodules`.
- A `.git` unit's content is accepted, not shown, when its atom is marked.

# Ruling R23: the gaps review 6 found in R22

Review 6 attacked R22's two claims and found nine places where the code said
less or more than R22. Each is closed by a rule held in one place, not by a
case.

**One function decides where state may live.** `changeset.StateOutside`
(`place.go`) resolves both paths as the system does (`RealPath`: made
absolute without cleaning, symlinks followed, `..` taken from the directory
reached) and compares them by name and then by file identity at every level
(`os.SameFile`), so `/tmp` vs `/private/tmp`, another case on APFS, and
`link/../x` cannot pass. The state directory may be neither inside the tree
nor hold it. It is used by `TakeSnapshot`, `LoadSnapshot` (again, on every
load), `dtreview`'s `-state` and default state directories for both
sources, and the editor's state directory; callers use the resolved path it
returns. It guards against naming a place the agent writes by accident; it
cannot make a directory the agent can write by other means safe.

**Permission bits.** (Removed with the session snapshot store in R117 B; see
"R117 B: session snapshot store removed" below.) Originally, against a snapshot
every file recorded its full bits (`MEntry.Perm`, `PermAtom`, `addPermChange`).
Because git commits record only the executable bit, permission changes other
than the exec bit are not shown (`notes/KNOWN-LIMITS.md`), and the snapshot
manifest serialization and permission-bit code were deleted.

**The top's `.git`.** Under a repository base (the only base since R117 B) it
stays outside the claim and changes inside it (hooks, config) are not shown
(`notes/KNOWN-LIMITS.md`; to be narrowed in R117 B piece 3).

**One place for the claim.** `session.claim` in `cmd/dtreview` builds the
base line, the target line and the "outside the claim" lines; `head` prints
them first for every command (`verify`, `ignored`, `show`, `mark`, `waive`
included). A name resolved through refs is said on the base line and on the
target line (`-target main`). Under (B) the outside lines name the top's
`.git` and any `Unclaimed` units.

**Unit ids are content.** A `.git` unit is hashed whatever the base, so its
atom's `NewOID`, and so its unit id, change with its content. Since ruling
B-a (2026-11-21) it is repository internals, not reviewed content: named,
never marked, not counted, and it does not make a command exit 1 (the
former "accept it by marking it" path and `ChangeSet.Uncompared` are gone).

**The editor.** `ui.OpenLoop` with no `Base` takes (or, after a restart,
reopens) a session snapshot in its state directory and loads against it;
refs are never its default. The review pane's first line names the base and
its source; "proved complete" is said only against the snapshot, and with a
repository base the title says "complete as far as the repository is
honest". (The title bar has room only for coverage, so the source is the
pane's first line.)

**(B) is not hostile-proof.** Restated in `cmd/dtreview/README.md`, which
is rewritten for R22/R23 (no refs default, full ids only, the snapshot is a
manifest in the state directory, not a commit).

**Earlier tests changed, and why.** `property_test.go`'s disk oracle now
counts every directory and the top's `.git` and checks the bits (it reads
more than before); `gen_test.go` allows the top's `.git` atom against a
snapshot (git wrote it between rounds); `TestCommittedWorkIsReviewed` marks
the f1.go hunk by position after the `.git` unit, which is now listed first.
No zz test was changed.

**Doubts.**

- "Ordinary" bits are 0644/0755: under umask 002 every new file and
  directory gets a bits atom (noise, not a hole).
- Hashing every `.git` under (B) costs a walk of nested repositories' objects
  on each load (bounded by the budget); under (A) the top's `.git` too, and
  each commit the reviewer makes is an atom.
- The editor reuses the snapshot in its state directory across restarts; a
  stale one shows everything since it was taken. Starting a new session
  means removing `snapshot/session` there.
- The top directory's own bits are not recorded.

# Stable means not written (R22.5, the ABA fix)

A full `go test -race ./...` once failed `TestConcurrentWriter` with an untorn
load that showed `f07` empty between `f06` at version 15 and `f08` at 14.
The suspected cause was an ABA: read in a truncate window, rechecked in a
later one, equal (empty) content. It was not, for files: the recheck already
compared the lstat, ctime in nanoseconds, with the fstat taken at the read,
and on APFS every truncate gets a distinct ctime (20,000 of 20,000
measured); `TestABAEmptyAtReadAndAtRecheck` passes on the old code. A
writer stalled between `open(O_TRUNC)` and `write` for the whole load (a
descheduled goroutine under a loaded machine) reproduces the exact output
with the fixed code too: the tree did hold `f07` empty, and the load showed
it truly. `TestConcurrentWriter`'s oracle counted that truncate window as a
state that never existed. Ruled (front): its oracle (`writerStateExisted`)
records an empty file as such, not as 0, and accepts at most one, only
where the versions step from v to v-1 (or at either end, the rest at one
version); every other check is as strict as before.
`TestWriterStalledAfterTruncate` holds the truncate open for a whole load
and asserts the load is untorn and shows exactly that state;
`TestWriterStateOracle` pins what the oracle accepts and rejects.

The class the suspicion named was real elsewhere: three places decided
stability by equal content. Now one rule holds everywhere: **a path is
stable only on evidence that nothing wrote it between its first read and its
recheck; equal content is never that evidence.** The evidence is the stat
(device, inode, type and bits, size, mtime and ctime in ns), equal at every
moment it is taken; any difference is "changed during scan".

- Files (`hashFile`): fstat of the descriptor before and after the read;
  the recheck's lstat and its second read's two fstats all equal the first.
  The second hash stays (a shared mapping writes without a stat change).
- Symlinks: lstat before and after `readlink`, at the read and the recheck.
- Directories (`listDirStable`): fstat of the open directory before and
  after the listing, and again at the relisting. Same names with other times
  (an entry created and removed, a rename over another) make the directory
  one atom; for the top, the atom `TopPath` (".").
  Before, equal names passed.
- `.git` units: every entry's stat, each stable across its own read, is
  hashed into a stamp kept beside the unit's content hash; the recheck needs
  both equal. Before, only the content hash (a unit written and written
  back passed).
- Snapshots go through the same walker, so a snapshot taken during any of
  these writes is refused.

Since every directory is listed before any file is read, and every recheck
comes after every read, all the stable intervals share the moment the first
pass ends: an untorn walk is the tree as it was at that moment.

Tests (`aba_test.go`, seams `testHookAfterOpen`, `testHookBeforeRecheck`):
file empty at read and at recheck; a write-back between fstat and read
(caught by the read itself); a `.git` file written back; an entry created
and removed in a subdirectory and in the top; snapshots refused for a file
and a `.git` write-back. With the new checks disabled, four of the five fail.
`TestConcurrentWriter` -count=200 -race while `go test -race ./view/...`
runs: 200 of 200 pass, 1993 of 2000 loads during writes torn.

Doubt: a directory written by anything during a load (an editor's temp file)
now tears the load, where before only a changed listing did. That is the
rule, not noise: what the directory held in between is unknown.

# Fix round after review 1c (2026-11-20): one rule for what is unsafe to show

The escapers kept their own lists of invisible runes, and each list had gaps (Hangul fillers,
the combining grapheme joiner, unassigned tags and variation selectors in `display.Safe`; most
format characters and the soft hyphen in dtdiff; slash look-alikes everywhere). Now
`internal/display.Unsafe`/`UnsafeAfter` is the one rule, derived from Unicode properties (Cc,
Cf, Co, Cs, Cn, Zl, Zp, Other_Default_Ignorable_Code_Point, Variation_Selector), plus the
look-alikes of `/` and `\` and a combining mark directly after either. Every escaper uses it
and keeps only its own format and its own extras:

- `reviewdoc.visible`: the rule, plus every space but U+0020 and the blank braille pattern
  (marks are on bytes); `encode` also escapes a mark on a separator. Mutants N04 and R05 now
  point at the new lines.
- `changeset.quote`: quotes with `%+q` (ASCII) when the rule finds anything, since `%q` keeps
  printable look-alikes and fillers raw.
- `cmd/dtreview` `escape` and `safeWriter`, `cmd/dtdiff` `printer.escape` (which tracks the
  previous rune across a line's highlighted segments).
- `review/claim` holds its lines together whatever escaper a caller passes (`oneLine`: a word
  whose escaped form still breaks a line is escaped from its Go quoted form).

Each package has a test over every code point that its escaper leaves no `Unsafe` rune raw
(`TestEscapeFollowsTheDisplayRule`, `TestEncodeFollowsTheDisplayRule`); `internal/display`'s
`TestUnsafeIsTheRule` checks the rule against the tables.

Doubt: the slash look-alike list is taken from UTS #39 confusables by hand, leaving out
letters and ideographs (katakana NO, CJK U+4E3F) that are ordinary writing; a script-aware
check in path context would catch those too. Doubt: "unassigned" is as of this Go's Unicode
tables, so characters newer than them are escaped until Go catches up.

# Claim review 2 fix: escape once, short form never says more (R16, R22, R25)

- *Escape once, at one known boundary* (`cmd/dtreview/term.go`, its `text` doc). A raw
  string becomes `text` through `esc`; an error carries raw strings and is escaped once where
  it is printed, so `TestOnePrinter` refuses a `text` argument to `fmt.Errorf`/`errors.New`
  (the `-session-base` error was escaped twice). Text that `review/reviewdoc` already encoded
  (`Line.Text`, `Header.Title`, `Reason.Evidence`, `Reason.String`) is never passed to `esc`
  (the checker refuses it); a reason is shown through `docReason`, which takes reviewdoc's
  type. Words shared with another package are built over the caller's escaper:
  `reviewdoc.WorkspaceLines[T](facts, word, prose)` like `claim.LongForm`, so a path is spelled
  one way in all of `dtreview status` (status titles now come from the raw paths via `esc`).
- *Short form says less, never more* (`review/claim`). Each source's promise and its
  conditions are stated once (`terms`); `Short` says the promise with every condition
  ("complete against a hostile agent while it cannot write the state directory") and
  `LongForm` says the conditions in the same words. `TestShortFormsKeepEveryCondition`: every
  short form (`Short`, `Verdict`) that names an adversary carries every condition.
- **Doubt:** reasons still show in reviewdoc's spelling (`\u{202E}`, unpadded, quoted) while
  paths elsewhere are `\u{202e}`; escaped once, but two spellings remain until reviewdoc's
  reasons keep raw evidence and are encoded at their printer.
- **Doubt:** `Verdict` ("proved complete") passes the rule only because it names no
  adversary; the ui shows it next to `Short`, which carries the condition.

# Tests count work, not wall-clock time (2026-11-20, stream B)

Piyush's rule: no test asserts a wall-clock time. Converted here:

- **diffcore `TestLinearScaling`** (flaked: "2x input took 4.94x the time"
  under load). It now counts: the steps the pipeline reports through
  `testHookWork` (budget `spent` plus `tally`, the line comparisons of the
  mandatory passes `restoreExact` and `trimEdges`, which run regardless of
  the budget and are not charged against it), `testing.AllocsPerRun`, and
  allocated bytes. Each must grow at most 2.5x for 2x input; the numbers are
  deterministic (steps are identical with and without `-race`). The old
  inputs give 2.00-2.32x; a quadratic stage gives about 4x.
  **Doubt:** a stage that neither charges the budget nor allocates (a pure
  CPU loop) is invisible to this test; a new stage that loops over lines must
  `spend` or `tally`. `Verify` is not counted (it is exported and runs
  outside the budget); its linearity rests on its code.
- **gitobj `TestDamageIsAnError` / `TestSafeOpen`** (FIFO "refused within
  5 s"). A blocking open would end only when `Guard` gives up after
  `IOTimeout` (20 s) with `ErrTimeout`; the tests now require the refusal to
  be `ErrNotRegular` and never `ErrTimeout`. Removing `O_NONBLOCK` fails
  `TestSafeOpen`. `Read` wraps the cause as text (`%w: %v` on ErrCorrupt), so
  that test matches the cause's text.
- **changeset `TestTruncatedObjectFailsLoudly`** ("not after 10 s"): the
  Unreadable detail must name `ErrCorrupt` (the reader found the short
  content) and not `ErrTimeout` or `ErrBudget` (it gave up waiting).

Not converted: timer-based hang guards (`select` on `time.After`,
`context.WithTimeout` around a wait) that only bound how long a test waits
for something that must happen; they assert no latency. Reviewer tests
(`zz_*`) that time things are left as they are and listed in the report.

# What runs under -short (2026-11-20, stream B, ruling R30)

`scripts/check fast` is `go test -short`. Before this, the helpers that build
git repositories (`repo`/`newSimple` in cmd/dtreview, `needGit`/`newRepoT` in
changeset, `needGit` in ledger, `generated` in view) skipped under -short, so
34 of 47 dtreview tests and most of changeset left with "ok"; dtreview's
"could not be examined" exit status changed from 1 to 0 stayed green. Now
the helpers skip only when git is missing, small repositories run always
(tens of milliseconds), and each test that stays out of -short says why in
its own skip. Every promise has a -short test: exit statuses
(`TestEveryCommandExitsNonZeroWhenNotEverythingWasExamined`,
`TestVerifyFailsOnUnreadable`, `TestCorruptStateIsNotTrusted`, now on a small
repository), claim wording (`TestR23EveryCommandOpensWithTheClaim`), nothing
dropped (`TestPropertyNoUnshownChangeAtExitZero`, `TestLedgerInvariants` one
seed, view `TestFileOrderComplete` one seed).

**Mutation, by hand, under -short:** `return 1` to `return 0` in `cli.exit`'s
incomplete case fails `TestEveryCommandExitsNonZeroWhenNotEverythingWasExamined`
and `TestZZReview4_StatusAndListExitZeroWithUnexaminedAtoms`; the same in
`verify`'s `if failed` fails `TestVerifyFailsOnUnreadable` and the former.

Kept out of -short, one line each:

- dtreview `TestWorkflow`, `TestShowEveryAtom` (via `repo`): a generated
  repository with every kind of edit, 4-6 s each; the small-repository tests
  cover the commands and exit statuses.
- dtreview `TestConcurrentProcesses`: builds the binary and races processes.
- changeset `TestGeneratedRepositories`: randomized soak, about 20 s a seed.
- changeset `TestAdversary`: one seed under -short (six in full); the named
  hostile-repository tests cover each attack alone.
- changeset `TestPerformance500Files`, `TestPerformanceLargeFile`: sizes and
  timings; `TestReferenceRepositories`: copies reference checkouts;
  `TestThisRepository`: walks this repository's history; `TestZZReview3Oracle_Random`:
  randomized oracle soak.
- changeset `TestReview2Scenarios` runs its scenarios in parallel; the
  package's `TestMain` sets `GIT_CONFIG_GLOBAL`/`GIT_CONFIG_NOSYSTEM` once so
  `newRepoT` needs no `t.Setenv`.
- diffcore `TestLarge` (10 MB and 1M-line inputs), `TestLinearScaling`
  (scaling counts on large inputs); `TestGitDifferential` runs 40 files
  under -short, 400 and the refs/ corpus in full.
- gitobj `TestReadMatchesGit`: differential against git over two fixtures,
  about 12 s.
- ledger `TestCarryOver` (three edit rounds on generated repositories),
  `TestPartitionDetectsDamage` (a generated repository; the partition is
  checked by `TestLedgerInvariants` under -short), `TestStateCorruption`
  (randomized). `TestTransitions` and `TestTornNotDone` moved to a small
  repository and run always.
- view `TestCheckDetectsDamage`: a second generated repository.

# A path that goes away mid-walk is a change, not unreadable (2026-11-20, stream B)

Found by the loop gate (a real ACP agent run): right after a commit git
runs its background clean-up (auto gc, pack-refs, prune), which removes and
renames files under `.git`. Opening the session then failed with "the tree
kept changing (.git)", and the review later showed `.git` **unreadable** and
NOT PROVED COMPLETE. Two causes in `changeset/walk.go`:

1. Every read point treated "the path is gone" as unreadable except the one
   lstat in the pass. A file under `.git` listed and then removed before its
   open gave ENOENT from `hashFile`, and `metaEntry` called the whole unit
   unreadable; the same for a directory of the tree removed between its
   parent's listing and its own, a directory replaced by a file
   (`ErrNotRegular` from `OpenDir`), and a parent replaced by a file
   (ENOTDIR). An unreadable unit is not retried and a snapshot records it,
   so a snapshot could even be taken with `.git` unreadable.
2. The walk gave up after 3 passes with no pause between them: a few
   milliseconds on a small tree, against a clean-up that lasts seconds.

**Class rule** (`goneOrReplaced`): an error from opening, listing or reading
an object, when the error is ENOENT or ENOTDIR or the object at that path is
no longer the one listed (lstat: device, inode, type), means the tree changed
during the scan: a scan-changed atom (for a `.git` unit, the whole unit), and
the walk reads again. It is applied at every read point: the pass's
directories and files, every entry inside a `.git` unit (the top's and nested
ones alike), and the recheck already made any error there a change.
Unreadable is kept for an object that is still the one listed and still
cannot be read (permissions, I/O); `TestUnreadableStaysUnreadable` pins that.

**Bound** (R16, R22.6): at most `maxScans` = 8 passes, counted, never a
clock. Before pass n (n >= 2) the walk pauses 50 ms << (n-2): 50, 100, ...,
3200 ms, 6.35 s of pauses in all, ended at once by the context. The pauses
only space the passes out so a settling repository can settle; whether to
stop is decided by the count (and, as before, by the load's work and time
budget, which every pass spends from). R23 holds unchanged: the result is
taken only from a pass whose every stat is equal from its read to its
recheck; nothing in the final pass is accepted on fewer checks.

What the user sees while it settles: the snapshot (`dtreview snapshot`, the
session open in `ui.sessionSnapshot`) and the review load simply take
longer, up to the pauses above plus eight reads; nothing is printed while it
retries. If the tree is still changing after the eighth pass, a snapshot is
refused with the existing message naming the paths ("kept changing ... Take
it again when the agent pauses"), and a review load is Torn with
changed-during-scan atoms for what still changed (never "unreadable"), so it
is not proved complete and says why.

Tests (`changeset/vanish_test.go`, seams `testHookBeforeOpen`,
`testHookPass`, `scanWait`): every path kind (file and directory of the
tree, file and directory in the top `.git` and a nested one) times every way
to go away (removed, renamed away, replaced by the other type, a directory
above replaced by a file) gives one scan-changed atom and nothing
unreadable in one pass, and a snapshot then succeeds in two passes; with the
rule removed 24 of them fail (and the snapshot is taken with `.git`
unreadable). `TestRepeatBound` counts passes and the pauses asked for: a
`.git` changing for 7 passes is recorded, for 8 or forever refused naming
`.git`, never more than 8 passes. The package's `TestMain` makes `scanWait`
a no-op, so no test waits the pauses.

`TestPropertyNoUnshownChangeAtExitZero` hung once the walk made more passes:
its own mutator (`propMutate`, run from the walk's read hook) planted a FIFO
where a later path needed a directory, and `os.RemoveAll` below it opened the
FIFO to read. A test bug, not the walk's (the walk opens nothing blocking);
the mutator now removes any non-directory, non-file object above the path
first.

**Doubt:** a review load of a tree the agent is writing without pause now
takes up to 6.35 s longer before showing Torn (before: three quick passes);
the ui loads off the UI goroutine and coalesces reloads, so it is latency,
not a freeze. Tests in other packages that tear a load on purpose wait the
real pauses. **Doubt:** reading a repository base (source B) through
`gitobj` while gc moves loose objects into a pack can still give
`ErrMissing` for an object that exists; that is the object reader, not a
walk over the tree, and is left for its own fix.

**Review of 238d62c (zz_review_enoent_walk_test.go), two classes fixed.**

1. One path, one entry per pass; a recheck replaces, never appends. A
   directory gone between its parent's listing and its own was the atom
   `sub/deeper/`, and the parent's recheck, seeing the name gone and no
   listing for it, added `sub/deeper` (the shape of a file) beside it.
   The recheck now asks `knownDir` (listed, or any entry `rel/`, a
   scan-changed atom included) and replaces through `markDir`, which drops
   the file-shaped path too.
2. Every wait draws from the same budget and deadline as work (R16), and
   a used-up budget anywhere is the visible "cannot review" outcome, never
   an error that loses the result. The pause ran under the caller's
   context only: a deadline passed in it failed the next pass at the top
   listing and `LoadSnapshot` returned an error. Now the pause runs under a
   context with the budget's deadline (`Budget.Deadline`, new); after it a
   used-up budget ends the walk with the last whole pass. ErrBudget from a
   pass or recheck (the top listing included) ends it the same way: in a
   repeat the pass before it is restored (`walkState`), in the first pass
   what was read stands; the budget is marked used, so a load shows
   `BudgetPath` and a snapshot is refused naming the budget. The test stubs
   `scanWait` to overrun the budget; nothing waits on a test clock.

**RISK row 8 deleted: no hostile-agent promise (R25, 2026-11-21).** R25 set
the bar at an honest, careless agent; the snapshot's "complete against a
hostile agent while it cannot write the state directory" was a promise no
one reviews. Removed: `claim`'s `terms`/`against` rule and the "state
directory" outside line; directory permission bits (`TypeDir` entries, the
directory-bits recheck, CrossCheck's directory recount). Source A now says
"complete for an honest, careless agent; not hostile-proof". Kept: the
snapshot (the editor's default base), StateOutside (accidents, R23), the
walk's recheck, CrossCheck, the top's `.git` as a unit (R48).
Ruling (stream B manager, after review 1165dd0): file permission bits are a
careless-agent fact (a 0600 secret made 0644 must show), not hostile-proofing;
they stay, and the manifest stays v2 so no snapshot is refused.

## changeset: the tree as loaded (R61, b-reviewload, 2026-11-21)

`ChangeSet.Moved` looks at the working tree again and names the first path not as the load
read it: every directory the walk listed, listed again (same names, the walk's own .git rule),
then every file and symlink lstat'ed and compared whole (size, mtime, ctime, inode, type and
permission bits: a chmod is a change the review shows, rev-reviewload), special objects by
identity. The record is
the walk's own (`walker.dirs`, `walker.first`), kept on the change set; no content is read and
nothing new is walked. It only withdraws a claim: equal stats never prove equal content
(R22.5). Not looked at: inside .git units (R48) and inside a tree not examined (already one
atom outside any proof). ctime catches what keeps size and mtime (cp -p, touch -r); a store
through a shared mapping is still not seen. A tree of 20k files costs 20k lstats per look:
accepted.

# dtreview retired 2026-11-24

The owner approved retiring `cmd/dtreview` (FRONT.md, 2026-11-24). The editor's review tab
(`ui/`, `embed/`), `dt review text`, `cmd/dtdiff` and `cmd/miniharness` keep their API, output
and tests. What goes is `cmd/dtreview` and what only it reached.

**How "only it reached" was checked.** A call graph by variable type analysis
(`golang.org/x/tools/cmd/callgraph -algo=vta ./...`, test files not loaded) at editor 00bf1e4b,
walked from every `main` and `init`: the set reachable with `cmd/dtreview`'s roots, minus the
set reachable without them. `deadcode` was tried first and under-reports here: its RTA keeps every
exported method of a type that reaches reflection (`fmt`, `json`), so `Ledger.Save`, `Restore`,
`SetReview` and `State` looked live. Then, for each symbol, every reference in all modules of
the repository (`cmd/miniharness`, `embed/fyne` and `spikes/embed` are their own modules) was
grepped, and the deletion was proved by `go build ./...`, `go vet ./...` and
`go test -short -count=1 -run XXX ./...` (every test binary compiles), the three outer modules
built and vetted, and `GOOS=linux|freebsd` vets of review/... with cgo off.

**Reached only from cmd/dtreview; callers outside it: none** (tests of the symbol itself aside):

- `review/view`, the whole package (`FileOrder`, `Check`, its row types).
- `review/ledger`: the ledger's own mark state machine (`Review`, `Decision`, `State`,
  `SetReview`, `Ack`, `SetDecision`, `Ledger.State`, `Bucket`, `BucketOf`, `Counts`,
  `Coverage`, `Ledger.Coverage`), its state file (`SavedState`, `SavedUnit`, `Marshal`,
  `ParseState`, `ReadState`, `WriteState`, `StatePath`, `CheckNoOldState`, `ReadFile`,
  `WriteFileAtomic`, the `Err*` values, `StateVersion`, `MaxStateBytes`), its lock
  (`LockState`, `ErrLocked`, `tryLock`), carry-over (`Snapshot`, `CarryReport`, `Save`,
  `Restore`, `Interdiff`), id lookup (`ParseUnitID`, `Lookup`, `LookupMark`), the unit
  predicates (`Unexamined`, `NotHeld`, `Internals`, `Unreadable`) and `Ledger.Verify`. The
  editor's marks live in review/reviewdoc (`Mark`, `Store`), keyed by content: the two systems
  never saw each other's marks (reviewdoc DECISIONS, "Consequence: `dtreview mark` and this
  document do not see each other's marks").
- `reviewdoc.Encode` (dtreview's `esc`), `claim.Claim.Source`, `diffcore.Hunk.BaseBytes`,
  `bytetext.EOL.String` (only dtreview printed an EOL with `%v`).

**Kept although no product path calls them**, because tests that guard shared behaviour use them
as oracles (rewriting those suites is a refactor nobody asked for): `changeset.ChangeSet.Verify`,
`CrossCheck`, `Changes`, `changeset.Apply`, `Coalesce`, `Kind.InTree`, `Status.Letter`
(changeset, gounits and reviewdoc suites check `Load` and the splitter with them),
`ledger.CheckPartition` (checks `Build`'s partition), `reviewdoc.Build` (22 reviewdoc test files
and two in ui/reviewcomp build documents with it) and `Doc.Covered` (ui tests).
`reviewdoc.WorkspaceLines` stays: the document calls it, dtreview was only a second
instantiation.

**Where the deletion is.** Removed in two commits: `retire-dtreview` removed `cmd/dtreview`, its
README and three one-method leftovers; `retire-dtreview-review` removed the `review/view` package
and `review/ledger`'s mark states, state file, lock and carry-over.

**Deleted with cmd/dtreview.** Its 23 test files went with it (they tested its commands);
`TestNoExec` no longer lists it; review/mutate lost the mutant that targeted its list command
and no longer copies it, and the "no lock" mutant runs review/ledger's `TestLockState` alone.
`reviewdoc.Encode`, `claim.Claim.Source` and `bytetext.EOL.String` went too: nothing else
called them.

**Before and after.** `dt review text` through the real path (`ui.Control.Show`, `AsText`) on a
git change of every kind we know (delete, rename, mode only, binary, not UTF-8, CRLF, blanks,
an exec call, a new func): byte-identical before and after, and identical across runs. The
three-item fixture of ui/r75: identical but for the session snapshot's id, which also differs
between two runs of one build. `dt` and `dtdiff` usage, errors and exit codes: identical.
**Deleted on retire-dtreview-review: review/view and the ledger's marks.** With them
`diffcore.Hunk.BaseBytes` (carry-over's only call). Tests deleted in review/ledger with the code
they tested: `TestLookupMark`, `TestStateReadsRefuseFIFOs`, `TestNotHeldNeverCovered`, persist_test.go
(`TestStateRoundTrip`, `TestStateCorruption`, `TestNewerVersion`, `TestAtomicWrite`,
`TestOldStateIsRefused`, `FuzzParseState`, `FuzzParseStateBody`), `TestCoverageCheck`,
`TestTransitions`, `TestCarryOver`, `TestStatePathPerWorktree`, `TestTornNotDone`,
`TestLockState`, `TestReview2HoleIgnoredDirMarkSurvives`, `TestWaiver`; review/view's
`view_test.go`. Rewritten onto the package API: `TestLedgerInvariants` (Build's I1-I6 through
`ChangeSet.Verify` and `CheckPartition`, and I10, ids equal with one thread and many; the random
states and coverage arithmetic went), `TestPartitionDetectsDamage` (lost its "state of unknown
unit" case), `TestUnreadableFingerprint` (was `TestUnreadableNeverCovered`; keeps only "the
fingerprint of an unreadable atom does not depend on the error text"). `TestNoExec` no longer
lists review/view. `TestNoBlockingOpenOnTheTruthPath` moved from
`cmd/dtreview/siblings_test.go` to `review/changeset/noblocking_test.go`,
scanning `changeset`, `ledger` and `gitobj` with the trimmed allowlist for those
three packages. review/mutate lost the mutants that targeted the deleted code (view row
count, unexamined reviewable, unreadable covered, state of another worktree, reverted decision
parsed, write conflict ignored, no lock).



## changeset: ignored paths are one line, and cost nothing (R104, 2026-11-26, ignored-one-line)

The host saw "single lines galore of ignored path": with a base at a commit every ignored file on
disk was a new change (a row each, "ignored by git"), and the walk hashed all of them for the
withdrawn "proved complete" claim. Now (skipignored.go):

- **What is left out.** A path an ignore rule matches (the tree's .gitignore files, info/exclude,
  core.excludesFile; ignore.go's matcher, checked against git) that git does not track. Tracked
  = in the index (read with gitobj.ParseIndex, moved there from wsfacts; a split index is read
  as its own entries plus its shared index, ParseSplitIndex: a path the split part removes stays
  counted, so shown, never hidden), or in the base when the base is a commit, or in HEAD's tree
  when the base is a snapshot (git rm --cached is "D", not ignored). Names fold case and Unicode
  where git or the file system does. An unreadable index: the base's paths count as tracked and a
  warning says so (nothing the base holds is left out).
  Corrected after independent reviews: an earlier version counted everything under a gitlink
  or a sparse-directory entry as tracked, so a submodule's own ignored files and an ignored file in
  a sparse directory got rows. Now only listed paths are tracked; a sparse directory or a submodule
  is walked (it holds tracked paths), its untracked files follow the rules like any other, and
  inside a submodule the submodule's own rules govern (its .gitignore files, its info/exclude,
  core.excludesFile as it reads it), never the superproject's (walkIgnore.scope), as git.
- **Cost.** The walk reads each directory's .gitignore right after listing it, before deciding its
  entries. Every walk of a load decides an entry through one function (walker.leaveOut): the pass
  and countTree (the size check of a new folder). An ignored directory is named once ("build/") and
  never listed, stat'ed inside, opened, counted or relisted by R61's Moved; a nested repository is
  never entered by either. (Corrected after review: countTree did not ask, so a new folder holding
  node_modules/ or a clone walked it, 900 disk calls, and with a small ExamineFiles the new folder
  became "unexamined", hiding files git lists.) An ignored file in a walked directory is lstat'ed
  (the listing needs its type for "dir/" patterns) and named; never opened. Measured on a 20,000-file
  ignored folder + 200 ignored files: before, 204 rows and 40,040 opens/listings under the folder;
  after, 3 rows and 0 calls (TestIgnoredOneLineBigTree, diskguard.Observe).
- **Snapshot base.** (Gone with the session snapshot store in R117 B; kept as history.) The snapshot still held ignored files (TakeSnapshot is unchanged and still
  reads them: the cost moved to session start, not removed; **Doubt**: skip them there too). A load
  against it drops untracked ignored paths from the snapshot's side too (dropIgnoredBase), naming
  those deleted since, so standalone and embed show the same thing.
- **The count means "as of the last load".** ChangeSet.IgnoredAsOf is when the walk ended; the line
  says "as of 15:04". Nothing refreshes it but a load: cmd-R (CmdReviewReload), a save or edit in
  an open tab, a comment delivery settling, a rename/replace across files, the review shown again
  after one of those. There is no disk watcher: files another process writes are seen at the next
  load, and R61's focus look never relists an ignored folder (writes into one do not even say
  "changed since loaded"). A folder named whole counts as one path whatever it holds, and the line
  says "(ignored folders not counted)": adding 2,000 files under it does not move the count, by
  design (counting would mean walking it).
- **Gone:** Status Ignored and KindIgnored are no longer produced (constants kept for numbering),
  ChangeSet.Excluded (ignored entries equal to the base) is removed with reviewdoc's ExcludedRow:
  an entry the base holds is tracked, compared like any other, and unchanged is nothing. The
  labelIgnored pass, the walk's .gitignore byte map and the KindIgnored careless signal producer
  are deleted.
- **Nested repositories (amends R22.3).** A directory neither the base nor the index holds, with a
  .git in it that is a repository as git sees one (a .git directory whose names include HEAD,
  read by listing .git itself; or a .git file starting "gitdir: "), is one change ("its own git
  repository; not shown", KindUnexamined, not markable); nothing else in it is listed. A stray or
  empty .git is not a repository: the directory is walked and its .git is one unit, as R22.3
  says (corrected after review: any .git used to count). A submodule the base or the index
  records is still walked as R22.3 says. The five tests that held R22.3's walked form for
  untracked nested repositories were changed to this (front's promise 6).
- **R25.** Ignored files stay visible as a count with their folders, never as nothing. What an agent
  can now hide from rows: a new file it ignores (a .gitignore with "*", or .git/info/exclude, which
  the review never shows as a change); git status hides the same. The front rules whether that
  meets R25; the count line is the only trace of an info/exclude rule.
- **Local ignore rules changed (front's ruling, same day).** When .git/info/exclude or the file
  core.excludesFile names was modified after the base (the base commit's committer time, at the
  second; a snapshot's taking), the ignored line ends "; local ignore rules changed since the base"
  (ChangeSet.LocalRulesChanged, claim.LocalRulesChanged). By mtime only: one stat each in the load,
  off the UI thread, no content read; missing or not a regular file says nothing. A clone made after
  the base commit writes info/exclude from the template: an info/exclude no more than 2 s later than
  .git/description is taken as that template and not said (**Doubt**: an edit to description, or a
  `touch`, moves either way; a base that is a tree, not a commit, has no time and says nothing).

## A save goes first (t3/speed-save, 2026-12-02)

- **`ChangeSet.Refresh(ctx, paths, also, memo)`**: the change set built again from the last load's
  manifests with `paths` read anew (R22.5's recheck: a stat before and after, a second hash that
  agrees). It promises what `Load` would return if only those paths had changed since. R16 holds:
  no path is taken as unchanged by its stat; every other path is the last load's reading, and the
  full load right behind it reads them all. It refuses (`ErrNoRefresh`, load in full) a torn or
  unreadable change set, submodules, a base not from the repository, a path not a regular file
  before or now, and any path part starting `.git` (they change what the walk leaves out).
- **`also`, the editor's open files**: read anew where the change set holds them as files, left
  out where it does not. Without it a refresh for one save could land another open file's rows
  older than its buffer, which was taking an agent's write in meanwhile; the review then lost the
  caret in those rows (TestZZInplaceScrollCaretHold, 3 runs in 5). With it the refresh is as
  current for every shown, open file as a full load's walk would be. Dropping the late result
  instead was tried and fails: the loader has moved the session to that document already.
- **After review**: Refresh resolves the base's name again (`refreshState.spec`) and
  refuses when it names another commit now (a commit or a switch with Base "HEAD"). It refuses a
  path any part of which is not listed under that spelling now (a case-only rename on a volume
  that folds case opens under the old one). `wsfacts.GatherAfterSave` replays the refs' walk only
  when the base, HEAD, the worktrees, every ref and the reflogs read now are what that walk read
  (`leftWork.key`, by content), and each other worktree's index by the checksum git ends it with
  (content, which the parse checks: 20 bytes read, not the index; with 64 worktrees here reading
  and comparing them took 70 ms, the key 1). An index with no checksum (index.skipHash) keys
  nothing: those saves load in full. Else nil, and the save loads in full. **Doubt**: a writer
  that keeps git's checksum while changing the index is trusted as a pack's ids are.
- State: `ChangeSet.again` (the warnings before finish, the base's blob ids, the options), owned
  by the change set and dropped with it. The workspace keeps the last landed change set and facts
  (`reviewPane.lastCS`, `lastFacts`) until the next landing; Close drops the workspace.

## changeset: the base bytes shown are git's (R117 B, base bytes from git, 2026-12-06)

- The bytes held for showing a base side (`FileChange.Old.Data`, `loadSides`) come from
  `Options.BaseBlobs` when set: the review's loads (ui review and comments, remote server) pass
  `gitguard.Blobs`, one `git cat-file --batch` pass per object store, split over up to 4 processes
  a store (git inflates one blob at a time: one process cost +50-100 ms a load on the big
  fixtures), every store's parts in one pool. Once one call does not answer whole (git gone,
  stalled), the parts not yet asked go to the object reader. For a repository that stalls git and
  stays stalled (a FIFO), a load waits on git about one `gitguard.Stall`, however many submodule
  stores (stalls added up store by store before). A live process feeding git a byte at a time
  restarts the Stall each time and can hold one call to `gitguard.BlobsTimeout` (60 s).
- **Fallback, one rule:** a blob git does not give as the bytes the walk hashed goes to the
  object reader, which checks what it reads (the good copy, or the side's error as before): not
  answered (Options.BaseBlobs unset, git not on PATH, a git directory it refuses, stopped part
  way, nothing within `gitguard.Stall`), missing, of another size, or other content (git reads a
  loose copy without checking it: a forged loose copy beside a good packed one). The file tab's
  marks (`ui` readBase) follow the same rule: no answer from git, the object reader.
- **Why a hook:** R9's `TestNoExec` keeps `os/exec` out of every ledger package, changeset
  included; the load asks, its caller runs git. `gitguard` (no changeset import, as `changeset`
  cannot import `gitlist`: gitlist → claim → changeset) is the one home of R104's guards.
## R117 B: session snapshot store removed (2026-12-06)

- The session snapshot store (source A: `TakeSnapshot`, `OpenSnapshot`, `LoadSnapshot`,
  `Snapshot` files and manifests on disk) is deleted. Every review compares against a
  repository base (`SourceRepository`, `HEAD` or empty tree when unborn, or an explicit
  commit/tree). Old snapshot/session files on disk are ignored with no notice.
- Dead code removed with it: `MEntry.Perm`, `TypeDir`, `Manifest.Marshal`/`ParseManifest`,
  `PermRecorded`, `permOf`, `hasPerm`, `ordinaryPerm`, `PermAtom`, `samePermAside`,
  `permText`, `addPermChange` (R23's permission-bit gap-fill), `ChangeSet.BaseTaken`,
  `wsfacts.readInternals` / `Facts.Internals`, and the `taken` branch in `ui/codeview.go`.
- Accepted limits (`notes/KNOWN-LIMITS.md`): changes inside the repository's own `.git`
  (hooks, config) are not shown (to be narrowed in R117 B piece 3); permission changes
  other than the exec bit are not shown (git records only the exec bit); after a restart,
  a review based on session-start HEAD starts from the current HEAD, so commits made in
  the earlier session are no longer in it (the header's `base <sha>` shows which).

## R117 B piece 3b: git's list is the review's source (2026-12-06)

`changeset.Options.Git` (the review passes `review/gitsource.Git`): the working side is the base's
manifest with every path git lists read from disk as the walk read a file (stats before and after,
R22.5), or removed. git decides what is a change (filters, line ends, core.fileMode, index flags,
submodules, .git); this package still runs no program (the list is passed in) and still shows the
bytes on disk. The walk stays, unused by the review, until piece 3c (its file reader, readEntry,
is shared and moves then).

- Pairing (front's rulings): git's own renames (staged), then exact by git's blob id (`hash-object
  --stdin-paths` for the new files, only when a deleted file could pair): a pair where an id has
  one deleted and one new file; with more, a deleted and a new file that are each other's only
  same-named partner; the rest unpaired, and left out of likeness too. Then likeness
  (`review/likeness`, CR stripped) over the rest; no copies. Up to 2^16 deleted × new pairs it
  runs inside the load; above, beside the rest of the load: its pairs are in the rows if it ends
  before the rest does, else they are kept by the files' paths and bytes and the next load shows
  them (a warning says so). Shown rows are never merged.
- Untracked folders are their files (R107) from git's full untracked listing, with the walk's
  cut-off (ExamineFiles/ExamineBytes, by lstat). Past MaxNewFiles the rows are cut, "and N more".
- A submodule is one row, never read inside: `git status --porcelain=v2` on the base's
  submodules says "modified content" / "untracked content"; a moved commit says so.
- Line ends: a file git converts by line ends only (`Row.LineEnds`) is shown on git's cleaned side
  (CRLF to LF, unless its blob holds CRLF), so its rows are its edits; `TargetSum` stays the sum
  of the bytes on disk. A filter driver's file is shown as on disk with the filter sentence; tab
  marks of a file git calls clean are against the bytes on disk (ui readBaseGit).
- R61: Moved re-stats the files read (a stat that moved is hashed: same bytes, not moved), then
  lists again and compares the rows. Torn: a file whose stat moved between lstat and read, or
  whose bytes are not the blob git named (WorkID), is "changed during scan"; MaxScans still
  bounds the re-reads of such files. A file written after git's list began (mtime at or after
  its start) may not be the bytes git's row is of: as the walk walked again, git lists again
  after a pause (no ignored listing) and the file is read again, within the same MaxScans passes.
  The same row in both lists and bytes written before the later list began settle it (a one-off
  write in an agent's stream no longer tears the load, which under the reader rebuilds the view);
  a row that moved, or a file written through the last pass, is "written after git listed the
  tree". Where git named the blob (WorkID), the git id of the bytes is taken in the read itself
  (hashFile, any size, nothing more read or kept) and compared (R115: bytes put back to the
  base's with the mtime kept are torn, not dropped).
- Unreadable folders: a warning is read from any warning head at a line start to any later
  reason in git's stderr (a name may hold either); the first reading the disk (diskguard, below
  the top) has as a folder that cannot be read, reached through folders alone (no symlinked
  component), is the row: one lstat per component, 256 per list. A reading that is absolute or
  has a ".." component is never checked and never a row. The settle pass's re-list carries its
  warnings into the load the same way, and Moved calls a changed unconfirmed set a move. Fail
  closed: a warning no reading of which is confirmed is no row but a label ("<path>: unreadable
  folder (unconfirmed)") and one unreadable change at UnconfirmedPath ("/unreadable", as
  BudgetPath), so Verify and Apply refuse (ErrUnverifiable). An unreadable row never hides a
  path git listed below it: no atom, those rows stay ("<path>: unreadable, listed files shown"),
  and the same change at UnconfirmedPath.
- Ignored line: one `ls-files --others --ignored --exclude-standard --directory`. "local git
  settings changed" (claim.LocalRulesChanged, one line, also with nothing ignored): the local
  ignore files since the base commit (as before), or those, the hooks folder (core.hooksPath's)
  and the config since the session's first load, by stats held in memory.
- Refresh (a save) decides whether each saved tracked file still differs from its blob by its
  git blob id computed here, where git's clean leaves the bytes as they are (git said at the
  load, or check-attr says once at the save, that nothing converts the file; kept for its next
  save); a file git converts, CRLF bytes, and a new file while some file is deleted (it may
  pair) go to a load. Hashing in Go and not by hash-object at each save is what keeps
  save-to-rows no slower (a global git-lfs install configures a filter driver everywhere, and the
  first version refused every save there).

Review fixes (steps 1, 2/4/5, 6/7; 2026-12-06):
- Paths sent to `hash-object --stdin-paths` are C-quoted (a name starting with a quote was
  unquoted by git); a failed call is asked again path by path, so one file drops only itself.
  Every other git call that takes paths takes them in argv after `--` with literal pathspecs, or
  NUL-separated on stdin.
- git's "could not open directory" warning is an unreadable row. A failed ignored listing loads
  the rest with "ignored paths not known: git failed".
- One likeness pass runs beside the loads: a load with the same input takes it, another stops
  it. "renames: still pairing" while it runs; past a minute, "renames not paired (too many)",
  kept and not tried again for those files. Late pairs apply at any load (the front's ruling); a
  tick on the added or deleted half lapses (R115: the renamed item shows other sides).
- A submodule removed is one deleted row; one added since the base one added row.
- File tabs run no filter (R104): line-end conversion is done here (the blob as checked out);
  a file a filter driver, ident or an encoding converts has no marks.
- Settings, per repository in memory: the values of core.hooksPath, core.excludesFile and
  filter.* (read by git's list's config call at every load: no stat gate is needed), the set of
  watched paths, and the stats of the ignore files and hooks folder. .git/config's stat is not
  watched (git push -u rewrites it).
- Moved: a moved stat with the same permission bits and bytes is kept (a touch is hashed once);
  a chmod is changed since loaded. Re-lists run no ignored listing.
- A file renamed to another case on a disk that ignores case is a rename; a file written after
  git's list began is changed during scan; a tree (the empty tree) can be the base.
- The review needs a working git (R104, the manager's ruling): missing, too old, failing or
  hung git gives one plain line and no review.

Speed (front's ruling 2026-12-06):
- The full load behind a save's rows starts after the frame that paints them (ui rv.againNext):
  run beside that frame, its git work made the frame 4x longer on 1,000 changed files.
- Reload after one write is slower than the walk's, accepted for now as the baseline for a later
  piece (review-speed, medians of 5, walk vs git's list: a 395 vs 435, a-fresh 394 vs 750, b 372
  vs 626 ms). Cause: git's list runs on a fresh copy of the index each load, deleted after, so
  git re-hashes every file whose index stat is stale (a fresh checkout, files written after the
  index) at every load. Keeping the copy between loads is ruled out here (it hid changes once,
  R118).

# R117 B 3c: the walk is deleted (2026-12-10)

- A load of the working tree needs `Options.Git`; without it `Load` is an error. A load of two
  commits needs no git. `walk.go` is gone; the per-path read that git's list still uses (read
  once with the hash, stats before and after, repeated passes while a file changes) is
  `readpath.go`. The sections above that describe `walk.go` (the working side's own walk, the
  stat cache, the walk's ignore record, its passes and rechecks) describe deleted code; their
  tests are deleted with it.
- `Options.CacheFile` is gone (ignored since R16). `MaxScans`, `ExamineFiles` and
  `ExamineBytes` stay: git's list reads them.
- Internal tests reach git's list through `testGit` (`zz_gitroute_test.go`, set from the
  external test package, since `review/gitsource` imports this package). Production starts no
  program (R9, `TestNoExec`).
