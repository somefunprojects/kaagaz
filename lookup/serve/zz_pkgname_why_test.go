package serve

// "walked: package name" through the real service, front and gopls: a
// qualifier whose import does not prove its package's name walks and says
// so; the same click walk-first (LookupWalkFirst) adds no word. Skips
// without ~/go/bin/gopls.

import (
	"strings"
	"testing"
)

const pkgWhyA = "package p\n\nimport (\n" +
	"\t\"example.com/p/x/go-foo\"\n" + // 4: package foo
	"\t\"example.com/p/y/bar/v2\"\n" + // 5: package bar
	"\t\"example.com/p/z/types\"\n" + // 6
	")\n\n" +
	"var _ foo.T\n" + // 9
	"var _ bar.T\n" + // 10
	"var _ types.T\n" // 11

func pkgWalkedNote(notes []string) string {
	var w []string
	for _, n := range notes {
		if strings.HasPrefix(n, "walked: ") {
			w = append(w, n)
		}
	}
	return strings.Join(w, " | ")
}

func TestPkgNameWhyRealGopls(t *testing.T) {
	r := newFastRepo(t, map[string]string{"go.mod": afMod,
		"a.go":            pkgWhyA,
		"x/go-foo/foo.go": "package foo\n\ntype T int\n",
		"y/bar/v2/bar.go": "package bar\n\ntype T int\n",
		"z/types/t.go":    "package types\n\ntype T int\n"})
	r.warm("a.go", 11, 13, "T", "z/types/t.go:3")
	for _, q := range []struct {
		line int
		name string
		want string // the walked note; "" answered first
	}{
		{9, "foo", "walked: package name"},
		{10, "bar", "walked: package name"},
		{11, "types", ""},
	} {
		v, c := r.fast("a.go", q.line, 7, q.name)
		if got := pkgWalkedNote(v.Notes); (c == nil) != (q.want != "") || got != q.want {
			t.Fatalf("%s: answered first %v, walked note %q, want %q (hits %q, notes %q)", q.name, c != nil, got, q.want, hitList(v), v.Notes)
		}
		if w := r.today("a.go", q.line, 7, q.name); pkgWalkedNote(w.Notes) != "" || hitList(w) != hitList(v) {
			t.Fatalf("%s walk-first: notes %q hits %q; want no walked word, hits %q", q.name, w.Notes, hitList(w), hitList(v))
		}
	}
}
