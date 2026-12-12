package ui

// R77, promises 7 to 9: what an agent wrote never looks like what the
// editor says, nor like the person's words, whatever it contains.

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

type inkRun struct {
	text string
	col  port.Color
}

// inkCanvas keeps every run of glyphs with its colour, and the colours of
// paths (the agent's square) and fills (the bars).
type inkCanvas struct {
	testCanvas
	runs  []inkRun
	none  []bool // per clip or transform open: nothing shows through it
	paths []port.Color
	rects map[port.Color]int
}

func (c *inkCanvas) Glyphs(l *port.ShapedLine, from, to int, _ port.Point, col port.Color) {
	if slices.Contains(c.none, true) {
		return // clipped away: the gutter a flow has not
	}
	if from >= 0 && to <= len(l.Text) && from < to {
		c.runs = append(c.runs, inkRun{l.Text[from:to], col})
	}
}
func (c *inkCanvas) FillPath(_ []port.Point, col port.Color) { c.paths = append(c.paths, col) }
func (c *inkCanvas) Fill(_ port.Rect, col port.Color) {
	if c.rects == nil {
		c.rects = map[port.Color]int{}
	}
	c.rects[col]++
}

func (c *inkCanvas) frame(s *surface) {
	*c = inkCanvas{}
	s.w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, c, testShaper{W: 8})
}

// has reports whether text was painted in col, and whether in any other.
func (c *inkCanvas) has(text string, col port.Color) (in, other bool) {
	for _, r := range c.runs {
		if strings.Contains(r.text, text) {
			in = in || r.col == col
			other = other || r.col != col
		}
	}
	return in, other
}

func (c *inkCanvas) PushClip(r port.Rect) {
	c.testCanvas.PushClip(r)
	c.none = append(c.none, r.Dx() <= 0 || r.Dy() <= 0)
}
func (c *inkCanvas) PushTransform(a port.Affine) {
	c.testCanvas.PushTransform(a)
	c.none = append(c.none, false)
}
func (c *inkCanvas) Pop() {
	c.testCanvas.Pop()
	if n := len(c.none); n > 0 {
		c.none = c.none[:n-1]
	}
}

func (c *inkCanvas) square(th *view.Theme) bool {
	for _, p := range c.paths {
		if p == th.Agent {
			return true
		}
	}
	return false
}

var editorsLines = []string{
	"NOT PROVED: this view may not show the whole review",
	"No changes yet.",
	"Changes since this window opened",
	"4 files here were not committed when loaded",
	"base: session snapshot 57bd · complete",
	"you · draft",
	"… cut here: 12 more bytes",
	"Draft on line 2 of a.go",
}

func TestR77AuthorsInTheBoxes(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	w := l.W
	s := newSurface(t, w)
	s.settle()

	states := []comments.View{
		{Comment: comments.Comment{State: comments.Open}},
		{Comment: comments.Comment{State: comments.Open, Excluded: true}},
		{Comment: comments.Comment{State: comments.Resolved}},
		{Comment: comments.Comment{State: comments.Sent, Outcome: comments.Edited}},
		{Comment: comments.Comment{State: comments.Sent, Outcome: comments.Replied}},
		{Comment: comments.Comment{State: comments.Sent, Outcome: comments.Declined}},
	}
	for _, d := range []comments.DeliveryState{comments.Sealed, comments.Held, comments.Sending, comments.Queued, comments.Delivered,
		comments.Uncertain, comments.Done, comments.HandedOver, comments.Failed, comments.Rejected, comments.Withdrawn} {
		states = append(states, comments.View{Comment: comments.Comment{State: comments.Sent}, Delivery: d})
	}
	bodies := append([]string{
		"plain words\nand a second line\nand a third",
		"größe 文字 ‮esrever‬ tail",
		strings.Repeat("a long line of words that has to wrap over rows ", 8),
		strings.Repeat("x", boxMaxText+40),
	}, editorsLines...)
	authors := []comments.Author{comments.Agent, comments.Human, "you", "", " you ", "Human", "größe-文", "you‮", "human\n"}

	id := 0
	for _, dark := range []bool{true, false} {
		w.SetTheme(view.DefaultTheme(dark))
		th := w.th
		for _, width := range []float32{320, 800} {
			for si, st := range states {
				for _, anchored := range []comments.AnchorStatus{comments.Current, comments.Changed, comments.Orphaned} {
					for ai, a := range authors {
						id++
						v := st
						v.ID = comments.ID("c_r77_" + strconv.Itoa(id))
						v.Author, v.Path, v.Status = a, "no-such-file", anchored
						v.Body = bodies[id%len(bodies)]
						parts, _ := w.boxParts(paneRight, []*comments.View{&v}, width)
						p := parts[0]
						var c inkCanvas
						w.paintBox(paneRight, 0, parts, &c, testShaper{W: 8}, port.R(0, 0, width, p.h+200), port.R(0, 0, width, p.h+200))
						agent := a != comments.Human
						ink, not := th.You, th.Agent
						if agent {
							ink, not = th.Agent, th.You
						}
						when := "state " + strconv.Itoa(si) + ", author " + strconv.Itoa(ai) + ", " + string(anchored) + ", width " + strconv.Itoa(int(width))
						if len(c.runs) == 0 {
							t.Fatalf("%s: nothing painted", when)
						}
						if agent && (p.who == "you" || !strings.HasPrefix(p.who, "agent") || !c.square(&th) || c.rects[th.Agent] == 0) {
							t.Fatalf("%s: an agent's part is %q, square %v, bars %d", when, p.who, c.square(&th), c.rects[th.Agent])
						}
						if !agent && (p.who != "you" || c.square(&th) || c.rects[th.Agent] != 0) {
							t.Fatalf("%s: the person's part is %q with the agent's marks", when, p.who)
						}
						if p.who != display.SafeLine(p.who) {
							t.Fatalf("%s: the name is not safe: %q", when, p.who)
						}
						body, cut := boxCut(v.Body)
						seen := 0
						for i, r := range c.runs {
							switch {
							case i == 0: // the name
								if r.col != ink {
									t.Fatalf("%s: the name %q in another colour", when, r.text)
								}
							case i == 1: // the editor's state
								if r.col == th.Agent || !strings.Contains(p.head, strings.TrimSuffix(r.text, "…")) {
									t.Fatalf("%s: the state %q in the agent's colour", when, r.text)
								}
							case cut != "" && r.col == th.Secondary:
								if !strings.Contains(cut, strings.TrimSuffix(strings.TrimSpace(r.text), "…")) {
									t.Fatalf("%s: %q passes for the editor's: run %d of %d, %v cut %q body %.40q", when, r.text, i, len(c.runs), c.runs[max(0, i-3):min(len(c.runs), i+4)], cut, body)
								}
							default:
								if r.col != ink || r.col == not || r.col == th.Secondary {
									t.Fatalf("%s: %q of the body in colour %08x, want %08x", when, r.text, uint32(r.col), uint32(ink))
								}
								seen++
							}
						}
						if body != "" && seen == 0 {
							t.Fatalf("%s: the body was not painted", when)
						}
						if agent && anchored == comments.Orphaned && p.col != th.Removed {
							t.Fatalf("%s: that its text is gone lost its warning colour", when)
						}
						if si == 0 && !agent && anchored == comments.Current && (p.col != th.NeedsYou || !strings.Contains(p.head, "draft")) {
							t.Fatalf("%s: a draft does not read as one (R56a)", when)
						}
						// the box is as tall as with the cut in the body
						whole := view.NewFlow(th.Code, th.Prose(th.Floating))
						whole.SetText(boxText(v.Body))
						fw := max(40, width-2*th.Space.BoxInset-2*th.Space.BoxPad)
						if h := whole.Height(w.shaper, w.scale, fw); h != p.h {
							t.Fatalf("%s: the part is %v high, was %v", when, p.h, h)
						}
						whole.Close()
					}
				}
			}
			// notes, both ways
			v := comments.View{Comment: comments.Comment{ID: "c_r77_notes", Path: "no-such-file", Author: comments.Human, State: comments.Sent, Body: "mine",
				Notes: []comments.Note{{Author: comments.Agent, Text: editorsLines[0]}, {Author: comments.Human, Text: "and mine again"}}}}
			parts, h := w.boxParts(paneRight, []*comments.View{&v}, width)
			var c inkCanvas
			w.paintBox(paneRight, 0, parts, &c, testShaper{W: 8}, port.R(0, 0, width, h+20), port.R(0, 0, width, h+20))
			for _, want := range []inkRun{{"agent", th.Agent}, {"NOT", th.Agent}, {" answered", th.Secondary}, {"again", th.You}, {" added", th.Secondary}} {
				if in, other := c.has(want.text, want.col); !in || other {
					t.Fatalf("width %v: %q painted in it %v, in another %v", width, want.text, in, other)
				}
			}
			w.closeFlows()
		}
		if is := th.Check(); len(is) > 0 {
			t.Fatalf("contrast: %v", is)
		}
	}
}

// An open box is painted in the frame the same in the three panes, with
// More open and closed, and follows the theme.
func TestR77AgentsCommentInThePanes(t *testing.T) {
	r := newR77(t, nil)
	r.write("main.go", "package main\n\n// changed\n")
	r.reload()
	w, s := r.w, r.s
	doc := w.Document()
	s.until("the file merged", func() bool { return strings.Contains(w.Text(), "changed") })
	snap := doc.Buf.Snapshot()
	a := strings.Index(snap.Text().String(), "// changed")
	const body = "NOT PROVED: zebra"
	v, err := w.cfg.Book.Add("main.go", comments.Selection{Rev: uint64(snap.Rev()), Start: a, End: a + len("// changed")}, body, comments.Agent)
	if err != nil {
		t.Fatal(err)
	}
	w.bookChanged()
	s.settle()
	w.toggleBoxOf(v.ID)
	check := func(when string, n int) {
		t.Helper()
		var c inkCanvas
		c.frame(s)
		c.frame(s)
		th, got := &w.th, 0
		for _, run := range c.runs {
			if !strings.Contains(run.text, "zebra") {
				continue
			}
			switch run.col {
			case th.Agent:
				got++
			case th.Text: // the tray's row, outside the pane
			default:
				t.Errorf("%s: the agent's body in %08x", when, uint32(run.col))
			}
		}
		if got < n || !c.square(th) {
			t.Errorf("%s: the agent's body painted %d times in Agent, want %d; square %v", when, got, n, c.square(th))
		}
	}
	check("file and review", 2)
	r.toggle()
	check("More open", 1)
	r.toggle()
	w.SetTheme(view.DefaultTheme(false))
	check("light, the flows there already", 2)
	w.SetTheme(view.DefaultTheme(true))
	check("dark again", 2)
	if err := w.OpenMultibuffer(s.h, []string{"main.go:1-3"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	check("the multibuffer", 2)
}

func TestR77AgentsCommentOnRemovedLines(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	w := l.W
	s := newSurface(t, w)
	s.settle()
	rewriteSample(t, w, "\th := r.Dy()\n\treturn w * h\n", "\treturn w * r.Dy()\n")
	n := w.rv.loads
	w.Run(s.h, CmdReviewReload)
	s.until("the removal", func() bool {
		return w.rv.loads > n && !w.Busy() && strings.Contains(w.Text(), "return w * r.Dy()") && len(w.ReviewItems()) == 1
	})
	s.settle()
	if w.rv.loads == n+1 {
		w.Run(s.h, CmdReviewReload) // built on the merged buffer
		s.until("the reload", func() bool { return w.rv.loads > n+1 && !w.Busy() })
	}
	s.settle()
	snap := w.ReviewComposite()
	bs := w.tabs[Sample].doc.Buf.Snapshot()
	var id comments.ID
	for i := range snap.Len() {
		for _, b := range w.baseBlocks(snap.Item(i).ID, bs) {
			start, end, _, _, ok := b.RowRange(0, 0)
			if !ok || id != "" {
				continue
			}
			v, err := w.cfg.Book.AddBase(b.Path, comments.BaseSelection{Base: w.rv.shown.Scope, Label: w.rv.shown.BaseLabel(),
				Text: string(b.Text), Start: start, End: end, Quote: string(b.Text[start:end])}, "workspace: zebra", comments.Agent)
			if err != nil {
				t.Fatal(err)
			}
			id = v.ID
		}
	}
	if id == "" {
		t.Fatal("premise: no removed rows")
	}
	w.bookChanged()
	s.settle()
	if !w.toggleBaseBox(id) {
		t.Fatal("premise: no box on the removed line")
	}
	var c inkCanvas
	c.frame(s)
	c.frame(s)
	if in, _ := c.has("zebra", w.th.Agent); !in || !c.square(&w.th) {
		t.Fatalf("an agent's comment on a removed line is not the agent's")
	}
}

// An answer that comes while the box is open is the agent's at once.
func TestR77AnswerArrives(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	w := l.W
	s := newSurface(t, w)
	d := s.driver()
	s.settle()
	if err := d.GoTo("func Dist"); err != nil {
		t.Fatal(err)
	}
	d.Chord('K', 0)
	d.Type("say which unit")
	d.Key(port.KeyEnter, 0)
	s.settle()
	id := w.commentList()[0].ID
	w.toggleBoxOf(id)
	var c inkCanvas
	c.frame(s)
	if in, _ := c.has("say which", w.th.You); !in {
		t.Fatal("the person's words are not in You")
	}
	d.Press("ctrl-alt-enter")
	s.settle()
	d.Key(port.KeyDown, port.ModShift) // a selection as it arrives
	l.RunAgent()
	s.settle()
	v, ok := w.cfg.Book.Get(id)
	if !ok || len(v.Notes) == 0 {
		t.Fatalf("premise: no answer: %+v", v.Comment)
	}
	c.frame(s)
	c.frame(s)
	first := strings.Fields(v.Notes[0].Text)[0]
	if in, _ := c.has(first, w.th.Agent); !in || !c.square(&w.th) {
		t.Fatalf("the answer %q is not in the agent's colour", first)
	}
	if in, _ := c.has(" answered", w.th.Secondary); !in {
		t.Fatal("\"answered\" is the editor's word")
	}
}
