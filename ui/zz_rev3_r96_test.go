package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Promise 4 (No yank): While an input box (Find, Quick Open, Go to line, Search)
// is open — including after the person types into it — a late-landing open must
// NOT close the input box, replace the file, yank the selection, or steal focus.
// Because typing in paneInput intentionally skips w.useScreen(), toBackground
// must still protect w.inp != nil (just as it protects w.comp != nil and
// w.prompt() != nil).
func TestZZRev3R96LateOpenDoesNotYankActiveInputBox(t *testing.T) {
	files := map[string]string{
		"a.go": "line1\nline2\nline3\nline4\nline5\n",
		"b.go": "b1\nb2\nb3\n",
		"x.go": "x1\nx2\nx3\nx4\n",
	}

	t.Run("Find box open and typed into while other file loads", func(t *testing.T) {
		w, g, s := gatedWorkspace(t, files)
		s.frame()
		gx := g.gate(w.cfg.Root + "/x.go")

		if err := w.Open(s.h, "x.go", &wire.LineRange{From: 2, To: 2}); err != nil {
			t.Fatal(err)
		}
		g.waitEntered(t, w.cfg.Root+"/x.go")

		// Person opens Find and types a search query.
		if !w.Run(s.h, CmdFind) {
			t.Fatal("precondition: CmdFind did not run")
		}
		s.frame()
		s.typeText("line3")
		if w.inp == nil || w.inp.kind != inputFind {
			t.Fatal("precondition: Find box should be open")
		}

		// Late host open lands.
		close(gx)
		s.until("x.go loaded", func() bool { s.frame(); return !w.Loading() })
		s.settle()

		if w.inp == nil || w.inp.kind != inputFind {
			t.Fatalf("late-landing open for x.go closed the Find box and stole focus (shown=%q, focus=%q)", w.Summary().File, w.Focus())
		}
		if w.Summary().File != "a.go" {
			t.Fatalf("late-landing open replaced a.go with %q while Find box was open", w.Summary().File)
		}
	})

	t.Run("Quick Open box open and typed into while other file loads", func(t *testing.T) {
		w, g, s := gatedWorkspace(t, files)
		s.frame()
		gx := g.gate(w.cfg.Root + "/x.go")

		if err := w.Open(s.h, "x.go", &wire.LineRange{From: 2, To: 2}); err != nil {
			t.Fatal(err)
		}
		g.waitEntered(t, w.cfg.Root+"/x.go")

		// Person opens Quick Open and starts typing a file name.
		if !w.Run(s.h, CmdQuickOpen) {
			t.Fatal("precondition: CmdQuickOpen did not run")
		}
		s.frame()
		s.typeText("b")
		if w.inp == nil || w.inp.kind != inputOpen {
			t.Fatal("precondition: Quick Open box should be open")
		}

		// Late host open lands.
		close(gx)
		s.until("x.go loaded", func() bool { s.frame(); return !w.Loading() })
		s.settle()

		if w.inp == nil || w.inp.kind != inputOpen {
			t.Fatalf("late-landing open for x.go closed Quick Open and stole focus (shown=%q, focus=%q)", w.Summary().File, w.Focus())
		}
		if w.Summary().File != "a.go" {
			t.Fatalf("late-landing open replaced a.go with %q while Quick Open was open", w.Summary().File)
		}
	})

	t.Run("Find box open while same file late open lands", func(t *testing.T) {
		w, _, s := gatedWorkspace(t, files)
		s.frame()
		o, err := w.Want("a.go")
		if err != nil {
			t.Fatal(err)
		}
		defer o.End()

		if !w.Run(s.h, CmdFind) {
			t.Fatal("precondition: CmdFind did not run")
		}
		s.frame()
		s.typeText("line1")
		beforeA, beforeB := w.FileEditor().Selection()

		if err := o.Show(s.h, &wire.LineRange{From: 4, To: 4}); err != nil {
			t.Fatal(err)
		}
		if !o.Background() {
			t.Fatal("late same-file open while Find box is open reported Background=false")
		}
		if w.inp == nil || w.inp.kind != inputFind {
			t.Fatal("late same-file open closed the Find box")
		}
		afterA, afterB := w.FileEditor().Selection()
		if afterA != beforeA || afterB != beforeB {
			t.Fatalf("late same-file open yanked selection from (%d,%d) to (%d,%d) while Find box was open", beforeA, beforeB, afterA, afterB)
		}
	})
}

// Promise 4 (No yank): When the person is in the review pane and actively uses
// review commands (e.g. stepping/folding/marking via workspace keybindings)
// while an open is in flight, the late-landing open must not steal focus from
// the review pane.
func TestZZRev3R96LateOpenDoesNotStealFocusAfterReviewCommand(t *testing.T) {
	files := map[string]string{
		"a.go": "line1\nline2\nline3\n",
		"x.go": "x1\nx2\nx3\n",
	}
	w, g, s := gatedWorkspace(t, files)
	s.frame()

	// Put person in the review pane BEFORE the host open is asked.
	if !w.Run(s.h, CmdReviewPane) {
		t.Fatal("precondition: CmdReviewPane did not run")
	}
	s.frame()
	if f := w.Focus(); f != "review" {
		t.Fatalf("precondition: focus=%q, want review", f)
	}

	gx := g.gate(w.cfg.Root + "/x.go")
	if err := w.Open(s.h, "x.go", &wire.LineRange{From: 2, To: 2}); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/x.go")

	// Person invokes a workspace command while in the review pane (CmdReviewReload,
	// bound to ctrl-alt-L) via the key event path so w.key() handles it.
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'l', Mods: port.ModCtrl | port.ModAlt})
	s.frame()
	if !strings.Contains(w.Message(), "Reloading review") {
		t.Fatalf("precondition: CmdReviewReload did not run (msg=%q)", w.Message())
	}

	close(gx)
	s.until("x.go loaded", func() bool { s.frame(); return !w.Loading() })
	s.settle()

	if f := w.Focus(); f != "review" {
		t.Fatalf("late-landing open for x.go stole focus from review pane after review command: focus=%q, shown=%q", f, w.Summary().File)
	}
}
