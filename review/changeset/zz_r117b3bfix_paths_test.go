package changeset_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// R117 B 3b fix review, open question 1, through the load: a plain mv of
// files with odd names (git's hash-object on stdin, C-quoted), into an
// untracked folder, with CR bytes (so git is asked, not Go), pairs exactly.
func TestZZR117b3bFixOddNamesMovedPairExactly(t *testing.T) {
	names := []string{`"q`, `-x`, `:a`, `*`, `[b]`, `back\slash`, `x\"`}
	f := newWalkFix(t)
	f.write("keep.txt", "k\n")
	for i, n := range names {
		f.write("old/"+n, fmt.Sprintf("odd %d\r\nsecond line\r\n", i))
	}
	f.commit()
	var want []string
	for _, n := range names {
		f.move("old/"+n, "new/"+n)
		want = append(want, fmt.Sprintf("renamed old/%s -> new/%s 100%%", n, n))
	}
	cs := f.load()
	wantRows(t, cs, want...)
}

// An unreadable folder keeps a row (git's stderr warning is read for it),
// whatever its name: one holding "': " or a newline is named in git's
// warning raw (core.quotepath=off), and must not be dropped silently.
func TestZZR117b3bFixUnreadableOddFolderIsARow(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	for _, name := range []string{"lo': ck", "lo\nck"} {
		t.Run(strings.ReplaceAll(name, "\n", "NL"), func(t *testing.T) {
			f := newWalkFix(t)
			f.write("a.txt", "a\n")
			f.commit()
			f.write("u/ok.txt", "ok\n")
			f.write("u/"+name+"/secret.txt", "s\n")
			if err := os.Chmod(f.abs("u/"+name), 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(f.abs("u/"+name), 0o755) })
			cs := f.load()
			for _, fc := range cs.Files {
				if strings.HasPrefix(fc.Path(), "u/"+name) {
					return
				}
			}
			t.Errorf("u/%q/ is no row: %q (warnings %q)", name, rows(cs), cs.Warnings)
		})
	}
}
