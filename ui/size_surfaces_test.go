package ui

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// R78 1 and 2: every surface the workspace draws, at 10, 13, 14, 18 and 32.

var scanSizes = []float32{10, 13, 14, 18, 32}

var scanWindows = []port.Point{{X: 1280, Y: 900}, {X: 800, Y: 800}, {X: 320, Y: 800}}

// playedLoop is the demo's loop played to its end on the scan surface:
// comments in every state, marks, a lapsed one, a tray.
func playedLoop(t *testing.T, size float32) (*Loop, *sizeRig) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, ScratchFiles("")); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample,
		Font: port.FontSpec{Family: "Go Mono", Weight: 400, Size: size}, ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	r := newSizeRig(t, l.W)
	full := r.size
	r.size = port.Point{X: 2400, Y: 2600} // room for the script to see what it marks, at any size
	r.frame()
	r.play(DemoScript(l))
	r.size = full
	r.settle()
	return l, r
}

type scanSurface struct {
	name string
	set  func(t *testing.T, r *sizeRig)
	has  string // a text that says it is on screen at the size it was set
}

var scanSurfaces = []scanSurface{
	{"file, tray, header, key line", func(t *testing.T, r *sizeRig) {
		r.w.setFocus(r.h, paneLeft)
	}, "Comments"},
	{"comment box", func(t *testing.T, r *sizeRig) {
		r.w.setFocus(r.h, paneLeft)
		if err := r.driver().GoTo("func Dist"); err != nil {
			t.Fatal(err)
		}
		if g, _ := r.w.caretGroup(); g == nil {
			t.Fatal("premise: no comment at func Dist")
		} else if !r.w.groupOpen(g) {
			r.w.toggleBoxAtCaret()
		}
	}, "answered"},
	{"compose box", func(t *testing.T, r *sizeRig) {
		r.w.setFocus(r.h, paneLeft)
		if err := r.driver().GoTo("// Dx returns"); err != nil {
			t.Fatal(err)
		}
		r.driver().Chord('K', 0)
		r.driver().Type("naïve 中文 comment that goes on for long enough to wrap in any box")
	}, "Comment on"},
	{"dropdown", func(t *testing.T, r *sizeRig) {
		r.w.setFocus(r.h, paneLeft)
		r.frame()
		r.w.openDrop(r.h, r.w.cfg.Root)
		r.settle()
	}, "geometry.go"},
	{"review", func(t *testing.T, r *sizeRig) {
		r.w.setFocus(r.h, paneRight)
		r.w.ReviewList().ScrollToItem(r.w.ReviewComposite().Item(0).ID)
	}, "More"},
	{"review, the long claim", func(t *testing.T, r *sizeRig) {
		r.w.setFocus(r.h, paneRight)
		r.w.codeAction(r.h, 0, reviewcomp.ActClaim)
		r.w.ReviewList().ScrollToItem(r.w.ReviewComposite().Item(0).ID)
	}, "Less"},
	{"multibuffer", func(t *testing.T, r *sizeRig) {
		if err := r.w.OpenMultibuffer(r.h, []string{Sample + ":1-6", Sample + ":20-24"}); err != nil {
			t.Fatal(err)
		}
		r.settle()
	}, "Results"},
	{"message", func(t *testing.T, r *sizeRig) {
		r.w.setFocus(r.h, paneLeft)
		r.w.say("a passing message — naïve 中文")
	}, "a passing"},
	{"banner, no document", func(t *testing.T, r *sizeRig) {
		r.w.setFocus(r.h, paneRight)
		r.w.Run(r.h, CmdReviewReload)
		r.w.poll(r.h) // a load is under way, to land after the banner is up
		if !r.w.rv.loading {
			t.Fatal("premise: no load under way")
		}
		// no review here (rv.off): no load starts, and one that lands late
		// still shows this
		r.w.rv.off = "the review could not be built: no such revision"
		r.w.rv.code.doc = nil
		r.w.refreshReview()
	}, "the review could"},
}

func TestEverySurfaceScalesWithTheOneSize(t *testing.T) {
	for _, sf := range scanSurfaces {
		t.Run(sf.name, func(t *testing.T) {
			_, r := playedLoop(t, 14)
			r.w.cur.ed.Wrap = true // an unwrapped line is cut by scrolling, not by size
			sf.set(t, r)
			r.settle()
			if !r.painted(sf.has) {
				t.Fatalf("premise: %q is not painted", sf.has)
			}
			for _, size := range scanSizes {
				r.size = scanWindows[0]
				r.zoomTo(size)
				r.checkSizes(sf.name, size)
				for _, win := range scanWindows {
					r.size = win
					r.frame()
					r.frame()
					r.checkRoom(fmt.Sprintf("%s at %v in %v", sf.name, size, win))
				}
				if t.Failed() {
					return
				}
			}
		})
	}
}

func TestAStartSizeScalesEverySurface(t *testing.T) {
	for _, size := range scanSizes {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			_, r := playedLoop(t, size)
			r.checkSizes("the loop", size)
			w, _, _ := newMemWorkspace(t, map[string]string{"a.go": "package a // naïve 中文\n"}, "a.go",
				func(c *Config) { c.Font = port.FontSpec{Family: "Go Mono", Weight: 400, Size: size} })
			q := newSizeRig(t, w)
			q.scale = 1 // a surface of its own: nothing shaped by the first is left
			q.settle()
			q.checkSizes("start", size)
		})
	}
}

// The header's order at large text is the header's at that many fewer px,
// and what is pressed is pressable.
func TestTargetsStayPressableAtLargeText(t *testing.T) {
	for _, win := range []port.Point{{X: 800, Y: 800}, {X: 320, Y: 800}} {
		t.Run(fmt.Sprint(win.X), func(t *testing.T) {
			_, r := playedLoop(t, 14)
			r.w.setFocus(r.h, paneRight)
			r.zoomTo(32)
			r.size = win
			l := r.w.ReviewList()
			snap := r.w.ReviewComposite()
			for i := range snap.Len() {
				it := snap.Item(i)
				if it.Head == nil || it.Folded {
					continue
				}
				for _, c := range it.Head.Cells {
					if c.Action == "" {
						continue
					}
					l.ScrollToItem(it.ID)
					r.frame()
					r.frame()
					p, ok := l.ActionPoint(it.ID, c.Action)
					if !ok {
						t.Fatalf("%q of %q cannot be pressed", c.Action, it.Head.Cells[0].Text)
					}
					if p.X < 0 || p.X >= r.w.reviewRect().Dx() {
						t.Fatalf("%q is pressed off the pane, at %v", c.Action, p)
					}
				}
			}
			r.size = win
			var got string
			was := l.OnAction
			l.OnAction = func(_ port.Host, _ view.ItemID, a string) { got = a }
			defer func() { l.OnAction = was }()
			l.ScrollToItem(snap.Item(0).ID)
			r.frame()
			r.frame()
			for i := range snap.Len() {
				l.ScrollToItem(snap.Item(i).ID) // the one-pane strip (R113) takes a row: More may be below item 0's view
				r.frame()
				r.frame()
				if p, ok := l.ActionPoint(snap.Item(i).ID, reviewcomp.ActClaim); ok {
					r.driver().Click(reviewPoint(r.w, p), 1)
				}
			}
			if got != reviewcomp.ActClaim {
				t.Fatalf("a press on More did %q", got)
			}
		})
	}
}

func TestTheHeaderKeepsItsOrderAtLargeText(t *testing.T) {
	const file = "alpha/zz.go"
	w, _, _ := newCrumbs(t, true, "", file, file)
	w.cfg.Layout = LayoutFile // the header has all of the 800 px
	r := newSizeRig(t, w)
	r.scale = 1
	r.size = port.Point{X: 800, Y: 800}
	r.settle()
	r.zoomTo(32)
	h := w.lay.fileHead
	if h.Name.Text != "zz.go" || len(h.Crumbs) == 0 {
		t.Fatalf("at 32 in 800 px the header keeps no name and crumb: %+v", h)
	}
	c := h.Crumbs[len(h.Crumbs)-1]
	r.driver().Click(port.Point{X: w.fileTitleRect().Min.X + c.X + c.W/2, Y: w.fileTitleRect().Min.Y + w.fileTitleRect().Dy()/2}, 1)
	if !w.dropdown.open() {
		t.Fatal("the crumb does not take a press at 32")
	}
}
