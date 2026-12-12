package reviewdoc

import "testing"

// When a file's package clause changes between base and target (e.g. package p
// to package p_test, or package old to package new), a base-side declaration or
// base-side use still belongs to the base side's package clause.
func TestZZTypesFirstR2PackageClauseDiffersBaseTarget(t *testing.T) {
	t.Run("deleted_type_uses_base_pkg", func(t *testing.T) {
		base := tree{
			"p/a_test.go": goFile("p", "type Helper struct{ b Base }"),
			"p/b_test.go": goFile("p", "type Base struct{ n int } // 1"),
		}
		target := tree{
			"p/a_test.go": goFile("p_test", "type Other struct{ n int }"),
			"p/b_test.go": goFile("p", "type Base struct{ n int } // 2"),
		}
		rows := tfOpen(t, base, target)
		tfBefore(t, rows, "p/b_test.go:type Base", "p/a_test.go:type Helper")
	})

	t.Run("modified_type_base_side_uses_old_pkg", func(t *testing.T) {
		base := tree{
			"p/a.go": goFile("old", "type A struct{ b B }"),
			"p/b.go": goFile("old", "type B struct{ n int }"),
		}
		target := tree{
			"p/a.go": goFile("new", "type A struct{ n int }"),
		}
		rows := tfOpen(t, base, target)
		tfBefore(t, rows, "p/b.go:package+type B", "p/a.go:type A")
	})
}
