package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (rev-tabs-b): results lists' folds: find into a folded file;
// the fold cell's hit area (the front's ruling for the fix round).

const revAGo = "package a\n\nfunc One() {}\n\nfunc AlphaOnly() {}\n\nfunc Three() {}\n"
const revBGo = "package a\n\nfunc One() {}\n\nfunc BetaOnly() {}\n\nfunc Three() {}\n"

func revTabsBRig(t *testing.T) *defRig {
	r := newDefRigOf(t, map[string]string{"a.go": revAGo, "b.go": revBGo})
	r.showHits(refLine("a.go", 5), refLine("b.go", 5))
	return r
}

// Find in the list for text that is only in a folded file: it must not
// say "no match" as if the list did not hold it (a fold never hides
// without a word): it finds it (opening the file) or names the folds.
func TestRevTabsBFindOnlyInAFoldedFile(t *testing.T) {
	r := revTabsBRig(t)
	r.mbPoint("BetaOnly")
	r.w.listResults().m.FoldHead(mbID(t, r, "file|a.go"))
	r.frame()
	r.w.Run(r.h, CmdFind)
	r.frame()
	r.typeText("AlphaOnly")
	r.frame()
	r.w.Run(r.h, CmdFindNext)
	r.frame()
	r.frame()
	said := strings.ToLower(r.w.Message() + " " + strings.Join(r.w.Hints(), " ") + " " + r.w.FindCount())
	if r.w.listResults().m.Folded("file|a.go") && !strings.Contains(said, "fold") {
		t.Fatalf("find for text only in a folded file: a.go stays folded and nothing names the fold: %q", said)
	}
}

// The front's ruling for the fold cell (fix round), on results heads: at
// least 20 px wide and the head's full height, and in the same place on a
// group heading and a file head (the cell's middle at one x). Found by its
// action, so it survives the move.
func TestRevTabsBResultsFoldCellHitArea(t *testing.T) {
	for _, width := range []float32{1200, 420} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			r := revTabsBRig(t)
			r.size.X = width
			r.frame()
			r.frame()
			var xs []float32
			for _, k := range []string{"group|Code", "file|a.go"} {
				id := mbID(t, r, k)
				fp := foldPoint(t, r, id)
				xs = append(xs, fp.X)
				rc, _ := r.w.listResults().list.ItemRect(id)
				top, bottom := r.w.reviewRect().Min.Y+rc.Min.Y+1, r.w.reviewRect().Min.Y+rc.Max.Y-1
				for _, p := range []struct {
					name string
					at   port.Point
				}{
					{"left of middle", port.Point{X: fp.X - 9, Y: fp.Y}},
					{"right of middle", port.Point{X: fp.X + 9, Y: fp.Y}},
					{"top row", port.Point{X: fp.X, Y: top}},
					{"bottom row", port.Point{X: fp.X, Y: bottom}},
				} {
					r.press(p.at, 0)
					r.frame()
					if !r.w.listResults().m.Folded(k) {
						t.Errorf("%s: a press %s of the fold cell did not fold it", k, p.name)
						continue
					}
					if strings.HasPrefix(k, "file|") {
						r.press(foldPoint(t, r, id), 0) // open again (piece 12: file head path opens file, caret unfolds)
					} else {
						r.press(mbHeadPoint(t, r, id), 0) // open again
					}
					r.frame()
					fp = foldPoint(t, r, id)
				}
			}
			if d := xs[0] - xs[1]; d > 1 || d < -1 {
				t.Errorf("the fold cell is at x %v on the group heading and %v on the file head", xs[0], xs[1])
			}
		})
	}
}
