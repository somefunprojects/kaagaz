package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// midOf is the middle of r.
func midOf(r port.Rect) port.Point {
	return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}
}

// overlap reports whether a and b, both drawn, share some width.
func overlap(a, b port.Rect) bool {
	return a.Dx() > 0 && b.Dx() > 0 && a.Min.X < b.Max.X && b.Min.X < a.Max.X
}

// layoutCap is the review header's layout cap as the last frame painted
// it, and its words; it fails when there is none.
func (r *callRig) layoutCap() (port.Rect, string) {
	r.t.Helper()
	rv := r.w.whereIs(r.w.reviewTab())
	r.s.c.keep = true
	r.frames()
	b := r.w.lay.layoutBtn[rv]
	if b.Dx() <= 0 || b.Dy() <= 0 {
		r.t.Fatalf("no layout cap in the Review header (head %v)", r.w.lay.head[rv])
	}
	want := map[bool]string{false: "By calls", true: "By rank"}[r.w.rv.byCalls]
	if !slices.Contains(r.s.c.texts, want) || slices.Contains(r.s.c.texts, map[bool]string{false: "By rank", true: "By calls"}[r.w.rv.byCalls]) {
		r.t.Fatalf("byCalls %v: the header does not say %q alone", r.w.rv.byCalls, want)
	}
	return b, want
}

// pressCap presses the layout cap and waits for what it started.
func (r *callRig) pressCap() {
	r.t.Helper()
	b, _ := r.layoutCap()
	r.s.click(midOf(b), 1)
	r.s.settle()
}

// The cap names what a press gives; a press runs the command: the same
// layout, the same review state and no load as the command, and the words
// flip after either. The pointer is a hand over it.
func TestLayoutCapPressIsTheCommand(t *testing.T) {
	r := newLayoutRig(t, layoutFiles, 7)
	rank, state := r.viewDecls(), r.reviewState()
	b, word := r.layoutCap()
	if word != "By calls" {
		t.Fatalf("in rank order the cap says %q", word)
	}
	r.s.hover(midOf(b))
	r.s.wantShape("over the layout cap", hand)
	loads := r.w.rv.loads
	r.pressCap()
	called := r.viewDecls()
	if !r.w.rv.byCalls || !slices.Equal(called, append(slices.Clone(layoutCode), "func TestHandle")) {
		t.Fatalf("after a press: byCalls %v, %q", r.w.rv.byCalls, called)
	}
	if r.w.rv.loads != loads {
		t.Fatal("the press loaded the review")
	}
	if _, word = r.layoutCap(); word != "By rank" {
		t.Fatalf("in call order the cap says %q", word)
	}
	byCap := r.reviewState()
	r.layout(CmdOrderDefault, 7) // the command: back, and the cap's words follow
	if _, word = r.layoutCap(); word != "By calls" || !slices.Equal(r.viewDecls(), rank) || r.reviewState() != state {
		t.Fatalf("the command back: cap %q, %q", word, r.viewDecls())
	}
	r.layout(CmdOrderByCalls, 7)
	if _, word = r.layoutCap(); word != "By rank" || !slices.Equal(r.viewDecls(), called) || r.reviewState() != byCap {
		t.Fatalf("the command differs from the press: cap %q, %q", word, r.viewDecls())
	}
	r.pressCap()
	if r.w.rv.byCalls || !slices.Equal(r.viewDecls(), rank) || r.reviewState() != state {
		t.Fatalf("a press back: byCalls %v, %q, want the rank %q", r.w.rv.byCalls, r.viewDecls(), rank)
	}
}

// Two presses with no frame between: back where it began, laid out so;
// a press while a load is in flight lands after it.
func TestLayoutCapTwiceAndWhileLoading(t *testing.T) {
	r := newLayoutRig(t, layoutFiles, 7)
	rank := r.viewDecls()
	b, _ := r.layoutCap()
	r.s.click(midOf(b), 1)
	r.s.click(midOf(b), 1)
	r.s.settle()
	r.waitItems(7)
	if r.w.rv.byCalls || !slices.Equal(r.viewDecls(), rank) {
		t.Fatalf("two fast presses: byCalls %v, %q, want the rank %q", r.w.rv.byCalls, r.viewDecls(), rank)
	}
	r.write(layoutFiles(3))
	b, _ = r.layoutCap()
	r.w.Run(r.s.h, CmdReviewReload) // in flight
	r.s.click(midOf(b), 1)
	r.s.settle()
	r.waitItems(7)
	if _, word := r.layoutCap(); !r.w.rv.byCalls || word != "By rank" ||
		!slices.Equal(r.viewDecls(), append(slices.Clone(layoutCode), "func TestHandle")) {
		t.Fatalf("a press during a load: byCalls %v, cap %q, %q", r.w.rv.byCalls, word, r.viewDecls())
	}
}

// An empty review has the cap too; a press there sets the layout the next
// load is laid out in.
func TestLayoutCapOnAnEmptyReview(t *testing.T) {
	same := func(int) map[string]string { return layoutFiles(1) }
	r := newLayoutRig(t, same, 0)
	r.pressCap()
	if _, word := r.layoutCap(); !r.w.rv.byCalls || word != "By rank" {
		t.Fatalf("a press on an empty review: byCalls %v, cap %q", r.w.rv.byCalls, word)
	}
	r.write(layoutFiles(2))
	r.reload()
	r.waitItems(7)
	if got := r.viewDecls(); !slices.Equal(got, append(slices.Clone(layoutCode), "func TestHandle")) {
		t.Fatalf("the load after: %q, want the call layout", got)
	}
}

// A reload and a change of theme keep the cap's words with the layout; the
// file's header has no cap.
func TestLayoutCapOverReloadAndTheme(t *testing.T) {
	r := newLayoutRig(t, layoutFiles, 7)
	r.pressCap()
	r.write(layoutFiles(3))
	r.reload()
	r.waitItems(7)
	if _, word := r.layoutCap(); word != "By rank" {
		t.Fatalf("after a reload the cap says %q", word)
	}
	if issues := r.w.SetTheme(view.DefaultTheme(true)); len(issues) > 0 {
		t.Fatalf("theme: %v", issues)
	}
	r.s.settle()
	if _, word := r.layoutCap(); word != "By rank" || !r.w.rv.byCalls {
		t.Fatalf("after a theme change the cap says %q", word)
	}
	for q := range r.w.sides {
		if cur := r.w.sides[q].cur; cur != nil && cur.kind != kindReview && r.w.lay.layoutBtn[q] != (port.Rect{}) {
			t.Fatalf("a %v pane's header has a layout cap %v", cur.kind, r.w.lay.layoutBtn[q])
		}
	}
}

// With an agent order the Order cap stays beside the layout cap, apart;
// each press does its own thing; the alt-F6 walk keeps the order it had.
// Narrowed, the layout cap goes first, then Order, and no rect is left
// for a cap not drawn nor overlaps another.
func TestLayoutCapBesideOrder(t *testing.T) {
	r := newOrderRig(t)
	inRank(r.w) // a press from the rank
	r.s.settle()
	if _, err := r.order("A.\nnotes.txt:5-6\n\nB.\nnotes.txt:21-26\n"); err != nil {
		t.Fatal(err)
	}
	r.frames()
	rv := r.w.whereIs(r.w.reviewTab())
	ord, lay := r.w.lay.orderBtn[rv], r.w.lay.layoutBtn[rv]
	if ord.Dx() <= 0 || lay.Dx() <= 0 || lay.Max.X > ord.Min.X {
		t.Fatalf("in the %v window: Order %v, layout %v; want both, layout left of Order", r.s.size, ord, lay)
	}
	keys := slices.Clone(r.w.rv.order.keys)
	r.s.click(midOf(lay), 1)
	r.s.settle()
	if !r.w.rv.byCalls || r.w.orderPane() != nil {
		t.Fatalf("the layout cap: byCalls %v, Order list open %v", r.w.rv.byCalls, r.w.orderPane() != nil)
	}
	if !slices.Equal(r.w.rv.order.keys, keys) {
		t.Fatalf("the layout changed the alt-F6 walk: %q, was %q", r.w.rv.order.keys, keys)
	}
	r.frames()
	orderClick(r, midOf(r.w.lay.orderBtn[rv]))
	if r.w.orderPane() == nil || !r.w.rv.byCalls || !strings.Contains(orderDump(t, r), "item: 2 notes.txt:21-26 B.") {
		t.Fatalf("the Order cap in call order: list %v, byCalls %v", r.w.orderPane() != nil, r.w.rv.byCalls)
	}
	// the Order list beside: a results header, with no cap
	for q := range r.w.sides {
		if cur := r.w.sides[q].cur; cur != nil && cur.kind != kindReview && r.w.lay.layoutBtn[q] != (port.Rect{}) {
			t.Fatalf("a %v pane's header has a layout cap", cur.kind)
		}
	}
	r.w.Run(r.s.h, CmdTabClose) // the list goes: Order is offered again
	r.frames()
	rv = r.w.whereIs(r.w.reviewTab())
	sawOne := false
	for x := float32(1600); x >= 300; x -= 20 {
		r.s.size.X = x
		r.frames()
		rv = r.w.whereIs(r.w.reviewTab())
		hr, ord, lay, help := r.w.lay.head[rv], r.w.lay.orderBtn[rv], r.w.lay.layoutBtn[rv], r.w.lay.helpRects[rv]
		if r.w.orderButton() == "" {
			continue
		}
		if lay.Dx() > 0 && ord.Dx() <= 0 {
			t.Fatalf("at %v: the layout cap %v without Order", x, lay)
		}
		sawOne = sawOne || (ord.Dx() > 0 && lay.Dx() <= 0)
		for _, b := range []port.Rect{ord, lay} {
			if b.Dx() > 0 && (b.Min.X < hr.Min.X || b.Max.X > hr.Max.X) {
				t.Fatalf("at %v: a cap %v outside its header %v", x, b, hr)
			}
		}
		if overlap(ord, lay) {
			t.Fatalf("at %v: Order %v and layout %v overlap", x, ord, lay)
		}
		if overlap(help, lay) {
			t.Fatalf("at %v: ? %v and layout %v overlap", x, help, lay)
		}
		if lay.Dx() > 0 && (!r.w.onReviewCap(&r.w.lay.layoutBtn, midOf(lay)) || r.w.onOrderButton(midOf(lay)) || r.w.onHelp(midOf(lay))) {
			t.Fatalf("at %v: the layout cap's middle is not its own", x)
		}
	}
	if !sawOne {
		t.Error("premise: no width showed Order alone")
	}
}
