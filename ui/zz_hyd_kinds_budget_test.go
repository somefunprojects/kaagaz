package ui

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/ui/mbuf"
)

// Generated-by-name Go files (*.pb.go, vendor/.../*.go) are already
// classGenerated without reading disk; reading them anyway burns the 32 MiB
// classTotalBytes budget and leaves subsequent ordinary Go files unclassified.
func TestZZHydKindsGeneratedFilesExhaustBudget(t *testing.T) {
	var xs []mbExcerpt
	var cols [][]int
	for i := range 33 {
		xs = append(xs, mbExcerpt{
			path:   fmt.Sprintf("gen/f%02d.pb.go", i),
			ranges: []mbuf.Lines{{First: 1, Last: 1}},
			hit:    true,
		})
		cols = append(cols, []int{1})
	}
	xs = append(xs, mbExcerpt{
		path:   "real.go",
		ranges: []mbuf.Lines{{First: 3, Last: 3}},
		hit:    true,
	})
	cols = append(cols, []int{4})

	pbSrc := bytes.Repeat([]byte("a"), classFileBytes)
	realSrc := []byte("package a\n\n// Foo\n")
	read := func(_ context.Context, name string, max int64) []byte {
		if name == "real.go" {
			return realSrc
		}
		if int64(len(pbSrc)) > max {
			return nil
		}
		return pbSrc
	}
	classHits(context.Background(), xs, cols, 3, read)
	if got := classOf("real.go", xs[len(xs)-1]); got != classText {
		t.Fatalf("real.go comment hit = %s, want Comments and Strings (budget exhausted by .pb.go files)", classNames[got])
	}
}
