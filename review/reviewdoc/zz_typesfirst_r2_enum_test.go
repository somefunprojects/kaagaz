package reviewdoc

import (
	"fmt"
	"slices"
	"testing"
)

// A const enum whose named type is declared in another package (pkg.Kind or
// pkg.Kind(iota)) is an enum of one named type and belongs in the types block
// after its type, not left among functions in rest.
func TestZZTypesFirstR2CrossPkgEnum(t *testing.T) {
	cases := map[string]string{
		"typed_spec":      "const (\n\tKA z.Kind = iota\n\tKB\n)",
		"conversion_spec": "const (\n\tKA = z.Kind(iota)\n\tKB\n)",
	}
	for name, decl := range cases {
		t.Run(name, func(t *testing.T) {
			ver := func(v int) tree {
				return tree{
					"a/a.go": goFile("a", fmt.Sprintf("func Main() { Use(%d) }", v), fmt.Sprintf("func Use(n int) { println(n, %d) }", v)),
					"b/b.go": goFile("b", `import "mod/z"`, fmt.Sprintf("func Other() { println(%d) }", v), fmt.Sprintf("%s // %d", decl, v)),
					"z/z.go": goFile("z", fmt.Sprintf("type Kind int // %d", v)),
				}
			}
			rows := tfOpen(t, ver(1), ver(2))
			tfBefore(t, rows, "z/z.go:type Kind", "b/b.go:const KA,KB")
			tfBefore(t, rows, "b/b.go:const KA,KB", "a/a.go:func Main")
		})
	}
}

// Mixed untyped/typed const blocks are not enums of one named type; in a
// section with no changed type declarations they must leave byFiles' layout
// unchanged, row for row.
func TestZZTypesFirstR2MixedConstNotEnum(t *testing.T) {
	cases := map[string]string{
		"untyped_repeat_before_typed": "const (\n\t_ = iota\n\tUntyped\n\tTyped Kind = iota\n)",
		"blank_resets_to_untyped":     "const (\n\tKA Kind = iota\n\t_ = 1\n\tUntyped\n)",
		"multi_value_mixed_untyped":   "const (\n\tKA, KB = Kind(0), 1\n)",
		"multi_value_two_types":       "const (\n\tKA, KB = Kind(0), Other(1)\n)",
	}
	for name, decl := range cases {
		t.Run(name, func(t *testing.T) {
			base, target := tfCase("println(1)", "func Other() {}", decl)
			got := tfOpen(t, base, target)
			want := tfByFiles(t, base, target)
			if !slices.Equal(got, want) {
				t.Fatalf("mixed const block moved as enum:\ngot:  %q\nwant: %q", got, want)
			}
		})
	}
}
