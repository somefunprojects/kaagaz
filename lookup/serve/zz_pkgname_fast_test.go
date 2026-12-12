package serve

// A package qualifier's definition through the real service, front and
// gopls: answered first when the import spec is proved (index/lookup
// importOf), landing exactly where the walk lands; a local of the same name
// is judged as before. Skips without ~/go/bin/gopls.

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

const pkgA = "package p\n\nimport (\n" +
	"\t\"fmt\"\n" + // 4
	"\t\"example.com/p/x/types\"\n" + // 5
	"\tv1 \"example.com/p/api/v1\"\n" + // 6
	")\n\n" +
	"var _ types.UID\n" + // 9
	"var _ v1.Pod\n" + // 10
	"var _ = fmt.Sprint\n" + // 11
	"\nfunc f() {\n" + // 13
	"\ttypes := 1\n" + // 14
	"\t_ = types\n" + // 15
	"}\n"

func newPkgRepo(t *testing.T) *fastRepo {
	return newFastRepo(t, map[string]string{"go.mod": afMod,
		"a.go":            pkgA,
		"x/types/uid.go":  "package types\n\ntype UID string\n",
		"api/v1/types.go": "package v1\n\ntype Pod struct{}\n"})
}

// hitList is v's hits as "path:line:col" with their marks.
func hitList(v wire.LookupResult) string {
	var hs []string
	for _, g := range v.Groups {
		for _, h := range g.Hits {
			s := fmt.Sprintf("%s:%d:%d", h.Path, h.Line, h.Col)
			if h.Stale {
				s += " stale"
			}
			if h.ColsUnconverted {
				s += " unconverted"
			}
			hs = append(hs, s)
		}
	}
	return strings.Join(hs, " ")
}

// one asks the definition at a.go line, col answer first: its hits, the
// confirm required (fast) or absent, and quiet.
func one(t *testing.T, r *fastRepo, line, col int, name string, fast bool) string {
	t.Helper()
	v, c := r.fast("a.go", line, col, name)
	got := hitList(v)
	if (c != nil) != fast {
		t.Fatalf("%s at a.go:%d:%d: answered first %v, want %v (hits %q, notes %q)", name, line, col, c != nil, fast, got, v.Notes)
	}
	if c != nil {
		if _, same, err := c(context.Background()); err != nil || !same {
			t.Fatalf("%s: the confirm: same %v, %v", name, same, err)
		}
	}
	return got
}

// 8 and 1: types (unaliased), fmt (the standard library) and v1 (an alias
// equal to the package name) walk on editor at every click; now the second
// is answered first and is the walk's very hit: the import line, columns
// unconverted (the window selects the whole line, as the walk's).
func TestPkgNameFastQualifiers(t *testing.T) {
	r := newPkgRepo(t)
	r.warm("a.go", 9, 13, "UID", "x/types/uid.go:3")
	for _, q := range []struct {
		line, col int
		name      string
		want      string
	}{
		{9, 7, "types", "a.go:5:2 unconverted"},
		{10, 7, "v1", "a.go:6:2 unconverted"},
		{11, 9, "fmt", "a.go:4:2 unconverted"},
	} {
		got := one(t, r, q.line, q.col, q.name, true)
		if got != q.want {
			t.Fatalf("%s: %q, want %q", q.name, got, q.want)
		}
		if walk := hitList(r.today("a.go", q.line, q.col, q.name)); walk != got {
			t.Fatalf("%s: the walk lands at %q, the fast answer at %q", q.name, walk, got)
		}
	}
}

// 4: a local named types shadows the import inside f: gopls answers the
// local, judged as before (its identifier, fresh); never the import line.
func TestPkgNameFastShadowedByALocal(t *testing.T) {
	r := newPkgRepo(t)
	r.warm("a.go", 9, 13, "UID", "x/types/uid.go:3")
	if got := one(t, r, 15, 6, "types", true); got != "a.go:14:2" {
		t.Fatalf("the local types: %q, want a.go:14:2 (the local, never the import)", got)
	}
}
