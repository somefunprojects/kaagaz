# giosurface

The surface port on Gio's low layers. Two ways to put an editor on screen:

- `Main` / `Run`: a window of its own (what `cmd/kgz` uses).
- `NewView`: a native view inside a window the host owns: macOS (an NSView), and Linux on
  X11 (a child window; see "Linux (X11)" below).

Both drive the client with the same code (`surface.run` in `gio.go`).

## Embedding: `NewView`

```go
v := giosurface.NewView(client, giosurface.ViewOptions{
    Parent:     nsWindow,            // the host's NSWindow*, as a uintptr
    OnFocus:    func(has bool, cause giosurface.FocusCause) {}, // the editor gained or lost the keyboard, and why
    OnFocusOut: func(backward bool) {}, // ctrl-tab / ctrl-shift-tab in the view
    HostKey:    func(k giosurface.KeyPress) bool { return false }, // true: the host takes the key
    OnHostPress: func() {}, // the person pressed in the window outside the view (R46)
})
v.SetFrame(x, y, w, h) // points, origin top left of the window's content area
...
v.Close()
<-v.Done()             // not on the main thread
```

What the host has to know:

1. **Who owns the loop.** The host runs the application's main loop; never call
   `giosurface.Main` or Gio's `app.Main`. Gio makes its view on the main thread
   (`dispatch_async`) once `NSApplicationDidFinishLaunchingNotification` has been posted
   (GLFW, so Fyne, posts it). Call `NewView` when the parent window exists.
2. **Threading.** Every method of `View` may be called from any goroutine, the main
   thread included, and none waits. A call records what is wanted; it is applied on the
   main thread when the native view exists (at once, if the call is made on the main
   thread). Several views per window are fine; each has its own goroutine for the client.
3. **Callbacks run on the main thread.** `OnFocus` comes from the main loop, never from
   inside a call the host is making. `HostKey` and `OnFocusOut` are called while the key
   event is being delivered. None of them may wait for the view or for the client's
   goroutine: no `<-v.Done()` there. The client (`Event`, `Frame`) runs on the view's own
   goroutine while the main thread waits for it, so the client must not wait for the main
   thread either.
4. **Placing.** A view is hidden until its first `SetFrame`. It lies above everything the
   host draws in the window (a Fyne dialog or menu is drawn underneath): hide or shrink
   the view while the host shows an overlay. `SetHidden(true)` also gives the keyboard
   back, and so does a frame of no width or height. The frame is kept from the top left:
   when the window's content view changes size the view stays where `SetFrame` last put
   it, without a new call. A side longer than 16384 pixels (points times the window's
   scale; the largest texture a Mac GPU has) is cut to that, top left kept: the view is
   drawn that large until a smaller frame comes, instead of failing to draw.
5. **Keyboard.** The editor has the keyboard when its view is first responder of the key
   window (X11: the view's window has the X input focus); `OnFocus` and `Focused` say so.
   That is the platform's answer, read from AppKit (or the X server) on the main thread
   after every applied call (`Focus`, `Blur`, `SetHidden`, `Restore`, `Close`, a frame),
   every focus event the platform sends and every (de)activation of the window, never
   inferred from what was asked or from Gio. `OnFocus` reports a state: it is called only
   when that answer differs from the last one told, so never the same state twice, and
   each state told was the platform's as it was told; a change undone before the next
   read (`Blur` then `Focus` in one turn) is not reported. A click in the view takes it, a click on the
   host gives it back (if the host's content view accepts first responder). `Focus` and
   `Blur` do the same from code; `Blur` and ctrl-tab make the parent's content view first
   responder, and the host then moves its own focus. A view that cannot be seen never
   holds the keyboard: hidden, under a hidden view, of no size, or placed (or left by a
   shrinking window) wholly outside the content view, it gives the keyboard back.
   `Focus` on such a view is not lost: it waits, and is applied when the view can be seen
   (shown, given a frame with a size, moved inside, or the window grew back over it),
   unless `Blur`, `SetHidden(true)` or `Close` came first. So a host whose focus moves
   elsewhere while a `Focus` may be waiting calls `Blur`. A keyboard the view *had* and
   gave back because it went out of sight does not return by itself: call `Focus` again.
   The retry on the window growing is driven by the content view's size; a view that comes
   into sight another way (a hidden ancestor shown, a host view's bounds scrolled) gets
   the waiting focus at the host's next call on the view.
   **`OnFocus`'s cause** (R46) says why the keyboard moved, so that a host with its own
   focus model can tell the person's newest act without timing it: `FocusPress` (a press
   in the view), `FocusHost` (`Focus` applied while the window has the keyboard),
   `FocusKeyboard` (`Focus` asked while a key-down is being handled: Tab, a shortcut; macOS
   only, Linux reports `FocusHost`), `FocusReactivate` (the view, first responder, takes
   the keyboard back as its window becomes active: alt-tab, the window manager, a click
   on the host's own widgets; also a `Focus` asked while the window was inactive, and any
   gain the platform gave no other cause for), and `FocusLost` for every loss. The cause
   is noted by the platform before it moves the keyboard (macOS: a mouse-down monitor sees
   the press before AppKit makes the view first responder; `Focus` in a key window;
   Linux: each take of the X focus) and is consumed by the next read of the owner, told
   or not (a gain then carries it); a reactivation never replaces a press, host call or
   key noted before it, and the window resigning (macOS: resign key; Linux: the keyboard
   leaving the window), a press on the host side, `Blur` and hiding forget it. embed/fyne decides by it (`viewWins`, embed/fyne/focus.go).
   A `Focus` that moves nothing by itself is not `FocusHost`: macOS notes it only when
   the parent is the key window as AppKit has it and the view is not its first responder
   (so a host calling `Focus` from its own did-become-key observer gets `FocusReactivate`
   whichever observer runs first); Linux notes it only once the host connection has read
   the window's FocusIn (a `Focus` handled before the FocusIn of an activation that
   already happened is that activation's: `FocusReactivate`).
   **`OnHostPress`** is told of every mouse-button press the person makes in the parent
   outside the view (the host's own widgets, focused already or not; not the title bar,
   not the wheel), on the same queue as `OnFocus` and in the platform's order: a press
   that brings the window back is told before the `FocusReactivate` it causes. That is
   what lets a host tell "came back by clicking my widget" from "came back by alt-tab"
   without reading its toolkit's focus (a press on the widget that already has it moves
   nothing). macOS: the application's mouse-down monitor, before AppKit dispatches the
   event. X11: XInput 2.2 raw button presses selected on the root by the host connection
   (not exclusive; delivered through a window manager's grab), placed by where the
   pointer is when the press is read; without XInput 2.2 no press is told.
6. **`HostKey`** sees every key-down aimed at the view before the input method and the
   editor. Returning true hands the event to the parent's content view: as a key
   equivalent first (view hierarchy, then the main menu), then `keyDown:`; the key-up
   follows (for a Cmd chord one is made up, because AppKit sends none; the key-up of a
   Ctrl chord the host took as a key equivalent is dropped). It is not called
   while an input method composition is open. It must answer from state it can read at
   once. The hook is the process's single `keyhook` hook: nothing else may install one.
7. **Closing.** `Close` is asynchronous and idempotent: the view gives the keyboard back,
   leaves the window, Gio destroys it, the client's loop returns, `Done` closes; a view
   still waiting its turn to be created ends at once. If the parent window closes first
   the view closes with it (`Err` is `ErrParentClosed`). If Gio cannot render a frame
   (a lost GPU device) the view closes itself and `Err` is Gio's error; the host's window
   is not touched.
   `NewView` never fails by panicking: `Err` reports `ErrNoParent`, `ErrNoDisplay`
   (display asleep or locked: Gio would crash the process), `ErrGioInternals` (the
   stand-in window below could not be installed on this Gio), or `ErrUnsupported`.

## Linux (X11)

`view_linux.go`, `view_linux.c`. The same API; what differs for the host:

- **X11 only.** `Parent` is the host top-level's X11 window id (Fyne:
  `driver.X11WindowContext.WindowHandle`; GLFW: `glfwGetX11Window`). Gio must not make a
  Wayland window: build with `-tags nowayland` (else the view ends with `ErrNotX11`), and
  run the host on X11 too (Fyne: `FYNE_PLATFORM=x11`). On a Wayland session both then run
  on XWayland (note 11, "Linux embedding": fractional scales are blurry there, the input
  method is IBus only). Builds against libX11, libXi (XInput 2.2, for `OnHostPress`) and
  xkbcommon (Debian: `libx11-dev libxi-dev libxkbcommon-dev`; GLFW needs the first two).
- **Points are the parent's pixels.** `SetFrame` takes pixels from the parent window's
  top left. The editor's text is in dp at Gio's scale (`Xft.dpi`/96) unless the host gives
  its own with `SetScale` (Fyne's canvas scale: embed/fyne does).
- **Threads.** There is no main thread of the view's: native calls run on one goroutine of
  the package, in order; `OnFocus` and `OnHostPress` are called there. `HostKey` and `OnFocusOut` run on the
  view's own goroutine, which reads its X events. A toolkit with a main thread moves the
  work there (embed/fyne uses `fyne.Do`).
- **Keyboard.** The view has the keyboard when it has the X input focus. A click in it
  takes the focus (X never moves it on a click; the view asks). A click on the host does
  *not* give it back: the view never sees that click, so the host calls `Blur` when its
  own focus moves (embed/fyne does, on Fyne's `FocusLost`). While the view does not have
  the focus it stops listening for key events, so keys reach the host's window even with
  the pointer over the view (X sends a key to the window under the pointer when that
  window lies inside the focus window). `Focus` while the host's window is not active
  (another application has the keyboard) waits: the view takes the focus when the window
  manager gives the host's window the keyboard back, and so after alt-tab too (run under
  openbox and with a bare keyboard grab). One view per parent window is its first
  responder (the last one focused or clicked, until its `Blur`, hide or close); only it
  takes the keyboard back. Only the host ends it, by `Blur` (embed/fyne: Fyne's focus
  moved to a host widget, ctrl-tab), hide or close. Whoever else moves the focus to the
  host's window (a window manager's activation request, a click on the title or into the
  client, which openbox answers by focusing the client window, alt-tab back) gives it to
  the first responder again, as AppKit's key window does. Such a bounce never reaches the
  host or the editor: the owner is read after the view took the focus back, so no
  `OnFocus(false)`/`OnFocus(true)` pair (unless a read for another cause, a host call
  landing inside the bounce, sees the focus on the host's window), no Gio focus change (the
  view's focus events are held until it is known whether the view takes the keyboard
  back). A held focus loss is always decided, from the X focus as it is once Gio has read
  it: taken back if the host's window still has the keyboard, else given to Gio (so a
  loss while Gio is busy in a frame is not lost). A window manager that takes the focus
  back every time the view takes it (more than ten times in a second) wins: the view
  stops being first responder. The view's check that the host's window has the keyboard
  and its taking of the focus are one step for the server (a brief server grab), so a
  focus moved on to another window meanwhile is never taken from it (`Blur`'s return of
  the focus to the host's window likewise).
  Taking the keyboard makes GLFW see its window lose focus (the focus moved into a child
  window), so Fyne's `FocusLost` comes then too: embed/fyne tells the two apart.
- **HostKey** is decided on the raw X key event, before Gio and its input method (IBus)
  see it: `view_linux.c` defines `XFilterEvent`, which Gio calls on every event. A key
  taken is sent to the parent window (`XSendEvent`), its release too. `KeyPress.Code` is
  the macOS code of the key at the same position (`xkeys.go`), `Mods` the physical keys
  (Super is `Cmd`), so a host matches keys the same way on both platforms. `Composing`
  follows the editor's marked text (IBus).
- **No flash, never a top-level.** `view_linux.c` defines `XOpenDisplay`,
  `XCreateWindow`, `XMapWindow` and `XCloseDisplay` too. While a view is being created,
  the first top-level created on a display opened meanwhile on the view's own thread (its
  goroutine is locked to one; Gio makes its window inside the first `Window.Event` there)
  is Gio's: it is created inside the host's window instead, and its map (Gio maps it inside window creation,
  before it reports it) is skipped; the view maps it once placed. It is never a
  top-level, so no window manager sees it (sway's XWayland window manager would otherwise
  take the focus back from it every time). Windows of other connections, and displays
  opened on other threads, are left alone. No table has a fixed size: any number of views
  may be open. A view's entry is keyed by the view and its Gio display and goes at the
  view's one end, whatever ended it (`Close`, the parent's closing, Gio closing the window
  by itself or failing) or when Gio closes the display: X reuses window ids, and a later
  view with the same id never meets an earlier one's state.
  GLFW loads libX11 with `dlopen` and is not affected by any of these definitions. They
  are ELF interposition: they hold as long as Gio calls these functions (Gio v0.10.3,
  `app/os_x11.go`).
- **Close before the parent goes.** Close the views before the host destroys its window.
  If it does not, at any point (even while the view is being made), the view closes with
  `ErrParentClosed`. X errors on the host connection and on an embedded Gio window's
  display are never fatal (Gio installs no X error handler, and Xlib's default one exits
  the process). That holds per connection (each one's wire-to-error hooks), whatever
  happens to the process-wide handler: GLFW swaps it around some calls, a first view made
  inside such a bracket is safe.
- **Every end has a reason.** A view that ends without `Close` has a non-nil `Err`: the
  parent's closing, Gio's error (no GPU context can be made, or it is lost), or
  `ErrGioClosed` if Gio closed the window and said nothing. Gio v0.10.3 keeps that error
  in the `DestroyEvent` behind the invalid view event, and asking for that event makes it
  re-create the window; the loop reads it from Gio's state instead (`x11Ended`, which
  leans on `Window.driver` and `Window.coalesced.destroy`, `gio_internals.go`). Those
  fields are pinned by a test of the default suite on every platform
  (`gio_internals_test.go`); with a Gio whose fields differ, `NewView` ends at once with
  `ErrGioInternals`, and so does a loop that meets Gio's end. The standalone `Run` window
  on X11 ends the same way.
- **Not built on X11:** a per-monitor scale change (`SetScale` again is the host's job),
  drag and drop.

## How it works (macOS), and what it leans on

Gio can only make a view together with a window. `view_darwin.m` exchanges
`-[NSWindow makeKeyAndOrderFront:]`: when the window Gio just made for an embedded view is
about to show, its `GioView` is taken out and added to the parent's content view, and the
empty window is closed without ever reaching the screen. Only a window that is new, not
visible, has a `GioView` as content view and was asked for by `NewView` is touched; one Gio
window is created at a time (`windowGate`) so that "the next new Gio window" is unambiguous;
Gio windows that exist when a view starts waiting are marked and never taken: they are
marked first, on the main thread, and only then is the view expected (`dtv_expect`), so
none can be shown in between.

Gio's driver treats `[view window]` as a window of its own: it presses its close button
when a frame fails, and `Window.Option`, `Window.Perform` and Gio's window decorations set
title, size, style, level, fullscreen, zoom and miniaturization on it and drag it. For an
embedded view that would be the host's window. So `view_darwin.m` adds `-window` to
`GioView`: AppKit and every other framework get the real window; code of the application's
own binary (Gio's driver, Go and Objective-C) gets a stand-in, `DTVWindowFacade`, when the
view is an embedded one. The stand-in passes on what Gio has to read (scale, screen,
coordinates, miniaturized, key), always reports a plain titled style (so Gio never draws a
title bar of its own, whatever the host's style), turns `performClose:` into closing the
view, and ignores everything else. 
**What a host must not do.** The stand-in is chosen by where the caller's code lives, not
by who the caller is: *any* Objective-C or C linked into the application's binary (the
host's own helpers, a toolkit such as GLFW when statically linked, any cgo library) that
asks the editor's view for its window gets the stand-in, exactly as Gio does. Code in
system frameworks and in separately loaded dylibs gets the real window. So, from code in
the binary, never:

- send `-window` to the editor's view (`[view window]`, `view.window`,
  `[view performSelector:@selector(window)]`, `objc_msgSend`) and use the answer as an
  `NSWindow`: it is not one (`isKindOfClass:[NSWindow class]` is NO), it claims to respond
  to every `NSWindow` selector, and all but the few listed above do nothing and answer
  nil/NO/0 (`contentView`, `firstResponder`, `makeFirstResponder:`, `title`, ...);
- compare it with a window (`view.window == myWindow` is false), store it, or pass it to
  AppKit as a window (sheets, child windows, `convert...` on another view);
- write generic code that walks "the first responder" or "the view under the pointer" up
  to its window without knowing the view may be the editor's: take the window from the
  event (`event.window`), from `NSApp.keyWindow`, or from another view (the editor's
  `superview.window` is the real one), or use the window passed as `Parent`.

(Measured on the test rig: `[view valueForKey:@"window"]` and key paths answer with the
real window, because Foundation, not the binary, sends the message. Do not build on it.)

Why it cannot be narrower: Gio's driver is ordinary code of the same binary and reaches the
window only through this one message, from Go (cgo) and from Objective-C, in places a
later Gio may add to. Telling Gio's callers from the host's would mean listing Gio's
functions, and the one missed would act on the host's window (close it when a frame
fails). Handing the stand-in to the whole binary fails the other way: a host caller gets
an inert object, never Gio a real window. `TestZZReview2NativeHostCodeGetsStandIn` shows
this from the host's side: it holds the code to this limit (it passes while host code gets
the stand-in described here).

Gio internals this depends on (v0.10.3; pin Gio, and run the display self-test after any
update):

- the class name `GioView`, and that it implements `NSTextInputClient`;
- a new window gets exactly one `makeKeyAndOrderFront:`, after its view became content
  view and first responder;
- `GioView` `dealloc` is what destroys the Gio window, and Gio leaves one reference to its
  `NSWindow` for AppKit to drop at close;
- `becomeFirstResponder` / `resignFirstResponder` set `app.Config.Focused`;
- `GioView` implements `keyDown:` and `doCommandBySelector:`, and for a key-down with Cmd
  Gio makes the key press only from `doCommandBySelector:`, from characters it keeps
  (`cmdKeys`) until that call. AppKit's text input system answers a Cmd-Option chord
  (Cmd-Option-C) with nothing, so `cmdchord_darwin.m` wraps `keyDown:` and sends the
  `doCommandBySelector:@selector(noop:)` the text input system sends for a plain Cmd chord
  when it sent none (every `GioView`, embedded or not; never during a composition; one
  press, never two). Without it no cmd-alt key works (the comment key, cmd-alt-C);
  `TestCmdChordGetsOneCommand` (no display) and miniharness `M5` (display) show it;
- the same wrapper drops `insertText:` during a key-down with Control (AppKit types an
  unbound chord's U+000B, or "=" for ctrl-alt-=), only its Control characters while a
  composition is open:
  `TestCtrlChordTypesNothing` drives AppKit's real text input system, no display;
- the scale is read from the view's window at every draw;
- every `Window.Invalidate` wakes `Window.Event` (used to tell focus loss without a frame);
- Gio reaches its window only as `[view window]`, asked from code linked into the
  application's binary (`windowForView`, `getViewBackingScale` in `os_macos.go`;
  `displayLayer:`, `viewDidMoveToWindow`, `firstRectForCharacterRange:` in `os_macos.m`),
  and `GioView` has no `-window` of its own. That is what lets the stand-in catch every
  use, including ones this list does not know: `Configure` (`Window.Option`), `setTitle`,
  `Perform` (also called by Gio itself with `ActionClose` when a frame fails,
  `window.go` `processFrame`), `updateWindowMode` (style and zoom read at every draw:
  `Config.Mode`, `Config.Decorated`), `SetAnimating` (miniaturized), and
  `performWindowDragWithEvent:` for `system.ActionMove`. Gio's cursor changes are
  `NSCursor` calls, not the window's;
- Gio creates a window in a block put on the main queue (`runOnMain`) after
  `Window.Option`/`Event` is first called, so a block queued before that runs first;
- a render error ends in `performClose:` on the view's window, and Gio then reports the
  error in `DestroyEvent` when the view is deallocated;
- with a button down, losing focus makes Gio queue `pointer.Cancel` and drop the release.

Not handled: Gio's display link stays on the display it started on (frame pacing only)
when the host window moves to another display; Gio's own window delegate does that for a
standalone window. A host that replaces its window's content view leaves the editor's
view behind in the old one.

## Clean exits of `Main` (`quit.go`, `quit_darwin.*`), 2026-11-20

Added by stream A's save fix 6 (view/DECISIONS.md 33); nothing here touches Gio's code or
the embedded view. `Options.OnClose` used to run only when the window closed. On macOS
cmd-Q, the Dock's Quit and a logout are `-[NSApplication terminate:]`, which exits from
inside AppKit without a DestroyEvent, so the client's close path never ran. Now
OnClose runs exactly once on whichever comes first: the window closing (as before, on the
window's goroutine); `NSApplicationWillTerminateNotification` (observed in
`quit_darwin.m`; OnClose runs while the main thread waits, after the event in hand and
with no further event handled, with no limit on the save, and the process then exits from
the observer); or `Quit()`, which a client calls on SIGTERM and which on macOS ends as a
termination does, from the main run loop, and elsewhere asks the window to close. `surface.loop` handles each event of `Main`'s window under one mutex for that; an
embedded view takes none (its host closes it).

The quit hang, 2026-11-22. Between that notification and `exit`, `terminate:` closes
every window (`_deallocHardCore:` -> `_closeForTermination`). A key window then loses
focus, Gio delivers it synchronously (`gio_onFocus` -> `deliverEvent`), and the window's
goroutine waited for the mutex the termination never gives back: both threads stuck, the
window still on screen, OnClose already done. Two changes, either of which breaks it:

- the observer exits the process itself when OnClose has returned (status 0), so what
  AppKit does after the notification does not run: its window teardown, observers
  registered after ours, its preferences sync (none of which dt uses; the close button's
  exit skips the same);
- `handle` only tries the mutex. An event that meets a quit is dropped, never waited on,
  so a termination that for any reason has not ended the process leaves no locked window.

A window that is not key when the application terminates gets no focus loss: that is why
a quit of a background dt did not hang.

Tests: `quit_test.go`, `quit_darwin_test.go`, `quit_hang_test.go`,
`quit_hang_darwin_test.go` (the notification is posted by hand; no window). A window's
own teardown is not in them: real clicks and keys need the macOS guest (`scripts/macvm`).

A `Main` that returned an error owns no window: it clears `mainCloser`, so the observer
and `Quit` leave its caller alone.

In the macOS 26.6.2 guest, with real clicks and keys (94c8628, then 1a9e994): cmd-Q and
the Dock's quit event on a key window hung, then exit 0; the red button, SIGTERM and a quit
while inactive exit 0 on both; cmd-W has no binding and does nothing on both.

**Doubt**, left open by the quit fix:
- what sent the termination on 2026-11-22 is unknown. The red button alone never hung in
  the guest; a cmd-Q that landed on the window as its sibling closed gives the same dump.
- a scripted `performClick:` on the close button (not a real click) left the process
  alive with no window and OnClose not run, before and after the fix; cause not found. A
  SIGTERM or a quit event then ended it on 94c8628 (not run on the fix). The accessibility
  press exited on 94c8628 (5 of 5 alone); on the fix only 3 plain presses ran before the probe was stopped.
- not exercised: macOS 27 with a real window, a real logout, the Dock's menu itself, a
  save that is slow in the file system (the guest's slow close was a sleep before it), and
  the embedded-view display suites on this fix.

A save asked for before the quit, 2026-11-22 (R73.1). A cmd-S can be in three places when
the quit comes, and each is emptied before OnClose, which waits for saves without a limit:

- in Gio's router, waiting for a frame: `takeInput` drains it to the client as that frame
  would have. Only a caller that has the window to itself does: the window's goroutine
  after its loop (the red button), or a termination holding eventMu while main waits;
- in AppKit's queue behind a slow frame: cmd-Q and a click come behind it by themselves.
  The quit Apple event (a run loop block, `_handleAEQuit`) and Quit (a dispatch block) do
  not, so `dtq_take_queued` sends what was queued before them first. It polls for 50 ms:
  a poll with a date in the past misses events posted moments before. Quit no longer uses
  Window.Perform on macOS, which closed the window inside the frame in hand;
- in `view.Document`, started or asked behind another save: WaitSave has it
  (`Document.end` starts the second with no idle moment between).

A save that failed is said on stderr in the line a failed close writes ("closing: ...").
Saying never stops the close path (rev-save 0ce3878, rev-core dc1341b). From Main's first
frame, and in dt from `quitOnSignal`, `display.Logf` gives a line 100 ms and drops what
follows a stuck one, so neither the close path nor what it waits for (the event in hand,
background work) waits on stderr or the logger's lock. SIGPIPE is caught, not ignored, so
that what dt starts keeps its own. An embedded host logs as ever. What the last take missed
is said after OnClose.

Once the close has begun (R73.2) one flag, `closer.begun`, ends the event path of Main's
window: `handle`, and `drain` for the rest of a frame in hand. It goes up after the input
from before the quit is in and before OnClose.

The quit's moment (R73, promise 4). For Quit it is when Quit was called: `dtq_quit` records
it on the caller's thread, and a local event monitor (installed by Main's `dtq_observe`)
drops keys, presses, drags and scrolls stamped after it, which the run loop would serve
ahead of Quit's block. For cmd-Q it is the key itself, whatever is asked later. For a click on
the close button it is the click: what is queued behind it has no window to go to.
`quit_moment_darwin_test.go` runs the real file (no window) on events from each side of it.

The menu's Quit by mouse: the moment is the event the menu ended on, which has no window
(core-fix, real clicks in the macOS 26.6.2 guest). Press-drag-release: the release; nothing
from after delivered, 3 of 3. Click, click: the press on the item; delivered 3 of 3 before
that press was known, fixed on the recorded event in the probe and not re-run in the guest.
The same run kept cmd-S in a slow frame, then cmd-Q, Dock, close button, SIGTERM: 12 of 12,
and a click before it, then the Dock: 2 of 2.

**NOT DONE**, promise 4, where the moment cannot be known without much more machinery:
- the menu's Quit chosen by keys: when the action is sent the current event is a later one
  (a flags change in our window), so what was typed after Return is delivered (guest, 2 of
  2). Its time would take an observer of the menu's tracking and state of its own;
- the quit Apple event (the Dock, a logout): it carries no time that reaches us and is read
  on the main thread, so with that thread busy the moment is when it got to the event, and
  keys typed between the quit and then are delivered;
- Quit on X11 and Wayland: the close is a message queued behind what is queued by the time
  the event loop gets to send it, and those events are stamped by another clock.

**Doubt**, left open by R73:
- `TestZZRevQuitNoEventOnceTheClosePathHasBegun/quit` cannot pass: it fails if OnClose
  starts before the handler in hand has returned, and that handler returns only when
  OnClose releases it (a Quit that waits for it never ends). Its other assertion, and all
  of `/terminate`, pass. The stuck handler is let run beside OnClose, as at a termination;
- an event in hand for over terminateWait at a termination, or over quitWait+terminateWait
  at a Quit, or a main thread that does not answer Quit: the close path runs without the
  waiting input and says so on stderr, which an app started from the Dock shows nobody;
- a paste does not finish in the last take, nor before a cmd-S in the frame that took
  both (the second is older): cmd-V, cmd-S, quit saves without the pasted text, and cmd-X,
  cmd-V, cmd-S, quit leaves moved text on the clipboard only
  (`TestZZRevSaveAPasteBeforeTheSaveIsInWhatIsSaved`, skipped: R73 accepts it, notes/RISK.md);
- a copy or cut in the last take goes to the pasteboard itself (macOS; `copyOut`), before
  the save after it. Where it cannot (elsewhere, or a refusal) the take stops and says so.
  Left: a save already queued behind one in flight writes "the text of that moment", so
  there it can still write the text as cut;
- the take from AppKit's queue was run only on events a process with no window posted to
  itself. Not run on this change: real keys, a real quit Apple event, a window, X11.

## Font fallback (`fallback.go`, `render.go`), 2026-11-20

A rune the Go fonts lack is drawn from the file `pickFile` chooses: a rune that is emoji
by default (Emoji_Presentation=Yes, `emojiDefault`) from the emoji file, any other from
the first *text* file that has it, the emoji file only when no text file does. Files are
still loaded lazily. Two things make Gio follow that choice, in the window and the
embedded view alike (one `renderer`):

- `params` names a family list that always starts with the same primary chain, the
  run's family then the Go fonts (`chain`, cached per family), and only appends
  (`fallbackTail`) the families of the files that part's runes are drawn from, text
  before emoji. The Go face follows the family's class (`monospaced`, once per family):
  "Go Mono" after a monospaced family, "Go" after a proportional one. Installed families
  are measured ("i" against "m"); one that is not installed is judged by its name
  (`monoName`: the whole word mono, code or monospace, or a name that is or starts with a curated monospaced family such as Iosevka, Hack, Terminus, Input, Courier, Consolas, Menlo, Fira Code, Source Code Pro, unless a word like Sans or Serif follows; substrings do not count, so Encode Sans and Monotype Corsiva get Go; an uninstalled code font outside the list gets Go, a guess that cannot be exact). So a
  rune's face never depends on the rest of the line: in a Menlo line a rune Menlo lacks
  and Go Mono has (ℓ ⁄ Ǻ) is Go Mono's on every line and takes a cell (0.600 vs 0.602 em),
  and a configured code font that is not installed and is recognised as monospaced is Go Mono everywhere, still a grid,
  not a system face Gio substitutes on lines that name nothing more. Go Mono has every
  rune Go has (`TestGoMonoCoversWhatGoCovers`), so `fallbackFor`'s "the Go fonts have
  it" holds for either chain. A
  part the Go fonts cover names the chain alone, a constant list, so ASCII lines cost the
  same with fallbacks loaded (a family list Gio has not seen makes go-text rebuild its
  candidates); the text parts of one run share one list. Metrics and the space advance
  use the chain too. Before, Gio picked among the collection by its
  own order, emoji file first, so U+25B6 ▶ (text by default) drew as the grey "play
  button" emoji: an empty-looking box on README.md line 12. ▼ is in the Go fonts.
- Our faces carry the family `kaagaz fallback: <family>` (`fbFamily`). Gio's system
  index has most of these files too and an exact family query matches the system entry
  first, so naming the plain family made Gio parse the whole file again itself (it did
  so already for emoji parts named "Apple Color Emoji").
- Whether a grapheme cluster is emoji is decided in one place, `emojiPresentation`
  (UTS #51): U+FE0E after the first rune is text; U+FE0F right after an Emoji character
  (`emojiChar`, ED-9a) is emoji, after any other ("x" U+FE0F) it is ignored; U+20E3 on
  a keycap base (0-9 # *) is emoji; so is an
  emoji-by-default first rune (flags, tag sequences), and a pictographic first rune with a
  skin-tone modifier (☝🏽) or joined by U+200D to another pictograph (❤‍🔥, ⛹‍♂). Such a
  cluster is an emoji part, shaped with our emoji family first and the files for any rune
  the emoji face lacks after it (a combining mark from STIX, not a system file Gio parses
  itself), and it makes the emoji file load.

Runes drawn from fallback *files* (CJK, Arabic, symbols, emoji) keep their own advance;
they are not stretched or padded to the cell or two cells. The caret and hit-testing use
the cluster extents `shapeRun` takes from the glyphs actually drawn, so they always agree
with what is on screen; the cost is that columns after such a rune in a monospaced line
are off the grid by the difference. Snapping would need East Asian Width per rune plus a
centring offset per glyph, would misplace proportional scripts (Arabic joins) and emoji
sequences, and would still not match what other tools that read the file show; a space's
advance is the one exception (always the family's own, `spaceAdvance`).

### Host faces (`hostfont.go`), 2026-11-21

Faces come from the host like colours (R47(4)): `renderer.LoadFont` (`port.FontLoader`) takes
the bytes of a TrueType/OpenType file under a family the host names (`view.Theme.CodeFont`,
`InterfaceFont`; embed/fyne passes Fyne's monospace font). What it changes in the rules above:

- The collection is the Go fonts, then the host faces (family `kaagaz host: <family>`,
  `hostFamily`, for the reason `fbFamily` exists; the name is escaped so Gio's folding of
  family names, lower case without spaces, keeps "Case" and "case" two families, as they
  are to `LoadFont`), then the fallback files. `params` maps a
  FontSpec naming a host family to that name inside the same primary chain (`chain`: the
  host face, then Go Mono after a monospaced face or Go after a proportional one, measured
  as for an installed family), with system fonts or without. Nothing else moves: a rune
  the host face lacks goes to Go Mono/Go, then to `pickFile`'s file, which stays lazy, so a
  host face loads no fallback file (`TestHostFaceFixedCost`, `TestFaceAtWithHostFace`).
- Bytes it cannot use are an error with the reason (empty, over 32 MB, not a font, no usable
  face, a character map with none of the common scripts; a parser panic is recovered), never a
  crash; the family then has no host face (one before is dropped). `CheckFont` gives the same
  answer without loading. `TestLoadFontRefusesBadBytes`.
- `FaceAt` (`port.FaceReporter`) names the face that drew a cluster: it reads the face index
  Gio packs into the top 16 bits of a glyph id (Gio v0.10.3; `TestFaceAtPinsGioGlyphID` fails
  if that moves); our faces are indexed in collection order, a face Gio found itself is
  `FaceSystem`. Note what it shows: a space after CJK is drawn by the CJK face (Gio gives a
  space the face before it; `spaceAdvance` keeps its width).
- A new file under a family rebuilds the shaper and clears the chain, metric and space caches
  (`fontsChanged`); lines shaped before keep their shaper, as with fallback files.

Gio's own system scan stays the last resort for a rune no fallback file has (e.g. U+0351).
Tests: `fallback_class_test.go`, `zz_a43review_fallback_test.go` (no display; per glyph: no .notdef, text symbols are
outlines, emoji are bitmaps, from our collection).

## Tests

- `view_test.go`: the state machine without a display (wanted against applied frame,
  hidden, focus; close ordering; callbacks; the focus rule).
- `view_display_test.go`, `zz_review5_display_test.go` and `zz_review6_display_test.go`
  (build tag `giosurface_display`): a bare AppKit window, real views, synthesized events.
  Needs an unlocked display; opens one window for a few seconds.

      go test -tags giosurface_display -run 'TestViewDisplay|TestZZReviewDisplay|TestZZReview2Display' -v ./backend/giosurface

- `zz_review6_native_test.go` (same tag): the native half alone, with a `GioView` that
  has no Gio behind it in windows that are never shown. Runs with the screen locked.

      go test -tags giosurface_display -run TestZZReview2Native -v ./backend/giosurface

Known failing, as of this writing:

- `TestZZReview2NativeOldGioWindowShownBeforeItIsMarked`: what it checks holds (the old
  window is not taken), and then its own clean-up crashes the test binary, so run it
  last or alone. `zz2_window_close` takes over the one reference to the window and then
  closes it; the old "Gio" window is `releasedWhenClosed` (as Gio's are), so `close`
  drops that reference and the hand-over drops it again. The clean-up branch only runs
  when the window was not taken, which it never was before the fix.

Settled by the macOS guest (mactriage, 2026-11-21; `scripts/check full` runs both suites
there):

- `TestZZReview2NativeHostCodeGetsStandIn` now holds the code to the documented limit
  (host code gets the stand-in) instead of failing by design.
- "no leaks" and `TestZZReview2DisplayParentFreedWithoutClose`: when the app is active,
  AppKit keeps a window that was shown and then closed or dropped among `NSApp.windows`
  (retain count 4 in the guest, 10 s and more), a plain AppKit window with no view of ours
  included; the window left on the unlocked Mac was most likely this. Both tests now show
  a control window the same way and fail only if a window of ours is held beyond the
  control's retain count, or (where AppKit frees the control) is not freed. TextInputUI's
  `TUINSWindow`, made when a text input client becomes active, is the system's and not
  counted.
- "backing change redraws" counts Gio's frames (`gioFrames`): with the scale unchanged the
  frame replays the last paint (R47.7), so the client's frame count does not move.
- "window resigns and becomes key" makes another window key for real: the view reads the
  key window from AppKit (`dtv_owns`), so the notification alone changes nothing.

Needs a person at the keyboard (the self-test synthesizes events and calls the input
method's entry points directly): a real input method (Japanese, Pinyin) with its candidate
window; key repeat; the press-and-hold accent popup and dead keys; the text cursor when
the pointer is over a view, with and without the keyboard, and whether the host's own
cursor handling fights it; drag-select past the view's edge; trackpad momentum; moving the
window to a second display with another scale.

## The quit's copy is byte for byte (fix-bom, 2026-11-22)

`dtq_copy` decodes behind a guard character: AppKit's and CoreFoundation's UTF-8 decoders
drop a leading U+FEFF as a byte order mark. Text that is not valid UTF-8 is refused, never
changed (`quit_copy_darwin_test.go`, on a stand-in pasteboard).

**Doubt**: the read side drops it. The stored bytes are exact (checked on an
`NSPasteboardItem` written to no pasteboard), and `-stringForType:` on them returns the
text without a leading U+FEFF, so a paste by Gio or another app that reads so loses it.

## Asked before the close begins (`Options.MayClose`, R85, be-close, 2026-11-23)

The person's close is asked of the client before anything of the close path runs, so a
refusal leaves the closer un-run (R73.2 untouched) and the second gesture can go through.

- The window's close button: Gio's `*app.ClosingEvent` (every platform delivers one, and
  waits for it to be handled), in `surface.handle` under `eventMu`; refused, `Abort` keeps the
  window, and a frame is asked for. Gio hands the close over ahead of the frame that would
  deliver the keys in its router, so the ask first takes them (`askTaken`: `takeInput`, as the
  quit): text typed just before the click is asked about (fix round: the guest's trace showed
  the close, then the frame with the text, then OnClose throwing it away), and cmd-S with the
  click is a save under way.
- The redraw after an ask is asked from a goroutine: on macOS `Window.Invalidate` on the main
  thread runs Gio's `FlushEvents` inline, into a window goroutine waiting for `eventMu` (every
  refused cmd-Q froze, guest S2/S4).
- No key-repeat detection (R85a/b, front): the client answers every close with a prompt that
  only gestures typing nothing answer (its save key, esc, a click: ui closing.go), so a
  repeated or held close only keeps the prompt. Key-ups are told for the keys taken as strokes
  (port.KeyRelease, for the enter that closed a box); X11 without detectable auto-repeat sends
  a held key as release+press pairs, so a release immediately followed by that key's press in
  the drain is no key-up (Linux only).
- The quit's ask first sends AppKit's own queue (`dtq_send_queued`, main thread, before
  `eventMu`): events from before the quit go to Gio (keys typed during a slow frame, re-review
  R8), later ones are posted back in order. Then the shared `askTaken`: Gio's router
  (`takeInput`), the ask, a frame, and when refused `ActionRaise` (unminimised, unhidden,
  brought forward: re-review R3/R4). The button's ask is `askTaken` on the window's goroutine;
  `Quit` (a signal) is never asked.
- Not asked: a quit Apple event that carries a reason (`kAEQuitReason`: a logout, restart,
  shutdown), and `Quit` (SIGTERM, SIGINT, SIGHUP: `dtq_quit` goes to the termination directly).
  Both end as before R85: OnClose runs (asked saves finish, drafts kept) and unsaved edits are
  not kept.
- An event in hand over `terminateWait` when the quit is asked: the quit is cancelled
  (`NSTerminateCancel`), never unasked with unsaved text; the window asks the client once that
  event ends (`askLater`): refused, the prompt shows; allowed (`lateQuit`), the close runs
  there and the window is closed, which exits.
- One quit moment (fix round 3, re-review M6): `applicationShouldTerminate:` holds it
  (`dtq_hold_quit_moment`) before the ask's take moves `NSApp.currentEvent` off the cmd-Q; the
  ask's take and the close path's (`dtq_take_queued`) both read `dtq_quit_moment`, so what was
  queued behind the quit is never handled, asked or not.
- **Doubt:** a paste queued with the cmd-Q of a refused quit is dropped (the take outside a
  frame has no clipboard read), as at any quit since R73.
- Ran in the macOS guest (a one-off rig, S0..S12, fix round; removed 2026-12-04 with the retired guest command, in git history): red
  button, cmd-Q, held cmd-Q and cmd-W, typing then the button at once, SIGTERM, and -bare.
  Not run: a logout's Apple event (it would log the guest out). The Cocoa-free parts are
  `quit_r85_test.go` and `zz_revclose_test.go`.
