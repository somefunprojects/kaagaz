package reviewcomp

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// R81N review 2 (ruling A, 2026-12-07): every line number the review shows
// is git's and the buffer's, "\n" only. A modified file whose base holds a
// lone CR before its change: the hunk header ("@@ base line N") and the
// item's place ("line N") must name the line git and the editor give the
// changed line, bytes.Count(base[:start], "\n")+1.
func TestZZR81NReview2HunkAndPlaceLinesAreGits(t *testing.T) {
	for _, c := range []struct{ base, now, at string }{
		{"a\rb\rc\nd\ne\n", "a\rb\rc\nd\nE\n", "e\n"},       // two lone CRs, then the change
		{"p\r\r\nq\r\nr\ns\n", "p\r\r\nq\r\nr\nS\n", "s\n"}, // \r\r\n and CRLF mixed
		{"\r\r\rx\ny\n", "\r\r\rx\nY\n", "y\n"},             // \r\r\r
	} {
		doc, bufs := buildReviewDoc(t, "f.txt", []byte(c.base), []byte(c.now))
		src := New(bufs)
		snap := src.Update(doc, Options{MaxFiles: 64})
		at := strings.LastIndex(c.base, c.at)
		want := bytes.Count([]byte(c.base[:at]), []byte{'\n'}) + 1
		hunk := regexp.MustCompile(`@@ base line (\d+)`)
		place := regexp.MustCompile(`^line (\d+)$`)
		seen := 0
		for i := range snap.Len() {
			vi := snap.Item(i)
			if vi.Head == nil {
				continue
			}
			for _, cell := range vi.Head.Cells {
				for _, re := range []*regexp.Regexp{hunk, place} {
					m := re.FindStringSubmatch(cell.Text)
					if m == nil {
						continue
					}
					seen++
					if n, _ := strconv.Atoi(m[1]); n != want {
						t.Errorf("base %q: head %q (kind %v) names line %d; git and the buffer put the change on line %d",
							c.base, cell.Text, vi.Head.Kind, n, want)
					}
				}
			}
		}
		if seen == 0 {
			var heads []string
			for i := range snap.Len() {
				if vi := snap.Item(i); vi.Head != nil && vi.Head.Kind != view.HeadFile {
					for _, cell := range vi.Head.Cells {
						heads = append(heads, cell.Text)
					}
				}
			}
			t.Fatalf("premise: base %q: no head names a line; heads %q", c.base, heads)
		}
		src.Close()
	}
}
