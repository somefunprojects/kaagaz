package ui

// The added-tint rig: a canvas that keeps where every fill and every row of
// text was painted in the window, and a check that every painted added line
// of the review has its tint and its gutter bar in that same frame. Owner,
// 2026-12-02: "In big reviews, there are cases where red gets marked for
// removed but green doesnt for added. Makes it look like lines were already
// there."

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

type tintFill struct {
	r port.Rect
	c port.Color
}

type tintRow struct {
	text string // what this call drew
	x, y float32
}

type tintState struct {
	at   port.Affine
	clip port.Rect
}

// tintCanvas records fills and glyph rows in window coordinates, clipped.
type tintCanvas struct {
	testCanvas
	cur   tintState
	stack []tintState
	fill  []tintFill
	rows  []tintRow
}

func newTintCanvas() *tintCanvas {
	return &tintCanvas{cur: tintState{at: port.Identity, clip: port.Rect{Min: port.Point{X: -1e9, Y: -1e9}, Max: port.Point{X: 1e9, Y: 1e9}}}}
}

func (c *tintCanvas) reset() { c.fill, c.rows = c.fill[:0], c.rows[:0] }

func (c *tintCanvas) abs(r port.Rect) port.Rect {
	a, b := c.cur.at.Apply(r.Min), c.cur.at.Apply(r.Max)
	return port.Rect{Min: port.Point{X: min(a.X, b.X), Y: min(a.Y, b.Y)}, Max: port.Point{X: max(a.X, b.X), Y: max(a.Y, b.Y)}}
}

func tintMeet(a, b port.Rect) port.Rect {
	return port.Rect{Min: port.Point{X: max(a.Min.X, b.Min.X), Y: max(a.Min.Y, b.Min.Y)}, Max: port.Point{X: min(a.Max.X, b.Max.X), Y: min(a.Max.Y, b.Max.Y)}}
}

func (c *tintCanvas) Fill(r port.Rect, col port.Color) {
	c.testCanvas.Fill(r, col)
	m := tintMeet(c.abs(r), c.cur.clip)
	if m.Max.X > m.Min.X && m.Max.Y > m.Min.Y {
		c.fill = append(c.fill, tintFill{m, col})
	}
}

func (c *tintCanvas) Glyphs(l *port.ShapedLine, from, to int, o port.Point, col port.Color) {
	c.testCanvas.Glyphs(l, from, to, o, col)
	p := c.cur.at.Apply(o)
	y := p.Y - 2
	if y < c.cur.clip.Min.Y || y >= c.cur.clip.Max.Y || p.X >= c.cur.clip.Max.X {
		return
	}
	if from >= 0 && to <= len(l.Text) && from < to {
		c.rows = append(c.rows, tintRow{text: l.Text[from:to], x: p.X, y: y})
	}
}

func (c *tintCanvas) PushClip(r port.Rect) {
	c.stack = append(c.stack, c.cur)
	c.cur.clip = tintMeet(c.abs(r), c.cur.clip)
	c.testCanvas.PushClip(r)
}

func (c *tintCanvas) PushTransform(a port.Affine) {
	c.stack = append(c.stack, c.cur)
	c.cur.at = c.cur.at.Mul(a)
	c.testCanvas.PushTransform(a)
}

func (c *tintCanvas) Pop() {
	c.cur, c.stack = c.stack[len(c.stack)-1], c.stack[:len(c.stack)-1]
	c.testCanvas.Pop()
}

// has reports whether a fill of colour col covers height y; a bar is
// narrow and left of x (the gutter, not the scrollbar's lane).
func (c *tintCanvas) has(col port.Color, y float32, bar bool, x float32) bool {
	for _, f := range c.fill {
		if f.c != col || f.r.Min.Y > y || y >= f.r.Max.Y {
			continue
		}
		if !bar && f.r.Dx() > 12 || bar && f.r.Dx() <= 12 && f.r.Max.X <= x {
			return true
		}
	}
	return false
}

// tintMiss is one painted row that broke the promise.
type tintMiss struct {
	text      string
	tint, bar bool
}

// tintLine is what was painted at one height: its runs left to right.
type tintLine struct {
	y    float32
	x    float32 // where its text begins (right of the line number)
	text string  // the runs' texts in order, the line number left out
	num  bool    // a line number was drawn: the first row of a line
}

func (c *tintCanvas) lines(left float32) []tintLine {
	by := map[float32][]tintRow{}
	var ys []float32
	for _, r := range c.rows {
		if r.x < left {
			continue // another pane
		}
		if _, ok := by[r.y]; !ok {
			ys = append(ys, r.y)
		}
		by[r.y] = append(by[r.y], r)
	}
	slices.Sort(ys)
	var out []tintLine
	for _, y := range ys {
		rs := by[y]
		slices.SortStableFunc(rs, func(a, b tintRow) int { return cmp.Compare(a.x, b.x) })
		// the line number first, in the gutter: the text begins after it
		k := 0
		for k < len(rs)-1 && strings.Trim(rs[k].text, "0123456789") == "" {
			k++
		}
		var b strings.Builder
		for _, r := range rs[k:] {
			b.WriteString(r.text)
		}
		out = append(out, tintLine{y: y, x: rs[k].x, text: b.String(), num: k > 0})
	}
	return out
}

// check: every painted row holding added (a marker only added lines
// carry) has the added tint and the added bar; it returns the misses and
// how many added rows were painted and how many removed rows (removed)
// were painted tinted. A read-only copy's line ("+..." or "-...", the
// document's words) is neither: no side of a copy is tinted.
func (c *tintCanvas) check(w *Workspace, added, removed string) (miss []tintMiss, nAdded, nRemovedTinted int) {
	copied := true // the line above was a copy's: so is a row of it with no number (wrapped); unknown at the top
	left := w.reviewRect().Min.X
	for _, l := range c.lines(left) {
		switch {
		case strings.HasPrefix(l.text, "+") || strings.HasPrefix(l.text, "-"):
			copied = true
		case l.num:
			copied = false
		}
		if copied {
			continue
		}
		switch {
		case strings.Contains(l.text, added):
			nAdded++
			tint, bar := c.has(w.th.Tints.AddedTint, l.y, false, 0), c.has(w.th.Added, l.y, true, l.x)
			if !tint || !bar {
				miss = append(miss, tintMiss{l.text, tint, bar})
			}
		case strings.Contains(l.text, removed):
			if c.has(w.th.Tints.RemovedTint, l.y, false, 0) {
				nRemovedTinted++
			}
		}
	}
	return miss, nAdded, nRemovedTinted
}

// unchangedRow is a row of a line the rig's files never change (tintFile's
// "\tx7 := 7"): with nothing after the number, it is a line of the base.
var unchangedRow = regexp.MustCompile(`^\s*x\d+ := \d+\s*$`)

// over: every painted live row that reads as an unchanged line (keep) has
// neither the added tint nor the added bar (an unchanged line shown as new
// is as false as a new one shown as old). It returns the rows that do and
// how many such rows were painted.
func (c *tintCanvas) over(w *Workspace, keep *regexp.Regexp) (bad []string, n int) {
	copied := true
	left := w.reviewRect().Min.X
	for _, l := range c.lines(left) {
		switch {
		case strings.HasPrefix(l.text, "+") || strings.HasPrefix(l.text, "-"):
			copied = true
		case l.num:
			copied = false
		}
		if copied || !keep.MatchString(l.text) {
			continue
		}
		n++
		if c.has(w.th.Tints.AddedTint, l.y, false, 0) || c.has(w.th.Added, l.y, true, l.x) {
			bad = append(bad, strings.TrimSpace(l.text))
		}
	}
	return bad, n
}

// tintRig is a workspace on a git tree whose files changed against the
// base, the review shown, painted on a tintCanvas.
type tintRig struct {
	t    *testing.T
	l    *Loop
	w    *Workspace
	h    *testHost
	c    *tintCanvas
	size port.Point
	root string
}

// tintFile is file i, base (old) or now (new): lines carrying GONE are only
// in the base, lines carrying ADDED only now; four hunks: a line changed,
// a line changed into one that wraps, two lines put in, three lines turned
// into five.
func tintFile(i int, now bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "package p%03d\n\n// file %04d\nfunc F%04d() int {\n", i/50, i, i)
	for l := 0; l < 40; l++ {
		switch {
		case l == 5:
			if now {
				fmt.Fprintf(&b, "\tx%d := %d // ADDED changed\n", l, l+1)
			} else {
				fmt.Fprintf(&b, "\tx%d := %d // GONE before\n", l, l)
			}
		case l == 10: // a line that wraps at the rig's width: the marker on its last row
			if now {
				fmt.Fprintf(&b, "\tx%d := \"%s\" // ADDED wraps\n", l, strings.Repeat("wide ", 40))
			} else {
				fmt.Fprintf(&b, "\tx%d := %d // GONE short\n", l, l)
			}
		case l == 18 && now:
			fmt.Fprintf(&b, "\ty%d := 1 // ADDED put in\n\ty%db := 2 // ADDED put in\n", l, l)
			fmt.Fprintf(&b, "\tx%d := %d\n", l, l)
		case l >= 30 && l < 33:
			if now {
				if l == 30 {
					for k := 0; k < 5; k++ {
						fmt.Fprintf(&b, "\tz%d := %d // ADDED grown\n", k, k)
					}
				}
			} else {
				fmt.Fprintf(&b, "\tx%d := %d // GONE grown\n", l, l)
			}
		default:
			fmt.Fprintf(&b, "\tx%d := %d\n", l, l)
		}
	}
	b.WriteString("\treturn 0\n}\n")
	return b.String()
}

func tintPath(i int) string { return fmt.Sprintf("p%03d/f%04d.go", i/50, i) }

func newTintRig(t *testing.T, n int) *tintRig {
	t.Helper()
	base, now := map[string]string{}, map[string]string{}
	for i := 0; i < n; i++ {
		base[tintPath(i)], now[tintPath(i)] = tintFile(i, false), tintFile(i, true)
	}
	return newTintRigFiles(t, base, now, n)
}

// newTintRigFiles: a git tree with base committed, now written over it,
// the review shown with at least items items.
func newTintRigFiles(t *testing.T, base, now map[string]string, items int) *tintRig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	base["main.go"] = "package main\n\nfunc main() {}\n"
	commit, err := NewScratchWorkspace(root, base)
	if err != nil {
		t.Fatal(err)
	}
	for p, text := range now {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, filepath.FromSlash(p))), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(p)), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Base: commit, Open: "main.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	r := &tintRig{t: t, l: l, w: l.W, h: &testHost{}, c: newTintCanvas(), size: port.Point{X: 1100, Y: 1400}, root: root}
	r.w.SetWake(func() {})
	r.frame()
	r.w.Event(r.h, port.FocusEvent{Focused: true})
	deadline := time.Now().Add(60 * time.Second)
	for !(r.w.CodeView() && len(r.w.ReviewItems()) >= items && !r.w.Busy()) {
		r.frame()
		if time.Now().After(deadline) {
			t.Fatalf("the review did not come: %d items, busy %v", len(r.w.ReviewItems()), r.w.Busy())
		}
		time.Sleep(time.Millisecond)
	}
	r.frame()
	return r
}

// again reports whether a test builds its rig again: here file's diff must
// still be under way off the UI goroutine, and it can have ended (it starts
// at a frame and races the test), when nothing proves what the test means
// to prove. It is under way when a job is held (TintsBusy: no frame has
// taken it in yet) or when the test saw it unknown. At most 5 tries, then
// "premise:".
func (r *tintRig) again(file string, tries *int, unknown bool) bool {
	r.t.Helper()
	if unknown || r.w.rv.code.src.TintsBusy() {
		return false
	}
	if *tries++; *tries < 5 {
		return true
	}
	r.t.Fatalf("premise: %s's diff settled before the build: no job held after %d tries (tinted=%v, building=%v)", file, *tries, r.w.rv.code.tinted, r.w.codeBuilding())
	return false
}

func (r *tintRig) frame() {
	r.c.reset()
	r.w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, r.c, testShaper{W: 8})
	if r.c.depth != 0 {
		r.t.Fatalf("a frame left %d clips or transforms open", r.c.depth)
	}
}

// scroll moves the review down by dy px.
func (r *tintRig) scroll(dy float32) {
	rc := r.w.reviewRect()
	r.w.Event(r.h, port.ScrollEvent{Pos: port.Point{X: rc.Min.X + 200, Y: rc.Min.Y + 200}, Delta: port.Point{Y: dy}, Precise: true})
}

// sweep scrolls the review from top to bottom dy px a frame, checking each
// frame; it reports the frames with a miss and the totals.
func (r *tintRig) sweep(dy float32, maxFrames int) (bad []string, nAdded, nRemoved, frames int) {
	return r.sweepWith(dy, maxFrames, nil)
}

// sweepWith is sweep, with hold asked before each scroll: true holds the
// view still that frame (the frame is painted and checked all the same).
func (r *tintRig) sweepWith(dy float32, maxFrames int, hold func(frame int) bool) (bad []string, nAdded, nRemoved, frames int) {
	r.t.Helper()
	l := r.w.ReviewList()
	last := ""
	still := 0
	for frames = 0; frames < maxFrames; frames++ {
		miss, a, rm := r.c.check(r.w, "ADDED", "GONE")
		nAdded += a
		nRemoved += rm
		if len(miss) > 0 && len(bad) < 20 {
			bad = append(bad, fmt.Sprintf("frame %d: %d of %d added rows unmarked, first %q tint=%v bar=%v", frames, len(miss), a, miss[0].text, miss[0].tint, miss[0].bar))
		}
		if ov, _ := r.c.over(r.w, unchangedRow); len(ov) > 0 && len(bad) < 20 {
			bad = append(bad, fmt.Sprintf("frame %d: %d unchanged rows marked as added, first %q", frames, len(ov), ov[0]))
		}
		if hold != nil && hold(frames) {
			r.frame()
			continue
		}
		vis := fmt.Sprint(l.Visible())
		if vis == last {
			if still++; still > 3 {
				break
			}
		} else {
			still = 0
		}
		last = vis
		r.scroll(dy)
		r.frame()
	}
	return bad, nAdded, nRemoved, frames
}

// visibleLive is the name of a file with a live excerpt the last frame
// painted, and that excerpt's editor.
func (r *tintRig) visibleLive() (string, bool) {
	l := r.w.ReviewList()
	for _, id := range l.Visible() {
		ed := l.EditorOf(id)
		if ed == nil {
			continue
		}
		for name, t := range r.w.tabs {
			if t.doc == ed.Doc && strings.Contains(t.doc.Buf.Snapshot().Text().String(), "x5 := 6 // ADDED changed") {
				return name, true
			}
		}
	}
	return "", false
}
