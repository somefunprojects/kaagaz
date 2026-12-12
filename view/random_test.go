package view

import (
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rivo/uniseg"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// The randomized test plays random human edits, agent edits, undos, cursor
// commands and pointer gestures, and after every step checks:
//
//   - the buffer's text equals a model that is one Go string, edited by the
//     few lines of code below (for the edits the model can predict: typing,
//     deleting a character, a line break, paste, undo and redo; after the
//     others the model takes the buffer's text, and only the invariants are
//     checked);
//   - every selection end is in bounds and on a grapheme-cluster boundary,
//     as a segmenter run over the whole text sees them (the editor decides
//     them line by line), and the ranges are sorted and disjoint;
//   - an agent's edit above the first visible line leaves that line and its
//     place on screen as they were.

var randAlphabet = []string{
	"a", "b", "c", " ", " ", "_", ".", "(", "é", "é", "日", "👍🏽", "👨‍👩‍👧", "🇳🇱", "x", "fn", "\t", "word", "\n", "\n",
	"{", "}", "[", "]", ")", "{}", "()", "[]", " {", "( ", // brackets for enter (DECISIONS E5)
}

func randText(r *rand.Rand, n int) string {
	var sb strings.Builder
	for range n {
		sb.WriteString(randAlphabet[r.Intn(len(randAlphabet))])
	}
	return sb.String()
}

// boundaries returns the cluster boundaries of s, by a segmenter run over
// the whole string.
func boundaries(s string) map[int]bool {
	b := map[int]bool{0: true}
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		_, to := g.Positions()
		b[to] = true
	}
	return b
}

type modelSel struct{ from, to int }

// modelReplace applies one replacement per selection to the model, as the
// editor's multi-cursor rule says: spans are cut so each byte goes once.
func modelReplace(text string, spans []modelSel, ins func(i int) string) string {
	var sb strings.Builder
	prev := 0
	for i, sp := range spans {
		from := max(sp.from, prev)
		to := max(sp.to, from)
		sb.WriteString(text[prev:from])
		sb.WriteString(ins(i))
		prev = to
	}
	sb.WriteString(text[prev:])
	return sb.String()
}

// modelEnter is what enter does at each span of before, written from the
// rule and not from the code (DECISIONS E5): the line's leading blanks up
// to the span; one unit more after an opener ({ ( [, blanks aside); the
// blanks up to its closer dropped and the closer on a line of its own. It
// returns the spans to replace (some reach further) and their texts.
func modelEnter(before string, sp []modelSel, eol, unit string) ([]modelSel, func(i int) string) {
	out, texts := make([]modelSel, len(sp)), make([]string, len(sp))
	for i, s := range sp {
		ls := strings.LastIndex(before[:s.from], "\n") + 1
		ws := ls
		for ws < s.from && (before[ws] == ' ' || before[ws] == '\t') {
			ws++
		}
		text, to := eol+before[ls:ws], s.to
		head := strings.TrimRight(before[ls:s.from], " \t")
		if j := strings.IndexByte("{([", last(head)); head != "" && j >= 0 {
			text += unit
			tail := before[s.to:]
			if k := strings.IndexByte(tail, '\n'); k >= 0 {
				tail = strings.TrimSuffix(tail[:k], "\r")
			}
			n := len(tail) - len(strings.TrimLeft(tail, " \t"))
			if n < len(tail) && tail[n] == "})]"[j] {
				to += n
				text += eol + before[ls:ws]
			}
		}
		out[i], texts[i] = modelSel{s.from, to}, text
	}
	return out, func(i int) string { return texts[i] }
}

func last(s string) byte {
	if s == "" {
		return 0
	}
	return s[len(s)-1]
}

func prevBoundary(b map[int]bool, off int) int {
	for off--; off > 0 && !b[off]; off-- {
	}
	return max(off, 0)
}

func nextBoundary(b map[int]bool, off, n int) int {
	for off++; off < n && !b[off]; off++ {
	}
	return min(off, n)
}

func TestRandomEditing(t *testing.T) {
	seeds := 40
	if testing.Short() {
		seeds = 8
	}
	if n, err := strconv.Atoi(os.Getenv("DT_SEEDS")); err == nil { // a longer soak: DT_SEEDS=2000 go test -run Random ./view
		seeds = n
	}
	for seed := 1; seed <= seeds; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { randomRun(t, int64(seed), seed%2 == 0, seed%5 == 0) })
	}
}

func randomRun(t *testing.T, seed int64, withAgent, crlf bool) {
	r := rand.New(rand.NewSource(seed))
	eol := "\n"
	start := strings.Repeat("line one\n\tindented 日本\nthird 👍🏽 line\n\n", 8)
	if crlf {
		eol = "\r\n"
		start = strings.ReplaceAll(start, "\n", "\r\n")
	}
	x := newHarness(t, start)
	model := start
	var am autoModel // enter's blanks (DECISIONS E5a)
	var beforeAuto []mAuto
	undoStack, redoStack := []modelState{}, []modelState{}
	var trace []string
	step := 0
	fail := func(format string, a ...any) {
		t.Helper()
		n := max(0, len(trace)-12)
		t.Fatalf("seed %d step %d: %s\nlast steps:\n  %s", seed, step, fmt.Sprintf(format, a...), strings.Join(trace[n:], "\n  "))
	}
	spans := func() []modelSel {
		var out []modelSel
		for _, rg := range x.ed.Selections().Ranges() {
			out = append(out, modelSel{rg.From(), rg.To()})
		}
		return out
	}
	// humanDid records a human step for the undo model. Each step is its
	// own undo group: the clock moves past the group delay before it.
	humanDid := func(before string) {
		if model != before {
			undoStack, redoStack = append(undoStack, modelState{before, beforeAuto}), nil
			am.pushed()
		}
	}
	// leaveNow: enter's blanks no caret is on are gone, at the end of each
	// command and event: joined to the open undo group, or, right after an
	// undo or redo, a group of their own.
	var leaveNow func()
	heads := func() []int {
		var out []int
		for _, rg := range x.ed.Selections().Ranges() {
			out = append(out, rg.Head)
		}
		return out
	}
	leaveNow = func() {
		left, was := am.clone(), model
		if model = am.leave(model, heads(), x.text()); model != was {
			trace = append(trace, "auto blanks removed")
			if am.joins(am.gone) {
				redoStack = nil // joined to the enter's own step
			} else {
				beforeAuto = left
				humanDid(was)
			}
		}
	}
	randOff := func() int {
		off := r.Intn(len(model) + 1)
		for off < len(model) && !utf8.RuneStart(model[off]) {
			off++
		}
		return off
	}
	motions := []string{}
	for n := range Motions {
		motions = append(motions, n)
	}
	slices.Sort(motions)

	for step = 0; step < 250; step++ {
		x.pause(time.Second)
		before := model
		beforeAuto = am.clone()
		exact := true // the model predicted this step
		agentAbove := false
		var topText string
		var topY, dy float32
		x.frame()
		aOff := x.ed.anchorOff
		noteTop := func() {
			topText, topY, dy = x.ed.line(x.ed.TopLine()), x.ed.lineTop(x.ed.TopLine()), x.ed.anchor.dy
		}
		switch k := r.Intn(100); {
		case k < 22: // type
			txt := strings.ReplaceAll(randText(r, 1+r.Intn(3)), "\n", "")
			if txt == "" {
				txt = "q"
			}
			trace = append(trace, fmt.Sprintf("insert %q at %s", txt, x.sel()))
			model = modelReplace(model, spans(), func(int) string { return txt })
			am.edit(spans(), func(int) string { return txt })
			x.doArgs("edit.insert", Args{Text: txt})
			humanDid(before)
		case k < 30: // backspace / delete: one cluster, or the selection
			fwd := r.Intn(2) == 0
			trace = append(trace, fmt.Sprintf("delete fwd=%v at %s", fwd, x.sel()))
			b := boundaries(model)
			sp := spans()
			for i, s := range sp {
				if s.from == s.to {
					if fwd {
						sp[i].to = nextBoundary(b, s.to, len(model))
					} else {
						sp[i].from = prevBoundary(b, s.from)
					}
				}
			}
			model = modelReplace(model, sp, func(int) string { return "" })
			am.edit(sp, func(int) string { return "" })
			if fwd {
				x.do("delete.charRight")
			} else {
				x.do("delete.charLeft")
			}
			humanDid(before)
		case k < 35: // line break keeping the indent
			if r.Intn(3) == 0 { // a bracket pair typed, the caret between, then enter
				pair := []string{"{}", "()", "[]", "{ }", "(  )", "[\t]"}[r.Intn(6)]
				trace = append(trace, fmt.Sprintf("insert %q, cursor.charLeft", pair))
				model = modelReplace(model, spans(), func(int) string { return pair })
				am.edit(spans(), func(int) string { return pair })
				x.doArgs("edit.insert", Args{Text: pair})
				humanDid(before)
				x.do("cursor.charLeft")
				before, beforeAuto = model, am.clone()
			}
			trace = append(trace, "newline at "+x.sel())
			sp, text := modelEnter(before, spans(), eol, x.ed.unit())
			sp = am.enterSpans(spans(), sp)
			model = modelReplace(model, sp, text)
			am.edit(sp, text)
			x.do("edit.newline")
			am.mark(model, heads(), am.serial+1) // the step humanDid makes next
			humanDid(before)
		case k < 39: // paste
			txt := strings.ReplaceAll(randText(r, 4), "\n", eol)
			trace = append(trace, fmt.Sprintf("paste %q at %s", txt, x.sel()))
			sp := spans()
			parts := strings.Split(strings.TrimSuffix(txt, eol), eol)
			pasted := func(i int) string {
				if len(sp) > 1 && len(parts) == len(sp) {
					return parts[i]
				}
				return txt
			}
			model = modelReplace(model, sp, pasted)
			am.edit(sp, pasted)
			x.doArgs("edit.paste", Args{Text: txt})
			humanDid(before)
		case k < 45: // edits the model does not predict
			name := []string{"edit.tab", "edit.indent", "edit.outdent", "clipboard.cut", "delete.wordLeft", "delete.wordRight", "delete.lineEnd"}[r.Intn(7)]
			trace = append(trace, name+" at "+x.sel())
			x.do(name)
			model, exact = x.text(), false
			am.take(x.ed)
			humanDid(before)
		case k < 52: // undo
			trace = append(trace, "undo")
			x.do("edit.undo")
			if !withAgent && len(undoStack) > 0 {
				redoStack = append(redoStack, modelState{model, am.clone()})
				st := undoStack[len(undoStack)-1]
				model, undoStack = st.text, undoStack[:len(undoStack)-1]
				am.restore(st.auto, heads())
				am.undone = true
			} else if !withAgent && x.text() != model {
				fail("undo with nothing to undo changed the text")
			} else {
				am.undone = am.undone || x.text() != model // nothing done: the open group stays open
				model, exact = x.text(), false
				am.take(x.ed)
			}
		case k < 57: // redo
			trace = append(trace, "redo")
			x.do("edit.redo")
			if !withAgent && len(redoStack) > 0 {
				undoStack = append(undoStack, modelState{model, am.clone()})
				st := redoStack[len(redoStack)-1]
				model, redoStack = st.text, redoStack[:len(redoStack)-1]
				am.restore(st.auto, heads())
				am.undone = true
			} else if !withAgent && x.text() != model {
				fail("redo with nothing to redo changed the text")
			} else {
				am.undone = am.undone || x.text() != model // nothing done: the open group stays open
				model, exact = x.text(), false
				am.take(x.ed)
			}
		case k < 67 && withAgent: // the agent replaces a span, from its stale revision
			from := randOff()
			to := from
			if r.Intn(3) == 0 {
				to = randOff()
				from, to = min(from, to), max(from, to)
				to = min(to, from+12)
				for to < len(model) && !utf8.RuneStart(model[to]) {
					to++
				}
			}
			txt := fmt.Sprintf("⟦%d⟧", step)
			if r.Intn(3) == 0 {
				txt += eol
			}
			trace = append(trace, fmt.Sprintf("agent %d..%d -> %q (anchor at %d)", from, to, txt, aOff))
			agentAbove = true
			noteTop()
			res, err := x.ed.AgentReplace(from, to, txt)
			if err != nil {
				fail("agent edit: %v", err)
			}
			got := x.text()
			switch {
			case len(res.Conflicts) > 0 || res.Applied.IsEmpty():
				if got != model {
					fail("a refused agent edit changed the text")
				}
				agentAbove = false
			default:
				// Where and how much it replaced is the buffer's to say: the
				// span went back to the agent's revision and was rebased
				// forward, so text typed since inside it is kept. Applied
				// is in the coordinates of the text just before.
				for _, ed := range res.Applied.Edits() {
					agentAbove = agentAbove && (ed.End < aOff || (ed.End == aOff && strings.HasSuffix(ed.Text, "\n")))
				}
				am.editCS(res.Applied)
			}
			model, exact = got, false
		case k < 71 && withAgent: // undo agent turn
			trace = append(trace, "undo agent turn")
			had := len(x.ed.agent.turns)
			x.do("agent.undoTurn")
			if len(x.ed.agent.turns) == had && x.text() != model {
				fail("a refused undo of an agent turn changed the text: %s", x.ed.Message())
			}
			model, exact = x.text(), false
			am.take(x.ed)
		case k < 86: // cursor and selection commands
			name := "cursor." + motions[r.Intn(len(motions))]
			switch r.Intn(6) {
			case 0, 1:
				name = "select." + name[len("cursor."):]
			case 2:
				name = []string{"select.addCursorBelow", "select.addCursorAbove", "select.addNextOccurrence",
					"select.collapse", "select.word", "select.line", "select.all"}[r.Intn(7)]
			}
			trace = append(trace, name+" at "+x.sel())
			x.doArgs(name, Args{Count: 1 + r.Intn(3)})
		case k < 94: // pointer
			p := port.Point{X: r.Float32() * testW, Y: r.Float32() * (testH - statusH)}
			m := port.Mods(0)
			if r.Intn(3) == 0 {
				m = port.ModAlt
			}
			clicks := 1 + r.Intn(3)
			trace = append(trace, fmt.Sprintf("press %v x%d mods %d", p, clicks, m))
			x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: clicks, Mods: m})
			leaveNow()
			if r.Intn(2) == 0 {
				x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: r.Float32() * testW, Y: r.Float32() * testH}})
				leaveNow()
			}
			x.release()
		case k < 97: // scroll
			d := (r.Float32() - 0.4) * 400
			trace = append(trace, fmt.Sprintf("scroll %v", d))
			x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: d}})
		default: // a selection set from outside, several cursors
			var rs []selection.Range
			for range 1 + r.Intn(4) {
				a, h := randOff(), randOff()
				if r.Intn(2) == 0 {
					h = a
				}
				rs = append(rs, selection.Range{Anchor: a, Head: h})
			}
			x.ed.sync()
			x.ed.setSel(0, rs...)
			x.ed.snapSelection(false)
			trace = append(trace, "set selection "+x.sel())
			x.frame() // a host's jump: the next frame finds the caret gone from enter's blanks
		}
		leaveNow()

		got := x.text()
		if got != model {
			fail("text differs from the model (exact=%v)\n got  %q\n want %q", exact, got, model)
		}
		if !utf8.ValidString(got) {
			fail("text is not valid UTF-8")
		}
		b := boundaries(got)
		prevTo := -1
		for _, rg := range x.ed.Selections().Ranges() {
			for _, off := range []int{rg.Anchor, rg.Head} {
				if off < 0 || off > len(got) {
					fail("selection end %d outside [0, %d]", off, len(got))
				}
				if !b[off] {
					fail("selection end %d is inside a grapheme cluster (%q)", off, got[max(0, off-8):min(len(got), off+8)])
				}
			}
			if rg.From() < prevTo || (rg.From() == prevTo && rg.Empty()) {
				fail("selections overlap or are unsorted: %s", x.sel())
			}
			prevTo = rg.To()
		}
		if agentAbove {
			x.frame()
			top := x.ed.TopLine()
			if x.ed.line(top) != topText || x.ed.lineTop(top) != topY || x.ed.anchor.dy != dy {
				fail("an edit above the viewport moved it: top line %q at y=%v dy=%v, was %q at y=%v dy=%v",
					x.ed.line(top), x.ed.lineTop(top), x.ed.anchor.dy, topText, topY, dy)
			}
		}
		for k, v := range x.ed.lines {
			if k >= x.ed.text.LineCount() || v != x.ed.text.Line(k).String() {
				fail("cached text of line %d is stale: %q", k, v)
			}
		}
		c := x.frame()
		if len(c.glyphs) == 0 {
			fail("nothing painted")
		}
	}
}
