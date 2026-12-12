package ui

// R74, attacked: an index answer never lands in a file with unsaved
// changes at the question or at the landing, and says so where it is
// seen; gopls's lands while its range spells the name.

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

const r74B = "package a\n\nfunc Helper() {}\n\n// — 🙂\n"

func r74Files() map[string]string {
	return map[string]string{
		"a.go": defSrc + "\n// ünicode\nfunc B() {\n\tÉtéFonction()\n}\n" + strings.Repeat("// more\n", 120),
		"b.go": r74B,
		"c.go": "package a\n\nfunc Helper() {}\n",
		"d.go": "package a\n",
		"a_long_ünicode_file_name_of_a_generated_package_test.go": "package a\n",
	}
}

func (r *defRig) r74Open(name string) {
	r.t.Helper()
	if err := r.w.Open(r.h, name, nil); err != nil {
		r.t.Fatal(err)
	}
	r.until(name, func() bool { r.frame(); return r.w.cur.path == name })
}

// r74Tab makes b.go a tab behind a.go, edited if text is not "".
func (r *defRig) r74Tab(text string) {
	r.t.Helper()
	r.r74Open("b.go")
	if text != "" {
		ed := r.w.cur.ed
		ed.ReplaceText(0, ed.Len(), text)
		r.frame()
	}
	r.r74Open("a.go")
}

func (r *defRig) r74Merge(text string) {
	r.t.Helper()
	b := r.w.tabs["b.go"]
	r.g.Store.(*memStore).set(b.doc.Path, text)
	b.doc.CheckDisk()
	r.until("the reload", func() bool {
		r.frame()
		return strings.Contains(b.doc.Buf.Snapshot().Text().String(), "agent") && !b.doc.Busy()
	})
}

// what a refusal leaves as it was
func (r *defRig) r74State() string {
	w := r.w
	m := w.cur.ed.Selections().Main()
	s := fmt.Sprint("file ", w.cur.path, " caret ", m, " pane ", w.target(), " steps ", len(w.nav.back))
	if b := w.tabs["b.go"]; b != nil {
		s += fmt.Sprint(" b ", b.ed.Selections().Main().Empty())
	}
	if w.listResults() != nil {
		s += fmt.Sprint(" mb ", len(w.listResults().xs))
		if _, ed := w.listResults().list.Focused(); ed != nil {
			s += fmt.Sprint(" at ", ed.Selections().Main())
		}
	}
	return s
}

func (r *defRig) painted(s string) bool {
	r.c.keep = true
	r.frame()
	r.frame()
	return slices.Contains(r.c.texts, s)
}

func r74Answer(layer string, stale bool, hits ...wire.LookupHit) wire.LookupResult {
	if len(hits) == 0 {
		hits = []wire.LookupHit{{Path: "b.go", Line: 3, Col: 6, Text: "func Helper() {}"}}
	}
	for i := range hits {
		if hits[i].Path == "b.go" {
			hits[i].Stale = hits[i].Stale || stale
		}
	}
	return wire.LookupResult{Layer: layer, Fallback: "gopls off for this repo", Groups: []wire.HitGroup{{Hits: hits}}}
}

// Every event between the question, the answer, the read or the turn, and
// the landing, for both layers.
func TestR74EveryEventBeforeTheLanding(t *testing.T) {
	const above = "// typed\n" // moves line 3
	events := []struct {
		name string
		do   func(r *defRig)
	}{
		{"nothing", func(*defRig) {}},
		{"focus loss", func(r *defRig) { r.w.Event(r.h, port.FocusEvent{}) }},
		{"scroll", (*defRig).wheel},
		// (a buffer edit: the input method's offsets put it on line 2 of "unsaved above")
		{"agent edit below", func(r *defRig) { r.put("b.go", "", "x") }},
		{"agent edit above", func(r *defRig) { r.w.tabs["b.go"].ed.ReplaceText(0, 0, above) }},
		{"save", func(r *defRig) {
			d := r.w.tabs["b.go"].doc
			d.Save(false)
			d.WaitSave()
			r.until("the save", func() bool { r.frame(); return !d.Busy() })
		}},
		{"undo to clean", func(r *defRig) {
			b := r.w.tabs["b.go"]
			for range 4 {
				if !b.doc.Modified() {
					break
				}
				// the editor's own undo: not a key of the person's here
				b.ed.Event(paneHost{r.h}, port.Stroke{Key: port.KeyRune, Rune: 'Z', Mods: port.ModCmd})
			}
		}},
		{"reload, or merge", func(r *defRig) { r.r74Merge("package a\n// agent\n\nfunc Helper() {}\n\n// — 🙂\n") }},
		{"close", func(r *defRig) {
			b := r.w.tabs["b.go"]
			if b.doc.Modified() {
				b.doc.Save(false)
				b.doc.WaitSave()
			}
			if err := r.w.CloseFile(r.h, "b.go"); err != nil {
				r.t.Fatal(err)
			}
		}},
	}
	for _, layer := range []string{wire.LayerIndex, wire.LayerGopls} {
		for _, dirty := range []string{"", r74B + "// typed\n", above + r74B} {
			for _, moment := range []string{"after the question", "after the answer"} {
				for _, ev := range events {
					state := map[string]string{"": "clean", r74B + "// typed\n": "unsaved below", above + r74B: "unsaved above"}[dirty]
					t.Run(strings.Join([]string{layer, state, moment, ev.name}, "/"), func(t *testing.T) {
						if moment == "after the answer" {
							t.Skip("retired by R96: the answer no longer waits for its turn behind a newer request, so an open target's answer lands at once; the gap between the answer and a read is TestR74WhileTheTargetIsRead's")
						}
						r := newDefRigOf(t, r74Files())
						r.r74Tab(dirty)
						atQuestion := r.w.tabs["b.go"].doc.Modified()
						if atQuestion != (dirty != "") {
							t.Fatal("setup: not as saved or unsaved as said")
						}
						a := r.click("Helper")
						// gopls is fed the buffer: its line is the definition's there
						hit := wire.LookupHit{Path: "b.go", Line: 3, Col: 6, Text: "func Helper() {}"}
						if layer == wire.LayerGopls && strings.HasPrefix(dirty, above) {
							hit.Line = 4
						}
						stale := atQuestion // as dirtyIndex and finish mark it
						var o *Opening
						if moment == "after the answer" {
							o = r.w.Place() // a newer request, pending: the answer waits for its turn
							a.answer <- r74Answer(layer, stale, hit)
							r.until("the answer taken in", func() bool {
								r.frame()
								r.w.mu.Lock()
								defer r.w.mu.Unlock()
								return r.w.checks == 0
							})
						}
						ev.do(r)
						r.frame()
						before := r.r74State()
						unsaved, spelled := false, true
						if b := r.w.tabs["b.go"]; b != nil {
							unsaved = b.doc.Modified()
							lines := strings.Split(b.doc.Buf.Snapshot().Text().String(), "\n")
							spelled = hit.Line <= len(lines) && strings.HasPrefix(lines[hit.Line-1], "func Helper")
						}
						if o != nil {
							o.End()
						} else {
							a.answer <- r74Answer(layer, stale, hit)
						}
						r.settle()
						msg := r.w.Message()
						closedParked := o != nil && ev.name == "close" // its tab closed while it waited: withdrawn as before
						switch {
						case layer == wire.LayerIndex && (atQuestion || unsaved), layer == wire.LayerGopls && !spelled:
							if closedParked && msg == "" && r.w.cur.path == "a.go" && r.w.tabs["b.go"] == nil {
								return
							}
							if !strings.HasPrefix(msg, "not shown: ") || r.r74State() != before || r.w.inBg != nil {
								t.Fatalf("not refused: said %q\n is  %s\n was %s", msg, r.r74State(), before)
							}
							if !r.painted(msg) {
								t.Fatalf("%q is not painted", msg)
							}
						case closedParked:
						default: // as before
							if layer == wire.LayerIndex && !spelled {
								return // clean and moved: R74 does not speak of it (calib 2)
							}
							if r.w.cur.path != "b.go" || r.selected() != "Helper" || !strings.HasPrefix(msg, "definition of Helper:") {
								t.Fatalf("not landed: %s, %q selected, %q", r.w.cur.path, r.selected(), msg)
							}
						}
					})
				}
			}
		}
	}
}

// A target not open when asked: between the answer and the read, and at
// the read.
func TestR74WhileTheTargetIsRead(t *testing.T) {
	for _, c := range []struct {
		name, layer, disk string
		stale, shown      bool
	}{
		{"index, clean", wire.LayerIndex, "", false, true},
		{"index, unsaved at the question and closed since", wire.LayerIndex, "", true, false},
		{"gopls, clean", wire.LayerGopls, "", false, true},
		{"gopls, changed under the read", wire.LayerGopls, "package a\n// agent\n\nfunc Helper() {}\n", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newDefRigOf(t, r74Files())
			b := filepath.Join(r.w.cfg.Root, "b.go")
			gate := r.g.gate(b)
			a := r.click("Helper")
			before := r.r74State()
			a.answer <- r74Answer(c.layer, c.stale)
			if c.stale {
				r.settle()
				if n, _ := r.g.count(b); n != 0 || r.w.tabs["b.go"] != nil {
					t.Fatal("a refusal known at the answer read the file and made a tab")
				}
			} else {
				r.until("the read", func() bool { r.frame(); n, _ := r.g.count(b); return n > 0 })
				r.w.Event(r.h, port.FocusEvent{})
				if c.disk != "" {
					r.g.Store.(*memStore).set(b, c.disk)
				}
			}
			close(gate)
			r.settle()
			if c.shown {
				if r.w.cur.path != "b.go" || r.selected() != "Helper" {
					t.Fatalf("not landed: %q", r.w.Message())
				}
			} else if !strings.HasPrefix(r.w.Message(), "not shown: ") || r.w.cur.path != "a.go" || !strings.HasPrefix(r.r74State(), strings.Split(before, " b ")[0]) {
				t.Fatalf("landed: %s, %q", r.r74State(), r.w.Message())
			}
		})
	}
}

// R64a's check: the range spells the name, whole, at the landing.
func TestR74GoplsRangeSpellsTheName(t *testing.T) {
	for _, c := range []struct {
		name, text, word string
		line, col        int
		unconverted      bool
		shown            bool
	}{
		{"spelled", "// x\n" + r74B, "Helper", 4, 6, false, true},
		{"another name", "package a\n\nfunc Other_() {}\n", "Helper", 3, 6, false, false},
		{"a longer name", "package a\n\nfunc Helper2() {}\n", "Helper", 3, 6, false, false},
		{"into the name, not at it", "package a\n\nfunc Helper() {}\n", "Helper", 3, 8, false, false},
		{"the end of a longer name", "package a\n\nfunc MyHelper() {}\n", "Helper", 3, 8, false, false},
		{"a blank line", "package a\n\n\nfunc Helper() {}\n", "Helper", 3, 6, false, false},
		{"past the line", "package a\n\nfunc\nHelper()\n", "Helper", 3, 7, false, false},
		{"past the end", "package a\n", "Helper", 30, 6, false, false},
		{"inside a character", "package a\n\nfu—c Helper() {}\n", "Helper", 3, 4, false, false},
		{"unconverted, unsaved", r74B + "// x\n", "Helper", 3, 6, true, false},
		{"unconverted, clean: as before", "", "Helper", 3, 6, true, true},
		{"non-ASCII", "package a\n\n// é\nfunc ÉtéFonction() {}\n", "ÉtéFonction", 4, 6, false, true},
		{"non-ASCII, a longer name", "package a\n\nfunc ÉtéFonctionné() {}\n", "ÉtéFonction", 3, 6, false, false},
		{"crlf", "package a\r\n\r\nfunc Helper() {}\r\n", "Helper", 3, 6, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newDefRigOf(t, r74Files())
			r.r74Tab(c.text)
			a := r.click(c.word)
			a.answer <- r74Answer(wire.LayerGopls, c.text != "", wire.LookupHit{Path: "b.go", Line: c.line, Col: c.col, ColsUnconverted: c.unconverted})
			r.settle()
			msg := r.w.Message()
			if c.shown && (r.w.cur.path != "b.go" || strings.Contains(msg, "not shown")) {
				t.Fatalf("not landed: %q", msg)
			}
			if c.shown && !c.unconverted && r.selected() != c.word {
				t.Fatalf("%q selected", r.selected())
			}
			if !c.shown && (r.w.cur.path != "a.go" || !strings.HasPrefix(msg, "not shown: ") || len(r.w.nav.back) != r.navBefore) {
				t.Fatalf("landed in %s: %q", r.w.cur.path, msg)
			}
		})
	}
}

// gopls reads a byte order mark from the disk and none from the buffer it
// is fed (found with real gopls).
func TestR74GoplsByteOrderMark(t *testing.T) {
	const line = "package a; func Helper() {}"
	for _, unsaved := range []bool{false, true} {
		files := r74Files()
		files["b.go"] = "\ufeff" + line + "\n"
		r := newDefRigOf(t, files)
		col := strings.Index(line, "Helper") + 1
		if unsaved {
			r.r74Tab(line + "\n// typed\n")
		} else {
			r.r74Tab("")
			col += len("\ufeff")
		}
		a := r.click("Helper")
		a.answer <- r74Answer(wire.LayerGopls, unsaved, wire.LookupHit{Path: "b.go", Line: 1, Col: col})
		r.settle()
		if r.w.cur.path != "b.go" {
			t.Fatalf("unsaved %v: %q", unsaved, r.w.Message())
		}
	}
}

// Several: an index hit in an unsaved file is never one of those shown.
func TestR74Several(t *testing.T) {
	hits := func(paths ...string) (out []wire.LookupHit) {
		for _, p := range paths {
			out = append(out, wire.LookupHit{Path: p, Line: 3, Col: 6, Text: "func Helper() {}"})
		}
		return out
	}
	for _, c := range []struct {
		name         string
		paths        []string
		stale, dirty bool
		shown        int
	}{
		{"clean", []string{"b.go", "c.go"}, false, false, 2},
		{"one unsaved", []string{"b.go", "c.go"}, true, true, 1},
		{"one unsaved at the question, saved since", []string{"c.go", "b.go"}, true, false, 1},
		{"one unsaved at the landing", []string{"c.go", "b.go"}, false, true, 1},
		{"another spelling of the unsaved", []string{"./b.go", "c.go"}, false, true, 1},
		{"all unsaved", []string{"b.go", "./b.go"}, false, true, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newDefRigOf(t, r74Files())
			text := ""
			if c.dirty {
				text = strings.Replace(r74B, "Helper", "Other", 1)
			}
			r.r74Tab(text)
			a := r.click("Helper")
			before := r.r74State()
			hs := hits(c.paths...)
			if c.name == "all unsaved" {
				hs[1].Line = 5 // another line, or it is one hit
			}
			a.answer <- r74Answer(wire.LayerIndex, c.stale, hs...)
			r.settle()
			msg, dump := r.w.Message(), r.w.MultibufferDump()
			switch c.shown {
			case 2:
				if !strings.HasPrefix(msg, "2 by name: Helper") {
					t.Fatalf("%q", msg)
				}
			case 1:
				if !strings.Contains(msg, "not shown: ") || !r.painted(msg) || r.w.listResults() == nil || len(r.w.listResults().xs) != 1 || !strings.Contains(dump, "c.go") || strings.Contains(dump, "b.go") {
					t.Fatalf("%q painted? shows:\n%s", msg, dump)
				}
			case 0:
				if !strings.HasPrefix(msg, "not shown: ") || r.r74State() != before || r.w.listResults() != nil {
					t.Fatalf("%q, %s, was %s", msg, r.r74State(), before)
				}
			}
		})
	}
}

// "Not shown" and why, painted, wherever the keys are and whatever else
// the header or the order of opens has to say.
func TestR74RefusalIsPainted(t *testing.T) {
	long := "a_long_ünicode_file_name_of_a_generated_package_test.go"
	for _, px := range []float32{120 * 8, 200 * 8, 800} {
		for _, where := range []string{
			"file pane", "key", "long name", "non-ASCII name", "unsaved and several files", "a conflict in the header",
			"multibuffer", "the keys moved to the review", "one pane", "comment box", "an older open pending", "a newer open stalled",
		} {
			t.Run(fmt.Sprintf("%v/%s", px, where), func(t *testing.T) {
				r := newDefRigOf(t, r74Files())
				r.size.X = px
				r.r74Tab(r74B + "// typed\n")
				word, stale := "Helper", true
				switch where {
				case "long name":
					r.r74Open(long)
					ed := r.w.cur.ed
					ed.ReplaceText(0, ed.Len(), "package a\n\nvar _ = Helper\n")
				case "non-ASCII name":
					word = "ÉtéFonction"
				case "unsaved and several files":
					r.r74Open("c.go")
					r.r74Open("d.go")
					r.r74Open("a.go")
					ed := r.w.cur.ed
					ed.ReplaceText(ed.Len(), ed.Len(), "// typed\n")
				case "a conflict in the header":
					ed, d := r.w.cur.ed, r.w.cur.doc
					ed.ReplaceText(ed.Len(), ed.Len(), "// typed\n")
					r.g.Store.(*memStore).set(d.Path, "\x00\x01\x02 not text\x00")
					d.CheckDisk()
					r.until("a conflict", func() bool { r.frame(); _, warn := ed.Notes(); return warn })
				case "multibuffer":
					if err := r.w.OpenMultibuffer(r.h, []string{"a.go:1-6"}); err != nil {
						t.Fatal(err)
					}
					r.settle()
					if err := r.w.MultibufferGoTo(r.h, "Helper"); err != nil {
						t.Fatal(err)
					}
				case "one pane":
					r.w.cfg.Layout = LayoutFile
				}
				r.frame()
				var gate chan struct{}
				if where == "an older open pending" || where == "a newer open stalled" {
					gate = r.g.gate(filepath.Join(r.w.cfg.Root, "c.go"))
					defer close(gate)
				}
				if where == "an older open pending" {
					if err := r.w.Open(r.h, "c.go", nil); err != nil {
						t.Fatal(err)
					}
				}
				var a *defAsked
				if where == "key" || where == "multibuffer" {
					if where == "key" {
						at := strings.Index(defSrc, "Helper")
						r.w.cur.ed.SelectRange(r.h, at, at)
					}
					if !r.w.Run(r.h, CmdDefinition) {
						t.Fatal("no key")
					}
					a = <-r.asked
				} else {
					a = r.click(word)
				}
				switch where {
				case "the keys moved to the review":
					r.press(port.Point{X: r.w.reviewRect().Min.X + 40, Y: r.w.reviewRect().Min.Y + 40}, 0)
				case "comment box":
					r.w.beginComment(r.h)
				case "a newer open stalled":
					if err := r.w.Open(r.h, "c.go", nil); err != nil {
						t.Fatal(err)
					}
					time.Sleep(60 * time.Millisecond)
				}
				a.answer <- r74Answer(wire.LayerIndex, stale)
				r.until("the refusal", func() bool { r.frame(); return strings.HasPrefix(r.w.Message(), "not shown: ") })
				r.frame()
				r.frame()
				if msg := r.w.Message(); msg != "not shown: unsaved" || !r.painted(msg) {
					t.Fatalf("%q is not painted (%v wide): %q", msg, px, r.c.texts)
				}
			})
		}
	}
}

// One pane, the keys taken to the review meanwhile (an agent's show): the
// file's header is off screen, and the key line says it.
func TestR74RefusalWithTheFileHeaderHidden(t *testing.T) {
	for _, mb := range []bool{false, true} {
		r := newDefRigOf(t, r74Files())
		r.size.X = 800
		r.w.cfg.Layout = LayoutFile
		if !mb {
			r.size.X = 400 // an embedded pane: the coverage takes the review header's room
		}
		r.r74Tab(r74B + "// typed\n")
		a := r.click("Helper")
		if mb {
			if err := r.w.OpenMultibuffer(r.h, []string{"c.go:1-3"}); err != nil {
				t.Fatal(err)
			}
		} else {
			r.w.setFocus(r.h, paneRight)
		}
		r.frame()
		a.answer <- r74Answer(wire.LayerIndex, true)
		r.settle()
		if !r.painted("not shown: unsaved") {
			t.Fatalf("multibuffer %v: not painted: %q", mb, r.c.texts)
		}
	}
}

// Repeat press, and two requests: the last one's word stands.
func TestR74RepeatAndTwoRequests(t *testing.T) {
	r := newDefRigOf(t, r74Files())
	r.r74Tab(r74B + "// typed\n")
	before := ""
	for range 3 {
		a := r.click("Helper")
		before = r.r74State()
		a.answer <- r74Answer(wire.LayerIndex, true)
		r.settle()
		if r.w.Message() != "not shown: unsaved" || r.r74State() != before || len(r.w.nav.back) != r.navBefore {
			t.Fatalf("%q, %s, was %s", r.w.Message(), r.r74State(), before)
		}
	}
	old := r.click("Helper")
	cur := r.click("Other")
	old.answer <- r74Answer(wire.LayerIndex, true)
	r.until("the older taken in", func() bool { r.frame(); r.w.mu.Lock(); defer r.w.mu.Unlock(); return r.w.checks == 1 })
	r.frame()
	if m := r.w.Message(); !strings.HasPrefix(m, "finding the definition of Other") {
		t.Fatalf("the older's refusal over the newer's note: %q", m)
	}
	cur.answer <- defAt("c.go")
	r.settle()
	if r.w.cur.path != "c.go" {
		t.Fatalf("%q", r.w.Message())
	}
	// refused, and a new request before the next frame
	r.r74Open("a.go")
	a := r.click("Helper")
	a.answer <- r74Answer(wire.LayerIndex, true)
	for range 500 {
		r.w.mu.Lock()
		n := len(r.w.jobs)
		r.w.mu.Unlock()
		if n > 0 {
			break
		}
	}
	r.frame()
	b := r.click("Other")
	if m := r.w.Message(); !strings.HasPrefix(m, "finding the definition of Other") {
		t.Fatalf("the refusal over the newer's note: %q", m)
	}
	b.answer <- defAt("c.go")
	r.settle()
}
