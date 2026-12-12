package goscan

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/syntax"
)

// nth finds the n-th (from 0) whole-word occurrence of word in src.
func nth(src, word string, n int) int {
	isw := func(b byte) bool {
		return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
	}
	for i, from := 0, 0; ; {
		k := strings.Index(src[from:], word)
		if k < 0 {
			return -1
		}
		k += from
		from = k + 1
		if (k > 0 && isw(src[k-1])) || (k+len(word) < len(src) && isw(src[k+len(word)])) {
			continue
		}
		if i == n {
			return k
		}
		i++
	}
}

func classAt(spans []syntax.Span, at int) syntax.Class {
	for _, sp := range spans {
		if sp.From <= at && at < sp.To {
			return sp.Class
		}
	}
	return syntax.Plain
}

type want struct {
	word string
	n    int
	c    syntax.Class
}

const (
	P = syntax.Plain
	T = syntax.Type
	F = syntax.Func
	D = syntax.Field
	K = syntax.Keyword
)

func check(t *testing.T, name, src string, ws []want) {
	t.Helper()
	_, spans := scan(t, src)
	for _, w := range ws {
		at := nth(src, w.word, w.n)
		if at < 0 {
			t.Fatalf("%s: no %q #%d", name, w.word, w.n)
		}
		if got := classAt(spans, at); got != w.c {
			t.Errorf("%s: %q #%d: class %d, want %d", name, w.word, w.n, got, w.c)
		}
	}
}

const sample = `package p

import "fmt"

type List[T any] struct {
	Inner
	items []T ` + "`json:\"items\"`" + `
	n     *pkg.Count
}

func (l *List[T]) Push(v T) int {
	l.items = append(l.items, v)
	x := Point{X: 1}
	y := float64(l.n.Get())
	b := []byte("s")
	fmt.Println(x, y, b, nil)
	var w io.Writer
	_ = w.(Stringer)
	goto Done
Done:
	return len(l.items)
}
`

func TestNameClasses(t *testing.T) {
	ws := []want{
		{"List", 0, T}, {"T", 0, T}, {"any", 0, T}, {"Inner", 0, T}, {"items", 0, D}, {"T", 1, T},
		{"items", 1, syntax.String}, // the struct tag
		{"n", 0, D}, {"pkg", 0, P}, {"Count", 0, T},
		{"l", 0, P}, {"List", 1, T}, {"T", 2, T}, {"Push", 0, F}, {"v", 0, P}, {"T", 3, T}, {"int", 0, T},
		{"items", 2, D}, {"append", 0, F}, {"Point", 0, T}, {"X", 0, D}, {"float64", 0, T}, {"Get", 0, F},
		{"n", 1, D}, {"byte", 0, T}, {"fmt", 1, P}, {"Println", 0, F}, {"nil", 0, K}, {"io", 0, P},
		{"Writer", 0, T}, {"Stringer", 0, T}, {"Done", 0, P}, {"Done", 1, P}, {"len", 0, F},
	}
	check(t, "parsed", sample, ws)
	// The package clause broken: the parser places nothing, and names get
	// the per-line rules only (no type is guessed).
	broken := strings.Replace(sample, "package p", "packag p", 1)
	check(t, "per-line", broken, []want{
		{"List", 0, T}, {"T", 1, P}, {"Count", 0, D}, {"pkg", 0, P}, {"Push", 0, F}, {"v", 0, P},
		{"int", 0, P}, {"items", 2, D}, {"append", 0, F}, {"Point", 0, P}, {"Get", 0, F},
		{"Println", 0, F}, {"fmt", 1, P}, {"Done", 0, P}, {"nil", 0, K}, {"len", 0, F},
	})
	// A half-typed line in a body: the rest of the file keeps its classes.
	half := strings.Replace(sample, "\tgoto Done", "\tz := l.items[\n\tgoto Done", 1) + "\nfunc (q Queue) Pop() Item { return q.head }\n"
	check(t, "half-typed", half, []want{
		{"Push", 0, F}, {"Println", 0, F}, {"Queue", 0, T}, {"Pop", 0, F}, {"Item", 0, T}, {"head", 0, D},
	})
}

func TestSlowestScan(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	var b strings.Builder
	b.WriteString(sample)
	for i := 0; b.Len() < 180_000; i++ {
		fmt.Fprintf(&b, "\nfunc (s *S%d) M%d(a int, p *pkg.T) (Out, error) {\n\tv := Thing{Name: s.name, N: a}\n\tif v.ok {\n\t\treturn v.Do(p), nil\n\t}\n\treturn Out{}, fmt.Errorf(\"no %%d\", a)\n}\n", i, i)
	}
	src := b.String()
	for _, s := range []string{src, "packag x" + src[9:], src[:len(src)/2] + "\tfoo := bar(x,\n" + src[len(src)/2:]} {
		best := time.Hour
		for range 5 {
			t0 := time.Now()
			scan(t, s)
			best = min(best, time.Since(t0))
		}
		t.Logf("%d lines: %v", strings.Count(s, "\n"), best)
		if best > 20*time.Millisecond {
			t.Errorf("scan of %d bytes took %v", len(s), best)
		}
	}
}
