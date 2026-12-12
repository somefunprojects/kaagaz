package fyneembed

import "fyne.io/fyne/v2"

// rect is a rectangle: Fyne units on the canvas, or points in the window's
// content view (top-left origin in both).
type rect struct{ X, Y, W, H float32 }

func rectOf(pos fyne.Position, size fyne.Size) rect {
	return rect{pos.X, pos.Y, size.Width, size.Height}
}

func (r rect) empty() bool { return r.W <= 0 || r.H <= 0 }

func (r rect) intersect(o rect) rect {
	x0, y0 := max(r.X, o.X), max(r.Y, o.Y)
	x1, y1 := min(r.X+r.W, o.X+o.W), min(r.Y+r.H, o.Y+o.H)
	if x1 <= x0 || y1 <= y0 {
		return rect{}
	}
	return rect{x0, y0, x1 - x0, y1 - y0}
}

func (r rect) overlaps(o rect) bool { return !r.intersect(o).empty() }

func (r rect) scale(k float32) rect { return rect{r.X * k, r.Y * k, r.W * k, r.H * k} }

// near reports whether r and o differ by less than tol in every field.
func (r rect) near(o rect, tol float32) bool {
	d := func(a, b float32) bool { return a-b < tol && b-a < tol }
	return d(r.X, o.X) && d(r.Y, o.Y) && d(r.W, o.W) && d(r.H, o.H)
}

// cover is something Fyne draws above the pane's area, which a native view
// would hide: an overlay (dialog, pop-up, menu).
type cover struct {
	r []rect // where it draws, canvas units
	// modal: it blocks the whole window (a dialog): the view must not take
	// input either, so it goes whatever the overlay's size.
	modal bool
}

// layout is what the pane knows of where it is, read from Fyne on the
// main thread.
type layout struct {
	found     bool // the pane is in the window's visible object tree
	area      rect // the pane, canvas units
	clip      rect // what of the canvas can show it: the canvas, cut by enclosing scroll containers
	covers    []cover
	ptPerUnit float32 // window points per Fyne unit
}

// placement is what the native view should be.
type placement struct {
	frame   rect // points in the window's content view
	shown   bool
	covered bool // hidden because an overlay is over it
}

// place decides the native view's frame and visibility. A native view lies
// above everything Fyne draws and cannot be clipped by it, so:
//   - outside the visible tree (hidden, a hidden ancestor, a tab not
//     selected, removed): hidden;
//   - inside a scroll container: the frame is cut to the scroll's visible
//     part (the view is resized, not clipped: an editor scrolls itself, so
//     a host should not need a scroll around it);
//   - under a modal overlay, or a non-modal one that overlaps the frame:
//     hidden while it is up.
func place(l layout) placement {
	if !l.found || l.ptPerUnit <= 0 {
		return placement{}
	}
	vis := l.area.intersect(l.clip)
	if vis.empty() {
		return placement{}
	}
	p := placement{frame: vis.scale(l.ptPerUnit), shown: true}
	for _, c := range l.covers {
		hit := c.modal
		for _, r := range c.r {
			hit = hit || r.overlaps(vis)
		}
		if hit {
			p.shown, p.covered = false, true
			break
		}
	}
	return p
}
