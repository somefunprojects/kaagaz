package ui

// rev-r75, promise 4: an outside hit beside inside ones is named in one
// sentence that is painted, never dropped silently.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

func revr75Outside() wire.LookupHit {
	return wire.LookupHit{Path: "/usr/local/go/src/io/io.go", Line: 108, Col: 6, External: true}
}

// BIG, new sentence: with one of the several inside unreadable, the count is
// appended to a many-line error that the header never has room for: the
// outside hit is dropped silently at every width.
func TestZZRevR75OutsideBesideAMissingOne(t *testing.T) {
	for _, px := range []float32{800, 1280, 1600, 2400} {
		t.Run(fmt.Sprint(px), func(t *testing.T) {
			r := newDefRigOf(t, r74Files())
			r.size.X = px
			r.frame()
			a := r.click("Helper")
			a.answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{
				{Path: "b.go", Line: 3, Col: 6},
				{Path: "removed_by_the_agent.go", Line: 3, Col: 6},
				revr75Outside(),
			}}}}
			r.settle()
			msg := r.w.Message()
			r.frame()
			c := &wholeCanvas{testCanvas: &testCanvas{}}
			r.seenWhole(msg) // a frame past the posted sentence
			r.w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, c, testShaper{W: 8})
			for _, x := range c.whole {
				if strings.Contains(x, "outside") {
					return
				}
			}
			t.Fatalf("the outside hit is named by no painted words (the strip holds %q)", msg)
		})
	}
}

// BIG, new sentence: at narrow widths the key line cuts the refusal at 55% of
// the window, and what is cut is the count appended to it.
func TestZZRevR75OutsideAtNarrowWidths(t *testing.T) {
	for _, c := range []struct {
		name string
		hits []wire.LookupHit
		want string
	}{
		{"changed", []wire.LookupHit{{Path: "b.go", Line: 3, Col: 6, Disk: [32]byte{1}}}, "not shown: changed, 1 outside"},
		{"two on one line", []wire.LookupHit{{Path: "b.go", Line: 3, Col: 1}, {Path: "b.go", Line: 3, Col: 6}}, "not shown: 2 on one line, 1 outside"},
	} {
		for _, px := range []float32{360, 420, 480} {
			t.Run(fmt.Sprintf("%s/%v", c.name, px), func(t *testing.T) {
				if c.name == "changed" && px == 480 || len(c.hits) > 1 && px == 360 {
					return // it fits with the count, or is cut without it too
				}
				r := newDefRigOf(t, r74Files())
				r.size.X = px
				r.frame()
				a := r.click("Helper")
				layer := wire.LayerGopls
				if len(c.hits) > 1 {
					layer = wire.LayerIndex
				}
				a.answer <- wire.LookupResult{Layer: layer, Groups: []wire.HitGroup{{Hits: append(c.hits, revr75Outside())}}}
				r.settle()
				if msg := r.w.Message(); msg != c.want {
					t.Fatalf("setup: %q", msg)
				}
				if !r.seenWhole(c.want) {
					t.Fatalf("%q is cut on the screen: the outside hit is not named", c.want)
				}
			})
		}
	}
}
