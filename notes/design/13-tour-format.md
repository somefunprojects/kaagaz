# 13. The tour format, and editor views a harness can compose

Written 2026-11-20 by Claude. Design only, no production code. `ARCHITECTURE.md` and
`RULINGS.md` win where this note disagrees. It builds on note 06 §8.2, §8.3 and §9 (tours),
note 07 §7 (fenced items in one markdown buffer), note 11 §4, §5 and its addendum (the harness
port, references, "one format serves tours, show me and the button"), and R4, R14, R25, R26.
It replaces the fence syntax of note 06 §8.2 where they differ, and says where.

Labels: **exists** = code in this repo today; **planned** = in a note, not built; **guess** = an
assumption about the harness or the phone apps that nobody has confirmed.

Scope, as corrected by Piyush on 2026-11-20: "show me" is a harness feature that places several
views side by side. The editor supplies some of those views (code, a tour, a review, a log as
text); the harness supplies the rest (a Grafana web view, a dashboard). So this format holds
only what an editor view shows. Charts, metrics and data tables are not in it.

## 0. One screen

**What a tour is.** One markdown file: a title, a one-line answer, then a short ordered list of
places in code to look at, each with at most one sentence saying why. It is one pane of a "show
me" layout, or the whole of a code tour. The same file serves a tour of a change, the code part
of "show me", the references of one agent message, and a tour saved in a repo.

**The format in six lines.**
1. Ordinary markdown carries what markdown has a word for: `#` title, `##` stops (the order),
   paragraphs, lists, links, and `path:line-line` citations in backticks.
2. Five fenced kinds carry the rest: `code`, `diff`, `claim`, `log`, `question`.
3. Every fence has one grammar: `key: value` lines, a blank line, then an optional payload (the
   captured text, the options). An unknown kind or key degrades to a readable code block.
4. The agent writes names, never hashes: `path`, `symbol`, `lines`, and one `expect` line. The
   editor checks them at hand-over and **packs** the tour: it fills each payload with the text
   it found and stamps the file hash and time. The packed text is the durable anchor.
5. Things the harness shows (a latency panel, a full log) are referred to by an opaque labelled
   link, `[the latency panel](pane:latency)`. The editor draws the label and hands the link back
   to the harness. It never renders, fetches or interprets it.
6. Nothing in a tour is executed or fetched by the editor. A claim about code is re-checked
   only through a closed set of the editor's own queries.

**Budgets** (§3): a required answer of at most 30 words; at most 7 stops and 12 items; 40 words
per prose block and 300 in all; 30 lines per code excerpt; 15 per log excerpt. Over budget is
collapsed and counted in place, never dropped, and both reader and agent are told.

**Acting** (§4): every action (comment, answer, "more on this", an edit he made) is an entry in
one batch that goes to the session that made the tour. No action starts a new job.

**Honesty** (§5): every excerpt shows one of eight states; every log excerpt shows its source,
query, time range and age exactly as handed in; a claim shows what the agent said beside what
the editor counted.

**Composition** (§7): every editor view is opened by one call, has an identity the harness
chose, reports where its references want to open, and hands back what it does not own. The
editor never talks to a log or metric provider.

**Where this is weak, plainly.**
- Collapsing hides a bad tour; it does not make it good. The guidance in §9 and the warnings
  returned to the agent are the only levers on quality, and the budget numbers are guesses.
- Side by side with a web view in one harness window is not possible today as literal
  embedding: Fyne and Gio each own the window (note 11 §4.1). §7.5 says what is possible.
- Everything about the harness (environment variables, routing a batch to an idle session, the
  queue, the button, the layout) and about the phone apps is a guess.
- "20 call sites" re-checked with no language server is a count by name, not by type.
- The agent writes against text it read seconds before hand-over. Only `expect` catches an edit
  made in that gap.
- Almost nothing needed to render this exists yet (§10). A read-only version is cheap; the live
  version waits for the composite document (M4).

**Open questions for Piyush** are in §12 (five).

## 1. Design rules

| Rule | Because |
|---|---|
| T1. Markdown first; a fence only where markdown has no word | An agent writes markdown fluently in one pass; a person reads it raw |
| T2. One fence grammar for all kinds | One thing to teach, one parser, one failure mode |
| T3. Names from the agent, hashes from the editor | Models garble hashes and line numbers; they are good at names and at quoting one line |
| T4. A payload is what was true when written; live state is fetched | Note 07 §7.2 rule 5, kept: no status ticks in the file |
| T5. Unknown degrades to readable text, and is reported | A new renderer and an old one can both show the file |
| T6. The reader is never blocked by the author's mistake; the author is always told | Nothing is rejected outright, and `dt show` returns every problem |
| T7. Never drop, never guess, never execute, never fetch | R14, note 11 §4.6, R9 |
| T8. What the editor does not own, it labels and hands back | Panes, providers, refresh, processes belong to the harness |

## 2. The file format

### 2.1 Shape

```
tour        = [front] title answer *( stop / block )
front       = "---" NL *( header-line NL ) "---" NL
title       = "# " text NL                       exactly one
answer      = paragraph                          the first block after the title
stop        = "## " text NL                      a step; order is file order
block       = paragraph / list / fence
fence       = FENCE kind [ " {#" id "}" ] NL header [ NL payload ] FENCE NL
FENCE       = three or more backticks; the closer matches the opener
kind        = "code" / "diff" / "claim" / "log" / "question"
header      = 1*( header-line NL )               ends at the first blank line
header-line = key ": " value  /  "# " comment
key         = lowercase letters and "-"
value       = the rest of the line; one pair of surrounding double quotes is removed
payload     = every line up to the closing fence
```

- The file is CommonMark. Nothing here adds grammar to markdown.
- Front matter is optional. The agent writes at most `tour: 1` and, for a change tour, `covers:`.
- Stops are optional. A tour with no `##` is one unnumbered list (the references of a message
  usually are). Only `#` and `##` have meaning; a deeper heading renders as a bold line.
- Stops are numbered by the renderer, never in the text, so reordering is a clean diff.
- Values have no escapes, no nesting and no continuation lines. A fact that needs two lines is
  a payload or a paragraph.
- A header line `# stamped` separates what the author wrote (above) from what the editor wrote
  (below). The author never writes below it.
- `{#id}` is optional and normally added by the editor.
- Raw HTML is shown as text. A markdown table is shown as aligned monospace text (free; no grid
  widget). An image is shown as its caption and path, with "open" handed to the system; the
  editor draws no images in version 1.

Front matter keys:

| Key | Written by | Meaning |
|---|---|---|
| `tour` | agent | Format version, `1`. A file named `*.tour.md` needs no front matter at all |
| `covers` | agent | Makes it a change tour: `turn`, `session`, or `git:A..B`. Turns on the coverage line (§5.4) |
| `about` | harness | `message` or `turn`: this tour explains that text; "open in chat" goes there |
| `session`, `turn`, `message` | stamped | Who made it, from the environment (§6.1) |
| `at` | stamped | Hand-over time. Agents do not know the time; the editor does |
| `rev` | stamped | Commit at HEAD plus `+dirty` when the tree differed. A label, not the anchor |

### 2.2 Prose, citations, links, pointers to other panes

- **Prose**: paragraphs and lists. Inline `code`, bold, italic and links are styled.
- **Citation**: a backticked `path`, `path:12`, `path:12-40` or an exact symbol name is a chip.
  It resolves by the strict rules of note 11 §5. Activating it is a reference like any other
  (§7.3): it opens as a peek below the paragraph, or wherever the harness routes it. One that
  does not resolve stays plain text. This is the convention agents are asked to use in chat,
  so a tour and a message cite alike.
- **Link out**: `[text](https://...)`. Shown with its host; opened in the browser only on an
  explicit action; never fetched or previewed.
- **Pointer to a harness pane**: `[the latency panel](pane:latency)`. Everything after `pane:`
  is opaque to the editor. It draws the label as a chip; activating it sends the link and label
  to the harness (§7.4), which focuses, flashes or opens whatever it means. With no harness
  listening the chip reads "not shown here". In any other markdown viewer it is a dead link
  with a readable label. The names come from the layout the harness and the agent agreed on;
  the editor does not know them.

### 2.3 `code`: a live excerpt

| Key | | Meaning |
|---|---|---|
| `path` | required | Workspace-relative |
| `symbol` | one of these three | Exact name, as in `Type.Method` or `pkg.Func`. Preferred: it survives edits above |
| `lines` | | `40` or `40-58`, 1-based, inclusive. A hint when `symbol` or `expect` is present |
| `expect` | | One line that must be inside the excerpt. The agent's cheap proof of what it read |
| `view` | optional | `live` (default; editable, follows the file), `pinned` (the text as written, read-only), `diff` (what changed since written) |
| `label` | optional | At most 80 characters, dim in the header. In a references tour, the phrase that cited this place |
| payload | optional | The text as written. Normally filled by the editor when it packs. If the agent writes it, it is a quote and is checked |
| stamped | editor | `hash: sha256:...` of the file, `at-lines:` the range found, `state:` what was found at hand-over |

Lenient input, as note 06 promised: a first line that is a bare citation (`internal/x.go:10-20`)
is read as `path` and `lines`.

**When the code has moved or changed since**, the default is: follow it and say so (§5.2).
`view: pinned` is for when the author's point is about the old text ("the bug before the fix").
The reader can switch between the three views on any excerpt with one key.

Differences from note 06 §8.2: `context:` is dropped (the window is the lines given or the
symbol's extent; the reader grows it with `+`, `]`, `z`); the stamp is the packed text plus a
file hash instead of a quote hash and a first line; an unknown key is a warning, not an error.

### 2.4 `diff`: a change between two states

| Key | | Meaning |
|---|---|---|
| `path` | required | |
| `symbol`, `lines`, `expect` | optional | Narrow to one place, on the newer side. Without them: every hunk in the file, under the budget |
| `from` | default `base` | The older state |
| `to` | default `work` | The newer state |
| payload | optional | Unified diff as captured; filled on pack |

States: `base` (the commit the session's worktree was created from, R25), `turn` (the tree when
the authoring turn started; needs the harness's boundary event, otherwise "not available"),
`head` (the commit at HEAD), `work` (the working tree now; live), `git:<id>`. The header names
both states in words: `base (3f9c2e1) → working tree`. Hunks come from the ledger's own diff
(R22), never from the payload when the workspace is at hand.

A fence opened with `diff` whose first line is not a known `key: value` (an agent pasted a raw
unified diff out of habit) is shown as a plain code block labelled "pasted diff, not checked".

### 2.5 `claim`: a statement about code, with its evidence

| Key | | Meaning |
|---|---|---|
| `say` | required | The claim, at most 20 words |
| `check` | one of | A query from the closed set below. The editor re-runs it |
| `cmd` | these | A command the agent ran. Shown; **never run by the editor** |
| `got` | optional | What the agent saw: a number or a few words |
| payload | optional | Captured output, at most 20 lines |

The closed set (version 1):

| Query | Result | Evidence shown when opened |
|---|---|---|
| `refs SYMBOL [in GLOB]` | count | the call sites, as compact excerpts |
| `grep REGEX [in GLOB]` | count | the matching lines (RE2) |
| `files GLOB` | count | the paths |
| `symbol NAME` | the declaration line | the declaration ("accepts a single id" shows the signature) |
| `changed [GLOB] [from STATE to STATE]` | files and lines changed, from the ledger | the units, in review order |
| `test NAME` | latest result the harness reported | the failure excerpt, with its age |

A glob starting with `!` excludes. Rendering: one line, `say`, then the verdict:
- `checked now: 20` when the re-run agrees with `got`;
- `agent said 20 · now 23` when it does not (both shown);
- `said by the agent, not re-checked` for `cmd`, for an unknown query, or with no workspace at
  hand, with the hand-over time.
The evidence is a collapsed group with the real count; opening it is "show me the 20".
A claim about a metric is not a claim in this sense. It belongs in prose with a pointer to the
pane that shows the metric.

### 2.6 `log`: a short excerpt of log or other text

The editor never talks to a log or metric provider (there are many: cloud providers',
vendors', self-hosted ones such as VictoriaLogs and VictoriaMetrics). The lines
are handed in by the agent or the harness, with a provenance label the editor displays and
hands back unchanged.

| Key | | Meaning |
|---|---|---|
| `source` | required, first | Name of where it came from, as the author or harness words it: `victorialogs`, `task t-81`, `kubectl logs` |
| `query` | optional | The query or command, verbatim |
| `range` | optional | The time range asked for, verbatim |
| `at` | wanted | When it was captured |
| `pane` | optional | Opaque: the harness pane or view that holds the full text. "Open full" hands this back |
| `refresh` | optional | Opaque handle. The editor shows "refresh" and hands the handle to the harness; it never acts on it |
| payload | required | The lines, at most 15 shown |

- The four provenance fields are text to the editor. It prints them in one dim line and never
  parses, normalises or completes them.
- `source` must be the first line. A `log` fence that starts otherwise is an ordinary code
  block (agents write plain `log` fences out of habit).
- Paths, `file:line` forms and stack frames in the payload become references by the matchers
  of note 11 §6.2. This is what makes a log excerpt worth having in an editor view.

Whether the full log is an editor view is §7.2.

### 2.7 `question`: a decision for the reader

| Key | | Meaning |
|---|---|---|
| `ask` | required | One question |
| `why` | optional | What hangs on it, at most 25 words |
| payload | required | Two to four lines, each `- option`, at most 12 words each |
| stamped | editor | `answer:` the option number and any words he added |

A question is an item in his queue from hand-over until answered (§4). Free text is always
possible beside the options.

### 2.8 Example: a tour of a change

Names in the three examples are illustrative.

````markdown
---
tour: 1
covers: turn
---

# Cache keys for batch lookups

Batch lookups now use a new `cache.KeyForIDs`. I left `cache.Key` alone because changing it
touches 20 call sites. Keep or change is your call.

## The decision

```claim
say: `cache.Key` has 20 call sites outside tests
check: refs cache.Key in !**/*_test.go
got: 20
```

```question
ask: Keep the new function, or change the signature of `Key`?
why: Changing it removes a near-duplicate but edits 20 call sites in 11 files.

- Keep `KeyForIDs` beside `Key`
- Change `Key` to take a slice and delete `KeyForIDs`
```

## What changed

The caller that needed a slice. It used to call `Key` once per id.

```diff
path: internal/flerkin/lookup.go
symbol: Flerkin.Lookup
```

The new function. Check the sort: the key must not depend on request order.

```diff
path: internal/cache/key.go
symbol: KeyForIDs
expect: slices.Sort(ids)
```

## Why not the existing one

This is the signature the 20 callers depend on.

```code
path: internal/cache/key.go
symbol: Key
```
````

### 2.9 Example: the code pane of "show me why p95 latency went up"

The harness shows a Grafana panel it calls `latency` and a full log view it calls `gateway-log`
beside this tour. The tour points at both and renders neither.

````markdown
---
tour: 1
---

# Why p95 latency went up

`Router.Resolve` rebuilds the route table on every request since the 13:05 deploy, because that
change inverted the cache check.

## What happened

p95 doubles at the deploy marker on [the latency panel](pane:latency) and stays there.

## The cause

The condition is inverted: a warm cache now takes the slow path.

```code
path: internal/route/resolve.go
symbol: Router.Resolve
expect: if r.table != nil {
```

The slow path it falls into. It compiles every route pattern.

```code
path: internal/route/table.go
symbol: buildTable
lines: 40-71
```

## Proof

One request after the deploy. The build runs inside the request.

```log
source: victorialogs
query: {app="api-gateway"} | trace_id:"7f3a9c"
range: 2026-11-20T13:51:00Z/13:52:00Z
at: 2026-11-20T13:53Z
pane: gateway-log

13:51:07.412 GET /v1/orders/881 start
13:51:07.413 route.buildTable begin routes=1842 internal/route/table.go:44
13:51:07.601 route.buildTable end 188ms
13:51:07.604 GET /v1/orders/881 200 192ms
```

```claim
say: The inverted check came in with the 13:05 deploy
check: changed internal/route/resolve.go from git:8c1d2aa to git:4f2a1c9
got: 1 file, 1 line
```

```question
ask: Fix it now?
why: One line; the route tests cover both paths.

- Yes, flip the check and add a test for the warm path
- No, I will look first
```
````

### 2.10 Example: the references of one agent message

Written by the model behind the harness button (§6.3), or built by the editor with no model from
strict extraction. No stops: the order is the message's.

````markdown
---
tour: 1
about: message
---

# Where a disk change meets unsaved typing

The message is about three places: where a disk change enters an open buffer, where the merge
refuses, and the test that holds the refusal.

```code
path: view/external.go
symbol: Document.MergeDisk
label: "brings a disk change into the open buffer as an agent edit"
```

```code
path: view/merge3/merge.go
symbol: Merge
expect: return Conflict
label: "refuses on contact with unsaved typing"
```

```code
path: ui/disk_conflict_test.go
symbol: TestDiskConflictIsShownNeverMerged
label: "the test that holds it"
```

```claim
say: Overlapping edits are never joined silently
check: test TestDiskConflictIsShownNeverMerged
got: pass
```
````

## 3. Budgets

Enforced by the renderer, stated to the agent (§9), and tightened or loosened only in the
reader's settings. A tour cannot change them.

| Thing | Limit | Beyond it |
|---|---|---|
| Answer | Required. One paragraph, at most 30 words | Missing: the header reads "no answer given". Long: cut at 30 with "+N words" |
| Stops | 7 | The rest fold into one line, "4 more stops" |
| Items (fences) | 12 in the tour, 4 in a stop | The rest show as header lines only, under "9 more items" |
| Prose block | 40 words. One before each item, one after a stop heading | Folds at 40 words: "31 more words". Extra paragraphs fold into "2 more paragraphs" |
| Prose in total | 300 words | Later blocks fold to their first line |
| Code excerpt | 30 lines | 30 lines around `expect` or the focus; "46 more lines" above and below |
| Diff excerpt | 40 changed lines | Later hunks fold to "+120 −44 in 6 hunks" |
| Log excerpt | 15 lines | "85 more lines"; "open full" if it names a pane |
| Claim | 20 words; evidence closed by default | Evidence shows its count |
| Questions | 2, with 2 to 4 options | A third folds; the queue still counts it |
| Table in prose | 12 rows | "28 more rows" |
| File | 400 lines or 64 kB | The rest is one item, "1,500 more raw lines, open as text" |

Rules:
- **Collapsed, counted, in place, never dropped.** One key opens a fold; another opens all.
- The tour's header shows the excess in one dim phrase: `over budget: 9 items, 140 words`.
  That is the reader's signal that the author did not select.
- `dt show` returns the same list to the agent, one line per problem (§6.1), so it can fix the
  tour in the same turn.
- Not counted: the coverage tail of a change tour, the evidence inside a claim, peek items the
  reader opened. Those are the editor's, not the author's.
- The first screen always holds the title, the answer and the numbered list of stops.

This softens note 06 §8.3, which rejects an over-budget change tour. Reason: T6. A rejected tour
sends him back to chat to wait, which is failure one of an earlier prototype.

## 4. Acting in place

Everything he does to a tour that the agent should know about becomes an **entry in one batch**
(note 03: sealed, queued, at most once, R1). The batch's target is the session stamped in the
tour's front matter. Each entry names the tour (path and id), the block (id, kind and stop), and
for a place in code the file, range and quoted text, so it reads correctly even as plain text
typed into a terminal agent (R26).

| Action | Locally | Entry sent | To whom, when |
|---|---|---|---|
| Comment on a block, on lines of an excerpt, or on log lines | A comment anchored to the block, or an ordinary file comment anchored in the real file (**exists**: `comments/`) | The comment with its anchor and quote | The tour's session, when he sends the batch |
| Edit a live excerpt | An ordinary edit of the real buffer by the human actor; saved like any edit | One line per edited excerpt with the small diff, added automatically, so the agent is not blind to it | Same batch. If he sends no batch nothing is sent; the file on disk is the truth either way |
| Answer a question | The block shows the answer; the queue item clears | `answer` with the option and his words | Same batch. With nothing else pending, answering offers "send now" |
| More on this | Marks the block | `more` with optional words | Same batch. The agent replies by rewriting its tour file and running `dt show` again; the view updates in place and marks new blocks (§6.1) |
| Mark seen | A mark on the block, kept per reader, keyed by the block's content | Nothing per mark. The batch ends with one line: "seen 7 of 9; not seen: stops 4, 5" | Also reported to the harness as a count (§7.4) |

Before asking the agent, "more" has an instant local form that needs nobody: grow the excerpt
(`+`, `]`, `z`), open a claim's evidence, peek a cited symbol.

How the three named failures are answered:
- *Could not edit in place.* A `code` excerpt is the real buffer. Tour prose is his to edit too
  (it is a file); that sends nothing.
- *Acting spawned a job with no context.* No tour action creates a session. The target is the
  session that wrote the tour, which has the tour in its own transcript. If that session is
  gone, the editor says so and offers two things: hold the batch, or send it to a session he
  picks with the packed tour attached. It never picks for him.
- *500 lines dumped on the surface.* §3.

Seen is not reviewed. Marking a `diff` block seen never marks a ledger unit reviewed (R14).

Weak: a batch for a session idle for an hour assumes the harness can wake it and that its
context still holds the tour. **Guess.** If not, "context kept" degrades to "the packed tour is
attached", and the view must say which happened.

## 5. Resolution and honesty

### 5.1 Hand-over: check, then pack

When a tour arrives, the editor resolves every `code` and `diff` block against the workspace:
`symbol`, `lines` and `expect` must point at one place. If they agree, the anchor is firm. Then
it **packs**: it writes the text it found into the payload and stamps the file hash and the
state. The packed copy is the editor's (its tour store, per session); the agent's file is not
rewritten, because the agent may rewrite it itself for "more". "Keep" writes the packed copy
into the repo.

If the agent supplied a payload, it is a quote: it is compared with the file, and a mismatch is
the state `quote differs`, shown as a small diff between what the agent wrote and what is there.
That catches code written from memory.

Honest limit: "the revision it was written against" is really "the text at hand-over". An edit
between the agent's read and the hand-over is caught only by `expect` or a supplied payload.
With the harness's turn snapshots (note 11 §4.4, **planned**) the editor resolves against the
authoring turn's snapshot and the limit goes away.

### 5.2 Later: the same tour against a workspace that moved on

Every open of a tour re-resolves each excerpt from its packed text and hash.

| State | Meaning | Shown as |
|---|---|---|
| `exact` | File hash equal, or the packed text sits at the stamped lines | Live excerpt, no mark |
| `moved` | The packed text is found once elsewhere (other lines, or a renamed file the ledger follows) | Live excerpt, a faint "moved" |
| `changed since` | The place is found by symbol or by mapping through a diff, and its text differs | Live text, the difference from the packed text one key away; `view: pinned` shows the packed text with "changed since" |
| `quote differs` | The agent's own payload never matched | Both, as a diff |
| `ambiguous (n)` | Several places fit | One collapsed item listing them; he picks |
| `unverified` | No packed text, no `expect`, only a line number against a file that has changed | The lines, labelled |
| `deleted` | The file or the range is gone | The packed text, read-only |
| `not found` | Nothing fits and nothing was packed | One line with the path and symbol as written |

These are note 11 §5.3's states with `moved` and `quote differs` added and `corrected` folded
into the hand-over check. The line under the answer counts them when any is not `exact`:
`9 items: 7 exact, 1 changed since, 1 not found`. A miss keeps its place in the order.

### 5.3 Captured text

- A `log` block always shows its provenance line as handed in, plus an age the editor computes
  from `at`: `victorialogs · {app="api-gateway"} | trace_id:"7f3a9c" · 13:51–13:52 · captured
  22 min ago`. Without `at`: `capture time unknown · delivered 14:02`. The label says
  "captured", never "verified": the editor cannot check a provider it does not talk to.
- A reference inside a log line resolves against the workspace now. If the log names a line
  and the file has changed since `at`, the reference says "log is older than this file".
- A claim with a `check` is re-run when the tour is opened and on demand, not while he reads
  (rule A1 of note 11: nothing changes unless he acted).
- Refresh is never done by the editor. It hands the opaque handle to the harness (§7.4). New
  text arrives as an updated tour or view; old lines stay visible until seen.

### 5.4 A change tour cannot hide a change

With `covers:`, the line under the answer says what the tour leaves out, from the ledger:
`shows 9 of 31 changed units · 22 not in this tour`, and the rest follow as the coverage tail of
note 06 §8.2 in the ledger's order. The tour is the agent's selection; the tail is the editor's
completeness. With no ledger at hand (a phone) the line reads "coverage not checked here".

## 6. Delivery

### 6.1 The control channel: `dt show FILE`

`dt` speaks the socket of note 11 §4.5 (**planned**, slice S5). Proposed names; none exist:

| Variable | Set by | Meaning |
|---|---|---|
| `DT_SOCKET` | harness, or the editor's default path | Where the editor listens |
| `DT_SESSION`, `DT_TURN` | harness | Stamped into the tour; the batch's return address |
| `DT_WORKSPACE` | harness | The session's worktree root; default: the repository enclosing the current directory |
| `DT_TOUR_DIR` | harness | Where transient tours are written: a per-session directory **outside** the worktree |

Transient tours live outside the worktree because a file the agent leaves in the tree is a
change the ledger must report (R25).

`dt show FILE` checks, hands over and returns at once; it never waits for the reader.
- Output: one line `shown: 9 items, 2 warnings`, then one line per problem with a code, the
  block and the numbers: `prose.too_long block=4 words=71 max=40`,
  `anchor.disagree block=6 symbol=40-58 expect=112`, `key.unknown block=2 key=contxt`.
- Exit status: 0 shown clean; 1 shown with warnings; 2 not a tour (no title, or nothing parses);
  3 no editor reachable. On 3 the file stays put and the agent is told to give its path in its
  message, so the harness or the reader can open it later.
- `--id NAME` names the view (§7.1). The default is the session plus the file path, so running
  it again on the same file updates the same view. Blocks are matched by `{#id}` when present,
  otherwise by kind and target; unchanged blocks keep their seen marks, changed and new ones
  are marked "new". Weak: matching without ids can take an edited block for a new one. The cost
  is a lost seen mark, never lost content.
- `dt show --check FILE` validates without showing. `dt pack FILE` writes the packed form to
  standard output for a reader with no workspace (§8).
- `dt text FILE --source S [--query Q --range R --at T --refresh H]` opens a text view (§7.2)
  on content the agent hands over.

**Does it open by itself?** Rule A1 says nothing appears unless he acted. A tour that is part of
a "show me" he asked for is placed by the harness. Any other tour waits as a count. With no
harness, a tour opens if the side pane is not focused and otherwise waits. Question 1.

### 6.2 Through the harness

Note 11's `Show` gains a tour source: a file path or the text itself, with session and turn.
The harness hands over the same file an agent would hand to `dt show`. For a terminal agent
with no environment variables, the agent names the file in its message and the harness (or the
reader) opens it.

### 6.3 The harness button: "ask a model what this message is about"

The harness gives a model the message, the turn's diff and read list (as candidates, note 11
addendum) and the guidance of §9, and asks for one tour file as the whole reply. It adds
`about: message` and passes the text to `Show`. The editor treats it like any tour: check, pack,
budgets. If the reply does not parse, the editor shows the no-model list instead (strict
extraction, in message order, as in §2.10) with one line saying why. So the button can be slow
or wrong and the reader still has the instant tier.

Guess: that the harness can run a model call outside a session and hold the turn's diff.

### 6.4 A file in the repo

`.doctalk/tours/NAME.tour.md` (note 06 §9), packed. Opening it in the editor renders it. With
no stamped session, the batch target is the active session, and each entry carries its quote so
it stands alone. Packed text makes a saved tour readable on GitHub and by someone else without
the editor, and it is a better anchor on another machine than a hash. The cost is larger diffs
when someone re-pins. `pane:` links in a saved tour are dead outside the layout that named
them; they show their label. Question 4.

## 7. Composition: editor views in a harness layout

The harness owns the layout. The editor is one kind of view in it, several times over. This
section says what the editor exposes; it does not design the harness's layout format.

### 7.1 One call per view, with an identity

Note 11 §4.3's `Show` is the one call. Its request already has a caller-chosen `ID`; that is the
view's identity. The kinds:

| Kind | Source | Editable | Exists? |
|---|---|---|---|
| File | A `Ref`: path and range | Yes | Planned (S5) |
| Tour | A tour file or its text | Excerpts yes | New in this note |
| Review | A scope; the editor builds the ledger itself | Head lines yes | Planned (M2, S5) |
| Refs | An ordered list of `Ref` | Yes | Planned (S7) |
| Text | Content handed in, with provenance (§7.2) | No | New in this note |

What an identity gives the harness: `Show` again with the same ID focuses or updates that view
and nothing else; every event from the view carries the ID; a link between views names IDs.
Note 11 deliberately left out "close" and "move". A harness that owns the layout needs one
addition, `Close(ID)`. It still does not set selections, scroll, or inject text.

### 7.2 The text view, and whether a log belongs in the editor

**Yes for showing text, no for getting it.**

Why a log should be an editor view:
- The text view is built for large read-only text (the rope and row tree already handle files
  of hundreds of megabytes); a web log viewer is the wrong tool for a 50 MB test output.
- References are the point. `file:line`, stack frames and test names in a log resolve to code,
  with the honest states of §5.2, and open in a code view. No provider's viewer can do that.
- Log lines take comments, so "this line is the problem, that one is noise" goes into the same
  batch as comments on code.
- Search, selection and keys are the same as everywhere else in the editor.

Why not more than that:
- The editor never queries, tails or authenticates to a provider. Content is handed in by the
  agent (`dt text`) or the harness (`Show` with kind Text).
- Field filters, histograms and query builders are the provider's interface. When he wants
  those, the harness shows the provider's own page in a web pane.

A text view takes:
- **content**: bytes handed in whole; or a handle the harness holds, read by byte span through
  note 11's `Output` call; or appended by the harness as a stream grows. The editor does not
  keep it after the view closes.
- **a provenance label**: source name, query, time range, capture time. Displayed in the
  header as given, and returned unchanged in every event and batch entry about this view.
- **an optional opaque refresh handle**: the editor shows "refresh" and hands the handle back.
  The harness acts on it and calls `Show` again with new content.
- a hint that it is a log (line-oriented, no wrap by default, timestamps dimmed).

A `log` block in a tour is a 15-line cut for the argument; its `pane:` key points at the full
view. Whether that full view is an editor text view or a provider page is the harness's choice
and invisible to the tour.

### 7.3 Links between views

Every reference in every view (a citation chip in tour prose, `path:line` in a log, a call site
in a claim's evidence, go-to-definition) produces the same thing when activated: a `Ref` and
the ID of the view it came from.

Routing, in order:
1. If the `Show` that opened the view named a **target view ID**, the reference opens there
   (a `Show` of kind File on that ID). A log view wired to a code view is this case.
2. Otherwise, if the harness subscribed as router, the editor emits `OpenRef{from, Ref}` and
   the harness decides which pane, then calls `Show`.
3. Otherwise the editor's own default: a peek item in a tour, the other pane elsewhere.

The harness decides which pane; the editor decides what the place is and what state it is in.
A reference is resolved before it is routed, so the harness can be told "not found" instead of
opening an empty pane.

### 7.4 What the editor hands back

Added to note 11 §4.3's events (all carry the view ID):

| Event | When | The harness does |
|---|---|---|
| `OpenRef{from, Ref, state}` | A reference was activated and no target was named | Picks a pane, calls `Show` |
| `PaneLink{from, href, label}` | A `pane:` pointer or a log's `pane` was activated | Whatever the link means to it |
| `RefreshAsked{view, handle, provenance}` | He asked to refresh a log block or text view | Re-queries its provider, calls `Show` again |
| `Question{view, id, ask, session}` and its clearing | A tour with a question arrived; it was answered | Puts it in his queue; removes it |
| `TourProgress{view, seen, total}` | Seen marks changed | A badge |
| `Focus`, `ViewClosed`, `BatchState` | As in note 11 | As in note 11 |

### 7.5 What a "show me" layout needs from us

For each editor pane in a layout, the harness needs to state: the kind; the source (a path and
range, a tour file, a review scope, or text with its provenance); an ID; optionally the ID of
the view its references open in; optionally a title. For its own panes it needs only a name, so
that a tour can say `pane:NAME`. The agent that answers "show me" writes those names once and
uses them in the tour's prose.

What the editor can tell the harness to help it lay out: a minimum useful width per view (about
60 columns for code, 80 for a diff, 45 for a tour), whether a view is read-only, and the count
of unresolved items before anything is shown (`Resolve`, note 11).

**The hard fact.** The harness is on Fyne and the editor on Gio; neither can draw inside the
other's window (note 11 §4.1). So "a Grafana view next to editor views" has three real forms:

| Form | What it takes | Cost |
|---|---|---|
| a. One editor window beside the harness window; the editor arranges its own views inside it from the IDs and a simple order the harness gives | Lifting note 11's two-pane limit to "the views the harness asked for, in a row or column" | Small. Two windows, not one surface |
| b. One borderless editor window per view, positioned by the harness over its own layout | Window-management tricks on each platform | Fragile; focus and input methods suffer |
| c. The harness's surface moves onto the editor's port | Note 11 question 1, arrangement C | Large; the only literal embedding |

Recommendation: (a) now. The interface above is the same in all three, which is the reason to
fix it first. Question 2.

## 8. Phone

A phone has no workspace and no editor engine, so it reads the **packed** form. Three levels,
one file:

| Reader | Gets |
|---|---|
| The editor | Live excerpts, re-checked claims, routed references, every action |
| A tour-aware phone view | The packed tour, static but answerable |
| Any markdown viewer | Readable text: prose, and code, diffs and logs as code blocks |

On a narrow touch screen a "show me" layout cannot be side by side. It becomes a sequence: the
tour is the spine, and each `pane:` pointer is a button that brings that pane forward (the
harness's app does this; guess).

| Element | Phone |
|---|---|
| Answer, stops, prose | One column. The first screen is the answer and the list of stops |
| `code` | Packed text, read-only, with "as of 14:02" and the state at pack time. Long lines scroll sideways. No editing, no growing |
| `diff` | Unified only |
| `claim` | The verdict as of pack time with its age; evidence as a list. No re-check |
| `log` | As packed, with its provenance line; references are plain text unless the cited lines were packed too |
| `question` | Options as large buttons. **The phone's best action** |
| Comment, more, seen | On a whole block (long press). No line ranges |
| Sending | The same batch, through the harness |

Absent: editing code, live resolution, "changed since" after pack time (the age label carries
that), peek, coverage.

Who packs when the laptop is shut: the resolver and packer must be free of the toolkit so that
`dt pack` can run on the machine that holds the worktree, a remote one included (it fits
`dtserver`, note 09). Guesses: that the phone apps are the harness's, render markdown, and can
take a small native view. Question 3.

## 9. Guidance for agents (draft for the skill, at most 250 words)

This is the judgment part, for the code tour and for how its prose refers to other panes. The
syntax goes beside it as a short cheat sheet (the tables of §2 and one example); that part is
mechanical and not counted here.

> **Show the answer, then only the code he must see.**
>
> A tour answers the one question he has right now. Work it out from the conversation; if two
> readings are plausible, pick the likelier.
>
> 1. Write the answer first: something he could act on if he read nothing else. If you cannot
>    write it, you are not ready to show anything.
> 2. Add an item only if, without it, he would decide differently or trust the answer less.
>    Three items is normal; seven is a lot.
> 3. Order by consequence: the decision or surprise, then the cause, then the proof. Never the
>    order you worked in. Never file order.
> 4. Before an item, at most one sentence: why to look, or what to check. Never say what the
>    code already shows.
> 5. A number about code is a claim. Give the check that produced it.
> 6. Metrics live in other panes. Point at them by name; do not copy their numbers.
> 7. If something is his call, ask one question with options.
> 8. Leave out what you did, what you tried, and anything "for completeness".
>
> Answer. Good: "`Resolve` rebuilds the route table per request since the 13:05 deploy; one
> inverted check." Bad: "I investigated the latency regression and found several issues."
>
> Pointer. Good: "p95 doubles at the deploy marker on [the latency panel](pane:latency)." Bad:
> "As the dashboard shows, latency went from 209 to 412 ms."
>
> Anything over budget is shown collapsed, with the count.

Why these, in the order I think each decides quality:
- **Answer first** is the test of whether the agent understood. Without it a tour is a
  transcript in nicer clothes. It is also the queue line and the phone notification.
- **The removal test** (rule 2) is the only selection rule a model can apply item by item. "Be
  concise" does not work; "would he decide differently without this" does.
- **Order by consequence** is the earlier lesson ("ordering right information"). Models default
  to the order of discovery, which is the order of a chat log.
- **Notes say why, not what** removes most words. Note 06's 60% overlap check can flag it.
- **Do not copy the pane's numbers** keeps one source of truth per fact: the panel is live, the
  prose would be stale.
- The last line tells the agent the budget is visible. Whether that changes model behaviour is
  a guess worth one experiment.

Later, a feedback loop: record which blocks he opened, deleted or asked more on, and give the
skill real examples from his own tours (note 06 §8.3).

## 10. What the editor must build for version 1

Mapping to note 06 §4.1's items. The composite document itself is **planned** (M4), not built.

| Element | Composite item | Rests on | Exists? |
|---|---|---|---|
| Title, stop | `Heading`; a stop is a `Group` | composite | No |
| Answer, prose, table as text | `Prose` | inline styling (a read-only subset of note 07) | No |
| `code` | `Excerpt`, mode Live or Pinned | resolver; anchors by quote and hash | Anchors: yes (`comments/`). Resolver, excerpts: no |
| `diff` | `Excerpt`, mode Diff | `review/diffcore`, ledger states | Diff and ledger: yes. As an excerpt: no (the review pane is flat text, R19) |
| `claim` | `Widget` plus a collapsed `Group` of excerpts | `changed`: ledger (yes). `grep`, `files`: project search (S3, no). `refs`, `symbol`: an index with no language server (S8, no). `test`: task events (S5, no) | Mostly no |
| `log` | A read-only `Excerpt` over a small owned buffer, with reference decorations | failure matchers and strict extractor (S5) | Text view: yes. Matchers: no |
| `question` | `Widget` (question card) | `agentport.Answer` and batches | Port and batch: yes. Card: no |
| Citation, `pane:` pointer | Inline chips in `Prose`; a peek `Excerpt` | strict extractor (S5); events | No |
| Comment, more, seen, edits | comment book, batch, outbox | `comments/`, `agentport/` | Yes for comments on files; block anchors and the seen store are new |
| Text view | Not a composite: a one-item read-only `DisplaySource` | text view; `Output` by span | View: yes. Provenance header, stream source: no |
| `dt show`, `dt text`, `dt pack`, `Show`, `Close`, events of §7.4 | - | socket (S5) | No |

New pieces, in the order I would build them, with rough sizes by analogy (not from a spike):

1. **`tour` package, no toolkit**: parser, checker with budgets, resolver glue, packer (about
   1.5k lines). Useful alone: `dt show --check` gives an agent feedback before any rendering
   exists, and `dt pack` gives a phone and GitHub something to read.
2. **Version 0, read-only**: the packed tour through the flat text view the review pane already
   uses (R19), with folds for budgets, references in logs made clickable, and block-level
   comments into the existing batch. No live excerpts. This is days, and it tests the format
   and the guidance on real tours before M4.
3. **The text view** with its provenance header and reference routing (about 0.8k). It needs no
   composite and is the first editor view a "show me" layout can use.
4. **Version 1, with the composite**: live `code` and `diff` excerpts, the question card, claims
   on `changed`, `grep` and `files`.
5. **With S8 and task events**: `refs`, `symbol`, `test` claims.

Left for later: more than two editor views in one window (§7.5 a); editing tour prose in the
rendered view (note 07, and R4's open point on who stores owned prose; until then "open as
text"); language-server-backed `refs`; the model-ordered change tour built from the ledger
skeleton (note 06 §8.3 stays the plan; this format is its output); images and diagrams; the
feedback loop of §9; a phone renderer.

R4 is not pre-empted: this note defines a file and says the editor writes only below
`# stamped` and into payloads. That holds whether owned prose ends up as one buffer or as block
patches.

## 11. Where the design is weak

- **Selection cannot be enforced.** A tour inside every budget can still show the wrong three
  things. Only the answer line makes that visible quickly.
- **The argument is now split across panes.** The tour says "see the latency panel" and cannot
  check that the panel shows what the sentence says. That is the price of not rendering
  metrics, and the reader's eyes are the only check.
- **`pane:` names are a contract nobody enforces.** A misspelt name is a chip that does nothing.
  The harness should report unknown names back to the agent; the editor cannot.
- **Two forms of one file.** Authored (no payloads) and packed look different, and a packed tour
  in a repo goes stale by design. The age label is the only defence.
- **`expect` is one line.** It proves the agent saw that line, not the thirty around it.
- **Counts by name.** `refs` with no language server over-counts shadowed names and misses calls
  through interfaces. The verdict line must say "by name".
- **The closed query set will feel small.** The pull will be to add "run this command". That
  breaks T7. Question 5.
- **Provenance is the author's word.** The editor prints `source`, `query` and `at`; it cannot
  know they are true. Content from the harness is more trustworthy than content from `dt text`,
  and the header should say which handed it in.
- **Updating in place** depends on block matching that can be wrong without ids.
- **Budget numbers** come from note 06 and from judgment, not from use.

## 12. Open questions for Piyush

1. **Does a tour open itself?** Recommendation: only as part of a "show me" you asked for (the
   harness places it); any other tour waits as a count. The alternative, every `dt show` opens
   a pane, is simpler and noisier.
2. **How literal is "side by side"?** Is one editor window beside the harness window, holding
   the editor views the layout asked for, good enough for now (§7.5 a)? It means the editor
   shows more than two panes when the harness asks, which note 11 refused.
3. **Can the harness give agents a return address and honour it later?** That is: set
   `DT_SESSION` and a tour directory in the agent's environment (on remote machines too), and
   deliver a batch to that session after it has gone idle. Without this, "context kept" becomes
   "tour attached". The same answer decides whether `dt pack` can run on the remote machine so
   the phone works with the laptop shut.
4. **Saved tours in the repo: packed or references only?** Recommendation: packed (code text in
   the file; readable on GitHub; larger diffs when re-pinned). This also answers ARCHITECTURE
   question 5 for tours.
5. **May a claim ever be re-checked by running a command?** Recommendation: never in the
   editor; the harness may re-run a task by id in the session's sandbox; anything else is a
   request to the agent.

## Requirements added 2026-11-20 (Piyush, via the lead; R40)
- Once a tour is open, each stop that points at code is a marker in the buffer (text/marker), not a
  line number; edits by anyone move it. Reuse the comments' anchors and orphan reasons.
- If the text in a stop's range changed since the tour was written, the stop says "changed since
  this tour was written" and can show before/after; it never shows new code under the old
  explanation as if nothing happened. A range that is gone keeps the stop, orphaned, with the
  original quote.
- A tour is a multibuffer (note 06): prose, code, table, list and image blocks in one scroll; code
  from one or many files. Each excerpt is a full view into the real buffer: expand context in
  place, cmd-click / go to definition, comments, selection, undo; edits change the file. Every
  editor command that makes sense on a range works inside an excerpt.
- Following a reference from inside a tour must not lose the reader's place (open beside, or a
  peek that closes back to the same stop; decided at build time). Zed is a reference for
  behaviour only; never copy from refs/zed (GPL).
