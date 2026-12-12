package gounits

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/diffcore"
)

func unitHeads(t *testing.T, oldSrc, newSrc string) ([]Unit, []string) {
	t.Helper()
	f := splitFile(fileChange(t, "p.go", oldSrc, newSrc))
	a := Analyze(f)
	if a == nil || a.Problem != "" {
		t.Fatalf("premise: analysis %+v", a)
	}
	var us []Unit
	var heads []string
	for _, u := range f.Units {
		var hs []diffcore.Hunk
		for _, c := range u {
			hs = append(hs, f.Changes[c].Hunks...)
		}
		unit := a.Unit(hs, false)
		us = append(us, unit)
		heads = append(heads, a.UnitHead(unit.Decls))
	}
	return us, heads
}

func TestUnitHeadSignatures(t *testing.T) {
	const pre = "package p\n\n"
	t.Run("generic_method", func(t *testing.T) {
		oldSrc := pre + "type Box[K comparable, V any] struct{ m map[K]V }\n\nfunc (r *Box[K, V]) Get(k K) (V, bool) {\n\treturn r.m[k]\n}\n"
		newSrc := pre + "type Box[K comparable, V any] struct{ m map[K]V }\n\nfunc (r *Box[K, V]) Get(k K) (V, bool) {\n\tv, ok := r.m[k]\n\treturn v, ok\n}\n"
		_, heads := unitHeads(t, oldSrc, newSrc)
		if len(heads) != 1 {
			t.Fatalf("want 1 unit, got %d", len(heads))
		}
		const want = "func (r *Box[K, V]) Get(k K) (V, bool)"
		if heads[0] != want {
			t.Errorf("Head = %q, want %q", heads[0], want)
		}
	})

	t.Run("multiline_signature_first_line_plus_ellipsis", func(t *testing.T) {
		oldSrc := pre + "func Update(\n\ta int,\n\tb string,\n) error {\n\treturn nil\n}\n"
		newSrc := pre + "func Update(\n\ta int,\n\tb string,\n\tc bool,\n) error {\n\treturn nil\n}\n"
		_, heads := unitHeads(t, oldSrc, newSrc)
		if len(heads) != 1 {
			t.Fatalf("want 1 unit, got %d", len(heads))
		}
		const want = "func Update(…"
		if heads[0] != want {
			t.Errorf("Head = %q, want %q", heads[0], want)
		}
	})

	t.Run("multiline_struct_and_interface_drop_brace", func(t *testing.T) {
		oldSrc := pre
		newSrc := pre + "type chgState struct {\n\ta int\n}\n\ntype Reader interface {\n\tRead([]byte) (int, error)\n}\n"
		_, heads := unitHeads(t, oldSrc, newSrc)
		if len(heads) != 2 {
			t.Fatalf("want 2 units, got %d", len(heads))
		}
		if heads[0] != "type chgState struct" {
			t.Errorf("struct Head = %q, want %q", heads[0], "type chgState struct")
		}
		if heads[1] != "type Reader interface" {
			t.Errorf("interface Head = %q, want %q", heads[1], "type Reader interface")
		}
	})

	t.Run("deleted_declaration_from_base", func(t *testing.T) {
		oldSrc := pre + "func Keep() {}\n\nfunc (r *Box[K, V]) Drop(k K) error {\n\treturn nil\n}\n\nfunc Tail() {}\n"
		newSrc := pre + "func Keep() {}\n\nfunc Tail() {}\n"
		us, heads := unitHeads(t, oldSrc, newSrc)
		if len(us) != 1 {
			t.Fatalf("want 1 unit, got %d: %+v", len(us), us)
		}
		const want = "func (r *Box[K, V]) Drop(k K) error"
		if heads[0] != want {
			t.Errorf("deleted Head = %q, want %q", heads[0], want)
		}
	})

	t.Run("deleted_file_stays_unsplit", func(t *testing.T) {
		oldSrc := pre + "func Gone(x int) string {\n\treturn \"\"\n}\n"
		f := splitFile(fileChange(t, "p.go", oldSrc, ""))
		if len(f.Units) != 0 {
			t.Errorf("deleted file split into %d units, want unsplit (copies2 deleted-file rule)", len(f.Units))
		}
	})

	t.Run("grouped_70_const_and_var_keep_place", func(t *testing.T) {
		us, heads := unitHeads(t, pre+cmdBlock(70, ""), pre+cmdBlock(70, "CmdShowUnread"))
		if len(us) != 1 {
			t.Fatalf("want 1 unit, got %d", len(us))
		}
		if heads[0] != "" {
			t.Errorf("70-name const Head = %q, want empty (keeps Place)", heads[0])
		}
		if got := Place(us[0].Decls); got != "const CmdComment … 70 names" {
			t.Errorf("Place = %q, want %q", got, "const CmdComment … 70 names")
		}
		vus, vheads := unitHeads(t, pre+"var (\n\ta = 1\n\tb = 2\n)\n", pre+"var (\n\ta = 1\n\tb = 3\n)\n")
		if len(vus) != 1 || vheads[0] != "" {
			t.Errorf("grouped var Head = %+v (%q), want empty (keeps Place)", vus, vheads)
		}
	})

	t.Run("no_nested_scope_heading", func(t *testing.T) {
		oldSrc := pre + "func Outer(x int) int {\n\tinner := func(y int) int {\n\t\treturn y + 1\n\t}\n\treturn inner(x)\n}\n"
		newSrc := strings.Replace(oldSrc, "y + 1", "y + 2", 1)
		us, heads := unitHeads(t, oldSrc, newSrc)
		if len(us) != 1 || heads[0] != "func Outer(x int) int" {
			t.Errorf("nested change units = %+v (%q), want Outer signature only", us, heads)
		}
	})
}
