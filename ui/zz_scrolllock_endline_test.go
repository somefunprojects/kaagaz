package ui

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/view"
)

// Scroll-lock hunt (owner, 2026-12-11: "There is some case where a scroll
// can lock me from scrolling down during review even when there are items
// below"). Property: after what he does in a review pane, wheeling down
// reaches the last item's last row. The probes that found nothing are in
// zz_scrolllock_probe_test.go and zz_scrolllock_big_test.go (build tag
// scrolllockprobe); the helpers they share are here.

type slPane struct {
	t *testing.T
	w *Workspace
	s *surface
	d *Driver
	// swap makes the next load of the review (Workspace.loadReview) one of
	// these files (written to disk now)
	swap func(file func(i int) (rel, oldB, newB string), n int)
}

func (p *slPane) list() *view.List { return p.w.ReviewList() }

func (p *slPane) wheel(dy float32) {
	rv := p.w.reviewRect()
	p.s.w.Event(p.s.h, port.ScrollEvent{Pos: port.Point{X: rv.Min.X + 60, Y: rv.Min.Y + 40}, Delta: port.Point{Y: dy}})
	p.s.frame()
}

// lastUnfolded is the last item of the painted snapshot that has rows.
func (p *slPane) lastUnfolded() (view.ItemID, bool) {
	snap := p.list().Painted()
	if snap == nil {
		return 0, false
	}
	for i := snap.Len() - 1; i >= 0; i-- {
		if it := snap.Item(i); !it.Folded {
			return it.ID, true
		}
	}
	return 0, false
}

// state is the first painted item and its painted top: what a wheel moves.
func (p *slPane) state() string {
	l := p.list()
	vis := l.Visible()
	if len(vis) == 0 {
		return "none"
	}
	r, _ := l.ItemRect(vis[0])
	return fmt.Sprintf("%d@%v", vis[0], r.Min.Y)
}

func (p *slPane) atEnd() bool {
	id, ok := p.lastUnfolded()
	if !ok {
		return true
	}
	r, ok := p.list().ItemRect(id)
	return ok && r.Max.Y <= float32(p.w.reviewRect().Dy())+0.5
}

// toEnd wheels down by step until the last item's bottom is painted; it
// fails at a wheel that moves nothing short of the end.
func (p *slPane) toEnd(what string, step float32) {
	p.t.Helper()
	same := 0
	for i := range 3000 {
		if p.atEnd() {
			return
		}
		before := p.state()
		p.wheel(step)
		if p.state() == before {
			same++
			if same >= 4 {
				p.t.Fatalf("%s: wheel %d of %vpx moves nothing short of the end (top %s); painted:\n%s", what, i, step, before, strings.Join(p.list().Dump(), "\n"))
			}
		} else {
			same = 0
		}
	}
	p.t.Fatalf("%s: not at the end after 3000 wheels", what)
}

func (p *slPane) toTop() {
	for range 50 {
		p.wheel(-5000)
	}
}

func slChangeSet(t *testing.T, dir string, file func(i int) (rel, oldB, newB string), nFiles int) *changeset.ChangeSet {
	var files []*changeset.FileChange
	for i := range nFiles {
		rel, ob, nb := file(i)
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(nb), 0o644); err != nil {
			t.Fatal(err)
		}
		res, _ := diffcore.Diff(context.Background(), bytetext.New([]byte(ob)), bytetext.New([]byte(nb)), diffcore.Options{})
		files = append(files, &changeset.FileChange{
			Status: changeset.Modified, OldPath: rel, NewPath: rel,
			Old:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte(ob), Size: int64(len(ob))},
			New:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte(nb), Size: int64(len(nb))},
			Changes: []changeset.Change{{Kind: changeset.KindHunk, Path: rel, Hunks: res.Hunks}},
		})
	}
	return &changeset.ChangeSet{
		Dir:   dir,
		Base:  changeset.Rev{Spec: "HEAD", ID: "0000000000000000000000000000000000000001", Tree: "0000000000000000000000000000000000000001", Source: changeset.SourceRepository},
		Files: files,
	}
}

// newSLReview is a workspace whose review is of n files, file(i) giving
// each one's path, old and new bytes (the new ones on disk).
func newSLReview(t *testing.T, size port.Point, file func(i int) (rel, oldB, newB string), n int) *slPane {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var cs atomic.Pointer[changeset.ChangeSet]
	cs.Store(slChangeSet(t, dir, file, n))
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	w, err := New(Config{
		Root: dir, Base: "HEAD", Book: book, Marks: reviewdoc.NewMemStore(), Port: fake.New(),
		ReviewLoad: func(ctx context.Context, _ string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return cs.Load(), nil, nil
		},
		Strict: true,
	}, "main.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	s := newSurface(t, w)
	s.sidesOff = true
	s.size = size
	w.toReview(s.h)
	deadline := time.Now().Add(20 * time.Second)
	for (w.rv.shown == nil || w.codeBuilding() || w.Busy()) && time.Now().Before(deadline) {
		s.frame()
		time.Sleep(2 * time.Millisecond)
	}
	if w.rv.shown == nil || w.codeBuilding() {
		t.Fatal("the review did not load")
	}
	s.frame()
	p := &slPane{t: t, w: w, s: s, d: s.driver()}
	p.swap = func(file func(i int) (rel, oldB, newB string), n int) { cs.Store(slChangeSet(t, dir, file, n)) }
	if !visible(w.reviewRect()) {
		t.Fatalf("no review pane: %v", w.reviewRect())
	}
	return p
}

func (p *slPane) visDump() string {
	l := p.list()
	snap := l.Painted()
	var b strings.Builder
	for _, id := range l.Visible() {
		r, _ := l.ItemRect(id)
		kind := "?"
		if i, ok := snapIndex(snap, id); ok {
			it := snap.Item(i)
			kind = fmt.Sprintf("kind=%v folded=%v est=%d", it.Kind, it.Folded, it.EstLines)
			if it.Text != nil {
				kind += fmt.Sprintf(" path=%s window=%v doc=%p", it.Text.Path, it.Text.Window != nil, it.Text.Doc)
				if it.Text.Doc != nil && it.Text.Window != nil {
					bs := it.Text.Doc.Buf.Snapshot()
					win, ok := it.Text.Window(bs)
					kind += fmt.Sprintf(" win=%d..%d ok=%v lines=%d", win.First, win.Last, ok, bs.Text().LineCount())
				}
			}
		}
		fmt.Fprintf(&b, "  %d [%v..%v] %s\n", id, r.Min.Y, r.Max.Y, kind)
	}
	return b.String()
}

func snapIndex(snap interface {
	Len() int
	Item(int) view.Item
}, id view.ItemID) (int, bool) {
	for i := 0; i < snap.Len(); i++ {
		if snap.Item(i).ID == id {
			return i, true
		}
	}
	return 0, false
}

// An agent's addition at the end of a file: the review's excerpt of it runs
// to the file's last line (the empty one after the final newline). Three
// such files, a pane shorter than an excerpt, a trackpad's wheel (steps
// shorter than a row): the view stops at the first excerpt's last row and
// every wheel after moves nothing, with two items below never reached
// (view.List.scrollTo lets the top rest up to the item's height less one
// Unit; Editor.setScrollU clamps it to the top of the document's last row).
func TestZZScrollLockReviewExcerptToFileEnd(t *testing.T) {
	file := func(i int) (string, string, string) {
		var o strings.Builder
		fmt.Fprintf(&o, "package p\n\nfunc F%d() int {\n\treturn %d\n}\n", i, i)
		n := o.String() + fmt.Sprintf("\nfunc G%d() int {\n\tv := 0\n", i)
		for k := range 30 {
			n += fmt.Sprintf("\tv += %d\n", k)
		}
		n += "\treturn v\n}\n"
		return fmt.Sprintf("p/f%d.go", i), o.String(), n
	}
	p := newSLReview(t, port.Point{X: 600, Y: 300}, file, 3)
	if n := len(p.w.codeHeads()); n < 3 {
		t.Fatalf("premise: %d items, want 3 or more", n)
	}
	p.toEnd("a review of three additions at the end of their files", 7)
}

// slGoFile: file i of package p, nf functions, each changed near its start
// (one review item per function); each calls the next file's function.
func slGoFile(i, files, nf int, test bool) (string, string, string) {
	return slGoFileEOF(i, files, nf, test, i%3 == 0)
}

// slGoFileEOF is slGoFile; eof: the last function changes at its end, so
// its excerpt runs to the file's last line.
func slGoFileEOF(i, files, nf int, test, eof bool) (string, string, string) {
	var o, n strings.Builder
	o.WriteString("package p\n")
	n.WriteString("package p\n")
	if test {
		o.WriteString("\nimport \"testing\"\n")
		n.WriteString("\nimport \"testing\"\n")
	}
	for f := range nf {
		name, sig := fmt.Sprintf("F%d_%d", i, f), "() int"
		if test {
			name, sig = fmt.Sprintf("TestF%d_%d", i, f), "(t *testing.T)"
		}
		callee := fmt.Sprintf("F%d_%d", (i+1+f)%files, (f+1)%nf)
		fmt.Fprintf(&o, "\nfunc %s%s {\n", name, sig)
		fmt.Fprintf(&n, "\nfunc %s%s {\n", name, sig)
		body := 14 + (i*7+f*3)%20
		atEnd := f == nf-1 && eof // this file's last function changes at its end: its excerpt runs to EOF
		for k := range body {
			fmt.Fprintf(&o, "\tv%d := %d\n", k, k)
			if !atEnd && (k == 1 || k == 2 && (i+f)%2 == 0) || atEnd && k == body-1 {
				fmt.Fprintf(&n, "\tv%d := %d + %s()\n", k, k, callee)
			} else {
				fmt.Fprintf(&n, "\tv%d := %d\n", k, k)
			}
		}
		end := "\treturn v0\n}\n"
		if test {
			end = "\t_ = v0\n}\n"
		}
		o.WriteString(end)
		n.WriteString(end)
	}
	if test {
		return fmt.Sprintf("p/f%02d_test.go", i), o.String(), n.String()
	}
	return fmt.Sprintf("p/f%02d.go", i), o.String(), n.String()
}

// headWith is the first head (from index from) with a cell whose action has prefix.
func (p *slPane) headWith(prefix, text string) (view.ItemID, string, bool) {
	snap := p.w.rv.code.src.Current()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Head == nil {
			continue
		}
		hasText := text == ""
		for _, c := range it.Head.Cells {
			hasText = hasText || c.Text == text
		}
		for _, c := range it.Head.Cells {
			if hasText && strings.HasPrefix(c.Action, prefix) {
				return it.ID, c.Action, true
			}
		}
	}
	return 0, "", false
}

// press clicks action of head id, scrolling it to the top first if it is not painted.
func (p *slPane) press(id view.ItemID, action string) bool {
	l := p.list()
	pt, ok := l.ActionPoint(id, action)
	if !ok {
		l.ScrollToItem(id)
		p.s.frame()
		pt, ok = l.ActionPoint(id, action)
	}
	if !ok {
		return false
	}
	rv := p.w.reviewRect()
	p.click(port.Point{X: pt.X + rv.Min.X, Y: pt.Y + rv.Min.Y})
	return true
}

func (p *slPane) click(pt port.Point) {
	p.d.Click(pt, 1)
	p.s.frame()
	p.s.frame()
}

// stuckInfo says what the first painted items are, with their windows.
func (p *slPane) stuckInfo() string {
	l := p.list()
	ph, pr, pok := l.PinnedHead()
	pc, cr, cok := l.PinnedCard()
	return fmt.Sprintf("pane %v; pinned head %d %v %v; pinned card %d %v %v\n", p.w.reviewRect(), ph, pr, pok, pc, cr, cok) +
		p.visDump() + "\npainted:\n" + strings.Join(l.Dump(), "\n")
}

func slOwnerReview(t *testing.T, size port.Point, files, tests, nf int) *slPane {
	return newSLReview(t, size, func(i int) (string, string, string) {
		if i >= files {
			return slGoFile(i-files, files, nf, true)
		}
		return slGoFile(i, files, nf, false)
	}, files+tests)
}

// anchorInfo names the text item the view's top edge cuts (the List's
// anchor, possibly under the pin) and whether it is the end-of-document
// clamp: its window ends at its document's last line and exactly its last
// row's height of it is left below the top.
func (p *slPane) anchorInfo() (desc string, eofClamp bool) {
	l := p.list()
	snap := l.Painted()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		r, ok := l.ItemRect(it.ID)
		if !ok || r.Min.Y >= 0 || r.Max.Y <= 0 {
			continue
		}
		desc = fmt.Sprintf("anchor %d [%v..%v]", it.ID, r.Min.Y, r.Max.Y)
		if it.Text == nil || it.Text.Doc == nil {
			return desc + " (a header)", false
		}
		ed := l.EditorOf(it.ID)
		bs := it.Text.Doc.Buf.Snapshot()
		last := bs.Text().LineCount() - 1
		wl := last // no window: the whole document (a read-only copy)
		if it.Text.Window != nil {
			wl = -1
			if win, ok := it.Text.Window(bs); ok {
				wl = win.Last
			}
		} else {
			desc += " (no window: a read-only copy)"
		}
		lh := float32(0)
		if ed != nil {
			lh = ed.LineHeight()
		}
		desc += fmt.Sprintf(" %s window last %d of doc last %d, %vpx left, row %vpx", it.Text.Path, wl, last, r.Max.Y, lh)
		return desc, wl == last && r.Max.Y <= lh+0.5
	}
	return "no item cut by the top", false
}

// wheelDown wheels down with steps from steps() until the end; on a wheel
// that moves nothing four times it reports the stuck frame.
func (p *slPane) wheelDown(steps func() float32, every func(i int)) (stuck string, eof bool) {
	rest, msg := p.measureRest()
	if msg != "" {
		return msg, false
	}
	budget := 2*rest + 4*float32(p.w.reviewRect().Dy()) // px to wheel: what is left of the content, with margin
	same := 0
	var wheeled float32
	for i := 0; wheeled <= budget; i++ {
		if p.atEnd() {
			return "", false
		}
		if every != nil {
			every(i)
		}
		before := p.state()
		step := steps()
		p.wheel(step)
		wheeled += step
		if p.state() == before {
			if same++; same >= 4 {
				a, eof := p.anchorInfo()
				return fmt.Sprintf("wheel %d (%vpx) moves nothing: %s\n%s", i, step, a, p.stuckInfo()), eof
			}
		} else {
			same = 0
		}
	}
	return fmt.Sprintf("not at the end after wheeling %vpx, twice the %vpx of content left and four panes", wheeled, rest), false
}

// measureRest is how far the content goes on below the view's top, in px:
// it wheels down a pane at a time to the end (a step of many rows, which no
// row's clamp holds), then back up as far. msg says if a pane-sized wheel
// moved nothing short of the end.
func (p *slPane) measureRest() (rest float32, msg string) {
	H := float32(p.w.reviewRect().Dy())
	same := 0
	for n := 0; !p.atEnd(); n++ {
		if n > 1_000_000 {
			return 0, "the measuring pass never reached the end"
		}
		before := p.state()
		p.wheel(H)
		rest += H
		if p.state() == before {
			if same++; same >= 4 {
				a, _ := p.anchorInfo()
				return 0, fmt.Sprintf("a pane-sized wheel (%vpx) moves nothing short of the end: %s\n%s", H, a, p.stuckInfo())
			}
		} else {
			same = 0
		}
	}
	for up := rest; up > 0; up -= H {
		p.wheel(-H)
	}
	return rest, ""
}

// Past the 64-file cap each file's item is a read-only copy: a text item
// with no window, its document the excerpt's lines, all shown. No live
// excerpt here runs to its file's end; small wheels still stop.
func TestZZScrollLockReviewCopyPastCap(t *testing.T) {
	p := newSLReview(t, port.Point{X: 1100, Y: 900}, func(i int) (string, string, string) {
		return slGoFileEOF(i, 70, 2, false, false)
	}, 70)
	rng := rand.New(rand.NewSource(1))
	if msg, eof := p.wheelDown(func() float32 { return float32(2 + rng.Intn(8)) }, nil); msg != "" {
		if !eof {
			msg = "NEW CAUSE: " + msg
		}
		t.Fatal(msg)
	}
}

// The owner's review (round 2): call order, every test ticked by the lane's
// mark and the Tests section folded, then down from the top in 5px wheels.
// It stops at the first excerpt that runs to its file's end, its own head
// pinned over the one row left of it (the screen shows a function head at
// the top and the items below, and no wheel moves it).
func TestZZScrollLockReviewCallOrderTestsFolded(t *testing.T) {
	p := slOwnerReview(t, port.Point{X: 1100, Y: 900}, 60, 20, 4)
	p.w.run(p.s.h, CmdOrderByCalls)
	p.s.settle()
	if !p.w.rv.byCalls {
		t.Fatal("premise: not in call order")
	}
	if id, act, ok := p.headWith("markLane:", "Tests"); !ok || !p.press(id, act) {
		t.Fatal("premise: the Tests lane's mark")
	}
	p.s.settle()
	if id, act, ok := p.headWith("section:", "Tests"); !ok || !p.press(id, act) {
		t.Fatal("premise: the Tests section's fold")
	}
	p.s.settle()
	p.toTop()
	if msg, eof := p.wheelDown(func() float32 { return 5 }, nil); msg != "" {
		if !eof {
			msg = "NEW CAUSE: " + msg
		}
		t.Fatal(msg)
	}
}
