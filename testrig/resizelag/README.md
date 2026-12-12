# Resize lag: measurement rig (2026-11-26)

Question: notes/from-host-2026-11-26b.md, "Resizing lags". Decision and numbers:
embed/fyne/DECISIONS.md, "Resize". Run by hand (or in check full), never in fast: it opens a
window and drives the pointer.

- `internal/resizetrace`: with `KGZ_TRACE_RESIZE=<file>`, timestamps for pane Layout, the
  deferred `fyne.Do(sync)`, `SetFrame` in/out, the native `setFrame`, Gio frame begin/end
  (hooks in `embed/fyne/pane.go`, `backend/giosurface/{view_darwin.go,gio.go}`).
- `results/run{5,7,8}`: before the fix, and the experiments that chose it (`A/` = placement in
  Layout, `A+flush`, `A+draw`; the switches were removed with the fix).
- `host/`: a Fyne window, HSplit of a red raster (marks the host's paint) and the pane. Theme:
  canvas blue, pane background green, divider grey. A thread grabs one pixel row of the window
  from the window server (`CGWindowListCreateImage`) every 3 to 6 ms while a drag runs and
  classifies it: `overlapL` (view covers the divider), `stripL`/`stripR` (green shows).
- `run.sh SPEC...` (in the guest: `scripts/macvm run testrig/resizelag/run.sh ...`), SPEC is
  `MODE[:FLAGS]`; `analyze.py` reads its output. `results/`: summaries and raw output.

## On the owner's Mac (about 10 s per mode; it moves the pointer, hands off the mouse)

    testrig/resizelag/run.sh edge split:-nsevent,-rightfirst > /tmp/rl.txt
    python3 testrig/resizelag/analyze.py /tmp/rl.txt

The terminal needs Screen Recording and Accessibility. Read, per mode: `DRAG ... (N%) show the
editor's edge off the host's`, the `grabs:` run lines (ms and frames), and `layout->view placed`
/ `layout->Gio frame at new size`. `INFO ... fps=` gives the display rate (frames assume 60).

Guest caveats: Fyne's GL is Apple's software renderer there (the GLFW shim), and window-server
mouse-downs did not reach the app on the splitter, hence `-nsevent` (same GLFW to Fyne path).
