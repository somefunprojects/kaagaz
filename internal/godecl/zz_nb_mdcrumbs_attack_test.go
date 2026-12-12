package godecl

import (
	"fmt"
	"strings"
	"testing"
)

// Attacks on grouped declarations (nb-mdcrumbs): the declaration holding a
// line is the one the line is in, or none; never a neighbour's.
func TestNbMdcrumbsGroupedAttack(t *testing.T) {
	src := `package p

// doc
type (
	// First's doc
	First struct {
		a int
		Inner struct {
			b int
		}
	}

	// Second's doc
	Second = First
	Gen[T any] struct{ t T }
)

func (f First) M() {}

var (
	a, b = 1, 2

	c int // trailing
	_ = c
)

const (
	K0 = iota
	K1
)

type ( One int; Two int )

var single = 3
`
	ds := Parse([]byte(src))
	var names []string
	for _, d := range ds {
		names = append(names, d.Kind+" "+d.Name)
	}
	want := "type First|type Second|type Gen|method M|var a, b|var c|var _|const K0|const K1|type One|type Two|var single"
	if got := strings.Join(names, "|"); got != want {
		t.Fatalf("outline %q, want %q", got, want)
	}
	lines := strings.Split(src, "\n")
	expect := map[string]string{
		"type (":                     "",
		"// First's doc":             "",
		"\tFirst struct {":           "First",
		"\t\tInner struct {":         "First",
		"\t\t\tb int":                "First",
		"\t}":                        "First",
		"\t// Second's doc":          "",
		"\tSecond = First":           "Second",
		"\tGen[T any] struct{ t T }": "Gen",
		")":                          "",
		"func (f First) M() {}":      "M",
		"var (":                      "",
		"\ta, b = 1, 2":              "a, b",
		"\tc int // trailing":        "c",
		"\t_ = c":                    "_",
		"\tK1":                       "K1",
		"type ( One int; Two int )":  "", // two declarations on one line: none
		"var single = 3":             "single",
	}
	for i, l := range lines {
		w, ok := expect[strings.TrimLeft(l, " ")]
		if l == "\t// First's doc" {
			w, ok = "", true
		}
		if !ok {
			continue
		}
		d, in := Enclosing(ds, i)
		if got := map[bool]string{true: d.Name, false: ""}[in]; got != w {
			t.Errorf("line %d %q: %q, want %q", i, l, got, w)
		}
	}
}

// A parse error inside a group: nothing from the group on, what is before
// it stays.
func TestNbMdcrumbsGroupParseError(t *testing.T) {
	src := "package p\n\nfunc Before() {}\n\ntype (\n\tA int\n\tB struct {\n\t\tx int\n\tC int\n)\n\nfunc After() {}\n"
	ds := Parse([]byte(src))
	if fmt.Sprint(ds) != fmt.Sprint([]Decl{{"func", "Before", 2, 2}}) {
		t.Fatalf("got %+v", ds)
	}
	for line := 4; line < 12; line++ {
		if d, ok := Enclosing(ds, line); ok {
			t.Errorf("line %d: %+v past the error", line, d)
		}
	}
}

// Every spec of every group is listed, and Enclosing at each spec's own
// lines names it, for random groups.
func TestNbMdcrumbsGroupsEveryName(t *testing.T) {
	for _, kw := range []string{"type", "var", "const"} {
		var b strings.Builder
		b.WriteString("package p\n\n" + kw + " (\n")
		for i := range 12 {
			if i%3 == 0 {
				b.WriteString("\n\t// note\n")
			}
			switch kw {
			case "type":
				fmt.Fprintf(&b, "\tT%d struct {\n\t\tf int\n\t}\n", i)
			case "var":
				fmt.Fprintf(&b, "\tv%d = map[int]int{\n\t\t1: 2,\n\t}\n", i)
			case "const":
				fmt.Fprintf(&b, "\tc%d = %d\n", i, i)
			}
		}
		b.WriteString(")\n")
		ds := Parse([]byte(b.String()))
		if len(ds) != 12 {
			t.Fatalf("%s: %d declarations: %+v", kw, len(ds), ds)
		}
		for i, d := range ds {
			for l := d.Line; l <= d.End; l++ {
				if e, ok := Enclosing(ds, l); !ok || e != d {
					t.Errorf("%s spec %d line %d: %+v %v", kw, i, l, e, ok)
				}
			}
		}
	}
}
