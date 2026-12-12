package lookup_test

// An aliased import binds pkg by its alias, but the dir it names may hold
// files of another package: a //go:build ignore generator (package main) or
// an external test package (pkg_test). The unaliased case checks the hit
// file's package clause; the aliased case checks none, so those move first
// and the Fallback says they are imported here.

import (
	"strings"
	"testing"
)

func TestZZByOrderReview2AliasOtherPackageNotFirst(t *testing.T) {
	files := map[string]string{
		"go.mod":              "module example.com/m\n\ngo 1.22\n",
		"api/tagged/r.go":     "package tagged\n\nfunc New() {}\n",
		"api/tagged/gen.go":   "//go:build ignore\n\npackage main\n\nfunc New() {}\n",
		"other/o.go":          "package other\n\nfunc New() {}\n",
		"pkg/own/b.go":        "package own\n\nfunc New() {}\n",
		"pkg/own/ext_test.go": "package own_test\n\nfunc New() {}\n",
		"pkg/own/a.go":        "package own\n\nimport tg \"example.com/m/api/tagged\"\n\nfunc f() { tg.New() }\n",
		"pkg/own/x_test.go":   "package own_test\n\nimport o \"example.com/m/pkg/own\"\n\nfunc g() { o.New() }\n",
	}
	g, fast := nrRepo(t, files)
	for _, c := range []struct{ name, file, needle, first string }{
		{"aliased: not the ignore-tagged package main", "pkg/own/a.go", "tg.New()", "api/tagged/r.go"},
		{"aliased own package from its external test: not own_test's New", "pkg/own/x_test.go", "o.New()", "pkg/own/b.go"},
	} {
		res := nrAsk(t, g, fast, files, c.file, c.needle, "New", 1)
		ps := nrPaths(res)
		if !strings.HasSuffix(res.Fallback, " · 1 first: imported here") || ps[0] != c.first {
			t.Errorf("%s: %v, %q; want %s alone first, \"1 first: imported here\"", c.name, ps, res.Fallback, c.first)
		}
	}
}
