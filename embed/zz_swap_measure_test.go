package embed

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestSwapMeasure times an editor swap on one StateDir (R111): from Close
// (or Sleep) of the old editor to New of the next returning, and to its
// state loaded (ready), with a few open documents, a comment and a mark.
// A measurement, not a check: runs only with KGZ_SWAP_MEASURE=1.
func TestSwapMeasure(t *testing.T) {
	if os.Getenv("KGZ_SWAP_MEASURE") != "1" {
		t.Skip("measurement: KGZ_SWAP_MEASURE=1")
	}
	for _, how := range []string{"Close", "Sleep"} {
		var newDur, loadDur []time.Duration
		for i := range 20 {
			root, dir := stateRoot(t)
			writeFile(t, root, "b.go", lines(200, "var b%d = 0"))
			writeFile(t, root, "d.go", lines(200, "var d%d = 0"))
			o := Options{Root: root, StateDir: dir}
			r := newRig(t, o)
			r.open("a.go", Lines{})
			r.open("b.go", Lines{})
			r.open("d.go", Lines{})
			r.settle()
			if _, err := r.ed.bk().Add("a.go", comments.Selection{Start: 0, End: 5, Quote: "packa"}, "a comment", comments.Human); err != nil {
				t.Fatal(err)
			}
			if err := r.ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{byte(i + 1)}, Title: "m"}); err != nil {
				t.Fatal(err)
			}
			t0 := time.Now()
			if how == "Close" {
				if err := r.ed.Close(); err != nil {
					t.Fatalf("%s: %v", how, err)
				}
			} else if err := r.ed.Sleep(); err != nil {
				t.Fatalf("%s: %v", how, err)
			}
			r2 := newRig(t, o)
			newDur = append(newDur, time.Since(t0))
			<-r2.ed.ready
			loadDur = append(loadDur, time.Since(t0))
		}
		med := func(d []time.Duration) (time.Duration, time.Duration) {
			s := slices.Clone(d)
			slices.Sort(s)
			return s[len(s)/2], s[len(s)-1]
		}
		nm, nx := med(newDur)
		lm, lx := med(loadDur)
		t.Logf("SWAP %s: New returned median %v max %v; state loaded median %v max %v (20 runs)", how,
			nm.Round(time.Millisecond), nx.Round(time.Millisecond), lm.Round(time.Millisecond), lx.Round(time.Millisecond))
	}
}
