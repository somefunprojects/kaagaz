package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

func zzHydFileChange(path string, oldBytes, newBytes []byte) *changeset.FileChange {
	res, _ := diffcore.Diff(context.Background(), bytetext.New(oldBytes), bytetext.New(newBytes), diffcore.Options{})
	return &changeset.FileChange{
		Status:  changeset.Modified,
		OldPath: path,
		NewPath: path,
		Old:     changeset.Entry{Mode: changeset.ModeFile, Data: oldBytes, Size: int64(len(oldBytes))},
		New:     changeset.Entry{Mode: changeset.ModeFile, Data: newBytes, Size: int64(len(newBytes))},
		Changes: []changeset.Change{{
			Kind:  changeset.KindHunk,
			Path:  path,
			Hunks: res.Hunks,
		}},
	}
}

// TestZZHydR102NamesBuilderRefreshesSymlinkRetarget: when a review item's
// path is a symlink whose target changes while the review is shown, nameChange
// refreshes the resolved name off the UI goroutine on the next reload, but
// mbuf.Builder.names is never cleared in Begin() and keeps returning the old
// target path, so the composite binds the stale target and falls back to a
// read-only copy instead of showing a live excerpt of the new target.
func TestZZHydR102NamesBuilderRefreshesSymlinkRetarget(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "ws")
	if err := os.MkdirAll(filepath.Join(real, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "a.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "pkg", "t1.go"), []byte("package pkg\n\nvar target = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "pkg", "t2.go"), []byte("package pkg\n\nvar target = 2\n"), 0o644); err != nil {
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

	var rev int
	w, err := New(Config{
		Root:   real,
		Base:   "1111111111111111111111111111111111111111",
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(),
		Font:   testFont(),
		Strict: true,
		ReviewLoad: func(_ context.Context, _ string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			rev++
			newText := []byte("package pkg\n\nvar target = 1\n")
			if rev > 1 {
				newText = []byte("package pkg\n\nvar target = 2\n")
			}
			cs := &changeset.ChangeSet{
				Dir: real,
				Base: changeset.Rev{
					Spec:   "HEAD",
					ID:     "1111111111111111111111111111111111111111",
					Tree:   "1111111111111111111111111111111111111111",
					Source: changeset.SourceRepository,
				},
				Files: []*changeset.FileChange{
					zzHydFileChange("pkg/link.go", []byte("package pkg\n\nvar target = 0\n"), newText),
				},
			}
			return cs, &wsfacts.Facts{}, nil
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

	// Retarget pkg/link.go from t1.go -> t2.go and reload the review.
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
		t.Fatalf("after symlink retarget and reload, composite live excerpt paths = %q, want [\"pkg/t2.go\"]", gotPaths)
	}
}
