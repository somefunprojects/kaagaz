package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// rev-fix-def: where a pending lookup or another pending open lands once
// the keys moved to the other side by a pointer.

// tabPoint is where side p's tab of path is in its strip.
func (r *defRig) tabPoint(p paneID, path string) port.Point {
	r.t.Helper()
	sl := &r.w.lay.strips[p]
	for _, tb := range sl.tabStrip.Tabs {
		if v := sl.tabsOf[tb.Of]; v.kind == kindFile && v.file.path == path {
			return port.Point{X: sl.tabs.Min.X + tb.Name.X + 4, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}
		}
	}
	r.t.Fatalf("no tab of %s in side %d", path, p)
	return port.Point{}
}

// Asked from the SECOND side, the keys then pressed into the first side's
// text: the answer lands in the second side (the asker's), the first keeps
// its file.
func TestRevFixDefAskerInSecondSideLandsThere(t *testing.T) {
	r := newDefRigOf(t, map[string]string{
		"a.go": defSrc + "// a\n",
		"b.go": "package a\n\nfunc Helper() {}\n",
		"c.go": "package a\n\nfunc C() {\n\tHelper()\n}\n",
	})
	if err := r.w.Open(r.h, "c.go", nil); err != nil {
		t.Fatal(err)
	}
	r.until("c.go", func() bool { r.frame(); return r.w.cur.path == "c.go" })
	r.w.moveTab(r.h, paneRight)
	r.frame()
	if r.w.cur.path != "c.go" || r.w.kside != paneRight {
		t.Fatalf("setup: cur=%q kside=%v", r.w.cur.path, r.w.kside)
	}
	a := r.click("Helper")
	b := r.w.lay.body[paneLeft]
	r.press(port.Point{X: b.Min.X + 60, Y: b.Min.Y + 30}, 0)
	r.frame()
	if r.w.kside != paneLeft {
		t.Fatal("setup: the press did not give the first side the keys")
	}
	a.answer <- defAt("b.go")
	r.settle()
	if got := r.shownIn(paneLeft); got != "a.go" {
		t.Fatalf("landed over the first side's file: it shows %q (%q)", got, r.w.Message())
	}
	if got := r.shownIn(paneRight); got != "b.go" {
		t.Fatalf("the asking (second) side shows %q, want b.go (%q)", got, r.w.Message())
	}
}

// A pending open (quick open, a host's) of another file, then a press into
// the other side's text: the file that press gave the keys to is never
// replaced by the older open (the order of opens: no yank; before fix-def
// the press superseded it). The "text" case fails on editor 22756ce2 too:
// pre-existing; the tab case passes since fix-def (background).
func TestRevFixDefPendingOpenThenPressOtherSideNoYank(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(r *defRig)
	}{
		{"text", func(r *defRig) {
			b := r.w.lay.body[paneRight]
			r.press(port.Point{X: b.Min.X + 60, Y: b.Min.Y + 30}, 0)
		}},
		{"its shown tab", func(r *defRig) { r.press(r.tabPoint(paneRight, "c.go"), 0) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := twoSideRig(t)
			gd := r.g.gate(r.w.cfg.Root + "/d.go")
			if err := r.w.Open(r.h, "d.go", nil); err != nil {
				t.Fatal(err)
			}
			r.g.waitEntered(t, r.w.cfg.Root+"/d.go")
			r.frame()
			c.do(r)
			r.frame()
			if r.w.kside != paneRight {
				t.Fatal("setup: the press did not give the second side the keys")
			}
			close(gd)
			r.settle()
			if got := r.shownIn(paneRight); got != "c.go" {
				t.Fatalf("the side the person pressed into was yanked to %q (%q)", got, r.w.Message())
			}
			if got := r.shownIn(paneLeft); got != "a.go" && got != "d.go" {
				t.Fatalf("first side shows %q", got)
			}
			t.Logf("first side %q, bg %v, %q", r.shownIn(paneLeft), r.w.inBg != nil, r.w.Message())
		})
	}
}

// A pending definition, then a press on another tab of the asking side
// that is not a file (the Keys tab, a results tab): no file was shown, so
// R72 keeps it, but the person moved to that tab by a tab switch. Before
// fix-def it landed as a background tab ("ready"); now it is shown over
// the tab the person just switched to (when ignores keysMoved for a lookup).
func TestRevFixDefSwitchToNonFileTabNotYanked(t *testing.T) {
	r := newDefRig(t)
	r.w.openKeys(r.h)
	r.frame()
	if !r.w.switchTab(r.h, r.w.tabs["a.go"]) {
		t.Fatal("setup: a.go not shown again")
	}
	r.frame()
	a := r.click("Helper")
	sl := &r.w.lay.strips[paneLeft]
	var pt port.Point
	found := false
	for _, tb := range sl.tabStrip.Tabs {
		if v := sl.tabsOf[tb.Of]; v.kind == kindKeys {
			pt, found = port.Point{X: sl.tabs.Min.X + tb.Name.X + 4, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}, true
		}
	}
	if !found {
		t.Fatal("setup: no Keys tab in the strip")
	}
	r.press(pt, 0)
	r.frame()
	if v := r.w.sides[paneLeft].cur; v == nil || v.kind != kindKeys {
		t.Fatal("setup: the press did not show the Keys tab")
	}
	a.answer <- defAt("b.go")
	r.settle()
	if v := r.w.sides[paneLeft].cur; v == nil || v.kind != kindKeys {
		t.Fatalf("the Keys tab the person switched to was replaced by %q (%q)", r.shownIn(paneLeft), r.w.Message())
	}
}
