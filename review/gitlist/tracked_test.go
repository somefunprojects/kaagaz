package gitlist

import (
	"context"
	"slices"
	"testing"
)

// Tracked: every index path, from the top, sorted, once; untracked and
// ignored files are not in it; odd names come back as their bytes.
func TestTracked(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, ".gitignore", "*.log\n")
	write(t, dir, "b dir/ä\nb.txt", "x\n")
	write(t, dir, "a.go", "package a\n")
	commitAll(t, dir)
	write(t, dir, "new.txt", "u\n")
	write(t, dir, "x.log", "i\n")
	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got, err := l.Tracked(context.Background())
	if want := []string{".gitignore", "a.go", "b dir/ä\nb.txt"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("Tracked = %q, %v; want %q", got, err, want)
	}
	l.opt.MaxOutput, l.r.maxOut = 4, 4
	if got, err := l.Tracked(context.Background()); err == nil {
		t.Fatalf("over the cap: %q, no error", got)
	}
}
