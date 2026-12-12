package godecl

import (
	"strings"
	"testing"
)

func TestZZRev1MdGroupedDecls(t *testing.T) {
	t.Run("parse error mid-group", func(t *testing.T) {
		src := `package p

type (
	First struct {
		a int
	}
	Second struct {
		b int
		123bad
	}
	Third struct {
		c int
	}
)

func After() {}
`
		ds := Parse([]byte(src))
		// Mid-group parse error: unsure, so never return a wrong or partial group.
		lines := strings.Split(src, "\n")
		for i, ln := range lines {
			if d, ok := Enclosing(ds, i); ok {
				t.Fatalf("line %d (%q): got %+v after mid-group parse error, want absent", i, ln, d)
			}
		}
	})

	t.Run("method between two groups and iota and generics", func(t *testing.T) {
		src := `package p

type (
	// comment
	Box[T any] struct {
		v T
	}

	Alias = Box[int]
)

func (b Box[T]) Get() T {
	return b.v
}

const (
	A = iota
	B

	C
)

var (
	x, y = 1, 2
	// blank above
	z int
)
`
		ds := Parse([]byte(src))
		var got []string
		for _, d := range ds {
			got = append(got, d.Kind+" "+d.Name)
		}
		want := "type Box|type Alias|method Get|const A|const B|const C|var x, y|var z"
		if strings.Join(got, "|") != want {
			t.Fatalf("outline %q, want %q", strings.Join(got, "|"), want)
		}
		lines := strings.Split(src, "\n")
		for i, ln := range lines {
			d, ok := Enclosing(ds, i)
			switch {
			case strings.Contains(ln, "type ("), strings.Contains(ln, ")"), strings.Contains(ln, "//"), strings.TrimSpace(ln) == "":
				if ok && !strings.Contains(ln, "Box[T]") && !strings.Contains(ln, "Get()") {
					t.Errorf("line %d (%q): expected absent, got %+v", i, ln, d)
				}
			case strings.Contains(ln, "v T"):
				if !ok || d.Name != "Box" {
					t.Errorf("line %d: got %+v (%v), want Box", i, d, ok)
				}
			case strings.Contains(ln, "return b.v"):
				if !ok || d.Name != "Get" {
					t.Errorf("line %d: got %+v (%v), want Get", i, d, ok)
				}
			case ln == "\tB":
				if !ok || d.Name != "B" {
					t.Errorf("line %d: got %+v (%v), want B", i, d, ok)
				}
			case strings.Contains(ln, "x, y"):
				if !ok || d.Name != "x, y" {
					t.Errorf("line %d: got %+v (%v), want x, y", i, d, ok)
				}
			}
		}
	})
}
