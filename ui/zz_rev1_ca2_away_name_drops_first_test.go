package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG 3 (Promise 3 / narrow-width name drop, ui/frame.go:2545): with two named
// warnings on the key line ([pkg/c.go: CONFLICT, a.go: SAVE WARNING]), paintHint
// checks need+w.width(named) <= own for the higher-priority away warning first
// (reserving the lower-priority item's bare width + Gap + Mark), then checks
// a.go: SAVE WARNING with need == 0. Across W=480..540 px, the away warning
// drops "pkg/c.go: " to bare "CONFLICT" while a.go keeps "a.go: SAVE WARNING",
// rendering "a.go: SAVE WARNING" right beside bare "CONFLICT" (reading as if
// a.go is in conflict while pkg/c.go is unnamed).
func TestZZRev1CA2AwayNameDropsBeforeCurrentFileName(t *testing.T) {
	w, s := revCNWorkspace(t, map[string]string{
		"a.go":       searchA,
		"b.go":       "beta one\n",
		"pkg/c.go":   "package pkg\nfunc C() {}\n",
		"other/c.go": "package other\nfunc C() {}\n",
	}, "pkg/c.go", "other/c.go", "a.go")
	tb := w.tabs["a.go"]
	tb.doc.Store = rlNotDurable{tb.doc.Store}
	rcEdit(t, tb.doc, tb.doc.Buf.Snapshot().Text().Len(), "// more\n")
	if !tb.doc.Save(false) {
		t.Fatal("premise: save did not start")
	}
	s.settle()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if st, _ := tb.doc.Status(); st == view.SaveSaved {
			break
		}
		s.frame()
	}
	cnConflict(t, w, s, "pkg/c.go")
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.cfg.Layout = LayoutFile
	w.focusSide(s.h, paneRight)

	var bad []float32
	for W := float32(440); W <= 640; W += 20 {
		w.msg = ""
		c := fcFrame(w, s.h, time.Now(), port.Point{X: W, Y: 900})
		hint := strings.Join(fcIn(c, w.lay.hint), " ")
		if strings.Contains(hint, "a.go: SAVE WARNING") && strings.Contains(hint, "CONFLICT") && !strings.Contains(hint, "pkg/c.go: CONFLICT") {
			bad = append(bad, W)
			t.Logf("W=%v: away name dropped while current file kept its name: %q", W, hint)
		}
	}
	if len(bad) > 0 {
		t.Fatalf("away warning dropped pkg/c.go: to bare CONFLICT while lower-priority a.go: SAVE WARNING kept its name at widths %v", bad)
	}
}
