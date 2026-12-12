package ui

import "testing"

// The target is a tab only in the other side, which shows another file:
// one answer lands in the asking tab's side (promise 2), never over the
// other side's shown file. fix-def's DECISIONS keep "shown there (no
// second view)", which replaces the file the other side shows.
func TestRevFixDefTargetHiddenInOtherSide(t *testing.T) {
	r := twoSideRig(t) // left a.go (keys), right c.go
	r.w.focusSide(r.h, paneRight)
	r.frame()
	if err := r.w.Open(r.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	r.until("b.go", func() bool { r.frame(); return r.shownIn(paneRight) == "b.go" })
	if !r.w.switchTab(r.h, r.w.tabs["c.go"]) {
		t.Fatal("setup: c.go not shown again")
	}
	r.frame()
	r.w.focusSide(r.h, paneLeft)
	r.frame()
	if r.shownIn(paneRight) != "c.go" || r.w.cur.path != "a.go" {
		t.Fatalf("setup: right %q, cur %q", r.shownIn(paneRight), r.w.cur.path)
	}
	a := r.click("Helper")
	a.answer <- defAt("b.go")
	r.settle()
	if got := r.shownIn(paneRight); got != "c.go" {
		t.Fatalf("the other side's shown file c.go replaced by %q (%q)", got, r.w.Message())
	}
}
