# Scenarios

One file per scenario, `NAME.txt`. A scenario drives the editor in-process (no display, no
GPU, no agent in the loop) through the surface port on `backend/textsurface`, and checks state
and text frames. All run in parallel in `go test ./testrig` (milliseconds each; the whole
loop demo is under half a second).

```
go test ./testrig                                  # all
go test ./testrig -run 'TestScenarios/loop-demo'   # one
go test ./testrig -run 'TestScenarios/NAME' -update  # write/rewrite its expected frames
```

## Shape

Script lines first; `#` starts a comment. Then sections, as in txtar: `-- NAME --` and the
lines up to the next section. A section named like a path (`-- a.go --`) is a file of the
workspace; one named `@x` is a text that commands refer to as `@x`. Words are separated by
blanks; `"..."` is a Go string (`"\n"`, `"\t"` work).

```
# a comment
size 60 8
editor hello.go
type "// hi\n"
expect line 1 == "// hi"
key shift-end
expect selected == "package hello"
frame-is selected

-- hello.go --
package hello
```

## Commands

Before opening:

| | |
|---|---|
| `size COLS ROWS` | the grid (default 100 x 30; a cell is 8 x 21 logical px) |
| `wrap` | the editor target soft-wraps |
| `comment-button` | the editor target has the comment button (R47.7); the `commented` probe is the range it last asked for |
| `numbered FILE N` | a file of N lines `line 1` .. `line N` |
| `generated DIR N LINES` | N files `DIR/f000.go` .. of LINES lines `f000 line 1` .. (for `mb-many`) |
| `redact REGEXP` | in frames, what it matches becomes `*`s (ids, clock times) |
| `editor FILE` | open FILE (from the sections) in the bare text view |
| `acp MODE [FLAG...]` | (then `loop`) the agent is `testrig/fakeacp`, a fake ACP agent run as a child process behind `ui/agentproc`, as `kgz -acp` runs a real one; MODE `ok`, `ask` (asks permission before an edit) or `crash` (exits mid-turn); flags `-delay D` (slow start), `-held` (a slow start that ends at `acp-release`, a step in the loop), `-helper` (a helper process in its group), `-ignoreterm`, `-hang` (stays when its stdin closes) |
| `question-wait DURATION` | how long an agent's question waits before dt declines it (`ui.Config.QuestionWait`) |
| `loop [FILE]` | the whole workspace (file pane, review, comments, the stand-in agent, driven by hand); files from the sections, or the demo's sample when there are none; opens `geometry.go` or FILE |

Input (each ends with a frame):

| | |
|---|---|
| `type TEXT` | committed text, as an IME or keyboard delivers it |
| `key CHORD... [xN]` | `cmd-k`, `shift-down`, `cmd-shift-z`, `enter`, `esc`, `f2`, `pgdown`; a single character with modifiers is a shortcut chord |
| `goto NEEDLE`, `select NEEDLE` | caret to (or select) the first NEEDLE, with keys only |
| `click R:C [xN] [MODS]` | press and release on a cell; `x2` is a double click; MODS like `shift`, `alt`, `cmd-shift` |
| `drag R:C R:C [MODS]`, `move R:C`, `release R:C` | pointer, cell by cell (`move` is a hover: no button down) |
| `leave` | the pointer leaves the view (no hover any more, as on a touch screen) |
| `button click`, `button drag R:C` | the comment button (R47.7) as the last frame painted it: click it, or press on it, drag to R:C and release |
| `wheel R:C ROWS` | scroll over a cell; positive: the content moves up |
| `paste TEXT` | clipboard := TEXT, then cmd-V |

`R:C` is row and column from 0, the numbers of a frame and its legend; the event lands a quarter
into the cell (before its character). `@X,Y` is logical px.

Gutter marks and the review pane as code (loop only; each finds its target as the last frame
painted it and goes through the pointer path):

| | |
|---|---|
| `mark click BODY`, `mark hover BODY` | the gutter mark of the comment that says BODY (a click opens or closes its box) |
| `mark code-click BODY` | its gutter mark in the review pane's code view |
| `box click BODY` | its text in its open box in the file pane (a draft: the comment box opens on it) |
| `tray click BODY` | its row in the tray |
| `code-goto NEEDLE` | the review pane gets the keys; caret to NEEDLE in a live excerpt |
| `code-mark N` | press the mark control of the code view's N-th item |
| `code-removed NEEDLE [MODS]` | press the gutter of the first removed row of the code view that shows NEEDLE (a comment on removed lines; `shift` extends it) |
| `code-action N ACTION` | press a header control of item N (its head, notes or file header): `markGroup`, `markFile`, `markTag:`, `markLane:` (bulk marks, R55) |

The multibuffer (loop only; note 06 plan, step 2): excerpts of files in one scroll, in the
review pane's place, each a windowed editor on the file's own document:

| | |
|---|---|
| `mb-open PATH:L1-L2 ...` | open it (lines from 1, inclusive; `PATH:1-2,5-6` is one excerpt of two ranges); it gets the keys. Again: new entries, and an excerpt named the same keeps its item and caret |
| `mb-many E DIR N` | E excerpts over the N `generated` files: excerpt i is lines 3(i/N)+1..+2 of file i mod N |
| `mb-close` | the review pane gets its place back |
| `mb-goto NEEDLE` | the multibuffer gets the keys; caret to NEEDLE in a live excerpt |
| `mb-reveal N` | item N (from 1; 0 the last, -1 the one before) to the top |
| `close FILE` | close the person's tab of FILE (a multibuffer that shows it keeps its document) |
| `hold-read FILE`, `release-read FILE` | (before or in a loop) reads of FILE wait until released: the order a multibuffer's files land in, decided by the scenario, not the machine's load |

Other actors and time:

| | |
|---|---|
| `agent run [N]` | (loop) the stand-in agent handles its pending prompts (and there were N) |
| `agent edit OLD NEW` | the agent replaces the first OLD with NEW, as a stale edit |
| `disk write FILE TEXT`, `disk rm FILE` | another program changes the file |
| `keyboard on\|off` | the editor's surface loses or gets back the keyboard: the window's focus or, embedded, the host's terminal taking the keys and a click giving them back |
| `tick DURATION` | the frame clock moves on (`6s`, `500ms`): it moves only so (a note shows until a tick past its 6 s; carets are solid); background work stays real |
| `frame [N]` | build N frames |
| `discard` | (loop) a click on the close prompt's "discard" (R85b) |
| `restart` | (loop) close and open again on the same workspace and state, as the window's close button does: with unsaved edits nothing closes, the prompt asks (R85b), and its answer (`key cmd-s`, `discard`) restarts |
| `control open REF`, `control show REF...`, `control review`, `control comment REF TEXT` | (loop) what `kgz open`, `kgz show --refs REF...` (several: a multibuffer, R62), `kgz review`, `kgz comment` send, over a real control socket on the loop (`ui.NewControl`); paths relative to the workspace. `control try ...` keeps an error answer for the `control-error` probe instead of failing the step |
| `lookup def HIT...`, `lookup none [NOTE]`, `lookup hold`, `lookup release` | (loop) the stand-in lookup behind go to the definition (cmd-click, cmd-B): HIT is `PATH:LINE[:COL]`, or `ext:PATH:LINE` outside the workspace; `none` answers no hit with NOTE as the fallback; `hold` keeps answers until `release` (steps do not wait for a held one) |
| `theme dark\|light [compact] [ROLE=RRGGBB ...]` | replace the theme while it runs, as a host does (R32); roles by note 14's names: `canvas panel floating hairline text secondary tertiary line-number you agent needs-you added removed keyword string comment number type punct selection draft draft-quiet sent sent-quiet done done-quiet indent-guide tab-mark`. The legend's names follow the theme, so the same frame holds under any theme that paints every role where it was |

## Expectations

`expect PROBE [ARGS] OP VALUE`, with OP `==`, `!=`, `~` (contains), `!~`, `>=`, `<=` (numbers).
`wait ...` is the same, frame after frame until it holds (20 s at most); `wait idle` waits until
no work is queued or in flight: saves and merges, review reloads, a send waiting for a save, the
outbox's batches, the agent's events not yet applied, calls to the agent in flight and the
review pane's look at the tree (R61) (`ui.Loop.Busy`). A batch held or queued for the agent is not the editor's work: `agent run`
hands it over, and then looks at the disk at once, as a watch event would, so what the agent
wrote is in the buffer (and is work `wait idle` waits for) before the next step.

A scenario must prove something, or it fails before it runs: at least one step, at least one
assertion (`expect`, `wait EXPECTATION`, `frame-is`; `wait idle` alone asserts nothing), no
`~ ""` (it holds of every text). Where it runs, a number that does not parse (`frame many`,
`line one`, `agent run x`) and a `frame-is` region outside the grid or upside down are errors,
not zero or an empty frame. The runner also fails a scenario in which the workspace caught a
panic, one whose frames hold text nobody can read, and one that paints a colour which is not a
role of the theme in use (rig self-checks). `TestScenarios` plays
every `NAME.txt` at the top of this directory and refuses any other file there; a golden that
no `frame-is` names fails `TestZZRigReviewEveryScenarioFileIsUsed`.

| probe | |
|---|---|
| `text`, `line N`, `selected` | the buffer of the editor with the keyboard |
| `sel` | every selection: `2:5` a caret (line:column from 1), `1:3-1:9` anchor-head, space separated |
| `status`, `message`, `modified`, `top` (first line in view), `clipboard`, `disk FILE` | |
| `control-error` | the error answer of the last `control try` ("" when it succeeded) |
| `asked` | whether the last step's events asked for a frame (`false`: nothing on screen was to change) |
| `button`, `commented` | the line (from 1) of the comment button in the last frame, `N sel` for a selection's, `none`; (editor target) the range it last asked to comment on, `2:1-4:6` |
| `row R`, `legend R`, `frame` | the last frame: a row's text, its legend line, the whole dump |
| `colour R:C` | the colours of a cell, whatever the theme calls them: `9fb2da on 17181b` (text on background, `-` for none) |
| `theme-issues` | the colour pairs the theme's contrast check reported when `theme` applied it, joined with ` \| `; empty for a theme that passes |
| loop only: `focus`, `caret-in` (the views that report the caret and keys: `file`, `review`, `comment`, `none`; two joined by `+` is a bug), `composing`, `composer` (the lines the open comment box is on: `4`, `2-5`, `closed`), `hints`, `file`, `summary FIELD`, `coverage`, `agentline`, `review`, `items`, `item-states`, `ranges`, `panics`, `comment BODY state|delivery|outcome|status|tray|count` | |
| loop only: `question` (the agent's pending question as the strip says it), `tray-note` (the tray header's note) | |
| with `acp`: `agent-procs` (live processes of the open agent: it and its helper), `orphans` (pids still alive of agents whose loop closed, or "") | |

Loop probes of marks and the code view: `mark BODY` (draft, with the agent, answered, changed,
orphaned: what the mark's shape says), `box BODY` (open, closed), `box-text BODY` (what the open
box shows in the file pane: each part's head line, then its text row by row as wrapped, indented
by two blanks), `tray-selected`, `tinted` (bodies, sorted, joined with
` | `), `codeview` (true/false), `code` (the code view's rows as text: `item: (open) func A
[reason]`, text rows as `    7<tab>text`, removed rows as `  − 21<tab>text`, the rows of an open
comment box as `  ┆ <tab>text`).

Loop probes of the multibuffer and of open files: `mb` (its rows as text, as `code`; "" when
none is open), `mb-caret` (where its caret is, `PATH:LINE`, line from 1 of the file, or `none`), `mb-stat made|editors|items|live|copies|files` (item editors made so far, the
work a budget counts; editors kept; items; live and copied excerpts; files held live), `mb-states`
(each excerpt's state in order: `live`, `deleted` (its text is gone; the item says "text
deleted"), `copy`, `loading`, `gone`), an excerpt's note rows in `mb` as `  · text` ("shown above", "text deleted · was: ..."), `doc
FILE` (the text of the workspace's open document of FILE, `<closed>`), `file-state FILE` (`tab
N`, `held N` or `closed 0`: the person's tab, held by N multibuffers only, or closed),
`same-doc FILE` (every excerpt of FILE edits the document the workspace has open for it).
These probes, and the verbs that press what the multibuffer last painted (`mb-head`,
`mb-head-double`, `mb-edge`, `mb-note`, `mb-button`, `mb-mark`, `mb-reveal`), first let every file read
land but the ones `hold-read` holds: what they see never depends on which read came back first
(testrig/DECISIONS.md, "The mb-fold flake").

`frame-is NAME [rows A-B] [cols A-B]` compares the frame (or part) with
`frames/SCENARIO/NAME.txt`; `-update` writes it. `dump` logs the frame (for writing a scenario).

## Reading a frame

Rows of characters, then `-- legend --` and a line per row that carries colour:
`07 bg:sel 4-11  caret:accent 12  bar:warn 5  under:accent 0-59  fg:warn 2-30`. `bg` a
background that is not plain, `fg` text in a listed colour, `caret` at the left edge of a
column, `bar` a thin strip in a column, `rule` a tall one (per row), `under` a line under
columns, `tick` a tiny mark. Names: `sel`, `curline`, `accent` (caret, focus, sent), `warn`
(draft, warnings), `ok`, `bad`, `dim`, `draft`, `sent`, `done`, `pending`, `add`, `del`,
`title`, `lane`, `banner`, `hunk`, `hi` (focused title, hunk head); `ui.ColorNames` has them all.

Rows follow one rule, so a legend line and the row of characters above it describe the same
line of the window: a line of text is filed in the row nearest its top, and everything drawn
for that line (its background, a gutter mark centred on it, its caret, an underline under or
across it) is in that same row, however far into a cell the line begins (a list scrolled to
416 px puts a line 19.81 cells down: its text, its mark and its underline are all in row 20).
A thin horizontal line in the top quarter of a line's box is a separator under the line above;
a thin item beside no line of text keeps the row its shape gives (an underline: the row above
the nearest cell boundary).

Two more items say what a reader of the window would see and the characters alone do not, and
stay out of the frame for changes nobody would notice, so that goldens move only when the
look does:

- `face:FACE C0-C1`: text in a face that stands out. FACE joins what differs: the family when it
  is neither the code font's (`Go Mono`) nor the interface's (`view.UIFamily`), spaces as `_`;
  `bold` (weight 700 and over), `light` (300 and under), `italic`; `x2`, `x3`.. when the size is
  about that many times the code font's, and `small` under 0.6 of it. Not listed: semibold 600,
  sizes within half of the code font's (11 to 20 px), the families above. Text of size `xK`
  also takes K times the cells, and its line K rows (the shaper counts size in whole cells), so
  a label three times too big overflows in the frame as it would in a window.
- `faint:COLOR C0-C1`: text whose contrast with its opaque background (WCAG 2 ratio, the text's
  alpha laid over the background) is under 2: text in its background's colour is 1, the
  theme's least contrast today about 2.8. A retouch of a colour does not list it; text that
  becomes hard to see does. Blanks are not judged, nor text on no or a translucent background.

Font and contrast cannot be read from a frame's characters, so these two are the frame's only
word on them: a test of how text looks that needs more (the glyphs themselves, kerning, a
fallback face) is a layer D test.

## Which layer

A test goes in the lowest layer that can prove the behaviour: a plain Go test for the server
side (files, ledger, comments store), a scenario for client behaviour and what is shown, a
pointer scenario for coordinates, and a display test only with a sentence saying why a
scenario cannot prove it.
