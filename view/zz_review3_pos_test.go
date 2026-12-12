package view

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

// Ruling R6: "A test fails the build if any struct outside positions holds
// a buffer offset or a selection index across a frame ... a go/types walk
// with an explicit allow-list of types". positions_test.go says of itself:
// "an offset, a line number and a selection index are plain integers. So
// every such field ... has to be listed".
//
// The walk stops at every type of another package that is not in its list
// of thirteen (checkPlaces: "whatever it holds is its own business") and
// sees integers only as Go's integer kinds. So a place in the text passes
// unlisted when it is held
//   - in view/rowtree's own position types (Anchor has RowStart, "the byte
//     offset of the first byte of the anchored row", a line and a row),
//   - in an integer of another package (atomic.Int64, a time.Duration),
//   - in a float (what Editor.goals is: one x per selection index, a
//     parallel array the allow-list never had to explain).
//
// This runs the builder's own checker on a struct that keeps a scroll
// position each of those ways. It is the experiment DECISIONS.md reports
// ("an int, a selection.Range and a dragState added to scrollAnchor each
// fail it"), with the next three things someone would add.
func TestZZReview3PositionsCheckSeesPlacesInOtherPackagesTypes(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks from source")
	}
	const src = `package view

import (
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/view/rowtree"
)

type zzScroll struct {
	at      rowtree.Anchor // line, row and the byte offset of the row's start
	lastOff atomic.Int64   // a buffer offset
	caret   time.Duration  // a buffer offset in an integer type of another package
	goalOf  []float64      // one entry per selection index
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "zz.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil)}
	pkg, err := conf.Check("github.com/somefunprojects/kaagaz/view", fset, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	problems, _, _ := checkPlaces(pkg)
	all := strings.Join(problems, "\n")
	for _, field := range []string{"zzScroll.at", "zzScroll.lastOff", "zzScroll.caret", "zzScroll.goalOf"} {
		if !strings.Contains(all, field) {
			t.Errorf("%s holds a place in the text outside positions and the check says nothing", field)
		}
	}
}
