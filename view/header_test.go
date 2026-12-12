package view

import (
	"fmt"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
)

// mono measures 7 px a rune, 8 for strong words: the layout is all that
// is tested, no face.
func mono(t string, strong, _ bool) float32 {
	if strong {
		return float32(8 * utf8.RuneCountInString(t))
	}
	return float32(7 * utf8.RuneCountInString(t))
}

// A header is laid out from the right (note 14 §4): the "?" cap at the
// right end, then the counters right to left, 20 apart; a counter at zero
// is gone, a fourth is a "+1", a long one takes its shorter form; the path
// gets what is left.
func TestHeaderFromTheRight(t *testing.T) {
	th := Theme{}.Resolve()
	amber := port.Color(0xffaa00ff)
	h := HeaderSpec{Help: true, Dir: "ui/", Name: "frame.go", Counters: []Counter{
		{Text: "4 to review", Dot: amber}, {}, {Text: "claude · working"},
		{Text: "a very long notice about the file", Alts: []string{"notice"}}, {Text: "fourth"},
	}}
	l := LayoutHeader(&th, 800, h, mono)
	// the cap: 18 wide (its narrowest), 20 from the right edge
	if l.Help.X != 800-20-18 || l.Help.W != 18 {
		t.Errorf("cap at %+v", l.Help)
	}
	want := []struct {
		of   int
		text string
	}{{0, "4 to review"}, {2, "claude · working"}, {3, "a very long notice about the file"}, {-1, "+1"}}
	if len(l.Counters) != len(want) {
		t.Fatalf("counters %+v, want %v", l.Counters, want)
	}
	right := l.Help.X - 20
	for i, w := range want {
		p := l.Counters[i]
		if p.Of != w.of || p.Text != w.text || p.X+p.W != right {
			t.Errorf("counter %d: %+v, want %q ending at %v", i, p, w.text, right)
		}
		right = p.X - 20
		if p.Of == 0 {
			if p.DotX != p.X-8-8+4 {
				t.Errorf("dot at %v, want 8 + 8 before the words at %v", p.DotX, p.X)
			}
			right -= 16
		}
	}
	if l.Dir.Text != "ui/" || l.Name.Text != "frame.go" || l.Dir.X != 20 || l.Name.X != 20+l.Dir.W {
		t.Errorf("path %+v %+v", l.Dir, l.Name)
	}

	// narrower: the long counter takes its short form
	l = LayoutHeader(&th, 500, h, mono)
	if len(l.Counters) != 4 || l.Counters[2].Text != "notice" {
		t.Errorf("at 500: %+v", l.Counters)
	}
}

// The path gives way in note 14's order: the directory is cut from its
// head, then goes; then the name is cut in the middle. Counters are laid
// out first and keep their room.
func TestHeaderPathGivesWay(t *testing.T) {
	th := Theme{}.Resolve()
	h := HeaderSpec{Dir: "backend/giosurface/", Name: "surface_test.go", Counters: []Counter{{Text: "saved"}}}
	// the name is 15*8 = 120; the path's room is w less the sides (20 +
	// 20), the counter (5*7 = 35) and its gap (20)
	cases := []struct {
		w         float32
		dir, name string
	}{
		{400, "backend/giosurface/", "surface_test.go"},
		{280, "…surface/", "surface_test.go"}, // room 185: 65 for the directory
		{220, "", "surface_test.go"},          // room 125: "…" and a rune do not fit beside the name
		{180, "", "surfac…est.go"},            // the name kept at MinName: the counter is a "+1"
	}
	for _, k := range cases {
		l := LayoutHeader(&th, k.w, h, mono)
		if l.Dir.Text != k.dir || l.Name.Text != k.name {
			t.Errorf("at %v: %q %q, want %q %q", k.w, l.Dir.Text, l.Name.Text, k.dir, k.name)
		}
		if len(l.Counters) != 1 || l.Counters[0].X < l.Name.X+l.Name.W {
			t.Errorf("at %v: the counter %+v is not kept right of the name %+v", k.w, l.Counters, l.Name)
		}
	}
}

// A pane's name is kept whole, with the room for its button when both fit;
// a counter takes a shorter form, or goes, before either.
func TestHeaderKeepsTheTitle(t *testing.T) {
	th := Theme{}.Resolve()
	h := HeaderSpec{Title: "Review", Reserve: 100, Help: true, Counters: []Counter{{Text: "12 of 40 reviewed · 3 unread", Alts: []string{"12 of 40"}}}}
	l := LayoutHeader(&th, 500, h, mono)
	if l.Title.Text != "Review" || l.Reserve != 20+48+20 || l.Counters[0].Text != "12 of 40 reviewed · 3 unread" {
		t.Errorf("at 500: %+v", l)
	}
	l = LayoutHeader(&th, 330, h, mono)
	if l.Reserve == 0 || len(l.Counters) != 1 || l.Counters[0].Text != "12 of 40" {
		t.Errorf("at 330: the counter should give way first: %+v", l)
	}
	l = LayoutHeader(&th, 200, h, mono)
	if l.Title.Text != "Review" || l.Reserve != 0 || len(l.Counters) != 1 || l.Counters[0].Text != "+1" {
		t.Errorf("at 200: the title and a +1: %+v", l)
	}
}

// Narrow, the review's coverage (R61) stays after the title is cut to
// MinName runes, and lower counters collapse to a "+N"; the file's name is
// never cut under MinName runes, and a Quiet counter (Ln, Col) is dropped
// first, with no "+N".
func TestHeaderNarrowKeepsWhatCounts(t *testing.T) {
	th := Theme{}.Resolve()
	rv := HeaderSpec{Title: "Review of the change", Reserve: 100, Help: true, Counters: []Counter{
		{Text: "12 of 40 reviewed · 3 unread", Alts: []string{"12 of 40"}}, {Text: "agent says hi"},
	}}
	l := LayoutHeader(&th, 300, rv, mono)
	if len(l.Counters) != 2 || l.Counters[0].Text != "12 of 40" || l.Counters[1].Text != "+1" ||
		l.Title.Text != "Review of the…" || l.Reserve != 0 {
		t.Errorf("review at 300: %+v", l)
	}

	file := HeaderSpec{Dir: "backend/", Name: "surface_test.go", Help: true, Counters: []Counter{
		{Text: "a very long notice"}, {Text: "Ln 12, Col 4", Quiet: true},
	}}
	cases := []struct {
		w    float32
		want []string
	}{
		{600, []string{"a very long notice", "Ln 12, Col 4"}},
		{340, []string{"a very long notice"}}, // Ln, Col goes first, uncounted
		{260, []string{"+1"}},                 // the name kept: the notice is a +1
	}
	for _, k := range cases {
		l := LayoutHeader(&th, k.w, file, mono)
		var got []string
		for _, p := range l.Counters {
			got = append(got, p.Text)
		}
		if fmt.Sprint(got) != fmt.Sprint(k.want) || len([]rune(l.Name.Text)) < MinName {
			t.Errorf("file at %v: %q, name %q; want %q and the name", k.w, got, l.Name.Text, k.want)
		}
	}
}
