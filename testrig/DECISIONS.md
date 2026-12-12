# testrig: decisions and doubts

Written 2026-11-20. The test rig: four layers, the lightest thing that proves each behaviour,
so that ten agents can test at once without a display. Doubts are marked **Doubt**.

## Layers

| Layer | What | How | Tier |
|---|---|---|---|
| A | server side: files, ledger, comments store, agent routes | plain Go tests | fast |
| B | client sequences and state, including what is shown | scenarios (`testdata/scenarios`), text frames | fast |
| C | pointer and keys at coordinates | scenarios with `click R:C`, `drag`, `wheel`; the cell shaper makes coordinates the same everywhere | fast |
| D | what needs real seeing: pixels, fonts, the real window and input method | not here (a VM/container runner is evaluated elsewhere) | — |

Ruling draft: a test goes in the lowest layer that can prove the behaviour; a layer D test
carries a sentence saying why B or C cannot.

## Decisions

1. **A small runner of our own, not `rsc.io/script` or `testscript`.** Both are built around
   running commands in a work directory and checking their output; ours drive one in-process
   client frame by frame and check its state. The shape is theirs (a script, then txtar-style
   sections holding files), the engine is about 1,200 lines with no new dependency.
2. **Scenarios drive `ui.Workspace` and `view.Editor` through the port only** (events, typed
   text through the TextInputClient, frames), as a backend would, plus exported state for
   expectations. The only production hook is `ui.ColorNames` (the legend's names). Two
   targets: `editor FILE` (the bare text view on a real file in a temp dir) and `loop` (the
   whole workspace on a scratch repository, stand-in agent driven by hand).
3. **Time.** The frame clock is the wall clock plus an offset that starts at one minute (the
   caret stops blinking 15 s after the last touch, timed by the wall clock in `view`, so carets
   are always drawn and frames are deterministic); `tick` adds to it. Background work (saves,
   review reloads, the stand-in agent) runs on real goroutines; `wait` frames until a
   condition holds. No sleep-for-a-while anywhere.
4. **A wait ends with one more frame**: the frame in which the condition first held may have
   been painted before it held (the tray showed "sending" a frame after the book said
   delivered).
5. **Pointer positions**: `R:C` lands a quarter into the cell, on the left half of its
   character, so "click on the character in column C" puts the caret before it; the middle
   of a cell is the boundary the hit test rounds on.
6. **Golden frames** live beside the scenarios in `frames/SCENARIO/NAME.txt`; `-update`
   rewrites them; a failure prints a positional diff (rows by number, the legend as a set).
   `redact` blanks run-dependent text (comment ids, clock times) with as many `*`.
7. **Tiers.** `scripts/check fast` is `go test -short ./...` (A+B+C), Go's test cache on unless
   `CHECK_NOCACHE=1`; `scripts/check full` is everything with `-count=1`. Slow randomized,
   soak and wall-clock tests skip under `-short` or run fewer rounds there; they run in full.
   Both print a table and write `CHECK.md` in the private notes checkout when there is one
   (`$KGZ_PRIVATE`, default `private/` beside the main checkout; none: no file). `scripts/check linux` (layer D, the guest of
   `scripts/vm`; it was `scripts/check-linux`) writes its own section. What the file says is
   about a whole tier at a commit: a run with go test arguments is recorded as a part (section
   `part`, with its arguments), never as the tier; a run in which no test ran is NONE and exits
   1; `+dirty` means the tree differs from the commit named.
   **Every Go module gates** (front, 2026-11-26): fast and full find every `go.mod` (committed
   or new, not ignored, not under `refs/`, `testdata/`, `vendor/`) and run each module's tests
   by the same rules; packages are named by repo directory (`embed/fyne`, `proto/textview`),
   whatever the module path. `check.serial` and `check.quarantine` match by test name in any
   module (the PKG column is for the reader); `CHECK_SHARD_PKGS` names repo directories in any
   module. The root module runs beside its shards as before; the other modules run one after
   another in one more process beside them. The whole fast tier also runs `go vet ./...` in
   every module and `gofmt -l` over every Go file (not `refs/`, `testdata/`, `vendor/`): a
   finding is listed with the failed tests (`PKG: vet: FILE:LINE: ...`, `PKG: gofmt: FILE ...`)
   and fails the tier. Both are skipped by part runs. CHECK.md and stdout carry one `modules`
   line (each module's result and packages that ran tests) and, for the whole tier, a `static`
   line. Rig tests: `check_modules_test.go`.
8. **A green scenario proved something** (rig review, 2026-11-20). `lint` refuses before the
   run a scenario with no step or no assertion, and `~ ""`; the runner refuses numbers that do
   not parse and `frame-is` regions outside the grid; a step wrong as written (`usageError`)
   ends a `wait` at once. Self-checks (`zz_rigreview_selfcheck.go`) fail a scenario with a
   caught panic or illegible text.
9. **`wait idle` means no work queued or in flight** in ui and the stand-in agent
   (`ui.Loop.Busy`): `Workspace.Busy` counts the outbox until `Flush` would return (one
   goroutine waits for it, so polling every frame leaves at most two waiters), the Book sink
   marks the review due when a batch settles (before the outbox can be idle, where OnChange
   came after it), and `agent run` (`Loop.RunAgent`) looks at the disk after the agent's turn.
   gutter-marks flaked 3/30 alone because `wait idle` returned before the send reached the
   agent; it also passed only because the agent's edit had not yet been polled in (its
   expectations now include that edit).
10. **Text frames carry face and contrast** (`backend/textsurface`, README "Reading a frame"):
   legend items `face:` and `faint:`, and sizes counted in whole cells. Thresholds were picked
   so the goldens did not change: no product text today is bold, italic, off-family or under
   contrast 2.

## Measured (M4 Pro, 12 cores, other agents loading the machine)

| | before | after |
|---|---|---|
| `go test -short -count=1 ./...` | 264 s, FAIL (3: two rule tests walked into `spikes/embed`, a module of its own; one frame-time test) | 46-55 s, PASS (load 9 to 40 during the runs); 7 s from Go's test cache |
| `scripts/check full` | — | 320 s at load 40; fails only the four wall-clock tests, which pass alone |
| loop demo | `kgz -demo` about 3 s with the GPU | scenario `loop-demo` 0.3-0.6 s, no GPU |

What moved to full (skip or fewer rounds under -short): filestore crash/race soaks (5 tests,
15-90 s each), rowtree random seeds 8 to 2 and model sizes, sumtree interleaved rounds 40 to 8,
changeset random oracle, ui cost and race soaks and frame-time tests, giosurface long-line first
frame, view long-cluster size and long-line cost, ledger corruption, gitobj against git, rope EOF.

## Doubts

- **Doubt:** `faint` (under 2) and the self-check (under 1.5) leave text between 2 and 3, which
  WCAG calls too low, unremarked: a keyword on the selection is 2.8 today. Raising the line to
  3 would list that in three goldens; it is the design lead's call.
- **Doubt:** `-short` still lets most of a package skip with "ok" (the retired dtreview command,
  review/changeset): `TestZZRigReviewShortDoesNotSkipMostOfAPackage` stays red; stream B's.
- macos-guest (scripts/check, fix-fl2-focus): a suite is done only by its completion line
  (selftest "SELFTEST n failure(s)", printed on normal return only; display "ok<TAB>pkg"); a
  FAIL counts in any whitespace form and a panic/fatal error/signal line is a FAIL, whatever
  the exit status. selftest-linux.sh still trusts mh's exit status. The completion line's n
  is read (rev2): the FAIL count is at least n, whatever FAIL lines were cut mid-line.
- **Doubt:** `wait idle` cannot see an agent that acts on its own between polls of the disk;
  scenarios drive the agent by hand, where `agent run` checks the disk itself.

- **Doubt:** the `view` package alone takes 30-47 s under -short with load: many tests of a
  second or two each, none dominant. It is the critical path of the fast tier; marking its
  slow tests `t.Parallel` would be the next step (a change in `view`, left to its stream).
- **Doubt:** colour roles collide (0x61afef is the caret, the focus underline and a sent
  comment's bar; the string colour is `ok`). The legend names the colour, the kind of mark
  (caret, bar, under) says the rest. A semantic tag on fills (an optional `port` interface)
  would be exact, at the cost of touching every paint call; not done.
- **Doubt:** chrome heights in `ui` (26, 24, 22 px) are not whole rows, so the tray shows a
  blank row and a title's underline lands under the title's own row by rounding. Proved
  harmless for reading; a frame is honest about the layout, not pretty.

- **Comment boxes (R33).** Three scenarios: `comment-box` (open and close by mark and by key,
  the line pointed at stays in five positions, shared box, a draft edited in its box, an
  agent's answer opens nothing), `comment-box-text` (escaping, CJK and right-to-left rows
  inside the box), `comment-box-review` (the review pane as code). New: `mark code-click`,
  `box click`, probes `box` and `box-text`; a comment is named by its body or by `@section`.
  "The line stays" is asserted as the same frame row before and after, which a scenario can
  say only with rows written out; the view's unit test says it for every line in pixels.

## The theme in scenarios (ruling R32, 2026-11-20)

- `theme dark|light [compact] [ROLE=RRGGBB ...]` replaces the theme of the running editor or
  workspace as a host does. The legend's palette follows the theme (`PaletteFor`; the rig
  dumps the grid with its own palette, the surface's is the one it was opened with), so a
  frame names roles in any theme, and one golden can be asserted under several themes: that is
  how `theme-switch` says "every role is painted where it was". Probes: `colour R:C` (the raw
  colours of a cell, which is what does differ), `theme-issues` (what the check reported).
- **Self-check on every frame of every scenario** (`checkRoles`, with the legibility and panic
  checks): each colour in the frame is a role of the theme in use. Proved with two mutations
  of `ui.Workspace.SetTheme` (flows not handed the theme; the review's editor not handed it):
  both fail `theme-switch` here, and the second also trips the legibility check. It found one
  real miss while the scenario was written: the code composite kept the old theme's colours
  of added rows.
- `faint:` stays meaningful: it is the surface's own measure (text under 2:1 on its
  background) and depends on no palette. `theme-faint` shows it listing plain text at 1.9:1
  under a theme the check also reports, and nothing under the default themes: the dimmest
  text of note 14's themes on its background is far above 2.
- Twenty existing goldens changed with the default theme, all in the legend, none in the
  text: `fg:ok` on string tokens is gone (strings are pastel, not the "added" colour),
  `bg:hi` is `bg:curline` or gone (a hunk row is Panel), a lapsed line is `bg:notice` (it
  shared the draft colour), pills are `bg:pill`, a button `bg:accent`, a file row `bg:title`.

## Scenario paths stay inside their directory (2026-11-21, R57 follow-up)

Every path a scenario names (file sections, `editor FILE`, `loop FILE`, `disk write|rm FILE`,
the `disk` probe, `frame-is NAME`, `control open REF`) goes through `inside` (inside.go): relative,
no `..`, no link on the way that resolves outside (a dangling one is refused). Sections are also
refused at parse time. Scenarios can come back from an untrusted reviewer (scripts/vm review),
and the rig writes files by these names. `control open` no longer accepts absolute paths.

## acp flags are an allowlist; no `.git` parts (2026-11-21, rev-guest7, R57a)

- `acp MODE [FLAG...]` passes only `-delay D` (parsed, 0 to 1m), `-helper`, `-ignoreterm` and
  `-hang` to fakeacp; any other word is refused, so a scenario cannot pass `-pidfile` or end
  flag parsing early (`--` or a positional word used to push the rig's own `-pidfile` out of
  parsing). The rig's `-pidfile` now goes first as well. None of the allowed flags takes a
  path, so no acp flag needs `inside`. Removes the pass-through of scenario flags.
- `inside` and the parse-time section check refuse any path part named `.git` in any case
  (`gitPart`): the loop's workspace makes its own `.git`, and `commondir` or
  `objects/info/alternates` there would point the review at a repository outside the
  scenario's directory.
- Per R57a this is defence in depth: a returned scenario is code the person reads before
  running, the same as a returned zz_*_test.go (worded so in testrig/vm/README.md and the
  `scripts/vm review` output).
- **Doubt**: other rig verbs that hand scenario words to a subprocess were not re-audited
  here beyond acp; the class (only listed flags reach a child) should hold if one is added.

## The sealed guest trusts its own root (2026-11-21, R58, after rev-guest8)

- Guest exec streams (install, snapshot, brief, key, seal, check, review, collect's
  stderr) go to `exec.raw` in the run's scratch dir, never to the terminal; cleanup stores
  them through `guest_text` as `results/guest-exec.log` and deletes the raw file, and the
  run prints the log's last 40 lines (the selftest's check goes to `sealed-check.txt`,
  cleaned, then printed). Removes the live raw stream: a review run is quiet until the end.
- Deleted under R58 (they only defended against a guest whose root is lost): attacks 1 and
  2 of `zz_revguest3_attack.sh` (planted `results/changed` symlink, gzip bomb via owner
  names), 1 and 2 of `zz_revguest4_attack.sh` (disguised gzip, git-header patch), 1, 3 and 4
  of `zz_revguest5_attack.sh` (timestamp-field names, vendor/, a deletion), and the README's
  "assume its root is lost" bullet. Kept: everything about the reviewer user and returned
  files (zz_revguest_attack.sh, zz_revguest2 A and B, 3's C1 and results-path checks, 4's
  quoted names, 5's 1000-name cap and stored ESC, all of zz_revguest6). `guest_members`'
  caps and plain-tar check stay as belt and braces. rev-guest8's attack script is not merged.
- Out of scope under R58, not fixed: (1) macOS `iconv -c` passes 4-byte forms past
  U+10FFFF (F5..F7 leads), so a raw 0x9B can survive `guest_text`; (2) an mtree text that
  starts with `./` and has `ustar` at 257 passes the plain-tar check and bsdtar reads it.
- **Doubt**: (1) is not root-only on disk: the reviewer user controls its test files'
  bytes, so `results/changed.patch` can hold such a sequence for a person who `cat`s it.
  The terminal output itself is safe (only ASCII names from `REVIEW_NEW_RE` are printed).

## The mb-fold flake (fix2-fl2-box, 2026-11-21)

`scripts/check fast` failed once at ce8008a under load ~8.7 on `mb-fold`, the failing frame
showing "note: c.go: loading…"; it passed on rerun. Question: test-side wait or product bug?

- **Answer: the failure was the test's wait; under it sat a real (smaller) product
  nondeterminism, fixed too.** A multibuffer's files are read off the UI goroutine and land in
  any order. `mb-fold` waited for `mb ~ "d line 3"`, which holds as soon as d.go lands; when
  c.go came back after d.go, the next `expect mb ==` read a frame where c.go was still
  loading. Painting "loading…" for an unread file is correct, so that frame is not a bug.
- **Evidence, deterministic:** with `hold-read c.go` before `loop` and mb-fold's first five
  lines, the run fails every time at line 5 with exactly the frame of the flake ("file: c.go
  lines 5-7 / note: c.go: loading… / file: d.go ..."). And with c.go read last, the caret
  KeepCaret gave stayed in d.go's excerpt after c.go landed (`mb-caret` "d.go:2"; read in
  order it is "c.go:5"): which excerpt has the caret depended on read order (product; fixed by
  R59 in ui/mbview.go: the caret's place is decided at open, see view/DECISIONS.md).
- **Mechanism (rig, the class not the case):** the loop's store is the rig's `readGate`
  (`ui.LoopOptions.Store`): `hold-read FILE` / `release-read FILE` decide the order of reads.
  Every step of a loop (fix3-fl2-box: not only the `mb*` ones; rev5 showed `type` after
  `mb-open` racing the reads) first draws frames until no read is in flight but held ones
  (`settled`, on `ui.Workspace.Reading`; no frame when none is): state, not time, so no step
  sees whichever read came back first. A read that never lands fails the step with
  `ErrReadNeverLanded` naming the file, after the step's time (Options.WaitFor). No scenario asserted a
  loading frame without holding the read, so none changed; `mb-fold` is unchanged and now
  cannot flake this way. `mb-load-order` holds c.go (and later e.go) and asserts the loading
  frame, the caret moving to c.go:5 when it lands untouched, and a caret the person moved
  staying put.
- **Doubt:** a held file read as a read-only copy (`mb-many` past the cap) counts as "other
  reads", so the next step waits for it until it times out; no scenario holds one.

## Bulk mark measured in operations (fix-timing, 2026-11-21)

- `TestZZRevFL2BulkMarkIsNotQuadratic` counts the mark store's calls for one "mark lane" press
  (Options.Marks wraps reviewdoc.NewFileStore; ui.LoopOptions.Marks carries it): reads
  (Store.Marks, one per rebuild of the review) and writes (Put, PutAll, Delete) for 400 items
  must not exceed those for 100 (both are 1 and 1 today). A write per item (the bug it pins)
  gives 100 and 400 writes and fails; checked by mutating Session.record, where the time ratio
  did not fail (2.2 s for 400 items, under its 3 s floor). The time ratio stays as a second
  check for a per-item scan and skips under -race (raceEnabled, race_on_test.go).
- The NEXT row 6a timeout is not slowness and not quadratic cost. Under -race one press is
  71 ms for 100 items, 257 ms for 400 (3.6x, linear), and a run that gets through setup takes
  about 7 s. But with -count=5, runs 3 to 5 stuck at "wait items == 100" for the full 120 s,
  with the review showing 53, 57 and 51 items. The setup writes 100 files with `disk write`
  while the first review load is running, and nothing reloads the review for a file that is
  not open: it catches up only through torn reads (ui/review.go: again, at most 5 in a row).
  If a load ends cleanly between two writes, or the 5 retries run out, the files written
  after that never appear. Adding `key cmd-R` and `wait idle` before `wait items` passed 6 of
  6 under -race. Reported to the manager; the scenario was not changed (a zz test, outside
  this brief). **Doubt:** after 5 torn reads the review stops reloading and stays partial.

## mb-edge and the edge rows' goldens (fix-expand, 2026-11-21)

Piece 9 (2026-12-02): the edge rows are gone; `mb-edge up|down [N]` presses excerpt N's expand
control in the gutter of its first (last) row, and `mb-more [N]` says its counts ("↑ A ↓ B",
the empty line after a final break not counted). The `note: ↑ N more lines` lines were taken
out of every `mb` expect by script; item counts, reveal indices and screen rows that moved
were redone by hand and counts asked again with `mb-more`; frames rewritten (-update). The
history below is the rows'.

`mb-edge up|down [N]` presses excerpt N's edge row as last painted (`MultibufferEdgePoint`); a
missing row is an error ("nothing remains that way"). Edge rows are items: `mb-stat items`
counts them, `mb-reveal 0` is the last excerpt's bottom edge row when it has one, and the
`mb` dump shows them as `note: ↓ 12 more lines`. When they came in, every `expect mb ==` was
re-derived by script only where the new dump less its edge rows equalled the old one; the
rest (rows that moved, step 3 → 20) were rewritten by hand. `zz-revmbms-shrink-caret.txt` (a
reviewer's) now shrinks twice: a grow is 20 lines, a shrink still 3.

## Goldens after note 14 step 1 (2026-11-22)

The list's lengths are note 14 §2's, scaled with the 14 px rig face (view/DECISIONS.md, "Lengths
scale with the code face"); done is grey. 48 frames changed: list heads and gaps (an excerpt's
file head is 34 px under a 13 px gap, was 32 under 26, so b.go's rows in two-excerpt
multibuffers move up one), the review pane's side padding (22, was 15), the key strip's gaps,
the "Show as code" switch's place, and done/answered in `dim`/tertiary, not `ok`. Scripts
changed only where a row or count is positional: `mb-expand` (the head on row 2),
`mb-comment-button` and the MB cases of `zz_draftreopen_test.go` (b.go line 4 is row 13, its
draft's text row 15; same intent), `pane-mark-scrolled-through` (36 rows not on screen, was 34).
- **Doubt:** `mb-expand-merge` now needs `mb-reveal 1` before `mb-head − 1`: the first
  excerpt's head was partly scrolled above the pane, `mb-head` found its "−" cell and clicked
  it, and the click did nothing. A probe should not offer a cell that is not on screen (or the
  head should take the click); not changed here.

## Goldens after note 14 step 2 (2026-11-22)

Regenerated with `-update`; no row of text changed. Every legend item that went is a control's
fills, now one named item where they stood (checked by script: each removed item overlaps a new
`mark:`/`checkbox:`/`button:` item in its row or the next): `bg:warn C` → `mark:ring:warn C`
(draft), `under:`/`tick:` of marks → `mark:disc|check|ringdot:…`, the comment button's
`tick:#a6a7a4`/`tick:accent` → `button:plus:text2|accent`, list marks → `checkbox:open:border`,
`checkbox:lapsed:warn`; and `bar:#a6a7a4` → `bar:text2` (Secondary is named now). Scenario
`pane-box-one-excerpt` expects `mark:ring:warn 76` where it expected `bg:warn 76  `.

## check fast shards ui and embed (fasttests, 2026-11-24)

- **What:** `scripts/check fast` (and a part run whose arguments are only packages) splits the
  top-level tests of `ui` and `embed` (`go test -list`) over `CHECK_SHARDS` (6) `go test -run
  '^(A|B|…)$'` processes each, beside the other packages. Every test runs once, in a process of
  its own package; `scripts/check.weights` only balances the shards (a test missing there
  weighs 1 s). The package limit is back to 10m.
- **Why:** the suites mostly wait. One ui test (TestR801AttackOffCodeThenKeyThenWords): 76 s wall,
  13 s CPU; of its blocked time 37 s is file-system calls (mkdir, open, readdir, unlink of
  TempDir), whose latency swings 5–10x with the machine's I/O load. At load ~25 ui took 640–760 s
  and embed 600–700 s; sharded, the whole check took 193 s at load ~30 (shards ≤186 s).
  Tests and subtests run, same tree, `-json`: ui 4161 → 4161, embed 1371 → 1371.
- **Wall-clock tests run alone, after:** twelve shards beside the other packages starved the
  tests that assert a budget in real time (front's check at 081d23eb: 103 ms and 7.9 ms against
  1 ms budgets). `scripts/check.serial` lists them (27 on 2026-11-24: a latency, a cost per
  keystroke, a time ratio, a prompt kill or deadline); every phase-one invocation skips them
  (`-skip`) and they then run with `-p 1` in each package of the run that defines them (about
  30 s). Same tests, same budgets. A new test that asserts real time must be added there, or it
  runs beside the shards. On FAIL the check keeps its whole output and prints the path.
- **Doubt:** the shards still meet the machine's file-system contention; with five managers
  checking at once a check took 459 s at load ~50 (ui's slowest shard 372 s).
- **Waits that failed under load were not too short:** TestZZRev7DAnswer…/HeldRepeats… (the goto
  rigs never wired the workspace's wake), the demo script's agent-edit step (Until passed before
  the agent's second write was read; Loop.RunAgent) and acp-start (a 1.5 s timer standing for
  "still starting"; now `acp … -held` / `acp-release`). Each was an event the rig lost or a timer
  standing for an event; a longer limit would only have made each failure slower.
- **Left on a time, with reasons (2026-11-24):** view TestMdAgentStreamWhileTyping's 2 s for
  120 frames is the editor's latency budget (its comment: "each frame stays within the budget"),
  a timing promise, kept; it runs in the serial phase.
  testrig TestZZRevFL2BulkMarkIsNotQuadratic (serial phase; "the first load shows 43 of 100 items ... says
  nothing") is a premise race, not a product bug: R61 looks at the tree once when a load lands,
  and under load the load landed before the scenario's 100 writes were done, so the later writes
  are (by design) found at the next focus. Making it deterministic needs a rig hold on the
  review load (changeset.Load reads git and the disk, not the loop's store, so hold-read does
  not reach it). lookup/serve TestZZRevmapIndexNewerThanBuffer: fixed (the rig waits for the
  window at rest before moving the disk; a review load still running saw the test's write and
  its notice was read as the lookup's answer: 1 of 16 loaded processes failed before, 0 of 16 after).
- **Leak seen:** `$TMPDIR` held 1,464 `TestZZReview1PanicOffTheUIGoroutineKillsTheWindow*`
  directories (its child process dies by design, so TempDir's cleanup never runs) and 271
  `gopls-tempmod*`; not removed here (other agents' runs may own them).

## The caret lost after restart (h6, 2026-11-24)

- **What:** loop-demo's `12-after-restart` lost line 02's `caret:accent 7` once at load ~20. Not
  focus: the caret was on the off half of its blink. The view started the blink on the wall clock
  everywhere but the first frame (frame clock), and read it on the frame clock; the rig's runs a
  minute ahead, so after `restart` the caret's phase in the frame painted after `wait idle` hung on
  how long the review's load took. Shown by holding the review's marks read at the restart: 800
  and 1800 ms failed every time, 0/300/1300 ms passed (`TestH6RestartCaretWithTheReviewLoadLate`,
  full tier).
- **Fix:** the view times the blink by the frame clock alone (view/DECISIONS.md, h6), so a
  clock ahead no longer makes carets solid; the rig asks for solid carets instead
  (`LoopOptions.SolidCaret`, the editor target's theme).
- **The rig's clock moves only on `tick` (front's ruling, h6 round 3):** the hint strip's notes
  were stamped on the wall clock and read on the frame's; a minute ahead, the rig never painted
  one. The ruling: one clock, the frame's; notes are stamped at the next paint (ui `sayNote`).
  On the wall clock a note would then vanish 6 s of real time after it was said: the same
  class again under load. So the scenario clock is the run's start plus its ticks: a note shows
  until a tick past 6 s. Of 184 scenarios, the same 16 frames changed (the notes now shown,
  listed in the goldens' commit) and nothing else; no scenario waited on the clock moving.

## frame-is waits for the lanes (2026-11-27)

- **Problem:** since Stage 0 part 3 (f653336b) a list's scrollbar ticks are placed again over
  several frames after its heights move. A `frame-is` taken right after background work landed
  could see them mid-placement, so single scenarios had been patched with
  `wait asked == false`. (loop-demo `11-draft`, the land failure that started this, is
  a different cause: see the next entry.)
- **Ruling:** `frame-is` first paints frames, at most 256, until no list the last frame painted
  has ticks left to place (`ui.Workspace.LanesSettling`, from `view.List.LaneSettling`). After
  256 frames it fails: "never settle" is a real bug. The step does not change the `asked` probe.
- **Why the lanes and not `Dirty`:** a frame can ask for a next one for other reasons. mb-undo's
  `redone` golden shows a strip note that the next frame clears. Waiting on `Dirty` would change
  that golden, and the class here is the ticks. The two `wait asked == false` patches are gone:
  without them the old rig failed loop-demo `07-marked` and mb-500 `open` 5/5, and the new rig
  passes 5/5.

## loop-demo 11-draft: lane ticks follow the wrap estimates (2026-11-27)

- **Cause 1 (fixed):** with soft wrap on, a line never painted at its current text and width
  counts as one row (view/wrap.go). At `11-draft` only NOTES.md's first line is on screen.
  Whether its next lines, two of them wider than the pane, were still at that guess depended
  on what an earlier frame had painted, so on the load. **Ruling (manager):** the golden may
  change once, to a deterministic value. **Fix:** view/listwrap.go has each List frame lay out
  64 more lines of its kept editors' windows, wherever they are. The heights reach the laid
  out counts whatever was painted. The lane counts as settling until they do, so `frame-is`
  waits for it. `11-draft` was regenerated (lane column only).
- **Cause 2 (open, for reviewcomp):** when an item changes, ui/reviewcomp/project.go keeps
  "the lines the reader had" (the old excerpt's context counts). It reads those lines from
  the old excerpt at the document's *current* revision, not from what was painted. When the
  open NOTES.md merged the agent's write before the review rebuilt, the old excerpt already
  covered lines 0-4 and the new one kept before=1/after=0 (window 0-4). Otherwise it took the
  3/3 default (window 0-5). With a 0-500 ms loader delay that happens about 1 run in 10 (4 of
  45); 30 normal runs pass.
- Dropped suspect (2026-12-05, t3/land-flakes): loop-demo 11-draft twice missed the review list's
  change tick on row 15 (col 119) beside its painted wash, in check fast's serial phase; not
  reproduced (0/80 alone with -cpu 1 or 16 burners, 0/6 whole TestScenarios with 12), and frame-is
  settles marks and lanes first. The unproven path: fileTint.diffAt returns nil to a later caller
  whose snapshot is older than t.asked (rev < t.asked), so a lane asking after a newer paint gets no
  spans.
