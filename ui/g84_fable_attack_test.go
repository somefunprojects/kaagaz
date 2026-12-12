package ui

// Attacks on the review's classes (R84): a host's selection counts
// only once painted, in another file too; the hold after a refused key
// survives a host's Open of another file.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// The host opens another file at lines (a tab not on the screen), then the
// person's cmd-K before a frame: no box on lines never painted.
func TestG84KeyAfterHostOpenAtLinesOfAnotherFile(t *testing.T) {
	for _, painted := range []bool{false, true} {
		w, _, s := gatedWorkspace(t, rev2gFiles())
		w.Event(s.h, port.FocusEvent{Focused: true})
		s.settle()
		w.Open(s.h, "b.go", nil) // loaded: the host's Open below shows it at once
		s.settle()
		w.Open(s.h, "a.go", nil)
		s.settle()
		p := rev2gPoint(t, s, "a line 7 of a")
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
		s.settle()
		if err := w.Open(s.h, "b.go", &wire.LineRange{From: 30, To: 31}); err != nil {
			t.Fatal(err)
		}
		if painted {
			s.settle() // painted: then the host's selection counts (R84)
		}
		s.driver().Chord('K', 0)
		c := w.comp
		switch {
		case !painted && c != nil:
			t.Errorf("the screen showed a.go when cmd-K was pressed; the box is on %s %d-%d", c.tab.path, c.first, c.last)
		case painted && (c == nil || c.tab.path != "b.go" || c.first != 30):
			t.Errorf("after a frame painted the host's lines, cmd-K: box %v (%q)", c != nil, w.Message())
		}
	}
}

// After a refused comment key, the host opens another file at lines: the
// words typed next go into no file.
func TestG84HoldSurvivesHostOpenOfAnotherFile(t *testing.T) {
	w, _, s := gatedWorkspace(t, rev2gFiles())
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	w.Open(s.h, "b.go", nil)
	s.settle()
	w.Open(s.h, "a.go", nil)
	s.settle()
	end := w.cur.doc.Buf.Snapshot().Text().Len()
	w.cur.ed.SelectRange(paneHost{s.h}, end, end)
	s.settle()
	w.Run(s.h, CmdComment)
	if w.comp != nil || !strings.Contains(w.Message(), "Click a code line to comment") {
		t.Fatalf("setup: the key was not refused: %q", w.Message())
	}
	files := rev2gFiles()
	if err := w.Open(s.h, "b.go", &wire.LineRange{From: 5, To: 5}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.driver().Type("why is this new")
	for _, name := range []string{"a.go", "b.go"} {
		if d := w.DocumentOf(name); d != nil && d.Buf.Snapshot().Text().String() != files[name] {
			t.Errorf("TYPED INTO CODE: %s changed after a refused key and a host's Open", name)
		}
	}
}

// A refused comment key in the review's code view holds the keys there; a
// host's Open of the file at lines, or an agent's show-review, keeps them
// held.
func TestG84HoldInTheCodeViewSurvivesHostMoves(t *testing.T) {
	for _, move := range []string{"open", "review"} {
		l, s, _, _ := g84Loop(t, "")
		w := l.W
		if err := w.CodeGoTo(s.h, "target new"); err != nil {
			t.Fatal(err)
		}
		s.settle()
		doc := w.DocumentOf("f.txt")
		snap := doc.Buf.Snapshot()
		at := strings.Index(snap.Text().String(), "target new")
		cs, err := change.New(snap.Text().Len(), change.Replace{Start: at, End: at, Text: "agent "})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		w.Run(s.h, CmdComment) // the agent changed the caret's line since the frame: refused
		if w.comp != nil || !strings.Contains(w.Message(), "try again") {
			t.Fatalf("setup: the key was not refused: %q", w.Message())
		}
		before := doc.Buf.Snapshot().Text().String()
		switch move {
		case "open":
			if err := w.Open(s.h, "f.txt", &wire.LineRange{From: 1, To: 1}); err != nil {
				t.Fatal(err)
			}
		case "review":
			ctl := NewControl(w, wire.NewHub(nil))
			done := make(chan error, 1)
			go func() {
				_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview})
				done <- err
			}()
			for end := time.Now().Add(10 * time.Second); len(done) == 0; {
				if s.frame(); time.Now().After(end) {
					t.Fatal("the request did not end")
				}
				time.Sleep(time.Millisecond)
			}
		}
		s.settle()
		s.driver().Type("why is this new")
		if got := doc.Buf.Snapshot().Text().String(); got != before {
			t.Errorf("%s: TYPED INTO CODE after a refused key in the code view and a host's move:\n%s", move, got)
		}
	}
}
