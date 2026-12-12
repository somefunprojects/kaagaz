package view

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

// Promise (R6: one position model, enforced by a test; positions_test.go:
// "and no variable of the package holds a place", and "every field ...
// whose type holds a number of any kind ... has to be listed"). The
// package-variable check asks only for engine place types
// (hasPlace|hasPositions|hasPart|hasTransient), not for numbers, so a
// package-level integer kept across frames is never judged. Repro: feed
// checkPlaces a package "view" with `var lastCaretLine int` (and a float
// goal x, and a []int of offsets): no problem is reported.
func TestZZReview4CheckerSeesPackageLevelNumbers(t *testing.T) {
	const src = `package view
var lastCaretLine int        // a line number kept across frames
var goalX float64            // a sticky x of a selection index
var savedOffsets []int       // buffer offsets
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	conf := types.Config{Importer: importer.Default()}
	pkg, err := conf.Check("github.com/somefunprojects/kaagaz/view", fset, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	problems, _, _ := checkPlaces(pkg)
	if len(problems) == 0 {
		t.Errorf("three package variables holding a line number, an x per selection and offsets: the R6 checker reports nothing")
	}
}
