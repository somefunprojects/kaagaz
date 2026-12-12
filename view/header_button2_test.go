package view

import (
	"fmt"
	"testing"
)

// Two caps: both, Button right of Button2 with a gap, left of "?", none
// overlapping another piece; as the header narrows Button2 goes first,
// then Button, and a Button2 is never laid out without its Button. A
// Button2 alone takes Button's place.
func TestHeaderTwoButtons(t *testing.T) {
	th := Theme{}.Resolve()
	h := HeaderSpec{Title: "Review", Help: true, Button: "Order", Button2: "By calls", KeepButton: true, Counters: []Counter{
		{Text: "12 of 40 reviewed · 3 unread", Alts: []string{"12 of 40"}}, {Text: "agent says hi"}, {Text: "main", Quiet: true},
	}}
	wide := LayoutHeader(&th, 900, h, mono)
	if wide.Button.Text != "Order" || wide.Button2.Text != "By calls" || wide.Button2.W <= 0 {
		t.Fatalf("at 900, both caps: %+v %+v", wide.Button, wide.Button2)
	}
	if got := wide.Button.X - (wide.Button2.X + wide.Button2.W); got != th.Space.HeaderGap {
		t.Errorf("the gap between the caps is %v, want %v", got, th.Space.HeaderGap)
	}
	if wide.Button.X+wide.Button.W > wide.Help.X {
		t.Errorf("Order %+v runs into ? %+v", wide.Button, wide.Help)
	}
	sawOne, sawNone := false, false
	for w := float32(900); w >= 40; w -= 3 {
		l := LayoutHeader(&th, w, h, mono)
		if l.Button2.W > 0 && l.Button.W <= 0 {
			t.Fatalf("at %v: Button2 %+v without its Button", w, l.Button2)
		}
		if l.Button.W > 0 && l.Button2.W <= 0 {
			sawOne = true
		}
		if l.Button.W <= 0 {
			sawNone = true
		}
		pieces := []Piece{l.Help, l.Button, l.Button2, l.Title}
		for _, c := range l.Counters {
			pieces = append(pieces, c.Piece)
		}
		for i, a := range pieces {
			if a.W <= 0 {
				continue
			}
			if a.X < 0 || a.X+a.W > w {
				t.Fatalf("at %v: %q at %v..%v is outside the header", w, a.Text, a.X, a.X+a.W)
			}
			for _, b := range pieces[i+1:] {
				if b.W > 0 && a.X < b.X+b.W && b.X < a.X+a.W {
					t.Fatalf("at %v: %q %+v and %q %+v overlap", w, a.Text, a, b.Text, b)
				}
			}
		}
	}
	if !sawOne || !sawNone {
		t.Errorf("premise: the sweep saw one cap %v, none %v", sawOne, sawNone)
	}

	solo := h
	solo.Button = ""
	l := LayoutHeader(&th, 900, solo, mono)
	if l.Button.Text != "By calls" || l.Button.W <= 0 || l.Button2.W != 0 {
		t.Errorf("Button2 alone: %+v %+v, want it in Button's place", l.Button, l.Button2)
	}
	// Button alone is laid out as before Button2 was
	one := h
	one.Button2 = ""
	for w := float32(900); w >= 40; w -= 7 {
		a, b := LayoutHeader(&th, w, one, mono), LayoutHeader(&th, w, h, mono)
		if b.Button2.W <= 0 && (a.Button != b.Button || a.Title != b.Title || len(a.Counters) != len(b.Counters)) {
			t.Fatalf("at %v: with Button2 gone the header differs: %+v / %+v", w, a, b)
		}
	}
}

// loudOf is the words of each counter of all that is not Quiet, as l
// shows it ("" when it is not shown).
func loudOf(all []Counter, l HeaderLayout) []string {
	out := make([]string, len(all))
	for _, p := range l.Counters {
		if p.Of >= 0 && !all[p.Of].Quiet {
			out[p.Of] = p.Text
		}
	}
	return out
}

// The front's order of giving way (2026-12-11): the Quiet base label goes
// before Button2; Button2 goes before a counter that is not Quiet changes
// its words; the Order cap (Button) keeps its own rule.
func TestHeaderButton2BeforeTheCoverage(t *testing.T) {
	th := Theme{}.Resolve()
	cs := []Counter{{Text: "0 reviewed · 0 open", Alts: []string{"0 of 0"}}, {Text: "main", Quiet: true}}
	solo := HeaderSpec{Title: "Review", Help: true, Button2: "By calls", KeepButton: true, Counters: cs}
	asButton := solo // the same cap under Button's rule
	asButton.Button, asButton.Button2 = solo.Button2, ""
	both := solo
	both.Button = "Order"
	order := both
	order.Button2 = ""
	quietWent, dropped, orderAlone := false, false, false
	for w := float32(600); w >= 120; w-- {
		bare := solo
		bare.Button2 = ""
		l0, l := LayoutHeader(&th, w, bare, mono), LayoutHeader(&th, w, solo, mono)
		if l.Button.W > 0 {
			if got, want := loudOf(cs, l), loudOf(cs, l0); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("at %v: the cap shows and the coverage reads %q, %q without it", w, got, want)
			}
			if len(l.Counters) < len(l0.Counters) {
				quietWent = true // the base label gave way to it
			}
		} else if lb := LayoutHeader(&th, w, asButton, mono); lb.Button.W > 0 && fmt.Sprint(loudOf(cs, lb)) != fmt.Sprint(loudOf(cs, l0)) {
			dropped = true // under Button's rule it would have shrunk the coverage
			if fmt.Sprint(l) != fmt.Sprint(l0) {
				t.Fatalf("at %v: with the cap dropped the header is %+v, %+v without it", w, l, l0)
			}
		}
		lo, lt := LayoutHeader(&th, w, order, mono), LayoutHeader(&th, w, both, mono)
		if lt.Button != lo.Button && lt.Button2.W <= 0 {
			t.Fatalf("at %v: Order %+v, %+v without Button2", w, lt.Button, lo.Button)
		}
		if lt.Button2.W > 0 && fmt.Sprint(loudOf(cs, lt)) != fmt.Sprint(loudOf(cs, l0)) {
			t.Fatalf("at %v: both caps and the coverage reads %q", w, loudOf(cs, lt))
		}
		if lo.Button.W > 0 && lt.Button2.W <= 0 && fmt.Sprint(loudOf(cs, lo)) != fmt.Sprint(loudOf(cs, l0)) {
			orderAlone = true // Order shrank the coverage under its own rule; Button2 went
		}
	}
	if !quietWent || !dropped || !orderAlone {
		t.Errorf("premise: the base label went for the cap %v, the cap dropped for the coverage %v, Order alone shrinking it %v", quietWent, dropped, orderAlone)
	}
}
