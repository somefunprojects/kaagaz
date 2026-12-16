package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Ruling (hit-changed-was): a search hit whose lines were replaced or
// removed on disk says "changed · was: <old text>", never "text deleted";
// the same search run again binds it afresh (a live hit, no note), and the
// reused tab keeps what a re-run keeps (folds, the caret's excerpt).

// hcwFile is hover.go: "return 5" at 5, "x := 19" at 19, "return 20" at 20.
func hcwFile() string {
	var b strings.Builder
	for i := 1; i <= 30; i++ {
		switch i {
		case 5:
			b.WriteString("\treturn 5\n")
		case 19:
			b.WriteString("\tx := 19\n")
		case 20:
			b.WriteString("\treturn 20\n")
		default:
			b.WriteString("// line " + strconv.Itoa(i) + "\n")
		}
	}
	return b.String()
}

type hcwRig struct {
	t    *testing.T
	w    *Workspace
	s    *surface
	f    *fakeSearch
	root string
	old  string
}

// newHCW opens hover.go and runs the search "return" (hits hover.go:5 and
// :20, and more if given) into a results tab.
func newHCW(t *testing.T, more ...string) *hcwRig {
	old := hcwFile()
	w, s, f, root := newSearchRoot(t, map[string]string{"a.go": searchA, "hover.go": old})
	s.size = port.Point{X: 1100, Y: 6000} // every row in view, for the dump
	if err := w.Open(s.h, "hover.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	f.res["return"] = hits(false, false, append(more, "hover.go:5", "hover.go:20")...)
	s.searchFor("return")
	r := &hcwRig{t, w, s, f, root, old}
	r.wait("the first search shows the hit", func(d string) bool { return strings.Contains(d, "return 20") })
	return r
}

func (r *hcwRig) wait(why string, ok func(string) bool) string {
	r.t.Helper()
	var d string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		r.s.frame()
		d = r.w.MultibufferDump()
		if ok(d) {
			return d
		}
		time.Sleep(time.Millisecond)
	}
	r.t.Fatalf("%s:\n%s", why, d)
	return ""
}

// write puts now on disk as hover.go and waits for the open tab to take it.
func (r *hcwRig) write(now string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.root, "hover.go"), []byte(now), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.wait("the file tab takes in the disk", func(string) bool {
		return r.w.tabs["hover.go"].doc.Buf.Snapshot().Text().String() == now
	})
}

// noteLine is the dump's row holding "· was:", and fails if none comes.
func (r *hcwRig) noteLine(why string) string {
	r.t.Helper()
	d := r.wait(why, func(d string) bool { return strings.Contains(d, "· was:") })
	for _, l := range strings.Split(d, "\n") {
		if strings.Contains(l, "· was:") {
			return l
		}
	}
	return ""
}

func checkChangedNote(t *testing.T, l, was, d string) {
	t.Helper()
	if !strings.Contains(l, "changed · was: ") || !strings.Contains(l, was) || strings.Contains(l, "text") || strings.Contains(l, "deleted") {
		t.Fatalf("the note under the hit is %q, want \"changed · was: %s\" with neither \"text\" nor \"deleted\":\n%s", l, was, d)
	}
}

// Before any re-run: the hit line and the one before it rewritten on disk
// (the shape that makes the note) read "changed · was: return 20".
func TestHitChangedWasReplacedLinesSayChanged(t *testing.T) {
	r := newHCW(t)
	r.write(strings.Replace(r.old, "\tx := 19\n\treturn 20\n", "\tx := 23\n\treturn 24\n", 1))
	l := r.noteLine("a note under the replaced hit")
	checkChangedNote(t, l, "return 20", r.w.MultibufferDump())
}

// A hit whose lines are truly deleted from the file reads the same words
// (accepted by the ruling: one word for replaced and removed).
func TestHitChangedWasDeletedLinesSayChangedToo(t *testing.T) {
	r := newHCW(t)
	r.write(strings.Replace(r.old, "\tx := 19\n\treturn 20\n", "", 1))
	l := r.noteLine("a note under the deleted hit")
	checkChangedNote(t, l, "return 20", r.w.MultibufferDump())
}

// hcwGone deletes hover.go on disk under a search whose hits are in it
// (opened in a tab first, or held by the results alone), lets the disk
// check take it in, and gives the results' dump.
func hcwGone(t *testing.T, tab bool) string {
	old := hcwFile()
	w, s, f, root := newSearchRoot(t, map[string]string{"a.go": searchA, "hover.go": old})
	s.size = port.Point{X: 1100, Y: 6000}
	if tab {
		if err := w.Open(s.h, "hover.go", nil); err != nil {
			t.Fatal(err)
		}
		s.settle()
	}
	f.res["return"] = hits(false, false, "hover.go:5", "hover.go:20")
	s.searchFor("return")
	r := &hcwRig{t, w, s, f, root, old}
	r.wait("the search shows the hit", func(d string) bool { return strings.Contains(d, "return 20") })
	if err := os.Remove(filepath.Join(root, "hover.go")); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk("hover.go")
	r.wait("premise: hover.go's document takes in the delete", func(string) bool {
		_, why := w.tabs["hover.go"].doc.Status()
		return strings.HasPrefix(why, "deleted")
	})
	s.settle()
	return r.wait("the results repaint", func(string) bool { return true })
}

// The front's check: a file really gone under its hits never reads
// "changed · was:" (a file deleted is not a line changed), with or without
// a tab of it.
func TestHitChangedWasFileGoneNeverSaysChanged(t *testing.T) {
	for _, tab := range []bool{true, false} {
		d := hcwGone(t, tab)
		t.Logf("tab %v: the results after the delete:\n%s", tab, d)
		if strings.Contains(d, "changed · was:") {
			t.Fatalf("tab %v: a deleted file's hit says \"changed · was:\":\n%s", tab, d)
		}
	}
}
