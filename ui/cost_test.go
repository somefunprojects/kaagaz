package ui

import (
	"fmt"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// The cost rule of bookview.go: per keystroke and frame, the work on
// comments does not grow with the length of the unsaved history. Checked by
// counting (Book.List calls, edits walked), which does not flake, over
// history length and comment count; and by time, loosely.
func TestCommentCostDoesNotGrowWithHistory(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("wall-clock bound; runs in scripts/check full")
	}
	type key struct{ n, h int }
	med := map[key]time.Duration{}
	for _, n := range []int{30, 300} {
		for _, h := range []int{200, 4000} {
			l, _ := newLoop(t)
			s := newSurface(t, l.W)
			s.settle()
			tv := l.W.FileEditor().TextView()
			lines := tv.Text.LineCount()
			for i := 0; i < n; i++ {
				ln := i % (lines - 1)
				a, b := tv.Text.LineStart(ln), tv.Text.LineEnd(ln)
				if a == b {
					b = a + 1 // an empty line: comment on its newline
				}
				sel := comments.Selection{Rev: uint64(tv.Rev), Start: a, End: b, Quote: tv.Text.Slice(a, b).String()}
				if _, err := l.Book.Add(Sample, sel, fmt.Sprintf("c%d", i), comments.Human); err != nil {
					t.Fatal(err)
				}
			}
			s.settle() // the Book was changed behind the workspace's back: poll notices
			if got := len(l.W.CommentRanges()); got != n {
				t.Fatalf("n=%d: %d ranges painted", n, got)
			}
			d := s.driver()
			d.GoTo("func Dist")
			for i := 0; i < h; i++ {
				d.Type("x")
				if i%500 == 0 {
					s.frame()
				}
			}
			s.frame()
			reads, carried := l.W.bookReads, l.W.carried
			const k = 40
			var ds []time.Duration
			for i := 0; i < k; i++ {
				t0 := time.Now()
				d.Type("y")
				s.frame()
				ds = append(ds, time.Since(t0))
			}
			if r := l.W.bookReads - reads; r != 0 {
				t.Errorf("n=%d h=%d: %d Book.List calls while typing, want 0", n, h, r)
			}
			per := float64(l.W.carried-carried) / k
			if per > float64(n)+1 {
				t.Errorf("n=%d h=%d: %.1f edits walked per keystroke, want at most one per comment (%d)", n, h, per, n)
			}
			sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
			med[key{n, h}] = ds[k/2]
			t.Logf("comments=%3d history=%4d: keystroke+frame median %v, edits walked per keystroke %.0f", n, h, ds[k/2], per)

			// the ranges carried edit by edit are where the Book puts them
			var mine, book [][2]int
			mine = l.W.CommentRanges()
			for _, v := range l.Book.List(Sample) {
				book = append(book, [2]int{v.Start, v.End})
			}
			sortRanges(mine)
			sortRanges(book)
			if !slices.Equal(mine, book) {
				t.Errorf("n=%d h=%d: carried ranges differ from the Book's:\n%v\n%v", n, h, mine, book)
			}
			l.Close()
		}
	}
	for _, n := range []int{30, 300} {
		short, long := med[key{n, 200}], med[key{n, 4000}]
		if long > 3*short+loadbudget.Budget(2*time.Millisecond) {
			t.Errorf("n=%d: a keystroke+frame takes %v after 4000 edits, %v after 200: it grows with history", n, long, short)
		}
	}
}

func sortRanges(r [][2]int) {
	sort.Slice(r, func(i, j int) bool { return r[i][0] < r[j][0] || r[i][0] == r[j][0] && r[i][1] < r[j][1] })
}
