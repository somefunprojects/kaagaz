package classify

import "testing"

func TestTable(t *testing.T) {
	for rel, want := range map[string]bool{
		"a.go": false, "a_test.go": true, "x/testdata/b.go": true, "testdata/c.txt": true,
		"mytestdata/d.go": false, "e_test.go.orig": false,
	} {
		l, ok := For(rel)
		got := ok && l.TestPath(rel)
		if ok && got != want {
			t.Errorf("%s: test %v, want %v", rel, got, want)
		}
	}
	if l, ok := For("A.GO"); !ok || l.Name != "Go" {
		t.Errorf("upper-case extension: %v %v", l.Name, ok)
	}
	if l, ok := For("x.ts"); ok || l.Name != ".ts" || l.Classified() {
		t.Errorf("unknown: %+v %v", l, ok)
	}
	src := []byte("a /* c */ \"s\" `r` 'x' // l\n")
	sp := goTokens(src)
	for off, want := range map[int]Token{0: TokenCode, 3: TokenComment, 11: TokenString, 15: TokenString, 19: TokenString, 23: TokenComment, 26: TokenCode} {
		if got := At(sp, off); got != want {
			t.Errorf("offset %d (%q): %v, want %v", off, src[off], got, want)
		}
	}
}
