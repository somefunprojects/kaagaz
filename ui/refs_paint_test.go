package ui

// The class rule of a list answer's line (rev-nav-refs BIG 1 and 2): at
// any width, at small and large type, with one pane or two, one painted
// form holds, in this order, the count, "by name" when the index answered,
// and how many are not shown in all.

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// paintAt paints with glyphs cw wide (8: about 13 pt, 16: about 28 pt).
func (r *refsRig) paintAt(cw float32) []string {
	r.c.keep = true
	for range 2 {
		r.c.texts = r.c.texts[:0]
		r.w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, r.c, testShaper{W: cw})
	}
	return r.c.texts
}

var notShownRE = regexp.MustCompile(`(\d+) not shown`)

// holds reports whether t keeps the count n, "by name" (when byName) after
// it, and the not-shown numbers adding up to total.
func holds(t string, n int, byName bool, total int) bool {
	if !strings.HasPrefix(t, strconv.Itoa(n)+" ") {
		return false
	}
	if i := strings.Index(t, "by name"); byName != (i >= 0) {
		return false
	}
	sum := 0
	for _, m := range notShownRE.FindAllStringSubmatch(t, -1) {
		k, _ := strconv.Atoi(m[1])
		sum += k
	}
	return sum == total
}

func TestRefsLineClassRule(t *testing.T) {
	type drop struct {
		name             string
		changed, outside bool
		dropped          int
	}
	drops := []drop{
		{"none", false, false, 0},
		{"changed", true, false, 0},
		{"outside", false, true, 0},
		{"dropped", false, false, 4},
		{"all", true, true, 4},
	}
	for _, c := range []struct{ cmd, layer string }{
		{CmdReferences, wire.LayerGopls}, {CmdReferences, wire.LayerIndex}, {CmdImplementations, wire.LayerGopls}, // implementations: gopls alone
	} {
		cmd, layer := c.cmd, c.layer
		for _, dr := range drops {
			if dr.name == "none" && layer == wire.LayerGopls {
				continue // nothing to keep but the count: "3 references to Helper"
			}
			for _, onePane := range []bool{false, true} {
				for _, cw := range []float32{8, 16} {
					t.Run(fmt.Sprintf("%s/%s/%s/onePane=%v/glyph=%v", cmd, layer, dr.name, onePane, cw), func(t *testing.T) {
						r := newRefsRig(t, landFiles())
						if onePane {
							r.w.cfg.Layout = LayoutFile
						}
						a := r.run(cmd, "Helper")
						hits := []wire.LookupHit{useA, declB, declC}
						if dr.changed { // gopls's: refused at their binds, one on a shown line, one on a line of its own
							x, y := hit("b.go", 3, 7), hit("b.go", 5, 6)
							if layer == wire.LayerIndex { // the index's: in a file unsaved at the answer (its lines' bytes are checked by hash, which here are none)
								x, y = hit("d.go", 1, 1), hit("d.go", 1, 9)
								x.Stale, y.Stale = true, true
							}
							hits = append(hits, x, y)
						}
						v := goplsHits(hits...)
						v.Layer = layer
						if layer == wire.LayerIndex {
							v.Fallback = "gopls is starting"
						}
						total := 0
						if dr.outside {
							v.Outside, v.Dropped = 1, 1
							total++
						}
						if dr.dropped > 0 {
							v.Dropped += dr.dropped
							total += dr.dropped
						}
						if dr.changed {
							total += 2
						}
						a.answer <- v
						r.settle()
						floor := map[float32]float32{8: 320, 16: 640}[cw] // narrower: the shortest form is cut at its end (its count first); at 16, the index form below 640
						for _, px := range []float32{320, 400, 480, 640, 800, 1100, 1600} {
							r.size.X = px
							texts := r.paintAt(cw)
							ok := false
							for _, s := range texts {
								ok = ok || holds(s, 3, layer == wire.LayerIndex, total)
							}
							if !ok && px >= floor {
								t.Errorf("%v px: no painted form holds 3, by name %v, %d not shown (said %q); painted %q",
									px, layer == wire.LayerIndex, total, r.w.Message(), relevant(texts))
							}
						}
					})
				}
			}
		}
	}
}

func relevant(texts []string) (out []string) {
	for _, s := range texts {
		if strings.Contains(s, "shown") || strings.Contains(s, "ref") || strings.Contains(s, "name") {
			out = append(out, s)
		}
	}
	return out
}
