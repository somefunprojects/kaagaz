package ui

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/view"
)

// The attack: each combination of zero and non-zero counts, long numbers,
// each verdict, at each size and width, laid out as the header lays it out.
func TestEveryCountsHeaderSaysWhatItFolds(t *testing.T) {
	moved := claim.ChangedSinceLoaded
	verdicts := []struct {
		words string
		warns []string // the first outranks the next
	}{
		{claim.Unconfirmed, nil}, {"reloading…", nil}, {claim.Unconfirmed + " · reloading…", nil},
		{claim.NotReloadedShort, []string{claim.NotReloadedShort}},
		{claim.NotReloadedShort + " · reloading…", []string{claim.NotReloadedShort}},
		{moved, []string{moved}}, {moved + " · reloading…", []string{moved}},
		{tornWords, []string{tornWords}}, {tornWords + " · " + moved, []string{tornWords, moved}},
	}
	var sh sizeShaper
	for _, big := range []int{1, 37, 123456} {
		for mask := range 16 { // R115: four counts (was 32, five with marked unread)
			n := func(bit int) int {
				if mask&(1<<bit) != 0 {
					return big
				}
				return 0
			}
			counts := claim.Marks(n(0), n(1), n(2), n(3))
			weighty := []string{}
			for _, p := range strings.Split(counts, " · ") {
				if !strings.HasPrefix(p, "0 ") && (strings.HasSuffix(p, " open") || strings.HasSuffix(p, " lapsed")) {
					weighty = append(weighty, p)
				}
			}
			for _, v := range verdicts {
				cov := counts + " · " + v.words
				all := strings.Split(cov, " · ")
				k := view.Counter{Text: cov}
				k.Alts, k.Warn = coverageForms(cov, counts)
				if k.Warn != (v.warns != nil) {
					t.Fatalf("%q: warn %v", cov, k.Warn)
				}
				for _, f := range k.Alts {
					said := strings.Split(f, " · ")
					last := said[len(said)-1]
					said = said[:len(said)-1]
					if last != "+"+strconv.Itoa(len(all)-len(said)) {
						t.Fatalf("%q: the form %q does not say how many it folds", cov, f)
					}
					zero, counted := false, false
					for _, p := range said {
						i := slices.Index(all, p)
						if i < 0 {
							t.Fatalf("%q: the form %q has words of its own", cov, f)
						}
						zero = zero || strings.HasPrefix(p, "0 ")
						counted = counted || i < len(strings.Split(counts, " · "))
					}
					for _, w := range weighty {
						if !slices.Contains(said, w) && counted {
							t.Fatalf("%q: the form %q folds %q and keeps another count", cov, f, w)
						}
						if !slices.Contains(said, w) && zero {
							t.Fatalf("%q: the form %q keeps a zero over %q", cov, f, w)
						}
					}
					for i, w := range v.warns {
						if slices.Contains(said, w) {
							continue
						}
						if i == 0 || counted {
							t.Fatalf("%q: the form %q folds the warning %q", cov, f, w)
						}
					}
				}
				for _, size := range []float32{10, 14, 18, 25, 32} {
					th := view.Theme{Code: port.FontSpec{Size: size}}.Resolve()
					small, name := th.UI(view.StepSmall, 400), th.UI(view.StepUI, 600)
					m := func(s string, strong, counter bool) float32 {
						f := small
						if !counter {
							f = name
						}
						return sh.ShapeLine(s, []port.FontRun{{Len: len(s), Font: f}}).Width
					}
					for _, win := range []float32{320, 800, 1000, 1280} {
						for _, w := range []float32{win, win / 2} {
							if w < 6*th.Space.Side {
								continue // narrower than the divider leaves a pane
							}
							l := view.LayoutHeader(&th, w, view.HeaderSpec{Title: "Review of the change", Help: true,
								Counters: []view.Counter{k, {Text: "a passing message", Quiet: true}}}, m)
							marked := slices.ContainsFunc(l.Counters, func(p view.Placed) bool {
								return p.Of == -1 || p.Of == 0 && (p.Text == cov || slices.Contains(k.Alts, p.Text))
							})
							if !marked {
								t.Fatalf("%q at %v in %v: folded and nothing says so: %+v", cov, size, w, l)
							}
							for _, p := range l.Counters {
								if p.X < 0 || p.X+p.W > w+0.5 {
									t.Fatalf("%q at %v in %v: %q is off the row", cov, size, w, p.Text)
								}
								if l.Title.W > 0 && p.X < l.Title.X+l.Title.W {
									t.Fatalf("%q at %v in %v: %q is on the name %q", cov, size, w, p.Text, l.Title.Text)
								}
							}
						}
					}
				}
			}
		}
	}
}
