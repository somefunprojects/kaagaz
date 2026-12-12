package serve

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// An unsaved buffer over workspace.MaxFile is Dirty (revision -1: no text
// of it fed) so its index hits are Stale, but is never sent to gopls; the
// not-fed note counts only the Go-relevant ones. Off reads no buffer.
func TestLargeUnsavedFeed(t *testing.T) {
	big := snap(strings.Repeat("x", workspace.MaxFile+1))
	bufs := []ui.Unsaved{{Path: "big.go", Text: big}, {Path: "big.txt", Text: big}}
	for _, mode := range []front.Mode{front.ModeGopls, front.ModeIndex} {
		ov := &fakeOv{}
		f := &feed{bufs: func() []ui.Unsaved { return bufs }, ov: ov, root: "/w",
			mode: func() (front.Mode, uint64) { return mode, 0 }}
		d, _, notes := f.update()
		if len(d) != 2 || d["big.go"] != -1 || d["big.txt"] != -1 || len(ov.calls) != 0 {
			t.Fatalf("mode %d: dirty %v, calls %d", mode, d, len(ov.calls))
		}
		if len(notes) != 1 || notes[0] != lookup.NoteUnfed+" (1 unsaved here)" {
			t.Fatalf("mode %d: notes %q", mode, notes)
		}
	}
	ov := &fakeOv{}
	f := &feed{bufs: func() []ui.Unsaved { return bufs[1:] }, ov: ov, root: "/w"}
	if d, _, notes := f.update(); len(d) != 1 || d["big.txt"] != -1 || len(notes) != 0 || len(ov.calls) != 0 {
		t.Fatalf("txt only: dirty %v, notes %q, calls %d", d, notes, len(ov.calls))
	}
	reads := 0
	f = &feed{bufs: func() []ui.Unsaved { reads++; return bufs }, ov: ov, root: "/w",
		mode: func() (front.Mode, uint64) { return front.ModeOff, 0 }}
	if d, _, notes := f.update(); reads != 0 || len(d) != 0 || len(notes) != 0 {
		t.Fatalf("off: %d reads, dirty %v, notes %q", reads, d, notes)
	}
}

// End to end: an index search's hits in a large unsaved file are Stale, the
// result is Stale and the unsaved note counts it; the not-fed note only for Go.
func TestLargeUnsavedSearchStale(t *testing.T) {
	top := t.TempDir()
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	os.WriteFile(filepath.Join(top, "a.go"), []byte("package x\n\n// needle\n"), 0o644)
	os.WriteFile(filepath.Join(top, "a.txt"), []byte("needle\n"), 0o644)
	os.WriteFile(filepath.Join(top, "go.mod"), []byte("module example.com/x\n\ngo 1.21\n"), 0o644)
	t.Setenv("PATH", t.TempDir()) // no gopls
	t.Setenv("GOPATH", t.TempDir())
	big := snap(strings.Repeat("y", workspace.MaxFile+1))
	for _, c := range []struct {
		path  string
		unfed bool
	}{{"a.go", true}, {"a.txt", false}} {
		bufs := func() []ui.Unsaved { return []ui.Unsaved{{Path: c.path, Text: big}} }
		l, _, h, err := lookups(top, "", bufs, Options{Mode: front.ModeGopls})
		if err != nil {
			t.Fatal(err)
		}
		res, err := l.Search(context.Background(), wire.SearchRequest{Pattern: "needle"})
		h.Release()
		if err != nil || hits(res) != 2 {
			t.Fatalf("%s: search %+v %v", c.path, res, err)
		}
		for _, g := range res.Groups {
			for _, x := range g.Hits {
				if x.Stale != (x.Path == c.path) {
					t.Errorf("%s: hit %s stale %v", c.path, x.Path, x.Stale)
				}
			}
		}
		all := strings.Join(res.Notes, "|")
		if !res.Stale || !strings.Contains(all, "1 unsaved files not searched") || strings.Contains(all, lookup.NoteUnfed) != c.unfed {
			t.Errorf("%s: stale %v, notes %q", c.path, res.Stale, res.Notes)
		}
	}
}
