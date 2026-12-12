package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The attack on the frame scan: what it must have seen, and what is seldom
// on screen.

func TestTheScanReachesEveryPartOfTheWindow(t *testing.T) {
	_, r := playedLoop(t, 18)
	r.w.setFocus(r.h, paneLeft)
	r.settle()
	r.checkSizes("window", 18)
	l := &r.w.lay
	for name, box := range map[string]port.Rect{"file": r.w.fileRect(), "file header": r.w.fileTitleRect(), "review": r.w.reviewRect(),
		"review header": r.w.reviewTitleRect(), "lanes": l.lanes, "tray": l.tray, "key line": l.hint} {
		n := 0
		for _, run := range r.runs {
			if v := run.visible(); v.Dx() > 0 && intersect(v, box).Dx() > 0 {
				n++
			}
		}
		if n == 0 {
			t.Errorf("no text was scanned in the %s", name)
		}
	}
}

func TestEverySizeInBetweenAndEitherScale(t *testing.T) {
	for _, scale := range []float32{1, 2} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			_, r := playedLoop(t, 14)
			r.scale = scale
			r.w.cur.ed.Wrap = true
			r.w.setFocus(r.h, paneRight)
			r.zoomTo(10)
			for size := float32(10); size <= 32; size++ {
				if size > 10 {
					r.driver().Chord('=', 0)
					r.frame() // the first frame at the size, too
					r.checkRoom(fmt.Sprint("first frame at ", size))
				}
				r.frame()
				r.checkSizes("in between", size)
				for _, win := range []port.Point{{X: 1280, Y: 900}, {X: 800, Y: 800}, {X: 320, Y: 800}} {
					r.size = win
					r.frame()
					r.frame()
					r.checkRoom(fmt.Sprint(size, " in ", win))
				}
				r.size = port.Point{X: 1280, Y: 900}
				r.frame()
				if t.Failed() {
					return
				}
			}
		})
	}
}

func TestAStartSizeLeavesRoomInEveryWindow(t *testing.T) {
	for _, size := range scanSizes {
		_, r := playedLoop(t, size)
		r.w.cur.ed.Wrap = true
		for _, win := range scanWindows {
			r.size = win
			r.frame()
			r.frame()
			r.checkRoom(fmt.Sprint("started at ", size, " in ", win))
		}
	}
}

func TestSeldomSeenRowsScaleToo(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(t *testing.T, r *sizeRig)
		has  []string
	}{
		{"refusal in the key line", func(t *testing.T, r *sizeRig) {
			r.w.setFocus(r.h, paneRight)
			r.w.say("%s7, 5 outside the workspace", notShownHead)
		}, nil},
		{"long and non-ASCII lines, five-digit numbers", func(t *testing.T, r *sizeRig) {
			r.w.setFocus(r.h, paneLeft)
			r.driver().Key(port.KeyDown, port.ModCmd)
			r.driver().Type(strings.Repeat("// naïve 中文 🙂 \té\n", 30) + strings.Repeat("\n", 10000) + strings.Repeat("wide 中文 ", 80))
		}, []string{"100"}},
		{"many marks on a line", func(t *testing.T, r *sizeRig) {
			r.w.setFocus(r.h, paneLeft)
			const line = "func (r Rect) Center"
			at := strings.Index(r.w.Text(), line)
			if at < 0 {
				t.Fatal("premise: no such line")
			}
			for i := range 11 {
				r.w.cur.ed.SelectRange(r.h, at+i, at+i+1)
				r.frame() // Changed (R84 round 7: the key acts on what was painted)
				r.driver().Chord('K', 0)
				r.driver().Type(fmt.Sprint("n", i))
				r.driver().Key(port.KeyEnter, 0)
				r.frame()
			}
			r.w.cur.ed.SelectRange(r.h, at, at)
		}, []string{"9+"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, r := playedLoop(t, 14)
			r.w.cur.ed.Wrap = true
			c.set(t, r)
			r.settle()
			for _, has := range c.has {
				if !r.painted(has) {
					t.Fatalf("premise: %q is not painted", has)
				}
			}
			for _, size := range scanSizes {
				r.size = scanWindows[0]
				r.zoomTo(size)
				r.checkSizes(c.name, size)
				for _, win := range scanWindows {
					r.size = win
					r.frame()
					r.frame()
					r.checkRoom(fmt.Sprint(c.name, " at ", size, " in ", win))
				}
				if t.Failed() {
					return
				}
			}
		})
	}
}

func TestAFailedProofsBannerScales(t *testing.T) {
	p := newProofRig(t)
	p.loadWith(faultBoth)
	r := newSizeRig(t, p.w)
	r.scale = 1 // a surface of its own
	r.w.cur.ed.Wrap = true
	r.w.ReviewList().ScrollToItem(r.w.ReviewComposite().Item(0).ID)
	r.settle()
	if r.w.rv.shown.Complete() || !r.painted("Check") {
		t.Fatal("premise: no banner")
	}
	for _, size := range scanSizes {
		r.size = scanWindows[0]
		r.zoomTo(size)
		r.checkSizes("proof failed", size)
		for _, win := range scanWindows {
			r.size = win
			r.frame()
			r.frame()
			r.checkRoom(fmt.Sprint("proof failed at ", size, " in ", win))
		}
	}
}
