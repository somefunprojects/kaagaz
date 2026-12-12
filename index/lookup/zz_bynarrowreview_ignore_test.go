package lookup_test

import "testing"

// //go:build ignore files with the same package clause as the package:
// pkgName excludes ignore-tagged files, but narrow's hit filter does not.

func TestZZByNarrowReviewIgnoreTagSamePackageBuiltin(t *testing.T) {
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.22\n",
		"pkg/own/a.go": `package own

func f() int {
	return min(1, 2)
}
`,
		"pkg/own/scratch.go": "//go:build ignore\n\npackage own\n\nfunc min() {}\n",
		"other/o.go":         "package other\n\nfunc min() {}\n",
	}
	// min in a.go is Go's predeclared builtin; scratch.go is //go:build ignore.
	// Narrowing must not jump to scratch.go.
	g, fast := nrRepo(t, files)
	got := nrClick(t, g, fast, files, "pkg/own/a.go", "min(1, 2)", "min", 1)
	if got == "pkg/own/scratch.go" {
		t.Fatalf("narrowed predeclared builtin to //go:build ignore file: got %q", got)
	}
}

func TestZZByNarrowReviewIgnoreTagSamePackageIncluded(t *testing.T) {
	files := map[string]string{
		"go.mod":            "module example.com/m\n\ngo 1.22\n",
		"api/tagged/r.go":   "package tagged\n\nfunc New() {}\n",
		"api/tagged/old.go": "//go:build ignore\n\npackage tagged\n\nfunc New() {}\n",
		"other/o.go":        "package other\n\nfunc New() {}\n",
		"pkg/own/a.go": `package own

import "example.com/m/api/tagged"

func f() { tagged.New() }
`,
	}
	nrRun(t, files, []nrCase{
		{"ignore-tagged file with same package clause excluded", "pkg/own/a.go", "tagged.New()", "New", 1, "api/tagged/r.go"},
	})
}
