package reviewdoc

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

// SMALL: gounits.Flow records "_" in Flow.Values for a blank var declaration
// ("var _ = ...") and Flow.Uses records Ref{"_", false} for blank discards
// in a function body ("_ = x"), so CallOrder hoists an unrelated "var _"
// before a function in the same directory that uses "_".
func TestZZHydCallOrderBlankVarNotHoistedBeforeUnrelatedFunc(t *testing.T) {
	mk := func(v int) tree {
		return tree{
			"p/a.go": []byte(fmt.Sprintf("package p\n\nfunc First() {\n\t_ = %d\n}\n", v)),
			"p/z.go": []byte(fmt.Sprintf("package p\n\nvar _ = %d\n", v)),
		}
	}
	s, err := Open(NewMemStore(), build(t, gounits.Split(synth(t, "base1", mk(1), mk(2)))), Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range CallOrder(s.Doc().Items) {
		if len(it.Decls) == 0 || it.Decls[0] == "package" {
			continue
		}
		got = append(got, strings.Join(it.Decls, "+"))
	}
	want := []string{"func First", "var _"}
	if !slices.Equal(got, want) {
		t.Fatalf("call order %q, want %q (blank var _ in z.go was hoisted before First() because First discards with _)", got, want)
	}
}
