package gounits

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// Flow.Types names a unit's types, never a const (an enum's included) or a
// var; Flow.TypeRefs the bare names those name in type positions, with
// their package clause: not a field's or method's or parameter's name, not
// a type parameter's, not fn().T or pkg.T.
func TestFlowTypesAndTypeRefs(t *testing.T) {
	old := "package p\n"
	new := "package p\n\nimport (\n\tzz \"x/z\"\n\t\"unsafe\"\n)\n\n" +
		"type T struct{ Request *zz.Request; n [len(fn().Q)]Elem }\n\n" +
		"type A = T\n\n" +
		"type Buf [unsafe.Sizeof(Hdr{f: 1})]byte\n\n" +
		"const ( EA zz.Ext = iota; EB )\n\n" +
		"type Box[X any, S ~[]X] struct{ v X; s S; c Cons }\n\n" +
		"type I interface{ M(arg Arg) Res; Embedded }\n\n" +
		"const ( _ = iota; KA Kind = iota; KB )\n\n" +
		"const ( CA = Color(iota); CB )\n\n" +
		"const N = 1\n\n" +
		"var D Config\n\n" +
		"var ( _ I = (*T)(nil); count = 1 )\n"
	f := splitFile(fileChange(t, "p.go", old, new))
	a := Analyze(f)
	types := map[string]bool{}
	refs, pkgs := map[TypeRef]bool{}, map[string]bool{}
	for _, u := range f.Units {
		var hs []diffcore.Hunk
		for _, c := range u {
			hs = append(hs, f.Changes[c].Hunks...)
		}
		fl := a.Flow(a.Unit(hs, false).Decls)
		for _, n := range fl.Types {
			types[n] = true
		}
		for _, pk := range fl.Packages {
			pkgs[pk] = true
		}
		for _, r := range fl.TypeRefs {
			refs[r] = true
		}
	}
	for _, n := range []string{"T", "A", "Buf", "Box", "I"} {
		if !types[n] {
			t.Errorf("%s is not a type: %v", n, types)
		}
	}
	for _, n := range []string{"KA", "KB", "CA", "CB", "EA", "EB", "N", "D", "count", "_"} {
		if types[n] {
			t.Errorf("%s is a type: %v", n, types)
		}
	}
	for _, n := range []string{"Elem", "T", "Cons", "Arg", "Res", "Embedded", "Hdr"} {
		if !refs[TypeRef{Name: n, Package: "p"}] {
			t.Errorf("refs lack %s: %v", n, refs)
		}
	}
	for _, n := range []string{"Request", "n", "X", "S", "v", "M", "arg", "Q", "Config", "f", "Ext", "zz"} {
		if refs[TypeRef{Name: n, Package: "p"}] {
			t.Errorf("refs have %s: %v", n, refs)
		}
	}
	if len(pkgs) != 1 || !pkgs["p"] {
		t.Errorf("packages %v", pkgs)
	}
}
