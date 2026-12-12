# giosurface: decisions

## Moves out: the host hears the pointer while the editor has the keyboard (2026-11-27)

Promise. While an embedded view is the window's first responder, a mouse move over the host's
own widgets reaches the host's content view, so the host's wheel and hover go by where the
pointer is (a wheel over the host's list scrolls it); the editor's own pane still gets its
moves and wheel. No double move, no re-entry. How: `dtvGioViewMouseMoved` / `dtvPassMoveOut`
in view_darwin.m (host ask, notes/from-host-2026-11-26c.md). Who owns the point is AppKit's
own hit test in the view's window (`dtvPointOwner`, the one that routes the wheel, so edges
agree). The cursor over the host is not part of this promise (branch host-moves-out-2
carries it).

No check of other windows over the editor (ruling 2026-11-28). A check that dropped
moves and wheels where another window covered the point (6fedd4e6a, then wheel-cover-lag)
was removed: the window server's order lags AppKit's both ways, and the fixes for that kept
finding cases (independent cover reviews: a popup opened in the same turn, a window just
closed, a hidesOnDeactivate panel, transparent and borderless regions, and 50 windows costing
21-77 ms per move). Accepted: under a non-activating popup over the editor (one that does not
take the keyboard), the editor still sees the moves there and its hover may show beneath the
popup; the popup still gets its own clicks and wheel, which AppKit routes to the window under
the pointer. Retired: `TestZZHyd3WheelChildPopupOverEditor`.

## A wake gate: no Gio wakeup of ours runs after a view's DestroyEvent (2026-11-27)

Promise. Closing an editor (or its parent window) while any goroutine is waking its view
returns, and the host's main thread keeps running. No wakeup of ours runs against a view Gio
has destroyed, and no wake is lost while the view lives (a redraw asked before the close still
shows if the view lives).

Why. A Fyne host froze (main thread hung for good) when an editor's view was let go
of (a pane closed, an editor swapped, quit, the parent window closing) while a goroutine was
redrawing it (cursor blink, agent merge, gopls answer, load). Gio v0.10.3 on macOS:
`Window.Invalidate` from a goroutine queues a wakeup block on the main queue (`gio_runOnMain`,
`dispatch_async`); if the GioView is deallocated (Gio's `gio_onDestroy`: the DestroyEvent)
before that block runs, or an invalidate lands while Gio delivers the DestroyEvent, Gio queues a
`wakeupEvent` after it and `deliverEvent` waits on the main thread for a loop that has already
returned. Gio's display link checks the view (`w.runOnMain`); its wakeup does not (plain
`runOnMain`). Found by the host-moves-out builder (stuck event's itab is `app.wakeupEvent`).

How. `wakegate.go`: every Invalidate of ours goes through the view's gate (`surface.invalidate`:
the waker goroutine, the wakes of `SetScale` and `keyChanged`, `askTaken`, timed wakes).
State: the gate opens at view creation (`View.run`, registered in `wakeGates` by id), closes on
the main thread just before the GioView is let go of (`dtvLetGo` in view_darwin.m, from
`dtv_detach` and from `dtvTake`'s never-wanted view: `dtvGoQuiesce`), and the view's last
reference is dropped one main-queue turn later, behind every wakeup those calls queued (same
FIFO queue), so they run while the loop still reads. Timed wakes (`InvalidateAt`) use our timer
and the gate, never Gio's `op.InvalidateCmd{At}`: Gio's timer goroutine calls Invalidate outside
the gate, and on DestroyEvent Gio stops it only after a fire may already have queued a wakeup.
Nothing else starts Gio's timer (the router sets a wakeup time only from InvalidateCmd). Linux
(view_linux.go) is unchanged: no gate.

R101. The gate's lock is held only to count, never while the call runs; close waits only for
calls already in `Window.Invalidate`, which in v0.10.3 never waits for the main thread (invMu,
held by the main thread only inside nextEvent; a non-blocking select; a dispatch_async).
`TestWakeGateLockNotHeldInCall`, `TestWakeGateCloseNeedsNoMainThread`; Gio's half is pinned by
`TestWakeGateGioVersionPinned` (a Gio upgrade must re-read those three functions, then move it).
R100: no new goroutine; the timed wake's callback keeps `safego.Catch`. R102: no disk.

Tests. No display: `TestWakeGate*` (a model of Gio's loop that shows the hang without the gate;
open gate passes every wake; close twice and from 8 goroutines; a wake or timed wake after
close is a no-op), `TestQuiesceViewClosesItsGate`. Display (guest, `-tags
giosurface_display`): `TestViewEndsWhileWoken` (30 views ended by Close or the parent closing
while 4 goroutines wake them), `TestViewsEndAtOnceWhileWoken` (30 views in one window end at
once, closed twice each or by the window), `TestViewNeverShownEndsWhileWoken`,
`TestViewEndsWhileTimedWakes` (and a live view's timed frames keep coming). Host-shaped:
`cmd/miniharness` check `close woken` (selftest_closewoken.go: a Fyne pane closed, closed
twice, put to sleep, or its window closed while an agent's edits merge in, reveals scroll and
the cursor blinks; `MINIHARNESS_SELFTEST_ONLY=closewoken` runs it alone).
Counts, macOS guest, 2026-11-27 (runs are separate processes):

| test | without the gate (tests only) | with it |
| --- | --- | --- |
| TestViewEndsWhileWoken | 200 of 200 hang | 200 of 200 pass |
| TestViewsEndAtOnceWhileWoken | 10 of 10 hang | 10 of 10 pass |
| TestViewNeverShownEndsWhileWoken | 10 of 10 hang | 10 of 10 pass |
| TestViewEndsWhileTimedWakes | 10 of 10 pass (does not show the hang) | 10 of 10 pass |
| miniharness close woken, 8 rounds a run | 16 of 30 hang (4 rounds a run: 4 of 30) | 200 of 200 pass |

**Doubt / known open.** A view loop that ends by a panic leaves Gio's window alive with no
reader; the next event Gio delivers to it (the DestroyEvent at detach, or any input) hangs the
main thread the same way. Pre-existing, not promised here (R100 area). A cheap fix to try: on a
loop panic keep a goroutine reading `w.Event()` until the DestroyEvent.

## Snapshot draws a fresh frame; the client lock (2026-12-05)

Promise. `View.Snapshot` (embed's `WritePNG`) pictures the client's state now, never an older
paint, or says why not. A view in a host window off the screen draws no frames: AppKit displays
no window that is not on screen, so Gio's `displayLayer:` never runs (hidden-window rig,
`hidden_darwin_test.go`: 0 frames, queued work never ran); replaying the last paint would show
an older state.

When a snapshot frame is used (round 2, after review: a frame of Snapshot's own on a view on
screen ran the queued work and laid out ahead of the screen; the next real frame drains input
before it paints, so a press acted on a state nobody saw, against ui's "an action is aimed at
what the screen shows"; `snap_press_restated_test.go`). Snapshot asks `onScreen` at every try:
- Off screen for certain, without asking the platform: `SetHidden(true)`, no frame, an empty one.
- Else the platform (darwin `dtv_on_screen`, main thread: posted, or at once when the caller
  is on it): off if the view is not in its parent, the app is hidden, the window is not
  visible (ordered out), minimised, or its occlusion state is not visible (fully covered,
  another Space), or the view or an ancestor is hidden, or it has no area. A native that
  cannot tell (Linux, test fakes) counts as on screen.
- On screen: no frame of its own. It wakes the view and waits for a paint made after the
  ask, with no frame asked since (`asked`) and `settled` true, then rasterises that paint
  (`paintCall`, at `paintSize`) under the lock; else asks again. Bounded by ctx
  (`ErrSnapshotNoFrame` if no paint came at all, `ErrSnapshotUnsettled` if paints came but
  never settled) and Close. It asks `onScreen` again every 100 ms while it waits.
- On screen and called on the main thread: `ErrSnapshotMainThread` at once. The real frame
  needs that thread (AppKit displays on it; Gio's `Frame` waits on it), and a "last paint if
  nothing is due" rule gave old pictures (round-2 review: a host's wake reaches `asked` on a
  goroutine of its own, so right after `Run(back)` nothing looked due). embed's `WritePNG`
  refuses every UI thread before it gets here (`ErrUIThread`, as `Show`).
- The platform is asked at most every 100 ms (a trip to the main thread); the host's word
  (`SetHidden`, the frame) is read at every try. A real paint since the last own-frame try
  (`surface.painted` moved; own frames never move it) overrides a kept "off" answer: that
  try draws nothing, the next goes to the on-screen path, and the platform is asked afresh
  at its recheck (round-3 review, `zz_snap3_throttle_test.go`). A main thread that does not answer before
  ctx ends: `ErrSnapshotUnsettled` saying so (embed: `ErrNotSettled` with that text).
- A frame of Snapshot's own runs on its caller's goroutine; its Host says
  `OffscreenFrame()` (`port.OffscreenFramer`), so neither embed's client nor ui's workspace
  takes that goroutine for the view's UI goroutine: they mark it UI for that frame only (it
  would refuse the same worker's next `WritePNG` or `Show`, and ui's `Load`, `Comment` and
  `rel` would take it for the UI goroutine). Those two `uiG` fields are the only per-goroutine
  memory a frame leaves; diskguard's marks and the outbox's notifier id are scoped.
- Linux (untested): no native check, so the pane is on screen unless `SetHidden` or no frame;
  Snapshot waits for Gio's next frame there, a picture if one comes, else an error.
- Off screen: a frame of its own (`client.Frame`, the view's renderer and fonts), rasterised
  headless.
- Visibility changing mid-capture: on → off is seen within 100 ms and the capture draws its
  own frame; off → on is seen at the next ask (within 100 ms) or at the view's first real
  paint, whichever is first, and from then it waits for a real frame. Own frames tried in
  between, before the view drew anything on screen, still run: nothing new was shown yet. The gap left: a host that shows the pane just after an
  own frame ran (between `onScreen` and the frame, or before the window's first real frame
  after showing) may briefly show the layer it held from before it was hidden, and a press
  in that one frame meets the newer state. Nobody was looking at the hidden pane, so this is
  the old cached layer, not a state the person is aiming at; it is said, not closed.
- Both paths rasterise onto opaque white first (Gio's window clears to white;
  headless clears to transparent), so unpainted areas match the screen.
- Not done: one headless window per view (each Snapshot makes and frees its own, a few ms
  next to the rasterising); simple, but it keeps a GPU context alive for every view. Invariant: every call into the client holds
`surface.clientMu`: the loop takes it per event (`handleLocked`), Snapshot per try, and
nothing else calls the client. Snapshot's frame runs the work queued for the next frame;
host calls that need a frame's context (clipboard, paste, focus) wait in `owed` for the
next real frame; the next real frame always paints anew. A picture is taken only from a frame
after which the owner's `settled` holds and no wake or Invalidate came during it; otherwise
it tries again until ctx ends (`ErrSnapshotUnsettled`).

## A key-up on macOS: Gio's own, told once (2026-12-12, form 3)

Promise (port): on macOS every key whose press reached the client as a Stroke gets exactly one
KeyRelease when it is let go, modifiers held or not, in either release order; plain typing is as
before (no Stroke, no KeyRelease, nothing in drain). Two gaps closed. AppKit sends no key-up to a
view while Cmd is held: the key hook's local monitor (`keyhook_darwin.m`, installed for the
standalone window too, `hookKeys`) hands exactly that real key-up to the first responder's
`keyUp:` when it is a Gio view, after its ToHost and consumed decisions, and returns the event
untouched (no made event, no table of ours; Gio's `keysDown` drops a key it does not hold, so a
second delivery is nothing). And Gio's chord filters dropped a bare key-up (the modifier let go
first): on macOS drain gives one filter per shortcut key with any modifiers (`Optional: mods`)
in place of the three chord filters. That filter stands always, not only while a key is owed,
because Gio's router matches an event against the filters already given when the event is
queued (`io/input/router.go` processEvent; the filters are the previous frame's until drain asks
again), and a key-up is nearly always queued before the drain that tells its press (measured,
`wip/host/key-up-told-measure`). Drain then skips, before any bookkeeping, a shortcut key's press
carrying none of Cmd, Ctrl, Super (it types; also a plain repeat after Cmd went up) and a key-up
of a name not in `stroked`. Every Stroke is owed, with the keyboard or without: it stays in `stroked`
until its key-up or the next change of what the client was told about the keyboard, either
way; at that change (tellFocus) every name in `stroked` is let go (sorted) before the FocusEvent. A key-up's modifiers are real again, so `s.mods` takes them as on Linux.
Linux, Wayland and Windows keep the chord filters and today's path.
