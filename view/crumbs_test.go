package view

import (
	"fmt"
	"testing"
	"unicode/utf8"
)

// R71 1 and 2, at every width: the crumbs change nothing right of them,
// the default is the name and at most two directories, they give way
// before the name drops under MinName, and right takes back what left did.
func TestHeaderCrumbsAtEveryWidth(t *testing.T) {
	th := Theme{}.Resolve()
	dirs := []string{"kaagaz", "backend", "a-long-directory-name", "ui", "giosurface"}
	last := len(dirs)
	sawTwo, sawDropped := false, false
	for w := float32(120); w <= 900; w++ {
		h := HeaderSpec{Name: "surface_test.go", Help: true, Counters: []Counter{{Text: "saved"}, {Text: "Ln 1, Col 1", Quiet: true}}}
		bare := LayoutHeader(&th, w, h, mono)
		h.Crumbs = dirs
		var shown []HeaderLayout // after each left step
		for {
			l := LayoutHeader(&th, w, h, mono)
			if fmt.Sprint(l.Counters) != fmt.Sprint(bare.Counters) || l.Help != bare.Help {
				t.Fatalf("at %v, back %d: the crumbs moved the counters: %+v, want %+v", w, h.Back, l.Counters, bare.Counters)
			}
			if l.Prev.W == 0 {
				if len(l.Crumbs) > 0 || l.Next.W != 0 || l.Name != bare.Name {
					t.Fatalf("at %v: no room for the arrows, yet %+v", w, l)
				}
				break
			}
			limit := w
			for _, c := range bare.Counters {
				limit = min(limit, c.X)
			}
			if r := l.Next.X + l.Next.W; r > limit {
				t.Fatalf("at %v, back %d: the crumbs end at %v, over the counters at %v", w, h.Back, r, limit)
			}
			first := last
			if len(l.Crumbs) > 0 {
				first = l.Crumbs[0].Of
			}
			if h.Back == 0 {
				if len(l.Crumbs) > 2 || l.Next.On || utf8.RuneCountInString(l.Name.Text) < MinName {
					t.Fatalf("at %v: the default is %+v", w, l)
				}
				if len(l.Crumbs) > 1 && l.Name.Text != h.Name {
					t.Fatalf("at %v: the name was cut before the second crumb went: %+v", w, l)
				}
				sawTwo = sawTwo || len(l.Crumbs) == 2
			} else if first != last-h.Back {
				t.Fatalf("at %v, back %d: the leftmost is %d", w, h.Back, first)
			}
			if l.Next.On != (l.Name.W == 0) || l.Prev.On != (first > 0) {
				t.Fatalf("at %v, back %d: arrows %+v %+v", w, h.Back, l.Prev, l.Next)
			}
			sawDropped = sawDropped || l.Next.On
			shown = append(shown, l)
			if !l.Prev.On {
				break
			}
			h.Back = last - first + 1
		}
		for i := len(shown) - 1; i > 0 && shown[i].Next.On; i-- {
			h.Back = last - shown[i].Crumbs[0].Of - 1
			if got := LayoutHeader(&th, w, h, mono); fmt.Sprint(got) != fmt.Sprint(shown[i-1]) {
				t.Fatalf("at %v: right from step %d gave %+v, want %+v", w, i, got, shown[i-1])
			}
		}
	}
	if !sawTwo || !sawDropped {
		t.Fatalf("the widths never showed two directories (%v) or dropped the name (%v)", sawTwo, sawDropped)
	}
}

// R71a at every width: what yields is all that the crumb takes, a warning
// keeps its words, and the counters stay put while he steps.
func TestHeaderCrumbOutranksOnlyWhatYields(t *testing.T) {
	th := Theme{}.Resolve()
	amber := th.NeedsYou
	for _, others := range [][]Counter{
		{{Text: "saved", Yield: true}, {Text: "agent: idle"}},
		{{Text: "CHANGED ON DISK", Alts: []string{"CONFLICT"}, Dot: amber, Warn: true}, {Text: "agent: idle"}},
		{{Text: "a passing message", Quiet: true}, {Text: "agent asks: Edit a.go", Dot: amber, Warn: true}},
	} {
		cs := append(others[:len(others):len(others)], Counter{Text: "2 files open", Yield: true}, Counter{Text: "Ln 1, Col 1", Quiet: true, Yield: true})
		for w := float32(100); w <= 700; w++ {
			h := HeaderSpec{Name: "a.go", Help: true, Counters: cs}
			bare := LayoutHeader(&th, w, h, mono)
			h.Crumbs = []string{"kaagaz", "backend"}
			l := LayoutHeader(&th, w, h, mono)
			for _, b := range bare.Counters {
				if b.Of < 0 || cs[b.Of].Yield {
					continue
				}
				kept := false
				for _, p := range l.Counters {
					kept = kept || p.Of == b.Of && len(p.Text) >= len(b.Text)
				}
				if !kept {
					t.Fatalf("at %v: %q lost to the crumb: %+v", w, b.Text, l.Counters)
				}
			}
			h.Back = 2
			if got := LayoutHeader(&th, w, h, mono); fmt.Sprint(got.Counters) != fmt.Sprint(l.Counters) {
				t.Fatalf("at %v: a step moved the counters: %+v, were %+v", w, got.Counters, l.Counters)
			}
		}
	}
}
