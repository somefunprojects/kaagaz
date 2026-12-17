package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// caHidden: a.go and c.go open, the Results of b.go shown one pane at a
// time, so no file is on the screen.
func caHidden(t *testing.T, conflicts ...string) (*Workspace, *surface) {
	t.Helper()
	w, s := revCNWorkspace(t, map[string]string{"a.go": searchA, "b.go": "beta one\n", "c.go": "gamma one\n"}, "a.go", "c.go")
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	for _, name := range conflicts {
		cnConflict(t, w, s, name)
	}
	w.cfg.Layout = LayoutFile
	w.focusSide(s.h, paneRight)
	return w, s
}

// The Keys tab over a conflicted file: its words once, in the Keys header as
// before conflict-away (t3/conflict-away-2, front 2026-12-17: the current
// file's notes are its own; the away word only for another file).
func TestZZConflictAwayKeysTabSaysItOnce(t *testing.T) {
	w, s := revCNWorkspace(t, map[string]string{"a.go": searchA})
	cnConflict(t, w, s, "a.go")
	w.openKeys(s.h)
	s.settle()
	if !w.focusIs(kindKeys) {
		t.Fatalf("premise: Keys not shown: %v", w.Focus())
	}
	for _, W := range []float32{1800, 1100, 600, 400} {
		hint, c := revCNHintDraws(w, s, W)
		all := strings.Join(fcIn(c, port.R(0, 0, W, 900)), "|")
		if n := strings.Count(all, "CONFLICT") + strings.Count(all, "CHANGED ON DISK"); n > 1 {
			t.Fatalf("W=%v: the conflict said %d times: %q", W, n, all)
		}
		if head := strings.Join(fcIn(c, w.lay.head[paneLeft]), ""); W >= 600 && !strings.Contains(head, "CHANGED ON DISK") && !strings.Contains(head, "CONFLICT") {
			t.Fatalf("W=%v: a.go's conflict not in the Keys header: %q (key line %q)", W, head, hint)
		}
	}
}

// With no conflict anywhere, a carried refusal with forms takes the form
// that leaves the dotted words after it (the link's status) whole.
func TestZZConflictAwayRefusalShortFormNoConflict(t *testing.T) {
	w, s := revCNWorkspace(t, map[string]string{"a.go": searchA, "b.go": "beta one\n"}, "a.go")
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.toReview(s.h)
	s.settle()
	w.cfg.Layout = LayoutFile
	w.focusSide(s.h, paneRight)
	const link = "reconnecting since 14:05"
	w.SetLinkStatus(link)
	forms := []string{
		"3 not shown: outside the workspace — open a file inside",
		"3 not shown: outside",
		"3 not shown",
	}
	sp := &w.th.Space
	both := w.width(forms[len(forms)-1]) + w.width(link) + 2*(sp.HeaderGap+sp.Gap+sp.Mark)
	tried := 0
	for W := float32(900); W >= 200; W -= 4 {
		if W-2*sp.Side < both {
			continue
		}
		now := time.Now()
		w.msg, w.msgAt, w.msgForms = forms[0], now, forms
		draws, _ := revCNHintWithMsg(w, s, W, now)
		hint := strings.Join(draws, "|")
		if strings.Contains(hint, "CONFLICT") {
			t.Fatalf("premise: a conflict: %q", hint)
		}
		if !strings.Contains(hint, forms[len(forms)-1]) {
			continue // the header says the refusal: nothing carried at this width
		}
		tried++
		if !strings.Contains(hint, link) {
			t.Fatalf("W=%v: the refusal's form cut the link's status: %q", W, hint)
		}
	}
	if tried == 0 {
		t.Fatalf("premise: no width carried the refusal")
	}
}

// A failed save on a file not on the screen is said on the key line, named.
func TestZZConflictAwaySaveFailedNamed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	w, s := revCNWorkspace(t, map[string]string{"a.go": searchA, "b.go": "beta one\n", "sub/c.go": "gamma\n"}, "sub/c.go")
	dir := filepath.Join(w.cfg.Root, "sub")
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	d := w.tabs["sub/c.go"].doc
	rcEdit(t, d, d.Buf.Snapshot().Text().Len(), "unsaved\n")
	if !d.Save(false) {
		t.Fatal("premise: save did not start")
	}
	s.settle()
	if st, _ := d.Status(); st != view.SaveFailed {
		t.Fatalf("premise: expected SaveFailed, got %v", st)
	}
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.cfg.Layout = LayoutFile
	w.focusSide(s.h, paneRight)
	hint := cnHint(w, s, 1100)
	if visible(w.lay.body[paneLeft]) {
		t.Fatalf("premise: c.go on the screen")
	}
	if !strings.Contains(hint, "c.go: SAVE FAILED") {
		t.Fatalf("c.go's failed save not said with its name: %q", hint)
	}
}

// caEnd ends name's conflict: the disk gets text again and the person
// reloads it. No frame is painted.
func caEnd(t *testing.T, w *Workspace, s *surface, name string) {
	t.Helper()
	d := w.tabs[name].doc
	if err := os.WriteFile(filepath.Join(w.cfg.Root, name), []byte("text again\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if err := d.TryReload(); err == nil {
			break
		} else if time.Now().After(end) {
			t.Fatalf("premise: %s not reloaded: %v", name, err)
		}
	}
	for end := time.Now().Add(5 * time.Second); d.DiskConflict() || d.Busy(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("premise: %s still in conflict", name)
		}
	}
	if st, _ := d.Status(); st == view.SaveDiskChanged || st == view.SaveFailed {
		t.Fatalf("premise: %s still %v", name, st)
	}
}

// A conflict that ends while its file is away leaves the key line in the
// next frame.
func TestZZConflictAwayEndsClearsNextFrame(t *testing.T) {
	w, s := caHidden(t, "a.go")
	if hint := cnHint(w, s, 1100); !strings.Contains(hint, "a.go: CONFLICT") {
		t.Fatalf("premise: a.go's conflict not said: %q", hint)
	}
	caEnd(t, w, s, "a.go")
	if hint := cnHint(w, s, 1100); strings.Contains(hint, "CONFLICT") || strings.Contains(hint, "a.go:") {
		t.Fatalf("the ended conflict still said: %q", hint)
	}
}

// Two files away in conflict: the key line names one, the same frame after
// frame: a side's current tab before the others.
func TestZZConflictAwayFirstOfTwoStable(t *testing.T) {
	w, s := caHidden(t, "a.go")
	cnConflict(t, w, s, "c.go")
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["c.go"]))
	w.focusSide(s.h, paneRight)
	for i := range 5 {
		hint := cnHint(w, s, 1100)
		if visible(w.lay.body[paneLeft]) {
			t.Fatalf("premise: a file on the screen")
		}
		if !strings.Contains(hint, "c.go: CONFLICT") || strings.Count(hint, "a.go: CONFLICT") != 1 { // c.go (w.cur) by its own notes, a.go the away word (t3/conflict-away-2)
			t.Fatalf("frame %d: not c.go's own and a.go's away word: %q", i, hint)
		}
	}
	caEnd(t, w, s, "c.go")
	if hint := cnHint(w, s, 1100); !strings.Contains(hint, "a.go: CONFLICT") {
		t.Fatalf("c.go's ended, a.go's not said: %q", hint)
	}
}

// The cost: awayWarning per frame with 64 files open. Reported, not asserted.
func TestZZConflictAwayCost64(t *testing.T) {
	files := map[string]string{"a.go": searchA, "b.go": "beta\n"}
	for i := range 64 {
		files[fmt.Sprintf("d%d/f%02d.go", i%4, i)] = "package p\n"
	}
	w, s, _ := newSearchIn(t, files)
	s.size = port.Point{X: 1100, Y: 900}
	for i := range 64 {
		if err := w.Open(s.h, fmt.Sprintf("d%d/f%02d.go", i%4, i), nil); err != nil {
			t.Fatal(err)
		}
	}
	s.settle()
	s.frame()
	run := func(name string) {
		r := testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				w.awayWarning()
			}
		})
		t.Logf("%s: %v ns/op, %d allocs/op (tabs %d)", name, r.NsPerOp(), r.AllocsPerOp(), len(w.strip()))
	}
	run("none in conflict")
	cnConflict(t, w, s, "d3/f63.go")
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
	s.frame()
	if k := w.awayWarning(); k.Text == "" {
		t.Fatalf("premise: no away warning")
	}
	run("last tab in conflict")
}
