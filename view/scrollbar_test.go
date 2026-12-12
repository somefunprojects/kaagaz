package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// Note 14 step 5: the file pane's scrollbar and the fade of cut lines.

// inLane says a fill lies in the scrollbar's lane at the harness view's
// right edge (a tick there is not a caret).
func (x *harness) inLane(r port.Rect) bool { return r.Min.X >= testW-x.ed.Theme.Space.Lane }

func (x *wrapHarness) inLane(r port.Rect) bool { return r.Min.X >= x.w-x.ed.Theme.Space.Lane }

func TestLayoutScrollExact(t *testing.T) {
	const c1, c2 port.Color = 0x111111ff, 0x222222ff
	at := []TickAt{
		{Y: 0, Role: TickComment, Color: c1},
		{Y: 500, Role: TickComment, Color: c1, Flat: true},
		{Y: 501, Role: TickComment, Color: c1, Flat: true}, // the same px row, shape and colour: one tick
		{Y: 501, Role: TickCaret, Color: c2},               // another role there: its own
		{Y: 999, Role: TickComment, Color: c1},             // at the end: wholly in the lane
	}
	for _, c := range []struct {
		name             string
		laneH, min, tick float32
		top, view, total float64
		thumb            bool
		from, to         float32
		ticks            string
	}{
		{"top of a text 5 views tall", 200, 12, 3, 0, 200, 1000, true, 0, 40, "0 comment, 100 comment flat, 100 caret, 197 comment"},
		{"middle", 200, 12, 3, 400, 200, 1000, true, 80, 120, "0 comment, 100 comment flat, 100 caret, 197 comment"},
		{"end", 200, 12, 3, 800, 200, 1000, true, 160, 200, "0 comment, 100 comment flat, 100 caret, 197 comment"},
		{"a tall text: the thumb keeps its least length", 200, 12, 3, 99800, 200, 100000, true, 188, 200, "0 comment, 1 comment flat, 1 caret, 1 comment"},
		{"the view runs past the end: the text counts to its bottom", 200, 12, 3, 900, 200, 1000, true, 164, 200, "0 comment, 90 comment flat, 91 comment flat, 91 caret, 181 comment"},
		{"all in view: an empty lane", 200, 12, 3, 0, 200, 150, false, 0, 0, ""},
	} {
		l := LayoutScroll(c.laneH, c.min, c.tick, c.top, c.view, c.total, at)
		var ts []string
		for _, k := range l.Ticks {
			s := fmt.Sprintf("%v %s", k.Y, k.Role)
			if k.Flat {
				s += " flat"
			}
			ts = append(ts, s)
		}
		if l.Thumb != c.thumb || l.From != c.from || l.To != c.to || strings.Join(ts, ", ") != c.ticks {
			t.Errorf("%s: thumb %v %v-%v ticks %q; want %v %v-%v %q", c.name, l.Thumb, l.From, l.To, strings.Join(ts, ", "), c.thumb, c.from, c.to, c.ticks)
		}
	}
	if l := LayoutScroll(0, 12, 3, 0, 0, 0, at); l.Thumb || len(l.Ticks) != 0 {
		t.Errorf("an empty lane lays out %+v", l)
	}
}

// In a text frame the lane names its parts: the thumb, a comment's tick
// in its mark's colour (the agent's flat), the caret's; a cut line names
// its fade at the edge it is cut by.
func TestScrollbarAndFadeInTextFrame(t *testing.T) {
	var b strings.Builder
	for i := range 40 {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	b.WriteString(strings.Repeat("x", 60) + "\n")
	doc := NewDocument(b.String(), buffer.Options{})
	t.Cleanup(doc.Close)
	ed := NewEditor(doc, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	ed.NoStats, ed.NoStatus = true, true
	ed.Marks = func(snap *buffer.Snapshot, from, to int) []decor.Mark {
		tx := snap.Text()
		return []decor.Mark{
			{From: tx.LineStart(20), To: tx.LineStart(20) + 1, Shape: decor.MarkDot, Color: ed.Theme.You, ID: "mine"},
			{From: tx.LineStart(39), To: tx.LineStart(39) + 1, Shape: decor.MarkSquare, Color: ed.Theme.Agent, ID: "agent's"},
		}
	}
	th := &ed.Theme
	pal := textsurface.Palette{Names: map[port.Color]string{
		th.Canvas: "bg", th.You: "accent", th.Agent: "agent", th.Tints.Pill: "pill",
	}, Plain: map[string]bool{"bg": true}}
	sf := textsurface.New(ed, textsurface.Options{Cols: 40, Rows: 10, Palette: pal})
	now := time.Unix(1000, 0)
	frame := func() string {
		now = now.Add(20e9)
		sf.Frame(now)
		return sf.Dump()
	}
	got := frame()
	// 10 rows of 21 px for 41 rows of text: the thumb is rows 0-2 (named in
	// its middle row), the
	// comments' ticks are at 20/41 and 39/41 of the lane, the caret's at 0
	for _, want := range []string{"01 scroll:thumb:pill 39", "caret:accent 7  tick-caret:square:accent 39", "04 tick-comment:square:accent 39", "09 tick-comment:flat:agent 39"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "fade:") {
		t.Errorf("a fade with no line cut:\n%s", got)
	}
	at := ed.TextView().Text.LineStart(40)
	ed.SelectRange(&nopHost{}, at, at) // the long line, at its start: cut at the right
	got = frame()
	if !strings.Contains(got, "fade:right:bg 37-39") || strings.Contains(got, "fade:left") {
		t.Errorf("the long line cut at the right only:\n%s", got)
	}
	ed.SelectRange(&nopHost{}, at+60, at+60) // at its end: scrolled, cut at the left only
	got = frame()
	if !strings.Contains(got, "fade:left:bg") || strings.Contains(got, "fade:right") {
		t.Errorf("the long line cut at the left only:\n%s", got)
	}
}
