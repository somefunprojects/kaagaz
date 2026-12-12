package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// BIG (Q1 + tray): placeless(v) returns false for base comments in a hidden
// section (ui/bookview.go:216), so trayPick omits them from must and evicts
// them when 6+ newer comments exist. Because the section is hidden, the draft
// has no item in the review pane, no tray row, and no count on the row.
func TestHyd2TrayEvictsHiddenBaseComment(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	var aOld strings.Builder
	aOld.WriteString("package a\n\nfunc A() int {\n")
	for i := range 6 {
		fmt.Fprintf(&aOld, "\tr%d := %d\n", i, i)
	}
	aOld.WriteString("\treturn 0\n}\n")
	files := ScratchFiles("")
	files["a/a.go"] = aOld.String()
	files["a/a_test.go"] = "package a\n\nfunc h() int {\n\tx := 1\n\treturn x\n}\n"
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
	})
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()

	fcWrite(t, root, "a/a.go", "package a\n\nfunc A() int {\n\treturn 0\n}\n")
	fcWrite(t, root, "a/a_test.go", "package a\n\nfunc h() int {\n\treturn 1\n}\n")
	l.W.Run(s.h, CmdReviewReload)
	s.until("loaded", func() bool {
		return !l.W.Busy() && !l.W.rv.loading && !l.W.codeBuilding() && l.W.rv.shown != nil && len(l.W.rv.shown.Items) >= 2 && l.W.rv.code.doc == l.W.rv.shown
	})
	for range 3 {
		s.frame()
	}
	l.W.setFocus(s.h, paneRight)

	at, ok := l.W.CodeRemovedPoint("x := 1")
	if !ok {
		t.Fatal("premise: missing removed line in a_test.go")
	}
	d.Click(at, 1)
	d.Type("test draft")
	d.Key(port.KeyEnter, 0)
	s.frame()
	vs0 := l.Book.ListBase("")
	if len(vs0) != 1 {
		t.Fatalf("premise: expected 1 base comment, got %d", len(vs0))
	}
	testID := vs0[0].ID

	for i := range 6 {
		p, ok := l.W.CodeRemovedPoint(fmt.Sprintf("r%d := %d", i, i))
		if !ok {
			t.Fatalf("premise: missing removed line r%d", i)
		}
		d.Click(p, 1)
		d.Type(fmt.Sprintf("code draft %d", i))
		d.Key(port.KeyEnter, 0)
		s.frame()
	}

	l.W.Run(s.h, CmdHideTests)
	s.until("tests hidden", func() bool { return !l.W.codeBuilding() && l.W.rv.code.hide == l.W.rv.hide })
	s.frame()

	if _, ok := l.W.ReviewComposite().BaseHome(vs0[0].Path, vs0[0].Start); ok {
		t.Fatal("premise: base comment should not be in composite while Tests is hidden")
	}
	ids, _, _ := l.W.TrayRows()
	for _, id := range ids {
		if id == testID {
			return
		}
	}
	_, row := hsSectionRow(t, l.W, reviewdoc.SectionTests)
	t.Fatalf("draft comment on removed lines of hidden Tests section was evicted from tray (tray=%v, row=%q)", ids, row)
}

// SMALL (tray jumps): jumpToBase clears w.rv.hide for the section immediately
// and stores a single w.rv.jumpAfter ID, so jumping to a second base comment
// in the same section during a multi-frame unhide build falsely reports
// "(no longer removed)".
func TestHyd2JumpToSecondBaseCommentDuringBuild(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := ScratchFiles("")
	files["a/a.go"] = "package a\n\nfunc One() int {\n\treturn 1\n}\n"
	files["a/a_test.go"] = "package a\n\nfunc t1() int {\n\tx := 1\n\treturn x\n}\n\nfunc t2() int {\n\ty := 1\n\treturn y\n}\n"
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
	})
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	fcWrite(t, root, "a/a.go", "package a\n\nfunc One() int {\n\treturn 2\n}\n")
	fcWrite(t, root, "a/a_test.go", "package a\n\nfunc t1() int {\n\treturn 1\n}\n\nfunc t2() int {\n\treturn 1\n}\n")
	l.W.Run(s.h, CmdReviewReload)
	s.until("review loaded", func() bool {
		return !l.W.Busy() && !l.W.rv.loading && !l.W.codeBuilding() && l.W.rv.shown != nil && len(l.W.rv.shown.Items) >= 3 && l.W.rv.code.doc == l.W.rv.shown
	})
	for range 3 {
		s.frame()
	}
	l.W.setFocus(s.h, paneRight)

	for _, needle := range []string{"x := 1", "y := 1"} {
		at, ok := l.W.CodeRemovedPoint(needle)
		if !ok {
			t.Fatalf("premise: missing removed row %q", needle)
		}
		d.Click(at, 1)
		d.Type("check " + needle)
		d.Key(port.KeyEnter, 0)
		s.frame()
	}
	vs := l.Book.ListBase("")
	if len(vs) != 2 {
		t.Fatalf("premise: expected 2 base comments, got %d", len(vs))
	}

	l.W.Run(s.h, CmdHideTests)
	s.until("tests hidden", func() bool { return !l.W.codeBuilding() && l.W.rv.code.hide == l.W.rv.hide })
	s.frame()

	savedStep := codeStep
	codeStep = 64
	defer func() { codeStep = savedStep }()

	l.W.jumpToComment(s.h, vs[0].ID)
	l.W.jumpToComment(s.h, vs[1].ID)
	if strings.Contains(l.W.Message(), "no longer removed") {
		t.Fatalf("jumping to second base comment during unhide build falsely reported %q", l.W.Message())
	}
}
