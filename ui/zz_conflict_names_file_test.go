package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// A conflict in an open file that is not on the screen is said on the key
// line with that file's name (as the strip names it), never as if it were
// about the shown tab; a side on the screen carries as before, with no
// name. Helpers fcFrame and fcIn are in zz_rev3_file_carry_hidden_test.go.

// cnSetup is a workspace with a.go open (left) and results for b.go:1
// (right), each name in conflicts given a disk conflict (unsaved edits, the
// disk's bytes not text); conflicts not open are opened on the left first.
func cnSetup(t *testing.T, conflicts ...string) (*Workspace, *surface) {
	t.Helper()
	w, s, _ := newSearchIn(t, map[string]string{
		"a.go": searchA,
		"b.go": "beta one\nbeta two\n",
		"c.go": "gamma one\n",
	})
	s.size = port.Point{X: 1100, Y: 900}
	for _, name := range conflicts {
		if w.tabs[name] == nil {
			if err := w.Open(s.h, name, nil); err != nil {
				t.Fatal(err)
			}
			s.settle()
		}
	}
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	for _, name := range conflicts {
		cnConflict(t, w, s, name)
	}
	return w, s
}

// cnConflict gives the open file name a disk conflict.
func cnConflict(t *testing.T, w *Workspace, s *surface, name string) {
	t.Helper()
	{
		tb := w.tabs[name]
		bs := tb.doc.Buf.Snapshot()
		n := bs.Text().Len()
		cs, err := change.New(n, change.Replace{Start: n, End: n, Text: "unsaved\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(w.cfg.Root, name), []byte("\x00\x01\x02 binary"), 0o644); err != nil {
			t.Fatal(err)
		}
		tb.doc.CheckDisk()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			s.frame()
			if _, warn := tb.ed.Notes(); warn {
				break
			}
		}
		if notes, warn := tb.ed.Notes(); !warn || !strings.Contains(strings.Join(tb.ed.NotesAlts(), "|"), "CONFLICT") {
			t.Fatalf("premise: no conflict on %s: %q", name, notes)
		}
		// the conflict's passing note (pollTab) is said by a later frame: let it come, so
		// that cnHint's clearing of it holds
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && tb.lastNote != tb.doc.MergeNote(); time.Sleep(5 * time.Millisecond) {
			s.frame()
		}
		s.frame()
	}
}

// cnHint is the key line's words in the frame W wide, in one string, with
// no passing note.
func cnHint(w *Workspace, s *surface, W float32) string {
	w.msg = ""
	c := fcFrame(w, s.h, time.Now(), port.Point{X: W, Y: 900})
	return strings.Join(fcIn(c, w.lay.hint), "")
}

func cnCollapseW(w *Workspace) float32 { return 2*(6*w.th.Space.Side) + w.th.Space.Divider }

// A side not on the screen (one pane at a time, or a narrow split) says its
// conflict with the file's name.
func TestZZConflictNamesFileHiddenSide(t *testing.T) {
	for _, tc := range []struct {
		name   string
		layout Layout
		narrow bool
	}{{"layout_file", LayoutFile, false}, {"narrow_collapsed", LayoutSplit, true}} {
		t.Run(tc.name, func(t *testing.T) {
			w, s := cnSetup(t, "a.go")
			w.cfg.Layout = tc.layout
			w.focusSide(s.h, paneRight)
			W := float32(1100)
			if tc.narrow {
				W = cnCollapseW(w) - 1
			}
			hint := cnHint(w, s, W)
			if visible(w.lay.body[paneLeft]) {
				t.Fatalf("premise: a.go's side on the screen at W=%v", W)
			}
			if !strings.Contains(hint, "a.go: CONFLICT") {
				t.Fatalf("hidden a.go's conflict not said with its name on the key line: %q", hint)
			}
		})
	}
}

// A side on the screen says its conflict as before: in the header when it
// has room, else on the key line with no name.
func TestZZConflictNamesFileVisibleSide(t *testing.T) {
	t.Run("wide_split", func(t *testing.T) {
		w, s := cnSetup(t, "a.go")
		w.cfg.Layout = LayoutSplit
		w.focusSide(s.h, paneLeft)
		if hint := cnHint(w, s, 1800); strings.Contains(hint, "CONFLICT") || strings.Contains(hint, "a.go") {
			t.Fatalf("a shown file's header has room for its conflict, yet the key line says %q", hint)
		}
	})
	t.Run("narrow_one_pane", func(t *testing.T) {
		w, s := cnSetup(t, "a.go")
		w.cfg.Layout = LayoutSplit
		w.focusSide(s.h, paneLeft)
		for x := cnCollapseW(w) - 1; x >= minPane; x-- {
			hint := cnHint(w, s, x)
			if !visible(w.lay.body[paneLeft]) {
				t.Fatalf("premise: a.go's side not on the screen at %v", x)
			}
			head := strings.Join(fcIn(fcFrame(w, s.h, time.Now(), port.Point{X: x, Y: 900}), w.lay.head[paneLeft]), "")
			if strings.Contains(hint, "a.go") {
				t.Fatalf("width %v: a shown file's conflict is carried with no name, got %q", x, hint)
			}
			if (x-2*w.th.Space.Side)*0.55 >= w.width("CONFLICT") && !strings.Contains(hint+head, "CONFLICT") {
				t.Fatalf("width %v: a shown file's conflict said nowhere: key line %q, header %q", x, hint, head)
			}
		}
	})
}

// Two conflicted files, neither on the screen: the key line says the hidden
// side's current tab (c.go, w.cur) by its own notes and the other (a.go) by
// the away word (t3/conflict-away-2, front 2026-12-17), each once, with no count.
func TestZZConflictNamesFileTwoConflicts(t *testing.T) {
	w, s := cnSetup(t, "c.go", "a.go")
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["c.go"]))
	w.cfg.Layout = LayoutFile
	w.focusSide(s.h, paneRight)
	hint := cnHint(w, s, 1100)
	if strings.Count(hint, "CONFLICT") != 2 || !strings.Contains(hint, "c.go: CONFLICT") || !strings.Contains(hint, "a.go: CONFLICT") {
		t.Fatalf("two conflicts: want c.go's own and a.go's away word, each named once, got %q", hint)
	}
	if regexp.MustCompile(`\d|\+`).MatchString(strings.NewReplacer("c.go: CONFLICT", "", "a.go: CONFLICT", "").Replace(hint)) {
		t.Fatalf("two conflicts: no count on the key line, got %q", hint)
	}
}

// Narrow: the word stays and the name goes first; the name is never said
// without the word. Logs the width at which the name drops.
func TestZZConflictNamesFileNarrow(t *testing.T) {
	w, s := cnSetup(t, "a.go")
	w.cfg.Layout = LayoutSplit
	w.focusSide(s.h, paneRight)
	dropAt, kept, named := float32(0), 0, 0
	for x := cnCollapseW(w) - 1; x >= minPane; x-- {
		hint := cnHint(w, s, x)
		if visible(w.lay.body[paneLeft]) {
			t.Fatalf("premise: a.go's side on the screen at %v", x)
		}
		fits := (x-2*w.th.Space.Side)*0.55 >= w.width("CONFLICT")
		switch {
		case strings.Contains(hint, "a.go") && !strings.Contains(hint, "a.go: CONFLICT"):
			t.Fatalf("width %v: the name without the whole word: %q", x, hint)
		case fits && !strings.Contains(hint, "CONFLICT"):
			t.Fatalf("width %v: room for CONFLICT, yet the key line says %q", x, hint)
		case strings.Contains(hint, "a.go: CONFLICT"):
			named++
		case strings.Contains(hint, "CONFLICT") && !strings.Contains(hint, "a.go"):
			kept++
			if dropAt == 0 {
				dropAt = x + 1
			}
		}
	}
	if kept == 0 || named == 0 {
		t.Fatalf("want the name said while there is room and dropped (CONFLICT kept) after: %d widths named, %d not", named, kept)
	}
	t.Logf("the name drops below a window %v wide (test shaper: 8 per rune, Side %v)", dropAt, w.th.Space.Side)
}

// A shown results tab's carried "changed" is not pushed off the key line by
// a hidden file's named conflict: wherever both short words fit, both are
// said whole.
func TestZZConflictNamesFileResultsChanged(t *testing.T) {
	w, s := rcSearch(t) // a.go open (left), the search for "beta" shown (right): a.go and b.go held
	d := rcDoc(t, w, "b.go")
	was := rcHash(d)
	rcWrite(t, w, "b.go", "beta written by an agent\n")
	rcAsked(t, w, s, rcMoved(d, was))
	cnConflict(t, w, s, "a.go")
	w.cfg.Layout = LayoutFile // one pane at any width: the key line's room grows past both words
	w.focusSide(s.h, paneRight)
	sp := &w.th.Space
	both := w.width("CONFLICT") + w.width("changed") + 2*(sp.HeaderGap+sp.Gap+sp.Mark)
	checked := 0
	for x := float32(1100); x >= minPane; x -= 3 {
		hint := cnHint(w, s, x)
		if (x-2*sp.Side)*0.55 < both {
			continue
		}
		checked++
		head := strings.Join(fcIn(fcFrame(w, s.h, time.Now(), port.Point{X: x, Y: 900}), w.lay.head[paneRight]), "")
		if !strings.Contains(hint+head, "changed") || !strings.Contains(hint, "CONFLICT") {
			t.Fatalf("width %v: room for both words, yet the key line says %q (the header %q)", x, hint, head)
		}
	}
	if checked == 0 {
		t.Fatal("premise: no width checked")
	}
}
