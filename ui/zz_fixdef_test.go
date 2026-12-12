package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// fix-def attacks: one decision for a pending lookup (lookLands), the asking
// tab's identity, keys on every surface, and "a newer file shown".

const closedSay = "the definition of Helper cancelled: tab closed"

// twoSideRig is newDefRig with c.go moved to the second side and a.go, the
// first side's only tab, shown with the keys.
func twoSideRig(t *testing.T) *defRig {
	r := newDefRig(t)
	if err := r.w.Open(r.h, "c.go", nil); err != nil {
		t.Fatal(err)
	}
	r.until("c.go", func() bool { r.frame(); return r.w.cur.path == "c.go" })
	r.w.moveTab(r.h, paneRight)
	r.frame()
	r.w.focusSide(r.h, paneLeft)
	r.frame()
	if r.w.cur.path != "a.go" || !r.w.twoSides() {
		t.Fatalf("setup: cur=%q twoSides=%v", r.w.cur.path, r.w.twoSides())
	}
	return r
}

// shownIn is the file side p shows, "" none.
func (r *defRig) shownIn(p paneID) string {
	if s := r.w.sideOf(p); s != nil && s.cur != nil && s.cur.kind == kindFile {
		return s.cur.file.path
	}
	return ""
}

func (r *defRig) wantDropped(t *testing.T, say string) {
	t.Helper()
	msg := r.w.Message()
	if r.w.Summary().File == "b.go" || strings.HasPrefix(msg, "definition of") || r.w.inBg != nil {
		t.Fatalf("landed: shown %q, %q", r.w.Summary().File, msg)
	}
	if say != "" && msg != say {
		t.Fatalf("said %q, want %q", msg, say)
	}
}

// Every surface that takes a key: the key still drops the pending lookup.
func TestFixDefKeyOnEverySurfaceDrops(t *testing.T) {
	for _, c := range []struct {
		name string
		open func(r *defRig)
	}{
		{"find slot", func(r *defRig) { r.w.Run(r.h, CmdFind) }},
		{"quick open", func(r *defRig) { r.w.Run(r.h, CmdQuickOpen) }},
		{"right-click menu", func(r *defRig) {
			pt := r.point("Other")
			r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: pt, Button: port.ButtonSecondary, Clicks: 1})
			r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: pt, Button: port.ButtonSecondary})
		}},
	} {
		for _, k := range []port.Stroke{{Key: port.KeyDown}, {Key: port.KeyRune, Rune: 'x'}, {Key: port.KeyEnter}} {
			t.Run(c.name, func(t *testing.T) {
				r := newDefRig(t)
				a := r.click("Helper")
				c.open(r)
				r.frame()
				r.w.Event(r.h, k)
				r.frame()
				a.answer <- defAt("b.go")
				r.settle()
				if r.w.Summary().File == "b.go" || r.w.inBg != nil {
					t.Fatalf("landed after %v with %s open: %q", k, c.name, r.w.Message())
				}
			})
		}
	}
}

// The hand with the menu open: a wheel or a press elsewhere closes it and
// the lookup still lands; a bare modifier does not drop it either.
func TestFixDefMenuHandKeepsLookup(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(r *defRig)
	}{
		{"wheel", func(r *defRig) { r.wheel() }},
		{"press elsewhere", func(r *defRig) { r.press(r.point("Other"), 0) }},
		{"modifier alone", func(r *defRig) { r.w.Event(r.h, port.Stroke{Key: port.KeyNone, Mods: port.ModShift}) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newDefRig(t)
			a := r.click("Helper")
			pt := r.point("Other")
			r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: pt, Button: port.ButtonSecondary, Clicks: 1})
			r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: pt, Button: port.ButtonSecondary})
			r.frame()
			c.do(r)
			r.frame()
			a.answer <- defAt("b.go")
			r.settle()
			r.wantAt("b.go", "Helper")
		})
	}
}

// The asking tab closed by any means: dropped, with one line.
func TestFixDefAskerClosedDrops(t *testing.T) {
	for _, c := range []struct {
		name string
		rig  func(t *testing.T) *defRig
		do   func(r *defRig)
	}{
		{"CloseFile, only tab on its side", twoSideRig, func(r *defRig) { r.w.CloseFile(r.h, "a.go") }},
		{"CloseFile, a neighbour shown next", func(t *testing.T) *defRig {
			r := newDefRig(t)
			r.w.Open(r.h, "d.go", nil)
			r.until("d.go", func() bool { r.frame(); return r.w.cur.path == "d.go" })
			r.w.Open(r.h, "a.go", nil)
			r.until("a.go", func() bool { r.frame(); return r.w.cur.path == "a.go" })
			return r
		}, func(r *defRig) { r.w.CloseFile(r.h, "a.go") }},
		{"cmd-W", twoSideRig, func(r *defRig) { r.w.Event(r.h, port.Stroke{Key: port.KeyRune, Rune: 'w', Mods: port.ModCmd}) }},
		{"the asking view of two", func(t *testing.T) *defRig {
			r := twoSideRig(t)
			r.w.Run(r.h, CmdTabSplit) // a.go in the second side too, keys there
			r.frame()
			r.w.focusSide(r.h, paneLeft)
			r.frame()
			return r
		}, func(r *defRig) { r.w.closeView(r.h, paneLeft, r.w.sides[paneLeft].cur) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := c.rig(t)
			a := r.click("Helper")
			c.do(r)
			r.frame()
			a.answer <- defAt("b.go")
			r.settle()
			r.wantDropped(t, closedSay)
		})
	}
}

// The other view of the same file closed: the asker is still there; lands.
func TestFixDefOtherViewClosedLands(t *testing.T) {
	r := twoSideRig(t)
	r.w.Run(r.h, CmdTabSplit)
	r.frame()
	r.w.focusSide(r.h, paneLeft)
	r.frame()
	a := r.click("Helper")
	if v := r.w.sides[paneRight].cur; v.kind != kindFile || v.file.path != "a.go" {
		t.Fatalf("setup: right side shows %v", v)
	}
	r.w.closeView(r.h, paneRight, r.w.sides[paneRight].cur)
	r.frame()
	a.answer <- defAt("b.go")
	r.settle()
	r.wantAt("b.go", "Helper")
}

// A press into the other side (its text, or its shown tab) is the hand: it
// lands, in the side that asked, never over the other side's file.
func TestFixDefPressOtherSideLandsInAskersSide(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(r *defRig)
	}{
		{"text", func(r *defRig) {
			b := r.w.lay.body[paneRight]
			r.press(port.Point{X: b.Min.X + 60, Y: b.Min.Y + 30}, 0)
		}},
		{"its shown tab", func(r *defRig) {
			sl := &r.w.lay.strips[paneRight]
			for _, tb := range sl.tabStrip.Tabs {
				if v := sl.tabsOf[tb.Of]; v.kind == kindFile && v.file.path == "c.go" {
					r.press(port.Point{X: sl.tabs.Min.X + tb.Name.X + 4, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}, 0)
					return
				}
			}
			r.t.Fatal("setup: no c.go tab")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := twoSideRig(t)
			a := r.click("Helper")
			c.do(r)
			r.frame()
			if r.w.kside != paneRight {
				t.Fatalf("setup: the press did not give the second side the keys")
			}
			a.answer <- defAt("b.go")
			r.settle()
			r.wantAt("b.go", "Helper")
			if got := r.shownIn(paneRight); got != "c.go" {
				t.Fatalf("landed over the other side's file: it shows %q", got)
			}
			if got := r.shownIn(paneLeft); got != "b.go" {
				t.Fatalf("the asking side shows %q, want b.go", got)
			}
		})
	}
}

// Another file tab of the asking side clicked: a newer file shown, dropped
// with one line (R72 c; manager, fix round 2).
func TestFixDefOtherTabClickedDrops(t *testing.T) {
	r := newDefRig(t)
	r.w.Open(r.h, "d.go", nil)
	r.until("d.go", func() bool { r.frame(); return r.w.cur.path == "d.go" })
	r.w.Open(r.h, "a.go", nil)
	r.until("a.go", func() bool { r.frame(); return r.w.cur.path == "a.go" })
	a := r.click("Helper")
	sl := &r.w.lay.strips[paneLeft]
	for _, tb := range sl.tabStrip.Tabs {
		if v := sl.tabsOf[tb.Of]; v.kind == kindFile && v.file.path == "d.go" {
			r.press(port.Point{X: sl.tabs.Min.X + tb.Name.X + 4, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}, 0)
		}
	}
	r.frame()
	if r.w.cur.path != "d.go" {
		t.Fatalf("setup: d.go not shown")
	}
	a.answer <- defAt("b.go")
	r.settle()
	r.wantDropped(t, "the definition of Helper dropped: another file was shown")
}

// References with several answers go the same way: the asker closed drops
// them, the results tab is not opened.
func TestFixDefReferencesAskerClosedDrops(t *testing.T) {
	r := twoSideRig(t)
	at := strings.Index(r.w.cur.doc.Buf.Snapshot().Text().String(), "Helper") + 1
	r.w.cur.ed.SelectRange(r.h, at, at)
	r.frame()
	if !r.w.Run(r.h, CmdReferences) {
		t.Fatal("CmdReferences did not run")
	}
	r.frame()
	a := r.ask()
	r.w.CloseFile(r.h, "a.go")
	r.frame()
	a.answer <- defAt("b.go", "c.go")
	r.settle()
	if r.w.listResults() != nil {
		t.Fatalf("results opened for a closed asker: %q", r.w.Message())
	}
	if msg := r.w.Message(); msg != "the references to Helper cancelled: tab closed" {
		t.Fatalf("said %q", msg)
	}
}

// Fix round 1 (manager's ruling): the asking side switched to another tab
// by pointer or host is backgrounded; switched back before the answer, it
// lands.
func TestFixDefAskingSideSwitched(t *testing.T) {
	keysTab := func(r *defRig) *vtab {
		for _, v := range r.w.sides[paneLeft].tabs {
			if v.kind == kindKeys {
				return v
			}
		}
		r.t.Fatal("no Keys tab")
		return nil
	}
	for _, c := range []struct {
		name string
		do   func(r *defRig)
		bg   bool
	}{
		{"Keys tab by host", func(r *defRig) { r.w.openKeys(r.h) }, true},
		{"Keys tab by pointer then back to the asker", func(r *defRig) {
			r.w.switchTo(r.h, paneLeft, keysTab(r))
			r.frame()
			r.w.switchTab(r.h, r.w.tabs["a.go"])
		}, false},
		{"Keys tab by pointer", func(r *defRig) { r.w.switchTo(r.h, paneLeft, keysTab(r)) }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newDefRig(t)
			r.w.openKeys(r.h)
			r.frame()
			r.w.switchTab(r.h, r.w.tabs["a.go"])
			r.frame()
			a := r.click("Helper")
			c.do(r)
			r.frame()
			a.answer <- defAt("b.go")
			r.settle()
			if !c.bg {
				r.wantAt("b.go", "Helper")
				return
			}
			if v := r.w.sides[paneLeft].cur; v == nil || v.kind != kindKeys || r.w.inBg == nil || r.w.inBg.name != "b.go" {
				t.Fatalf("not backgrounded: left shows %v, %q", v != nil && v.kind == kindKeys, r.w.Message())
			}
			if !r.w.showBackground(r.h) {
				t.Fatal("ctrl-alt-shift-O showed nothing")
			}
			r.settle()
			if r.w.Summary().File != "b.go" || r.selected() != "Helper" {
				t.Fatalf("ctrl-alt-shift-O: %q with %q selected", r.w.Summary().File, r.selected())
			}
		})
	}
}

// A results tab of the asking side switched to by pointer: backgrounded.
func TestFixDefSwitchToResultsBackgrounds(t *testing.T) {
	r := newDefRig(t)
	a := r.click("Helper")
	a.answer <- defAt("b.go", "c.go") // two: a results tab
	r.settle()
	if r.w.listResults() == nil {
		t.Fatalf("setup: no results (%q)", r.w.Message())
	}
	res := r.w.sides[r.w.listSide()].cur
	r.w.switchTab(r.h, r.w.tabs["a.go"])
	r.w.focusSide(r.h, r.w.whereIs(r.w.fileTab(r.w.tabs["a.go"])))
	r.frame()
	side := r.w.whereIs(r.w.fileTab(r.w.tabs["a.go"]))
	if r.w.whereIs(res) != side {
		r.w.carry(res, side) // the results tab in the asking side
		r.w.switchTab(r.h, r.w.tabs["a.go"])
		r.frame()
	}
	b := r.click("Other")
	r.w.switchTo(r.h, side, res)
	r.frame()
	b.answer <- defAt("c.go")
	r.settle()
	if r.w.sides[side].cur != res || r.w.inBg == nil {
		t.Fatalf("results tab replaced or not backgrounded: %q", r.w.Message())
	}
}

// The review's tab in the asking side, switched to by pointer: backgrounded.
func TestFixDefSwitchToReviewBackgrounds(t *testing.T) {
	r := newDefRig(t)
	v := r.w.reviewTabOpen()
	if r.w.whereIs(v) != paneLeft {
		r.w.carry(v, paneLeft)
	}
	r.w.switchTab(r.h, r.w.tabs["a.go"])
	r.w.focusSide(r.h, paneLeft)
	r.frame()
	if r.w.whereIs(v) != paneLeft || r.w.cur.path != "a.go" {
		t.Fatalf("setup: review in %v, cur %q", r.w.whereIs(v), r.w.cur.path)
	}
	a := r.click("Helper")
	r.w.switchTo(r.h, paneLeft, v)
	r.frame()
	a.answer <- defAt("b.go")
	r.settle()
	if r.w.sides[paneLeft].cur != v || r.w.inBg == nil || r.w.inBg.name != "b.go" {
		t.Fatalf("review tab replaced or not backgrounded: %q", r.w.Message())
	}
}
