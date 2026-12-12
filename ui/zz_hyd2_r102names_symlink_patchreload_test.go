package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// TestZZHyd2R102NamesPatchReloadSameContentSymlinkRetarget: when a review is
// shown with a symlinked file pkg/link.go -> pkg/t1.go, and while shown the
// symlink is retargeted to pkg/t2.go whose diff bytes match t1.go, a review
// reload updates rv.names to pkg/t2.go, but PlanReload/PatchReload sees
// SameRow and unchanged docsSame on pkg/t1.go, reuses the old segment, and
// keeps Text.Path == "pkg/t1.go" instead of "pkg/t2.go".
func TestZZHyd2R102NamesPatchReloadSameContentSymlinkRetarget(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "ws")
	if err := os.MkdirAll(filepath.Join(real, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	const sameOld = "package pkg\n\nvar target = 0\n"
	const sameNew = "package pkg\n\nvar target = 1\n"
	if err := os.WriteFile(filepath.Join(real, "a.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "pkg", "t1.go"), []byte(sameNew), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "pkg", "t2.go"), []byte(sameNew), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(real, "pkg", "link.go")
	if err := os.Symlink("t1.go", link); err != nil {
		t.Skip(err)
	}

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })

	w, err := New(Config{
		Root:   real,
		Base:   "1111111111111111111111111111111111111111",
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(),
		Font:   testFont(),
		Strict: true,
		ReviewLoad: func(_ context.Context, _ string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return &changeset.ChangeSet{
				Dir: real,
				Base: changeset.Rev{
					Spec:   "HEAD",
					ID:     "1111111111111111111111111111111111111111",
					Tree:   "1111111111111111111111111111111111111111",
					Source: changeset.SourceRepository,
				},
				Files: []*changeset.FileChange{
					zzHydFileChange("pkg/link.go", []byte(sameOld), []byte(sameNew)),
				},
			}, &wsfacts.Facts{}, nil
		},
	}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	s := newSurface(t, w)
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	s.until("initial review", func() bool {
		return w.CodeView() && len(w.ReviewItems()) == 1 && !w.Busy()
	})

	// Retarget pkg/link.go -> t2.go (identical content to t1.go) and reload.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("t2.go", link); err != nil {
		t.Fatal(err)
	}
	loads := w.rv.loads
	w.loadReview()
	s.until("reloaded review", func() bool {
		return w.rv.loads > loads && !w.Busy()
	})

	snap := w.ReviewComposite()
	var gotPaths []string
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Text != nil && it.Text.Path != "" {
			gotPaths = append(gotPaths, it.Text.Path)
		}
	}
	if len(gotPaths) != 1 || gotPaths[0] != "pkg/t2.go" {
		t.Fatalf("after symlink retarget (same content) and reload, composite live excerpt paths = %q, want [\"pkg/t2.go\"]", gotPaths)
	}
}
