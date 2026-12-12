package changeset_test

import (
	"runtime"
	"strings"
	"testing"
)

// R117 B hiding #5 re-check (attack 2): a real repository in a folder
// git ignores is no row. On macOS git precomposes the names it reads from
// disk (core.precomposeunicode), so an ignore rule "é/" written NFC ignores
// a folder whose name is stored decomposed (e + U+0301); git status says
// "!!". The candidate's name comes from the disk listing (decomposed) and
// goes to check-ignore on stdin, which git does not precompose: no match,
// and the repository becomes a stray untickable row that blocks Done.
func TestZZR117bHiding3DecomposedIgnoredRepoIsNoRow(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("core.precomposeunicode is a macOS behaviour")
	}
	f := newWalkFix(t)
	f.write(".gitignore", "é/\n")
	f.write("a.txt", "a\n")
	f.commit()
	nfd := "h/é/r"
	f.write(nfd+"/x.txt", "x\n")
	f.git("init", "-q", f.abs(nfd))
	if st := f.git("status", "--porcelain", "--ignored"); !strings.Contains(st, "!! ") {
		t.Fatalf("premise: git does not ignore the folder: %q", st)
	}
	cs := f.load()
	for _, p := range []string{nfd + "/.git/", "h/é/r/.git/"} {
		if fileAt(cs, p) != nil {
			t.Fatalf("a repository git ignores is a row at %q: %q", p, rows(cs))
		}
	}
}
