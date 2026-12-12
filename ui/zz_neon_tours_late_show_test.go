package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/wire"
)

// Promise §6: "a late Show does not take the pane (wire.ViewInfo.Background)".
// Both when no file is open yet (first file loads behind a newer open the
// person uses, so o.Show backgrounds first, yet openTour still runs and steals
// focus) and when a file is already open (Control.Show drops o before openTour
// while showTour resolves stops on a slow store), a late ShowTour steals the
// pane and returns Background: false.
func TestZZNeonToursLateShowAfterUseDoesNotTakePane(t *testing.T) {
	t.Run("no_file_open", func(t *testing.T) {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		m := newMemStore(map[string]string{})
		m.noWatch = true
		for k, v := range map[string]string{
			"a.go": "a1\na2\na3\n",
			"b.go": "b1\nb2\nb3\n",
		} {
			p := filepath.Join(root, k)
			if err := os.WriteFile(p, []byte(v), 0o644); err != nil {
				t.Fatal(err)
			}
			m.set(p, v)
		}
		g := newGateStore(m)
		book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
		w, err := NewEmpty(Config{Root: root, Store: g, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { w.Close(); book.Close() })
		s := &surface{t: t, w: w, h: &testHost{}, c: &testCanvas{}, size: port.Point{X: 1100, Y: 1400}, sidesOff: true}
		w.SetWake(func() {})
		s.frame()

		ctl := NewControl(w, wire.NewHub(nil))
		ga := g.gate(filepath.Join(root, "a.go"))
		infos, errs := make(chan wire.ViewInfo, 1), make(chan error, 1)
		go func() {
			info, err := ctl.Show(context.Background(), wire.ShowRequest{
				Kind:  wire.ShowTour,
				Title: "Late Tour",
				Tour: []wire.TourPart{
					{Lines: []string{"Answer."}},
					{Text: "Stop one.", Stop: &wire.Ref{Path: filepath.Join(root, "a.go"), Lines: &wire.LineRange{From: 1, To: 2}}},
				},
			})
			infos <- info
			errs <- err
		}()
		g.waitEntered(t, filepath.Join(root, "a.go"))

		// Meanwhile the person opens b.go and uses it.
		if err := w.Open(s.h, "b.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("b.go shown", func() bool { s.frame(); return w.Summary().File == "b.go" })
		w.FileEditor().SelectRange(s.h, 0, 1)
		w.Event(s.h, port.Stroke{Key: port.KeyRight})

		// The earlier ShowTour finishes loading a.go: it must not steal the pane.
		close(ga)
		if err := s.pumpUntil(errs); err != nil {
			t.Fatalf("ShowTour returned error %v, want ok in background", err)
		}
		info := <-infos
		s.frame()
		if !info.Background {
			t.Errorf("late ShowTour answered Background=false, want true")
		}
		if w.Focus() != "file" || w.Summary().File != "b.go" {
			t.Errorf("late ShowTour took the pane: focus=%q file=%q (want file / b.go)", w.Focus(), w.Summary().File)
		}
	})

	t.Run("file_open_slow_store", func(t *testing.T) {
		m := newMemStore(map[string]string{
			memRoot + "/a.go": "a1\na2\na3\n",
			memRoot + "/c.go": "c1\nc2\nc3\n",
		})
		m.noWatch = true
		g := newGateStore(m)
		book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
		w, err := New(Config{Root: memRoot, Remote: true, Store: g, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true}, "a.go")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { w.Close(); book.Close() })
		s := newSurface(t, w)
		s.settle()

		ctl := NewControl(w, wire.NewHub(nil))
		gc := g.gate(memRoot + "/c.go")
		infos, errs := make(chan wire.ViewInfo, 1), make(chan error, 1)
		go func() {
			info, err := ctl.Show(context.Background(), wire.ShowRequest{
				Kind:  wire.ShowTour,
				Title: "Late Remote Tour",
				Tour: []wire.TourPart{
					{Lines: []string{"Answer."}},
					{Text: "Stop one.", Stop: &wire.Ref{Path: "c.go", Lines: &wire.LineRange{From: 1, To: 2}}},
				},
			})
			infos <- info
			errs <- err
		}()
		g.waitEntered(t, memRoot+"/c.go")

		// Meanwhile the person uses a.go.
		w.FileEditor().SelectRange(s.h, 0, 1)
		w.Event(s.h, port.Stroke{Key: port.KeyRight})

		close(gc)
		if err := s.pumpUntil(errs); err != nil {
			t.Fatalf("ShowTour returned error %v, want ok in background", err)
		}
		info := <-infos
		s.frame()
		if !info.Background {
			t.Errorf("late ShowTour answered Background=false, want true")
		}
		if w.Focus() != "file" || w.Summary().File != "a.go" {
			t.Errorf("late ShowTour took the pane: focus=%q file=%q (want file / a.go)", w.Focus(), w.Summary().File)
		}
	})
}
