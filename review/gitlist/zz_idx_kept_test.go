package gitlist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A required clean filter fails on List 1, so List 1 retries git diff with
// filter.<d>.required=false. Falling back to raw bytes on disk, git sees raw
// bytes that match the index's stored (cleaned) blob, marks the file clean in
// the private copy, and keep() caches that copy in kept. Once the filter works
// again (.git/index unchanged), List 2 reuses the poisoned copy and hides the
// modified file, whereas plain git diff reports it as modified.
func TestZZIdxKeptFilterRetryHidesModifiedFileAfterRecovery(t *testing.T) {
	dir := newRepo(t)
	flag := filepath.Join(t.TempDir(), "break-filter")
	script := filepath.Join(t.TempDir(), "shift.sh")
	body := "#!/bin/sh\nif [ -e \"" + flag + "\" ]; then exit 1; fi\ntr a-z b-za\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "config", "filter.shift.clean", script)
	git(t, dir, "config", "filter.shift.required", "true")
	write(t, dir, ".gitattributes", "a.txt filter=shift\n")
	write(t, dir, "a.txt", "aaaaa\n") // stored blob is "bbbbb\n" (same size: 6)
	write(t, dir, "b.txt", "b\n")
	commitAll(t, dir)

	// Edit a.txt on disk to "bbbbb\n":
	// - with working filter: clean("bbbbb\n") == "ccccc\n" != "bbbbb\n" (modified)
	// - with broken optional filter: raw "bbbbb\n" == "bbbbb\n" (looks clean)
	write(t, dir, "a.txt", "bbbbb\n")
	past := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(filepath.Join(dir, "a.txt"), past, past); err != nil {
		t.Fatal(err)
	}
	touchAll(t, dir, "b.txt")

	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	list(t, dir, Options{})

	// Filter recovers; .git/index was never touched.
	if err := os.Remove(flag); err != nil {
		t.Fatal(err)
	}
	_, res2 := list(t, dir, Options{})
	realDiff := strings.TrimSpace(git(t, dir, "diff", "--name-status", "HEAD", "--"))
	if r := rowOf(res2, "a.txt"); r == nil || r.Status != Modified {
		t.Fatalf("List 2 after filter recovered hid modified a.txt (real git diff=%q): rows=%q", realDiff, rowStatus(res2))
	}
}

// kept is keyed only on .git/index's sha256 and mtime, not git's filter
// configuration. When List 1 refreshes a touched file through a same-size clean
// filter and caches the clean stat in kept, and the user then changes/disables
// the filter (.git/index unchanged), List 2 reuses kept and hides the file while
// plain git diff against .git/index reports it as modified.
func TestZZIdxKeptFilterConfigChangeHidesModifiedFile(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "config", "filter.shift.clean", "tr a-z b-za")
	write(t, dir, ".gitattributes", "a.txt filter=shift\n")
	write(t, dir, "a.txt", "aaaaa\n") // stored blob is "bbbbb\n"
	commitAll(t, dir)
	time.Sleep(1100 * time.Millisecond)

	// Touch a.txt with the same bytes so List 1 refreshes its stat into kept.
	write(t, dir, "a.txt", "aaaaa\n")
	time.Sleep(1100 * time.Millisecond)
	list(t, dir, Options{})

	// Disable the clean filter; .git/index still has the pre-touch stat.
	git(t, dir, "config", "filter.shift.clean", "")
	_, res2 := list(t, dir, Options{})
	realDiff := strings.TrimSpace(git(t, dir, "diff", "--name-status", "HEAD", "--"))
	if r := rowOf(res2, "a.txt"); r == nil || r.Status != Modified {
		t.Fatalf("List 2 after filter config changed hid modified a.txt (real git diff=%q): rows=%q", realDiff, rowStatus(res2))
	}
}
