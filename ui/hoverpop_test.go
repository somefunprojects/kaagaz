package ui

// Hover on rest, B1 (hoverpop.go; ui/DECISIONS.md "Hover on rest"): the
// brief's P1, P2, P3 and duty lists 1-8, headless. A fake hoverTimer is set
// before the first arm: the test says when the dwell ends (expire) and when
// the fire's post runs, so every interleaving is ordered by hand.

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// hovSrc: a name (Helper), a comment, a string, a keyword, whitespace and
// a name followed by a space (Other).
const hovSrc = "package a\n\n// Helper in a comment\nfunc A() {\n\tHelper()\n\ts := \"Helper in a string\"\n\t_ = s\n\tn := Other + 1\n\t_ = n\n}\n"

// hovTimer is the rest's timer under the test's hand, and its clock (Now,
// hoverNow): Reset and Stop as a time.Timer's; expire is its time coming:
// the clock moves to its due and the fire's callback is returned, to be run
// when the test says (nil when it was not running).
type hovTimer struct {
	active        bool
	resets, stops int
	now, due      time.Time
}

func (f *hovTimer) Now() time.Time { return f.now }

func (f *hovTimer) Reset(d time.Duration) bool {
	was := f.active
	f.active, f.resets, f.due = true, f.resets+1, f.now.Add(d)
	return was
}

func (f *hovTimer) Stop() bool {
	was := f.active
	f.active, f.stops = false, f.stops+1
	return was
}

func (f *hovTimer) expire(w *Workspace) func() {
	if !f.active {
		return nil
	}
	f.active = false
	if f.due.After(f.now) {
		f.now = f.due
	}
	return w.hoverFired
}

// hovHost counts the frames asked of it, and those asked from hover's code
// (a hover function on the stack).
type hovHost struct {
	*testHost
	inval, byHover int
}

func (c *hovHost) Invalidate()            { c.count() }
func (c *hovHost) InvalidateAt(time.Time) { c.count() }

// hoverStack names hoverpop.go's functions (not frame.go's Workspace.hover).
var hoverStack = regexp.MustCompile(`ui\.\(\*Workspace\)\.hover(Event|Moved|Fired|End|Check|Rested|Answered|KeyAt|Holds|Shown)\(`)

func (c *hovHost) count() {
	c.inval++
	if hoverStack.MatchString(string(debug.Stack())) {
		c.byHover++
	}
}

type hovAsk struct {
	q     DefRequest
	ctx   context.Context
	reply chan hovReply
}

type hovReply struct {
	text, why string
	err       error
}

type hovRig struct {
	*defRig
	ft      *hovTimer
	ch      *hovHost
	asks    chan *hovAsk
	deaf    bool // the hover answers only when told, its context ignored (a late answer)
	instant bool // the hover answers at once
}

func newHovRig(t *testing.T, files map[string]string) *hovRig {
	if files == nil {
		files = map[string]string{"a.go": hovSrc, "b.go": "package a\n\nfunc Helper() {}\n", "c.go": "package a\n\nvar Other = 1\n", "notes.txt": "Helper in notes\n"}
	}
	d := newDefRigOf(t, files)
	r := &hovRig{defRig: d, ft: &hovTimer{}, ch: &hovHost{testHost: d.h}, asks: make(chan *hovAsk, 16)}
	d.w.hov.timer = r.ft
	d.w.SetHover(func(ctx context.Context, q DefRequest) (string, string, error) {
		a := &hovAsk{q: q, ctx: ctx, reply: make(chan hovReply, 1)}
		r.asks <- a
		if r.instant {
			return "x", "", nil
		}
		if r.deaf {
			rep := <-a.reply
			return rep.text, rep.why, rep.err
		}
		select {
		case rep := <-a.reply:
			return rep.text, rep.why, rep.err
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
	})
	r.tokens()
	return r
}

// tokens waits for the shown tab's syntax tokens to be of its text.
func (r *hovRig) tokens() {
	r.t.Helper()
	r.until("tokens", func() bool {
		r.frame()
		b := r.w.cur.doc.Buf
		toks := r.w.syntax.Tokens(b, r.w.cur.path)
		return toks != nil && toks.Rev() == b.Snapshot().Rev()
	})
}

// pointAt is where the character at byte off of the shown file is (its
// left edge and a pixel), as defRig.point.
func (r *hovRig) pointAt(off int) port.Point {
	r.t.Helper()
	w := r.w
	m := w.cur.ed.Selections().Main()
	w.cur.ed.SelectRange(r.h, off, off)
	r.frame()
	g, ok := w.cur.ed.CaretGeom()
	if !ok {
		r.t.Fatalf("no caret at %d", off)
	}
	w.cur.ed.SelectRange(r.h, m.Anchor, m.Head)
	r.frame()
	return port.Point{X: w.fileRect().Min.X + g.X + 1, Y: w.fileRect().Min.Y + g.Baseline - 2}
}

// on is pointAt the k-th byte of needle in the shown file.
func (r *hovRig) on(needle string, k int) port.Point {
	r.t.Helper()
	i := strings.Index(r.text(), needle)
	if i < 0 {
		r.t.Fatalf("no %q", needle)
	}
	return r.pointAt(i + k)
}

// showTab opens name and shows it in the file pane.
func (r *hovRig) showTab(name string) {
	r.t.Helper()
	if err := r.w.Open(r.h, name, nil); err != nil {
		r.t.Fatal(err)
	}
	r.until(name, func() bool { r.frame(); return r.w.cur.path == name })
	if strings.HasSuffix(name, ".go") {
		r.tokens()
	}
}

func (r *hovRig) ev(e port.Event) { r.w.Event(r.ch, e) }

func (r *hovRig) move(p port.Point) { r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: p}) }

func (r *hovRig) hframe() {
	r.w.Frame(r.ch, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, r.c, testShaper{W: 8})
}

// fire ends the dwell and runs its post.
func (r *hovRig) fire() {
	if f := r.ft.expire(r.w); f != nil {
		f()
	}
	r.hframe()
}

func (r *hovRig) asked() *hovAsk {
	r.t.Helper()
	select {
	case a := <-r.asks:
		return a
	case <-time.After(5 * time.Second):
		r.t.Fatal("no hover asked")
	}
	return nil
}

// noAsk: an ask starts on the UI goroutine (hoverRested sets cancel before
// its goroutine), so none in flight and none sent is none made.
func (r *hovRig) noAsk(why string) {
	r.t.Helper()
	if r.w.hov.cancel != nil {
		r.t.Fatalf("%s: an ask in flight", why)
	}
	select {
	case a := <-r.asks:
		r.t.Fatalf("%s: asked %+v", why, a.q)
	default:
	}
}

// settled waits for the asks' goroutines and runs their posts.
func (r *hovRig) settled() {
	r.w.loaders.Wait()
	r.hframe()
}

// shown rests on p and answers text: the hover shown.
func (r *hovRig) shown(p port.Point, text string) *hovAsk {
	r.t.Helper()
	r.move(p)
	r.fire()
	a := r.asked()
	a.reply <- hovReply{text: text}
	r.settled()
	if got := r.w.hoverShown(); got != text {
		r.t.Fatalf("shown %q, want %q", got, text)
	}
	return a
}

func (r *hovRig) idle() bool {
	hp := &r.w.hov
	return hp.key == (hoverKey{}) && !hp.armed && hp.cancel == nil && hp.text == ""
}

func (r *hovRig) jobs() int {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	return len(r.w.jobs)
}

// --- list 1 and 7: what is asked, once

func TestHoverRestAsksOnceWithTheTabsSeen(t *testing.T) {
	r := newHovRig(t, nil)
	msg := r.w.Message()
	p := r.on("Helper()", 1)
	r.move(p)
	if !r.w.hov.armed || r.ft.resets != 1 {
		t.Fatalf("a move onto a name: armed %v resets %d", r.w.hov.armed, r.ft.resets)
	}
	r.noAsk("before the dwell")
	r.fire()
	a := r.asked()
	seen, _, _ := r.w.cur.doc.SeenAs()
	want := DefRequest{Path: "a.go", Line: 5, Col: 2, Name: "Helper", Seen: sha256.Sum256([]byte(hovSrc))}
	if a.q != want || seen != want.Seen {
		t.Fatalf("asked %+v, want %+v (SeenAs %x)", a.q, want, seen)
	}
	a.reply <- hovReply{text: "func Helper()"}
	r.settled()
	if r.w.hoverShown() != "func Helper()" || r.w.Message() != msg {
		t.Fatalf("shown %q message %q", r.w.hoverShown(), r.w.Message())
	}
	// list 7: moves within the token, frames, a second fire: no second ask
	r.move(r.on("Helper()", 3))
	r.fire()
	for range 5 {
		r.hframe()
	}
	r.noAsk("on the same token")
	if r.w.hoverShown() != "func Helper()" || r.ft.resets != 1 {
		t.Fatalf("kept %q resets %d", r.w.hoverShown(), r.ft.resets)
	}
}

// list 1: Line and Col in the disk bytes, as cmd-click's diskCol: LF, CRLF,
// a byte-order mark (3 more on line 1 only); Seen the sha256 of the bytes.
func TestHoverDiskCoordinates(t *testing.T) {
	src := "package a\n\nfunc A() {\n\tHelper()\n}\n"
	for _, c := range []struct {
		name, disk, needle string
		line, col          int
	}{
		{"LF line 4", src, "Helper", 4, 2},
		{"LF line 1", src, "a\n", 1, 9},
		{"CRLF line 4", strings.ReplaceAll(src, "\n", "\r\n"), "Helper", 4, 2},
		{"CRLF line 1", strings.ReplaceAll(src, "\n", "\r\n"), "a\r", 1, 9},
		{"BOM line 1", "\xef\xbb\xbf" + src, "a\n", 1, 12},
		{"BOM line 4", "\xef\xbb\xbf" + src, "Helper", 4, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newHovRig(t, map[string]string{"a.go": c.disk, "b.go": "package a\n\nfunc Helper() {}\n"})
			r.move(r.on(c.needle, 0))
			r.fire()
			a := r.asked()
			if a.q.Line != c.line || a.q.Col != c.col || a.q.Seen != sha256.Sum256([]byte(c.disk)) {
				t.Fatalf("asked %d:%d seen %x, want %d:%d and the disk bytes' hash", a.q.Line, a.q.Col, a.q.Seen, c.line, c.col)
			}
		})
	}
}

// --- P1 and list 2: no timer, no post, no ask, no frame off a name

func TestHoverP1NoTimerForARestOffAName(t *testing.T) {
	type tcase struct {
		name string
		do   func(r *hovRig) // what puts the pointer still where no rest may ask
	}
	at := func(needle string, k int) func(r *hovRig) {
		return func(r *hovRig) { r.move(r.on(needle, k)) }
	}
	cases := []tcase{
		{"whitespace", at(":= Other", 2)},
		{"indentation", at("\tHelper()", 0)},
		{"comment", at("Helper in a comment", 1)},
		{"string", at("Helper in a string", 1)},
		{"keyword", at("func A", 1)},
		{"punctuation", at("()", 1)}, // the ')' (the '(' just after Helper is no name either: TestHoverSpaceAfterAName)
		{"past line end", func(r *hovRig) { p := r.on("Helper()", 1); p.X += 400; r.move(p) }},
		{"gutter", func(r *hovRig) { p := r.on("Helper()", 1); p.X = r.w.fileRect().Min.X + 1; r.move(p) }},
		{"modifier held", func(r *hovRig) {
			for _, m := range []port.Mods{port.ModAlt, port.ModShift, port.ModCtrl, port.ModCmd} {
				r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: r.on("Helper()", 1), Mods: m})
			}
		}},
		{"button down", func(r *hovRig) {
			p := r.on("Helper()", 1)
			r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
			r.ev(port.PointerEvent{Kind: port.PointerDrag, Pos: p})
		}},
		{"window unfocused", func(r *hovRig) {
			p := r.on("Helper()", 1)
			r.ev(port.FocusEvent{Focused: false})
			r.move(p)
		}},
		{"pointer out", func(r *hovRig) { r.ev(port.PointerEvent{Kind: port.PointerLeave}) }},
		{"no hover function", func(r *hovRig) { p := r.on("Helper()", 1); r.w.SetHover(nil); r.move(p) }},
		{"a nil hover function", func(r *hovRig) { p := r.on("Helper()", 1); r.w.SetHover(HoverFunc(nil)); r.move(p) }},
		{"unsaved tab", func(r *hovRig) {
			r.put("a.go", "_ = n", "_ = n // more")
			r.tokens()
			if !r.w.cur.doc.Modified() {
				r.t.Fatal("not unsaved")
			}
			r.move(r.on("Helper()", 1))
		}},
		{"close prompt up", func(r *hovRig) {
			p := r.on("Helper()", 1)
			r.openTabKeep("notes.txt", "unsaved") // the prompt's document; a.go stays clean
			r.w.OpenCloseModal(r.h, CloseQuit, nil, func(Outcome) {})
			if r.w.modal == nil {
				r.t.Fatal("no prompt")
			}
			r.frame()
			r.move(p)
		}},
		{"menu up", func(r *hovRig) {
			p := r.on("Helper()", 1)
			r.rpress(p)
			if r.menu() == nil {
				r.t.Fatal("no menu")
			}
			r.move(p)
		}},
		{"input slot up", func(r *hovRig) {
			p := r.on("Helper()", 1)
			r.w.Run(r.h, CmdFind)
			r.frame()
			if r.w.inp == nil {
				r.t.Fatal("no input slot")
			}
			r.move(p)
		}},
		{"non-Go tab", func(r *hovRig) {
			r.showTab("notes.txt")
			r.move(r.on("Helper in notes", 1))
		}},
		{"multibuffer pane", func(r *hovRig) {
			r.openMb("b.go:3-3")
			r.move(r.mbPoint("Helper"))
		}},
		{"window closed", func(r *hovRig) { p := r.on("Helper()", 1); r.w.Close(); r.move(p) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newHovRig(t, nil)
			c.do(r)
			// never armed and never asked: nothing of hover's can post or
			// wake (hoverpop.go has no Invalidate; TestHoverP1SameFramesAsHoverOff)
			if r.ft.resets != 0 || r.w.hov.armed || r.w.hov.key != (hoverKey{}) || r.ft.expire(r.w) != nil {
				t.Fatalf("armed: resets %d armed %v key %+v", r.ft.resets, r.w.hov.armed, r.w.hov.key)
			}
			r.hframe()
			r.noAsk(c.name)
		})
	}
}

// P1's frames: a move over whitespace asks exactly the frames it asks with
// hover off (hoverpop.go asks none itself).
func TestHoverP1SameFramesAsHoverOff(t *testing.T) {
	r := newHovRig(t, nil)
	ws, name := r.on(":= Other", 2), r.on("Helper()", 1)
	count := func() int { // both runs from the same state: the pointer on name, a frame painted
		r.move(name)
		r.w.hoverEnd()
		r.hframe()
		r.ch.inval = 0
		for range 50 {
			r.move(ws)
			r.move(name)
		}
		return r.ch.inval
	}
	on := count()
	r.w.SetHover(nil)
	if off := count(); on != off || r.ch.byHover != 0 {
		t.Fatalf("frames asked: %d with hover, %d without, %d from hover's code", on, off, r.ch.byHover)
	}
}

// list 2 at the rest: the pointer's tab passes, but no ask is made.
func TestHoverRestAsksNothing(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(r *hovRig)
	}{
		{"another Go tab unsaved", func(r *hovRig) { r.openTabKeep("b.go", "package a\n\nfunc Helper() { _ = 1 }\n") }},
		{"hover turned off in the dwell", func(r *hovRig) { r.w.SetHover(nil) }},
		{"a key in the dwell", func(r *hovRig) { r.ev(port.Stroke{Key: port.KeyDown}) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newHovRig(t, nil)
			r.move(r.on("Helper()", 1))
			c.do(r)
			r.fire()
			r.noAsk(c.name)
		})
	}
	t.Run("bad bytes before the name", func(t *testing.T) {
		r := newHovRig(t, map[string]string{"a.go": "package a\n\nvar s = \"\xff\"; var Helper = 1\n"})
		r.move(r.on("Helper", 1))
		if !r.w.hov.armed {
			t.Fatal("not armed: the refusal is not diskCol's")
		}
		r.fire()
		r.noAsk("diskCol not known")
	})
	t.Run("deleted on disk", func(t *testing.T) {
		r := newHovRig(t, nil)
		p := r.on("Helper()", 1)
		abs := filepath.Join(r.w.cfg.Root, "a.go")
		if err := os.Remove(abs); err != nil {
			t.Fatal(err)
		}
		m := r.g.Store.(*memStore)
		m.mu.Lock()
		delete(m.files, abs)
		m.mu.Unlock()
		d := r.w.cur.doc
		d.CheckDisk()
		r.until("the delete seen", func() bool { r.frame(); _, onDisk, _, _, sure := d.StampSure(); return !sure || !onDisk })
		r.move(p)
		r.fire()
		r.noAsk("gone from disk")
		if r.ft.resets != 0 {
			t.Fatal("armed over a gone file")
		}
	})
}

// list 2: an outside (library) file never asks.
func TestHoverOutsideFileAsksNothing(t *testing.T) {
	r := newOutsideRig(t)
	w, s := r.w, r.s
	w.Event(s.h, port.FocusEvent{Focused: true})
	ft := &hovTimer{}
	w.hov.timer = ft
	asked := 0
	w.SetHover(func(context.Context, DefRequest) (string, string, error) { asked++; return "x", "", nil })
	a := filepath.Join(r.root, "a.go")
	r.answer("def", a, 6, 7, lookup.Loc{Path: r.client, Line: 3, Col: 6})
	r.at("Get", CmdDefinition)
	r.wantAt(r.client, "Get")
	if !w.isLib(w.cur.path) {
		t.Fatal("not an outside file")
	}
	s.until("tokens", func() bool {
		s.frame()
		toks := w.syntax.Tokens(w.cur.doc.Buf, w.cur.path)
		return toks != nil && toks.Rev() == w.cur.doc.Buf.Snapshot().Rev()
	})
	i := strings.Index(w.FileEditor().Text(), "Get")
	w.FileEditor().SetSelection(i+1, i+1)
	s.frame()
	g, ok := w.cur.ed.CaretGeom()
	if !ok {
		t.Fatal("no caret")
	}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: w.fileRect().Min.X + g.X + 1, Y: w.fileRect().Min.Y + g.Baseline - 2}})
	if f := ft.expire(w); f != nil {
		f()
	}
	s.frame()
	w.loaders.Wait()
	if ft.resets != 0 || asked != 0 {
		t.Fatalf("outside file: resets %d asked %d", ft.resets, asked)
	}
}

// --- P2: one timer for the workspace

func TestHoverP2OneTimerFor1000Moves(t *testing.T) {
	r := newHovRig(t, nil)
	r.w.hov.timer = nil // the real one: time.AfterFunc at the first arm
	pts := []port.Point{r.on("Helper()", 1), r.on("Helper()", 4), r.on("Other", 1), r.on(":= Other", 2)}
	r.move(pts[0])
	first, ok := r.w.hov.timer.(*time.Timer)
	if !ok || first == nil {
		t.Fatalf("timer %T after the first arm", r.w.hov.timer)
	}
	for i := range 1000 {
		r.move(pts[i%len(pts)])
		if r.w.hov.timer != hoverTimer(first) {
			t.Fatalf("move %d made another timer", i)
		}
	}
	r.w.hoverEnd()
}

// --- P3: a minute's rest after the answer

// The check made while a hover is shown (hoverCheck, each Frame and each
// event; hoverShown) is hoverKeyAt: the layout's lookups (textTargetAt),
// nameAt's refWindow either side of the pointer, the cached tokens of the
// name's span only (stale tokens drop the hover: nothing is tokenized), and
// a few document locks. Nothing proportional to the file.
func TestHoverP3AMinuteAtRestAsksNothing(t *testing.T) {
	r := newHovRig(t, nil)
	r.shown(r.on("Helper()", 1), "func Helper()")
	resets := r.ft.resets
	frames := func() int {
		r.ch.inval = 0
		base := time.Now()
		for i := range 60 { // a frame a virtual second, as anything else may ask
			if f := r.ft.expire(r.w); f != nil {
				t.Fatal("the timer runs during the rest")
			}
			r.w.Frame(r.ch, port.FrameInfo{Now: base.Add(time.Duration(i) * time.Second), Size: r.size, Scale: 2}, r.c, testShaper{W: 8})
		}
		return r.ch.inval
	}
	frames() // first: blame's caret rest (stepBlame) comes due in it, not hover's
	with := frames()
	r.noAsk("a minute's rest")
	if r.ch.byHover != 0 {
		t.Fatalf("%d frames asked from hover's code", r.ch.byHover)
	}
	if r.ft.resets != resets || r.w.hoverShown() != "func Helper()" || r.jobs() != 0 {
		t.Fatalf("resets %d (was %d) shown %q jobs %d", r.ft.resets, resets, r.w.hoverShown(), r.jobs())
	}
	r.w.hoverEnd()
	if without := frames(); with != without {
		t.Fatalf("frames asked in a minute: %d with the hover shown, %d without", with, without)
	}
}

// --- list 3: refusals are silence, asked once per token

func TestHoverRefusalsAreSilence(t *testing.T) {
	for _, rep := range []hovReply{
		{why: "not the text shown"}, {why: "unsaved buffer"}, {why: "gopls loading"}, {why: "no hover"},
		{err: errors.New("gopls: /a/b.go: broken")}, {err: context.DeadlineExceeded},
		{text: "\n  \n"}, {text: "[x]: file:///home/a.go"},
	} {
		t.Run(rep.why+errString(rep.err)+rep.text, func(t *testing.T) {
			r := newHovRig(t, nil)
			msg := r.w.Message()
			p := r.on("Helper()", 1)
			r.move(p)
			r.fire()
			r.asked().reply <- rep
			r.settled()
			if r.w.hoverShown() != "" || r.w.hov.text != "" || r.w.Message() != msg {
				t.Fatalf("kept %q message %q", r.w.hov.text, r.w.Message())
			}
			r.move(r.on("Helper()", 2))
			r.fire()
			for range 3 {
				r.hframe()
			}
			r.noAsk("refused here: asked again")
			r.move(r.on("Other", 1)) // off the token and back: may ask again
			r.move(p)
			r.fire()
			r.asked()
		})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// --- list 4: each cancel cause drops the ask in flight and a kept text

func TestHoverCancelCauses(t *testing.T) {
	causes := []struct {
		name string
		do   func(r *hovRig)
	}{
		{"pointer off the token", func(r *hovRig) { r.move(r.on("Other", 1)) }},
		{"pointer leaves", func(r *hovRig) { r.ev(port.PointerEvent{Kind: port.PointerLeave}) }},
		{"scroll", func(r *hovRig) { r.ev(port.ScrollEvent{Delta: port.Point{Y: 1}, Pos: r.w.ptr.at}) }},
		{"a key", func(r *hovRig) { r.ev(port.Stroke{Key: port.KeyDown}) }},
		{"a modifier alone", func(r *hovRig) { r.ev(port.Stroke{Mods: port.ModCmd}) }},
		{"a press", func(r *hovRig) { r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: r.w.ptr.at, Clicks: 1}) }},
		{"a right press", func(r *hovRig) { r.rpress(r.w.ptr.at) }},
		{"paste", func(r *hovRig) { r.ev(port.PasteEvent{Text: "x"}) }},
		{"typed text", func(r *hovRig) { r.w.TextInput().ReplaceText(0, 0, "") }},
		{"IME composition", func(r *hovRig) { r.w.TextInput().SetMarkedRange(0, 0) }},
		{"IME selection", func(r *hovRig) { r.w.TextInput().SetSelection(0, 0) }},
		{"focus lost", func(r *hovRig) { r.ev(port.FocusEvent{Focused: false}) }},
		{"an agent's edit", func(r *hovRig) { r.put("a.go", "_ = n", "_ = n + 0"); r.hframe() }},
		{"tab switch", func(r *hovRig) { r.showTab("b.go"); r.hframe() }},
		{"tab close", func(r *hovRig) {
			if err := r.w.CloseFile(r.h, "a.go"); err != nil {
				r.t.Fatal(err)
			}
			r.hframe()
		}},
		{"a merge from disk", func(r *hovRig) {
			r.merged("a.go", strings.Replace(hovSrc, "_ = n", "_ = n + 0", 1), "n + 0")
			r.hframe()
		}},
		{"close prompt opens", func(r *hovRig) {
			r.openTabKeep("notes.txt", "unsaved") // the prompt's document: no key, no touch
			r.w.OpenCloseModal(r.h, CloseQuit, nil, func(Outcome) {})
			if r.w.modal == nil {
				r.t.Fatal("no prompt")
			}
			r.hframe()
		}},
		{"a command (mode change)", func(r *hovRig) { r.w.Run(r.h, CmdFind) }},
		{"Close", func(r *hovRig) { r.w.Close() }},
	}
	for _, c := range causes {
		for _, kept := range []bool{false, true} {
			name := c.name + "/in flight"
			if kept {
				name = c.name + "/kept"
			}
			t.Run(name, func(t *testing.T) {
				r := newHovRig(t, nil)
				r.deaf = true // the answer comes whenever the test sends it
				p := r.on("Helper()", 1)
				if kept {
					r.shown(p, "func Helper()")
				} else {
					r.move(p)
					r.fire()
				}
				var a *hovAsk
				if !kept {
					a = r.asked()
				}
				gen := r.w.hov.gen
				c.do(r)
				if !kept {
					if a.ctx.Err() == nil {
						t.Fatal("the ask's context is not cancelled")
					}
					a.reply <- hovReply{text: "late"} // a late answer
					r.settled()
				}
				if r.w.hov.text != "" || r.w.hoverShown() != "" {
					t.Fatalf("kept %q", r.w.hov.text)
				}
				if !kept && r.w.hov.gen == gen {
					t.Fatal("gen not moved: a late answer could land")
				}
				if !r.idle() && !r.w.hov.armed {
					t.Fatalf("not ended: %+v", r.w.hov)
				}
			})
		}
	}
}

// --- list 5: an answer after a change no cancel cause saw is dropped

func TestHoverLateAnswerAfterAChange(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(r *hovRig)
	}{
		{"the buffer's revision moved", func(r *hovRig) { r.put("a.go", "_ = n", "_ = n + 0") }},
		{"the seen bytes changed, same text (LF to CRLF on disk)", func(r *hovRig) {
			crlf := strings.ReplaceAll(hovSrc, "\n", "\r\n")
			r.diskWrite("a.go", crlf)
			d := r.w.cur.doc
			d.CheckDisk()
			r.until("the new bytes seen", func() bool {
				r.frame()
				h, _, _ := d.SeenAs()
				return h == sha256.Sum256([]byte(crlf)) && !d.Busy()
			})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newHovRig(t, nil)
			r.deaf = true
			r.move(r.on("Helper()", 1))
			r.fire()
			a := r.asked()
			c.do(r)
			a.reply <- hovReply{text: "stale"}
			r.settled()
			if r.w.hov.text != "" {
				t.Fatalf("kept %q after %s", r.w.hov.text, c.name)
			}
		})
	}
}

// list 5 alone: a change with no event and no frame before the answer runs
// (its jobs run, not a frame: the frame's own hoverCheck would drop it too).
func TestHoverAnswerCheckAlone(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(r *hovRig)
	}{
		{"the buffer's revision moved", func(r *hovRig) {
			b := r.w.cur.doc.Buf
			s := b.Snapshot()
			cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: 0, Text: "//\n"})
			if err != nil {
				r.t.Fatal(err)
			}
			if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
				r.t.Fatal(err)
			}
		}},
		{"the tab closed", func(r *hovRig) {
			if err := r.w.CloseFile(r.h, "a.go"); err != nil {
				r.t.Fatal(err)
			}
		}},
		{"the close prompt opened", func(r *hovRig) {
			r.openTabKeep("notes.txt", "unsaved")
			r.w.OpenCloseModal(r.h, CloseQuit, nil, func(Outcome) {})
		}},
		{"hover turned off", func(r *hovRig) { r.w.SetHover(nil) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newHovRig(t, nil)
			r.deaf = true
			r.move(r.on("Helper()", 1))
			r.fire()
			a := r.asked()
			c.do(r)
			a.reply <- hovReply{text: "stale"}
			r.w.loaders.Wait()
			r.w.runJobs(r.ch)
			if r.w.hov.text != "" || r.w.hov.key != (hoverKey{}) {
				t.Fatalf("kept %q key %+v", r.w.hov.text, r.w.hov.key)
			}
		})
	}
}

// list 4 and 5: the answer's cancel is called whichever way it goes.
func TestHoverAnswerCallsCancel(t *testing.T) {
	r := newHovRig(t, nil)
	a := r.shown(r.on("Helper()", 1), "func Helper()")
	if a.ctx.Err() == nil {
		t.Fatal("the taken answer's context is not cancelled")
	}
}

// --- Close with an ask in flight

func TestHoverCloseWithAnAskInFlight(t *testing.T) {
	r := newHovRig(t, nil)
	r.move(r.on("Helper()", 1))
	r.fire()
	a := r.asked() // its hover waits for its context
	start := time.Now()
	r.w.Close()
	if d := time.Since(start); d > 2*time.Second || r.w.Busy() {
		t.Fatalf("Close took %v, Busy %v", d, r.w.Busy())
	}
	select {
	case <-a.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the ask's context outlives Close")
	}
	r.w.loaders.Wait() // its answer is posted after Close: dropped by postDone
	if r.jobs() != 0 || r.w.hov.text != "" || r.w.hov.cancel != nil {
		t.Fatalf("after Close: jobs %d hov %+v", r.jobs(), r.w.hov)
	}
}

// Busy and the close never count an ask.
func TestHoverAskIsNotBusy(t *testing.T) {
	r := newHovRig(t, nil)
	r.move(r.on("Helper()", 1))
	r.fire()
	a := r.asked()
	if r.w.Busy() {
		t.Fatal("an ask in flight is Busy")
	}
	a.reply <- hovReply{text: "x"}
	r.settled()
}

// --- the deadline: every interleaving of arm, expire, Stop after the fire
// began, Reset and a late post; the rest really on a name at the end asks
// exactly once and never before its own due, a rest that ended asks none.

func TestHoverStaleFireInterleavings(t *testing.T) {
	type step int
	const (
		moveA     step = iota // arm on Helper (Reset)
		moveB                 // arm on Other: Stop, then Reset
		moveWS                // onto whitespace: Stop, no arm
		expire                // the timer's time: its callback held
		run                   // the held callbacks run (their posts made)
		runNewest             // the newest held callback alone runs: posts out of order
		frame                 // the posts run
	)
	names := []string{"moveA", "moveB", "moveWS", "expire", "run", "runNewest", "frame"}
	seqs := [][]step{
		{moveA, expire, run, frame},
		{moveA, expire, moveB, run, frame, expire, run, frame},
		{moveA, expire, run, moveB, frame, expire, run, frame},
		{moveA, expire, moveB, expire, run, frame},
		{moveA, expire, moveB, run, expire, run, frame},
		{moveA, expire, moveB, frame, run, frame, expire, run, frame},
		{moveA, expire, moveA, run, frame, expire, run, frame},
		{moveA, expire, moveWS, run, frame},
		{moveA, expire, run, moveWS, frame},
		{moveA, expire, moveB, expire, moveA, run, frame, expire, run, frame},
		{moveA, expire, moveB, expire, moveWS, run, frame},
		{moveA, moveB, expire, run, frame},
		{moveA, expire, moveB, expire, runNewest, frame, run, frame},         // the real fire's post first: it asks, the older one finds nothing armed
		{moveA, expire, moveB, expire, runNewest, frame, moveWS, run, frame}, // Other asked at its due, before the move off
	}
	for _, seq := range seqs {
		var label []string
		for _, s := range seq {
			label = append(label, names[s])
		}
		t.Run(strings.Join(label, ","), func(t *testing.T) {
			r := newHovRig(t, nil)
			r.instant = true
			pa, pb, pws := r.on("Helper()", 1), r.on("Other", 1), r.on(":= Other", 2)
			var held []func()
			var last step
			var want []string          // the model: a frame after a post asks the armed rest whose dwell has ended
			armed, due := false, false // the last move armed; its own dwell has ended
			posted := false
			for _, s := range seq {
				switch s {
				case moveA:
					r.move(pa)
					armed, due = true, false
				case moveB:
					r.move(pb)
					armed, due = true, false
				case moveWS:
					r.move(pws)
					armed = false
				case expire:
					if f := r.ft.expire(r.w); f != nil {
						held = append(held, f)
						due = due || armed
					}
				case run:
					for _, f := range held {
						f()
					}
					posted, held = posted || len(held) > 0, nil
				case runNewest:
					held[len(held)-1]()
					posted, held = true, held[:len(held)-1]
				case frame:
					r.hframe()
					if armed && !due && !r.w.hov.armed {
						t.Fatal("an older arm's fire ended the dwell: asked early")
					}
					if posted && armed && due {
						want = append(want, map[step]string{moveA: "Helper", moveB: "Other"}[last])
						armed = false
					}
					posted = false
				}
				if s == moveA || s == moveB || s == moveWS {
					last = s
				}
			}
			r.w.loaders.Wait()
			var got []string
			for len(r.asks) > 0 {
				got = append(got, (<-r.asks).q.Name)
			}
			if last != moveWS && (len(want) == 0 || want[len(want)-1] != map[step]string{moveA: "Helper", moveB: "Other"}[last]) {
				t.Fatalf("premise: the model's last rest %v never asks: %q", names[last], want)
			}
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("asked %q, want %q (due %v now %v armed %v)", got, want, r.w.hov.due, r.ft.now, r.w.hov.armed)
			}
		})
	}
}

// A fire's post lost (an earlier job of its drain panicked) costs that one
// rest: the pointer staying asks nothing, the next move (on the same token
// or another) arms anew and its rest asks once.
func TestHoverLostPostCostsOneRest(t *testing.T) {
	for _, next := range []string{"Helper()", "Other"} {
		t.Run("then "+next, func(t *testing.T) {
			r := newHovRig(t, nil)
			r.instant = true
			r.move(r.on("Helper()", 1))
			if r.ft.expire(r.w) == nil { // its post never made
				t.Fatal("premise: not armed")
			}
			for range 5 {
				r.hframe()
			}
			r.noAsk("the lost rest")
			r.move(r.on(next, 3))
			r.fire()
			r.w.loaders.Wait()
			if got := (<-r.asks).q.Name; got != strings.TrimSuffix(next, "()") || len(r.asks) != 0 {
				t.Fatalf("asked %q (+%d), want once %q", got, len(r.asks), next)
			}
		})
	}
}

// --- list 8: passive

func TestHoverRestIsPassive(t *testing.T) {
	r := newHovRig(t, nil)
	touches, keys := r.w.touches, r.w.keys
	held := [...]any{r.w.keyDown, r.w.enterHeld, r.w.modalHeld, r.w.heldKey}
	focus := r.w.target()
	sel := r.w.cur.ed.Selections().Main()
	p := r.on("Helper()", 1)
	r.move(p)
	r.frame()
	shape := r.h.cursor // the shape this pointer has with or without a rest
	r.fire()
	r.asked().reply <- hovReply{text: "func Helper()"}
	r.settled()
	r.frame()
	if r.w.touches != touches || r.w.keys != keys || held != [...]any{r.w.keyDown, r.w.enterHeld, r.w.modalHeld, r.w.heldKey} {
		t.Fatal("a rest changed the input counts or the held key")
	}
	if r.h.cursor != shape || r.w.target() != focus || r.w.cur.ed.Selections().Main() != sel || r.w.defHover != (defHover{}) {
		t.Fatal("a rest changed the pointer's shape, the focus, the caret or cmd-hover")
	}
	// cmd-hover over the shown name: its underline as ever, the rest ends
	r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: p, Mods: port.ModCmd})
	if r.w.defHover.ed == nil || r.w.hov.text != "" {
		t.Fatalf("cmd-hover %v, rest text %q", r.w.defHover.ed != nil, r.w.hov.text)
	}
}

// The space (any character) just after a name is no name, either half: the
// pointer is on no glyph of it (cmd-hover's resolver, nameIn by CharAt); the
// right half of the name's last character still is the name.
func TestHoverSpaceAfterAName(t *testing.T) {
	r := newHovRig(t, nil)
	last := r.on("Other +", 5)
	last.X -= 3 // the r's right half, left of the space
	r.move(last)
	if !r.w.hov.armed || r.w.hov.key.to-r.w.hov.key.from != len("Other") {
		t.Fatalf("right half of Other's last character: armed %v key %+v", r.w.hov.armed, r.w.hov.key)
	}
	left := r.on("Other +", 5) // the space's left edge and a pixel
	right := r.on("Other +", 6)
	right.X -= 2 // the space's right half
	for _, p := range []port.Point{left, right} {
		r.move(p)
		if r.w.hov.armed || r.w.hov.key != (hoverKey{}) {
			t.Fatalf("the space after Other at %v: armed %v key %+v", p, r.w.hov.armed, r.w.hov.key)
		}
	}
}

// --- hoverText

func TestHoverText(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"func Helper()\n\nHelper helps.", "func Helper()\n\nHelper helps."},
		{"func F()\n\n[fmt.Println]: file:///Users/x/go/src/fmt/print.go#L1\nmore", "func F()\n\nmore"},
		{"[a]: https://pkg.go.dev/a", "[a]: https://pkg.go.dev/a"},
		{"a\x1b[31mred\u202e", `a\x1b[31mred\u{202e}`},
		{"", ""},
		{"  \n\t\n", ""},
		{"[x]: file:///a.go\n[y]: file:///b.go", ""},
	} {
		if got := hoverText(c.in); got != c.want {
			t.Errorf("hoverText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
