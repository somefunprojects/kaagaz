# Integrating the kaagaz editor into a Go application

For an agent adding the editor to someone's Go program. Do the steps in order; each links the
reference, [README.md](README.md), for detail. You should not need kaagaz's source.

What you get: a code editor drawn by a native view inside the host's window; the person's
comments sealed into batches that your `Deliver` takes to their agent; tabs, caret, comments and
review marks kept across restarts. macOS and Linux (X11) only.

**The one fact to hold on to:** the editor works inside a native view attached to a real
window. With no view, `Open` returns nil but no `EvOpened` comes, `Send` never reaches
`Deliver`, and a restored tab is not shown. There is no headless mode: step 15 says what a
plain `go test` can check and what needs a window.

# Part 1: any Go application

## 1. go.mod and build needs ([README §1](README.md#1-quick-start-fyne))

Modules: `github.com/somefunprojects/kaagaz` (package `embed`) and, for Fyne,
`github.com/somefunprojects/kaagaz/embed/fyne` (package `fyneembed`), tagged together
(`v0.1.0` and `embed/fyne/v0.1.0`). Get the tag, then `go mod tidy` (it needs the network, or a
module cache that already holds Fyne and its dependencies). Go 1.26 or newer.

```
go get github.com/somefunprojects/kaagaz@v0.1.0
go get github.com/somefunprojects/kaagaz/embed/fyne@v0.1.0   # Fyne hosts only
```

To build against a checkout instead, `replace` both modules with its paths:

```
replace (
	github.com/somefunprojects/kaagaz => /path/to/kaagaz
	github.com/somefunprojects/kaagaz/embed/fyne => /path/to/kaagaz/embed/fyne
)
```

cgo is required. macOS: Xcode command line tools (the linker warning "ignoring duplicate
libraries: '-lobjc'" is harmless). Linux: build with `-tags nowayland`, set
`FYNE_PLATFORM=x11` before `app.New`, and install the C development packages Fyne needs for
X11 and OpenGL plus those pkg-config finds as `x11`, `xi` and `xkbcommon` (the editor's own cgo).
No Wayland window.

## 2. The smallest working program

Fyne is the one toolkit with an adapter, so the smallest program is a Fyne one (other
toolkits: step 3). It compiles as written and opens `README.md` from the directory it runs in:
put a file there, or change the name.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"github.com/somefunprojects/kaagaz/embed"
	fyneembed "github.com/somefunprojects/kaagaz/embed/fyne"
)

func main() {
	root, _ := filepath.Abs(".") // the workspace: absolute; a git work tree also gets the review
	home, _ := os.UserHomeDir()
	a := app.New()
	w := a.NewWindow("host")
	var ed *embed.Editor // set below, before anything can close it
	pane, err := fyneembed.New(w, embed.Options{
		Root:     root,
		StateDir: filepath.Join(home, ".myhost", "sessions", "s1"), // outside Root (step 6)
		Deliver: func(ctx context.Context, b embed.Batch) (embed.Reach, error) {
			fmt.Println(b.Text) // stub: your route to the agent goes here (step 7)
			return embed.HandedOver, nil
		},
		OnEvent: func(ev embed.Event) { log.Printf("%v %s %v", ev.Kind, ev.Path, ev.Err) },
		OnCloseOutcome: func(o embed.CloseOutcome) { // closing in full: step 11
			switch o.Kind {
			case embed.Closed, embed.ClosedSaved, embed.ClosedDiscarded:
				<-ed.Done() // its own goroutine: never wait for Done on the main thread
				fyne.Do(a.Quit)
			} // cancelled, a save failed, refused: the window stays
		},
	}, fyneembed.Options{})
	if err != nil {
		log.Fatal(err)
	}
	ed = pane.Editor()
	// The editor never saves on its own (R95): with a file not clean,
	// RequestClose opens its modal (Save all, Discard all, Cancel).
	w.SetCloseIntercept(ed.RequestClose)
	w.SetContent(pane)
	w.Resize(fyne.NewSize(1000, 700))
	if len(os.Args) < 2 || os.Args[1] != "-restore" { // -restore: show what StateDir kept
		if err := ed.Open("README.md", embed.Lines{From: 1, To: 3}); err != nil {
			log.Print(err)
		}
	}
	w.ShowAndRun()
}
```

`Open` before `ShowAndRun` is fine: the pane waits for the window. A missing file is not an
error from `Open`; it ends as `EvOpenFailed`. Restore: run it, wait for `EvOpened` in the log,
close the window; then run it with `-restore` (no `Open`): `README.md` is shown again, at its
caret, from `StateDir`.

## 3. Where the view goes, who owns the window ([README §2](README.md#editor-methods))

The host owns the window; the editor is a native child view inside it, drawn over the area you
give it. With Fyne the pane does all of this (Part 2). Any other toolkit calls, after
`ed, err := embed.New(opts)`:

- `ed.Attach(parent)`: once; `parent` is the `NSWindow*` on macOS, the X11 window id on Linux.
  A second call is `ErrAttached`; elsewhere it fails with `giosurface.ErrUnsupported`.
- `ed.SetFrame(x, y, w, h)`: points, top-left of the window's content view, every time your
  layout moves. `ed.SetScale(pxPerPoint)` on Linux (macOS ignores it).
- `ed.SetHidden(true)` while anything of yours is drawn over it: the native view lies above
  everything you draw and cannot be clipped.
- `ed.Focus()` / `ed.Blur()` to give or take the keyboard; `ed.Restore()` when your window
  becomes active again. `Options.OnFocus(has, cause)` says when and why it changed.
- Pointer presses reach the native view from the OS; the Fyne pane needs nothing. A host that
  drives the workspace through a surface of its own sends a right-click (ctrl-click on macOS) as
  `port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonSecondary}` with its release:
  it opens the right-click menu on code (file, review, results, tours) and does nothing elsewhere.

The review costs nothing while it is not on the screen (in `LayoutFile` until `pane.review`,
cmd-alt-R, or `Run(CmdReviewPane)`; in either layout while another tab is in front of it): no git
load, no build, no look at the tree. It loads when shown. `State.ReviewDue` is true while a change
or a reload waits for it to be shown (event `EvReviewDue` when it flips): mark your review button
with it, or show the review. `Busy`-style idle waits do not count it, since nothing runs until
then.

Every `Editor` method is safe from any goroutine and never blocks.

## 4. Keys the host keeps, and the key preset ([README §7](README.md#7-keys))

List every key your app keeps while the editor has the keyboard in `Options.Shortcuts`, e.g.
`embed.Shortcut{Mods: embed.ModCmd, Key: "K"}` (physical modifiers; Fyne hosts list Fyne
shortcuts instead, Part 2). No editor command is bound to them. Without Fyne, also answer
`Options.HostKey(embed.KeyPress) bool` (true takes the key). `ed.Unbound()` lists commands left
with no key, `ed.Lost()` the text keys you took (Cmd-Z, say).

Preset: `Options.Keymap{Preset: embed.PresetVSCode}` (the zero value) or
`embed.PresetJetBrains`. Pick the one matching the IDE the app's users come from, or offer it
as a setting. `Keymap.Bind` overrides single commands; `New` fails on a bad binding.
Any command runs with no key: `ed.Run(embed.CmdSend)`; `ed.Commands()` lists them.

On macOS the editor is told a KeyRelease for every key let go, modifiers held or not (a Cmd
chord's too, which AppKit does not send to views); on other systems as before.

## 5. Fonts, colours, live text size ([README §6](README.md#6-closing-unsaved-edits-text-size))

`Options.Font{Family, Size}` sets the code face and size; `Options.Look` (a `view.Theme` from
`github.com/somefunprojects/kaagaz/view`) colours, faces and sizes. Live text size: set
`l.Code.Size` (and `l.Interface.Size`, 0 follows it) on your `view.Theme` and call
`ed.SetLook(l)`: relaid out at the next frame, caret and scroll kept; it returns the colour pairs
with weak contrast. With Fyne and `Look` nil the editor follows the Fyne theme (Part 2).
`Options.TabMarks` draws every ordinary tab in every code view; false (the default) draws none (a
tab in blanks the review shows as the change keeps its arrow either way). The person's Toggle Tab
Marks lasts until the Editor is closed: after a Sleep and wake (a new Editor) tab marks are the
host's option again.

Four colours can be set apart from the role they share; 0 means unset, and a field set equal to
its source is the same as unset: each is then painted as that role, whatever value your look gives
it. `Caret`: every text caret (the file's; the one-line boxes': find, quick open, the comment box;
the Keys tab's filter box) and the caret's tick on the scrollbar; unset, `You`
(the focused tab's underline and selections stay `You`). `Tints.ListRow`: the selected row of
every floating list (Quick Open, the symbol lists, the outline list under the path; the folder
list and the right-click menu paint no selected row); unset, `Tints.Selection`.
`Tints.FindTick`: the scrollbar ticks of find matches and search hits (the current match's own
highlight stays `Tints.FindCurrent`); unset, `Tints.FindCurrent`. `Tints.Thumb`: the scrollbar's
thumb at rest, every scrollbar (`ThumbActive` while in use; pills and the Markdown badge stay
`Tints.Pill`); unset, `Tints.Pill`.

## 6. The state folder ([README §5](README.md#5-where-state-lives))

`Options.StateDir`: an absolute directory, one per session (per worktree, if each session has
one), outside `Root` (`New` refuses one inside it or relative). It holds `session.json` (tabs,
caret, scroll), `marks.json`, the comments journal and a `lock`. A new Editor with the same
`StateDir` and `Root` puts the session back. One live Editor per `StateDir`: a second one keeps
nothing and says so in `State().Note`. Unsaved edits are never kept. Keep the session's review
base yourself and pass it as `Options.Base` if it must survive a restart.

## 7. Delivering comments to the host's agent ([README §3](README.md#3-delivering-comments-r26))

`Options.Deliver(ctx, embed.Batch) (embed.Reach, error)` runs on the editor's own goroutine, one
batch at a time. Send `b.Text` (rendered for an agent) as it is. Return what your route knows:

| Your route | Return |
|---|---|
| piped or typed and entered | `embed.HandedOver` |
| left for the person (terminal line, clipboard) | `embed.HandedOverWait`, then `ed.Ready()` when they took it |
| your session queued it / the agent started it | `embed.Queued` / `embed.Started`, then `ed.Turn(b.ID, embed.TurnDone, "")` (or `ed.Ready()`) |
| cannot take it now | `embed.ErrBusy` or `embed.ErrNotSent`, then `ed.Ready()` |
| never (too big for your pipe) | `embed.ErrRefused` |

Any other error means "uncertain". Never cut `b.Text`. Typing into a terminal: README §3.

Wrap the reason in the error you return (`fmt.Errorf("%w: pty 2 is gone", embed.ErrNotSent)`);
the editor keeps it and never replaces it with a bare sentinel. Read why a batch is held,
refused or uncertain in `ed.State().Last.Detail` (text), `ed.BatchErr(b.ID)` and
`Event.Err` of `EvDelivery` (the error: `errors.Is` for the sentinel, `errors.As` for your
type), `ed.BatchStates()` for every batch's state and reason (older ones too), and, for what never went at `Close`, in `ed.Err()` ([README §3](README.md#why-a-batch-was-not-sent-or-is-held-where-you-read-it)).

## 8. The agent's control socket ([README §4](README.md#4-how-the-agent-reaches-the-editor-kgz-and-the-control-socket))

The agent drives the editor with the `kgz` command over a Unix socket you make, before the
first `Open`:

```go
import (
	"context"
	"os/exec"

	"github.com/somefunprojects/kaagaz/embed"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

func serve(ed *embed.Editor, agent *exec.Cmd) error {
	path, err := sock.NewPath()
	if err != nil {
		return err
	}
	ln, err := sock.Listen(path) // mode 0600
	if err != nil {
		return err
	}
	if err := ed.Serve(context.Background(), ln, embed.ServeOptions{Workspace: "ws-1"}); err != nil {
		return err
	}
	// The agent learns the socket from its environment: set it where you start the agent.
	agent.Env = append(agent.Environ(), "KGZ_SOCKET="+path, "KGZ_WORKSPACE=ws-1")
	return nil
}
```

- Build `kgz` from your own module's directory, from exactly the kaagaz your go.mod resolves:
  `go build -o <out>/kgz github.com/somefunprojects/kaagaz/cmd/kgz` (or in a kaagaz checkout:
  `go build -o <out>/kgz ./cmd/kgz`), for the machine where the agent runs, and put it on the
  agent's `PATH`. `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` before that line builds the client
  alone (no window, no C compiler) for a Linux agent that talks to an editor elsewhere.
  `kgz version` says which build you have: one line, `kgz VERSION[ (DETAIL)]`, e.g. `kgz v0.1.0`,
  `kgz v0.1.0 (replaced: ../..)` through a `replace` to a directory, or a checkout's
  `kgz v0.0.0-…-2b1e5988b0aa (rev 2b1e5988b0aa, modified)`.
- Without `KGZ_SOCKET`, `kgz` uses the one live socket in its socket directory and refuses when
  there are several ("N editors are running; set KGZ_SOCKET to one of: …").
- `KGZ_WORKSPACE` is optional; set it only to the id you gave `ServeOptions.Workspace`. A
  different one is refused with exit 3 and a message starting "wrong workspace".
- `kgz` with no arguments is not a client: it starts its own editor window and socket and does
  not return. Always give a command (`kgz open`, `kgz comment`, …; `kgz open -h` lists them).
- Sandbox or VM: the agent's `kgz` must reach that one socket file (allow a connect to it; it is
  not a file read), see the same file paths as the host, and be built for the machine it runs on.

`Serve` also turns on search across files, quick open's file list and Go lookups.

## 9. Language-server limits ([README §9](README.md#9-not-there-yet))

Go only, through `gopls` (on `PATH`, else `$(go env GOPATH)/bin/gopls`), started at the first Go
question (never at `Open`), only with `Serve` and a `Root` in a git work tree; no other languages.
`ed.SetLookupMode(m)` with `embed.LookupGopls` (default), `LookupIndex` (by-name answers only)
or `LookupOff`; `ed.StopLookups()` stops gopls now; `ed.LookupStatus()` and `EvLookups` report
it. `ServeOptions.LookupIdle` (15 min), `LookupCap` (3 gopls per user), `LookupMemory` (macOS).

## 10. Sleep and wake on a session switch

Hiding (`SetHidden`, `pane.Hide()`) only hides. To free a hidden session's editor: `ed.Sleep()`
(or `pane.Sleep()`). It refuses with `embed.ErrNotAsleep`, naming why, while anything would be
lost (unsaved edits, comments kept only in memory), and then nothing changes. To wake: `New` (or
`fyneembed.New`) with the same `Options`, same `StateDir`; the tabs come back.

## 11. Closing

The editor never saves on its own at close (R95).

Fyne's `app.Quit` and OS signals (SIGTERM, SIGINT) end the app without a word to the editor, so the
host calls `RequestClose` first; when the app stops anyway, the Fyne adapter logs through Fyne's
error log (`fyne.LogError`) "N files had unsaved edits when the app stopped", naming them.

- Plain `ed.Close()` / `ed.Sleep()` (and `pane.Close()`, which now returns `error`) refuse while
  any file is not clean: `errors.Is(err, embed.ErrUnsaved)` (Sleep: `ErrNotAsleep` wrapping
  it), naming the files; `ed.Unsaved()` lists them. Nothing changes.
- **Ask path (recommended):** `ed.RequestClose()` or `ed.RequestSleep()`. All clean: it closes.
  Otherwise the editor shows its own modal (Save all / Discard all / Cancel).
  `Options.OnCloseOutcome(embed.CloseOutcome)` is told how it ended, on a goroutine of its own:
  `Closed`, `ClosedSaved`, `ClosedDiscarded` (then wait for `Done` off the main thread and quit),
  `CloseCancelled`, `CloseSaveFailed` (`Left` names files; the modal stays), `CloseRefused` (`Why`).
- **Input under way** (R105): `Close`, `Sleep`, `SaveAll`, `DiscardAll` and `CloseDiscard` wait
  (at most 2 s, holding no lock) for input the view is taking in to end, then decide. No "busy,
  try again": do not write a retry loop. Past 2 s: `errors.Is(err, embed.ErrInputStuck)` (Sleep
  wraps it in `ErrNotAsleep`), nothing changed; `CloseDiscard` closes anyway.
- No `OnEvent` (or `OpenElsewhere`) starts after `Close` has decided; one already running when it
  decided may finish, and may see the editor closing (R105).
- **Force path:** off the UI thread (it blocks), `res, err := ed.SaveAll(ctx)` (or `ed.DiscardAll(ctx)`),
  one `embed.FileResult` per file (`FileSaved`, `FileRefused`, `FileUnknown`, `FileTimedOut`,
  `FileDiscarded`, `FileAlreadyClean`: the file already held the text by no save of the person's,
  someone else's write of the very text, so nothing was written and nothing is claimed as saved);
  then `ed.Close()`, and check its error: a file still not clean (a save
  refused or timed out, an edit since) makes it refuse again. Never quit while `Close` returns
  `ErrUnsaved`: those edits exist only in the editor. `ed.CloseDiscard()` drops and closes in
  one call.
- An agent: `kgz save-all` / `kgz discard-all` print `PATH: outcome` per file (or "every file is
  on disk already"); the editor stays open.

```go
OnCloseOutcome: func(o embed.CloseOutcome) {
	switch o.Kind {
	case embed.Closed, embed.ClosedSaved, embed.ClosedDiscarded:
		<-ed.Done() // already off the main thread
		fyne.Do(a.Quit)
	}
},
// window close intercept: func() { ed.RequestClose() }
```

After `Done`, `ed.Err()` may wrap `ErrUnsent` (comments in an in-memory Book), `ErrNotKept`
(session not written), `ErrDraftNotKept`.

## 12. A notes folder as its own Editor ([README](README.md#a-notes-folder-shared-by-sessions))

A shared, non-git folder (project notes) is a second Editor with `Root` = that folder. Make it
once per project and show that one instance in every session. Give it its own `StateDir`
(outside the folder, not a session's) and either `Book` nil (its comments then live in that
`StateDir`) or a `Book` no other Editor holds. With `Serve`, quick open and search work; there
is no review and no gopls.

## 13. What the host must never do

- Two live Editors on one `Options.Book`: `New` fails with `embed.ErrBookInUse`.
- The same file live in two Editors: the later save writes over the other's change, silently,
  unless it was already merged in.
- Wait for `ed.Done()` on the UI thread (closing needs it); ask the native view for its window.

## 14. Checklist

- [ ] go.mod requires both modules at one tag (or `replace`s both with a checkout); builds with cgo (Linux: `-tags nowayland`, `FYNE_PLATFORM=x11`)
- [ ] `Root` absolute; `StateDir` absolute, per session, outside `Root`
- [ ] `Deliver` returns the `Reach` your route can prove
- [ ] host keys in `Shortcuts`; preset chosen
- [ ] `OnEvent` work moved to your UI thread
- [ ] `Serve` before the first `Open`; `KGZ_SOCKET` (and `KGZ_WORKSPACE`) in the agent's env; `kgz` on `PATH`
- [ ] window close goes through step 11; `Done` waited for off the UI thread
- [ ] hidden sessions `Sleep`; woken with the same `Options`
- [ ] one Editor per `Book`, per `StateDir`, per live file

## 15. Check it without a person

**In `go test`, no display:**
- End every Editor before `t.TempDir`'s cleanup runs (a `Root` or `StateDir` in it): `ed.Close()`
  on a clean one (check its error) or `ed.CloseDiscard()`, then `<-ed.Done()`. The session is
  written to `StateDir` on the editor's own goroutine (within about 1 s of a change, and at
  close); a cleanup that runs while it writes fails with "directory not empty".
- `New` fails for a relative `Root`, and for a `StateDir` relative or inside `Root`.
- Two live Editors on one `Book` (make one with
  `comments.OpenBook(&comments.MemJournal{}, comments.Options{})`, package
  `github.com/somefunprojects/kaagaz/comments`; it returns `(*comments.Book, error)`): the
  second `New` fails with `embed.ErrBookInUse`.
- `Sleep` on an editor with nothing at risk returns nil; a `New` on the same `StateDir` takes it
  over.
- A `kgz` before the first `Open` exits 3 after 3 s: `kgz open: Editor at <socket> timed out
  after 3s (not ready or unresponsive)` (an embedded editor answers once a file is open in it).
  With `KGZ_SOCKET` naming a path with no socket file (the editor never served there, or it
  closed and removed it) it exits 3 at once: `kgz open: no kgz editor is running:
  KGZ_SOCKET=<path>, but there is no socket there (was the editor window closed?)`. With a
  socket file there that nothing answers on (a stale socket of an editor that died): `kgz open:
  no kgz editor is running: KGZ_SOCKET=<socket>, but no editor answers there (it was closed, or
  it is not ready yet: an embedded editor answers once a file is open in it)`.

**`session.json`:** `StateDir/session.json` is rewritten within about 1 s of a change (tabs,
caret, scroll), and at `Close`. `Close` writes the tabs the editor has at that moment: an `Open` that has
not ended in `EvOpened` yet may be missing (the Editor closing first ends it). So wait for
`EvOpened`, then `Close` and `<-Done()` (or, while running, give it a second). It then reads
`{"version":1,"sides":[{"tabs":[{"path":"README.md","line":2,"col":11,"top":0,"text":"…"}],"active":0}],"focus":0,"review":true}`:
`line` is the caret's line counting from 0, `col` its byte in the line, `top` the first line
shown; after `Open(…, Lines{From: 1, To: 3})` the caret is at the end of the selection, the end
of line 3 (here 11 bytes long). Without a view the range is never applied and the caret stays
at 0, 0. `text` (left out when empty) is the caret's line, its first 200 bytes: where the file
changed since, the caret goes back to the nearest line within 40 that reads the same.
`active` is the shown tab's index (-1: none). Top level, `focus` is the side with the keys (0
the first, 1 the second) and `review` whether the review tab was open. A layout other than the
default adds a second entry in `sides` and `bottom`, `share`, `reviewSide`, `reviewIndex`. A
reader ignores fields it does not know; compare the fields you check, not the whole file.

**With a window on a logged-in display (no clicks):** record `OnEvent` and `Deliver`, `Serve` a
socket, show the window, then:

| Do | Expect |
|---|---|
| `ed.Open("README.md", embed.Lines{From: 1, To: 3})` | one `EvOpened`, `Path` "README.md"; `ed.State().Path` "README.md" |
| `KGZ_SOCKET=<path> kgz open README.md:2` | stdout `shown: README.md:2`, exit 0 |
| `KGZ_SOCKET=<path> kgz comment README.md:2 "why this line?"` | `draft comment added; 1 draft(s) wait to be sent from the editor`; `State().Drafts` 1 |
| `ed.Send()` | `Deliver` called once; `b.Text` contains "why this line?" and `README.md` |
| `ed.State().Dirty`, `ed.Unsaved()` | false and empty with no edits |
| after `EvOpened`: close (step 11), `<-Done()`, a new Editor with the same `Options` and no `Open` | `State().Path` "README.md" once the view has drawn (restored tabs send no `EvOpened`) |

`kgz` exit codes: 0 done, 1 the editor refused, 2 usage, 3 no editor reachable, not ready, or
the wrong workspace.

# Part 2: a Fyne application (`embed/fyne`)

- **Constructor.** `fyneembed.New(win, embed.Options, fyneembed.Options{…})` on Fyne's main
  thread or before `ShowAndRun`. `fyneembed.Options`: `Shortcuts []fyne.KeyboardShortcut`,
  `MinSize fyne.Size` (zero: 200 x 120), `Sync time.Duration` (how often the pane checks its
  place and overlays between Fyne layouts; zero is 50 ms, which suits most hosts). Put the `*Pane` in your layout like any
  widget; `pane.Editor()` is the `*embed.Editor`. The pane calls `Attach`, `SetFrame`,
  `SetScale`, `SetHidden`, `Focus` and `Blur` for you.
- **Shortcuts.** `fyneembed.Options.Shortcuts []fyne.KeyboardShortcut`: while the editor has the
  keyboard they go to Fyne's main menu, then your `canvas.AddShortcut` handlers. Register the
  handler with `w.Canvas().AddShortcut` too. A focused Fyne `Shortcutable` (an Entry, a terminal
  widget) gets a shortcut only itself: add your handler there too. The pane owns
  `HostKey`, `OnFocus` and `OnHostPress` (yours are asked or called after its own) and
  `OnFocusOut` (yours replaces its move to Fyne's next focusable).
- **Focus (R46).** The pane is a Fyne focusable: Tab and `w.Canvas().Focus(pane)` give the editor
  the keyboard, a click on a Fyne widget takes it back, ctrl-tab leaves to the next focusable.
  It decides by the cause the view reports (press, host call, key, window reactivated), never by
  timing: do not add your own timers or re-focus on Fyne taps.
- **Overlays and placement.** The pane hides the view while a `dialog.*`, `widget.PopUp` or menu
  overlaps it and gives the keyboard back after. Avoid scroll containers around it: the view is
  cut to the visible part. Removing the pane from the tree only hides it; `pane.Close()` ends it.
- **Threads.** `OnEvent`, `Deliver`, `OpenElsewhere` and `OnCloseOutcome` arrive on the
  editor's goroutines: wrap UI work in `fyne.Do`. `OnFocus` and `OnHostPress` given to the pane
  arrive on Fyne's thread. Wait for `Done` in a goroutine, then `fyne.Do(a.Quit)`.
- **Theme.** With `embed.Options.Look` nil the editor maps the Fyne theme
  (`fyneembed.ThemeFromFyne`) and maps it again when the app's settings change; a changed Fyne
  look then replaces one you set with `SetLook`. Give `Look` to keep the look yours.
- **Close and Sleep.** `pane.Close()`, `pane.CloseDiscard()`, `pane.Sleep()`: the editor's, plus
  stopping the pane's own work; from any goroutine, more than once. `Close` and `Sleep` return
  the editor's refusal (`ErrUnsaved`, `ErrNotAsleep`) and then nothing closes: check it (step 11).
  Wake a slept pane with a new `fyneembed.New` and the same Options.
- **Linux.** X11 only: `-tags nowayland` and `os.Setenv("FYNE_PLATFORM", "x11")` before `app.New`.

The reference host is `cmd/miniharness` (a terminal, typed batches, `kgz` over a socket).

# Part 3: Remote workspaces (`remote` and `remote/server`)

When the worktree lives on another macOS or Linux machine, split the editor across your harness's
own transport: **`remote/server`** embeds in your harness server (no UI toolkit, `ui`, or `view`
imports) and **`remote`** plugs into `embed.Options.Remote` on your client. One server instance
owns one worktree root; one reliable, ordered `io.ReadWriteCloser` byte stream per active workspace
carries everything (file read/save/watch, breadcrumbs, quick-open, cross-file search, diffs,
`gopls` lookups/rename, and relayed `kgz` commands).

## 1. Server side (`github.com/somefunprojects/kaagaz/remote/server`)

```go
srv, err := server.New(server.Options{
    Root:        worktreeRoot, // required; macOS or Linux POSIX path
    WorkspaceID: wsID,         // matched against client HELLO
    Machine:     machineID,    // optional; detects recreated VMs/worktrees on reconnect
    LockDir:     lockDir,      // shared across workspaces on this host for R89 gopls cap (3 max)
    LookupMode:  front.ModeGopls, // or ModeIndex / ModeOff
})
if err != nil {
    return err
}
defer srv.Close()

// For each incoming workspace byte stream from your harness client:
go srv.ServeStream(ctx, stream) // recovers handler panics; stops watchers on return
```

- **Agent `kgz` commands on the remote host:** listen on a Unix socket (`sock.Listen(sockPath)`),
  call `go srv.ServeDTListener(ctx, l)` (or `srv.ServeDTConn(ctx, rw)` per connection), and set
  `KGZ_SOCKET`, `KGZ_WORKSPACE` (`wsID`), and `KGZ_SESSION` in the remote agent's terminal. Stock
  `cmd/kgz` works unchanged: `kgz search`/`refs`/`def` run on the server (reading unsaved client Go
  buffers over the stream), and `kgz open`/`show`/`comment`/`resolve`/`review` relay to the client.
- **Multiple worktrees:** hold one `*server.Server` per active worktree in your harness server
  process; they share one `gopls` pool per git repo via `LockDir` (15-minute idle folder drop, at
  most 3 `gopls` processes machine-wide).

## 2. Client side (`github.com/somefunprojects/kaagaz/remote` + `embed`)

```go
rc, err := remote.NewClient(ctx, remote.ClientOptions{
    Root:      remoteWorktreeRoot, // POSIX path on the remote host
    Workspace: wire.Workspace{ID: wsID},
    Dial: func(ctx context.Context) (io.ReadWriteCloser, error) {
        // Open one fresh ordered byte stream to the remote workspace.
        // Return remote.ErrGone (or wrap it) if the remote machine/worktree is deleted.
        return openWorkspaceStream(ctx, wsID)
    },
})
if err != nil {
    return err
}
defer rc.Close()

ed, err := embed.New(embed.Options{
    Root:     remoteWorktreeRoot,
    Remote:   rc,
    StateDir: localStateDir, // tabs, comments, and review marks stay local on the client
    // Base: "" pins remote HEAD automatically on open (R89).
    // Keys, Look, Deliver, OnEvent, OnCloseOutcome: same as Part 1 / Part 2.
})
```

- **Transport contract:** `Dial` must return a reliable, ordered `io.ReadWriteCloser` whose
  `Close()` unblocks any blocked `Read`/`Write`, with **no byte replay across reconnects**.
  Transient errors back off and reconnect automatically; returning `remote.ErrGone` stops
  reconnecting and shows `"remote workspace gone"`.
- **What stays local:** `StateDir` (tabs, carets, comments, `marks.json` review marks), all open
  buffers, and the UI. Diffs compute on the server (`"base read by host"`) and stream to the
  client with SHA-256 verification.
- **No local `lookup/serve` or local `Control` socket needed:** `embed.New` automatically wires
  remote files, breadcrumbs, quick-open, cross-file search, Go symbols, review, `gopls`
  lookups/rename (`SetLookupMode`/`StopLookups`/`LookupStatus`/`EvLookups`), and incoming relayed
  `kgz` calls when `Options.Remote != nil`.
- **Sleep and Close:** same as Part 1 (`RequestClose`/`RequestSleep`, `SaveAll`/`DiscardAll`);
  close `ed` first, then `rc.Close()`.
