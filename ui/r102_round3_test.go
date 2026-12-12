package ui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// TestR102UIMarkSlotReuse: the mark's map-free slot is taken by another
// goroutine once its holder leaves, while a goroutine in the map stays
// marked (enterUI's slot, review round 2's cost fix).
func TestR102UIMarkSlotReuse(t *testing.T) {
	w := &Workspace{}
	x, h, y := newR102On(t), newR102On(t), newR102On(t)
	on := func(o *r102On) (ui bool) { o.run(func() { ui = w.onUI() }); return ui }
	var leaveX, leaveH, leaveY func()
	x.run(func() { leaveX = w.enterUI() }) // the slot
	h.run(func() { leaveH = w.enterUI() }) // the map
	x.run(leaveX)
	y.run(func() { leaveY = w.enterUI() }) // the slot again
	if on(x) || !on(h) || !on(y) {
		t.Fatalf("X %v (want false), H %v, Y %v (want true)", on(x), on(h), on(y))
	}
	h.run(func() { // H nests while in the map
		inner := w.enterUI()
		inner()
		if !w.onUI() {
			t.Error("H's inner leave ended its outer mark")
		}
	})
	y.run(leaveY)
	if on(y) || !on(h) {
		t.Fatalf("after Y left: Y %v, H %v", on(y), on(h))
	}
	h.run(leaveH)
	if on(x) || on(h) || on(y) {
		t.Fatalf("after all left: X %v, H %v, Y %v", on(x), on(h), on(y))
	}
	if n := testing.AllocsPerRun(100, func() { w.enterUI()() }); n != 0 {
		t.Fatalf("enterUI in the slot allocates %.0f times", n)
	}
}

// r102SameBytesRig is a workspace whose review shows one change, spelled
// spelling, of a file on disk at disk (the change set is fixed: the item's
// spelling never changes, only what it names).
func r102SameBytesRig(t *testing.T, real, spelling, disk string) *Workspace {
	t.Helper()
	const oldText, newText = "package pkg\n\nvar v = 0\n", "package pkg\n\nvar v = 1\n"
	if disk != "" {
		if err := os.MkdirAll(filepath.Join(real, "pkg"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(real, "a.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(real, filepath.FromSlash(disk)), []byte(newText), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	const base = "1111111111111111111111111111111111111111"
	w, err := New(Config{
		Root: real, Base: base, Book: book, Marks: reviewdoc.NewMemStore(), Port: fake.New(), Font: testFont(), Strict: true,
		ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return &changeset.ChangeSet{
				Dir:   real,
				Base:  changeset.Rev{Spec: "HEAD", ID: base, Tree: base, Source: changeset.SourceRepository},
				Files: []*changeset.FileChange{zzHydFileChange(spelling, []byte(oldText), []byte(newText))},
			}, &wsfacts.Facts{}, nil
		},
	}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	return w
}

func r102LivePaths(w *Workspace) []string {
	snap := w.ReviewComposite()
	var out []string
	for i := 0; i < snap.Len(); i++ {
		if it := snap.Item(i); it.Text != nil && it.Text.Path != "" {
			out = append(out, it.Text.Path)
		}
	}
	return out
}

// TestR102ReloadAfterSameBytesRenameNamesTheNewFile: the file a review's
// item names changes between two loads with the same bytes (a re-case, a
// rename to the other Unicode normal form): the reload's patch shows what
// a full build of the new load shows (a fresh workspace's), not the
// segment of the old name (review round 2's symlink case, the class).
func TestR102ReloadAfterSameBytesRenameNamesTheNewFile(t *testing.T) {
	for _, tc := range []struct{ name, spelling, from, to string }{
		{"re-case", "pkg/Foo.go", "pkg/Foo.go", "pkg/foo.go"},
		{"NFC to NFD", "pkg/été.go", "pkg/été.go", "pkg/été.go"},
		{"NFD to NFC", "pkg/été.go", "pkg/été.go", "pkg/été.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			real := filepath.Join(t.TempDir(), "ws")
			w := r102SameBytesRig(t, real, tc.spelling, tc.from)
			s := newSurface(t, w)
			w.Event(s.h, port.FocusEvent{Focused: true})
			s.settle()
			s.until("the review", func() bool { return w.CodeView() && len(w.ReviewItems()) == 1 && !w.Busy() })
			before := r102LivePaths(w)
			if err := os.Rename(filepath.Join(real, filepath.FromSlash(tc.from)), filepath.Join(real, filepath.FromSlash(tc.to))); err != nil {
				t.Fatal(err)
			}
			loads := w.rv.loads
			w.loadReview()
			s.until("the reload", func() bool { return w.rv.loads > loads && !w.Busy() })
			got := r102LivePaths(w)

			fresh := r102SameBytesRig(t, real, tc.spelling, "") // the same disk, built whole
			fs := newSurface(t, fresh)
			fresh.Event(fs.h, port.FocusEvent{Focused: true})
			fs.settle()
			fs.until("the fresh review", func() bool { return fresh.CodeView() && len(fresh.ReviewItems()) == 1 && !fresh.Busy() })
			want := r102LivePaths(fresh)
			if slices.Equal(before, want) {
				t.Skipf("premise: the file system names %q the same before and after (%q)", tc.from, want)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("after a same-bytes rename %+q -> %+q and a reload, live excerpts name %+q; a full build names %+q (before: %+q)", tc.from, tc.to, got, want, before)
			}
		})
	}
}

// TestR102OlderBuildNamesByItsOwnLoadWhenLoadsDisagree: a build of load L1
// goes on after L2 lands (R103 Stage 0 part 3), and the two loads name one
// spelling differently: pkg/link.go is real.go's in L1 and other.go's in L2
// (the link retargeted between them). The rest of L1's build binds its rows
// by L1's names (codeView.namedBy), not the shown load's: while it builds,
// the review never holds or reads other.go; once it ends and L2 is patched
// in, the link's excerpt is other.go's. Without namedBy the builder asked the
// shown load (L2) and bound L1's rows to other.go.
func TestR102OlderBuildNamesByItsOwnLoadWhenLoadsDisagree(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "ws")
	files := map[string]string{"a.go": "package main\n\nfunc main() {}\n", "pkg/real.go": "package pkg\n\nvar r = 1\n", "pkg/other.go": "package pkg\n\nvar o = 1\n"}
	var before []string // files the build reaches before the link's row
	for i := range 24 {
		p := "pkg/a" + string(rune('a'+i)) + ".go"
		files[p] = "package pkg\n\nvar v = 1\n"
		before = append(before, p)
	}
	for name, text := range files {
		p := filepath.Join(real, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(real, "pkg", "link.go")
	if err := os.Symlink("real.go", link); err != nil {
		t.Skip(err)
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	var phase atomic.Int32
	load := func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
		var fs []*changeset.FileChange
		if phase.Load() >= 1 {
			for _, p := range before {
				fs = append(fs, zzHydFileChange(p, []byte("package pkg\n\nvar v = 0\n"), []byte(files[p])))
			}
			target := files["pkg/real.go"]
			if phase.Load() == 2 {
				target = files["pkg/other.go"]
			}
			fs = append(fs, zzHydFileChange("pkg/link.go", []byte("package pkg\n\nvar x = 0\n"), []byte(target)))
		}
		id := "1111111111111111111111111111111111111111"
		return &changeset.ChangeSet{Dir: real, Base: changeset.Rev{Spec: "HEAD", ID: id, Tree: id, Source: changeset.SourceRepository}, Files: fs}, &wsfacts.Facts{}, nil
	}
	w, err := New(Config{Root: real, Base: "1111111111111111111111111111111111111111", Book: book, Marks: reviewdoc.NewMemStore(),
		Port: fake.New(), Font: testFont(), Strict: true, ReviewLoad: load}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := newSurface(t, w)
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	wasStep := codeStep
	codeStep = 60 // a build of many frames
	defer func() { codeStep = wasStep }()
	waitLoad := func() {
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			w.mu.Lock()
			ready := w.rvRes != nil
			w.mu.Unlock()
			if ready {
				return
			}
			if time.Now().After(end) {
				t.Fatal("the load never came")
			}
		}
	}
	phase.Store(1)
	w.loadReview()
	waitLoad()
	s.frame() // takes L1, begins its build
	if !w.codeBuilding() {
		t.Fatal("premise: L1's build ended in one frame")
	}
	d1 := w.rv.code.doc
	holds := func(name string) bool { // open, held, or its read asked
		b := w.rv.code.bufs
		return w.tabs[name] != nil || b.held[name] || b.waiting[name]
	}
	// into its rows' pass first: a build there goes on to its end whatever
	// is shown meanwhile (before it, a patch of a newer document drops it:
	// Source.Step's stale)
	for done, _, _ := w.rv.code.src.Progress(); done < 2; done, _, _ = w.rv.code.src.Progress() {
		if !w.codeBuilding() || w.rv.code.doc != d1 {
			t.Fatal("premise: L1's build ended before its rows' pass")
		}
		s.frame()
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other.go", link); err != nil {
		t.Fatal(err)
	}
	phase.Store(2)
	w.loadReview()
	waitLoad()
	sawAll := false // L1's rows all built after L2 landed (but the first two files')
	frames := 0
	d0, t0, _ := w.rv.code.src.Progress()
	for end := time.Now().Add(20 * time.Second); w.codeBuilding() && w.rv.code.doc == d1; {
		if time.Now().After(end) {
			t.Fatal("L1's build never ended")
		}
		s.frame()
		frames++
		if !w.codeBuilding() || w.rv.code.doc != d1 {
			break // ended, and L2 patched in, in this frame
		}
		if w.rv.shown == d1 {
			t.Fatal("premise: L2 is not the document shown while L1 builds")
		}
		if holds("pkg/other.go") {
			t.Fatal("L1's build bound pkg/link.go's row to other.go: the shown load's name, not its own")
		}
		if done, total, _ := w.rv.code.src.Progress(); total > 0 && done == total {
			sawAll = true
		}
	}
	if !sawAll || d0 > 2 {
		t.Fatalf("premise: L1's rows were not built after L2 landed (at L2 %d/%d; %d frames; all built while L1's: %v)", d0, t0, frames, sawAll)
	}
	s.settle()
	for end := time.Now().Add(5 * time.Second); !slices.Contains(r102LivePaths(w), "pkg/other.go") && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		s.frame() // a patch's file read lands in a later frame
	}
	if got := r102LivePaths(w); !slices.Contains(got, "pkg/other.go") || slices.Contains(got, "pkg/real.go") {
		t.Fatalf("after L2 is patched in, live excerpts name %q: want pkg/other.go for the link, not pkg/real.go (busy %v, %q)", got, w.Busy(), w.Message())
	}
}
