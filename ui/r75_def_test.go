package ui

// R75 c and #6, attacked.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/pairwise"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

func (r *defRig) undone(name string) {
	r.t.Helper()
	t := r.w.tabs[name]
	for range 4 { // setup: the history's undo (manager ruling, fix-undo): no key reaches a tab not on the screen
		if t.doc.Modified() {
			if _, err := t.doc.Hist.Undo(view.Human); err != nil {
				r.t.Fatal(err)
			}
		}
	}
	if t.doc.Modified() {
		r.t.Fatal("setup: not undone")
	}
}

// wholeCanvas keeps the texts painted whole: none cut by its clip.
type wholeCanvas struct {
	*testCanvas
	clips []port.Rect
	whole []string
}

func (c *wholeCanvas) PushClip(r port.Rect) {
	c.testCanvas.PushClip(r)
	c.clips = append(c.clips, r)
}

func (c *wholeCanvas) PushTransform(a port.Affine) {
	c.testCanvas.PushTransform(a)
	c.clips = append(c.clips, port.Rect{Max: port.Point{X: 1e9, Y: 1e9}})
}

func (c *wholeCanvas) Pop() {
	c.testCanvas.Pop()
	c.clips = c.clips[:len(c.clips)-1]
}

func (c *wholeCanvas) Glyphs(l *port.ShapedLine, from, to int, at port.Point, _ port.Color) {
	if from != 0 || to != len(l.Text) {
		return
	}
	if n := len(c.clips); n == 0 || at.X+l.Width <= c.clips[n-1].Max.X+0.5 {
		c.whole = append(c.whole, l.Text)
	}
}

// seenWhole reports whether s is on screen in full.
func (r *defRig) seenWhole(s string) bool {
	r.frame()
	c := &wholeCanvas{testCanvas: &testCanvas{}}
	r.w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, c, testShaper{W: 8})
	return slices.Contains(c.whole, s)
}

// Promise 3: around the cap, whatever becomes of the target, what stands
// for it is the line counted, or the row says it is not shown.
func TestR75LinesAroundTheCap(t *testing.T) {
	const disk = "package a\n\nfunc Helper() {}\n// four on the disk\n// five\n"
	buf := "// typed\n" + disk
	type state struct {
		name    string
		fed     bool // asked unsaved: buffer line 4
		index   bool
		pending func(r *defRig)
		after   func(r *defRig)
	}
	none := func(*defRig) {}
	states := []state{
		{"saved", false, false, none, none},
		{"saved, the index's", false, true, none, none},
		{"unsaved", true, false, none, none},
		{"unsaved, undone while pending", true, false, func(r *defRig) { r.undone("z.go") }, none},
		{"unsaved, undone after", true, false, none, func(r *defRig) { r.undone("z.go") }},
		{"unsaved, saved while pending", true, false, func(r *defRig) { r.save("z.go") }, none},
		{"unsaved, saved after", true, false, none, func(r *defRig) { r.save("z.go") }},
		{"unsaved, edited and saved after", true, false, none, func(r *defRig) { r.put("z.go", "// typed\n", "// typed\n// more\n"); r.save("z.go") }},
		{"changed on disk while pending", false, false, func(r *defRig) { r.diskWrite("z.go", "// agent\n"+disk) }, none},
		{"changed on disk after", false, false, none, func(r *defRig) { r.diskWrite("z.go", "// agent\n"+disk) }},
		{"merged after", false, false, none, func(r *defRig) { r.merged("z.go", "// agent\n"+disk, "agent") }},
		{"unsaved, merged after", true, false, none, func(r *defRig) {
			r.merged("z.go", strings.Replace(disk, "// five", "// five by the agent", 1), "agent")
		}},
		{"edited after, undone", false, false, none, func(r *defRig) { r.put("z.go", "package a", "// x\npackage a"); r.save("z.go") }},
	}
	ns := []int{63, 64, 65, 66}   // files in the answer
	firsts := []bool{false, true} // the target's place in it: live or past the cap
	// Under -short, a pairwise set of state x files x first x past the cap. The
	// last axis is what the other two make (the target last of more than 64),
	// named so that every state meets it; the full product runs without -short.
	// Audit (-short, counted 2026-12-07; the full product reaches the same):
	// shown at its line (changed on disk after/63 files/first=false), said not
	// shown (unsaved, undone while pending/63 files/first=false), the
	// never-refused check armed (saved, the index's/63 files/first=false); a
	// head saying z.go is gone is reached by neither.
	past := func(n, f int) int {
		if ns[n] > 64 && !firsts[f] {
			return 1
		}
		return 0
	}
	var keep func(...int) bool // nil at full size: every cell runs
	if testing.Short() {
		keep = pairwise.Keep([]int{len(states), len(ns), len(firsts), 2}, func(i []int) bool { return i[3] == past(i[1], i[2]) })
	}
	for si, s := range states {
		for ni, n := range ns {
			for fi, first := range firsts {
				if keep != nil && !keep(si, ni, fi, past(ni, fi)) {
					continue
				}
				t.Run(fmt.Sprintf("%s/%d files/first=%v", s.name, n, first), func(t *testing.T) {
					const src = "package a\n\nfunc Helper() {}\n// four\n"
					files := map[string]string{"a.go": defSrc, "z.go": disk}
					var hits []wire.LookupHit
					for i := range n - 1 {
						p := fmt.Sprintf("f%02d.go", i)
						files[p] = src
						hits = append(hits, lineHit(p, 3, src))
					}
					r := newDefRigOf(t, files)
					r.openTab("z.go")
					h := lineHit("z.go", 3, disk)
					if s.fed {
						r.w.tabs["z.go"].ed.ReplaceText(0, 0, "// typed\n")
						r.frame()
						if r.w.tabs["z.go"].doc.Buf.Snapshot().Text().String() != buf {
							t.Fatal("setup")
						}
						h = lineHit("z.go", 4, disk)
						h.Stale, h.Fed = true, int64(r.w.tabs["z.go"].doc.Buf.Snapshot().Rev())
					}
					if first {
						hits = slices.Insert(hits, 0, h)
					} else {
						hits = append(hits, h)
					}
					a := r.click("Helper")
					s.pending(r)
					layer := wire.LayerGopls
					if s.index {
						layer = wire.LayerIndex
					}
					a.answer <- wire.LookupResult{Layer: layer, Groups: []wire.HitGroup{{Hits: hits}}}
					r.settle()
					s.after(r)
					r.w.listResults().m.Rebuild()
					r.settle()
					m := r.w.listResults().m
					found, gone := false, false
					snap := m.Snapshot()
					for i := range snap.Len() {
						it := snap.Item(i)
						if it.Head != nil {
							for _, c := range it.Head.Cells {
								gone = gone || strings.Contains(c.Text, "z.go: not shown") || strings.Contains(c.Text, "z.go: gone")
							}
						}
						if it.Text == nil || m.PathOf(it.ID) != "z.go" {
							continue
						}
						bs := it.Text.Doc.Buf.Snapshot()
						win, ok := it.Text.Window(bs)
						if !ok {
							continue
						}
						found = true
						text := bs.Text()
						if got := text.Slice(text.LineStart(win.First), text.LineEnd(win.Last)).String(); !strings.Contains(got, "func Helper() {}") {
							t.Fatalf("shown as the definition: %q (strip %q)", got, r.w.Message())
						}
					}
					if !found && !gone && !strings.Contains(r.w.Message(), "not shown") {
						t.Fatalf("neither shown nor said: %q", r.w.Message())
					}
					// never refused for nothing: live, or a copy of the very bytes counted
					if !found && (s.name == "saved" || s.name == "saved, the index's" || s.name == "unsaved" || n <= 64 && s.pending != nil && (s.name == "unsaved, undone after" || s.name == "unsaved, saved after")) {
						t.Fatalf("refused: %q", r.w.Message())
					}
				})
			}
		}
	}
}

// Promise 4: an outside hit is named, whatever lands beside it, and never
// opened.
func TestR75OutsideBesideInside(t *testing.T) {
	ext := func(n int) (out []wire.LookupHit) {
		for i := range n {
			h := wire.LookupHit{Path: fmt.Sprintf("/usr/local/go/src/io/io%d.go", i), Line: 108, Col: 6, External: true}
			out = append(out, h, h) // twice: still one
		}
		return out
	}
	in := func(paths ...string) (out []wire.LookupHit) {
		for _, p := range paths {
			out = append(out, wire.LookupHit{Path: p, Line: 3, Col: 6})
		}
		return out
	}
	for _, c := range []struct {
		name  string
		hits  []wire.LookupHit
		out   int
		layer string
		dirty string
		note  string
		want  string // the sentence
		short string // its form at narrow widths
		file  string // in the file pane after
		shows int    // excerpts
	}{
		{"one inside", in("b.go"), 1, wire.LayerGopls, "", "", "1 not shown: outside the workspace", "1 not shown: outside", "b.go", 0},
		{"one inside, several outside", in("b.go"), 3, wire.LayerGopls, "", "", "3 not shown: outside the workspace", "3 not shown: outside", "b.go", 0},
		{"one inside, a note", in("b.go"), 1, wire.LayerGopls, "", "Go files that are gitignored or over the size limit are not fed to gopls", "1 not shown: outside the workspace · Go files that are gitignored or over the size limit are not fed to gopls", "1 not shown: outside", "b.go", 0},
		{"several inside", in("b.go", "c.go"), 1, wire.LayerGopls, "", "", "1 not shown: outside the workspace", "1 not shown: outside", "a.go", 2},
		{"several inside, several outside", in("b.go", "c.go"), 12, wire.LayerGopls, "", "", "12 not shown: outside the workspace", "12 not shown: outside", "a.go", 2},
		{"several inside, a note", in("b.go", "c.go"), 2, wire.LayerGopls, "", "gopls is loading", "2 not shown: outside the workspace · gopls is loading", "2 not shown: outside", "a.go", 2},
		{"one inside, refused", in("b.go"), 2, wire.LayerIndex, "b.go", "", "not shown: unsaved, 2 outside", "not shown: unsaved, 2 outside", "a.go", 0},
		{"several, one refused", in("b.go", "c.go"), 1, wire.LayerIndex, "b.go", "", "1 not shown: unsaved, 1 outside", "1 not shown: unsaved, 1 outside", "a.go", 1},
		{"several on one line", []wire.LookupHit{{Path: "b.go", Line: 3, Col: 1}, {Path: "b.go", Line: 3, Col: 6}}, 1, wire.LayerIndex, "", "", "not shown: 2 on one line, 1 outside", "not shown: 2 on one line, 1 outside", "a.go", 0},
		{"none inside, one", nil, 1, wire.LayerGopls, "", "", "1 not shown: outside the workspace · Helper defined outside workspace: /usr/local/go/src/io/io0.go:108 (not opened)", "1 not shown: outside", "a.go", 0},
		{"none inside, several", nil, 3, wire.LayerGopls, "", "", "3 not shown: outside the workspace · Helper defined outside workspace: /usr/local/go/src/io/io0.go:108 and 2 more (not opened)", "3 not shown: outside", "a.go", 0},
	} {
		for _, px := range []float32{1600, 960, 800, 640} {
			for _, where := range []string{"file pane", "one pane", "a long name", "older open pending", "input before the next frame"} {
				if where == "a long name" && px < 800 || where == "one pane" && px != 640 {
					continue
				}
				t.Run(fmt.Sprintf("%s/%v/%s", c.name, px, where), func(t *testing.T) {
					files := r74Files()
					r := newDefRigOf(t, files)
					r.size.X = px
					long := "a_long_ünicode_file_name_of_a_generated_package_test.go"
					if where == "one pane" {
						r.w.cfg.Layout = LayoutFile
					}
					if c.dirty != "" {
						r.openTab(c.dirty)
						r.put(c.dirty, "", "// typed\n")
					}
					from := "a.go"
					if where == "a long name" {
						from = long
						r.r74Open(long)
						r.w.cur.ed.ReplaceText(0, r.w.cur.ed.Len(), "package a\n\nvar _ = Helper\n")
						r.save(long)
						r.diskWrite(long, "package a\n\nvar _ = Helper\n")
					}
					r.frame()
					var gate chan struct{}
					if where == "older open pending" {
						gate = r.g.gate(r.w.cfg.Root + "/d.go")
						defer close(gate)
						if err := r.w.Open(r.h, "d.go", nil); err != nil {
							t.Fatal(err)
						}
					}
					a := r.click("Helper")
					v := wire.LookupResult{Layer: c.layer, Groups: []wire.HitGroup{{Hits: append(slices.Clone(c.hits), ext(c.out)...)}}}
					if c.note != "" {
						v.Notes = []string{c.note}
					}
					a.answer <- v
					r.until("the sentence", func() bool { r.frame(); return r.w.Message() == c.want })
					if where == "input before the next frame" {
						r.w.Event(r.h, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: 100, Y: 100}})
						r.w.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: 20}})
					}
					file := c.file
					if file == "a.go" {
						file = from
					}
					shown := 0
					if r.w.listResults() != nil {
						shown = len(r.w.listResults().xs)
					}
					if r.w.cur.path != file || shown != c.shows {
						t.Fatalf("shows %s and %d excerpts, want %s and %d", r.w.cur.path, shown, file, c.shows)
					}
					for name := range r.w.tabs {
						if strings.Contains(name, "io") && strings.HasSuffix(name, ".go") && strings.Contains(name, "/") {
							t.Fatalf("an outside file was opened: %s", name)
						}
					}
					if c.short == "" {
						return // no hit inside: the line is as it was
					}
					ok := r.seenWhole(c.want) || r.seenWhole(c.short)
					if head, _, cut := strings.Cut(c.want, " · "); cut && !ok {
						ok = r.seenWhole(head)
					}
					if !ok {
						t.Fatalf("%q is not painted at %v: %q", c.want, px, r.c.texts)
					}
				})
			}
		}
	}
}

func TestR75AQuestionThatCannotBeKnownIsSaid(t *testing.T) {
	// another encoding of the asking file: gopls's answer is for other bytes
	r := newDefRigOf(t, map[string]string{"a.go": utf16LE(defSrc), "b.go": "package a\n\nfunc Helper() {}\n"})
	a := r.click("Helper")
	a.answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{{Path: "b.go", Line: 3, Col: 6}}}}}
	r.settle()
	if r.w.Message() != "not shown: not UTF-8" || r.w.cur.path != "a.go" || !r.painted("not shown: not UTF-8") {
		t.Fatalf("%q in %s", r.w.Message(), r.w.cur.path)
	}
}
