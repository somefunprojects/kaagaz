package ui

// rev-calib promise 2, attacked: a landing ends the press held in a comment
// box too, wherever it is released.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

func (r *defRig) frames() {
	now := time.Now()
	for i := range 6 {
		r.w.Frame(r.h, port.FrameInfo{Now: now.Add(time.Duration(i+1) * 100 * time.Millisecond), Size: r.size, Scale: 2}, r.c, testShaper{W: 8})
	}
}

func TestLandingEndsThePressInEveryBox(t *testing.T) {
	body := strings.Repeat("a line of the draft\n", 40) + "end"
	boxes := []struct {
		name string
		open func(r *defRig) (click func() *defAsked)
	}{
		{"a draft's box", func(r *defRig) func() *defAsked {
			w := r.w
			snap := w.cur.doc.Buf.Snapshot()
			z := snap.Text().LineEnd(0)
			v, err := w.cfg.Book.Add("a.go", comments.Selection{Rev: uint64(snap.Rev()), Start: 0, End: z, Quote: snap.Text().Slice(0, z).String()}, body, comments.Human)
			if err != nil {
				r.t.Fatal(err)
			}
			w.bookChanged()
			r.frame()
			return func() *defAsked {
				a := r.click("Helper")
				w.openDraft(r.h, v.ID, 0, -1)
				return a
			}
		}},
		{"a new comment's box", func(r *defRig) func() *defAsked {
			return func() *defAsked {
				a := r.click("Helper")
				r.w.beginComment(r.h) // as the gutter's button: no key
				if r.w.comp == nil {
					r.t.Fatal("setup: no box")
				}
				r.w.comp.ed.ReplaceText(0, 0, body) // what the box holds: not typed while pending
				return a
			}
		}},
		{"a box in a multibuffer excerpt", func(r *defRig) func() *defAsked {
			r.openMb("a.go:1-6")
			p := r.mbPoint("Helper")
			return func() *defAsked {
				r.press(p, port.ModCmd)
				r.frame()
				a := r.ask4()
				r.w.beginComment(r.h)
				if r.w.comp == nil || r.w.comp.mbItem == 0 {
					r.t.Fatal("setup: no box in the excerpt")
				}
				r.w.comp.ed.ReplaceText(0, 0, body)
				return a
			}
		}},
	}
	lands := map[string]func() wire.LookupResult{
		"its file":     func() wire.LookupResult { return defAt("a.go") },
		"another file": func() wire.LookupResult { return defAt("c.go") },
		"several":      func() wire.LookupResult { return defAt("b.go", "c.go") },
		"none":         func() wire.LookupResult { return wire.LookupResult{} }, // no landing: the drag goes on
	}
	for _, box := range boxes {
		for land, answer := range lands {
			for _, held := range []string{"at the top edge", "below the box", "inside"} {
				for _, ev := range []string{"released inside", "released outside", "focus loss", "box closed", "window closed", "before the next frame"} {
					t.Run(fmt.Sprintf("%s/%s/%s/%s", box.name, land, held, ev), func(t *testing.T) {
						r := newDefRig(t)
						w := r.w
						a := box.open(r)()
						r.frame()
						r.frame()
						if w.comp == nil || !visible(w.lay.compBox) {
							t.Skip("the box is out of view in this layout") // none here today
						}
						ed, b := w.comp.ed, w.lay.comp
						in := port.Point{X: b.Min.X + 60, Y: min(b.Max.Y, w.lay.compBox.Max.Y) - 12}
						w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: in, Clicks: 1})
						if w.capture != paneComposer {
							t.Fatalf("setup: the press went to %v", w.capture)
						}
						at := in
						switch held {
						case "at the top edge":
							at.Y = b.Min.Y - 4
						case "below the box":
							at.Y = r.size.Y + 40
						case "inside":
							at = port.Point{X: b.Min.X + 2, Y: b.Min.Y + 6} // the text's first row in view
						}
						w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Pos: at})
						if land == "none" && ed.Selections().Main().Empty() && held == "inside" {
							t.Fatal("setup: a drag in the box selects nothing")
						}
						a.answer <- answer()
						r.until("the answer", func() bool {
							w.mu.Lock()
							defer w.mu.Unlock()
							return w.checks == 0 && !strings.HasPrefix(w.msg, "opening ")
						})
						if ev != "before the next frame" {
							r.settle()
						}
						switch ev {
						case "released outside":
							w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 5, Y: 5}})
						case "focus loss":
							w.Event(r.h, port.FocusEvent{})
							w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at}) // the backend's, at the loss
						case "box closed":
							w.parkComposer(r.h)
							w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
						case "window closed":
							w.Close()
							w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
							if n, last := w.Panics(); n > 0 {
								t.Fatal(last)
							}
							return
						default:
							w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: in})
						}
						if w.comp == nil || w.comp.ed != ed {
							r.frames() // parked: no gesture is left in it
							return
						}
						was := ed.Selections().Main()
						w.Event(r.h, port.PointerEvent{Kind: port.PointerMove, Pos: at})
						w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Pos: at})
						r.frames()
						if got := ed.Selections().Main(); got != was {
							t.Fatalf("after the release the box went on selecting: %v, was %v", got, was)
						}
						// the box's own double click still selects a word
						w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: in, Clicks: 1})
						w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: in})
						w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: in, Clicks: 2})
						w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: in})
						if w.comp != nil && w.capture != paneNone {
							t.Fatal("a press is still held in the box")
						}
					})
				}
			}
		}
	}
}
