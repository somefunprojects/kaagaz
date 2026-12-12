package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Job D fix round 1: the attacks the reviewer did not make (the manager's
// list): the review's keys in the first side, the pointer and IME across
// two views, back, ctrl-alt-J (next comment), the hints.

// The review moved to the first side: its keys (next item, mark) act there.
func TestTabsDReviewKeysInTheFirstSide(t *testing.T) {
	r := newR77(t, nil)
	r.write("main.go", "package main\n\n// changed\nfunc f() {}\n")
	r.reload()
	w, s := r.w, r.s
	s.key("cmd-alt-R")
	s.key("ctrl-cmd-left")
	s.settle()
	if w.whereIs(w.reviewTab()) != paneLeft || w.Focus() != "review" || w.codeList() == nil {
		t.Fatalf("setup: %q | %q focus %q", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.Focus())
	}
	if !w.Run(s.h, CmdItemNext) {
		t.Fatal("next item refused in the first side")
	}
	s.settle()
	w.Run(s.h, CmdMarkReviewed)
	s.settle()
	if got := w.Summary(); got.Reviewed != 1 {
		t.Fatalf("mark in the first side: %+v (%q)", got, w.Message())
	}
	hints := strings.Join(w.Hints(), " | ")
	if !strings.Contains(hints, w.keyName(CmdMarkReviewed)) {
		t.Fatalf("the hints with the review's keys in the first side: %s", hints)
	}
}

// The pointer over the side with no role shows its view's shape (text);
// IME text marked in one view ends when the other takes the keys, and the
// slot's next text goes to the view with the keys; back returns there.
func TestTabsDPointerIMEAndBackAcrossViews(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.key("cmd-\\")
	vs := views(w, "a.go")
	s.frame()
	left := w.lay.body[paneLeft]
	if c := w.shapeAt(port.Point{X: left.Min.X + 300, Y: left.Min.Y + 5}); c != port.CursorText {
		t.Fatalf("over the other view's text: cursor %v", c)
	}
	ti := w.TextInput()
	ti.SetSelection(0, 0)
	ti.SetMarkedRange(0, 0)
	ti.ReplaceText(0, 0, "ä")
	ti.SetMarkedRange(0, 1)
	s.click(port.Point{X: left.Min.X + 300, Y: left.Min.Y + 5}, 1)
	if _, _, ok := vs[1].MarkedRange(); ok {
		t.Fatal("the marked text of the view left stays marked")
	}
	a, b := w.TextInput().Selection()
	w.TextInput().ReplaceText(a, b, "Z")
	s.frame()
	if !strings.Contains(vs[0].Text(), "Z") || w.cur.ed != vs[0] {
		t.Fatal("typing after the press goes to the view pressed")
	}
	// go to line in the first view, then back: in the first view
	before := vs[0].Selections().Main().Head
	s.key("ctrl-G")
	s.typ("3")
	s.press(port.KeyEnter, 0)
	s.settle()
	if w.cur.ed != vs[0] || vs[0].Selections().Main().Head == before {
		t.Fatalf("go to line went to the other view: %q", w.Message())
	}
	s.key("ctrl-minus")
	s.settle()
	if w.cur.ed != vs[0] || vs[0].Selections().Main().Head != before {
		t.Fatalf("back: caret %d (was %d) in view %v", vs[0].Selections().Main().Head, before, w.cur.ed == vs[1])
	}
}

// ctrl-alt-J goes to the next comment in the view with the keys: a draft made
// in the first view, ctrl-alt-J from the second lands in the second.
func TestTabsDNextCommentInTheViewWithTheKeys(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.key("cmd-\\")
	vs := views(w, "a.go")
	s.frame() // a split lays out anew: a press before its frame says "press again" (R84)
	s.click(port.Point{X: w.lay.body[paneLeft].Min.X + 300, Y: w.lay.body[paneLeft].Min.Y + 5}, 1)
	vs[0].SelectRange(s.h, 12, 12) // line 2
	s.frame()
	w.Run(s.h, CmdComment)
	if w.comp == nil {
		t.Fatalf("cmd-K: %q", w.Message())
	}
	s.typ("a note")
	s.press(port.KeyEnter, 0)
	s.frame()
	if w.Summary().Drafts != 1 {
		t.Fatalf("no draft: %q", w.Message())
	}
	s.key("cmd-alt-\\") // the second view
	vs[1].SelectRange(s.h, 0, 0)
	s.key("ctrl-alt-J")
	s.frame()
	if w.cur.ed != vs[1] || w.kside != paneRight || vs[1].Selections().Main().Head < 11 {
		t.Fatalf("ctrl-alt-J: in view %v, caret %d", w.cur.ed == vs[0], vs[1].Selections().Main().Head)
	}
}

// A press on the side with no role, with no frame between the switch of
// roles and the press: the press lands in the view pressed, at its place.
func TestTabsDPressOnTheOtherViewLandsThere(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.key("cmd-\\")
	vs := views(w, "a.go")
	s.frame()
	vs[0].SelectRange(s.h, 0, 0)
	s.frame()
	left := w.lay.body[paneLeft]
	row := w.th.RowHeight(w.th.Code)
	s.click(port.Point{X: left.Max.X - 20, Y: left.Min.Y + row*1.5}, 1) // the end of line 2 in the first view
	if w.cur.ed != vs[0] || vs[0].Selections().Main().Head < 11 {
		t.Fatalf("the press on the other view: caret %d in the first view %v (%q)", vs[0].Selections().Main().Head, w.cur.ed == vs[0], w.Message())
	}
}

// The front's ruling: a comment box parked by a side key (cmd-\,
// cmd-alt-\, ctrl-cmd-arrows) says at once that it was kept as a draft and
// where; every other parking says it in the same words.
func TestTabsDParkedBoxSaysWhere(t *testing.T) {
	for _, k := range []string{"cmd-\\", "cmd-alt-\\", "ctrl-cmd-right", "ctrl-cmd-left", "cmd-F"} {
		t.Run(k, func(t *testing.T) {
			w, s, _ := newSearch(t)
			s.size = port.Point{X: 1800, Y: 1000}
			s.frame()
			s.open("b.go")
			s.key("ctrl-cmd-right")           // b.go in the second side
			s.key("cmd-alt-\\")               // a.go, first side
			w.cur.ed.SelectRange(s.h, 12, 12) // line 2
			s.frame()
			w.Run(s.h, CmdComment)
			if w.comp == nil {
				t.Fatalf("no box: %q", w.Message())
			}
			s.typ("words")
			s.key(k)
			if w.comp != nil || !strings.Contains(w.Message(), "Draft saved on a.go line 2") || w.Summary().Drafts != 1 {
				t.Fatalf("%s with the box open: %q, drafts %d", k, w.Message(), w.Summary().Drafts)
			}
		})
	}
}

// Back across sides after the view's side went: the file, where it is.
func TestTabsDBackAfterTheViewWent(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.key("cmd-\\") // a.go both sides, keys right
	s.frame()
	w.cur.ed.SelectRange(s.h, 12, 12)
	s.key("ctrl-G")
	s.typ("3")
	s.press(port.KeyEnter, 0)
	s.settle()
	s.key("cmd-W") // the right view of a.go: one of two, silent
	s.settle()
	s.key("ctrl-minus")
	s.settle()
	if w.cur.path != "a.go" || w.cur.ed.Selections().Main().Head != 12 {
		t.Fatalf("back with its view gone: %s caret %d (%q)", w.cur.path, w.cur.ed.Selections().Main().Head, w.Message())
	}
}

// A × in either side with the keys in the other keeps the keys where they
// were (fix round 2), for a file and for results.
func TestTabsDCloseXKeepsTheKeysBothSides(t *testing.T) {
	for _, keysLeft := range []bool{true, false} {
		w, s, f := newSearchIn(t, map[string]string{"a.go": searchA, "b.go": "bee\n", "c.go": "sea\n"})
		searchHits(w, s, f, "beta")
		s.size = port.Point{X: 1800, Y: 1000}
		s.frame()
		s.open("b.go")
		s.open("c.go")
		s.searchFor("beta") // results in the second side
		s.key("cmd-alt-\\") // c.go, first side
		s.frame()
		closeSide, keySide := paneRight, paneLeft // the results' ×, keys on c.go
		if !keysLeft {
			s.key("cmd-alt-\\") // keys on the results
			s.frame()
			closeSide, keySide = paneLeft, paneRight // b.go's ×
		}
		before := w.sides[keySide].cur
		sl := &w.lay.strips[closeSide]
		var at port.Point
		for _, p := range sl.tabStrip.Tabs {
			v := sl.tabsOf[p.Of]
			if keysLeft && v.kind == kindResults || !keysLeft && v.kind == kindFile && v.file.path == "b.go" {
				at = port.Point{X: sl.tabs.Min.X + p.Close.X + p.Close.W/2, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}
			}
		}
		s.click(at, 1)
		s.settle()
		if w.kside != keySide || w.sides[keySide].cur != before {
			t.Fatalf("keys left %v: a × in the other side moved the keys: side %d", keysLeft, w.kside)
		}
	}
}

// Session round trips (promise 7 with the fix-round-2 rulings): each
// arrangement of the review and the files over one or two sides, in both
// orientations, comes back the same after a restart (PutSides on a fresh
// workspace whose files were opened as a reopen opens them).
func TestTabsDSessionRoundTrips(t *testing.T) {
	type arr struct {
		name string
		keys []string
	}
	for _, a := range []arr{
		{"default", nil},
		{"review left with the files", []string{"cmd-alt-R", "ctrl-cmd-left"}},
		{"review left, files right", []string{"cmd-alt-R", "ctrl-cmd-left", "cmd-shift-[", "ctrl-cmd-right", "cmd-alt-\\", "cmd-shift-[", "ctrl-cmd-right"}},
		{"a file in both sides", []string{"cmd-shift-[", "cmd-\\"}},
		{"review closed, a file each side", []string{"cmd-alt-R", "cmd-W", "ctrl-cmd-right"}},
		{"review between files", []string{"cmd-alt-R", "ctrl-cmd-left", "cmd-shift-[", "cmd-shift-[", "ctrl-cmd-right", "ctrl-cmd-left"}},
	} {
		for _, turn := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s turned %v", a.name, turn), func(t *testing.T) {
				w, s, _ := newSearch(t)
				s.size = port.Point{X: 1800, Y: 1000}
				s.frame()
				s.open("b.go")
				for _, k := range a.keys {
					s.key(k)
				}
				if turn && w.twoSides() {
					s.key("cmd-alt-shift-\\")
				}
				s.settle()
				st, l := w.TabsState(), w.LayoutState()
				w2, s2, _ := newSearch(t)
				s2.size = s.size
				w2.touches = 0
				var first []string
				for _, ts := range st[0].Tabs {
					first = append(first, ts.Path)
				}
				for _, p := range first {
					if p != "a.go" {
						s2.open(p)
					}
				}
				second := SideState{Active: -1}
				if len(st) > 1 {
					second = st[1]
					for _, ts := range second.Tabs {
						if w2.tabs[ts.Path] == nil {
							s2.open(ts.Path)
						}
					}
				}
				w2.touches = 0
				w2.PutSides(first, second, l)
				if got, want := fmt.Sprint(sidesOf(w2)), fmt.Sprint(sidesOf(w)); got != want || w2.LayoutState() != l {
					t.Fatalf("restart: %s %+v, want %s %+v", got, w2.LayoutState(), want, l)
				}
			})
		}
	}
}

// sidesOf is each side's tabs, the files sorted (their order across a
// restart is the reserve's, embed's; this rig opens a.go first) with the
// review's place among them kept by LayoutState.
func sidesOf(w *Workspace) []string {
	var out []string
	for _, p := range []paneID{paneLeft, paneRight} {
		ts := strings.Fields(sideTitles(w, p))
		slices.Sort(ts)
		out = append(out, strings.Join(ts, " "))
	}
	return out
}

// Promise 1 with the Keys tab (job C): it moves to either side, is one of
// a kind (cmd-\ moves it), closes, and keeps the keys where it goes; the
// file behind it stays the file.
func TestTabsDKeysTabMoves(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.key("cmd-shift-/")
	if w.Focus() != "keys" || w.whereIs(w.keysTab()) != paneLeft || w.cur.path != "a.go" {
		t.Fatalf("setup: %q", w.Focus())
	}
	s.key("ctrl-cmd-right")
	if w.Focus() != "keys" || w.whereIs(w.keysTab()) != paneRight || sideTitles(w, paneLeft) != "a.go" {
		t.Fatalf("moved right: %q | %q focus %q at %v", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.Focus(), w.whereIs(w.keysTab()))
	}
	s.typ("rev")
	if k := w.keysFocused(); k == nil || k.filter != "rev" {
		t.Fatal("the filter takes the typing in the second side")
	}
	s.key("cmd-\\") // one of a kind: moves back
	if w.whereIs(w.keysTab()) != paneLeft || w.Focus() != "keys" {
		t.Fatalf("cmd-\\: %v", w.whereIs(w.keysTab()))
	}
	s.key("cmd-W")
	s.frame()
	if w.keysTab() != nil || w.Focus() != "file" || w.cur.path != "a.go" || !strings.HasPrefix(w.Text(), "alpha") {
		t.Fatalf("closed: %q", w.Focus())
	}
}

// The retired TestRev2TabsDMacTapAfterTapIsNotAHold's intent, under the
// front's ruling: tap cmd-W (no key-ups, as macOS), a program's tab lands,
// the next tap closes that newest tab shown; nothing ever says "let go and
// press it again", and ten taps never loop (each closes, or the last file
// says why it stays).
func TestTabsDTapsAfterALandingNeverLoop(t *testing.T) {
	w, s, f := newSearch(t)
	searchHits(w, s, f, "beta")
	s.searchFor("beta")
	w.Event(s.h, port.KeyRelease{Key: port.KeyEnter})
	s.key("cmd-W")
	if got := sideTitles(w, paneRight); got != "Review" {
		t.Fatalf("cmd-W: %q", got)
	}
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1"}); err != nil { // as dt show lands
		t.Fatal(err)
	}
	s.settle()
	s.key("cmd-W")
	if got := sideTitles(w, paneRight); got != "Review" || w.Multibuffer() != nil {
		t.Fatalf("a tap after the landing did not close the tab shown: %q (%q)", got, w.Message())
	}
	for range 10 {
		s.key("cmd-W")
		if strings.Contains(w.Message(), "let go") || strings.Contains(w.Message(), "opened while") {
			t.Fatalf("a tap said the key was held: %q", w.Message())
		}
	}
	if w.twoSides() || w.HasFile() || !w.EmptyShown() {
		t.Fatalf("ten taps: %q | %q hasFile=%v empty=%v (%q)", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.HasFile(), w.EmptyShown(), w.Message())
	}
}
