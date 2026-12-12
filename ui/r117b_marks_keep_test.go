package ui

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// R117 B (base bytes from git) keep test, written on the object reader's
// path (changeset.BaseFile) before the file tab's base came from git: a
// file tab's change marks, its base's text and its key are git's blob of
// the path at the base, the same before and after; the same after git
// repacks the loose objects it read (the gitobj repack fixture's shape,
// review/gitobj/repack_test.go); and for a root below the repository's
// top. A path the base holds no regular file at (new, a symlink, a
// submodule) has no marks.
func TestR117BFileTabMarksKeep(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) string { t.Helper(); return gitBlameExec(t, dir, nil, args...) }
	git(top, "init", "-q", "-b", "main")
	git(top, "config", "user.name", "A. Author")
	git(top, "config", "user.email", "a@example.com")
	git(top, "config", "gc.auto", "0")
	ls := strings.Join(chgLines(30, "\n"), "")
	now := strings.Replace(strings.Replace(ls, "line 3\n", "line three\n", 1), "line 20\nline 21\n", "", 1) + "added\n"
	crlf := strings.Join(chgLines(10, "\r\n"), "")
	write := func(p, s string) {
		t.Helper()
		full := filepath.Join(top, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	base := map[string]string{
		"a.go":       ls,
		"crlf.txt":   crlf,
		"bom.txt":    "\xef\xbb\xbf" + ls,
		"nul.txt":    "a\x00b\n" + ls,
		"same.go":    ls,
		"pkg/p.go":   ls,
		"pkg/日本.txt": ls,
	}
	for p, s := range base {
		write(p, s)
	}
	if err := os.Symlink("a.go", filepath.Join(top, "link.go")); err != nil {
		t.Fatal(err)
	}
	git(top, "add", "-A")
	git(top, "commit", "-q", "-m", "base")
	head := git(top, "rev-parse", "HEAD")
	disk := map[string]string{
		"a.go":       now,
		"crlf.txt":   strings.Replace(crlf, "line 4\r\n", "four\r\n", 1),
		"bom.txt":    "\xef\xbb\xbf" + now,
		"nul.txt":    "a\x00b\n" + now,
		"new.go":     ls,
		"pkg/p.go":   now,
		"pkg/日本.txt": now,
	}
	for p, s := range disk {
		write(p, s)
	}
	// link.go: a symlink in the base, a regular file now
	os.Remove(filepath.Join(top, "link.go"))
	write("link.go", now)

	want := map[string]string{
		"a.go":     "L4-L4 ^L21 L29-L29",
		"crlf.txt": "L5-L5",
		"bom.txt":  "L4-L4 ^L21 L29-L29",
		"nul.txt":  "",
		"new.go":   "",
		"same.go":  "",
		"link.go":  "",
	}
	check := func(root, round string, want map[string]string, prefix, open string) {
		t.Helper()
		l, err := OpenLoop(LoopOptions{Root: root, Base: head, StateDir: filepath.Join(t.TempDir(), "state"), Open: open, Font: testFont(), ManualAgent: true, Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		s := newSurface(t, l.W)
		w := l.W
		looks := func(round string) map[string]string {
			got := map[string]string{}
			for _, p := range slices.Sorted(maps.Keys(want)) {
				if err := w.Open(s.h, p, nil); err != nil {
					t.Fatal(err)
				}
				s.settle()
				got[p] = chgMarked(w)
				c := &w.cur.chg
				blob, inBase := gitBlobAt(t, top, head, prefix+p)
				switch {
				case !inBase || bytes.IndexByte(blob, 0) >= 0:
					if c.base != nil {
						t.Errorf("%s %s: a base held (%d bytes) for a path with no text in the base", round, p, len(c.base))
					}
				default:
					// a tab shown again keeps its marks and lets its base's
					// text go till its next diff (pollChanges): its key says
					// which blob it was
					wantBase, _ := chgText(blob)
					if (c.base != nil || c.key == "") && !bytes.Equal(c.base, wantBase) {
						t.Errorf("%s %s: base text %q, want git's blob %q", round, p, c.base, wantBase)
					}
					if oid := git(top, "rev-parse", head+":"+prefix+p); c.key != oid {
						t.Errorf("%s %s: key %q, want the blob's id %q", round, p, c.key, oid)
					}
				}
				if got[p] != want[p] {
					t.Errorf("%s %s: marks %q, want %q", round, p, got[p], want[p])
				}
			}
			return got
		}
		first := looks(round)
		// git packs the loose objects the first look read and drops them;
		// every tab reads its base again
		git(top, "repack", "-q", "-a", "-d")
		git(top, "prune-packed")
		w.chgLook++
		s.settle()
		second := looks(round + " after repack")
		for p := range first {
			if first[p] != second[p] {
				t.Errorf("%s %s: marks %q before the repack, %q after", round, p, first[p], second[p])
			}
		}
	}
	check(top, "top", want, "", "a.go")
	check(filepath.Join(top, "pkg"), "pkg root", map[string]string{"p.go": want["a.go"], "日本.txt": want["a.go"]}, "pkg/", "p.go")
}

// gitBlobAt is git's blob of path at commit, and whether the commit holds
// a regular file there.
func gitBlobAt(t *testing.T, dir, commit, path string) ([]byte, bool) {
	t.Helper()
	ent := gitBlameExec(t, dir, nil, "ls-tree", commit, "--", path)
	if !strings.HasPrefix(ent, "100644 blob ") && !strings.HasPrefix(ent, "100755 blob ") {
		return nil, false
	}
	out, err := testgit.Command(dir, "cat-file", "blob", commit+":"+path).Output()
	if err != nil {
		t.Fatal(err)
	}
	return out, true
}
