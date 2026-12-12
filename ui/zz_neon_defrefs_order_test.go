package ui

// Review attacks on def-on-def-refs (411073f49):
// 1. Re-asking via a fresh lookUp allocates a new place order number, loses
//    lookAsk.under, re-captures back via w.here(), and re-resolves askerOf.
// 2. LookDef self-check ignores external definitions (d.exts > 0).
// 3. d.onDef only strips self when len(d.hits) == 2 before mayShow, missing
//    the 1-showable-other case when another hit is not shown.

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// BIG (R72c / R96): a newer Open asked after cmd-B on a definition must drop
// the older lookup when the newer file lands. Because d.refsAt calls w.lookUp
// fresh, it mints a newer takePlace() number > open.n; w.shown(open) does not
// drop it, asRequest sets look.under to the newer file, and the older cmd-B
// yanks the screen away from the newer open.
func TestZZNeonDefRefsNewerOpenDropsOlderDef(t *testing.T) {
	r := newRefsRig(t, selfFiles())
	a := r.run(CmdDefinition, "Solo")
	gc := r.g.gate(r.w.cfg.Root + "/c.go")
	if err := r.w.Open(r.h, "c.go", nil); err != nil {
		t.Fatal(err)
	}
	r.g.waitEntered(t, r.w.cfg.Root+"/c.go")
	r.frame()
	// LookDef finishes while the newer Open("c.go") is still reading.
	a.answer <- goplsHits(soloDecl)
	b := r.askNext()
	// Now the newer Open("c.go") lands on screen; it must drop the older lookup.
	close(gc)
	r.until("c.go shown", func() bool { r.frame(); return r.w.cur.path == "c.go" })
	b.answer <- goplsHits(soloDecl, hit("b.go", 4, 2))
	r.settle()
	if r.w.cur.path != "c.go" || r.w.inBg != nil {
		t.Fatalf("older cmd-B yanked newer open c.go: cur=%q bg=%v msg=%q", r.w.cur.path, r.w.inBg != nil, r.w.Message())
	}
}

// BIG (R72 / R96): an older Open that lands while LookDef is in flight records
// itself in at1.look.under so the newer lookup still lands over it. Because
// d.refsAt creates a fresh lookAsk with under=nil, lookAway turns true and
// backgrounds the newer lookup instead of landing it.
func TestZZNeonDefRefsOlderOpenDoesNotBackgroundNewerDef(t *testing.T) {
	r := newRefsRig(t, selfFiles())
	gc := r.g.gate(r.w.cfg.Root + "/c.go")
	if err := r.w.Open(r.h, "c.go", nil); err != nil {
		t.Fatal(err)
	}
	r.g.waitEntered(t, r.w.cfg.Root+"/c.go")
	r.frame()
	// cmd-B is asked AFTER Open("c.go"), so cmd-B is the newer request.
	a := r.run(CmdDefinition, "Solo")
	// Older Open("c.go") lands while LookDef is in flight (sets at1.look.under).
	close(gc)
	r.until("c.go shown", func() bool { r.frame(); return r.w.cur.path == "c.go" })
	a.answer <- goplsHits(soloDecl)
	b := r.askNext()
	b.answer <- goplsHits(soloDecl, hit("b.go", 4, 2))
	r.settle()
	if r.w.cur.path != "b.go" || r.w.inBg != nil {
		t.Fatalf("newer cmd-B backgrounded behind older open c.go: cur=%q bg=%v msg=%q", r.w.cur.path, r.w.inBg != nil, r.w.Message())
	}
}

// BIG: when LookDef answers with self AND an external definition (d.exts > 0),
// self is not the only definition; defLanded must not silently drop the
// external definition and re-ask references.
func TestZZNeonDefRefsExternalDefNotDropped(t *testing.T) {
	r := newRefsRig(t, selfFiles())
	a := r.run(CmdDefinition, "Solo")
	a.answer <- goplsHits(soloDecl, wire.LookupHit{Path: "/outside/solo.go", Line: 9, Col: 6, External: true})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.frame()
		select {
		case <-r.asked:
			t.Fatalf("external definition dropped: re-asked %+v (msg=%q)", r.last(), r.w.Message())
		default:
		}
		if !r.w.Busy() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.settle()
	r.none()
	if msg := r.w.Message(); !strings.Contains(msg, "1 not shown: outside the workspace") {
		t.Fatalf("external definition lost: msg=%q", msg)
	}
}

// BIG: when the re-asked LookRefs returns [self, one valid other, one not-shown
// hit], there is only one other showable reference. Because d.onDef only strips
// self when len(d.hits) == 2 before mayShow, it opens a 2-hit multibuffer
// including the definition itself instead of jumping to the one other use.
func TestZZNeonDefRefsOneShowableOtherOfThreeJumps(t *testing.T) {
	files := selfFiles()
	files["c.go"] = "package a\n\nfunc Other() {}\n" // c.go:3:6 does not spell Solo
	r := newRefsRig(t, files)
	r.openTab("c.go")
	r.w.showIn(r.w.tabs["a.go"], paneLeft)
	r.frame()
	b := onSelf(t, r, false)
	b.answer <- goplsHits(soloDecl, hit("b.go", 4, 2), hit("c.go", 3, 6))
	r.settle()
	if r.w.cur.path != "b.go" || r.w.Multibuffer() != nil || !strings.HasPrefix(r.w.Message(), "1 reference to Solo: b.go:4, 1 not shown: changed") {
		t.Fatalf("want jump to b.go with 1 not shown; got cur=%q mb=%v msg=%q", r.w.cur.path, r.w.Multibuffer() != nil, r.w.Message())
	}
}

// SMALL: clicking in the other side while LookDef is in flight (R72: hand keeps
// the lookup) causes d.refsAt's fresh w.here() to record the other side as Back
// instead of the declaration that was cmd-clicked.
func TestZZNeonDefRefsBackPreservesOriginalPlace(t *testing.T) {
	r := newRefsRig(t, selfFiles())
	if err := r.w.Open(r.h, "c.go", nil); err != nil {
		t.Fatal(err)
	}
	r.until("c.go", func() bool { r.frame(); return r.w.cur.path == "c.go" })
	r.w.moveTab(r.h, paneRight)
	r.frame()
	r.w.focusSide(r.h, paneLeft)
	r.frame()
	a := r.click("Solo")
	// Hand clicks into c.go on the right side while LookDef is in flight.
	rb := r.w.lay.body[paneRight]
	r.press(port.Point{X: rb.Min.X + 60, Y: rb.Min.Y + 30}, 0)
	r.frame()
	if r.w.kside != paneRight {
		t.Fatal("setup: right side did not take focus")
	}
	a.answer <- goplsHits(soloDecl)
	b := r.askNext()
	b.answer <- goplsHits(soloDecl, hit("b.go", 4, 2))
	r.settle()
	if r.w.cur.path != "b.go" {
		t.Fatalf("setup: did not jump to b.go: cur=%q msg=%q", r.w.cur.path, r.w.Message())
	}
	if !r.w.navStep(r.h, false) || r.w.cur.path != "a.go" || r.w.kside != paneLeft {
		t.Fatalf("back went to %q on side %v; want a.go on paneLeft", r.w.cur.path, r.w.kside)
	}
}

// SMALL: when LookDef is asked in a multibuffer excerpt and the user switches
// the list side to the Keys tab (not a file) before LookDef answers, d.refsAt's
// fresh w.askerOf(ed) returns nil because s.cur is no longer kindResults;
// closing the asking results tab then fails to cancel the pending references.
func TestZZNeonDefRefsExcerptAskerClosedDrops(t *testing.T) {
	r := newRefsRig(t, selfFiles())
	r.openMb("a.go:1-7", "b.go:1-5")
	resTab := r.w.sides[paneRight].cur
	if resTab == nil || resTab.kind != kindResults {
		t.Fatalf("setup: no results tab on paneRight")
	}
	// Put a Keys tab on paneRight, then switch back to the results tab.
	r.w.openKeys(r.h)
	r.frame()
	keysTab := r.w.sides[paneRight].cur
	if keysTab == nil || keysTab.kind != kindKeys {
		t.Fatalf("setup: Keys tab not on paneRight (got %v)", keysTab)
	}
	r.w.setCur(paneRight, resTab)
	r.w.focusSide(r.h, paneRight)
	r.frame()
	// Cmd-click Solo in the excerpt.
	r.press(r.mbPoint("Solo"), port.ModCmd)
	r.frame()
	a := r.ask()
	// Switch paneRight to Keys tab by pointer while LookDef is in flight.
	r.press(r.keysTabPoint(paneRight), 0)
	r.frame()
	if r.w.sides[paneRight].cur != keysTab {
		t.Fatalf("setup: Keys tab not shown on paneRight")
	}
	a.answer <- goplsHits(soloDecl)
	b := r.askNext()
	// Now close the asking results tab before LookRefs answers.
	r.w.closeView(r.h, paneRight, resTab)
	r.frame()
	b.answer <- goplsHits(soloDecl, hit("b.go", 4, 2))
	r.settle()
	if r.w.cur.path == "b.go" || r.w.inBg != nil {
		t.Fatalf("references landed after asking excerpt tab closed: cur=%q bg=%v msg=%q", r.w.cur.path, r.w.inBg != nil, r.w.Message())
	}
}

func (r *defRig) keysTabPoint(p paneID) port.Point {
	r.t.Helper()
	sl := &r.w.lay.strips[p]
	for _, tb := range sl.tabStrip.Tabs {
		if v := sl.tabsOf[tb.Of]; v.kind == kindKeys {
			return port.Point{X: sl.tabs.Min.X + tb.Name.X + 4, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}
		}
	}
	r.t.Fatalf("no Keys tab in side %d", p)
	return port.Point{}
}
