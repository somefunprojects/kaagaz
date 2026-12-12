package ui

// Promises of the calibration batch, attacked:
//  1. several definitions are shown where the person is looking, also from
//     an entered multibuffer file, and back loses nothing;
//  3. a press that jumped leaves no gesture on.

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/pairwise"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

func landFiles() map[string]string {
	return map[string]string{
		"a.go": defSrc + strings.Repeat("// more\n", 300),
		"x.go": "package a\n\nfunc X() {\n\tHelper() // héllo — 🙂\n}\n\nfunc Y() {\n}\n" + strings.Repeat("// x\n", 120),
		"b.go": "package a\n\nfunc Helper() {}\n\n\n\n\n\nfunc Helper() {}\n", // the same line twice
		"c.go": "package a\n\nfunc Helper() {}\n",
		"d.go": "package a\n",
	}
}

func several() wire.LookupResult {
	v := defAt("b.go", "c.go")
	v.Layer = wire.LayerGopls
	return v
}

func (r *defRig) ask() *defAsked {
	r.t.Helper()
	select {
	case a := <-r.asked:
		return a
	case <-time.After(5 * time.Second):
		r.t.Fatalf("no lookup (%q)", r.w.Message())
	}
	return nil
}

func (r *defRig) openMb(specs ...string) {
	r.t.Helper()
	if err := r.w.OpenMultibuffer(r.h, specs); err != nil {
		r.t.Fatal(err)
	}
	r.settle()
}

// mbPoint puts the multibuffer's caret on name and is where its second
// letter is.
func (r *defRig) mbPoint(name string) port.Point {
	r.t.Helper()
	if r.w.listResults().m.Entered() != "" { // MultibufferGoTo searches excerpts only
		_, ed := r.w.MultibufferList().Focused()
		if ed == nil {
			r.t.Fatal("no caret in the entered file")
		}
		at := strings.Index(ed.Text(), name)
		ed.SelectRange(r.h, at, at)
	} else if err := r.w.MultibufferGoTo(r.h, name); err != nil {
		r.t.Fatal(err)
	}
	r.frame()
	r.frame()
	g, ok := r.w.MultibufferList().TextInput().CaretGeom()
	if !ok {
		r.t.Fatalf("no caret at %q in the multibuffer", name)
	}
	return port.Point{X: r.w.reviewRect().Min.X + g.X + 9, Y: r.w.reviewRect().Min.Y + g.Baseline - 2}
}

// the places a lookup is made from; each returns the point to cmd-click
var landFrom = []struct {
	name string
	at   func(r *defRig) port.Point
}{
	{"the file pane", func(r *defRig) port.Point { return r.point("Helper") }},
	{"the file pane, a multibuffer beside it", func(r *defRig) port.Point {
		r.openMb("x.go:1-8", "a.go:1-6")
		r.w.setFocus(r.h, paneLeft)
		r.frame()
		return r.point("Helper")
	}},
	{"a multibuffer excerpt", func(r *defRig) port.Point {
		r.openMb("x.go:1-8", "a.go:1-6")
		return r.mbPoint("Helper")
	}},
	{"an entered file", func(r *defRig) port.Point {
		r.openMb("x.go:1-8", "a.go:1-6")
		r.mbPoint("Helper")
		if !r.w.mbEnterHere(r.h, r.w.listResults(), 0) {
			r.t.Fatal("cannot enter")
		}
		r.settle()
		return r.mbPoint("Helper")
	}},
}

func (r *defRig) defsShown() {
	r.t.Helper()
	w := r.w
	dump := w.MultibufferDump()
	switch {
	case w.listResults() == nil || w.listResults().m.Entered() != "":
		r.t.Fatalf("the definitions are behind something (%q)", w.Message())
	case !visible(w.reviewRect()):
		r.t.Fatal("the definitions' pane is not on the screen")
	case strings.Count(dump, "func Helper() {}") != 2 || !strings.Contains(dump, "b.go") || !strings.Contains(dump, "c.go"):
		r.t.Fatalf("not both definitions on the screen (%q):\n%s", w.Message(), dump)
	case w.target() != paneRight:
		r.t.Fatalf("the keys are in pane %v, not on the definitions", w.target())
	case w.dropdown.open():
		r.t.Fatal("a dropdown lies over the landing")
	case w.Message() != "2 definitions of Helper":
		r.t.Fatalf("said %q", w.Message())
	}
}

// where is everything back has to bring back.
func (r *defRig) where() string {
	w := r.w
	m := w.cur.ed.Selections().Main()
	s := fmt.Sprintf("pane %v file %s %d-%d", w.target(), w.cur.path, m.Anchor, m.Head)
	if w.listResults() != nil {
		s += fmt.Sprintf(" entered %q", w.listResults().m.Entered())
		if _, ed := w.listResults().list.Focused(); ed != nil {
			m := ed.Selections().Main()
			s += fmt.Sprintf(" caret %d-%d", m.Anchor, m.Head)
		}
		s += "\n" + w.MultibufferDump()
	}
	return s
}

func TestSeveralDefinitionsShownAndBackLosesNothing(t *testing.T) {
	whilePending := []struct {
		name  string
		moves bool // moves the caret or the view, so back's exact picture is not compared
		do    func(r *defRig)
	}{
		{"nothing", false, func(*defRig) {}},
		{"input method echo", false, func(r *defRig) { r.w.TextInput().SetMarkedRange(-1, -1) }},
		{"focus loss", false, func(r *defRig) {
			r.w.Event(r.h, port.FocusEvent{})
			r.w.Event(r.h, port.FocusEvent{Focused: true})
		}},
		{"scroll", true, (*defRig).wheel},
		{"a press in the other pane", true, func(r *defRig) {
			p := r.w.reviewRect()
			if r.w.target() == paneRight {
				p = r.w.fileRect()
			}
			if visible(p) {
				r.press(port.Point{X: p.Min.X + 90, Y: p.Min.Y + 30}, 0)
			}
		}},
		{"a crumb's dropdown", true, func(r *defRig) { r.w.dropdown = &dirList{dir: r.w.cfg.Root, rows: []dirRow{{name: "a.go"}}} }},
		{"a comment box", true, func(r *defRig) {
			if r.w.target() == paneLeft {
				r.w.beginComment(r.h) // as the gutter's button does: no key
			}
		}},
	}
	for _, layout := range []string{"wide", "file only", "narrow"} {
		for _, from := range landFrom {
			for _, ev := range whilePending {
				t.Run(layout+"/"+from.name+"/"+ev.name, func(t *testing.T) {
					r := newDefRigOf(t, landFiles())
					switch layout {
					case "file only":
						r.w.cfg.Layout = LayoutFile
					case "narrow":
						r.size.X = 2*minPane - 1
					}
					r.frame()
					var a *defAsked
					if layout == "narrow" { // too narrow to aim at: the key
						switch from.name {
						case "the file pane":
							at := strings.Index(defSrc, "Helper")
							r.w.cur.ed.SelectRange(r.h, at, at)
						default:
							r.size.X = 1100
							r.frame()
							from.at(r)
							r.size.X = 2*minPane - 1
							r.frame()
							if from.name == "the file pane, a multibuffer beside it" {
								at := strings.Index(defSrc, "Helper")
								r.w.cur.ed.SelectRange(r.h, at, at)
							}
						}
						if !r.w.Run(r.h, CmdDefinition) {
							t.Fatal("no definition key")
						}
					} else {
						r.press(from.at(r), port.ModCmd)
					}
					r.frame()
					r.frame()
					a = r.ask()
					before := r.where()
					ev.do(r)
					r.frame()
					a.answer <- several()
					r.settle()
					if layout == "narrow" { // the rows are too narrow to read: wide to look
						if !visible(r.w.reviewRect()) {
							t.Fatal("narrow: the definitions' pane is not the one shown")
						}
						r.size.X = 1100
						r.frame()
					}
					r.defsShown()
					if !r.w.navStep(r.h, false) {
						t.Fatal("no back")
					}
					if layout == "narrow" {
						r.size.X = 2*minPane - 1
					}
					r.settle()
					r.frame()
					// with no multibuffer before, the definitions stay beside
					// the file: only the file and the keys are back's
					after, want := r.where(), before
					if from.name == "the file pane" {
						after, _, _ = strings.Cut(after, " entered")
						want, _, _ = strings.Cut(want, " entered")
					}
					if !ev.moves && after != want {
						t.Fatalf("back is not where the lookup was made:\n%s\nwant\n%s", after, want)
					}
					if from.name == "an entered file" && r.w.listResults().m.Entered() != "x.go" {
						t.Fatalf("back lost the entered file: %q", r.w.listResults().m.Entered())
					}
				})
			}
		}
	}
}

func TestBackFromEnteredThenTheExactPlace(t *testing.T) {
	r := newDefRigOf(t, landFiles())
	r.openMb("a.go:1-120", "x.go:1-8")
	r.mbPoint("Helper")
	exact := r.where()
	if !r.w.mbEnterHere(r.h, r.w.listResults(), 0) {
		t.Fatal("cannot enter")
	}
	r.settle()
	r.press(r.mbPoint("Helper"), port.ModCmd)
	r.ask().answer <- several()
	r.settle()
	r.defsShown()
	// a definition entered, and back out of it: the definitions again
	r.mbPoint("func Helper")
	if !r.w.mbEnterHere(r.h, r.w.listResults(), 0) {
		t.Fatal("cannot enter a definition")
	}
	r.settle()
	if !r.w.navStep(r.h, false) {
		t.Fatal("no back out of the definition")
	}
	r.settle()
	if r.w.listResults().m.Entered() != "" || strings.Count(r.w.MultibufferDump(), "func Helper() {}") != 2 {
		t.Fatalf("back from an entered definition lost the definitions:\n%s", r.w.MultibufferDump())
	}
	for _, want := range []string{"a.go", ""} {
		if !r.w.navStep(r.h, false) {
			t.Fatal("no back")
		}
		r.settle()
		if got := r.w.listResults().m.Entered(); got != want {
			t.Fatalf("back: entered %q, want %q", got, want)
		}
	}
	r.frame()
	exactTail := exact[strings.Index(exact, "\n"):]
	if got := r.where(); got[strings.Index(got, "\n"):] != exactTail {
		t.Fatalf("not the exact place in the multibuffer:\n%s\nwant\n%s", got, exact)
	}
}

// What back used to lose by building the multibuffer again: repeated
// lines (rebind refuses them), folds and edits made meanwhile.
func TestBackKeepsTheMultibufferItLeft(t *testing.T) {
	r := newDefRigOf(t, landFiles())
	r.openMb("x.go:3-4", "x.go:8-8", "b.go:9-9")
	r.mbPoint("Helper")
	r.press(r.mbPoint("Helper"), port.ModCmd)
	a := r.ask()
	mb, folded := r.w.listResults().m, r.w.MultibufferList()
	mb.FoldItem(mustID(t, r, "code|b.go:9-9#0"))
	r.frame()
	a.answer <- several()
	r.settle()
	r.defsShown()
	// an agent's edit above, while it is away
	x := r.w.tabs["x.go"]
	if x == nil {
		t.Fatal("the multibuffer left for the definitions let go of its file")
	}
	x.ed.ReplaceText(0, 0, "// — an agent's line\n")
	r.frame()
	if !r.w.navStep(r.h, false) {
		t.Fatal("no back")
	}
	r.settle()
	if r.w.listResults().m != mb || r.w.MultibufferList() != folded {
		t.Fatal("back built another multibuffer")
	}
	for i, st := range r.w.listResults().m.States() {
		if st.String() != "live" {
			t.Fatalf("excerpt %d is %v after back:\n%s", i, st, r.w.MultibufferDump())
		}
	}
	if d := r.w.MultibufferDump(); !strings.Contains(d, "Helper() // héllo") || !mb.Folded("code|b.go:9-9#0") {
		t.Fatalf("not as it was left:\n%s", d)
	}
}

func mustID(t *testing.T, r *defRig, key string) view.ItemID {
	t.Helper()
	id, ok := r.w.listResults().m.ID(key)
	if !ok {
		t.Fatalf("no entry %q", key)
	}
	return id
}

// The same answer again, after an excerpt of it was folded: shown, not
// folded away or "gone" by an earlier lookup's bind.
func TestSeveralDefinitionsAgain(t *testing.T) {
	r := newDefRigOf(t, landFiles())
	for i := range 3 {
		r.w.setFocus(r.h, paneLeft)
		r.frame()
		r.press(r.point("Helper"), port.ModCmd)
		r.ask().answer <- several()
		r.settle()
		r.defsShown()
		for _, st := range r.w.listResults().m.States() {
			if st.String() != "live" {
				t.Fatalf("lookup %d: %v", i, st)
			}
		}
		id, _ := r.w.listResults().list.Focused()
		r.w.listResults().m.FoldItem(id)
		r.frame()
	}
}

// openExcerpts is everyone's: a list shown while a file is entered is
// seen (dt show --refs claimed "N references shown" the same way).
func TestExcerptsOpenedWhileEnteredAreShown(t *testing.T) {
	r := newDefRigOf(t, landFiles())
	r.openMb("x.go:1-8")
	r.mbPoint("Helper")
	if !r.w.mbEnterHere(r.h, r.w.listResults(), 0) {
		t.Fatal("cannot enter")
	}
	r.settle()
	r.openMb("c.go:3-3")
	r.frame()
	if r.w.listResults().m.Entered() != "" || !strings.Contains(r.w.MultibufferDump(), "c.go") {
		t.Fatalf("opened behind the entered file:\n%s", r.w.MultibufferDump())
	}
}

// What a lookup leaves behind ends: the multibuffers back keeps are let
// go at CloseMultibuffer and are never more than the history's steps.
func TestMultibuffersKeptForBackEnd(t *testing.T) {
	r := newDefRigOf(t, landFiles())
	r.openMb("x.go:3-4")
	for range 40 {
		r.w.setFocus(r.h, paneLeft)
		r.frame()
		r.press(r.point("Helper"), port.ModCmd)
		r.ask().answer <- several()
		r.settle()
	}
	if _, n := r.w.FileState("c.go"); n > 34 {
		t.Fatalf("c.go is held %d times", n)
	}
	for i := 0; i < 3 && r.w.Multibuffer() != nil; i++ { // tabs-a: each results tab closes by itself
		r.w.CloseMultibuffer(r.h)
	}
	r.settle()
	for _, f := range []string{"x.go", "b.go", "c.go"} {
		if st, n := r.w.FileState(f); n != 0 || st == "held" {
			t.Fatalf("%s is still %s %d after the multibuffer closed", f, st, n)
		}
	}
}

// Back's offsets follow nothing: after an edit they may be inside a
// character or past the end, and never panic.
func TestBackAfterAnEditInNonASCII(t *testing.T) {
	for _, text := range []string{strings.Repeat("🙂", 30), "—", "", "x" + strings.Repeat("é", 40)} {
		r := newDefRig(t)
		r.w.cfg.Strict = false
		r.press(r.point("Helper"), port.ModCmd)
		r.ask().answer <- defAt("b.go")
		r.settle()
		a := r.w.tabs["a.go"].ed
		a.ReplaceText(0, a.Len(), text)
		r.frame()
		if !r.w.Run(r.h, CmdMbBack) {
			t.Fatal("no back")
		}
		r.frame()
		_ = r.w.SelectedText()
		r.driver().Type("z")
		r.frame()
		if n, last := r.w.Panics(); n > 0 {
			t.Fatalf("back into %.12q: %s", text, last)
		}
		if a := r.w.Text(); !strings.Contains(a, "z") {
			t.Fatalf("back into %.12q: the caret takes no text", text)
		}
	}
}

// ---- promise 3

func (r *defRig) selections() string {
	var out []string
	for _, name := range []string{"a.go", "b.go", "c.go", "x.go"} {
		if t := r.w.tabs[name]; t != nil {
			out = append(out, fmt.Sprint(name, t.ed.Selections().Main(), t.doc.Buf.Snapshot().Text().Len()))
		}
	}
	if r.w.listResults() != nil {
		if _, ed := r.w.listResults().list.Focused(); ed != nil {
			out = append(out, fmt.Sprint("mb", ed.Selections().Main()))
		}
	}
	return strings.Join(out, "; ")
}

func TestJumpLeavesNoGesture(t *testing.T) {
	kinds := []struct {
		name string
		v    func() wire.LookupResult
	}{
		{"another file", func() wire.LookupResult { return defAt("c.go") }},
		{"its own file", func() wire.LookupResult { return defAt("a.go") }},
		{"several", several},
	}
	between := []struct {
		name string
		do   func(r *defRig, p port.Point)
	}{
		{"nothing", func(*defRig, port.Point) {}},
		{"a drag", func(r *defRig, p port.Point) {
			for d := range 4 {
				r.w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X + float32(20*d), Y: p.Y + float32(30*d)}})
			}
		}},
		{"a drag past the edge", func(r *defRig, p port.Point) {
			r.w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X, Y: r.size.Y + 50}})
			r.frame()
			time.Sleep(20 * time.Millisecond)
			r.frame()
		}},
		{"scroll", func(r *defRig, p port.Point) {
			r.w.Event(r.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: 240}})
			r.frame()
			r.frame()
		}},
		{"a move", func(r *defRig, p port.Point) {
			r.w.Event(r.h, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: p.X + 70, Y: p.Y + 90}})
		}},
		{"focus loss", func(r *defRig, p port.Point) {
			r.w.Event(r.h, port.FocusEvent{})
			r.w.Event(r.h, port.FocusEvent{Focused: true})
		}},
		{"a reload", func(r *defRig, p port.Point) {
			for _, t := range r.w.tabs {
				t.doc.CheckDisk()
			}
			r.frame()
		}},
	}
	frames := []bool{true, false}
	// Under -short, a pairwise set of from x kind x between x frame; the full
	// product runs without -short.
	// Audit (-short, counted 2026-12-07; the full product reaches the same):
	// the selection kept after the jump and back into the results list (a
	// multibuffer excerpt/another file/a drag/frame=true), back into the file
	// pane (the file pane, a multibuffer beside it/another file/a drag/frame=true).
	var keep func(...int) bool // nil at full size: every cell runs
	if testing.Short() {
		keep = pairwise.Keep([]int{len(landFrom), len(kinds), len(between), len(frames)}, nil)
	}
	for fi, from := range landFrom {
		for ki, k := range kinds {
			for bi, b := range between {
				for ri, frame := range frames {
					if keep != nil && !keep(fi, ki, bi, ri) {
						continue
					}
					t.Run(fmt.Sprintf("%s/%s/%s/frame=%v", from.name, k.name, b.name, frame), func(t *testing.T) {
						r := newDefRigOf(t, landFiles())
						p := from.at(r)
						r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: port.ModCmd, Clicks: 1})
						r.frame()
						r.ask().answer <- k.v()
						r.until("the landing", func() bool {
							r.frame()
							return strings.HasPrefix(r.w.Message(), "definition of") || strings.Contains(r.w.Message(), "definitions of")
						})
						if frame {
							r.settle()
						}
						landed := r.selections()
						b.do(r, p)
						r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Mods: port.ModCmd})
						if frame {
							r.frame()
						}
						r.w.Event(r.h, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: p.X + 50, Y: p.Y + 60}})
						r.w.Event(r.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: 200}})
						r.w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X + 90, Y: p.Y + 80}})
						r.frame()
						r.frame()
						if got := r.selections(); got != landed && frame {
							t.Fatalf("selected after the jump:\n%s\nwant\n%s", got, landed)
						}
						if !r.w.navStep(r.h, false) {
							t.Fatal("no back")
						}
						r.settle()
						r.w.Event(r.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: 120}})
						r.frame()
						r.frame()
						var ed *view.Editor
						if r.w.target() == paneRight && r.w.listResults() != nil {
							_, ed = r.w.listResults().list.Focused()
						} else {
							ed = r.w.cur.ed
						}
						if ed == nil {
							t.Fatal("back left no caret")
						}
						if m := ed.Selections().Main(); !m.Empty() {
							t.Fatalf("after back the wheel selects %d-%d", m.Anchor, m.Head)
						}
						n := utf8.RuneCountInString(ed.Text())
						r.driver().Type("z")
						r.frame()
						if got := utf8.RuneCountInString(ed.Text()); got != n+1 {
							t.Fatalf("one typed byte took %d characters to %d", n, got)
						}
					})
				}
			}
		}
	}
}

func TestRestOfTheClickThatJumped(t *testing.T) {
	for _, n := range []int{2, 3} {
		for _, kind := range []string{"c.go", "a.go", "several"} {
			t.Run(fmt.Sprintf("%s/%d", kind, n), func(t *testing.T) {
				r := newDefRigOf(t, landFiles())
				p := r.point("Helper")
				r.press(p, port.ModCmd)
				v := several()
				if kind != "several" {
					v = defAt(kind)
				}
				r.ask().answer <- v
				r.settle()
				landed := r.selections()
				for c := 2; c <= n; c++ {
					r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: port.ModCmd, Clicks: c})
					r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
				}
				r.frame()
				if got := r.selections(); got != landed {
					t.Fatalf("the rest of the click selected what it was not aimed at:\n%s\nwant\n%s", got, landed)
				}
				// a double click of its own still selects the word
				r.w.setFocus(r.h, paneLeft)
				r.w.show(r.w.tabs["a.go"])
				r.w.cur.ed.SelectRange(r.h, 0, 0)
				r.frame()
				q := r.point("package")
				r.press(q, 0)
				r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: q, Clicks: 2})
				r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: q})
				if got := r.selected(); got != "package" {
					t.Fatalf("a new double click selects %q", got)
				}
			})
		}
	}
}

// The neighbours keep their gesture: a drag in the other pane, and a
// press whose lookup found nothing.
func TestGesturesThatDidNotJumpGoOn(t *testing.T) {
	t.Run("a drag in the multibuffer, a file shown meanwhile", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		r.openMb("x.go:1-8")
		p := r.mbPoint("Helper")
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
		if err := r.w.Open(r.h, "d.go", nil); err != nil {
			t.Fatal(err)
		}
		r.until("d.go", func() bool { r.frame(); return r.w.cur.path == "d.go" })
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X + 24, Y: p.Y}})
		r.frame()
		if _, ed := r.w.listResults().list.Focused(); ed == nil || ed.Selections().Main().Empty() {
			t.Fatal("the drag in the other pane was cut off")
		}
	})
	t.Run("no definition", func(t *testing.T) {
		r := newDefRigOf(t, landFiles())
		p := r.point("Helper")
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: port.ModCmd, Clicks: 1})
		r.ask().answer <- wire.LookupResult{}
		r.settle()
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X + 24, Y: p.Y}})
		if r.w.cur.ed.Selections().Main().Empty() {
			t.Fatal("a press that found nothing no longer drags")
		}
	})
}
