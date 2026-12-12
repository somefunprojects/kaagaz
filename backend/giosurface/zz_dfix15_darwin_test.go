//go:build darwin && !ios

package giosurface

import (
	"math/rand"
	"testing"
)

// fakeWin is one AppKit window holding several views: one key state, one
// first responder. Each act sends the trigger AppKit sends to one view only
// (the one acted on, or any one for the window's own events); the view that
// loses the keyboard hears nothing. Every view must still be told the truth.
type fakeWin struct {
	key   bool
	first *View
	shown map[*View]bool
}

type winNative struct {
	w *fakeWin
	v *View
}

func (n winNative) setFrame(viewRect) {}
func (n winNative) setHidden(h bool) {
	n.w.shown[n.v] = !h
	if h {
		n.v.clearCause()
		n.blur()
	}
}
func (n winNative) focus(bool) {
	if !n.w.shown[n.v] {
		n.v.focusRefused()
		return
	}
	n.w.first = n.v
}
func (n winNative) blur() {
	if n.w.first == n.v {
		n.w.first = nil
	}
}
func (n winNative) detach()    { n.blur() }
func (n winNative) owns() bool { return n.w.key && n.w.first == n.v }

func TestDFix15SiblingsReadOnEveryMove(t *testing.T) {
	r := rand.New(rand.NewSource(15))
	for i := range 2000 {
		w := &fakeWin{shown: map[*View]bool{}}
		m := &fakeMain{onMain: r.Intn(2) == 0}
		var vs []*View
		var tr []int
		for j := range 3 {
			var last *bool
			v := newView(ViewOptions{Parent: 0xf15, OnFocus: func(has bool, _ FocusCause) {
				if last != nil && *last == has {
					t.Fatalf("run %d %v: view %d told %v twice", i, tr, j, has)
				}
				last = &has
			}})
			v.native, v.post, v.onMain = winNative{w, v}, m.post, m.isMain
			views.Lock()
			if views.byID == nil {
				views.byID, views.byPtr = map[uint64]*View{}, map[uintptr]*View{}
			}
			views.byID[v.id] = v
			views.Unlock()
			v.captured()
			v.SetFrame(0, 0, 10, 10)
			vs = append(vs, v)
		}
		drain(m)
		for range 25 {
			k, v := r.Intn(8), vs[r.Intn(len(vs))]
			tr = append(tr, k)
			switch k {
			case 0:
				v.Focus()
			case 1:
				v.Blur()
			case 2:
				v.SetHidden(r.Intn(3) == 0)
			case 3: // a press in v: only v hears it
				if w.shown[v] {
					w.key, w.first = true, v
					pressed(v)
				}
			case 4: // a press on the host: one view of the window hears it
				w.key, w.first = true, nil
				hostPressedID(v.id)
			case 5: // the window becomes key or resigns: one view hears it
				w.key = !w.key
				keyChanged(v, w.key)
			case 6:
				m.turn()
			case 7:
				drain(m)
			}
		}
		drain(m)
		for j, v := range vs {
			if own := w.key && w.first == v; v.Focused() != own {
				t.Fatalf("run %d %v: view %d told %v, AppKit says %v", i, tr, j, v.Focused(), own)
			}
		}
		views.Lock()
		for _, v := range vs {
			delete(views.byID, v.id)
		}
		views.Unlock()
	}
}
