package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// rev11gTree is a repository with pkg/a.go open and the other names beside
// it, every file 300 lines long, in a window of size.
func rev11gTree(t *testing.T, size port.Point, names ...string) (*Workspace, *surface) {
	t.Helper()
	top := t.TempDir()
	for _, d := range []string{".git", "pkg"} {
		if err := os.Mkdir(filepath.Join(top, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	text := strings.Repeat("alpha beta gamma delta epsilon zeta eta theta iota\n", 300)
	for _, n := range append([]string{"a.go"}, names...) {
		if err := os.WriteFile(filepath.Join(top, "pkg", n), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w, _, s := newMemWorkspace(t, nil, "pkg/a.go", func(c *Config) { c.Root, c.Store = top, filestore.Local{} })
	s.c.keep = true
	s.size = size
	s.settle()
	return w, s
}

func rev11gBack(w *Workspace, s *surface) {
	w.Event(s.h, port.Stroke{Key: port.KeyLeft, Mods: port.ModCmd | port.ModAlt})
	s.settle()
}

// rev11g, R71 3, BIG: "Clicking a file opens it in this pane". A double
// click (what a file list gets from habit; the backend reports the second
// press as Clicks 2) closes the list at its first press, and the second
// press is then the workspace's: it lands on whatever the list covered. On
// a tray row it jumps to that comment and the chosen file never shows; on
// the row's × it deletes the comment; on the text it moves a selection.
func TestZZRev11gDoubleClickOnAFileLandsOnlyInTheList(t *testing.T) {
	var many []string
	for i := range 40 {
		many = append(many, "f"+string(rune('0'+i/10))+string(rune('0'+i%10))+".go")
	}
	// wide enough that the list reaches the tray's ×
	wide := append([]string{"zz_" + strings.Repeat("long_", 16) + ".go"}, many...)

	for _, c := range []struct {
		name  string
		names []string
		kill  bool
	}{{"over a tray row", many, false}, {"over a tray row's delete", wide, true}} {
		t.Run(c.name, func(t *testing.T) {
			w, s := rev11gTree(t, port.Point{X: 1100, Y: 700}, c.names...)
			w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd})
			s.settle()
			(*textRouter)(w).ReplaceText(0, 0, "why")
			w.Event(s.h, port.Stroke{Key: port.KeyEnter})
			s.settle()
			w.msg = "" // "comment added" has passed
			s.settle()
			ids, at, remove := w.TrayRows()
			if len(ids) != 1 {
				t.Fatalf("setup: %d tray rows", len(ids))
			}
			p := at[0]
			if c.kill {
				p = remove[0]
			}
			s.pressCrumb("pkg")
			d, r := w.dropdown, w.lay.dropRows
			if !in(r, p) {
				t.Fatalf("setup: the list %v does not cover the tray at %v", r, p)
			}
			row := d.rows[int((p.Y-r.Min.Y+d.scroll)/w.th.Space.NoticeRow)].name
			s.click(p, 1)
			s.settle()
			s.click(p, 2)
			s.settle()
			if f := w.Summary().File; f != "pkg/"+row {
				t.Errorf("double-clicked %q in the list, shown %q", row, f)
			}
			if n := w.Summary().Drafts; n != 1 {
				t.Errorf("double-clicking %q in the list deleted the comment under it (%q)", row, w.Message())
			}
		})
	}

	t.Run("over the text, the file landed between the presses", func(t *testing.T) {
		w, s := rev11gTree(t, port.Point{X: 1280, Y: 800}, "b.go", "c.go")
		s.pressCrumb("pkg")
		p := s.rowAt("c.go")
		p.X += 60
		s.click(p, 1)
		s.settle()
		s.click(p, 2)
		s.settle()
		if m := w.FileEditor().Selections().Main(); m.Anchor != 0 || m.Head != 0 {
			t.Errorf("the file opened with %d-%d selected by the list's double click", m.Anchor, m.Head)
		}
	})

	t.Run("over the text, before the file landed", func(t *testing.T) {
		w, s := rev11gTree(t, port.Point{X: 1280, Y: 800}, "b.go", "c.go")
		s.pressCrumb("pkg")
		p := s.rowAt("c.go")
		p.X += 60
		s.click(p, 1)
		s.click(p, 2) // no frame between: the read has not landed
		s.settle()
		rev11gBack(w, s)
		if m := w.FileEditor().Selections().Main(); m.Anchor != 0 || m.Head != 0 {
			t.Errorf("back came to %d-%d, selected by the list's double click, not to the caret that was left", m.Anchor, m.Head)
		}
	})
}
