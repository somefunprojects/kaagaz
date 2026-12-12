package reviewdoc

import (
	"fmt"
	"testing"
)

// Package-qualified type uses must match the target file's package clause,
// not path.Base(dir): a standard Go v2 directory (x/v2 declaring package x),
// a repo-root package (dir "."), an external test package referencing its
// package's export_test.go in the same directory, and a directory ending in q
// whose package clause is not q.
func TestZZTypesFirstQualifierPackageNameDiffersFromDir(t *testing.T) {
	t.Run("v2_dir_no_alias", func(t *testing.T) {
		ver := func(v int) tree {
			return tree{
				"a/a.go":    goFile("a", `import "mod/x/v2"`, fmt.Sprintf("type A struct{ t x.T; n int } // %d", v)),
				"x/v2/t.go": goFile("x", fmt.Sprintf("type T struct{ n int } // %d", v)),
			}
		}
		rows := tfOpen(t, ver(1), ver(2))
		tfBefore(t, rows, "x/v2/t.go:type T", "a/a.go:type A")
	})

	t.Run("root_package_no_alias", func(t *testing.T) {
		ver := func(v int) tree {
			return tree{
				"a/a.go": goFile("a", `import "mod"`, fmt.Sprintf("type A struct{ t rootpkg.T; n int } // %d", v)),
				"t.go":   goFile("rootpkg", fmt.Sprintf("type T struct{ n int } // %d", v)),
			}
		}
		rows := tfOpen(t, ver(1), ver(2))
		tfBefore(t, rows, "t.go:type T", "a/a.go:type A")
	})

	t.Run("dir_ends_in_q_but_different_package_name", func(t *testing.T) {
		// a/q/t.go declares package other (not q) and genuinely uses z.Z.
		// z/z.go references q.T of an unchanged external package q — not a/q/t.go.
		// Matching by path.Base("a/q") == "q" creates a false cycle and leaves
		// a/q/t.go:type T before z/z.go:type Z.
		ver := func(v int) tree {
			return tree{
				"a/q/t.go": goFile("other", `import "mod/z"`, fmt.Sprintf("type T struct{ z z.Z } // %d", v)),
				"z/z.go":   goFile("z", `import "ext/q"`, fmt.Sprintf("type Z struct{ t q.T } // %d", v)),
			}
		}
		rows := tfOpen(t, ver(1), ver(2))
		tfBefore(t, rows, "z/z.go:type Z", "a/q/t.go:type T")
	})

	t.Run("external_test_pkg_uses_export_test_same_dir", func(t *testing.T) {
		// In SectionTests, p/a_test.go (package p_test) and p/export_test.go
		// (package p) share dir "p". p/a_test.go uses p.Spy, so p/export_test.go:type Spy
		// must come before p/a_test.go:type Harness.
		ver := func(v int) tree {
			return tree{
				"p/a_test.go":      goFile("p_test", `import "mod/p"`, fmt.Sprintf("type Harness struct{ spy p.Spy } // %d", v)),
				"p/export_test.go": goFile("p", fmt.Sprintf("type Spy struct{ n int } // %d", v)),
			}
		}
		rows := tfOpen(t, ver(1), ver(2))
		tfBefore(t, rows, "p/export_test.go:type Spy", "p/a_test.go:type Harness")
	})
}

// An expression selector such as fn().T or s[0].T has no package identifier
// before the dot; it can never name a package-qualified type and must not
// act as a wildcard matching every other package's type T.
func TestZZTypesFirstExprSelectorNotCrossPkgWildcard(t *testing.T) {
	// a/a.go:type T genuinely uses z.C.
	// z/z.go:type C mentions fn().T (a field on a call result, not a.T).
	// Treating dot=true with qual="" as a wildcard creates a false cycle
	// between a/a.go:type T and z/z.go:type C and leaves T before C.
	ver := func(v int) tree {
		return tree{
			"a/a.go": goFile("a", `import "mod/z"`, fmt.Sprintf("type T struct{ c z.C } // %d", v)),
			"z/z.go": goFile("z", fmt.Sprintf("type C struct{ x [len(fn().T)]int } // %d", v)),
		}
	}
	rows := tfOpen(t, ver(1), ver(2))
	tfBefore(t, rows, "z/z.go:type C", "a/a.go:type T")
}

// A dot import brings another package's exported types into scope unqualified.
func TestZZTypesFirstDotImport(t *testing.T) {
	ver := func(v int) tree {
		return tree{
			"a/a.go": goFile("a", `import . "mod/z"`, fmt.Sprintf("type A struct{ t T } // %d", v)),
			"z/t.go": goFile("z", fmt.Sprintf("type T struct{ n int } // %d", v)),
		}
	}
	rows := tfOpen(t, ver(1), ver(2))
	tfBefore(t, rows, "z/t.go:type T", "a/a.go:type A")
}
