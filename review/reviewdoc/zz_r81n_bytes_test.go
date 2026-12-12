package reviewdoc

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc/readback"
)

// readBack reads the old and new lines of an item's text back into bytes
// with the test decoder (package readback, which shares no code with
// escape.go) and says what differs from the item's parts, or "". It stands
// for the run-time checker's reading of item text, deleted by ruling R81.
func readBack(it *Item, lines []Line) string {
	type key struct{ e, p int }
	got := map[key]*[2][]byte{}
	for _, l := range lines {
		side := map[LineKind]int{LineOld: 0, LineNew: 1}
		s, ok := side[l.Kind]
		if !ok {
			continue
		}
		sign := "-+"[s]
		if l.Prefix != 1 || len(l.Text) < 1 || l.Text[0] != sign {
			return fmt.Sprintf("a line without its sign: %q", l.Text)
		}
		if l.Hex && l.Exact {
			return fmt.Sprintf("a hex line claims to be the bytes: %q", l.Text)
		}
		k := key{l.Excerpt, l.Part}
		if got[k] == nil {
			got[k] = &[2][]byte{}
		}
		var b []byte
		if l.Hex {
			b, ok = readback.HexLine(l.Text[1:], len(got[k][s]))
		} else {
			b, ok = readback.DecodeLine(l.Text[1:])
		}
		if !ok {
			return fmt.Sprintf("a line no bytes encode: %q", l.Text)
		}
		got[k][s] = append(got[k][s], b...)
	}
	for ei, e := range it.Excerpts {
		for pi, pt := range e.Parts {
			g := got[key{ei, pi}]
			if g == nil {
				g = &[2][]byte{}
			}
			if !bytes.Equal(g[0], pt.Old) || !bytes.Equal(g[1], pt.New) {
				return fmt.Sprintf("part %d of excerpt %d reads back as -%q +%q, want -%q +%q", pi, ei, g[0], g[1], pt.Old, pt.New)
			}
			delete(got, key{ei, pi})
		}
	}
	if len(got) > 0 {
		return fmt.Sprintf("%d parts in the text that the item does not have", len(got))
	}
	return ""
}

// HX2: a hex dump is a picture of the bytes, never the bytes: no hex line
// is Exact, so nothing shows it as the file's own text.
func TestR81NHexLinesAreNeverTheBytes(t *testing.T) {
	for _, b := range [][]byte{{0xff}, {0xff, 'a', '\n'}, bytes.Repeat([]byte{0, 1, 2, 0xfe}, 9)} {
		it := itemOfBytes(t, nil, b, false)
		hex := 0
		for _, l := range it.Lines() {
			if l.Hex {
				hex++
			}
		}
		if hex == 0 {
			t.Fatalf("%q is not shown as hex", b)
		}
		if what := readBack(it, it.Lines()); what != "" {
			t.Errorf("%q: %s", b, what)
		}
	}
}

// Property (b) of front's ruling (b), on generated items: a mark stops
// counting when its item's bytes, mode or place change (the content id;
// rulings R81, P3). The pane's half, on real files, is ui's
// TestR81NPaneRowsReadBackAndMarksLapse.
func TestR81NMarkLapsesOnBytesModeOrPlace(t *testing.T) {
	changes := map[string]func(ex []Excerpt) bool{
		"bytes": func(ex []Excerpt) bool {
			for i := range ex {
				for j := range ex[i].Parts {
					if p := &ex[i].Parts[j]; len(p.New) > 0 {
						p.New[len(p.New)/2]++
						return true
					}
				}
			}
			return false
		},
		"mode": func(ex []Excerpt) bool {
			ex[0].NewMode = map[changeset.Mode]changeset.Mode{changeset.ModeExec: changeset.ModeFile}[ex[0].NewMode]
			if ex[0].NewMode == 0 {
				ex[0].NewMode = changeset.ModeExec
			}
			return true
		},
		"place": func(ex []Excerpt) bool {
			for i := range ex {
				for j := range ex[i].Parts {
					if p := &ex[i].Parts[j]; p.Lines {
						p.BaseOff += 1 + len(p.Old)
						return true
					}
				}
			}
			return false
		},
	}
	tried := map[string]int{}
	for seed := range uint64(seeds() * 20) {
		r := rand.New(rand.NewPCG(seed, 811))
		mk := func(ex []Excerpt) *Item {
			it := &Item{OldPath: "p", NewPath: "p", Excerpts: ex}
			it.Content, it.Old, it.New = hashContent("s", "p", "p", ex)
			return it
		}
		was := mk(randExcerpts(r))
		m := cleanMarks([]Mark{{Scope: "s", Content: was.Content, Old: was.Old, New: was.New, Place: was.place()}}, "s")
		if res := resolve([]*Item{was}, m); res.state[was] != Reviewed {
			t.Fatalf("seed %d: premise: the mark does not apply: %v", seed, res.state[was])
		}
		for name, change := range changes {
			ex := slices.Clone(was.Excerpts)
			for i := range ex {
				ex[i].Parts = slices.Clone(ex[i].Parts)
				for j := range ex[i].Parts {
					ex[i].Parts[j].New = slices.Clone(ex[i].Parts[j].New)
				}
			}
			if !change(ex) {
				continue
			}
			tried[name]++
			now := mk(ex)
			if res := resolve([]*Item{now}, m); res.state[now] == Reviewed {
				t.Errorf("seed %d: the item's %s changed and its mark still counts:\n%s", seed, name, Text(now.Lines()))
			}
		}
	}
	if len(tried) != len(changes) {
		t.Fatalf("premise: tried %v", tried)
	}
}

// A mark stored before ruling R37 while its item was folded under another
// item's text (Mark.Repeat) is read as it always was: it never applies,
// and its item says why (RP44, RP115; the store format outlives the folds).
func TestR81NMarkFromAFoldNeverApplies(t *testing.T) {
	l := build(t, synth(t, "base1", tree{"a.go": []byte("package a\n")}, tree{"a.go": []byte("package a\n\nvar v = 1\n")}))
	plain, err := Build(l, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	it := plain.Items[0]
	m := Mark{Scope: plain.Scope, Content: it.Content, Old: it.Old, New: it.New, Place: it.place(), Title: it.Header.Title, Repeat: ContentID{1}}
	d, err := Build(l, []Mark{m}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := d.Items[0]
	if (got.State == Reviewed) || !strings.Contains(Text(got.Lines()), lapsedFromFold) {
		t.Errorf("a mark made while folded: %v\n%s", got.State, Text(got.Lines()))
	}
}
