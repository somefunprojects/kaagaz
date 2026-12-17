package ui

// rev-r75's outside findings, attacked: the count is on screen, whatever
// else failed, from 360 px up.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestR75TheOutsideCountIsSeen(t *testing.T) {
	hit := func(p string) wire.LookupHit { return wire.LookupHit{Path: p, Line: 3, Col: 6} }
	cases := []struct {
		name  string
		hits  []wire.LookupHit
		layer string
		dirty string
		n     int // outside
	}{
		{"none inside", nil, wire.LayerGopls, "", 3},
		{"one inside", []wire.LookupHit{hit("b.go")}, wire.LayerGopls, "", 1},
		{"several inside", []wire.LookupHit{hit("b.go"), hit("c.go")}, wire.LayerGopls, "", 1},
		{"one missing", []wire.LookupHit{hit("gone.go")}, wire.LayerGopls, "", 1},
		{"one of several missing", []wire.LookupHit{hit("b.go"), hit("gone.go")}, wire.LayerGopls, "", 1},
		{"several missing", []wire.LookupHit{hit("gone.go"), hit("gone_too.go")}, wire.LayerGopls, "", 12},
		{"one missing, one refused", []wire.LookupHit{hit("b.go"), hit("gone.go")}, wire.LayerIndex, "b.go", 2},
		{"changed", []wire.LookupHit{{Path: "b.go", Line: 3, Col: 6, Disk: [32]byte{1}}}, wire.LayerGopls, "", 1},
		{"two on one line", []wire.LookupHit{{Path: "b.go", Line: 3, Col: 1}, {Path: "b.go", Line: 3, Col: 6}}, wire.LayerIndex, "", 12},
		{"one of several refused", []wire.LookupHit{hit("b.go"), hit("c.go")}, wire.LayerIndex, "b.go", 12},
	}
	widths := []float32{360, 380, 400, 420, 440, 460, 480, 520, 640, 800, 960, 1100, 1280, 1600, 1920, 2400}
	if testing.Short() {
		widths = []float32{360, 420, 480, 800, 2400}
	}
	for _, c := range cases {
		for _, px := range widths {
			for _, with := range []string{"alone", "input before the next frame", "a conflict", "older open pending", "one pane"} {
				if with == "a conflict" && px != 360 && (testing.Short() || px != 480 && px != 800) {
					continue // each takes the disk check's two seconds
				}
				t.Run(fmt.Sprintf("%s/%v/%s", c.name, px, with), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						r := newDefRigOf(t, r74Files())
						r.size.X = px
						if with == "one pane" {
							r.w.cfg.Layout = LayoutFile
						}
						if c.dirty != "" {
							r.openTab(c.dirty)
							r.put(c.dirty, "", "// typed\n")
						}
						var warning []string
						if with == "a conflict" {
							d := r.w.tabs["a.go"].doc
							r.put("a.go", "", "// typed\n")
							r.g.Store.(*memStore).set(d.Path, "\x00\x01\x02 not text\x00") // not text: nothing to merge (R39)
							d.CheckDisk()
							synctest.Wait()
							time.Sleep(2100 * time.Millisecond)
							synctest.Wait()
							r.until("the conflict", func() bool {
								r.frame()
								_, warn := r.w.cur.ed.Notes()
								return warn
							})
							notes, _ := r.w.cur.ed.Notes()
							warning = append([]string{notes}, r.w.cur.ed.NotesAlts()...)
						}
						r.frame()
						if with == "older open pending" {
							gate := r.g.gate(r.w.cfg.Root + "/d.go")
							defer close(gate)
							if err := r.w.Open(r.h, "d.go", nil); err != nil {
								t.Fatal(err)
							}
						}
						a := r.click("Helper")
						hits := slices.Clone(c.hits)
						for i := range c.n {
							hits = append(hits, wire.LookupHit{Path: fmt.Sprintf("/usr/local/go/src/io/io%d.go", i), Line: 108, Col: 6, External: true})
						}
						a.answer <- wire.LookupResult{Layer: c.layer, Groups: []wire.HitGroup{{Hits: hits}}}
						r.until("the count", func() bool { r.frame(); return strings.Contains(r.w.Message(), "outside") })
						if with == "input before the next frame" {
							r.w.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: 20}})
						}
						paint := func() []string {
							r.frame()
							w := &wholeCanvas{testCanvas: &testCanvas{}}
							r.w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, w, testShaper{W: 8})
							return w.whole
						}
						whole := paint()
						count := fmt.Sprintf("%d outside", c.n)
						if !slices.ContainsFunc(whole, func(s string) bool {
							return strings.Contains(s, count) || strings.Contains(s, fmt.Sprintf("%d not shown: outside", c.n))
						}) {
							t.Fatalf("the count is not on screen: %q, painted whole %q", r.w.Message(), whole)
						}
						if len(warning) > 0 && r.w.cur.path == "a.go" { // still on screen, in some form, cut or whole
							r.c.keep = true
							r.frame()
							if !slices.ContainsFunc(r.c.texts, func(s string) bool { return slices.Contains(warning, s) }) {
								t.Fatalf("the conflict gave way: %q", r.c.texts)
							}
						}
					})
				})
			}
		}
	}
}
