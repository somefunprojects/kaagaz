//go:build scrolllockprobe

package ui

// Probes of the scroll-lock hunt (run with -tags scrolllockprobe): ticks top
// to bottom, the scrollbar's thumb released outside the pane, and random
// sequences (ticks, folds, order toggles, agent edits, resizes, deletions)
// all reached the end on editor aa97a4201 with wheel steps of 6-40 px.

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Scroll-lock hunt (owner: "There is some case where a scroll can lock me
// from scrolling down during review even when there are items below").
// Property: after any sequence of what he does in a review pane, wheeling
// down reaches the last item's last row.

func slZ(n int) string {
	var b strings.Builder
	b.WriteString("package a\n\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "func Z%d() int { return %d }\n\n", i, i)
	}
	return b.String()
}

func slLoop(t *testing.T, files map[string]string, open string) *Loop {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: open, Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
	})
	t.Cleanup(func() { l.Close() })
	return l
}

func newSLPane(t *testing.T, size port.Point, files map[string]string, open string, edits func(d *Driver)) *slPane {
	l := slLoop(t, files, open)
	s := newSurface(t, l.W)
	s.size = size
	d := s.driver()
	s.settle()
	edits(d)
	d.Chord('S', 0)
	s.until("items", func() bool { return l.W.Summary().Total >= 1 && !l.W.Busy() })
	s.settle()
	p := &slPane{t: t, w: l.W, s: s, d: d}
	if !visible(l.W.reviewRect()) {
		t.Fatalf("no review pane: %v", l.W.reviewRect())
	}
	return p
}

func slEditZ(d *Driver, funcs ...int) {
	for _, k := range funcs {
		d.GoTo(fmt.Sprintf("func Z%d(", k))
		d.Type(fmt.Sprintf("// change %d\n// more %d\n", k, k))
	}
}

func TestZZScrollLockProbeTicks(t *testing.T) {
	for _, size := range []port.Point{{X: 1100, Y: 400}, {X: 700, Y: 300}, {X: 1100, Y: 900}} {
		for _, step := range []float32{6, 40} {
			t.Run(fmt.Sprintf("%vx%v/step%v", size.X, size.Y, step), func(t *testing.T) {
				p := newSLPane(t, size, map[string]string{"z.go": slZ(60)}, "z.go", func(d *Driver) {
					slEditZ(d, 3, 10, 17, 24, 31, 38, 45, 52, 59)
				})
				heads := p.w.codeHeads()
				if len(heads) < 5 {
					t.Fatalf("premise: %d items", len(heads))
				}
				p.toEnd("fresh", step)
				p.toTop()
				// tick items top to bottom as he reads: each mark pressed where painted
				for k := 1; k <= len(heads); k++ {
					var hist []string
					for range 3000 {
						if _, ok := p.w.CodeMarkPoint(k); ok {
							break
						}
						hist = append(hist, p.state())
						p.wheel(step)
						if n := len(hist); n > 4 && hist[n-1] == p.state() && hist[n-2] == hist[n-1] && hist[n-3] == hist[n-1] {
							break
						}
					}
					pt, ok := p.w.CodeMarkPoint(k)
					if !ok {
						lu, _ := p.lastUnfolded()
						r, rok := p.list().ItemRect(lu)
						t.Fatalf("item %d's mark never came into view (top %s; atEnd %v; last unfolded %d rect %v %v; pane %v; heads %v; vis %v)\nhistory %v\n%s", k, p.state(), p.atEnd(), lu, r, rok, p.w.reviewRect(), heads, p.list().Visible(), hist[max(0, len(hist)-60):], strings.Join(p.list().Dump(), "\n"))
					}
					p.d.Click(pt, 1)
					p.s.frame()
					p.s.frame()
					p.toEnd(fmt.Sprintf("after ticking item %d", k), step)
					p.toTop()
					p.wheel(step * float32(k))
				}
			})
		}
	}
}

// laneAt finds a point in the review list's scrollbar lane (window coordinates).
func (p *slPane) laneAt() (port.Point, bool) {
	rv := p.w.reviewRect()
	l := p.list()
	for x := float32(rv.Dx()) - 1; x > float32(rv.Dx())-30; x-- {
		for y := float32(4); y < float32(rv.Dy())-4; y += 4 {
			if l.InLane(port.Point{X: x, Y: y}) {
				return port.Point{X: rv.Min.X + x, Y: rv.Min.Y + y}, true
			}
		}
	}
	return port.Point{}, false
}

func TestZZScrollLockProbeLane(t *testing.T) {
	for _, where := range []string{"inside", "file-pane", "below-window"} {
		t.Run(where, func(t *testing.T) {
			p := newSLPane(t, port.Point{X: 1100, Y: 400}, map[string]string{"z.go": slZ(60)}, "z.go", func(d *Driver) {
				slEditZ(d, 3, 10, 17, 24, 31, 38, 45, 52, 59)
			})
			at, ok := p.laneAt()
			if !ok {
				t.Fatal("premise: no lane")
			}
			p.s.w.Event(p.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1, Button: port.ButtonPrimary})
			p.s.frame()
			to := port.Point{X: at.X, Y: at.Y + 30}
			p.s.w.Event(p.s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: to, Button: port.ButtonPrimary})
			p.s.frame()
			rel := to
			switch where {
			case "file-pane":
				fr := p.w.fileRect()
				rel = port.Point{X: fr.Min.X + 40, Y: fr.Min.Y + 40}
				p.s.w.Event(p.s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: rel, Button: port.ButtonPrimary})
				p.s.frame()
			case "below-window":
				rel = port.Point{X: at.X, Y: p.s.size.Y + 50}
				p.s.w.Event(p.s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: rel, Button: port.ButtonPrimary})
				p.s.frame()
			}
			p.s.w.Event(p.s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: rel, Button: port.ButtonPrimary})
			p.s.frame()
			if _, held := p.list().Dragging(); held {
				t.Errorf("the thumb is still held after the release (%s)", where)
			}
			p.toTop()
			p.toEnd("after a lane drag released "+where, 6)
		})
	}
}

func TestZZScrollLockProbeRandom(t *testing.T) {
	for seed := int64(1); seed <= 24; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rng := rand.New(rand.NewSource(seed))
			sizes := []port.Point{{X: 1100, Y: 400}, {X: 640, Y: 300}, {X: 1100, Y: 800}, {X: 520, Y: 360}}
			size := sizes[rng.Intn(len(sizes))]
			p := newSLPane(t, size, map[string]string{"z.go": slZ(80)}, "z.go", func(d *Driver) {
				for _, k := range []int{3, 11, 19, 27, 35, 43, 51, 59, 67, 75} {
					if rng.Intn(3) == 0 { // a deletion: removed rows
						d.Select(fmt.Sprintf("func Z%d() int { return %d }\n\nfunc Z%d", k, k, k+1))
						d.Key(port.KeyBackspace, 0)
						d.Type(fmt.Sprintf("func Z%d", k+1))
					} else {
						d.GoTo(fmt.Sprintf("func Z%d(", k))
						d.Type(strings.Repeat(fmt.Sprintf("// change %d\n", k), 1+rng.Intn(12)))
					}
				}
			})
			var log []string
			for op := range 30 {
				heads := p.w.codeHeads()
				var vis []int
				for k := 1; k <= len(heads); k++ {
					if _, ok := p.w.CodeMarkPoint(k); ok {
						vis = append(vis, k)
					}
				}
				switch rng.Intn(10) {
				case 0, 1, 2:
					dy := float32(rng.Intn(400) - 120)
					p.wheel(dy)
					log = append(log, fmt.Sprintf("wheel %v", dy))
				case 3, 4:
					if len(vis) > 0 {
						k := vis[rng.Intn(len(vis))]
						pt, _ := p.w.CodeMarkPoint(k)
						p.click(pt)
						log = append(log, fmt.Sprintf("tick %d", k))
					}
				case 5:
					if len(vis) > 0 {
						k := vis[rng.Intn(len(vis))]
						if pt, ok := p.w.CodeActionPoint(k, "fold"); ok {
							p.click(pt)
							log = append(log, fmt.Sprintf("fold %d", k))
						}
					}
				case 6:
					if len(vis) > 0 {
						k := vis[rng.Intn(len(vis))]
						if pt, ok := p.w.CodeActionPoint(k, "claim"); ok {
							p.click(pt)
							log = append(log, fmt.Sprintf("more %d", k))
						}
					}
				case 7:
					id := CmdOrderByCalls
					if rng.Intn(2) == 0 {
						id = CmdOrderDefault
					}
					p.w.run(p.s.h, id)
					p.s.frame()
					log = append(log, id)
				case 8:
					ed := p.w.FileEditor()
					k := 1 + rng.Intn(80)
					old := fmt.Sprintf("return %d }", k)
					if i := strings.Index(ed.Text(), old); i >= 0 {
						ed.AgentReplace(i, i+len(old), fmt.Sprintf("return %d /* agent */ }", k))
						log = append(log, fmt.Sprintf("agent %d", k))
					}
					p.s.frame()
				case 9:
					p.s.size = sizes[rng.Intn(len(sizes))]
					p.s.frame()
					log = append(log, fmt.Sprintf("size %v", p.s.size))
				}
				p.s.frame()
				if op%3 == 2 {
					for range 5 {
						p.s.frame()
						time.Sleep(time.Millisecond)
					}
					what := fmt.Sprintf("seed %d after %s", seed, strings.Join(log, "; "))
					p.toEnd(what, 20)
					p.wheel(-float32(rng.Intn(3000)))
				}
			}
		})
	}
}
