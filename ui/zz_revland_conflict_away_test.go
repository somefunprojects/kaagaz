package ui

// Reviewer (rev-conflict-away-landed, on editor at ac7e8c4ac): attacks on
// the landed awayWarning (ui/frame.go) and paintHint's accounting. Failing
// tests only; helpers revCNWorkspace, cnConflict, cnHint, fcFrame, fcIn are
// the landing's.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// rlNotDurable is the local store whose saves land but are not flushed to
// the device (Result.Durable false): what a full or network volume answers.
type rlNotDurable struct{ filestore.Store }

func (s rlNotDurable) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	r, err := s.Store.Replace(ctx, name, expect, h, content, opt)
	r.Durable = false
	return r, err
}

// 1. Two sides on the screen, each with its own strip. The left shows
// x/m.go (clean, its header says "m.go"); the right's strip holds y/m.go
// (unsaved edits, a disk conflict) behind a.go. The right strip tells its
// own tabs apart only from each other, so it calls y/m.go "m.go", and the
// key line says "m.go: CONFLICT" while the file on the screen is m.go and
// is not in conflict: read as the shown file's conflict.
func TestZZRevLandCASameNameAsShownFileOtherStrip(t *testing.T) {
	w, s := revCNWorkspace(t, map[string]string{
		"a.go":   searchA,
		"x/m.go": "package x\nfunc X() {}\n",
		"y/m.go": "package y\nfunc Y() {}\n",
	}, "x/m.go", "y/m.go")
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["y/m.go"]))
	w.moveTab(s.h, paneRight)
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
	w.moveTab(s.h, paneRight)
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["x/m.go"]))
	s.settle()
	cnConflict(t, w, s, "y/m.go")
	w.cfg.Layout = LayoutSplit
	w.bottom = false
	w.split = 0.5
	w.focusSide(s.h, paneLeft)
	if v := w.fileTab(w.tabs["a.go"]); v != nil {
		w.switchTo(s.h, paneRight, v)
	}

	hint := cnHint(w, s, 1400)
	if w.lay.onePane || !visible(w.lay.body[paneLeft]) || !visible(w.lay.body[paneRight]) {
		t.Fatalf("premise: both sides on the screen: onePane=%v L=%v R=%v", w.lay.onePane, w.lay.body[paneLeft], w.lay.body[paneRight])
	}
	if cur := w.sides[paneLeft].cur; cur == nil || cur.file != w.tabs["x/m.go"] {
		t.Fatalf("premise: left shows x/m.go")
	}
	if cur := w.sides[paneRight].cur; cur == nil || cur.file == w.tabs["y/m.go"] {
		t.Fatalf("premise: right does not show y/m.go")
	}
	if !strings.Contains(hint, "CONFLICT") {
		t.Fatalf("premise: the away conflict is not on the key line: %q", hint)
	}
	if strings.Contains(hint, "m.go: CONFLICT") && !strings.Contains(hint, "y/m.go: CONFLICT") {
		t.Fatalf("the key line says %q while x/m.go, called m.go by its header, is the file on the screen and is not in conflict (the one in conflict is y/m.go)", hint)
	}
}

// 2. What the landing took away. a.go saved, but the save was not flushed
// to the device: its header says "saved (not confirmed on disk)", a
// warning (SAVE WARNING). With the Keys tab over a.go, editor said it in
// the Keys header; one pane at a time with another tab shown, editor
// carried w.cur's warning to the key line. Now the file under the Keys tab,
// and a file side not on the screen, say only a conflict or a failed save
// of unsaved text: this warning is said nowhere on the screen.
func TestZZRevLandCAHiddenSaveWarningSaidNowhere(t *testing.T) {
	setup := func(t *testing.T) (*Workspace, *surface) {
		w, s := revCNWorkspace(t, map[string]string{"a.go": searchA, "b.go": "beta one\n"})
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
		if n, warn := tb.ed.Notes(); !warn || !strings.Contains(n, "not confirmed") {
			t.Fatalf("premise: a.go's notes %q (warn %v)", n, warn)
		}
		return w, s
	}
	onScreen := func(w *Workspace, c *fcCanvas, W float32) string {
		return strings.Join(fcIn(c, port.R(0, 0, W, 900)), "|")
	}
	says := func(all string) bool {
		return strings.Contains(all, "not confirmed") || strings.Contains(all, "SAVE WARNING")
	}
	t.Run("keys_tab_over_file", func(t *testing.T) {
		w, s := setup(t)
		w.openKeys(s.h)
		s.settle()
		if !w.focusIs(kindKeys) {
			t.Fatalf("premise: Keys not shown: %v", w.Focus())
		}
		for _, W := range []float32{1400, 900} {
			w.msg = ""
			c := fcFrame(w, s.h, time.Now(), port.Point{X: W, Y: 900})
			if all := onScreen(w, c, W); !says(all) {
				t.Fatalf("W=%v: a.go's save was not confirmed on disk, and nothing on the screen says so: %q", W, all)
			}
		}
	})
	t.Run("one_pane_results_shown", func(t *testing.T) {
		w, s := setup(t)
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneRight)
		for _, W := range []float32{1400, 900} {
			w.msg = ""
			c := fcFrame(w, s.h, time.Now(), port.Point{X: W, Y: 900})
			if visible(w.lay.body[paneLeft]) {
				t.Fatalf("premise: a.go's side on the screen")
			}
			if all := onScreen(w, c, W); !says(all) {
				t.Fatalf("W=%v: a.go's save was not confirmed on disk, and nothing on the screen says so: %q", W, all)
			}
		}
	})
}

// 3. NEXT's row for the landing: "nothing on the key line is about the
// shown file unless it is". One pane, c.go shown (clean, no warning of its
// own); a.go, a background tab of the same strip, has unsaved edits in
// conflict. Where the key line is short, paintHint drops the name and keeps
// the word: a bare "CONFLICT" under c.go, read as c.go's. Logs the widths.
func TestZZRevLandCABareConflictUnderCleanShownFile(t *testing.T) {
	w, s := revCNWorkspace(t, map[string]string{"a.go": searchA, "c.go": "package c\n"}, "c.go")
	cnConflict(t, w, s, "a.go")
	w.cfg.Layout = LayoutFile
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["c.go"]))
	w.focusSide(s.h, paneLeft)
	var bare []float32
	named := 0
	for x := float32(1100); x >= minPane; x -= 2 {
		hint := cnHint(w, s, x)
		if cur := w.sides[paneLeft].cur; !visible(w.lay.body[paneLeft]) || cur == nil || cur.file != w.tabs["c.go"] {
			t.Fatalf("premise: c.go not the file on the screen at %v", x)
		}
		if n, warn := w.tabs["c.go"].ed.Notes(); warn {
			t.Fatalf("premise: c.go warns of its own: %q", n)
		}
		switch {
		case strings.Contains(hint, "a.go: CONFLICT"):
			named++
		case strings.Contains(hint, "CONFLICT"):
			bare = append(bare, x)
		}
	}
	if named == 0 {
		t.Fatal("premise: a.go's conflict named at no width")
	}
	if len(bare) > 0 {
		t.Fatalf("with clean c.go on the screen the key line says a bare CONFLICT (no file named) at %d widths, %v to %v px", len(bare), bare[len(bare)-1], bare[0])
	}
}
