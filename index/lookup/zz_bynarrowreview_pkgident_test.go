package lookup_test

import "testing"

// Clicking the imported package identifier itself (sel.X in pkg.Name) falls
// through to the own-package plain-name branch instead of keeping the list.

func TestZZByNarrowReviewClickImportQualifier(t *testing.T) {
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.22\n",
		"pkg/own/a_linux.go": `//go:build linux

package own

import mypkg "example.com/m/other"

func f() { mypkg.New() }
`,
		"pkg/own/b_darwin.go": "//go:build darwin\n\npackage own\n\nfunc mypkg() {}\n",
		"other/o.go":          "package other\n\nfunc New() {}\n",
		"third/t.go":          "package third\n\nfunc mypkg() {}\n",
	}
	wantAll := "pkg/own/b_darwin.go third/t.go"
	nrRun(t, files, []nrCase{
		{"clicking import alias in pkg.Name does not narrow to own-package func", "pkg/own/a_linux.go", "mypkg.New()", "mypkg", 1, wantAll},
	})
}
