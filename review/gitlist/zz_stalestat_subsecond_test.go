package gitlist

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The racy case with real sub-second times, as APFS writes them. Apple git
// 2.54 (USE_NSEC off) compares whole seconds, both when it matches a
// file's stat to its index entry and when it asks whether an entry is
// racy (file mtime second not older than the index file's mtime second).
//
// The index entry holds a.txt at S+0.1 s, size 5. a.txt is rewritten with
// the same size at S+0.5 s: the same second as its entry, so its stat
// still matches (nanoseconds are not compared), and ctime is not trusted.
// The index file was written at S+0.999999 s. Only the racy check can
// find the change, and only while the copy's mtime stays in second S.
//
// TestListRacySameInstantSameSize puts every time on a whole second, so a
// copy whose mtime moves later by less than a second, or is rounded up to
// the next second when it has a fraction, still passes it. This one fails
// for both: any later mtime crosses into S+1 here.
func TestZZStaleStatSubSecondRacy(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "config", "core.trustctime", "false")
	s := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	entry := s.Add(100 * time.Millisecond)
	rewrite := s.Add(500 * time.Millisecond)
	indexAt := s.Add(999_999 * time.Microsecond)

	a := filepath.Join(dir, "a.txt")
	write(t, dir, "a.txt", "aaaa\n")
	write(t, dir, "b.txt", "b\n")
	chtimes(t, a, entry)
	commitAll(t, dir) // written ~10 s after a.txt's mtime: the entry is not smudged
	write(t, dir, "a.txt", "zzzz\n")
	chtimes(t, a, rewrite)
	index := filepath.Join(dir, ".git", "index")
	chtimes(t, index, indexAt)

	// The setup is what it claims: the times kept their fractions, and a
	// git that ignored the racy check would trust the stale stat (b.txt,
	// untouched, is the control; a.txt's entry still matches in seconds).
	for p, want := range map[string]time.Time{a: rewrite, index: indexAt} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if !fi.ModTime().Equal(want) {
			t.Fatalf("%s: mtime %v, want %v (the file system dropped the fraction)", p, fi.ModTime(), want)
		}
	}

	_, res := list(t, dir, Options{})
	if r := rowOf(res, "a.txt"); r == nil || r.Status != Modified || len(res.Rows) != 1 {
		t.Fatalf("a.txt was rewritten with the same size in the index's second (entry %v, file %v, index %v): rows %q",
			entry.Sub(s), rewrite.Sub(s), indexAt.Sub(s), rowStatus(res))
	}
}

func chtimes(t *testing.T, p string, m time.Time) {
	t.Helper()
	if err := os.Chtimes(p, m, m); err != nil {
		t.Fatal(err)
	}
}
