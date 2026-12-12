package giosurface

import (
	"fmt"
	"strings"
	"testing"
)

// Another writer edits while the input method composes with several
// cursors (R7, view/ime.go platForeign and the slots): wherever the edit
// lands outside what the cursors hold, and whether the composition is
// committed or cancelled, Gio never discards it, every cursor receives the
// rule's text, and the other writer's text stays.
func TestIMEForeignEditWhileComposingAnywhere(t *testing.T) {
	const text = "aa\nbb\ncc\n"
	// where the agent inserts, in the text "aak\nbbk\ncck\n" the first key
	// leaves: before everything, between the cursors' lines, after the
	// main cursor, at the end
	for _, at := range []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 12} {
		for _, mainLast := range []bool{true, false} {
			for _, cancel := range []bool{false, true} {
				name := fmt.Sprintf("at=%d mainLast=%v cancel=%v", at, mainLast, cancel)
				g := newIMERig(t, text, 2, 3, mainLast)
				g.compose("k")
				if _, err := g.ed.AgentReplace(at, at, "Z"); err != nil {
					t.Fatal(err)
				}
				g.frame()
				g.compose("か")
				if g.w.discards != 0 {
					t.Errorf("%s: Gio discarded the composition %d times while it was composed", name, g.w.discards)
				}
				if cancel {
					// After the cancel the editor tells the truth, the
					// agent's text included, and Gio throws away its
					// composition, which is empty by then: not counted.
					g.compose("")
					g.frame()
					g.w.discards = 0
				}
				if !cancel {
					g.compose("漢")
					g.commit("漢字")
				}
				g.frame()
				got := g.ed.Text()
				put := "漢字"
				if cancel {
					put = ""
				}
				want := strings.ReplaceAll("aaK\nbbK\nccK\n", "K", put)
				if strings.Replace(got, "Z", "", 1) != want || strings.Count(got, "Z") != 1 {
					t.Errorf("%s: text %q, want %q with the agent's Z in it", name, got, want)
				}
				if g.w.discards != 0 {
					t.Errorf("%s: Gio discarded the composition %d times", name, g.w.discards)
				}
				if n := len(g.ed.Selections().Ranges()); n != 3 {
					t.Errorf("%s: %d cursors, want 3", name, n)
				}
			}
		}
	}
}

// A composition that joins the cluster before the carets, cancelled: the
// slots are byte ranges, not caret stops, so nothing stays anywhere.
func TestIMEJoiningCompositionCancelled(t *testing.T) {
	for _, c := range []struct{ name, base, add string }{
		{"jamo", "하", "ᆫ"},
		{"mark", "e", "́"},
		{"flag", "🇯", "🇵"},
	} {
		text := c.base + "\n" + c.base + "\n" + c.base + "\n"
		for _, mainLast := range []bool{true, false} {
			g := newIMERig(t, text, len([]rune(c.base)), 3, mainLast)
			g.compose(c.add)
			g.compose("")
			g.frame()
			if got := g.ed.Text(); got != text {
				t.Errorf("%s mainLast=%v: text %q, want %q", c.name, mainLast, got, text)
			}
			if n := len(g.ed.Selections().Ranges()); n != 3 {
				t.Errorf("%s mainLast=%v: %d cursors, want 3", c.name, mainLast, n)
			}
		}
	}
}
