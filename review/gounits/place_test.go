package gounits

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// units are the Units of the change of p.go from old to new.
func units(t *testing.T, old, new string) []Unit {
	t.Helper()
	f := splitFile(fileChange(t, "p.go", old, new))
	a := Analyze(f)
	if a == nil || a.Problem != "" {
		t.Fatalf("premise: analysis %+v", a)
	}
	var out []Unit
	for _, u := range f.Units {
		var hs []diffcore.Hunk
		for _, c := range u {
			hs = append(hs, f.Changes[c].Hunks...)
		}
		out = append(out, a.Unit(hs, false))
	}
	return out
}

// cmdBlock is a const block like ui/keymap.go's: n names, each a string,
// skip left out.
func cmdBlock(n int, skip string) string {
	var b strings.Builder
	b.WriteString("const (\n")
	for i := range n {
		name := fmt.Sprintf("CmdName%02d", i)
		if i == 0 {
			name = "CmdComment"
		}
		if i == 40 {
			name = "CmdShowUnread"
		}
		if name != skip {
			fmt.Fprintf(&b, "\t%s = %q\n", name, strings.ToLower(name))
		}
	}
	b.WriteString(")\n")
	return b.String()
}

// The owner's case and its neighbours: an item's head names a const, var
// or type of several names by its names when they fit, else by its first
// name and a count; one row (MaxPlace) always. The keys (identity) are as
// before: every name, as Decl.Key spells it. A unit holds one side's key
// when its hunk adds or removes lines only, so the names that changed are
// not known from its keys (the brief's fallback).
func TestPlaceGroupedDeclarations(t *testing.T) {
	const pre = "package p\n\n"
	for _, c := range []struct {
		name, old, new string
		places         []string // Place of each unit
		keys           []string // the units' Decls (nil: not checked)
	}{
		{name: "70-name const block, one removed (the owner's case)",
			old: cmdBlock(70, ""), new: cmdBlock(70, "CmdShowUnread"), places: []string{"const CmdComment … 70 names"}},
		{name: "70-name const block, one value changed",
			old: cmdBlock(70, ""), new: strings.Replace(cmdBlock(70, ""), `"cmdname05"`, `"x"`, 1), places: []string{"const CmdComment … 70 names"}},
		{name: "grouped var, one added",
			old: "var (\n\ta = 1\n\tb = 2\n)\n", new: "var (\n\ta = 1\n\tnewName = 3\n\tb = 2\n)\n",
			places: []string{"var a, newName, b"}, keys: []string{"var a,newName,b"}},
		{name: "grouped type, one removed",
			old: "type (\n\tA int\n\tGone struct{}\n\tC string\n)\n", new: "type (\n\tA int\n\tC string\n)\n",
			places: []string{"type A, Gone, C"}, keys: []string{"type A,Gone,C"}},
		{name: "multi-name var, value changed",
			old: "var a, b = 1, 2\n", new: "var a, b = 1, 3\n", places: []string{"var a, b"}, keys: []string{"var a,b"}},
		{name: "multi-name var, name added",
			old: "var a, b int\n", new: "var a, b, c int\n", places: []string{"var a, b", "var a, b, c"}},
		{name: "single const, unchanged form",
			old: "const X = 1\n", new: "const X = 2\n", places: []string{"const X"}, keys: []string{"const X"}},
		{name: "iota block, a middle name added",
			old: "const (\n\tA = iota\n\tB\n\tC\n)\n", new: "const (\n\tA = iota\n\tX\n\tB\n\tC\n)\n",
			places: []string{"const A, X, B, C"}},
		{name: "iota block, a middle name removed",
			old: "const (\n\tA Kind = iota\n\tB\n\tC\n)\n", new: "const (\n\tA Kind = iota\n\tC\n)\n",
			places: []string{"const A, B, C"}},
		{name: "iota block, the last name added",
			old: "const (\n\tA = iota\n\tB\n)\n", new: "const (\n\tA = iota\n\tB\n\tC\n)\n", places: []string{"const A, B, C"}},
		{name: "iota block, a value edited in place",
			old: "const (\n\tA = iota\n\tB = iota * 2\n)\n", new: "const (\n\tA = iota\n\tB = iota * 3\n)\n", places: []string{"const A, B"}},
		{name: "several added: one row, cut",
			old:    "const (\n\tKeep = 1\n)\n",
			new:    "const (\n\tKeep = 1\n\tAddedFirstLongName = 2\n\tAddedSecondLongName = 3\n\tAddedThirdLongName = 4\n\tAddedFourth = 5\n)\n",
			places: []string{"const Keep … 5 names"}},
		{name: "renamed",
			old: "const (\n\tA = 1\n\tB = 2\n)\n", new: "const (\n\tA = 1\n\tBee = 2\n)\n",
			places: []string{"const A, B", "const A, Bee"}, keys: []string{"const A,B", "const A,Bee"}},
		{name: "import block",
			old: "import (\n\t\"a\"\n)\n\nvar _ = a.X\n", new: "import (\n\t\"a\"\n\t\"b\"\n)\n\nvar _ = a.X\n",
			places: []string{"import"}, keys: []string{"import"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var places, keys []string
			for _, u := range units(t, pre+c.old, pre+c.new) {
				places = append(places, Place(u.Decls))
				keys = append(keys, u.Decls...)
			}
			if !slices.Equal(places, c.places) {
				t.Errorf("places %q, want %q (keys %q)", places, c.places, keys)
			}
			if c.keys != nil && !slices.Equal(keys, c.keys) {
				t.Errorf("keys %q, want %q (identity moved)", keys, c.keys)
			}
			for _, p := range places {
				if n := utf8.RuneCountInString(p); n > MaxPlace {
					t.Errorf("%q: %d runes, over one row (%d)", p, n, MaxPlace)
				}
			}
		})
	}
}

// Place never gives more than MaxPlace runes, whatever the keys.
func TestPlaceOneRow(t *testing.T) {
	long := strings.Repeat("VeryLongIdentifierName", 4)
	var many []string
	for i := range 200 {
		many = append(many, fmt.Sprintf("N%d", i))
	}
	for _, keys := range [][]string{
		{"const " + strings.Join(many, ",")},
		{"const " + strings.Join(many, ","), "const " + strings.Join(many[1:], ",")},
		{"const " + strings.Join(many[:100], ","), "const " + strings.Join(many[100:], ",")},
		{"var " + long + "," + long},
		{"func " + long},
		{"func a", "func b", "func c", "func d", "func e", "func f", "func g", "func h"},
		{"type " + long + "," + long + "x", "type " + long + "," + long + "y"},
		{"var _,_", "var _,_#2"},
	} {
		got := Place(keys)
		if n := utf8.RuneCountInString(got); n > MaxPlace || got == "" {
			t.Errorf("Place(%.60q…) = %q: %d runes, max %d", keys, got, n, MaxPlace)
		}
	}
	for keys, want := range map[string]string{
		"func a|func b": "func a, func b",
		"func init#2":   "func init#2",
		"var _,_#2":     "var _, _#2",
		"func a|func b|const " + strings.Join(many, ","):   "func a, func b, const N0 … 200 names",
		"func a|func b|func c|func d|func e|func f|func g": "func a, func b, func c, func d +3",
	} {
		if got := Place(strings.Split(keys, "|")); got != want {
			t.Errorf("Place(%.40q) = %q, want %q", keys, got, want)
		}
	}
}
