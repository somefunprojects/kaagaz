package ui

// R72: a pending definition lands unless the person moved on by key, edit
// or a newer request; the hand (wheel, press, focus to the host) never
// drops it, from the click to the landing.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

const defSrc = "package a\n\nfunc A() {\n\tHelper()\n\tOther()\n}\n"

type defAsked struct {
	name   string
	answer chan wire.LookupResult
	err    chan error
}

// defRig is a workspace on a.go whose lookups answer when the test says,
// cancelled or not (an answer can always come late).
type defRig struct {
	*surface
	g     *gateStore
	asked chan *defAsked
	// navBefore is the back history's length when the last lookup was
	// asked (click): a definition not shown adds no place to it
	navBefore int
}

func newDefRig(t *testing.T) *defRig {
	long := strings.Repeat("// more\n", 300)
	return newDefRigOf(t, map[string]string{
		"a.go": defSrc + long,
		"b.go": "package a\n\nfunc Helper() {}\n",
		"c.go": "package a\n\nfunc Other() {}\n",
		"d.go": "package a\n",
	})
}

func newDefRigOf(t *testing.T, files map[string]string) *defRig {
	w, g, s := gatedWorkspace(t, files)
	r := &defRig{surface: s, g: g, asked: make(chan *defAsked, 8)}
	end := make(chan struct{})
	t.Cleanup(func() { close(end) })
	w.SetDef(func(_ context.Context, q DefRequest) (wire.LookupResult, error) {
		a := &defAsked{name: q.Name, answer: make(chan wire.LookupResult, 1), err: make(chan error, 1)}
		r.asked <- a
		select {
		case v := <-a.answer:
			return v, nil
		case err := <-a.err:
			return wire.LookupResult{}, err
		case <-end:
			return wire.LookupResult{}, context.Canceled
		}
	})
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.frame()
	return r
}

// point is where name's second letter is in the file pane.
func (r *defRig) point(name string) port.Point {
	r.t.Helper()
	w := r.w
	at := strings.Index(w.cur.doc.Buf.Snapshot().Text().String(), name) + 1
	m := w.cur.ed.Selections().Main()
	w.cur.ed.SelectRange(r.h, at, at)
	r.frame()
	g, ok := w.cur.ed.CaretGeom()
	if !ok {
		r.t.Fatalf("no caret at %q", name)
	}
	w.cur.ed.SelectRange(r.h, m.Anchor, m.Head)
	return port.Point{X: w.fileRect().Min.X + g.X + 1, Y: w.fileRect().Min.Y + g.Baseline - 2}
}

func (r *defRig) press(p port.Point, m port.Mods) {
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: m, Clicks: 1})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Mods: m})
}

// click cmd-clicks name and returns its lookup, not answered yet.
func (r *defRig) click(name string) *defAsked {
	r.t.Helper()
	r.navBefore = len(r.w.nav.back)
	r.press(r.point(name), port.ModCmd)
	r.frame()
	select {
	case a := <-r.asked:
		if a.name != name {
			r.t.Fatalf("asked the definition of %q, want %q", a.name, name)
		}
		return a
	case <-time.After(5 * time.Second):
		r.t.Fatalf("no lookup for %q (%q)", name, r.w.Message())
	}
	return nil
}

func defAt(paths ...string) wire.LookupResult {
	var g wire.HitGroup
	for _, p := range paths {
		g.Hits = append(g.Hits, wire.LookupHit{Path: p, Line: 3, Col: 6})
	}
	return wire.LookupResult{Groups: []wire.HitGroup{g}}
}

func (r *defRig) wheel() {
	for range 3 { // a twitch is a few events
		r.w.Event(r.h, port.ScrollEvent{Pos: port.Point{X: r.w.fileRect().Min.X + 100, Y: r.w.fileRect().Min.Y + 100}, Delta: port.Point{Y: 700}, Precise: true})
		r.frame()
	}
}

func (r *defRig) selected() string {
	m := r.w.cur.ed.Selections().Main()
	return r.w.cur.doc.Buf.Snapshot().Text().Slice(m.From(), m.To()).String()
}

func (r *defRig) wantAt(file, name string) {
	r.t.Helper()
	if f, sel, msg := r.w.Summary().File, r.selected(), r.w.Message(); f != file || sel != name || !strings.HasPrefix(msg, "definition of "+name+":") {
		r.t.Fatalf("shown %q with %q selected, %q; want %q in %s", f, sel, msg, name, file)
	}
	if r.w.inBg != nil {
		r.t.Fatalf("landed in the background: %q", r.w.inBg.name)
	}
}

// defPhases are the two waits a jump can be in: for the answer, and for
// the target file's read. start leaves it waiting; finish lets it go on.
var defPhases = []struct {
	name  string
	start func(r *defRig) (finish func())
}{
	{"answer held", func(r *defRig) func() {
		a := r.click("Helper")
		return func() { a.answer <- defAt("b.go") }
	}},
	{"target being read", func(r *defRig) func() {
		b := r.w.cfg.Root + "/b.go"
		gate := r.g.gate(b)
		a := r.click("Helper")
		a.answer <- defAt("b.go")
		r.until("the read of b.go to begin", func() bool { n, _ := r.g.count(b); r.frame(); return n > 0 })
		return func() { close(gate) }
	}},
}

func TestDefinitionLandsAfterTheHand(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(r *defRig)
	}{
		{"scroll", (*defRig).wheel},
		{"press in the text", func(r *defRig) { r.press(r.point("package"), 0) }},
		{"press in the other pane", func(r *defRig) {
			r.press(port.Point{X: r.w.reviewRect().Min.X + 40, Y: r.w.reviewRect().Min.Y + 40}, 0)
		}},
		{"press held at the landing", func(r *defRig) {
			r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: r.point("package"), Clicks: 1})
		}},
		{"keyboard to the host", func(r *defRig) { r.w.Event(r.h, port.FocusEvent{}) }},
		{"keyboard to the host and back", func(r *defRig) {
			r.w.Event(r.h, port.FocusEvent{})
			r.w.Event(r.h, port.FocusEvent{Focused: true})
		}},
		{"cmd pressed and released", func(r *defRig) {
			r.w.Event(r.h, port.Stroke{Mods: port.ModCmd})
			r.w.Event(r.h, port.Stroke{})
		}},
		// Gio on macOS answers a moved caret, or other text in view, with
		// "composition cleared": so the cmd-click itself sends this
		{"the input method's echo of the click", func(r *defRig) {
			ti := r.w.TextInput()
			a, b := ti.Selection()
			ti.SetMarkedRange(-1, -1)
			ti.SetSelection(a, b)
		}},
	} {
		for _, p := range defPhases {
			t.Run(c.name+"/"+p.name, func(t *testing.T) {
				r := newDefRig(t)
				finish := p.start(r)
				c.do(r)
				r.frame()
				away := !r.w.winFocused
				finish()
				r.settle()
				r.wantAt("b.go", "Helper")
				if away && r.w.cur.ed.Focused() {
					t.Fatal("the landing took the keyboard back from the host")
				}
				// a drag or release of a press made meanwhile leaves the name selected
				r.w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: r.w.fileRect().Min.X + 120, Y: r.w.fileRect().Min.Y + 8}})
				r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease})
				if got := r.selected(); got != "Helper" {
					t.Fatalf("a press made before the landing left %q selected", got)
				}
				if !r.w.navStep(r.h, false) {
					t.Fatal("no back")
				}
				r.frame()
				m, at := r.w.cur.ed.Selections().Main(), strings.Index(defSrc, "Helper")+1
				if r.w.cur.path != "a.go" || !m.Empty() || m.Head != at {
					t.Fatalf("back went to %s %d-%d, want the click, a.go %d", r.w.cur.path, m.Anchor, m.Head, at)
				}
				g, ok := r.w.cur.ed.CaretGeom()
				if !ok || g.Baseline < 0 || g.Baseline > r.w.fileRect().Dy() {
					t.Fatalf("back left the click out of view: baseline %v, %v", g.Baseline, ok)
				}
				if r.w.target() != paneLeft {
					t.Fatal("back left the keys out of the file pane, where the click was")
				}
			})
		}
	}
}

func TestDefinitionLandsAfterAScrollInItsOwnFile(t *testing.T) {
	r := newDefRig(t)
	a := r.click("Helper")
	r.wheel()
	a.answer <- defAt("a.go")
	r.settle()
	if sel, msg := r.selected(), r.w.Message(); sel != "A" || msg != "definition of Helper: a.go:3" {
		t.Fatalf("%q selected, %q", sel, msg)
	}
	if g, ok := r.w.cur.ed.CaretGeom(); !ok || g.Baseline < 0 || g.Baseline > r.w.fileRect().Dy() {
		t.Fatalf("the definition is out of view: baseline %v, %v", g.Baseline, ok)
	}
}

func TestDefinitionSeveralLandAfterTheHand(t *testing.T) {
	r := newDefRig(t)
	a := r.click("Helper")
	r.wheel()
	r.press(r.point("package"), 0)
	a.answer <- defAt("b.go", "c.go")
	r.settle()
	if r.w.Multibuffer() == nil || r.w.Message() != "2 definitions of Helper" {
		t.Fatalf("no definitions shown: %q", r.w.Message())
	}
	if !r.w.navStep(r.h, false) || r.w.target() != paneLeft || r.w.cur.ed.Selections().Main().Head != strings.Index(defSrc, "Helper")+1 {
		t.Fatal("back did not return to the click")
	}
}

// An older open shown while this lookup is pending (it lands at once: R96)
// does not make a later scroll send the jump to the background.
func TestDefinitionStalledIsNotBackgroundedByTheHand(t *testing.T) {
	for _, p := range defPhases {
		for _, key := range []bool{false, true} {
			name := p.name + "/scroll"
			if key {
				name = p.name + "/key"
			}
			t.Run(name, func(t *testing.T) {
				r := newDefRig(t)
				d := r.w.cfg.Root + "/d.go"
				older := r.g.gate(d)
				if err := r.w.Open(r.h, "d.go", nil); err != nil {
					t.Fatal(err)
				}
				finish := p.start(r)
				close(older)
				r.until("the older open to be shown", func() bool { r.frame(); return r.w.cur.path == "d.go" })
				r.wheel()
				if key {
					r.w.Event(r.h, port.Stroke{Key: port.KeyRight})
				}
				finish()
				r.settle()
				if key {
					if r.w.cur.path != "d.go" || r.w.inBg != nil || !strings.HasSuffix(r.w.Message(), "discarded: cursor moved") {
						t.Fatalf("after a key: shown %q, background %v, %q", r.w.cur.path, r.w.inBg != nil, r.w.Message())
					}
					return
				}
				r.wantAt("b.go", "Helper")
				if !r.w.navStep(r.h, false) || r.w.cur.path != "a.go" {
					t.Fatalf("back went to %q, want the click's file", r.w.cur.path)
				}
			})
		}
	}
}

func TestDefinitionDropped(t *testing.T) {
	const movedOn, changed = "the definition of Helper discarded: cursor moved", "the definition of Helper discarded: a.go changed"
	// in the review pane nothing can be edited: only the key counts
	inReview := func(r *defRig) {
		r.press(port.Point{X: r.w.reviewRect().Min.X + 40, Y: r.w.reviewRect().Min.Y + 40}, 0)
	}
	for _, c := range []struct {
		name, file, say string
		do              func(r *defRig)
	}{
		{"a named key", "a.go", movedOn, func(r *defRig) { r.w.Event(r.h, port.Stroke{Key: port.KeyRight}) }},
		{"a chord", "a.go", movedOn, func(r *defRig) { r.w.Event(r.h, port.Stroke{Key: port.KeyRune, Rune: 'C', Mods: port.ModCmd}) }},
		{"shift with a key", "a.go", movedOn, func(r *defRig) { r.w.Event(r.h, port.Stroke{Key: port.KeyDown, Mods: port.ModShift}) }},
		{"paste", "a.go", movedOn, func(r *defRig) { inReview(r); r.w.Event(r.h, port.PasteEvent{Text: "x"}) }},
		{"typing, or an IME's commit", "a.go", movedOn, func(r *defRig) { inReview(r); r.w.TextInput().ReplaceText(0, 0, "x") }},
		{"an edit to the clicked file", "a.go", changed, func(r *defRig) {
			ti := r.w.cur.ed // not through the workspace: anyone's edit, no key
			ti.ReplaceText(0, 0, "x")
		}},
		{"esc", "a.go", "", func(r *defRig) { r.w.Event(r.h, port.Stroke{Key: port.KeyEscape}) }},
		{"a newer file shown", "d.go", "", func(r *defRig) {
			if err := r.w.Open(r.h, "d.go", nil); err != nil {
				r.t.Fatal(err)
			}
			r.until("d.go to be shown", func() bool { r.frame(); return r.w.cur.path == "d.go" })
		}},
		{"Close", "a.go", "", func(r *defRig) { r.w.Close() }},
	} {
		for _, p := range defPhases {
			t.Run(c.name+"/"+p.name, func(t *testing.T) {
				r := newDefRig(t)
				finish := p.start(r)
				c.do(r)
				finish()
				if c.name == "Close" {
					r.w.loaders.Wait()
					r.frame()
				} else {
					r.settle()
				}
				msg := r.w.Message()
				if r.w.cur.path != c.file || strings.HasPrefix(msg, "definition of") || r.w.inBg != nil {
					t.Fatalf("landed: shown %q, %q", r.w.cur.path, msg)
				}
				if c.say != "" && msg != c.say {
					t.Fatalf("said %q, want %q", msg, c.say)
				}
				if c.say == "" && strings.Contains(msg, "not shown") {
					t.Fatalf("esc, a newer file and Close drop it silently: %q", msg)
				}
			})
		}
	}
}

func TestDefinitionNewerRequestReplacesOlder(t *testing.T) {
	t.Run("the older answers last", func(t *testing.T) {
		for _, late := range []string{"hit", "none", "error"} {
			t.Run(late, func(t *testing.T) {
				r := newDefRig(t)
				old := r.click("Helper")
				cur := r.click("Other")
				cur.answer <- defAt("c.go")
				r.until("the newer to land", func() bool { r.frame(); return r.w.cur.path == "c.go" })
				switch late {
				case "hit":
					old.answer <- defAt("b.go")
				case "none":
					old.answer <- wire.LookupResult{}
				case "error":
					old.err <- errors.New("gopls died")
				}
				r.settle()
				r.wantAt("c.go", "Other")
			})
		}
	})
	t.Run("the older answers first", func(t *testing.T) {
		for _, early := range []wire.LookupResult{{}, defAt("b.go"), defAt("b.go", "d.go")} {
			r := newDefRig(t)
			old := r.click("Helper")
			cur := r.click("Other")
			old.answer <- early
			r.until("the older answer to be taken in", func() bool {
				r.frame()
				r.w.mu.Lock()
				defer r.w.mu.Unlock()
				return r.w.checks == 1
			})
			r.frame()
			if m := r.w.Message(); r.w.cur.path != "a.go" || r.w.Multibuffer() != nil || !strings.HasPrefix(m, "finding the definition of Other") {
				t.Fatalf("the older answer landed or wrote over the newer's message: shown %q, %q", r.w.cur.path, m)
			}
			cur.answer <- defAt("c.go")
			r.settle()
			r.wantAt("c.go", "Other")
		}
	})
	t.Run("the newer finds none", func(t *testing.T) { // nothing shown supersedes the older by itself
		r := newDefRig(t)
		old := r.click("Helper")
		cur := r.click("Other")
		cur.answer <- wire.LookupResult{}
		r.until("the newer answer", func() bool { r.frame(); return r.w.Message() == "no definition found for Other" })
		old.answer <- defAt("b.go")
		r.settle()
		if m := r.w.Message(); r.w.cur.path != "a.go" || m != "no definition found for Other" {
			t.Fatalf("the replaced request landed: shown %q, %q", r.w.cur.path, m)
		}
	})
	t.Run("the older is being read", func(t *testing.T) {
		for _, to := range []string{"b.go", "c.go"} { // the same file's read, and another's
			r := newDefRig(t)
			finish := defPhases[1].start(r)
			cur := r.click("Other")
			r.frame()
			if m := r.w.Message(); !strings.HasPrefix(m, "finding the definition of Other") {
				t.Fatalf("the newer's message: %q", m)
			}
			cur.answer <- defAt(to)
			finish()
			r.settle()
			if r.w.cur.path != to || !strings.HasPrefix(r.w.Message(), "definition of Other: "+to) {
				t.Fatalf("shown %q, %q, want Other's in %s", r.w.cur.path, r.w.Message(), to)
			}
		}
	})
}
