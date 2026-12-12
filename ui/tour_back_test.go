package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// The owner's report (2026-11-29): from a tour, mb.enter (open the full
// file, cmd-alt-shift-enter) then nav.back (ctrl-minus) landed in the file
// the host opened at start, not the tour at the stop left. Not reproduced
// here on any layout below; the ruling after it: in a tour, mb.enter opens
// the file in the side the tour is not in (made if none) and the tour stays
// shown, at its place. Results of other kinds keep entering in their file
// side. Back returns to the results at the item left, for all of them.

// tourBackLayout puts the results of x in the layout named: "two" (the
// review in the second side, results beside it: the rig's own), "one"
// (the second side closed first: results make it), "left" (the results
// carried to the first side, alone), "left-open" (that, and the stop's
// file a tab already behind them).
func tourBackLayout(t *testing.T, x *controlled, layout, file string, show func()) {
	w, h := x.l.W, x.s.h
	if layout != "two" {
		for _, v := range append([]*vtab(nil), w.sides[paneRight].tabs...) {
			w.closeView(h, paneRight, v)
		}
		x.s.settle()
		if w.twoSides() {
			t.Fatal("still two sides")
		}
	}
	if layout == "left-open" {
		if err := w.Open(h, file, nil); err != nil {
			t.Fatal(err)
		}
		x.s.until("file open", func() bool { x.s.frame(); return w.Summary().File == file })
	}
	show()
	if strings.HasPrefix(layout, "left") {
		v := w.resultsTab(w.listResults())
		w.carry(v, paneLeft)
		w.focusSide(h, paneLeft)
		x.s.settle()
		if w.twoSides() || w.sides[paneLeft].cur != v {
			t.Fatalf("not alone on the left: L %q R %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
		}
	}
}

func TestTourEnterThenBackReturnsToTour(t *testing.T) {
	cases := []struct {
		name string
		req  func(*testing.T, *controlled) wire.ShowRequest
		at   string // the text the caret is put at
		file string
	}{
		{"tour", func(t *testing.T, x *controlled) wire.ShowRequest { return tourOf(t, x, tourText) }, "c line 7", "pkg/c.go"},
		{"tour-md", func(t *testing.T, x *controlled) wire.ShowRequest {
			var b strings.Builder
			b.WriteString("# Arch\n\nSome words.\n\n")
			for i := 1; i <= 40; i++ {
				fmt.Fprintf(&b, "md line %d\n\n", i)
			}
			if err := os.WriteFile(filepath.Join(x.root, "pkg", "ARCH.md"), []byte(b.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			return tourOf(t, x, "# T\n\nWords.\n\nHere.\npkg/c.go:2-3\n\nThere.\npkg/ARCH.md:20-22\n")
		}, "md line 9", "pkg/ARCH.md"},
		{"refs", func(t *testing.T, x *controlled) wire.ShowRequest {
			return wire.ShowRequest{Kind: wire.ShowRefs, Title: "refs", Refs: []wire.Ref{ref(t, "pkg/c.go:6-7"), ref(t, "pkg/d.go:4")}}
		}, "c line 7", "pkg/c.go"},
	}
	for _, layout := range []string{"two", "one", "left", "left-open", "file/two", "file/one", "file/left", "file/left-open"} {
		for _, c := range cases {
			t.Run(c.name+"/"+layout, func(t *testing.T) {
				x := newControlled(t)
				refsFiles(t, x)
				w, h := x.l.W, x.s.h
				narrow := strings.HasPrefix(layout, "file/") // LayoutFile, the embed's default: one side at a time, the tour's file in place
				if narrow {
					w.cfg.Layout = LayoutFile
					layout = strings.TrimPrefix(layout, "file/")
				}
				setKeys(w, PresetKeymap(PresetVSCode)) // the embedded default, the owner's: cmd-alt-shift-enter, ctrl-minus
				req := c.req(t, x)                     // its files written
				tourBackLayout(t, x, layout, c.file, func() {
					if _, err := x.show(t, req); err != nil {
						t.Fatal(err)
					}
				})
				x.waitMB(t, c.at)
				p := w.listResults()
				v := w.resultsTab(p)
				tourAt := w.whereIs(v)
				x.s.frame()
				if err := w.MultibufferGoTo(h, c.at); err != nil {
					t.Fatal(err)
				}
				stop, _ := p.list.Focused()
				_, sed := p.list.Focused()
				caret := sed.Selections().Main()
				x.s.key("cmd-alt-shift-enter")
				x.s.until("entered", func() bool { x.s.frame(); return w.cur != nil && w.cur.path == c.file && w.Focus() == "file" })
				if p.by == byTour && !narrow {
					// the tour stays shown where it was, the file in the other side with the keys
					if w.whereIs(v) != tourAt || w.sides[tourAt].cur != v || w.kside != other(tourAt) || w.sides[other(tourAt)].cur.file != w.cur {
						t.Fatalf("tour entered: tour in %d (was %d), keys %d; L %q R %q", w.whereIs(v), tourAt, w.kside, sideTitles(w, paneLeft), sideTitles(w, paneRight))
					}
					if f, ed := p.list.Focused(); f != stop || ed.Selections().Main() != caret {
						t.Fatalf("the tour's caret moved: item %d (was %d)", f, stop)
					}
					if layout == "left-open" && w.viewIn(w.cur, paneLeft) == nil {
						t.Fatal("the file's own tab beside the tour went")
					}
				}
				x.s.key("ctrl-minus")
				x.s.settle()
				if w.focusedResults() != p || w.Focus() != "results" || w.whereIs(v) != tourAt {
					t.Fatalf("back did not return to the results: focus %q, file %q, %q; L %q R %q", w.Focus(), w.Summary().File, w.Message(), sideTitles(w, paneLeft), sideTitles(w, paneRight))
				}
				if f, _ := p.list.Focused(); f != stop {
					t.Fatalf("back returned to the results, not at the item left (%d, want %d)", f, stop)
				}
			})
		}
	}
}
