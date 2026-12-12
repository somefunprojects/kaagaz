package ui

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// Promise 1 & 4: Two different files landing in background must not lose the
// first file's line target when the person switches to its tab, and an older
// duplicate-path request landing after another file backgrounded must not
// overwrite the background target with the older request's lines.
func TestZZRev2R96BgTwoFilesKeepEachLineTarget(t *testing.T) {
	files := map[string]string{
		"a.go": "a1\na2\na3\na4\n",
		"x.go": "x1\nx2\nx3\nx4\n",
		"y.go": "y1\ny2\ny3\ny4\n",
	}

	t.Run("two different files in background keep first file target on tab switch", func(t *testing.T) {
		w, g, s := gatedWorkspace(t, files)
		gx, gy := g.gate(w.cfg.Root+"/x.go"), g.gate(w.cfg.Root+"/y.go")

		if err := w.Open(s.h, "x.go", &wire.LineRange{From: 3, To: 3}); err != nil {
			t.Fatal(err)
		}
		g.waitEntered(t, w.cfg.Root+"/x.go")
		if err := w.Open(s.h, "y.go", &wire.LineRange{From: 4, To: 4}); err != nil {
			t.Fatal(err)
		}
		g.waitEntered(t, w.cfg.Root+"/y.go")

		// Person types in a.go so both x.go and y.go land in background.
		s.typeText("keep")
		close(gx)
		s.until("x.go loaded", func() bool { s.frame(); return w.tabs["x.go"] != nil })
		close(gy)
		s.until("y.go loaded", func() bool { s.frame(); return w.tabs["y.go"] != nil })
		s.settle()

		// Person clicks x.go's tab: x.go's requested line 3 must still apply.
		if !w.switchTab(s.h, w.tabs["x.go"]) {
			t.Fatal("switchTab(x.go) returned false")
		}
		a, _ := w.FileEditor().Selection()
		line := w.tabs["x.go"].doc.Buf.Snapshot().Text().OffsetToPoint(a).Line + 1
		if line != 3 {
			t.Fatalf("switching to backgrounded x.go tab landed on line %d, want requested line 3 (lost when y.go overwrote w.inBg)", line)
		}
	})

	t.Run("older duplicate landing after another file in background must not revert to older lines", func(t *testing.T) {
		w, g, s := gatedWorkspace(t, files)
		gx, gy := g.gate(w.cfg.Root+"/x.go"), g.gate(w.cfg.Root+"/y.go")

		// 1 (oldest): off-UI Opening for x.go line 1
		o1, err := w.Want("x.go")
		if err != nil {
			t.Fatal(err)
		}
		defer o1.End()
		l1 := make(chan error, 1)
		go func() { l1 <- o1.Load(context.Background()) }()
		g.waitEntered(t, w.cfg.Root+"/x.go")

		// 2 (newer): UI Open for x.go line 4 joins the same flight
		if err := w.Open(s.h, "x.go", &wire.LineRange{From: 4, To: 4}); err != nil {
			t.Fatal(err)
		}
		// 3 (newest): UI Open for y.go line 2
		if err := w.Open(s.h, "y.go", &wire.LineRange{From: 2, To: 2}); err != nil {
			t.Fatal(err)
		}
		g.waitEntered(t, w.cfg.Root+"/y.go")

		// Person types in a.go so all three land in background.
		s.typeText("keep")

		// x.go finishes: UI Open (n=2, line 4) lands in background first.
		close(gx)
		if err := s.pumpUntil(l1); err != nil {
			t.Fatal(err)
		}
		// y.go finishes: UI Open (n=3, line 2) lands in background second.
		close(gy)
		s.until("y.go loaded", func() bool { s.frame(); return w.tabs["y.go"] != nil })

		// Now the oldest x.go request (line 1) runs Show after y.go set w.inBg.
		if err := o1.Show(s.h, &wire.LineRange{From: 1, To: 1}); err != nil {
			t.Fatal(err)
		}

		// Switching to x.go must jump to the newest x.go request's line 4, not older line 1.
		if !w.switchTab(s.h, w.tabs["x.go"]) {
			t.Fatal("switchTab(x.go) returned false")
		}
		a, _ := w.FileEditor().Selection()
		line := w.tabs["x.go"].doc.Buf.Snapshot().Text().OffsetToPoint(a).Line + 1
		if line != 4 {
			t.Fatalf("x.go jumped to line %d, want newest request's line 4 (older o1 overwrote w.inBg after y.go)", line)
		}
	})
}

// Promise 4 (No yank): Opening the comment box (before typing the first
// character) while an open is in flight must not allow the late-landing open
// to steal focus from the comment box, close it, or replace the file.
func TestZZRev2R96LateOpenDoesNotStealFocusFromCommentBox(t *testing.T) {
	files := map[string]string{
		"a.go": "line1\nline2\nline3\nline4\nline5\n",
		"x.go": "x1\nx2\nx3\nx4\n",
	}

	t.Run("other file late open while comment box open", func(t *testing.T) {
		w, g, s := gatedWorkspace(t, files)
		s.frame()
		gx := g.gate(w.cfg.Root + "/x.go")

		if err := w.Open(s.h, "x.go", &wire.LineRange{From: 2, To: 2}); err != nil {
			t.Fatal(err)
		}
		g.waitEntered(t, w.cfg.Root+"/x.go")

		// Person opens the comment box on a.go (has not typed a character yet).
		if !w.Run(s.h, CmdComment) {
			t.Fatal("precondition: CmdComment did not run")
		}
		s.frame()
		if w.comp == nil {
			t.Fatal("precondition: comment box should be open")
		}

		close(gx)
		s.until("x.go loaded", func() bool { s.frame(); return !w.Loading() })
		s.settle()

		if w.comp == nil {
			t.Fatalf("late-landing open for x.go closed the comment box and stole focus (shown=%q, focus=%q)", w.Summary().File, w.Focus())
		}
		if w.Summary().File != "a.go" {
			t.Fatalf("late-landing open replaced a.go with %q while comment box was open", w.Summary().File)
		}
	})

	t.Run("same file late open while comment box open", func(t *testing.T) {
		w, _, s := gatedWorkspace(t, files)
		s.frame()
		o, err := w.Want("a.go")
		if err != nil {
			t.Fatal(err)
		}
		defer o.End()

		if !w.Run(s.h, CmdComment) {
			t.Fatal("precondition: CmdComment did not run")
		}
		s.frame()
		if w.comp == nil {
			t.Fatal("precondition: comment box should be open")
		}
		beforeA, beforeB := w.FileEditor().Selection()

		if err := o.Show(s.h, &wire.LineRange{From: 4, To: 4}); err != nil {
			t.Fatal(err)
		}
		if !o.Background() {
			t.Fatal("late same-file open while comment box is open reported Background=false")
		}
		if w.comp == nil {
			t.Fatal("late same-file open closed the comment box and stole focus")
		}
		afterA, afterB := w.FileEditor().Selection()
		if afterA != beforeA || afterB != beforeB {
			t.Fatalf("late same-file open yanked selection from (%d,%d) to (%d,%d)", beforeA, beforeB, afterA, afterB)
		}
	})
}
