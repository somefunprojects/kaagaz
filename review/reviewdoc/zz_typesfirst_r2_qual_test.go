package reviewdoc

import (
	"fmt"
	"slices"
	"testing"
)

// A root-level package (dir ".") whose package clause matches the module path's
// last element (e.g. import "github.com/org/repo" -> package repo) must resolve
// both qualified (repo.Root) and dot-imported references.
func TestZZTypesFirstR2RootPkgSameNameAsModule(t *testing.T) {
	t.Run("qualified", func(t *testing.T) {
		ver := func(v int) tree {
			return tree{
				"a/a.go":  goFile("a", `import "github.com/org/repo"`, fmt.Sprintf("type A struct{ r repo.Root } // %d", v)),
				"root.go": goFile("repo", fmt.Sprintf("type Root struct{ n int } // %d", v)),
			}
		}
		rows := tfOpen(t, ver(1), ver(2))
		tfBefore(t, rows, "root.go:type Root", "a/a.go:type A")
	})

	t.Run("dot_import", func(t *testing.T) {
		ver := func(v int) tree {
			return tree{
				"a/a.go":  goFile("a", `import . "github.com/org/repo"`, fmt.Sprintf("type A struct{ r Root } // %d", v)),
				"root.go": goFile("repo", fmt.Sprintf("type Root struct{ n int } // %d", v)),
			}
		}
		rows := tfOpen(t, ver(1), ver(2))
		tfBefore(t, rows, "root.go:type Root", "a/a.go:type A")
	})
}

// When two directories share a base name and package clause and one directory
// is a suffix of the other (b/ and x/b/), import "mod/x/b" must bind only to
// the longest matching directory (x/b), not also to b/.
func TestZZTypesFirstR2TwoDirsSameSuffixAndPkg(t *testing.T) {
	t.Run("no_fake_cycle", func(t *testing.T) {
		// Real DAG: x/b.Node <- c.C <- b.Node.
		// Matching both x/b and b creates a fake cycle {b, c} and puts b before c.
		ver := func(v int) tree {
			return tree{
				"b/b.go":   goFile("b", `import "mod/c"`, fmt.Sprintf("type Node struct{ c c.C } // %d", v)),
				"c/c.go":   goFile("c", `import "mod/x/b"`, fmt.Sprintf("type C struct{ n b.Node } // %d", v)),
				"x/b/b.go": goFile("b", fmt.Sprintf("type Node struct{ n int } // %d", v)),
			}
		}
		rows := tfOpen(t, ver(1), ver(2))
		tfBefore(t, rows, "x/b/b.go:type Node", "c/c.go:type C")
		tfBefore(t, rows, "c/c.go:type C", "b/b.go:type Node")
	})

	t.Run("unrelated_suffix_dir_keeps_source_order", func(t *testing.T) {
		ver := func(v int) tree {
			return tree{
				"a/a.go":         goFile("a", `import "mod/sub/model"`, fmt.Sprintf("type A struct{ n model.Node } // %d", v)),
				"model/m.go":     goFile("model", fmt.Sprintf("type Node struct{ x int } // %d", v)),
				"sub/model/m.go": goFile("model", fmt.Sprintf("type Node struct{ y int } // %d", v)),
			}
		}
		rows := tfOpen(t, ver(1), ver(2))
		want := []string{"sub/model/m.go:type Node", "a/a.go:type A", "model/m.go:type Node"}
		if !slices.Equal(rows, want) {
			t.Fatalf("got %q, want %q", rows, want)
		}
	})
}

// Import-path directory matching must respect the target file's package clause:
// an external test package (p_test) cannot be imported by another package, and
// an unaliased import "ext/q" cannot bind to a top-level dir q/ declaring
// package other.
func TestZZTypesFirstR2ByPathRespectsTargetPkg(t *testing.T) {
	t.Run("external_test_pkg_not_importable", func(t *testing.T) {
		// In SectionTests: a/ext_test.go (package a_test) uses z.Use;
		// z/z_test.go (package z) imports "mod/a" and references a.Spy (package a,
		// not package a_test). z/z_test.go:type Use must come before a/ext_test.go:type Spy.
		ver := func(v int) tree {
			return tree{
				"a/ext_test.go": goFile("a_test", `import "mod/z"`, fmt.Sprintf("type Spy struct{ u z.Use } // %d", v)),
				"z/z_test.go":   goFile("z", `import "mod/a"`, fmt.Sprintf("type Use struct{ s a.Spy } // %d", v)),
			}
		}
		rows := tfOpen(t, ver(1), ver(2))
		tfBefore(t, rows, "z/z_test.go:type Use", "a/ext_test.go:type Spy")
	})

	t.Run("top_dir_different_pkg_clause", func(t *testing.T) {
		// q/t.go declares package other (not q) and uses z.Z.
		// z/z.go has unaliased import "ext/q" and references q.T.
		// Matching dir "q" without checking package clause creates a fake cycle.
		ver := func(v int) tree {
			return tree{
				"q/t.go": goFile("other", `import "mod/z"`, fmt.Sprintf("type T struct{ z z.Z } // %d", v)),
				"z/z.go": goFile("z", `import "ext/q"`, fmt.Sprintf("type Z struct{ t q.T } // %d", v)),
			}
		}
		rows := tfOpen(t, ver(1), ver(2))
		tfBefore(t, rows, "z/z.go:type Z", "q/t.go:type T")
	})
}
