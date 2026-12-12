package lookup_test

import "testing"

// Receiver type parameters (go.dev/issue/50956): go/parser's resolver leaves
// ident.Obj == nil on both the declaration and every use of a method receiver
// type parameter. Clicking one must keep the list, never narrow to an
// own-package declaration or an imported package of the same name.

func TestZZByNarrowReviewRecvTypeParamPlain(t *testing.T) {
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.22\n",
		"pkg/own/a.go": `package own

type Box[T any] struct{}

func (b Box[New]) M(x New) {
	var y New
	_, _ = x, y
}
`,
		"pkg/own/b.go": "package own\n\ntype New struct{}\n",
		"other/o.go":   "package other\n\ntype New struct{}\n",
	}
	wantAll := "other/o.go pkg/own/b.go"
	nrRun(t, files, []nrCase{
		{"receiver type param declaration", "pkg/own/a.go", "Box[New]", "New", 1, wantAll},
		{"receiver type param in param type", "pkg/own/a.go", "x New", "New", 1, wantAll},
		{"receiver type param in body", "pkg/own/a.go", "var y New", "New", 1, wantAll},
	})
}

func TestZZByNarrowReviewRecvTypeParamMethodExpr(t *testing.T) {
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.22\n",
		"pkg/own/a.go": `package own

import "example.com/m/other"

type I interface{ New() }
type Box[T I] struct{}

func useImport() { other.New() }

func (b Box[other]) M() {
	_ = other.New
}
`,
		"pkg/own/b.go": "package own\n\nfunc New() {}\n",
		"other/o.go":   "package other\n\nfunc New() {}\n",
	}
	// other in other.New is the receiver type parameter, not import "example.com/m/other".
	wantAll := "other/o.go pkg/own/b.go"
	nrRun(t, files, []nrCase{
		{"method expression on receiver type param named like import", "pkg/own/a.go", "_ = other.New", "New", 1, wantAll},
	})
}
