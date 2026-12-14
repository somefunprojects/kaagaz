# embed: the kaagaz editor as a pane in your window

New here, or an agent told to integrate the editor? Start with [INTEGRATE.md](INTEGRATE.md): the steps in order.

TL;DR

- `embed` is the editor, toolkit-free (no Fyne, no connection, no local disk assumed).
  `embed/fyne` (package `fyneembed`) is the Fyne adapter, a Go module of its own.
  `cmd/miniharness` is the reference host: copy it.
- Fyne: `fyneembed.New(win, embed.Options{Root, Deliver, OnEvent}, fyneembed.Options{Shortcuts})`,
  put the pane in your layout, `pane.Editor().Open(path, lines)`. At close: the editor never
  saves on its own (R95). Call `ed.RequestClose()` (its own modal asks: Save all, Discard all,
  Cancel) and quit only when `Options.OnCloseOutcome` says it closed; `Close` refuses with
  `ErrUnsaved` while a file is not clean. Wait for `Done()` off the main thread.
- Agents reach the editor with `kgz` over a Unix socket you create and pass to `Editor.Serve`;
  you set `KGZ_SOCKET` (and `KGZ_WORKSPACE`) in the agent's environment.
- Give each session its own `StateDir` (outside the worktree) and a new editor reopens its
  tabs, caret and scroll, comments and review marks; `pane.Sleep()` frees a hidden session's
  editor. Without a `StateDir` nothing is kept unless you give a `Book`. Unsaved edits are
  never kept across a restart.
- macOS and Linux (X11) only; cgo required.

## 1. Quick start (Fyne)

**Modules.** `github.com/somefunprojects/kaagaz` (package `embed`) and
`github.com/somefunprojects/kaagaz/embed/fyne` (package `fyneembed`), tagged together
(`v0.1.0` and `embed/fyne/v0.1.0` on the same commit). Go 1.26 or newer.

```
go get github.com/somefunprojects/kaagaz@v0.1.0 github.com/somefunprojects/kaagaz/embed/fyne@v0.1.0
```

To work from a checkout instead, `replace` both modules with its paths:

```
replace (
	github.com/somefunprojects/kaagaz => /path/to/kaagaz
	github.com/somefunprojects/kaagaz/embed/fyne => /path/to/kaagaz/embed/fyne
)
```

Then `go mod tidy` (it fills in the indirect requirements and the go.sum; it needs the network,
or a module cache that already holds Fyne and its dependencies) and `go build`.

**Build needs.**

| Platform | Needs |
|---|---|
| macOS | cgo on (the default), the Xcode command line tools: `embed/fyne/native_darwin.m` and the view (`backend/giosurface`) are Objective-C and link AppKit and Carbon. The linker's warning "ignoring duplicate libraries: '-lobjc'" is harmless. |
| Linux | X11 only: build with `-tags nowayland` (so Gio uses X11) and set `FYNE_PLATFORM=x11` before `app.New` (the miniharness's `forceX11`). The C libraries Fyne and Gio need for X11; the editor's own cgo asks `pkg-config` for `x11`, `xi` and `xkbcommon`. |
| elsewhere | no native view: `Attach` returns `giosurface.ErrUnsupported` and the pane shows a placeholder (not built or tried here). |

**main.go** (builds as written against this branch):

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"github.com/somefunprojects/kaagaz/embed"
	fyneembed "github.com/somefunprojects/kaagaz/embed/fyne"
)

func main() {
	root, err := os.Getwd() // absolute; a git work tree also gets the review
	if err != nil {
		log.Fatal(err)
	}
	a := app.New()
	w := a.NewWindow("host")
	status := widget.NewLabel("")
	// A key the host keeps while the editor has the keyboard: Cmd-K (Ctrl-K off macOS).
	palette := &desktop.CustomShortcut{KeyName: fyne.KeyK, Modifier: fyne.KeyModifierShortcutDefault}

	var ed *embed.Editor // set below, before anything can close it
	pane, err := fyneembed.New(w, embed.Options{
		Root: root,
		Deliver: func(ctx context.Context, b embed.Batch) (embed.Reach, error) {
			fmt.Println(b.Text)          // your route to the agent goes here
			return embed.HandedOver, nil // a pipe: handed over, never "delivered"
		},
		OnEvent: func(ev embed.Event) { // the editor's goroutine: hop to Fyne's
			fyne.Do(func() { status.SetText(ev.State.Note) })
		},
		// The editor never saves on its own at close (R95). RequestClose (the
		// window's close, below) closes at once when every file is clean;
		// otherwise the editor's own modal asks the person (Save all, Discard
		// all, Cancel). This is told how it ended, on a goroutine of its own.
		OnCloseOutcome: func(o embed.CloseOutcome) {
			switch o.Kind {
			case embed.Closed, embed.ClosedSaved, embed.ClosedDiscarded:
				<-ed.Done() // off the main thread already: closing needs Fyne's main loop
				if err := ed.Err(); err != nil {
					log.Print(err) // ErrUnsent, ErrNotKept, ErrDraftNotKept: section 6
				}
				fyne.Do(a.Quit)
			case embed.CloseSaveFailed: // the modal stays open: the person chooses again
				for _, f := range o.Left {
					log.Printf("%s not saved: %v %s", f.Path, f.Outcome, f.Why)
				}
			case embed.CloseRefused: // nothing closed
				fyne.Do(func() { status.SetText("not closed: " + o.Why) })
			} // CloseCancelled: the person chose to stay; nothing to do
		},
	}, fyneembed.Options{Shortcuts: []fyne.KeyboardShortcut{palette}})
	if err != nil {
		log.Fatal(err)
	}
	ed = pane.Editor()
	w.Canvas().AddShortcut(palette, func(fyne.Shortcut) { status.SetText("palette") })
	w.SetCloseIntercept(ed.RequestClose) // a dialog of your own instead: closeAsking, below

	w.SetContent(container.NewBorder(status, nil, nil, nil, pane))
	w.Resize(fyne.NewSize(1000, 700))
	if err := ed.Open("README.md", embed.Lines{From: 1, To: 3}); err != nil {
		log.Print(err)
	}
	w.ShowAndRun()
}

// closeAsking is the other way: the host asks in a dialog of its own, then
// saves (or drops) and closes. Close refuses (embed.ErrUnsaved, changing
// nothing) while any file is not clean, so quit only once it returned nil.
func closeAsking(a fyne.App, w fyne.Window, pane *fyneembed.Pane) {
	ed := pane.Editor()
	closeAndQuit := func() { // on Fyne's main thread
		if err := pane.Close(); err != nil {
			dialog.ShowError(err, w) // ErrUnsaved: not clean (yet); nothing was lost, nothing closed
			return
		}
		go func() { <-ed.Done(); fyne.Do(a.Quit) }() // never wait on Done on the main thread
	}
	unsaved := ed.Unsaved()
	if len(unsaved) == 0 {
		closeAndQuit()
		return
	}
	msg := widget.NewLabel(strings.Join(unsaved, ", ") + " not saved.")
	dialog.ShowCustomConfirm("Unsaved edits", "Save all and quit", "Cancel", msg, func(save bool) {
		if !save {
			return
		}
		go func() { // SaveAll waits for every save: never on the main thread
			res, err := ed.SaveAll(context.Background()) // DiscardAll the same way drops them
			if err != nil {
				log.Print(err)
			}
			for _, r := range res {
				if r.Outcome != embed.FileSaved {
					log.Printf("%s not saved: %v %s", r.Path, r.Outcome, r.Why)
				}
			}
			fyne.Do(closeAndQuit) // refuses, and the window stays, if any file is still not clean
		}()
	}, w)
}
```

A file that does not exist is not an error from `Open`: it ends as `EvOpenFailed`. For a real
route to an agent see section 3 and `cmd/miniharness/main.go` (a terminal, typed batches,
the clipboard fallback, `kgz` over a socket). Without Fyne: `embed.New(opts)`,
`ed.Attach(nsWindow)` (an `NSWindow*` on macOS, an X11 window id on Linux),
`ed.SetFrame(x, y, w, h)` (points, top-left of the window's content view) whenever your
layout moves, `SetHidden`, `Focus`, `Blur`, `Close`. `embed/fyne/pane.go` is how one toolkit
does it.

## 2. Reference

**Threads.** Every `Editor` method is safe from any goroutine, the UI thread and host
callbacks included, and none blocks the UI thread (`TestNoEntryPointBlocksHostThread`). `Show` and `WritePNG` wait, so call
them off the UI thread (their rows below say where they refuse with `ErrUIThread`). Work that reads
files or waits for the view runs on the Editor's goroutines; its outcome comes back as an
`Event`. Calls that act inside the workspace (Open's range, `Run`, `Send`, `FileChanged`)
run at the view's next event or frame, so they need an attached view.

### embed.Options

| Field | What | Default (zero value) |
|---|---|---|
| `Root` | the workspace, an absolute path; paths under it are taken in any spelling (symlinks, `/tmp` and `/private/tmp`, letter case) | required: `New` fails without it |
| `Store` | where files are read and written (`filestore.Store`); store names are `Root` joined with the slash path. With nil (the local disk) one exception: a definition, reference or implementation that this machine's gopls finds under its GOROOT or GOMODCACHE opens read-only from that absolute path, read straight from the disk; with a `Store` of your own it never opens and your `Store` never gets a name outside `Root` | nil: the local disk (`filestore.Local`, which polls open files every 300 ms) |
| `Base` | the commit the review compares against: the one the session's worktree was made from (R25). The review needs the local store (`Store` nil or a `filestore.Local`) and `Root` in a git work tree on this machine; with a `Store` of your own there is no review at all, whatever `Base` says (the review pane says the files are not on this machine's disk) | "": with the local store, the commit HEAD names when `New` runs; nothing moves it later |
| `Book` | where comments and batches are kept (`*comments.Book`); yours to close, after `Done`; one live Editor per Book (`ErrBookInUse`, section 8) | nil: with `StateDir`, a comments journal there; without, in memory, gone with the Editor |
| `StateDir` | where the session is kept across restarts (section 5): an absolute directory outside `Root`, made if missing; `New` fails if it is inside `Root` or relative | "": nothing kept, nothing written |
| `Deliver` | takes a sealed batch to the agent (section 3) | nil: sending says there is nowhere to send; nothing is sealed |
| `SessionTitle` | names where batches go, for display ("terminal 2") | "" |
| `AgentRoot` | the directory the agent resolves the batch's paths against, named in the text | "": `Root` |
| `OpenElsewhere` | the person followed a `PATH:LINE` that is not a workspace file (alt-enter), or asked for elsewhere (alt-shift-enter) | nil: the editor says there is nowhere else |
| `OnEvent` | the editor's state as it changes (`Event`) | nil |
| `OnCloseOutcome` | how a `RequestClose` or `RequestSleep` ended (`CloseOutcome`: `Kind`, `Left`, `Why`), on a goroutine of its own (section 6) | nil |
| `Font` | `{Family, Size}`: the code face and size where the look leaves them unset | Go Mono at 14 |
| `SystemFonts` | load system fonts too (CJK, emoji, Menlo) | false |
| `Look` | the look (`view.Theme`), as `SetLook` | nil: note 14's dark look; with `fyneembed`, your Fyne theme |
| `Layout` | `LayoutFile` (the file full width, the review over it on its key) or `LayoutSplit` (side by side). A review not on the screen does no work (no git, no build, no look at the tree): it loads when shown, and `State.ReviewDue` (event `EvReviewDue`) says a change or reload waits for that | `LayoutFile` |
| `TabMarks` | every ordinary tab in every code view drawn (a guide in the indentation, a glyph elsewhere; a tab in blanks the review shows as the change keeps its arrow either way); the person's `view.toggleTabMarks` flips it until `Close` (a wake after `Sleep` starts from this option again), and nothing keeps the flip | false: no ordinary tab drawn anywhere |
| `CloseWait` | how long `Done` waits for the editor's work at `Close` (the outbox) before `Err` says what was not sent; `Close`'s own writes into `StateDir` are waited for up to 2 s more, so `Done` comes at the latest `CloseWait` + 2 s after `Close`; from `Done` none of them starts (section 5). Also each `SaveAll` save's bound (then `FileTimedOut`). `Close` itself never saves | 2 s |
| `HostKey` | sees every key-down aimed at the view first; true: the host takes it | nil (`fyneembed` sets its own) |
| `Shortcuts` | the keys the host keeps (`[]Shortcut`): no command is bound to them, the key strip never offers them | nil (`fyneembed` fills it from its `Shortcuts`) |
| `Keymap` | `{Preset, Bind}`: the commands' keys (section 7) | VS Code preset |
| `OnFocusOut` | the person tabbed out of the editor (ctrl-tab; `backward` for ctrl-shift-tab) | nil (`fyneembed`: Fyne's next focusable) |
| `OnFocus` | the view gained or lost the keyboard, and why (`FocusCause`, R46) | nil |
| `OnHostPress` | a mouse press in your window outside the view | nil |

`fyneembed.New` owns `HostKey`, `OnFocus`, `OnFocusOut` and `OnHostPress`: a `HostKey` you
give is asked after its `Shortcuts`, `OnFocus` and `OnHostPress` are called after its own
handling, and `OnFocusOut` replaces its traversal.

### Callbacks

| Callback | Thread | What |
|---|---|---|
| `Deliver(ctx, Batch) (Reach, error)` | the outbox's goroutine, one batch at a time; `ctx` ends after 30 s or at `Close` | take the batch to the agent; claim no more than you know (section 3). `ErrNotSent`/`ErrBusy` hold it, `ErrRefused` is final, anything else is UNCERTAIN |
| `OnEvent(Event)` | one goroutine of the editor's, in order; never your UI thread | state changed (opened, dirty, selection, comments, delivery, focus, note); `EvLook` with `Contrast`: a look was set and these colour pairs fall short; `EvFonts` with `Fonts`: font files the view refused; `EvLookups` with `Lookups`: gopls's status for this editor changed (with `Serve` only; one event per change) |
| `OpenElsewhere(Ref)` | as `OnEvent`, in order with it | show the place in your UI. `Ref.Path` is workspace-relative for a workspace file, else as written and unchecked |
| `HostKey(KeyPress) bool` | main thread (Linux: the view's event goroutine), during key delivery | true: your app takes the key, the editor never sees it. Answer from state you can read at once |
| `OnFocus(bool, FocusCause)`, `OnFocusOut(backward)` | main thread (Linux: the view's goroutines; embed/fyne moves them to Fyne's) | the view gained/lost the keyboard, and why (R46: press, host call, key, window reactivated; a loss is `FocusLost`); ctrl-tab out of it |
| `OnHostPress()` | as `OnFocus`, in order with it | the person pressed a mouse button in your window outside the view (your widgets, focused or not): told before the `FocusReactivate` such a press causes. embed/fyne lets it beat the view's retake |

Callbacks may call any `Editor` method, `Close` included; `Show` waits, so call it off these threads (its row). After `Close` returns no queued
callback starts; one already running finishes. From the moment `Close` (or `Sleep`) begins,
the view's remaining input is dropped (nothing typed then is handled or saved) and `HostKey`,
`OnFocus`, `OnFocusOut` and `OnHostPress` are not called (R73); the same holds for
`pane.Close()` in `fyneembed`.

### Editor methods

| Method | What |
|---|---|
| `Open(path, Lines) error` / `Reveal(path, Lines) error` | show a file of the workspace (relative, or absolute under `Root`) with lines selected; `Open` also gives the view the keyboard, `Reveal` does not. Returns at once; ends with one `EvOpened` or `EvOpenFailed` (see "Opens" in section 8) |
| `FileChanged(path) error` | a hint that a file changed outside (needed only for a `Store` that cannot watch); every open file is looked at. A change meeting unsaved edits is merged into the buffer with a quiet note, the person's text winning where they meet (R40(a)); the person is asked only when the file is gone or no longer text |
| `Send() error` | as cmd-enter: seal the draft comments into one batch and send it (open files are saved first) |
| `Run(id) error` | run a command by ID (section 7) with no key; does not move the keyboard |
| `Reload(path) error` | replace an open file's text by the file on disk, as `file.reload` does (one undo takes it back); refused, never waited for, while a save of it runs: `ErrSaveUnderWay` ("reload after the save ends"); the key's refusal says the same line in the editor |
| `Ready()`, `Turn(batchID, Turn, detail) error` | the route's news (section 3) |
| `State() State` | `Path`, `Dirty`, `Unsaved` (count), `Selection`, `Focused`, `Pane`, `Drafts`, `Sent`, `Comments`, `Batches`, `Last` (the newest batch), `Note`, ... |
| `WritePNG(io.Writer) error` | a PNG of the editor as it is now: a change asked before the call (`Open`, `Reveal`, `Run` such as back and forward, an agent's request) is in the picture. Which frame: pane on screen (not `SetHidden`, a frame with a size, your window visible, not minimised or fully covered, the app not hidden) → the pane's next real frame, the one the screen shows (WritePNG asks for it and waits; it never draws ahead of the screen, so a click is never judged against a state nobody saw); pane off screen (any of those not so: it draws no frames) → a frame WritePNG draws itself, in which the work waiting for a frame runs. It waits up to 5 s for what is under way (an Open being resolved or read, a review being built, frames still asked for), else `ErrNotSettled`; it never gives an older picture. `ErrUIThread`: called on your UI thread (the macOS main thread, the view's goroutine, inside `HostKey`/`OnFocus`/`OnFocusOut`/`OnHostPress`), whether or not the pane is on screen: as `Show`, call it from another goroutine (on Linux your toolkit's main thread is not detected; call it off that thread too). `ErrNoPicture`: not attached, the view not made yet, no size or scale yet (never shown and no `SetFrame` with a size), over 8192 px a side, or the pane on screen drew no frame in 5 s. Limits: device pixels at the scale the view last drew with (before that, the window's; Linux: `SetScale`'s), the size of the frame last set (on screen: of the frame drawn); the editor alone, on opaque white where it paints nothing: no pointer cursor, no input-method candidate window, nothing drawn over the pane (Fyne popups, overlays), no native dialogs; caret and hover as the editor holds them (the caret may be in its off phase). Your window's frames wait for it (one frame and the rasterising, tens of ms). `ErrNotSettled` also when your main thread did not answer whether the pane is on screen within the 5 s (its text says so). Linux is untested: there the pane counts as on screen unless `SetHidden(true)` or no frame, so WritePNG waits for the pane's next frame; expected, not claimed: a fresh picture if Gio draws while your window is unmapped or minimised, else `ErrNoPicture`. Call `SetHidden(true)` when you hide or minimise the window so WritePNG draws its own frame |
| `Unsaved() []string` | files not clean (unsaved, in doubt, or a save, reload or merge running), read from each document's close state; after a `CloseDiscard`'s `Done`, what it dropped (section 6) |
| `Close() error`, `CloseDiscard()`, `Done() <-chan struct{}`, `Err() error` | section 6: `Close` refuses (`ErrUnsaved`) while a file is not clean; it never saves |
| `RequestClose()`, `RequestSleep()` | close (sleep) now if every file is clean, else ask the person in the editor's own modal; `Options.OnCloseOutcome` says how it ended (section 6) |
| `SaveAll(ctx) ([]FileResult, error)`, `DiscardAll(ctx) ([]FileResult, error)` | save (drop) every file not on disk, one result per file, awaited; then `Close` (section 6) |
| `Sleep() error` | close a hidden editor to wake it later with `New` and the same `Options`: refuses (`ErrNotAsleep`, naming them) while closing would lose something (section 6); otherwise closes as `Close` does |
| `New(Options) (*Editor, error)` | a function, not a method: with a `StateDir` an Editor of this process is still letting go of (after its `Sleep` or `Close`, before its `Done`), it waits up to 1 s on the caller's thread, then goes on loading off it so the new editor gets the whole state; after that Editor's `Done` it never waits (section 5) |
| `SetLook(view.Theme) []view.ContrastIssue` | colours, faces and sizes; relayout at the next frame (section 6, "Text size") |
| `Commands() []Command`, `Unbound() []string`, `Lost() []string` | the commands and their live keys; commands left with no key; the text's own keys you keep (section 7) |
| `SetCapture(bool)`, `Capturing() bool` | give this view every key (section 7) |
| `Serve(ctx, wire.Listener, ServeOptions) error` | answer `kgz` on a listener you made (section 4); call before the first `Open` |
| `Show(ctx, wire.ShowRequest) (wire.ViewInfo, error)` | run a control `Show` in-process (tours, files, refs, review, review places/order), sharing the same path and returning the same `wire.ViewInfo` and `*wire.Error` refusals as over `Serve` (`From.Program` defaults to `"host"`). Blocks on disk I/O, startup, and the next frame: call off the UI thread (returns `ErrUIThread` on the macOS main thread even before `Attach`, on the view's goroutine, or inside `HostKey`/`OnFocus`/`OnFocusOut`/`OnHostPress`; on Linux, call `Show` off the toolkit's main thread; it is not detected there) |
| `SetLookupMode(LookupMode)` | `LookupGopls`, `LookupIndex` (by-name index answers only, labelled "index only in this editor"; gopls never started for it) or `LookupOff` (no lookups: "lookups are off in this editor"). Leaving `LookupGopls` drops this editor's worktree from its gopls, which exits when no editor holds a worktree in it; coming back starts nothing until the next question. Set before `Serve` has made the lookups, it is their first mode |
| `StopLookups()` | stop the gopls of this editor's repository now, for every worktree it holds (a start under way is cut, and so is every question waiting for one); the next question starts it again. By-name index answers go on meanwhile |
| `LookupStatus() LookupStatus` | gopls's latest status for this editor's worktree, as the last `EvLookups` said: `off`, `starting`, `loading` (the worktree was added to gopls, which loads its packages; no answer there yet), `ready`, `stopped` (by `StopLookups`, or gopls mode came back with no gopls holding the worktree), `stopped: idle`, `stopped: cap`, `stopped: memory`, `elsewhere` (another process holds the repository's gopls), `failed`; "" before any |
| `Attach(parent uintptr) error`, `SetFrame(x, y, w, h)`, `SetScale(float32)`, `SetHidden(bool)` | the native view: without Fyne only (`fyneembed` calls these). `SetScale` is pixels per point; macOS ignores it |
| `Focus()`, `Blur()`, `Restore()`, `Focused() bool` | the keyboard: give it to the view, take it back, give it back as your window becomes active again, ask |
| `embed.Version() string` | the kaagaz commit your binary embeds, from Go's build info: kaagaz's own `vcs.revision` (plus `+dirty` when modified) when it is the main module; its module version when it is your dependency (a pseudo-version names the commit); `"unknown"` under any `replace` of kaagaz (a local checkout included), in a `go.work` that holds kaagaz, or with no build info |
| `embed.WindowActive(parent) bool` | Linux only: whether your X11 window is active, by the view's rule; false elsewhere |
| errors | `ErrClosed` (a call after `Close`), `ErrAttached` (a second `Attach`), `ErrUnsaved`, `ErrUnsent`, `ErrNotAsleep`, `ErrNotKept`, `ErrDraftNotKept`, `ErrInputStuck` (section 6), `ErrUIThread` (`Show` or `WritePNG` called on the UI thread); `ErrNoPicture`, `ErrNotSettled` (`WritePNG`); every error a method returns is one of these (or wraps one, or is a `*wire.Error` from `Show`, or the context's own error when `Show`'s ctx ends first), never one a host cannot name; `Deliver`'s `ErrNotSent`, `ErrBusy`, `ErrRefused` (section 3); `ErrNoSurface` is kept for old callers and never returned |

### fyneembed

| Name | What | Default / thread |
|---|---|---|
| `New(win, embed.Options, Options) (*Pane, error)` | makes the Editor and the widget; with `Look` nil the editor follows your Fyne theme (`ThemeFromFyne`) and again whenever the app's settings change it | call on Fyne's main thread (or before `ShowAndRun`) |
| `Options.Shortcuts` | the keys you keep while the editor has the keyboard; they go to Fyne's main menu, then your `canvas.AddShortcut` handlers | nil |
| `Options.MinSize` | the widget's minimum size | 200 x 120 |
| `Options.Sync` | how often the pane checks its place and the overlays between Fyne layouts | 50 ms |
| `Pane.Editor() *embed.Editor` | the editor | any goroutine |
| `Pane.Close() error`, `Pane.CloseDiscard()` | `Editor.Close` (refuses with `ErrUnsaved`, nothing changes, while a file is not clean: it never saves) or `Editor.CloseDiscard` (drops unsaved text), then the pane's work stops; the widget stays a placeholder. The editor closing by `RequestClose` stops the pane too | any goroutine, more than once |
| `Pane.Sleep() error` | `Editor.Sleep`, then the pane's work stops as at `Close`; refused, nothing changes. Wake with a new pane and the same Options | any goroutine |
| `Pane.Show()`, `Pane.Hide()` | Fyne's; hiding the pane hides the view | main thread |
| `FocusGained`, `FocusLost`, `TypedRune`, `TypedKey`, `CreateRenderer` | Fyne's interfaces: `canvas.Focus(pane)` and Tab give the editor the keyboard | Fyne calls them |
| `ThemeFromFyne(theme, variant) view.Theme` | the look read from a Fyne theme (section 8, "Theme") | any |

## 3. Delivering comments (R26)

`Batch.Text` is the batch rendered for an agent: type it or send it as it is. `Batch.Items` is
the data `Batch.Text` was rendered from. An item's lines are of the file as
read just before `Deliver`, unless its `Status` is `"changed-since"` (that read did not bear the
place out: quote and lines are as written), `"orphaned"` (the place is lost: find it by the
quote; the lines are as commented) or `"removed"` (`embed.StatusRemoved`: path, lines and
quote are of the base named by `Base` and `BaseID`, not of the file). An item whose `Status` is
`"discarded"` (`embed.StatusDiscarded`) was deleted by the person while its batch waited: no
words, not to act on. Each comment's words are at most `comments.MaxText` (64 KiB), but a batch
has no total cap: twenty drafts at the limit make well over 1 MiB of `Batch.Text`. A route with
a smaller bound (a 1 MiB `wire` frame, a terminal that chokes on a large paste) must not cut it:
return `ErrRefused` (final, said) or `ErrNotSent` (held). With the default Book,
`Err()` after `Done` wraps `ErrUnsent` when `Close` took comments that were never sent, and its
text says why each did not go.

### Why a batch was not sent, or is held: where you read it

Wrap the reason in the error `Deliver` returns, and the editor keeps it: `fmt.Errorf("%w: pty 2
is gone", embed.ErrNotSent)`. Nothing replaces it with a bare sentinel. You read it in:

| Where | What | For |
|---|---|---|
| `State().Last.Detail` (and `Event.State` of `EvDelivery`) | text: `disconnected: pty 2 is gone`, `agent is working: terminal is mid-paste`, the refusal's words, the UNCERTAIN error's words; kept by the Book, so it survives a restart | any state of the newest batch: held, rejected, uncertain, or held behind another (`waiting for you to say the previous batch was taken`) |
| `Editor.BatchStates()` | every batch the Book holds, oldest first: `ID`, `Seq`, `Delivery`, `Detail` (the text above, for each; an `EvDelivery` also comes when an older batch moves or changes its reason) | why an older batch is held, queued or uncertain, while the editor runs |
| `Editor.BatchErr(batchID)` (any batch `BatchStates` lists), `Event.Err` of `EvDelivery` (the newest batch's) | the error as `Deliver` returned it (a panic with an error value is wrapped too, so `errors.As` reaches it): `errors.Is` finds `ErrNotSent`, `ErrBusy`, `ErrRefused` (and `agentport.ErrUncertain` for a `Deliver` that outlived the editor or panicked), `errors.As` reaches your own type. `nil` when the batch has none (delivered, or waiting behind another batch); lost at a restart (the text is not) | the batch's current state only: it ends when the batch moves on |
| `Err()` after `Done` | `ErrUnsent`, now with each batch that never went or may have (`batch 2 held: disconnected: pty 2 is gone`); `errors.Is` finds `ErrUnsent` and what `Deliver` returned for them, `errors.As` your type | batches the editor's own Book lost at `Close` |
| the editor's strip | the tray note names the first held batch whose route said no, the newest refused batch, and an uncertain batch's reason; a held comment's label says `queued: <why>` | the person |

`ErrNotSent` is still `agentport.ErrDisconnected` (`errors.Is` works with either); the cause
is not in the sentinel but in what you wrapped around it.

Pick the `Reach` that says what your route knows:

| Your route | Return | Then |
|---|---|---|
| typed and entered, piped | `HandedOver` | nothing: the next batch follows when there is one |
| left for the person (in a terminal's line, on the clipboard) | `HandedOverWait` | `Ready()` when they took it, or the next batch waits for ever. Only on evidence: their enter on the line the batch is in (not a line break inside a paste, not alt-enter), or their explicit confirm (a Taken button); for the clipboard, only the confirm: a text sink ends at handed over (R26), and an `ls` before pasting must not put the next batch over this one |
| your session queues it | `Queued` | `Turn(id, TurnStarted/TurnDone/TurnFailed/TurnLost, why)` as you learn, or `Ready()` once the session is idle (ends its turn as done) |
| the agent started on it | `Started` | as for `Queued` |
| cannot take it now | `ErrBusy` / `ErrNotSent` | `Ready()` when you can |

`Turn`, `Ready` and `Deliver`'s return may arrive in any order (a crash seen on another
goroutine before `Deliver` returns): a batch's state only moves forward, the first end
reported wins, and `Ready` during a `Deliver` says nothing of that batch.

Typing into a terminal: send the text as a bracketed paste only if the program reading it
turned that mode on (`CSI ?2004h`); otherwise line breaks are enters and every line runs.
Mode 2004 means a line editor is reading, not that an agent is: a shell at its prompt
turns it on too (a nested one, ssh, tmux, `docker exec` look like any other program), so
press enter after a batch only when the foreground program is a known agent by executable
name (the miniharness: claude, codex, opencode, aider, gemini, goose; `-agents` to
change); never for anything unknown. A program can die
without turning the mode off: tie the mode to the foreground program that set it.
`cmd/miniharness/internal/host` does all of this (the pty's foreground process group,
`PtyForeground`, `ProgramName`), falls back to the clipboard, and takes a waiting batch as
taken only on the evidence above (`Terminal.Confirm` for the person's word).

## 4. How the agent reaches the editor (`kgz` and the control socket)

The editor sets no environment variable and makes no socket: you do both. The agent then runs
`kgz` (built from `cmd/kgz`: `go build -o ~/bin/kgz ./cmd/kgz`, run in the checkout) inside the environment you gave it.

```go
import "github.com/somefunprojects/kaagaz/wire/sock"

path, err := sock.NewPath() // see the table below
ln, err := sock.Listen(path) // mode 0600; refuses a socket another editor answers on
err = ed.Serve(context.Background(), ln, embed.ServeOptions{Workspace: id, Peer: "my harness"}) // before the first Open
// in the agent's environment:
//   KGZ_SOCKET=<path>   KGZ_WORKSPACE=<id, optional>   KGZ_SESSION=<a label for the terminal, optional>
```

| What | Value |
|---|---|
| socket directory (`sock.Dir()`) | `$XDG_RUNTIME_DIR/kaagaz` when that is set, else `kaagaz-<uid>` under the temporary directory (`os.TempDir()`: `$TMPDIR` on macOS, e.g. `/var/folders/…/T/kaagaz-501`); made 0700, refused if another user owns it or others can enter it |
| socket file (`sock.NewPath()`) | `kgz-<pid>.sock`, and `kgz-<pid>-<n>.sock` for the next ones in the same process; at most 103 bytes |
| `KGZ_SOCKET` | the socket's path. Without it `kgz` uses the one live socket in the socket directory, and refuses when there are several |
| `KGZ_WORKSPACE` | optional: your id for this workspace, the same string as `ServeOptions.Workspace`. A `kgz` without it is answered whatever `ServeOptions.Workspace` is. A `kgz` that states one is refused (R31(2)) when it differs from `ServeOptions.Workspace`, and also when `ServeOptions.Workspace` is "" (the editor cannot confirm it). The process's own `KGZ_WORKSPACE` is never used by `Serve` |
| `ServeOptions.Peer` | names this editor in the handshake's error messages; "" is "embedded editor" |
| `ServeOptions.Lookups` | the lookups' first mode (`SetLookupMode`); the zero value is `LookupGopls` |
| `ServeOptions.LookupIdle` | a worktree with no Go question for this long is dropped from its gopls, which exits when it holds none; 0 is 15 minutes |
| `ServeOptions.LookupCap` | the most gopls processes of every kaagaz editor of this user on the machine (`kgz` windows and panes, any process); at the cap the least recently asked one stops for the newcomer, whose questions get index answers ("stopped: cap") until it has stopped. 0 is 3; below 0, no cap |
| `ServeOptions.LookupWalkFirst` | true: go to definition (cmd-click, cmd-B) waits for the tree walk, as before 2026-12-08. False (the default): it jumps on an answer from the last walk, then walks; if the walk finds another answer or cannot confirm, the strip says "Stale · X now path:line" (or "Stale · X · why") while the caret stays there. It never jumps again |
| `ServeOptions.LookupMemory` | bytes: a gopls whose footprint (macOS phys_footprint) passes it, with no question in flight, is stopped ("stopped: memory") and the next question restarts it warm. 0 is off; it does nothing off macOS |

`LookupIdle`, `LookupCap` and `LookupMemory` are the process's: editors of one process share
one set, and the last `Serve`'s nonzero values hold.
| `KGZ_SESSION` | labels which terminal asked; nothing else |

`kgz open PATH[:LINE[-LINE]]`, `kgz show --refs`, `kgz tour`, `kgz review`, `kgz comment`, `kgz resolve`, `kgz search`,
`kgz refs`, `kgz def`: `kgz open -h` prints them all. Relative paths on the command line are taken
from `kgz`'s working directory; stop paths inside `kgz tour` and `kgz review order` files are
relative to the worktree root, whatever directory `kgz` is run from. A tour is plain text, not
Markdown: no fences, no mermaid; show structure with a stop at the code, or one short line like
`A -> B -> C`. A `kgz` request never takes the window's keyboard; it changes what the view shows.
Nothing answers until the first `Open` has made the workspace: `kgz` waits 3 s and says the
editor is not ready.

**A sandboxed agent** (one that sees the same file paths as the host) needs: `KGZ_SOCKET` in its
environment, `kgz` on its `PATH`, and leave to connect to that one socket file. `KGZ_WORKSPACE`
is optional; set it only when you gave `ServeOptions.Workspace` the same id, since a `kgz`
stating it to an editor served with `Workspace` "" is refused. `kgz` stats the path and then connects to it; a connect to a Unix socket is not a file
read, so the sandbox must allow it as such. Nothing else of the editor's is needed when
`KGZ_SOCKET` is set.

`Serve` also turns on the editor's own lookups, in-process: cmd-click and go to definition,
search across files (cmd-shift-F), and quick open's list of the workspace's files. Without
`Serve` they say there is no lookup service (and quick open lists open tabs and recent files
only). Search and quick open's list work for any `Root`; go to definition, references, gopls
and `kgz refs`/`def` need `Root` inside a git worktree (see "A notes folder shared by sessions").

## 5. Where state lives

`Options.StateDir` keeps one session for one worktree. Give each session its own directory,
outside its worktree (`New` refuses one inside `Root`). A new Editor with the same `StateDir`
and `Root` puts the session back. Its files are kgz's: `session.json` (the tabs),
`marks.json`, `comments/<hash>-<name>/comments.jsonl` (with `Book` nil) and `lock`.

| State | With `StateDir` | Without |
|---|---|---|
| the file side's tabs (open files), their order, the one shown | reopened by the next Editor, without taking the keyboard; a host `Open` made right after `New` is shown over them | lost |
| the side with the keys (the file side, or the review and results side) | put back, unless something placed the keys first (a host `Open`, a command, the person) | lost |
| the review and results side's tabs | the review tab is always there; results tabs (a search's, a lookup's) are not kept | the same |
| caret and scroll of each tab | put back; a file changed since opens at the nearest line that reads as the caret's did (within 40 lines), else at the line number clamped; a tab you already moved (a host `Open` with lines) keeps yours | lost |
| comments and batches | with `Book` nil, the comments journal in `StateDir`; a `Book` of yours keeps its own (then `StateDir` holds none) | `Options.Book`; nil is an in-memory Book |
| review marks | `marks.json` | in memory, lost |
| the review's base | `Options.Base`, or the commit HEAD names at `New`: not kept. After a restart the default is the new HEAD; keep the session's base and give it as `Base` | the same |
| unsaved edits | not kept: `Close` and `Sleep` refuse while there are any; `RequestClose` asks the person, `SaveAll`/`DiscardAll` save or drop them (section 6) | the same |
| the look and text size | yours to keep (`Look`, `SetLook`, `Font`) | the same |
| gopls's lock (R49a) | `lookup-<hash>.lock` in the socket directory, held while a gopls runs for that repository and deleted when it stops; beside it `lookup.slots` (the cap's count, listing the locks claimed) and `lookup-<hash>.stop` (a request to give up a slot, while one is pending). Not session state: `Sleep` and `Close` drop this editor's worktree from its gopls, which exits when it holds none; a crashed holder's lock is freed with its process, and its file is removed by a later editor | the same |

The session is written within about a second of a change, and at `Close`, `CloseDiscard`
and `Sleep`: a temporary file, synced, renamed. A process that is killed loses at most that
last second.

Swapping editors on one `StateDir`: after the old editor's `Done`, `New` owns the `StateDir` at
once and never waits for the old one. From `Done` no write of the old editor's starts there; per
file (`session.json`, the comments journal and its drafts, `lock`) nothing of the old editor lands
after anything the new one wrote or read. A write already under way at `Done` may still land,
before the new editor reads (`Err` says "maybe kept"). `StateDir` is not promised byte-still after
`Done`: the review marks' writer finishes changes queued before it (they are the file's, for the
next editor), and on a disk stuck in the kernel the new editor says "state not kept yet" and reads
once the disk answers. Removing `StateDir` and making it again at the same path gives a new one:
no late write of the old editor (but the marks') lands in it. Another process on the same
`StateDir` (kgz) is held off by the lock files only, on unix.

Nothing kept stops the editor from opening. Each problem is said in `State().Note` in one line
starting "session: " and the editor opens without what it could not read:
- a gone file is not reopened ("N not reopened: PATH (gone)", up to three names), nor a file
  whose real path is outside `Root`;
- a damaged, unreadable or newer `session.json` reopens no tabs;
- a damaged comments journal keeps every record it can read (a torn end is cut) and counts
  the rest;
- an unreadable `marks.json` is moved aside to `marks.json.unread-TIME` and the review starts
  with no marks;
- a `StateDir` that cannot be made keeps nothing;
- a session write that fails is said once.

**One Editor per `StateDir`.** A second Editor on a `StateDir` another live Editor holds keeps
nothing (no tabs read, comments in memory, nothing written) and says so. An Editor of this
process that is closing (`Close`, `Sleep`) hands the state on: see `New` in section 2.

## A notes folder shared by sessions

A project's notes folder (not a git repository, shared by all its worktrees) is shown as an
Editor of its own, `Root` the notes folder:

- **One notes Editor per project**, shown in every session of that project. The host makes it
  once and keeps that one instance, rather than making one per session.
- **Its own `StateDir` and its own `Book`.** The `StateDir` is not a session's and lies outside
  the folder (`New` refuses one inside `Root`). One `Book` serves one live Editor: `New` refuses
  a `Book` another live Editor holds (`ErrBookInUse`).
- **Quick open and search work; there is no review and no gopls.** With `Serve`, quick open lists
  the folder's files and search across files (cmd-shift-F, and an agent's `kgz search`) searches
  them, as in a git worktree. The list skips names starting with "." and directories named
  `node_modules`, reads no `.gitignore`, follows no symlink, does not enter a directory holding
  a `.git`, and leaves out files over 16 MiB. A walk lists at most 50,000 files and 256 MiB of
  files, stops after 5 seconds, and enters 64 directory levels; when one of these leaves files
  out, the list's last line and the search's line say so. `SetLookupMode(LookupOff)` turns search off too. The review says
  the folder is not in a git work tree; go to definition says "no lookup service here (not a git
  worktree)"; `kgz refs` and `kgz def` say the editor does not answer them.
- **Two live editors on one folder:** if a host opens the same folder in two of them, the later
  save writes its own text over the other's saved change, with no prompt or error (R39): on the
  lines both changed always, and on any other line whenever the saver had not brought that
  change in yet (it saved within moments of the other's save), in which case the change is lost
  with no note to the saver. The most either is told is a quiet line in the file's strip that
  calls the other editor "the agent".

## 6. Closing, unsaved edits, text size

**Closing** (R95: the editor never saves on its own at close). `Close` and `Sleep` refuse,
changing nothing, while any file is not clean (unsaved, a save in doubt, or a save, reload or
merge running): the error wraps `ErrUnsaved` and `ed.Unsaved()` names the files. Two ways:

- **Ask** (the usual one): call `ed.RequestClose()` (or `RequestSleep()`). With every file
  clean it closes at once. Otherwise the editor opens its own modal in its pane, naming the
  files, with Save all, Discard all and Cancel; it takes all input until answered.
  `Options.OnCloseOutcome` is told how it ended: `Closed`, `ClosedSaved`, `ClosedDiscarded`,
  `CloseCancelled` (everything as it was, the keys in the editor), `CloseSaveFailed` (`Left`
  names the files not saved and why; the modal stays open), or `CloseRefused` (`Why`).
- **Force**: `ed.SaveAll(ctx)` or `ed.DiscardAll(ctx)`, awaited off the main thread, one result
  per file (`FileSaved`, `FileRefused` with why, `FileUnknown`, `FileTimedOut`,
  `FileDiscarded`; each save bounded by `CloseWait`), then `ed.Close()`. `ed.CloseDiscard()`
  drops whatever is unsaved and closes: the explicit drop.

A host that never asks (no `RequestClose`, no `SaveAll`/`DiscardAll`) cannot close while a file
is not clean: `Close` keeps refusing until it calls `CloseDiscard`.

**Input under way** (R105): `Close`, `Sleep`, `SaveAll`, `DiscardAll` and `CloseDiscard` first
wait for input the view is taking in at that instant (a key, a click, an input method's edit)
to end, then decide; the person's last key is in what they find. The wait holds no lock and
normally lasts a moment; it is bounded at 2 s. A host never sees a "busy, try again" and needs
no retry loop. Past the bound the input handler is stuck: `Close`, `SaveAll` and `DiscardAll`
return `ErrInputStuck` (`Sleep`: `ErrNotAsleep` wrapping it) and change nothing;
`CloseDiscard` closes all the same. Calling them from inside the editor's own input handling
(the view's goroutine) waits for that input itself, so it always meets the bound.

An agent can save or drop over the control socket: `kgz save-all` and `kgz discard-all` print a
result per file (a discard leaves one line in the editor naming the files). Neither closes the
editor: whether it closes is the host's call.

After a close, off the main thread, wait for `ed.Done()` (closed when the editor's work is over,
its writes into `StateDir` included, so `StateDir` may be reused or removed then; at the latest
`CloseWait` + 2 s after the close); not on the main thread: a slow disk makes that wait as long.
Then `ed.Err()`:
with the default Book in memory (no `StateDir`), `ErrUnsent` if comments not sent (or whose
delivery is uncertain) went with it; with a `StateDir`, `ErrNotKept` if the session could not
be written there; `ErrDraftNotKept` if the comment box held typing that the Book refused (its
text is in the log). After `CloseDiscard`, `Unsaved()` names what was dropped. Close the Book
you gave, if any.

**Sleep** (a hidden session's editor, freed until you show it again): `pane.Sleep()` (or
`ed.Sleep()`). It closes only if closing would keep everything; otherwise it changes nothing
and returns `ErrNotAsleep` naming what would be lost:
- files with unsaved edits;
- comments a Book keeps only in memory (no `StateDir`, the second Editor on one, or a `Book`
  of yours over a `comments.MemJournal`), or typing in the comment box such a Book would lose;
- a session `StateDir` could not be written to;
- input under way that did not end within 2 s (`ErrInputStuck`; see "Input under way" above).

It reads the documents themselves, not the last frame, and never saves or discards an edit
itself: `RequestSleep()` asks the person, or `SaveAll`/`DiscardAll` first, then `Sleep` again. Asleep: no file polled, no view
drawn, the editor's worktree dropped from its gopls as at `Close` (in the background; gopls
exits when it holds no worktree), `Done` and `Err` as after `Close`. Wake it with `New` (a new pane) and the same
`Options`. `Sleep` after `Sleep` returns nil, after `Close` `ErrClosed`.

Inside the editor, closing a tab with unsaved edits (cmd-W, `tab.close`) asks in the editor's
own line, as R85b says (or refuses with a sentence while its save is under way, or while a
comment box or multibuffer still shows its text). Closing the whole editor asks through `RequestClose` (above).

**Text size** (R78: one size scales all text; the host owns fonts):

| Way | When | What |
|---|---|---|
| `Options.Font{Family, Size}` | given to `New` | the code face and size where the look leaves them unset |
| `Editor.SetLook(l)` with `l.Code.Size`, `l.Interface.Size` | any time | everything is laid out again at the next frame, caret and scroll kept. `Interface.Size` 0 follows `Code.Size` |
| `fyneembed`, `Options.Look` nil | any time | the pane maps Fyne's `SizeNameText` to both sizes, and maps again when the app's settings change (a theme with another text size: `app.Settings().SetTheme(t)`) |

Changing it while the editor runs (`a` and `ed` as in the quick start):

```go
s := a.Settings()
l := fyneembed.ThemeFromFyne(s.Theme(), s.ThemeVariant()) // or your own view.Theme
l.Code.Size, l.Interface.Size = 18, 18                    // Interface.Size 0 follows Code.Size
ed.SetLook(l)                                             // laid out again at the next frame
```

With `fyneembed` and `Options.Look` nil the pane keeps following Fyne: at each change of the
app's settings it maps the Fyne theme again, and if that look differs from the last Fyne look
it mapped, it replaces a look you set this way. A settings change that leaves Fyne's look as
it was keeps yours. Give
`Options.Look` to keep the look yours. In that following mode the Fyne theme gives the code
size and monospace face, so `Options.Font` changes nothing there. No key changes the size in
the embedded editor: cmd-=, cmd-- and cmd-0 are the standalone window's only. `SetScale` is
not a text size: it is the display's pixels per point (DPI), which the pane sets on Linux and
macOS ignores.

## 7. Keys

Your harness keeps Cmd-K, Cmd-1..9 and Cmd-Option-1..9 (Ctrl for Cmd off macOS). Neither preset
binds any of them. List them, and any other key of yours, in `fyneembed.Options.Shortcuts`
(Fyne has no way to list a canvas's shortcuts): while the editor has the keyboard they go to
Fyne's main menu and then your `canvas.AddShortcut` handlers; every other key goes to the editor.
Fyne gives a shortcut typed in a focused `fyne.Shortcutable` (an Entry, a terminal widget) to
that widget only: add your handler to it too (`cmd/miniharness/shortcuts.go`,
`addHostShortcut`). Keys match as Fyne names them: digits and non-printing keys by position
(Cmd-Shift-8 is `Key8`, on AZERTY too), other keys by what they type on the current layout
without modifiers (Cmd-Shift-= is `KeyEqual`). The adapter also passes them on as
`embed.Options.Shortcuts`: they are the reserved keys. Without the adapter, list what your
`HostKey` takes there.

Every editor action a host may want is a named command; `Editor.Commands()` lists each
(`ID`, `Title`, `Keys` live now) and `Editor.Run(id)` runs one with no key (your palette or
button; it does not move the keyboard, so `Focus` too after `CmdComment`). The keys as
`Commands()` reports them on this branch, with no `Shortcuts` ("—": no key; R86: a preset key
does what that IDE's users know, or nothing, so the fold toggles have none there and the one-way
`fold.*` commands carry the IDEs' fold keys):

| ID | VS Code preset (default) | JetBrains preset | standalone (capture on) |
|---|---|---|---|
| `comment.add` (comment on the selection) | ctrl-alt-C, alt-F8 | ctrl-alt-C, alt-F8 | cmd-K, ctrl-alt-C |
| `comment.toggleBox` (open or close the comment at the caret) | ctrl-alt-K | ctrl-alt-K | ctrl-alt-K |
| `comment.edit` (edit the comment at the caret) | ctrl-alt-shift-K | ctrl-alt-shift-K | ctrl-alt-shift-K |
| `comment.next` (next comment) | ctrl-alt-J | ctrl-alt-J | ctrl-alt-J |
| `comment.previous` (previous comment) | ctrl-alt-shift-J | ctrl-alt-shift-J | ctrl-alt-shift-J |
| `comment.delete` (delete the selected comment) | cmd-alt-shift-backspace | cmd-alt-shift-backspace | cmd-alt-shift-backspace |
| `batch.send` (send the comments to the agent) | ctrl-alt-enter | ctrl-alt-enter | ctrl-alt-enter |
| `batch.retry` (send the uncertain batch again) | ctrl-alt-shift-enter | ctrl-alt-shift-enter | ctrl-alt-shift-enter |
| `batch.abandon` (give up on the uncertain batch) | ctrl-alt-shift-backspace | cmd-alt-backspace | ctrl-alt-shift-backspace |
| `pane.file` (go to the file side) | — | — | — |
| `pane.review` (go to the review) | cmd-alt-R | cmd-alt-R | cmd-alt-R |
| `side.other` (go to the other side) | cmd-alt-\ | alt-tab | cmd-alt-\ |
| `tab.next` (next tab) | cmd-shift-] | cmd-shift-] | cmd-shift-] |
| `tab.previous` (previous tab) | cmd-shift-[ | cmd-shift-[ | cmd-shift-[ |
| `tab.toSecondSide` (move the tab to the second side) | ctrl-cmd-right | ctrl-cmd-right | ctrl-cmd-right |
| `tab.toFirstSide` (move the tab to the first side) | ctrl-cmd-left | ctrl-cmd-left | ctrl-cmd-left |
| `tab.split` (show the tab in the other side too) | cmd-\ | cmd-\ | cmd-\ |
| `split.turn` (turn the split) | — | — | cmd-alt-shift-\ |
| `review.reload` (load the change set again) | ctrl-alt-L | ctrl-alt-L | ctrl-alt-L |
| `review.markReviewed` (mark reviewed) | ctrl-alt-E | ctrl-alt-E | ctrl-alt-E |
| `git.toggleBlame` (show or hide who last changed the caret's line) | ctrl-alt-B | ctrl-alt-B | ctrl-alt-B |
| `review.foldItem` (fold the item, or open it) | — | — | — |
| `review.foldReviewed` (fold everything, or open it all) | — | — | — |
| `fold.close` (fold the item) | cmd-alt-[ | cmd-minus | cmd-alt-[ |
| `fold.open` (open the folded item) | cmd-alt-] | cmd-= | cmd-alt-] |
| `fold.closeAll` (fold everything) | cmd-alt-shift-[ | cmd-shift-minus | cmd-alt-shift-[ |
| `fold.openAll` (open everything) | cmd-alt-shift-] | cmd-shift-= | cmd-alt-shift-] |
| `review.foldFile` (fold every item of the caret's file) | — | cmd-alt-minus | — |
| `review.unfoldFile` (open every item of the caret's file) | — | cmd-alt-= | — |
| `review.showGenerated` (show the generated files' rows) | — | — | — |
| `review.hideGenerated` (the generated section as one row) | — | — | — |
| `review.showTests` (show the test files' rows) | — | — | — |
| `review.hideTests` (the tests section as one row) | — | — | — |
| `review.showBinary` (the binary files as rows) | — | — | — |
| `review.hideBinary` (the binary section as one row) | — | — | — |
| `review.orderByCalls` (each section in call order, a file's items together; how a review opens) | — | — | — |
| `review.orderDefault` (the review in rank order) | — | — | — |
| `review.order` (the agent order list in a results tab; the review header's Order button) | — | — | — |
| `review.openOld` (the item's file as it was at the base, read-only, beside the review) | — | — | — |
| `review.oldFollow` (a toggle: the old version beside the review follows the change the keys are on; needs two panes) | — | — | — |
| `review.toFile` (go to the place at the caret in the file) | cmd-alt-G | cmd-alt-G | cmd-alt-G |
| `review.nextItem` (next review item) | alt-F5 | ctrl-alt-shift-down | alt-F5 |
| `review.previousItem` (previous review item) | alt-shift-F5 | ctrl-alt-shift-up | alt-shift-F5 |
| `review.nextInCallOrder` (next review item in call order) | alt-F6 | alt-F6 | alt-F6 |
| `review.previousInCallOrder` (previous review item in call order) | alt-shift-F6 | alt-shift-F6 | alt-shift-F6 |
| `open.showBackground` (show the file opened in the background) | ctrl-alt-shift-O | ctrl-alt-shift-O | ctrl-alt-shift-O |
| `reference.follow` (go to the reference under the caret) | F12, alt-enter | cmd-B | F12, alt-enter |
| `reference.followElsewhere` (open the reference under the caret elsewhere) | alt-shift-enter | alt-shift-enter | alt-shift-enter |
| `definition.go` (go to the definition of the name at the caret) | F12 | cmd-B | F12 |
| `references.find` (find references) | shift-F12 | alt-F7 | shift-F12 |
| `implementations.find` (find implementations) | cmd-F12 | cmd-alt-B | cmd-alt-B |
| `agent.allow` (allow the agent's request once) | ctrl-alt-Y | ctrl-alt-Y | ctrl-alt-Y |
| `agent.deny` (deny the agent's request) | ctrl-alt-shift-N | ctrl-alt-shift-N | ctrl-alt-shift-N |
| `file.save` (save) | cmd-S | cmd-S | cmd-S |
| `tab.close` (close the tab) | cmd-W | cmd-W | cmd-W |
| `find.open` (find in the file) | cmd-F | cmd-F | cmd-F |
| `find.next` (next match) | cmd-G | cmd-G | cmd-G |
| `search.open` (search across files) | cmd-shift-F | cmd-shift-F | cmd-shift-F |
| `search.replace` (replace across files) | cmd-shift-H | cmd-shift-R | cmd-shift-H |
| `find.replace` (replace in the file) | cmd-alt-F | cmd-R | cmd-alt-F |
| `goto.line` (go to line) | ctrl-G | cmd-L | ctrl-G |
| `find.previous` (previous match) | cmd-shift-G, shift-F3 | cmd-shift-G | cmd-shift-G, shift-F3 |
| `quickopen.open` (open a file by name) | cmd-P | cmd-shift-O, cmd-E | cmd-P |
| `file.new` (new file at a path; written by its first save) | cmd-N | cmd-N | cmd-N |
| `outline.show` (go to symbol in file) | — | — | — |
| `symbol.file` (go to symbol in file) | cmd-shift-O | cmd-F12 | cmd-shift-O |
| `symbol.workspace` (go to symbol in workspace) | cmd-T | cmd-alt-O | cmd-T |
| `symbol.rename` (rename symbol) | F2 | shift-F6 | F2 |
| `keys.list` (list the keys) | cmd-shift-/ | cmd-alt-shift-/ | cmd-shift-/ |
| `excerpt.expandAbove` (show more lines above the excerpt) | ctrl-alt-up | ctrl-alt-up | ctrl-alt-up |
| `excerpt.expandBelow` (show more lines below the excerpt) | ctrl-alt-down | ctrl-alt-down | ctrl-alt-down |
| `excerpt.shrink` (show fewer lines around the excerpt) | cmd-alt-minus | ctrl-alt-shift-minus | cmd-alt-minus |
| `excerpt.zoom` (show the excerpt's whole file in place, or back) | cmd-alt-= | ctrl-alt-shift-= | cmd-alt-= |
| `mb.enterFile` (show the excerpt's file whole, in place) | cmd-alt-shift-enter | F4 | cmd-alt-shift-enter |
| `nav.back` (back to the place jumped from; mb.back, its old ID, still binds and runs it) | ctrl-minus | cmd-[, cmd-alt-left | ctrl-minus |
| `nav.forward` (forward again) | ctrl-shift-minus | cmd-], cmd-alt-right | ctrl-shift-minus |
| `tab.reopen` (the most recently closed file tab, at its caret) | cmd-shift-T | — | cmd-shift-T |
| `markdown.toggleRaw` (toggle Markdown raw source) | ctrl-alt-M | ctrl-alt-M | ctrl-alt-M |
| `file.nextChange` (the next changed place in the file) | alt-F3 | alt-F3 | alt-F3 |
| `file.prevChange` (the previous one) | alt-shift-F3 | alt-shift-F3 | alt-shift-F3 |
| `file.toggleRemoved` (show or hide the removed lines at the caret; palette, or the gutter triangle) | — | — | — |
| `view.toggleTabMarks` (draw every ordinary tab in every code view, or none; the default is Options.TabMarks) | — | — | — |

The IDs most hosts want have constants (`embed.CmdComment`, `CmdSend`, `CmdSave`, `CmdFind`,
`CmdQuickOpen`, ...); `Run` takes any ID above.
"cmd" is the platform's shortcut key: Cmd on macOS, Ctrl on Linux (where "ctrl" is the
logo key), as the view maps keys (`giosurface.HostMods`). Preset keys match exactly; the
standalone keys match as kgz always has (some modifiers aside: Cmd-Ctrl-K comments,
Cmd-Option-enter sends, Cmd-Shift-1/2/E act as Cmd-1/2/E).

- **Keymap.** `Options.Keymap{Preset, Bind}`: `Preset` is `PresetVSCode` (zero) or
  `PresetJetBrains`, for the commands and for the text's own keys (VS Code: reload from disk
  on cmd-alt-shift-R, overwrite in place on ctrl-alt-S; JetBrains: add the next occurrence on
  ctrl-G, reload on cmd-alt-Y; cmd-D, cmd-alt-up/down, cmd-[ / cmd-], cmd-backspace,
  cmd-delete, shift-enter, cmd-alt-R, cmd-up/down and cmd-shift-up/down do nothing; no preset
  binds cmd-K cmd-S; cmd-shift-S, Save As in both, does nothing, overwrite being on
  ctrl-alt-shift-S; shift-enter is the comment box's new line in both, never bindable). `Bind` maps a command ID to its keys, replacing the preset's (first one shown; an
  empty list unbinds, and the key then does nothing). Its IDs are the commands above and the
  text's own bindable ones: `select.addNextOccurrence`, `select.addCursorAbove`,
  `select.addCursorBelow`, `edit.indent`, `edit.toggleComment`, `delete.lineStartHard`,
  `delete.lineEnd`, `file.saveOverwrite`, `file.reload`, `file.overwriteInPlace`
  (`file.save` is the save command; the text's save follows it). A key you bind is taken
  from whatever command of the same kind the preset gave it to. `New` refuses an unknown
  command or key, a key in `Shortcuts`, one key on two commands, a key one kind holds for the
  other (a command onto the text's cmd-D, a text command onto a command's key), the text's
  other commands, and any of the text's essential keys: typing (a character, with Shift,
  Option or neither), enter, tab, backspace, delete, esc, the arrows, home/end and page keys,
  undo and redo, cut/copy/paste, select all. Commands run before the text, so such a binding
  would silently stop the edit; there is no override flag. Key names: modifiers `cmd`,
  `ctrl`, `alt`, `shift`; keys a character, `space`, `minus` (or `cmd--`), `enter`, `esc`,
  `tab`, `backspace`, `delete`, `left`/`right`/`up`/`down`, `home`, `end`, `pageup`,
  `pagedown`, `F2`..`F4`.
- **Reserved keys win.** A preset key that is in `Shortcuts` is dropped, never shadowing you;
  `Editor.Unbound()` lists the commands left with no key (they still `Run`). A `Shortcut` on
  one of the text's own keys (Cmd-Z, Cmd-C, Cmd-V, Cmd-X, Cmd-A, enter, a letter) is yours
  too, and that edit is gone while capture is off: `Editor.Lost()` lists them, as
  `"cmd-Z (edit.undo)"`, so you can see it (empty when you keep none).
- **Cmd-K sequences.** The text binds `cmd-K cmd-S` (save as is). If you do not keep Cmd-K
  (VS Code and JetBrains presets leave it free), Cmd-K in the editor starts that sequence
  and waits for the next key. If you keep it, a Cmd-K your `HostKey` lets by anyway starts
  nothing: the next key goes to the text as usual.
- **A comment being typed.** `Open`, `Reveal` and `Run` (of a command other than send, save,
  comment, allow or deny) keep it as a draft. The keys then edit no file until the person
  presses, so that the words meant for the comment never land in the code.
- **Live hints.** The key strip shows the keys live now, never a reserved one.
- **Capture.** `Editor.SetCapture(true)` gives this view every key: `Shortcuts` are not yours
  while it is on (`KeyPress.Capturing` tells your `HostKey`; `embed/fyne` leaves them to the
  editor; a menu's key equivalent that fires before the view still wins) and the standalone
  keymap is live (Cmd-K comments, Cmd-1/Cmd-2 switch panes). Off: your keymap again.
  `Capturing()` reads it; the strip shows the live keys and says capture is on. There is no
  UI of ours for it: it is your toggle (the mini harness has an "Editor keys" check).

## 8. What the host owns

- **Threading.** Every `Editor` method is safe from any goroutine and none blocks the UI
  thread; call `Show` off it. Never
  wait on `Done()` on the main thread: closing needs the main loop.
- **Overlays.** The native view lies above everything Fyne draws. `embed/fyne` hides the
  view while a modal dialog is up, or while a pop-up or menu (submenus included) overlaps
  it, and gives the keyboard back afterwards; nothing to do for `dialog.*`, `widget.PopUp`,
  `widget.PopUpMenu`. An overlay of another kind hides the view while it is up. Without the
  adapter: hide the view yourself while you show anything over it. Your own native windows
  (a separate `fyne.Window`) are fine.
- **Placement.** Do not put the pane in a scroll container if you can help it: a native view
  cannot be clipped, so it is cut (resized) to the visible part of every scroll above it.
  The adapter finds those scrolls through the standard containers and the exported fields
  of any widget (`Content`, `Objects`, ...); a widget that hides its children is treated as
  a whole: the scrolls above it count.
- **Unsaved edits.** `State.Dirty` is true while any open file is not clean; `Editor.Unsaved()`
  names them. The editor never saves on its own at close (R95): on the window's close call
  `RequestClose()` (its modal asks the person; `OnCloseOutcome` says how it ended), or
  `SaveAll`/`DiscardAll`, then `Close`. `Close` refuses while a file is not clean;
  `CloseDiscard()` (`pane.CloseDiscard()`) drops and closes: `Unsaved()` then names what was
  dropped. See section 6.
- **Opens, one outcome each, in the order called** (R96). A file not open yet is read
  through `Store` off the view's UI goroutine; the view keeps drawing and typing, and its
  strip says "opening PATH…" until the Open ends (however it ends). One read per path; every
  asked file becomes a tab in asked order; a file is shown when it lands unless something
  newer is already on screen; a late file never takes the screen or the keys from what the
  person is using. No Open waits for another; a hung or failed one holds none back. Every
  Open that returned nil ends with exactly one `EvOpened` or `EvOpenFailed` carrying its
  `Path` and `Lines`, or with the Editor's `Close`, which is the outcome of every Open still
  pending (no event after Close begins, R73). One the person cancelled (esc on its
  "opening…" note) is `EvOpenFailed` with `errors.Is(ev.Err, ui.ErrCancelled)` (`ui` is
  `github.com/somefunprojects/kaagaz/ui`); a failed read is `EvOpenFailed` with the read's
  error. An `EvOpened` with `ev.Background` set is open in a tab but not shown: something
  asked later was on screen when it landed, or the person typed, pasted or moved to another
  tab since it was called; the strip tells them how to show it (`open.showBackground`).
  If the file was already in front when a late Open landed, Background is false, the view was
  not moved to Lines, and the keyboard stays where it is; State().Selection holds the actual
  selection.
- **Paths.** `Open`, `Reveal` and `FileChanged` take a workspace-relative path or an
  absolute one under `Root` in any spelling: `Root` as you gave it, or through symlinks.
  Any file of the workspace opens, through your `Store` when you give one; a file that does
  not exist is `EvOpenFailed`, not a new file.
  `FileChanged` reaches every open file, not only the one shown.
- **Focus.** The pane is a Fyne focusable: Tab and `canvas.Focus(pane)` give the editor the
  keyboard, a click on a Fyne widget takes it back, ctrl-tab leaves the editor to Fyne's
  next focusable (ctrl-shift-tab: previous).
- **Lifetime.** `pane.Close()` when the pane goes away for good (check its error: with a file
  not clean it refuses and nothing closes; `RequestClose` first, section 6); removing it from the tree
  only hides it.
- **One Editor per `Book`.** Give each live Editor its own `Options.Book` (or none). `New`
  refuses a `Book` another live Editor of this process holds, with `ErrBookInUse`; `Close` or
  `Sleep` that Editor first. A `New` made while it is still closing returns at once and its
  files open at once; only its comments wait: drafts are kept in memory (one line says so,
  sending waits) and move into the `Book` once the other lets go, or stay in memory if it has
  not within 30 s. Why: an Editor's outbox sends the batches in its Book and follows them, and two
  over one Book send to the one session `host` and take over batches they cannot follow.
- **Theme.** The look is a `view.Theme`: named colour roles (Canvas, Panel, Floating,
  Hairline, Text, Tertiary, You, Added, Removed, NeedsYou, ...), faces and sizes (`Code`,
  `Interface`, and font files as bytes in `CodeFont`, `InterfaceFont`) and density; unset
  fields take note 14's defaults. Everything the editor paints reads it (R32). Give it as
  `Options.Look` or `Editor.SetLook(l)` (any goroutine, returns at once). The pairs below the
  contrast the editor needs are returned by `SetLook` and sent as `EvLook` in
  `Event.Contrast`: shown to you, never fixed for you; font files the view refuses are listed
  in `EvFonts` and drawn in the default face. With Fyne and `Options.Look` nil, the pane maps
  your theme (`fyneembed.ThemeFromFyne`: background, foreground, placeholder, primary,
  success, error, warning, input and menu backgrounds, separator, input border, selection,
  hover, text size, and the monospace font as the code face) and maps it again when the theme
  or the light/dark variant changes. Syntax, agent and line-number colours and the density
  keep the defaults.
- **Layout.** `Options.Layout` defaults to `LayoutFile`: the file alone, full width, the
  review over it on its key (`pane.review`), back with `pane.file` or esc, for a side column.
  `LayoutSplit` puts the file and the review side by side, for a pane that is the window's
  main area.
- **The view's window.** Never ask the editor's native view for its window from code in
  your binary (`[view window]`, `view.window`): Gio's driver shares the binary, so the
  answer is a stand-in, not an `NSWindow`. Use your own window (the one you passed to
  `Attach` / `fyneembed.New`), the event's window or the view's `superview.window`
  (backend/giosurface/README.md, "What a host must not do").

## 9. Not there yet

- **Unsaved edits are not kept across restarts:** `Close` and `Sleep` refuse while there are
  any; the person (`RequestClose`) or the host (`SaveAll`, `DiscardAll`, `CloseDiscard`) decides.
  Without a `StateDir`, review marks are kept in memory only and comments only
  with a Book of yours. The review's base is kept only if you keep it and give `Base`.
  Results tabs (searches, lookups) are not kept, nor where the review tab was in its strip.
- **Hiding is not sleeping.** `SetHidden(true)` (or hiding the pane) only hides the native view:
  the local store keeps polling open files, `Serve` keeps answering, gopls keeps running until
  its idle stop. Use `Sleep` to free a hidden editor: it also drops the editor's worktree from
  its gopls (which exits when it holds none).
- **gopls.** What exists: it starts on the first Go question in a worktree (cmd-click, `kgz
  refs`/`def`), never at `Open`, and only when you call `Serve`; editors of one process share one
  gopls per repository, each worktree a folder of it; a worktree idle for `LookupIdle` is dropped
  and gopls exits with its last one; a cap on gopls processes across all editors of the user
  (`LookupCap`), an optional memory limit (`LookupMemory`), a mode, `StopLookups` and a status
  per editor. The binary is `gopls` on `PATH`, else `$(go env GOPATH)/bin/gopls`; without one,
  Go lookups say "gopls off for this repo" and the index answers. What does not: an editor in
  another process on a repository whose gopls this one holds gets the index's definitions by name,
  with "lookup is served by the other window on this repo" (no forwarding, R49a); find references
  lists those definitions too, worded as definitions in every line and in its list's title
  ("definition of Helper: b.go:3 (refs need gopls)"); implementations and rename are refused,
  saying so; the next question after
  the holder exits starts gopls there; no hang detection
  (a gopls that stops answering keeps its questions waiting until their budget); a failed start
  is tried again only by a question 3 s later or more, with no growing backoff; the limits are
  per process, not per editor; two editors of one worktree feed one copy of each unsaved file to
  gopls (the last one sent wins); servers for other languages.
- **Lookups only with `Serve`**, and only after the first `Open`. Without it, cmd-click says
  "no lookup service here (not a git worktree)" even inside a git worktree.
- **A tab's close prompt has no keyboard discard** (R85b's listed gap). Closing the whole
  editor asks through `RequestClose`'s modal (section 6).
- **Opening the review at a place:** `Open` shows files only; `Run(embed.CmdReviewPane)` shows
  the review.
- **Platforms:** macOS, and Linux under X11 only (no native Wayland window); elsewhere a
  placeholder.

## Try it: the milestone

```
cd cmd/miniharness && go build -o /tmp/mh . && /tmp/mh -selftest
```

One window, a temporary git repository of its own. First the milestone: open a file (the API),
type an edit, cmd-S (checked on disk), select lines 2-3, cmd-alt-C, a comment, cmd-enter, and
the batch must reach the terminal's input (or the clipboard fallback) exactly once; the comment
button. Then the embedding checks: capture on and off, focus between the terminal and the
editor, ctrl-tab out, a host shortcut, a second view, the pane hidden, a dialog over the view,
teardown, the reserved keys. Keys and clicks are synthesized through the window. PASS/FAIL per
check, non-zero exit on a failure. With the screen locked the window cannot become key and the
keyboard-ownership checks fail. Linux: build with `-tags nowayland`.
