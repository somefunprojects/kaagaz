package changeset

import (
	"slices"
	"testing"
	"time"
)

// BIG: writtenSince (fromgit.go:674) skips TypeSymlink, even for a symlink
// replaced at/after t (fine disk) or within the 2 s racy grain of a simulated
// coarse (whole-second ctime) disk.
func TestZZRev1RestatWrittenSinceSymlinkFineAndCoarse(t *testing.T) {
	const s = int64(time.Second)
	listed := 100*s + 500_000_000 // 100.5s
	w := &walker{m: NewManifest(), first: map[string]fileStat{
		"fine-link":   {present: true, mtime: listed, ctime: listed},
		"coarse-link": {present: true, mtime: 100 * s, ctime: 100 * s},
		"old-link":    {present: true, mtime: 90 * s, ctime: 90 * s},
	}}
	for p := range w.first {
		w.m.Entries[p] = MEntry{Type: TypeSymlink}
	}
	got := w.writtenSince(listed, nil)
	want := []string{"coarse-link", "fine-link"}
	if !slices.Equal(got, want) {
		t.Errorf("writtenSince(symlinks) = %q, want %q", got, want)
	}
}
