# 22. Tours: the simplest live version

2026-11-28, tours design side session (Claude), for the lead. Written before
anything was built (now built: §2 says what). Rulings win. Notes 13 (full tour format) and 15 stay
as the deeper design; this is the small first step. Code read on `editor` at 20ca553ba; GUESS marks what was not checked.

## 0. What would make a tour feature unnecessary?
Almost nothing is missing. `kgz show FILE` already reads a text file, finds each `PATH:LINE-LINE`
and opens them **in the order written** as one scroll of live excerpts (typing edits the real file;
expand, cmd-click, back all work). That is a tour without its words: today he reads the why in chat
and the code in the editor. So this is not a tour subsystem. It is the same results tab, plus the
agent's sentence above each excerpt, plus keys to step between stops. What it cannot fix: "judgement
call and ordering right information in minimal words" is the agent's skill (guidance: note 13 §9).

## 1. What a tour is for the owner
An agent's answer to "show me", laid out as code instead of chat: a title, one paragraph that is
the answer, then a few places in code in the order that explains it, each under one sentence saying
why to look. He reads top to bottom, steps with one key, and can edit or follow a name at any stop.
It must cost him less attention than the same answer in chat plus opening the files himself.

Uses, from his words ("ask agent to show me the plan/data flow or explainer with the tours"; "if I
can see the code paths etc, that makes it easier to understand what they mean"):
1. **Explainer or data flow of code that exists** ("how does a save reach disk?"). Build for this.
2. **A plan before work**: the places an agent will change, and what changes at each. GUESS at form.
3. **The few changes that matter in a big change.** GUESS, inferred from "see and review the
   important changes without ... the 500 frivolous". The review owns this today (R81); needs §4 B.

## 2. What exists, and what is missing
- `kgz show FILE|-` and `--refs` (`cmd/kgz/client.go` `showRefs`, `readRefs`; R62):
  `wire.ExtractRefs` (`wire/ref.go:79`), then `wire.ShowRequest{Kind: ShowRefs, Refs, Title}`
  (`wire/wire.go:77`), `ui/check.go`, `Control.Show` (`ui/control.go:253`), `openResults`
  (`ui/mbview.go:158`). The same title asked the same way replaces that tab.
- One bad, overlapping or repeated ref refuses the whole request and names each ("nothing was
  shown", `ui/control.go:734`). The agent fixes its file and runs it again.
- `ui/mbuf` (`MB`, `Entry`, `Code`): header rows and live excerpts, bound by `comments.Anchor` and
  `text/marker`, so they move with edits; text that is gone becomes a "Gone" item with the comments'
  orphan reason (`ui/mbuf/rebind.go`). R40(b)'s "marker, not a line number" is already done.
- Header rows can wrap (`view.HeadRow.Wrap`; the review uses it, `ui/reviewcomp/project.go:1282`).
  GUESS: it draws the same in a results tab.
- `wire.Ref.Label` (80 characters of citing text) is on the wire; nothing draws it. Step keys
  `review.nextItem` / `previousItem` are review pane only (`itemStep`, `ui/codeview.go:1790`).
- Left for tours: `MB.Anchors(key)` (`rebind.go:175`); a test that kind `"tour"` is refused
  (`ui/control_test.go:191`); a drawn mock, `proto/design/screen_tour.go`.

Missing when this was written: any tour code, wire kind or command; the agent's words in a results
tab; step keys outside the review; any sign that code under a stop changed since the words were
written. **Since built (checked 2026-12-01):** `kgz tour FILE` (`cmd/kgz/client.go`), the wire kind
`ShowTour` and `ParseTour` (`wire/tour.go`), the tour tab (`ui/tour.go`) with one comment per tour
(`ui/tourcomment.go`), and the "changed since written" mark from each stop's sum (`ui/mbuf/sum.go`;
landings 1 c7ee4b385 and 2 c3b5c1384). Still missing: step keys between stops (taken out by the
fallback). A `.md` tab only
styles text, so "a markdown file with live code in it" is not available (R4, R83: later).

## 3. The simplest live version (a tour lives until its tab closes; question 2)
**The agent writes** a plain text file outside the worktree (inside, the review would list it).
One rule: *a line that is only `PATH:FIRST-LAST` is a stop and the paragraph just above it is its
sentence; every other paragraph is shown as written.* (Paths below are made up.)

```
# How a save reaches disk

A save is one store call behind a gate; nothing else writes the file.

The key lands here; note it only asks, it does not write.
ui/savekey.go:120-141

The gate that decides whether this save or a newer one wins.
embed/gate.go:60-88
```

Limits, refused at hand-over with counts (every number a GUESS): one `#` title; 12 stops; 40 words
a paragraph; 60 lines a stop. Refusing is already the rule for refs and needs no folded state.

**It reaches the editor** by `kgz tour FILE` (`-` for stdin): the client parses the file where it
is, as `kgz show FILE` does, and sends one Show of a new kind. Placement, the "late Show does not
take the pane" rule and the printed result per stop are `kgz show`'s, unchanged.

**He sees** a results tab named by the title: the answer paragraph, then per stop the sentence as a
wrapped row with "2 of 5", the usual file head, the live excerpt. **He presses** the review's
next/previous item keys, made to work in this tab; everything else is the excerpt keys he has.

**When code under a stop changes (R40)**; one new piece of state per stop, a hash of its lines:
- Lines above or below change: the stop moves with its text (exists).
- Its own lines change (his typing, an agent edit, undo, merge): the sentence row gains a dim "code
  changed since this was written"; the mark goes if the text returns.
- Its lines are deleted: the stop keeps its place and sentence over the existing "Gone" row.
- The tour file is older than a file it points at: "file changed after this tour was written",
  from file times at hand-over. A fact, not a verdict, so it cannot be a false alarm.
  **Not built:** cut at landing 2 by the manager (c3b5c1384); only the mark from the stop's own
  lines (above) exists.
R40(b) also says a changed stop "can show before/after"; this version only says it changed
(question 3). "Written" means hand-over: an edit between the agent's read and `kgz tour` is missed.

**It does not** have fenced kinds (diff, claim, log, question), packing, folding of long tours,
seen marks, saved tours, symbol anchors, tables, images, an outline, editing of the words in the
view, or life after an editor restart (run it again; GUESS that results tabs are not restored).

**It adds.** State: per tour tab, the ordered stops (sentence, hash); from the Show until the tab
closes or a tour of the same title replaces it. Neighbours: results tabs and replace-by-title;
`mbuf` rebind and Gone items; fold ranks; the 64 live-file cap; the item keys' review-only guard;
the late-Show rule; frame size; untrusted text. Special cases: three (changed, gone, older file).

**Wrong if:** after three real tours he still reads the chat answer first, or agents fill twelve
stops every time. Note 20's trial S1 (prose against an opened path) can run the day this lands.

## 4. Two deeper directions (side branch, later)
**A. Stops that stay true (referential integrity).** A stop names a symbol with a fingerprint of
its body (`path#Type.Method`, note 20 N1); tours saved in the repo, reopened weeks later, with
before/after, found by find-references. Justified when he wants to keep or share a tour.
**B. More than markdown.** Stops that are a diff, a question with options, a checked claim, a table
or picture, a link to a harness pane (note 13 §2), in a document he can edit (R4); a change tour
gets note 06's coverage tail. Justified when he reviews or decides in a tour and must go to chat.

## 5. Reversible defaults (build with these; adjust after trying)
1. **First use:** explainer of existing code (plans and change tours want diff stops, §4 B).
2. **Lifetime:** thrown away when the tab closes (the agent can write it again; keeping comes with A).
3. **Code changed under a stop:** plain "changed since this was written" mark, no before/after (R40b).

## 6. First landing (one builder, one fresh reviewer)
Landing 1 shows the tour; landing 2 adds the "changed" marks of §3. Tell the owner tours are ready
after landing 2.
```
You build `kgz tour FILE` in kaagaz on a tours-1 branch from editor.

GOAL & PROMISE
1. `kgz tour FILE` on a well-formed file opens one results tab named by the title: the answer
   first, then every stop in file order, its sentence ("N of M") above a live excerpt of those lines.
2. Next-item and previous-item keys step stop to stop in that tab.
3. A bad stop (missing file, lines past EOF, overlap), missing title, or exceeded limit shows
   nothing and prints the reason.
4. Agent text is escaped through `internal/display`.
State: the tab's ordered stops; begins at Show, ends on tab close or replace by title.
Not promised: "changed since written" mark (landing 2); restart persistence; fenced kinds; symbols.

FALLBACK
If wrapped sentence headers don't fit cleanly into `mbuf.MB`, render a single truncated line and
say so in the report instead of adding layout machinery.

NEIGHBOURS
- `kgz show FILE / --refs` and lookup `--show` stay unchanged (R62, R65).
- Late Show does not take the pane (`wire.ViewInfo.Background`); excerpts stay live buffers;
  item keys in the review pane and fold keys in results lists stay unchanged.
- `ui/control_test.go:191` expects kind `"tour"` unsupported: update it and note on line 1.
Search for other callers of `mbPane` and `openResults` before editing.

VERIFY
- Well-formed tour with multiple stops, unsaved buffer edits above a stop, and stepping first/last.
- Bad stops (missing file, out-of-range, overlap, no title, over limit) refuse cleanly.
- Replacing a tour with the same title; agent edit/undo/reload under an open stop.
- Untrusted characters (control/bidi/non-ASCII) escaped.

RULES: AGENTS.md, then the house rules. Tests: ./cmd/kgz ./wire ./ui ./ui/mbuf.
```
