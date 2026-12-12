package changeset

import (
	"slices"
	"testing"
	"time"
)

// git's racy rule in writtenSince: a stat of a coarse disk (a whole-second
// ctime) within its grain of t cannot show a later write in that grain, so
// it is unsure (late); a fine stat is late only at or after t.
func TestWrittenSinceRacyCoarseStamp(t *testing.T) {
	const s = int64(time.Second)
	listed := 100*s + 500_000_000 // 100.5s
	w := &walker{m: NewManifest(), first: map[string]fileStat{
		"fine-before.txt":   {present: true, mtime: listed - 1_000, ctime: listed - 1_000},
		"fine-at.txt":       {present: true, mtime: listed, ctime: listed},
		"chmod-after.txt":   {present: true, mtime: listed - s, ctime: listed + 1_000},
		"coarse-racy.txt":   {present: true, mtime: 100 * s, ctime: 100 * s},
		"coarse-old.txt":    {present: true, mtime: 90 * s, ctime: 90 * s},
		"tar-mtime-new.txt": {present: true, mtime: 100 * s, ctime: listed - 5*s + 7},
	}}
	for p := range w.first {
		w.m.Entries[p] = MEntry{Type: TypeFile}
	}
	got := w.writtenSince(listed, nil)
	want := []string{"chmod-after.txt", "coarse-racy.txt", "fine-at.txt"}
	if !slices.Equal(got, want) {
		t.Errorf("writtenSince = %q, want %q", got, want)
	}
}
