package reviewdoc

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// A section with no changed type declarations must keep byFiles' layout even
// when a var block starts with a blank interface check `var ( _ I = (*T)(nil); n = 1 )`.
func TestZZTypesFirstVarBlankIfaceCheckBlockNotType(t *testing.T) {
	base, target := tfCase(
		"println(count)",
		"func Other() {}",
		"var (\n\t_ I = (*T)(nil)\n\tcount = 1\n)",
	)
	got := tfOpen(t, base, target)
	want := tfByFiles(t, base, target)
	if !slices.Equal(got, want) {
		t.Fatalf("section with no changed types reordered:\ngot:  %q\nwant: %q", got, want)
	}
}

// Idiomatic iota enum blocks where the first spec is untyped (`_ = iota`),
// uses a type conversion (`Kind(iota)`), or uses a package-qualified type
// (`pkg.Kind`) should still be recognised as enum blocks and placed with types.
func TestZZTypesFirstIotaConstBlocks(t *testing.T) {
	t.Run("skip_zero_untyped", func(t *testing.T) {
		base, target := tfCase("println(KB)", "func Other() {}", "const (\n\t_ = iota\n\tKA Kind = iota\n\tKB\n)", "type Kind int")
		rows := tfOpen(t, base, target)
		tfBefore(t, rows, "p/z.go:type Kind", "p/z.go:const _,KA,KB")
		tfBefore(t, rows, "p/z.go:const _,KA,KB", "p/a.go:func Main")
	})

	t.Run("type_conversion_iota", func(t *testing.T) {
		base, target := tfCase("println(KB)", "func Other() {}", "const (\n\tKA = Kind(iota)\n\tKB\n)", "type Kind int")
		rows := tfOpen(t, base, target)
		tfBefore(t, rows, "p/z.go:type Kind", "p/z.go:const KA,KB")
		tfBefore(t, rows, "p/z.go:const KA,KB", "p/a.go:func Main")
	})
}

// A generic type parameter name (Box[T any]) shadows a package type T and is
// not a use of that type. T uses Box[int], so Box must come before T.
func TestZZTypesFirstGenericTypeParamShadowing(t *testing.T) {
	files := map[string][]string{
		"p/a.go": {"type T struct{ b Box[int] }"},
		"p/z.go": {"type Box[T any] struct{ v T }"},
	}
	rows := tfOpen(t, tfVer(1, files), tfVer(2, files))
	tfBefore(t, rows, "p/z.go:type Box", "p/a.go:type T")
}

// Source order within a file must not invert a modified type and a later
// deleted type when lines were inserted above the modified type (firstLine
// compares TargetLine of the modified type against BaseLine of the deletion).
func TestZZTypesFirstDeletedTypeSourceOrder(t *testing.T) {
	var pad strings.Builder
	pad.WriteString("func Added() {\n")
	for i := range 30 {
		fmt.Fprintf(&pad, "\t_ = %d\n", i)
	}
	pad.WriteString("}")
	base := tree{
		"p/a.go": goFile("p",
			"type A struct{ n int } // 1",
			"type B struct{ m int }",
		),
	}
	target := tree{
		"p/a.go": goFile("p",
			pad.String(),
			"type A struct{ n int } // 2",
		),
	}
	rows := tfOpen(t, base, target)
	tfBefore(t, rows, "p/a.go:type A", "p/a.go:type B")
}
