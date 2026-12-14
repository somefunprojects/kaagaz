package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// A late Show of the file in front, lines asked, the file with unsaved
// edits: the whole Note is "not moved to line N: screen in use; " then
// exactly what unsavedLines says for that tab and range (built here by
// calling it, not retyped), Background false, Lines nil.
func TestKeptNoteCarriesUnsavedNoteWhole(t *testing.T) {
	cases := []struct {
		name  string
		lines wire.LineRange
		edit  func(t *testing.T, w *Workspace, s *surface)
	}{
		{"unsaved_in_range", wire.LineRange{From: 30, To: 35}, func(t *testing.T, w *Workspace, s *surface) {
			s.typeText("// unsaved edit\n")
		}},
		{"buffer_shorter_than_asked", wire.LineRange{From: 30, To: 30}, func(t *testing.T, w *Workspace, s *surface) {
			d := w.tabs["a.go"].doc
			snap := d.Buf.Snapshot()
			n := snap.Text().Len()
			cs, err := change.New(n, change.Replace{Start: 0, End: n, Text: strings.TrimSuffix(keptLines(10), "\n")})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
			if d.Buf.Snapshot().Text().LineCount() != 10 {
				t.Fatalf("precondition: %d lines, want 10", d.Buf.Snapshot().Text().LineCount())
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, _, s := gatedWorkspace(t, map[string]string{"a.go": keptLines(40), "b.go": keptLines(10)})
			s.settle()
			ctl := NewControl(w, wire.NewHub(nil))
			tc.edit(t, w, s)
			s.frame()
			if !w.tabs["a.go"].doc.Modified() {
				t.Fatal("precondition: a.go has no unsaved edits")
			}
			order, used := w.askedOrder(), w.used.Load()
			asked := tc.lines
			infos, errs := showAsync(ctl, "a.go", &asked)
			keptWaitAsked(t, w, order)
			w.Event(s.h, port.Stroke{Key: port.KeyRight})
			if w.used.Load() == used {
				t.Fatal("precondition: KeyRight did not mark the screen in use")
			}
			if err := s.pumpUntil(errs); err != nil {
				t.Fatal(err)
			}
			info := <-infos
			s.settle()
			f := unsavedLines(w.tabs["a.go"], &tc.lines)
			if f == nil {
				t.Fatal("precondition: unsavedLines says nothing for the asked lines")
			}
			want := "not moved to line 30: screen in use; " + f[0]
			if info.Note != want || info.Background || info.Lines != nil {
				t.Fatalf("Note %q Background %v Lines %v; want Note %q, Background false, Lines nil", info.Note, info.Background, info.Lines, want)
			}
		})
	}
}
