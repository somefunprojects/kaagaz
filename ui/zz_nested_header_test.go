package ui

// Review of R117 B "nested not blocking" (df4a2c242): attacks 2-4 at the
// ui level. Promise: a nested repository (or a stray .git) is shown, outside
// the count; the header says "N not examined" (never "0 not examined"), and
// done does not wait on it.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// With everything markable ticked, the review is done everywhere the
// reader is told a count: the Summary, the header, and the lanes' bars (a
// lane of 2 items with 1 not examined must not read 1 of 2 for ever).
func TestZZNestedDoneEverywhere(t *testing.T) {
	r := newR77(t, nil)
	d := filepath.Join(r.o.Root, "sub")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, d, "init", "-q")
	r.write("sub/s.txt", "s\n")
	r.write("f1.txt", "two\n")
	r.reload()
	for _, it := range r.w.rv.shown.Items {
		if it.Unmarkable == "" {
			if err := r.w.rv.sess.Mark(it.Content); err != nil {
				t.Fatalf("mark %s: %v", it.NewPath, err)
			}
		}
	}
	r.w.refreshReview()
	r.s.settle()
	s := r.w.Summary()
	if !s.Complete || s.Reviewed != s.Total || s.Total == 0 {
		t.Errorf("Summary %+v: want every counted item reviewed", s)
	}
	cov := zzNestHeaderX(r)
	if !strings.Contains(cov, " · 0 open") || !strings.Contains(cov, " · 1 not examined") || strings.Contains(cov, "not markable") {
		t.Errorf("header %q, want 0 open, 1 not examined, nothing not markable", cov)
	}
	var done, total int
	for _, seg := range r.w.laneSegs() {
		done += seg.done
		total += seg.total
	}
	if done != total {
		t.Errorf("lanes read %d of %d, the review is done", done, total)
	}
	for _, it := range r.w.rv.shown.Items {
		if it.Unmarkable != "" && it.State != reviewdoc.Unmarkable {
			t.Errorf("%s: state %v", it.NewPath, it.State)
		}
	}
}

func zzNestHeaderX(r *r77Rig) string {
	cov, _ := r.w.coverage()
	return cov
}
