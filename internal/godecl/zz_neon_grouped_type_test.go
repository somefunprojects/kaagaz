package godecl

import "testing"

// In a grouped type (...) block, Parse emits only one Decl named after the
// first TypeSpec spanning the entire block. When the caret is inside Second,
// Enclosing reports "First" (wrong declaration) and Outline omits Second.
func TestZZNeonGroupedTypeDeclarations(t *testing.T) {
	src := `package p

type (
	First struct {
		a int
	}
	Second struct {
		b int
	}
)
`
	ds := Parse([]byte(src))
	// Line 7 is "\t\tb int" inside Second.
	d, ok := Enclosing(ds, 7)
	if !ok || d.Kind != "type" || d.Name != "Second" {
		t.Fatalf("line 7 (inside Second): Enclosing returned (%+v, %v), want type Second; all decls: %+v",
			d, ok, ds)
	}
}
