package serve

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

type fakeOv struct {
	calls     []string
	failClose bool
}

func (o *fakeOv) Open(path string, v int64, text string) error {
	o.calls = append(o.calls, fmt.Sprintf("open %s %d %s", path, v, text))
	return nil
}

func (o *fakeOv) Close(path string) error {
	o.calls = append(o.calls, "close "+path)
	if o.failClose {
		return errors.New("refused")
	}
	return nil
}

// sync is update without the generation, for the tests that build a
// lookupwire.New on it.
func (f *feed) sync() (map[string]int64, []string) {
	d, _, notes := f.update()
	return d, notes
}

func snap(text string) *buffer.Snapshot {
	return buffer.New(rope.FromString(text), buffer.Options{}).Snapshot()
}

// The feed sends a buffer once per text however often it is asked
// (coalesced), the newer text with a newer version, and closes the
// overlay when the buffer is no longer unsaved, trying again (and saying
// so) while the close is refused; Dirty is every fed buffer,
// worktree-relative, Go or not, and one over the size limit too (not fed).
func TestFeedSync(t *testing.T) {
	var bufs []ui.Unsaved
	ov := &fakeOv{}
	f := &feed{bufs: func() []ui.Unsaved { return bufs }, ov: ov, root: "/w", sub: "sub/"}
	a1, a2 := snap("A1"), snap("A2")
	big := snap(strings.Repeat("x", workspace.MaxFile+1))
	bufs = []ui.Unsaved{{Path: "a.go", Text: a1}, {Path: "notes.md", Text: snap("x")}, {Path: "big.go", Text: big}}
	d, notes := f.sync()
	if got := slices.Sorted(maps.Keys(d)); !slices.Equal(got, []string{"sub/a.go", "sub/big.go", "sub/notes.md"}) {
		t.Fatalf("dirty %v", got)
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0], lookup.NoteUnfed) {
		t.Fatalf("notes %q", notes)
	}
	f.sync() // nothing typed since: nothing sent
	bufs = bufs[:1]
	bufs[0].Text = a2
	f.sync()
	bufs = nil // saved or closed; the front refuses the close
	ov.failClose = true
	if _, notes := f.sync(); len(notes) != 1 || !strings.Contains(notes[0], "still open in gopls") {
		t.Fatalf("refused close: notes %q", notes)
	}
	ov.failClose = false
	if _, notes := f.sync(); len(notes) != 0 {
		t.Fatalf("after the close: notes %q", notes)
	}
	f.sync()
	want := []string{"open /w/sub/a.go 1 A1", "open /w/sub/a.go 2 A2", "close /w/sub/a.go", "close /w/sub/a.go"}
	if !slices.Equal(ov.calls, want) {
		t.Fatalf("calls %q, want %q", ov.calls, want)
	}
}

// A buffer open under a symlink's name is fed, and is Dirty, under its
// target's: the name gopls and the index answer with.
func TestFeedSymlink(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "real.go"), []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.go", filepath.Join(root, "link.go")); err != nil {
		t.Fatal(err)
	}
	ov := &fakeOv{}
	f := &feed{bufs: func() []ui.Unsaved { return []ui.Unsaved{{Path: "link.go", Text: snap("B")}} }, ov: ov, root: root}
	d, _ := f.sync()
	if _, ok := d["real.go"]; !ok || len(d) != 1 || len(ov.calls) != 1 || ov.calls[0] != "open "+filepath.Join(root, "real.go")+" 1 B" {
		t.Fatalf("dirty %v, calls %q", d, ov.calls)
	}
}

const (
	feedLib = "package lib\n\nfunc WarmA() int { return 1 }\n"
	feedUse = "package lib\n\nvar Y = WarmA()\n"
)

// TestFeedRealGopls: the feed against stock gopls. An unsaved edit is
// seen by refs; closing the buffer unsaved drops it (gopls reads disk
// again); after a save, a later disk edit is seen too.
func TestFeedRealGopls(t *testing.T) {
	if testing.Short() {
		t.Skip("real gopls: not in -short")
	}
	home, _ := os.UserHomeDir()
	bin := filepath.Join(home, "go", "bin", "gopls")
	if _, err := os.Stat(bin); err != nil {
		t.Skip("gopls not installed at ~/go/bin/gopls")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put := func(name, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("go.mod", "module example.com/lib\n\ngo 1.21\n")
	put("lib.go", feedLib)
	put("use.go", feedUse)
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ctx := context.Background()
	ws, err := workspace.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: bin})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		fr.Shutdown(c)
	})
	var mu sync.Mutex
	var bufs []ui.Unsaved
	setBufs := func(u ...ui.Unsaved) { mu.Lock(); bufs = u; mu.Unlock() }
	f := &feed{bufs: func() []ui.Unsaved { mu.Lock(); defer mu.Unlock(); return bufs }, ov: fr, root: root}
	l := lookupwire.New(lookup.New(ws, fr), f.sync)
	// refs of WarmA by gopls until they are want (use.go lines), bounded:
	// gopls loads, and the index sees disk edits, in the background.
	refs := func(want string) {
		t.Helper()
		var got string
		for end := time.Now().Add(60 * time.Second); ; {
			v, err := l.Refs(ctx, wire.SymbolRequest{Name: "WarmA"})
			var lines []string
			for _, g := range v.Groups {
				for _, h := range g.Hits {
					if h.Path == "use.go" {
						lines = append(lines, fmt.Sprint(h.Line))
					}
				}
			}
			got = fmt.Sprintf("%v %s %s %q", err, v.Layer, strings.Join(lines, ","), v.Notes)
			if err == nil && v.Layer == wire.LayerGopls && strings.Join(lines, ",") == want {
				t.Logf("refs: %s", got)
				return
			}
			if time.Now().After(end) {
				t.Fatalf("refs: %s, want use.go lines %s by gopls", got, want)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	refs("3")
	edited := feedUse + "\nvar Z = WarmA()\n"
	setBufs(ui.Unsaved{Path: "use.go", Text: snap(edited)})
	refs("3,5") // the unsaved line, from the buffer
	setBufs()   // closed unsaved
	refs("3")
	setBufs(ui.Unsaved{Path: "use.go", Text: snap(edited)})
	refs("3,5")
	put("use.go", edited) // saved
	setBufs()
	refs("3,5")
	put("use.go", feedUse+"\n\nvar Z = WarmA()\n") // a later edit on disk
	refs("3,6")
}

// R67a: by name, the index's definition is a disk position; in an unsaved
// file gopls would read it in other text (here B.Close's), so the index
// answers by name instead, and says why.
func TestFeedNameDefInUnsavedFile(t *testing.T) {
	if testing.Short() {
		t.Skip("real gopls: not in -short")
	}
	_, l, setBufs, _ := revFeedRepo(t, map[string]string{
		"go.mod": "module example.com/lib\n\ngo 1.21\n", "types.go": revTypes, "use.go": revUseDisk, "other.go": revOther,
	})
	ctx := context.Background()
	req := wire.SymbolRequest{Name: "A.Close"}
	for end := time.Now().Add(60 * time.Second); ; { // gopls up, from disk
		v, err := l.Refs(ctx, req)
		if err == nil && v.Layer == wire.LayerGopls {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("disk refs: %v %+v", err, v)
		}
		time.Sleep(200 * time.Millisecond)
	}
	swapped := "package lib\n\ntype B struct{}\n\nfunc (B) Close() {}\n\ntype A struct{}\n\nfunc (A) Close() {}\n"
	setBufs(ui.Unsaved{Path: "types.go", Text: snap(swapped)})
	v, err := l.Refs(ctx, req)
	if err != nil || v.Layer != wire.LayerIndex || v.Fallback != "types.go"+lookup.NoteUnsavedDef {
		t.Fatalf("by name, defined in an unsaved file: %v layer %q hits %q fallback %q", err, v.Layer, hitsOf(v), v.Fallback)
	}
}
