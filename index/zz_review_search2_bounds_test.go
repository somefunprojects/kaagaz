package index_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/internal/fixture"
)

// TestZZReviewSearch2IgnoreCaseLiteralBounded: DECISIONS says literal
// search keeps memory bounded by the cut ("Literal search does not"
// collect a file's offsets). But a UTF-8 literal ignoring case (the
// common case-insensitive search) goes through regexp FindAllIndex, which
// allocates every match of a file at once. A 256 KB file of "a" searched for
// "a" ignoring case with Limit 10 must allocate about as much as the
// case-sensitive search, not tens of bytes per match. Counts stay exact.
func TestZZReviewSearch2IgnoreCaseLiteralBounded(t *testing.T) {
	const n = 256 << 10
	root := filepath.Join(t.TempDir(), "r")
	fixture.MainRepo(t, root)
	fixture.Write(t, root, map[string]string{"a.txt": strings.Repeat(strings.Repeat("a", 99)+"\n", n/100)})
	s := snap(t, root)
	want := (n / 100) * 99
	for _, q := range []index.Query{
		{Pattern: "a", Limit: 10},
		{Pattern: "a", IgnoreCase: true, Limit: 10},
		{Pattern: "A", IgnoreCase: true, Limit: 10},
	} {
		var r *index.Result
		a := allocs(func() {
			var err error
			if r, err = index.Text(context.Background(), s, q); err != nil {
				t.Fatal(err)
			}
		})
		if r.Counts[index.GroupCode] != want || len(r.Hits) != 10 {
			t.Errorf("%+v: counts %v hits %d, want %d and 10", q, r.Counts, len(r.Hits), want)
		}
		if a > 8<<20 {
			t.Errorf("%+v: %d matches with Limit 10 allocated %d MB (bound 8 MB, 32x the file)", q, want, a>>20)
		}
	}
}
