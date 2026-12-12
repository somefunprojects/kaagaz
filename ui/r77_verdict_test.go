package ui

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

// R77, as R61: after a failed reload the header claims no completeness,
// through the look and the retry, until a load is back.
func TestR77NoVerdictOverAFailedReload(t *testing.T) {
	for _, width := range []float32{320, 800, 1280} {
		for _, base := range []string{"auto", "commit"} {
			for _, items := range []int{0, 2} {
				t.Run(strconv.Itoa(int(width))+"/"+base+"/"+strconv.Itoa(items), func(t *testing.T) {
					r := newR77(t, func(r *r77Rig) {
						if base == "commit" {
							r.o.Base = r.commit
						}
					})
					if items > 0 {
						r.change(items)
						r.reload()
					}
					r.w.setFocus(r.s.h, paneRight)
					r.s.size.X = width
					r.s.settle()
					none := func(when string) {
						t.Helper()
						r.w.msgAt = time.Now().Add(-msgFor - time.Hour)
						var c inkCanvas
						c.frame(r.s)
						cov, _ := r.w.Coverage()
						said := []string{cov}
						for _, run := range c.runs {
							said = append(said, run.text)
						}
						for _, s := range said {
							if strings.Contains(s, "proved complete") || strings.Contains(s, "complete as far") {
								t.Errorf("%s: %q", when, s)
							}
						}
						if !strings.Contains(cov, "not reloaded") {
							t.Errorf("%s: the header does not say it: %q", when, cov)
						}
					}
					r.w.mu.Lock()
					r.w.rvRes = &rvResult{err: errors.New("the disk is gone")}
					r.w.mu.Unlock()
					r.s.frame()
					none("as it failed")
					r.s.settle()
					none("at rest")
					hold := make(chan struct{})
					testHookTreeRead = func() { <-hold }
					defer func() { testHookTreeRead = nil }()
					r.w.Run(r.s.h, CmdReviewReload)
					r.s.until("the retry", func() bool { return r.w.rv.loading })
					none("retrying")
					close(hold)
					r.s.settle()
					want := " open" // the counts back, and no verdict (editor speak, 2026-12-01: the base is named apart)
					if cov, _ := r.w.Coverage(); !strings.Contains(cov, want) || strings.Contains(cov, "not reloaded") {
						t.Errorf("reloaded, the verdict is not back: %q", cov)
					}
				})
			}
		}
	}
}
