package embed

// Fourth review of G (R84): the whole matrix. Surfaces x gestures, surfaces x
// one event between the gesture and Deliver (at two moments), surfaces x
// roots, then odd bytes and 320 px. Every cell ends in one of: delivered
// right, refused as ruled (a sentence, the draft kept or no box), or FAIL.
// TestZZRev4gMatrix runs them all and logs the counts (go test -v).

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/pairwise"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/ui"
)

// The matrix file. Changed: 1, 10, 11, 14, 16 (twins), 20. Line 12 is empty.
func r4Text(side string) string {
	ls := make([]string, 20)
	for i := range ls {
		ls[i] = "body" + string(rune('A'+i))
	}
	ls[0], ls[9], ls[10], ls[11] = "first "+side, "target "+side, "second "+side, ""
	ls[13], ls[15], ls[19] = "twin "+side, "twin "+side, "last "+side
	return strings.Join(ls, "\n") + "\n"
}

const r4File = "src/m.go"

var (
	r4Base = r4Text("old")
	r4Now  = r4Text("new")
)

type r4Root struct {
	name string
	mk   func(t *testing.T) (root, head string)
}

func r4Roots() []r4Root {
	return []r4Root{
		{"at the top", func(t *testing.T) (string, string) {
			return ev12Repo(t, map[string]string{r4File: r4Base}, map[string]string{r4File: r4Now})
		}},
		{"below the top", func(t *testing.T) (string, string) {
			top, head := ev12Repo(t, map[string]string{"pkg/" + r4File: r4Base, "pkg/other.go": ev12Other, r4File: r4Base},
				map[string]string{"pkg/" + r4File: r4Now, "pkg/other.go": ev12Other, r4File: r4Now})
			return filepath.Join(top, "pkg"), head
		}},
		{"linked worktree", func(t *testing.T) (string, string) {
			top, head := ev12Repo(t, map[string]string{r4File: r4Base}, map[string]string{r4File: r4Base})
			wt := filepath.Join(filepath.Dir(top), "wt")
			baseGit(t, top, "worktree", "add", "-q", "--detach", wt, head)
			baseWrite(t, wt, r4File, r4Now)
			return wt, head
		}},
		{"symlinked root", func(t *testing.T) (string, string) {
			top, head := ev12Repo(t, map[string]string{r4File: r4Base}, map[string]string{r4File: r4Now})
			link := filepath.Join(filepath.Dir(top), "link")
			if err := os.Symlink(top, link); err != nil {
				t.Fatal(err)
			}
			return link, head
		}},
	}
}

type r4Gesture struct {
	name string
	// code: on the live code; removed: on the removed rows (nil: not there).
	// A zero want is a gesture refused as ruled.
	code, removed func(p *ev12) ev12Want
	split         bool // the removed rows and the box side by side (else the box takes the rows' place)
}

func r4At(line int, quote string) ev12Want {
	return ev12Want{path: r4File, first: line, last: line, quote: quote, body: g84Words}
}

func r4Base1(line int, quote string) ev12Want {
	w := r4At(line, quote)
	w.removed = true
	return w
}

func (p *ev12) r4Line(line int, text string) port.Point {
	p.t.Helper()
	at, _ := p.seeLine(line, text)
	return port.Point{X: at.X + 10, Y: at.Y}
}

func (p *ev12) r4Old(text string, nth int) port.Point {
	p.t.Helper()
	at, _ := p.seeRemoved(text, nth)
	return port.Point{X: at.X + 3, Y: at.Y}
}

// r4OldAbove is the removed row of text nearest above the row of line
// (live text): the base line the diff paints right above it, wherever the
// file is painted (R117 A: an item paints the removed rows of its
// neighbours that fall in its context lines too, so the nth occurrence on
// the screen no longer names a base line).
func (p *ev12) r4OldAbove(text string, line int, live string) port.Point {
	p.t.Helper()
	_, at := p.seeLine(line, live)
	var best *ev12Row
	rows := p.scr.read()
	for k, r := range rows {
		if r.y-4 >= at.Y || !(strings.HasPrefix(r.text, "−") || ev12CopyRow('-')(r)) || !strings.Contains(r.text, text) {
			continue
		}
		if best == nil || r.y > best.y {
			best = &rows[k]
		}
	}
	if best == nil {
		p.t.Fatalf("no removed row %q above line %d; the screen:\n%s", text, line, p.scr)
	}
	from, _ := best.span(strings.Index(best.text, text), len(text))
	return port.Point{X: from.X + 3, Y: from.Y}
}

func r4Gestures() []r4Gesture {
	pressKey := func(line int, text string) func(p *ev12) ev12Want {
		return func(p *ev12) ev12Want {
			p.press(p.r4Line(line, text), 1, 0)
			p.commentKey()
			return r4At(line, text)
		}
	}
	old := func(text string, nth, line int) func(p *ev12) ev12Want {
		return func(p *ev12) ev12Want {
			p.press(p.r4Old(text, nth), 1, 0)
			return r4Base1(line, text+"\n")
		}
	}
	two := func(quote string) ev12Want {
		w := r4At(10, quote)
		w.last = 11
		return w
	}
	return []r4Gesture{
		{"line", pressKey(10, "target new"), old("target old", 0, 10), false},
		{"cmd-K", func(p *ev12) ev12Want {
			p.press(p.r4Line(10, "target new"), 1, 0)
			p.cmdK()
			return r4At(10, "target new")
		}, nil, false},
		{"drag range", func(p *ev12) ev12Want {
			a, z := p.seeRange(10, "target new", 11, "second new")
			p.drag(a, z)
			p.commentKey()
			return two("target new\nsecond new")
		}, func(p *ev12) ev12Want {
			p.drag(p.r4Old("target old", 0), p.r4Old("second old", 0))
			return ev12Want{} // ruled: a drag takes no removed lines
		}, false},
		{"shift-press range", func(p *ev12) ev12Want {
			a, z := p.seeRange(10, "target new", 11, "second new")
			p.press(a, 1, 0)
			p.press(z, 1, port.ModShift)
			p.commentKey()
			return two("target new\nsecond new")
		}, func(p *ev12) ev12Want {
			p.press(p.r4Old("target old", 0), 1, 0)
			p.press(p.r4Old("second old", 0), 1, port.ModShift)
			w := r4Base1(10, "target old\nsecond old\n")
			w.last = 11
			return w
		}, true},
		{"inside a line", func(p *ev12) ev12Want {
			a, z := p.seeLine(10, "get ne")
			p.drag(a, z)
			p.commentKey()
			return r4At(10, "get ne")
		}, nil, false},
		{"first line", pressKey(1, "first new"), old("first old", 0, 1), false},
		{"last line", pressKey(20, "last new"), old("last old", 0, 20), false},
		{"empty line", func(p *ev12) ev12Want {
			_, end := p.seeLine(11, "second new")
			p.press(port.Point{X: end.X + 1, Y: end.Y}, 1, 0)
			p.sf.key(port.KeyDown, 0)
			p.frame()
			p.commentKey()
			return r4At(12, "")
		}, nil, false},
		{"the second twin", pressKey(16, "twin new"), func(p *ev12) ev12Want {
			p.press(p.r4OldAbove("twin old", 16, "twin new"), 1, 0)
			return r4Base1(16, "twin old\n")
		}, false},
	}
}

type r4Outcome int

const (
	r4Delivered r4Outcome = iota
	r4Refused
)

// r4Count is the matrix's tally.
var r4Count struct{ run, pass, refuse, fail atomic.Int64 }

func r4Tally(t *testing.T, o *r4Outcome) {
	t.Cleanup(func() {
		if t.Skipped() {
			return
		}
		r4Count.run.Add(1)
		switch {
		case t.Failed():
			r4Count.fail.Add(1)
		case *o == r4Refused:
			r4Count.refuse.Add(1)
		default:
			r4Count.pass.Add(1)
		}
	})
}

// r4Holds is the promise for one comment, whatever happened: each item
// that went out is on want's file, on lines that hold its quote on disk
// then (or says it is not there), with the words; nothing silent; the words
// in no file. strict: it must be exactly want.
func (p *ev12) r4Holds(want ev12Want, strict bool) r4Outcome {
	p.t.Helper()
	p.quiet()
	p.g84Clean(want.body)
	ds := p.deliveries()
	n := 0
	for _, g := range ds {
		if c := strings.Count(g.Text, "<comment id=\""); c != len(g.Items) {
			p.t.Errorf("FORMS DIFFER: %d items, %d in Text", len(g.Items), c)
		}
		blocks := strings.Split(g.Text, "\n<comment id=\"")
		for i, it := range g.Items {
			n++
			tag := ""
			if i+1 < len(blocks) {
				tag, _, _ = strings.Cut(blocks[i+1], ">\n")
			}
			if it.Body != want.body {
				p.t.Errorf("WORDS: %q, want %q", it.Body, want.body)
			}
			if it.Path != want.path {
				p.t.Errorf("FILE: %q, want %q", it.Path, want.path)
			}
			switch comments.AnchorStatus(it.Status) {
			case StatusRemoved:
				if !want.removed || it.Lines != (Lines{want.first, want.last}) || it.Quote != want.quote || !strings.Contains(tag, `side="removed"`) || !strings.Contains(it.Base, p.head[:12]) {
					p.t.Errorf("BASE: %+v, want %+v; %q", it, want, tag)
				}
			case comments.Current, comments.Moved:
				p.onDisk(g, it)
				if want.removed || (strict && it.Quote != want.quote) {
					p.t.Errorf("CURRENT: %+v, want %+v", it, want)
				}
				if strict && it.Lines != (Lines{want.first, want.last}) {
					p.t.Errorf("LINES: %v, want %d-%d", it.Lines, want.first, want.last)
				}
			case comments.Changed:
				if strict || !strings.Contains(tag, `status="changed"`) || !strings.Contains(tag, ` was_lines="`) {
					p.t.Errorf("CHANGED: %+v %q", it, tag)
				}
			case comments.ChangedSince, comments.Orphaned:
				if strict || strings.Contains(tag, ` lines="`) {
					p.t.Errorf("LOST: %+v %q", it, tag)
				}
			default:
				p.t.Errorf("STATUS %q", it.Status)
			}
		}
	}
	for _, g := range ds {
		for _, it := range g.Items {
			p.t.Logf("OUTCOME %s %v %q", it.Status, it.Lines, it.Quote)
		}
	}
	if n > 1 {
		p.t.Errorf("SENT TWICE: %d items over %d deliveries", n, len(ds))
	}
	if n == 0 {
		note := strings.ToLower(p.note())
		if d := p.ed.State().Drafts; d == 0 && !strings.HasPrefix(note, "no comment") && !strings.HasPrefix(note, "nothing done") {
			p.t.Errorf("DROPPED: nothing sent, no draft; the editor says %q", p.note())
		}
		if note == "" {
			p.t.Errorf("SILENT: nothing sent and nothing said")
		}
		p.t.Logf("OUTCOME refused: %q", p.note())
		return r4Refused
	}
	return r4Delivered
}

// r4Begin opens the box by gesture g on s; false: refused as ruled.
func (p *ev12) r4Begin(s ev12Surface, g r4Gesture) (ev12Want, bool) {
	p.t.Helper()
	p.into(s, r4File)
	var want ev12Want
	if s == ev12Removed {
		want = g.removed(p)
	} else {
		want = g.code(p)
	}
	if want.path == "" {
		if p.composing() || p.note() == "" {
			p.t.Errorf("RULED REFUSAL MISSING: box %v, note %q", p.composing(), p.note())
		}
		return want, false
	}
	p.needBox()
	return want, true
}

func r4Plain(t *testing.T, s ev12Surface, g r4Gesture, mk func(t *testing.T) (string, string), opts ...ev12Opt) {
	out := r4Delivered
	r4Tally(t, &out)
	root, head := mk(t)
	if g.split && s == ev12Removed {
		opts = append(opts, ev12Size(1400, 800), ev12With(func(o *Options) { o.Layout = LayoutSplit }))
	}
	p := ev12New(t, root, head, "", opts...)
	want, ok := p.r4Begin(s, g)
	if !ok {
		out = r4Refused
		return
	}
	p.say(g84Words)
	p.send()
	if len(p.deliveries()) == 0 {
		t.Errorf("REFUSED in ordinary use: %q", p.note())
	}
	out = p.r4Holds(want, true)
}

// surfaces x gestures, nothing in between.
func r4MatrixGestures(t *testing.T) {
	for _, s := range ev12Surfaces {
		for _, g := range r4Gestures() {
			if s == ev12Removed && g.removed == nil {
				continue // no such gesture on removed rows
			}
			t.Run("gesture/"+string(s)+"/"+g.name, func(t *testing.T) {
				t.Parallel()
				r4Plain(t, s, g, r4Roots()[0].mk)
			})
		}
	}
}

type r4Event struct {
	name   string
	benign bool // ordinary use: the comment must go, on its lines
	do     func(p *ev12)
}

func r4Events() []r4Event {
	abs := func(p *ev12) string { return filepath.Join(p.root, filepath.FromSlash(r4File)) }
	write := func(fn func(string) string) func(p *ev12) {
		return func(p *ev12) { baseWrite(p.t, p.root, r4File, fn(r4Now)) }
	}
	run := func(id string) func(p *ev12) { return func(p *ev12) { p.ed.Run(id) } }
	return []r4Event{
		{"none", true, func(*ev12) {}},
		{"key", false, func(p *ev12) { p.typeOK("q") }},
		{"IME open", false, func(p *ev12) {
			p.sf.on(func(c port.Client, _ port.Host) {
				ti := c.TextInput()
				a, b := ti.Selection()
				ti.ReplaceText(min(a, b), max(a, b), "k")
				ti.SetMarkedRange(min(a, b), min(a, b)+1)
			})
		}},
		{"paste", false, func(p *ev12) { p.sf.event(port.PasteEvent{Text: "pasted"}) }},
		{"wheel", true, func(p *ev12) {
			p.sf.event(port.ScrollEvent{Pos: port.Point{X: 400, Y: 300}, Delta: port.Point{Y: 60}})
		}},
		{"agent edits above", false, write(func(s string) string { return ev12Insert(s, "bodyC", "agent one\n") })},
		{"agent edits on it", false, write(func(s string) string { return strings.Replace(s, "target new", "target very new", 1) })},
		{"agent deletes it", false, write(func(s string) string { return strings.Replace(s, "target new\n", "", 1) })},
		{"commit", false, func(p *ev12) {
			baseGit(p.t, p.root, "add", "-A")
			baseGit(p.t, p.root, "commit", "-q", "--allow-empty", "-m", "agent")
		}},
		{"rename", false, func(p *ev12) { os.Rename(abs(p), abs(p)+".moved") }},
		{"delete", false, func(p *ev12) { os.Remove(abs(p)) }},
		{"reload", false, run(CmdReviewReload)},
		{"undo", false, func(p *ev12) { p.sf.chord('Z', 0) }},
		{"fold", false, run(ui.CmdFoldItem)},
		{"More", true, func(p *ev12) {
			for _, r := range p.scr.read() {
				if i := strings.Index(r.text, claim.More); i >= 0 {
					a, _ := r.span(i, len(claim.More))
					p.press(port.Point{X: a.X + 2, Y: a.Y}, 1, 0)
					return
				}
			}
		}},
		{"zoom", false, run(ui.CmdExcerptZoom)},
		{"resize", true, func(p *ev12) { p.resize(700, 600) }},
		{"focus loss", true, func(p *ev12) {
			p.sf.event(port.FocusEvent{Focused: false})
			p.sf.event(port.FocusEvent{Focused: true})
		}},
		{"close", false, nil}, // the cell closes the editor
		{"host Open", true, func(p *ev12) { p.open("other.go", Lines{}) }},
		{"send twice", true, func(p *ev12) { p.sendKey() }},
	}
}

// surfaces x one event, after the comment is entered and before it is sent
// ("entered"), and between the press and the comment key ("pressed").
func r4MatrixEvents(t *testing.T) {
	line := r4Gestures()[0]
	for _, moment := range []string{"entered", "pressed"} {
		for _, s := range ev12Surfaces {
			if moment == "pressed" && s == ev12Removed {
				continue // the press is the gesture there
			}
			for _, ev := range r4Events() {
				t.Run("event/"+moment+"/"+string(s)+"/"+ev.name, func(t *testing.T) {
					t.Parallel()
					out := r4Delivered
					r4Tally(t, &out)
					root, head := r4Roots()[0].mk(t)
					p := ev12New(t, root, head, "")
					want := r4At(10, "target new")
					if moment == "pressed" && ev.name == "host Open" {
						t.Skip("fails: TestZZRev4gHostOpenBetweenPressAndKey")
					}
					if moment == "pressed" {
						p.into(s, r4File)
						p.press(p.r4Line(10, "target new"), 1, 0)
						if ev.do == nil {
							out = r4Refused
							r4Close(t, p, false)
							return
						}
						ev.do(p)
						p.settle()
						p.commentKey()
						if !p.composing() {
							if ev.benign && ev.name != "More" { // More is a press off code: ruled
								t.Errorf("REFUSED in ordinary use: %q", p.note())
							}
							out = r4Refused
							p.g84Refused("", "")
							return
						}
						p.say(g84Words)
						p.send()
						out = p.r4Holds(want, ev.benign)
						return
					}
					want, _ = p.r4Begin(s, line)
					p.say(g84Words)
					if ev.do == nil {
						out = r4Refused
						r4Close(t, p, true)
						return
					}
					ev.do(p)
					p.frame()
					p.send()
					if ev.benign && len(p.deliveries()) == 0 {
						t.Errorf("REFUSED in ordinary use: %q", p.note())
					}
					out = p.r4Holds(want, ev.benign)
				})
			}
		}
	}
}

// r4Close closes the editor: a draft not sent is said by Err (ErrUnsent).
func r4Close(t *testing.T, p *ev12, drafted bool) {
	closeOK(t, p.ed)
	select {
	case <-p.ed.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not finish")
	}
	err := p.ed.Err()
	if drafted && !errors.Is(err, ErrUnsent) {
		t.Errorf("CLOSE SILENT: a draft was lost and Err is %v", err)
	}
	if !drafted && errors.Is(err, ErrUnsent) {
		t.Errorf("CLOSE: no comment, yet Err says %v", err)
	}
}

// surfaces x roots x three gestures.
func r4MatrixRoots(t *testing.T) {
	// Under -short, a pairwise set of root x surface x gesture; the full product
	// runs without -short.
	// Audit (-short): r4Plain's branches (split layout on removed rows; refused
	// or delivered after r4Begin) are chosen by surface and gesture, never by
	// the root, and every surface x gesture pair runs.
	gs := r4Gestures()
	three := []r4Gesture{gs[0], gs[3], gs[8]} // line, shift-press range, the twin

	var keep func(...int) bool // nil at full size: every cell runs
	if testing.Short() {
		keep = pairwise.Keep([]int{len(r4Roots()) - 1, len(ev12Surfaces), len(three)}, nil)
	}
	for ri, r := range r4Roots()[1:] {
		for si, s := range ev12Surfaces {
			for gi, g := range three {
				if keep != nil && !keep(ri, si, gi) {
					continue
				}
				t.Run("root/"+r.name+"/"+string(s)+"/"+g.name, func(t *testing.T) {
					t.Parallel()
					r4Plain(t, s, g, r.mk)
				})
			}
		}
	}
}

// 320 px on each surface, and odd bytes.
func r4MatrixSample(t *testing.T) {
	gs := r4Gestures()
	for _, s := range ev12Surfaces {
		for _, g := range []r4Gesture{gs[0], gs[3]} {
			t.Run("320 px/"+string(s)+"/"+g.name, func(t *testing.T) {
				t.Parallel()
				r4Plain(t, s, g, r4Roots()[0].mk, ev12Size(320, 600))
			})
		}
	}
	for _, c := range []struct{ name, line string }{
		{"emoji", "target 🎉 new"},
		{"zero-width joiner", "target 👩‍💻 new"},
		{"no-break space", "target new"},
		{"right to left", "target שלום new"},
		{"combining accent", "target café new"},
		{"a long line", "target " + strings.Repeat("long ", 60) + "new"},
	} {
		for _, s := range []ev12Surface{ev12File, ev12Multi, ev12Review} {
			t.Run("bytes/"+c.name+"/"+string(s), func(t *testing.T) {
				t.Parallel()
				out := r4Delivered
				r4Tally(t, &out)
				now := strings.Replace(r4Now, "target new", c.line, 1)
				root, head := ev12Repo(t, map[string]string{r4File: r4Base}, map[string]string{r4File: now})
				p := ev12New(t, root, head, "")
				p.into(s, r4File)
				p.press(p.r4Line(10, "target"), 1, 0)
				p.commentKey()
				if !p.composing() {
					if s != ev12Review || p.note() != g84Copy { // invisible letters make the review's copy: ruled
						t.Errorf("REFUSED in ordinary use: %q", p.note())
					}
					out = r4Refused
					return
				}
				p.say(g84Words)
				p.send()
				out = p.r4Holds(r4At(10, c.line), true)
			})
		}
	}
}

// TestZZRev4gMatrix runs the matrix; -v shows the counts.
func TestZZRev4gMatrix(t *testing.T) {
	t.Run("cells", func(t *testing.T) {
		r4MatrixGestures(t)
		r4MatrixEvents(t)
		r4MatrixRoots(t)
		r4MatrixSample(t)
	})
	t.Logf("MATRIX: cells %d, pass %d, refused as ruled %d, fail %d",
		r4Count.run.Load(), r4Count.pass.Load(), r4Count.refuse.Load(), r4Count.fail.Load())
}
