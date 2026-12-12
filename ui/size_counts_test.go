package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The review header never shows part of the counts as all of them (R78,
// the manager's finding: "2 reviewed · 0 marked unread" at 18 in 1280 px,
// with "3 open · 1 lapsed" gone and nothing saying so).
func TestThePaintedReviewHeaderSaysWhatItFolds(t *testing.T) {
	_, r := playedLoop(t, 14)
	w := r.w
	w.setFocus(r.h, paneRight)
	r.settle()
	cov, _ := w.Coverage()
	if !strings.Contains(cov, " open") || !strings.Contains(cov, " lapsed") {
		t.Fatalf("premise: coverage %q", cov)
	}
	for _, size := range []float32{10, 14, 18, 25, 32} {
		r.size = port.Point{X: 1280, Y: 900}
		r.zoomTo(size)
		for _, width := range []float32{320, 800, 1000, 1280} {
			r.size = port.Point{X: width, Y: 900}
			r.settle()
			cov, _ := w.Coverage()
			all := strings.Split(cov, " · ")
			var said []string
			for _, run := range r.runs {
				if box := w.reviewTitleRect(); run.font.Size == w.uiFont.Size && in(box, port.Point{X: run.ink.Min.X, Y: (box.Min.Y + box.Max.Y) / 2}) && in(box, port.Point{X: run.ink.Min.X + 1, Y: run.ink.Max.Y - 1}) {
					said = append(said, run.text)
				}
			}
			at, words := fmt.Sprintf("at %v in %v", size, width), strings.Join(said, " | ")
			if slices.Contains(said, cov) {
				continue
			}
			if !strings.Contains(words, "+") {
				t.Errorf("%s: %q shows part of %q and no marker", at, words, cov)
			}
			zero, weighty := false, 0
			for _, p := range all {
				if strings.Contains(words, p) {
					zero = zero || strings.HasPrefix(p, "0 ")
					if strings.HasSuffix(p, " open") || strings.HasSuffix(p, " lapsed") {
						weighty++
					}
				}
			}
			if zero && weighty < 2 {
				t.Errorf("%s: %q keeps a zero count over open and lapsed", at, words)
			}
		}
	}
}
