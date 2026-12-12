# embed/fyne: decisions

## The pane's background is the look's canvas (2026-11-27)

Promise (the front's smaller one, 2026-11-27): the Fyne rectangle under the view (what shows
where the view is not drawn: a resize strip, a hidden view, its edge) is the canvas of the last
look the host set, painted on Fyne's thread, from New and at every SetLook (the next turn of
Fyne's main loop). It was Fyne's input background, a band of another colour around the editor
(host retest, 2026-11-27). No rollback and nothing tied to the stopped view.

- The colour is `Editor.Look().Canvas` (`bgColor`, pane.go): the last look the editor took,
  resolved as the view resolves it. One source for both modes: a host's Look, and the look the
  pane makes from Fyne's theme (Fyne's Background, opaque, `ThemeFromFyne`).
- Painted in New once the editor exists (before the widget is returned, so its first frame), at
  every `EvLook` (the pane wraps `OnEvent`: the host's own still gets every event, after;
  `fyne.Do` to the main thread), in `themeChanged` right after it sets the look (same turn as
  Fyne's repaint of the theme), at `Refresh`, in `CreateRenderer` and every `Layout` (a SetLook
  before the pane is shown is in its first frame, not one EvLook later: review round 3,
  `zz_hyd3_lookbg_attach_test.go`), and once when the pane stops (a look taken just
  before Close or Sleep decided whose EvLook the closing dispatcher dropped). Nothing is written
  when the colour is unchanged.
- New's own `EvLook` is posted while `embed.New` runs: the pane ignores an EvLook until New has
  set `emb` (`lookReady`). Handling it earlier read `emb` racing New's write and painted Fyne's
  colour over the Look's (seen as a 1-in-10 flake in the first test).
- A Look with no canvas (0) gets the variant's default canvas (what the view paints). A
  translucent canvas is painted as given, as the view paints it (Check reports it); a fully
  transparent one shows what Fyne draws behind the pane.
- Not promised: the colour before the editor has a look. In New that is never seen (a look is
  always set: the host's or Fyne's); a pane with no editor (tests' fakes) shows the Fyne
  theme's Background.
- After Sleep or Close the editor takes no more looks. The background is the last look taken,
  also after a Refresh; the next pane on the same Options starts from Options.Look.
- R101 and threads: `Editor.Look` is an atomic load, no lock; the pane touches the rectangle
  only on Fyne's main thread. Fyne's test driver runs `fyne.Do` on the caller's goroutine, so
  under `-race` the tests report the EvLook repaint racing the test's reads (as the sync ticker
  already does there); not a race with the real driver.
- Tests: `lookbg_test.go` (New's first frame, read from a captured frame; SetLook with no
  Refresh, light and back; unset, transparent and translucent canvases; Fyne theme change; Sleep
  with SetLook racing it, SetLook after, the next pane); reviewer tests `zz_hyd_lookbg_pane_test.go`
  and `zz_hyd2_lookbg_pane_test.go`.
- Skipped by name (`zz_skips_test.go`), moot under the smaller promise:
  `TestZZHydLookbgRefreshAfterSleepWithRacingSetLook` (wants the colour kept once the pane
  stopped), `TestZZHyd2LookbgPaneSleepBeforeDropFreezesDroppedLook` and
  `TestZZHyd2LookbgPaneCloseWhileCreateLockedFreezesDroppedLook` (both want Look rolled back for
  a dropped job).

## Not adopted: kicking the pane's sync on attach (swap, 2026-11-28)

Brief (from study E, 2026-11-27): on a worktree swap
Brief (from a wide-branch study, 2026-11-27; its notes are not in this repository): on a worktree swap
the pane waited ~21 ms for the 50 ms sync tick before placing the new view; kick the sync at
once. Built (a 4 ms re-sync, at most 15, while the view was attached, the pane visible and not
yet found), measured on the macOS guest (§E's harness, way (a), 30 swaps a batch), and reverted:
it did not help by 5% (2026-11-28).

- Why it cannot help in this shape (resizetrace marks, W=5): the sync that Layout queues runs
  before Fyne's next draw, when the canvas does not yet know the new pane (Fyne learns an
  object's canvas in `EnsureMinSize`, in the draw), so it finds nothing. But that draw (Fyne's
  60 Hz event tick, ~12 ms after the job) lays the pane out again, and the sync that Layout
  queues then places the view. The kicked sync came 0.1 ms before it (setframe @17.6 ms,
  that sync @17.7 ms). So the wait is for Fyne's draw, not for our 50 ms tick; §E's "mostly
  waiting for the 50 ms sync tick" is wrong about the cause. At W=1, New holds the main thread
  ~15 ms, a draw falls inside it, and the first queued sync places the view (no kick at all).
- Numbers (presented, median ms, W=5; same guest, interleaved, 4 batches each after a warm-up;
  the guest's load rose mid-run, Mac load 15-16): before 61 / 95 / 226 / 79, after 74 / 79 /
  113 / 85. Job end to setframe median: before 16 / 23 / 33 / 23, after 13 / 22 / 26 / 21. An
  earlier pair (W=5): before 109, 80; after 81, 63. No change outside the noise.
- The empty pane: a capture of the empty pane between the switch and B's text in 30 of 30 swaps,
  before and after (§E's 8 of 30 counted frames, not captures). Cause, from the marks: Gio's
  first frame (~10 ms after the view is placed) is drawn before the tabs come back from
  StateDir (state shown ~30 ms after New), so it shows no file; the frame with B's text comes
  ~22 ms after the state is shown. Not the pane's to fix: the editor's first frame waits for
  nothing, and **Doubt** why the frame after the state change is ~22 ms late (a frame
  request missed until the next wake?). The swap's remaining cost is there and in the tabs'
  reopen, not in the pane's sync.

## Resize: the view is placed in the host's layout pass (2026-11-26)

Promise: during a drag the editor's edge stays with the host's edge; no strip of the pane's
background and no overlap of the neighbour for longer than one display frame.

- `paneRenderer.Layout` and `Pane.Move` (a move with no new size has no Layout) call
  `place`, which re-places an attached, shown view at once: frame and `SetFrame`, nothing
  else. Attaching, showing, hiding, covering, the X11 scale and focus stay with `sync`, which
  still runs after the pass (`queueSync`, one queued at a time however many layouts come)
  and corrects what an ancestor's later move changed (Fyne gives no call for it).
- Why: on macOS a window-edge drag runs inside AppKit's live-resize loop. Fyne repaints from
  GLFW's size callback there, but nothing queued with `fyne.Do` runs until the mouse is up,
  so the view stayed at its old size for the whole drag.
- `place` does not run inside `sync` or inside itself: a host callback, or the view, can
  lay the window out again; the queued sync places afterwards. Nor does any pane path that
  calls the view run inside `place`'s `SetFrame`: `sync` (Show, Hide, the deferred sync)
  queues itself, and `do` (the focus calls) runs its acts after (independent review,
  `zz_neon_resize_reentry_test.go`). `Close` still runs at once (it answers ErrUnsaved now);
  the editor orders its own view calls (one caller at a time, R101). It skips when the points per
  unit differ from the last sync's (Window.Resize sizes the canvas before the native window;
  a scale change is sync's), and when the pane is hidden, covered or empty.
- R101: no lock is held; `Editor.SetFrame` queues under its lock and calls the view after
  releasing it. R102: one look at the tree per call (as `sync` already does), no Gio frame
  forced. Forcing a frame in the pass (`displayIfNeeded`) was measured and rejected: the host's
  paint waited 8.6 ms per step and Gio's frame at the new size went missing.
- A split moves the pane then sizes it: two `SetFrame` per step, in one turn.

Measured in the macOS guest (testrig/resizelag, 60 Hz, scale 1; grabs of one window row from
the window server every 3 to 6 ms; frames = ms / 16.7):

| drag | before | with placement in the pass |
|---|---|---|
| window edge | 84 to 94% of grabs off; one run for the whole drag, 1.33 to 1.39 s (80 to 83 frames), strips up to 153 px | 0% off; view placed 0.1 ms after Layout; Gio frame at the new size 7 to 11 ms median (p95 0.7 to 1.6 frames) |
| splitter | 6 to 43% of grabs off; runs median 4 to 16 ms (0.24 to 0.93 frames), p95 0.4 to 2.0 frames; 4 to 8 px | 37 to 43% off; runs median 9 to 16 ms (0.5 to 0.95 frames), p95 1.8 to 2.6 frames |

Re-run on the built fix (results/fixA1): edge 0% off in 3 of 3 runs; view placed 0.0 ms after
Layout; but Gio's frame at the new size came 5 to 97 ms median, p95 81 to 109 ms (up to 6.5
frames) after it: the edge holds, the content inside can lag (not visible to the row grab).
Splitter 41% and 20% off, runs median 7.3 and 3.5 ms, max 24 and 27 ms (1.4 and 1.6 frames).
Where the content's ms go (results/fixA2, run-loop markers in the rig): place, then the host's
own paint and swap in the same AppKit turn (21 to 307 ms median in the loaded guest, its
software GL), then Gio's frame (2 to 6 ms), then the commit 2 to 5 ms later. Gio starts as soon
as the host's paint is done and its frame lands in the same commit as the new frame: the
content does not trail the geometry on screen. Not the live-resize loop, not Move's extra
SetFrame (both in the same instant). On a Mac with GPU GL the gap is the host's paint time.

### Accepted: the splitter's 0.5 to 1 frame

On a splitter drag the view is placed before the host paints and the edge is still off for
about half a frame to a frame per step. Fyne's GL frame and the view's Core Animation change
reach the window server separately; `[CATransaction flush]` after `setFrame` made it worse
(52 to 69% off). Accepted as the platform's compositing. Not covered: 120 Hz displays, mixed
scales, a real person's drag (the guest drags post events), content stretched inside the view
in that frame.

### Not adopted: drawing before the commit (from-host 26d, item 2)

`v.layer.contentsGravity = kCAGravityTopLeft` and `[v.layer displayIfNeeded]` after `setFrame`
in `dtvPlace` (results/draw1; the patch is `testrig/resizelag/draw_patch.py`, applied to the
guest's copy only). Splitter, two runs each: 41% and 12% of grabs off before, 35% and 15%
after (runs median 7.7/15.2 ms before, 5.8/3.0 ms after; max 18 ms both): within the runs'
spread. Gio's frame at the new size still came 10 to 14 ms after placement (`displayIfNeeded`
does not make Gio draw before the commit), and the host's paint waited 1.3 ms median (p95 1.9
to 4.7 ms) per step. TopLeft gravity also uncovers the pane's background at the growing edge
in that frame instead of stretching the old content. Edge drags 0% either way.
