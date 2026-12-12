//go:build scrolllockprobe

package ui

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Round-2 probes of the scroll-lock hunt (run with -tags scrolllockprobe).
// R2Owner and R2Reload stop at the known end-of-document clamp (by design
// they report the first stop). NoSecondCause and Plain step over each such
// stop with one 25px wheel and fail only on a stop the clamp does not
// explain: none on editor aa97a4201 (call and rank order, Tests ticked and
// folded, folds on the way, a reload from 300 files to 30, panes 700x500 to
// 1400x1000). A run with many folds can meet no stop: folded items have no
// rows.

func (p *slPane) heads() string {
	snap := p.w.rv.code.src.Current()
	var b strings.Builder
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Head == nil {
			fmt.Fprintf(&b, "%d text folded=%v\n", it.ID, it.Folded)
			continue
		}
		var cs []string
		for _, c := range it.Head.Cells {
			cs = append(cs, fmt.Sprintf("%q/%s", c.Text, c.Action))
		}
		fmt.Fprintf(&b, "%d head kind=%v folded=%v %s\n", it.ID, it.Head.Kind, it.Folded, strings.Join(cs, " "))
	}
	return b.String()
}

func TestZZScrollLockR2Owner(t *testing.T) {
	for _, tc := range []struct {
		size  port.Point
		seed  int64
		calls bool
	}{
		{port.Point{X: 1100, Y: 700}, 1, true},
		{port.Point{X: 1100, Y: 900}, 2, true},
		{port.Point{X: 1400, Y: 1000}, 3, true},
		{port.Point{X: 1100, Y: 700}, 4, false},
	} {
		t.Run(fmt.Sprintf("%vx%v/%d/calls=%v", tc.size.X, tc.size.Y, tc.seed, tc.calls), func(t *testing.T) {
			rng := rand.New(rand.NewSource(tc.seed))
			p := slOwnerReview(t, tc.size, 24, 10, 4)
			if tc.calls {
				p.w.run(p.s.h, CmdOrderByCalls)
				p.s.settle()
				if !p.w.rv.byCalls {
					t.Fatal("premise: not in call order")
				}
			}
			// tick all tests (the lane's bulk mark), fold their section
			id, act, ok := p.headWith("markLane:", "Tests")
			if !ok {
				// the lane head's text is in its first cell
				t.Fatalf("premise: no Tests lane\n%s", p.heads())
			}
			if !p.press(id, act) {
				t.Fatal("premise: the Tests lane mark not pressable")
			}
			p.s.settle()
			if id, act, ok = p.headWith("section:", "Tests"); !ok || !p.press(id, act) {
				t.Fatalf("premise: the Tests section not foldable\n%s", p.heads())
			}
			p.s.settle()
			p.toTop()
			var log []string
			same := 0
			for i := range 6000 {
				if p.atEnd() {
					if i < 300 {
						t.Fatalf("premise: at the end after only %d wheels (%s); items %d\n%s", i, strings.Join(log, "; "), len(p.w.codeHeads()), p.stuckInfo())
					}
					return
				}
				// fold a function whose head is in the top third, now and then
				if rng.Intn(25) == 0 {
					rv := p.w.reviewRect()
					for k := 1; k <= len(p.w.codeHeads()); k++ {
						if pt, ok := p.w.CodeActionPoint(k, "fold"); ok && pt.Y < rv.Min.Y+float32(rv.Dy())/3 && pt.Y > rv.Min.Y+30 {
							p.click(pt)
							log = append(log, fmt.Sprintf("fold %d at wheel %d", k, i))
							break
						}
					}
				}
				before := p.state()
				step := float32(2 + rng.Intn(9))
				p.wheel(step)
				if p.state() == before {
					if same++; same >= 4 {
						t.Fatalf("stuck at wheel %d (%vpx); after %s\n%s", i, step, strings.Join(log, "; "), p.stuckInfo())
					}
				} else {
					same = 0
				}
			}
			t.Fatal("not at the end")
		})
	}
}

func TestZZScrollLockR2Reload(t *testing.T) {
	for _, seed := range []int64{1, 2, 3} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rng := rand.New(rand.NewSource(seed))
			// a months-old base: 300 files, 4 items each
			p := slOwnerReview(t, port.Point{X: 1100, Y: 900}, 240, 60, 4)
			big := len(p.w.codeHeads())
			p.w.run(p.s.h, CmdOrderByCalls)
			p.s.settle()
			for range 400 + rng.Intn(800) {
				p.wheel(float32(5 + rng.Intn(60)))
			}
			// merged main: the real diff, 30 files whose functions are the old ones
			// (the same files as the first load, their bytes unchanged on
			// disk: the rest now match the base and leave the diff)
			p.swap(func(i int) (string, string, string) {
				if i >= 24 {
					return slGoFile(i-24, 60, 4, true)
				}
				return slGoFile(i, 240, 4, false)
			}, 30)
			p.w.loadReview()
			p.s.settle()
			if n := len(p.w.codeHeads()); n >= big {
				t.Fatalf("premise: the reload did not shrink the review (%d items, was %d)", n, big)
			}
			for _, step := range []func() float32{func() float32 { return 40 }, func() float32 { return float32(2 + rng.Intn(9)) }} {
				if msg, eof := p.wheelDown(step, nil); msg != "" {
					if eof {
						t.Fatalf("after the reload (same cause, the end-of-document clamp): %s", msg)
					}
					t.Fatalf("after the reload, NEW CAUSE: %s", msg)
				}
				p.toTop()
			}
		})
	}
}

// wheelPastKnown is wheelDown that steps over each end-of-document stop
// (one wheel of 25px, more than a row) and reports only a stop that clamp
// does not explain; known counts the stops it stepped over.
func (p *slPane) wheelPastKnown(steps func() float32, every func(i int)) (newCause string, known int) {
	same := 0
	for i := range 20000 {
		if p.atEnd() {
			slTrace = append(slTrace, fmt.Sprintf("end after %d wheels, %d stops, items %d", i, known, len(p.w.codeHeads())))
			return "", known
		}
		if every != nil {
			every(i)
		}
		before := p.state()
		step := steps()
		p.wheel(step)
		if p.state() != before {
			same = 0
			continue
		}
		if same++; same < 4 {
			continue
		}
		a, eof := p.anchorInfo()
		if !eof {
			return fmt.Sprintf("wheel %d (%vpx) moves nothing: %s\n%s", i, step, a, p.stuckInfo()), known
		}
		known++
		same = 0
		p.wheel(25)
		if p.state() == before {
			return fmt.Sprintf("a 25px wheel does not pass the end-of-document stop: %s\n%s", a, p.stuckInfo()), known
		}
	}
	return "not at the end after 20000 wheels", known
}

// The owner's sequences, every stop checked against the known clamp.
func TestZZScrollLockR2NoSecondCause(t *testing.T) {
	type run struct {
		name string
		do   func(t *testing.T) (string, int)
	}
	owner := func(size port.Point, seed int64, calls bool) func(t *testing.T) (string, int) {
		return func(t *testing.T) (string, int) {
			rng := rand.New(rand.NewSource(seed))
			p := slOwnerReview(t, size, 60, 20, 4) // past the cap: copies too
			if calls {
				p.w.run(p.s.h, CmdOrderByCalls)
				p.s.settle()
			}
			if id, act, ok := p.headWith("markLane:", "Tests"); !ok || !p.press(id, act) {
				t.Fatal("premise: Tests lane mark")
			}
			p.s.settle()
			if id, act, ok := p.headWith("section:", "Tests"); !ok || !p.press(id, act) {
				t.Fatal("premise: Tests section fold")
			}
			p.s.settle()
			p.toTop()
			var msg string
			total := 0
			for pass := range 3 { // down, up, down again (unfolding some on the way up)
				m, k := p.wheelPastKnown(func() float32 { return float32(2 + rng.Intn(9)) }, func(i int) {
					if rng.Intn(30) != 0 {
						return
					}
					rv := p.w.reviewRect()
					for k := 1; k <= len(p.w.codeHeads()); k++ {
						if pt, ok := p.w.CodeActionPoint(k, "fold"); ok && pt.Y > rv.Min.Y+30 && pt.Y < rv.Min.Y+float32(rv.Dy())/2 {
							p.click(pt)
							return
						}
					}
				})
				total += k
				if m != "" {
					msg = fmt.Sprintf("pass %d: %s", pass, m)
					break
				}
				for range 60 + rng.Intn(200) {
					p.wheel(-float32(2 + rng.Intn(30)))
				}
			}
			return msg, total
		}
	}
	runs := []run{
		{"calls-1100x900", owner(port.Point{X: 1100, Y: 900}, 1, true)},
		{"calls-1400x1000", owner(port.Point{X: 1400, Y: 1000}, 2, true)},
		{"calls-700x500", owner(port.Point{X: 700, Y: 500}, 3, true)},
		{"rank-1100x900", owner(port.Point{X: 1100, Y: 900}, 4, false)},
		{"reload", func(t *testing.T) (string, int) {
			rng := rand.New(rand.NewSource(5))
			p := slOwnerReview(t, port.Point{X: 1100, Y: 900}, 240, 60, 4)
			p.w.run(p.s.h, CmdOrderByCalls)
			p.s.settle()
			for range 900 {
				p.wheel(float32(5 + rng.Intn(60)))
			}
			p.swap(func(i int) (string, string, string) {
				if i >= 24 {
					return slGoFile(i-24, 60, 4, true)
				}
				return slGoFile(i, 240, 4, false)
			}, 30)
			p.w.loadReview()
			p.s.settle()
			m, k := p.wheelPastKnown(func() float32 { return float32(2 + rng.Intn(9)) }, nil)
			if m == "" {
				p.toTop()
				m2, k2 := p.wheelPastKnown(func() float32 { return float32(2 + rng.Intn(9)) }, nil)
				m, k = m2, k+k2
			}
			return m, k
		}},
	}
	for _, r := range runs {
		t.Run(r.name, func(t *testing.T) {
			slTrace = nil
			msg, known := r.do(t)
			if msg != "" {
				t.Fatalf("NEW CAUSE after %d known end-of-document stops: %s", known, msg)
			}
			t.Logf("%v", slTrace)
			t.Logf("%d end-of-document stops, nothing else", known)
		})
	}
}

var slTrace []string

func TestZZScrollLockR2Plain(t *testing.T) {
	for _, tc := range []struct {
		calls, tests bool
	}{{false, false}, {true, false}, {false, true}, {true, true}} {
		t.Run(fmt.Sprintf("calls=%v/testsTicked=%v", tc.calls, tc.tests), func(t *testing.T) {
			slTrace = nil
			p := slOwnerReview(t, port.Point{X: 1100, Y: 900}, 60, 20, 4)
			if tc.calls {
				p.w.run(p.s.h, CmdOrderByCalls)
				p.s.settle()
			}
			if tc.tests {
				if id, act, ok := p.headWith("markLane:", "Tests"); !ok || !p.press(id, act) {
					t.Fatal("premise: Tests lane mark")
				}
				p.s.settle()
				if id, act, ok := p.headWith("section:", "Tests"); !ok || !p.press(id, act) {
					t.Fatal("premise: Tests section fold")
				}
				p.s.settle()
			}
			p.toTop()
			var stops []string
			m, k := p.wheelPastKnown(func() float32 { return 5 }, func(int) {
				if a, eof := p.anchorInfo(); eof && (len(stops) == 0 || stops[len(stops)-1] != a) {
					stops = append(stops, a)
				}
			})
			if m != "" {
				t.Fatalf("NEW CAUSE after %d known stops: %s", k, m)
			}
			t.Logf("stops %d; %v; at a stop as anchor: %d\n%s", k, slTrace, len(stops), strings.Join(stops, "\n"))
		})
	}
}

func TestZZScrollLockR2CopyCount(t *testing.T) {
	p := slOwnerReview(t, port.Point{X: 1100, Y: 900}, 90, 10, 3)
	for range 3 {
		p.toEnd("x", 40)
		p.toTop()
	}
	snap := p.w.rv.code.src.Current()
	copies, live := 0, 0
	for i := 0; i < snap.Len(); i++ {
		if it := snap.Item(i); it.Text != nil {
			if it.Text.Window == nil {
				copies++
			} else {
				live++
			}
		}
	}
	t.Logf("copies %d live %d", copies, live)
	if copies == 0 {
		t.Fatal("premise: no read-only copies past the 64-file cap")
	}
}
