package view

// Review 1: an independent randomized test of the view. It differs from
// TestRandomEditing in its alphabet (lone combining marks, joiners, single
// regional indicators, lone CR next to LF, Indic conjuncts), in modelling
// cut, indent, outdent and input-method compositions exactly, and in the
// invariants it checks after each step (marked range, scroll anchor,
// Modified, undo/redo round trip).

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

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

var r1Alphabet = []string{
	"a", "b", " ", " ", "_", ";", "e", "́", "‍", "🇳", "🇱", "👩", "🏽", "️", "क", "्", "ष",
	"ᄀ", "ᅡ", "\t", "\r", "\n", "\n", "\r\n", "日", "x1", "é", "👨‍👩‍👧",
	"{", "}", "(", ")", "[", "]", "{}", "( )", // brackets for enter (DECISIONS E5)
}

func r1Text(r *rand.Rand, n int) string {
	var sb strings.Builder
	for range n {
		sb.WriteString(r1Alphabet[r.Intn(len(r1Alphabet))])
	}
	return sb.String()
}

// r1Lines splits s the way the buffer does: at LF only. Each line is given
// with its start offset and its content without the terminator (LF, or CR
// LF).
type r1Line struct {
	start   int
	content string
}

func r1Lines(s string) []r1Line {
	var out []r1Line
	start := 0
	for {
		i := strings.IndexByte(s[start:], '\n')
		if i < 0 {
			out = append(out, r1Line{start, s[start:]})
			return out
		}
		c := s[start : start+i]
		c = strings.TrimSuffix(c, "\r")
		out = append(out, r1Line{start, c})
		start += i + 1
	}
}

func r1LineOf(ls []r1Line, off int) int {
	i := 0
	for i+1 < len(ls) && ls[i+1].start <= off {
		i++
	}
	return i
}

// r1Tolerate makes the randomized test step around the defects that have a
// targeted test of their own, so that a run can find the next one:
// R1_TOLERATE=1 go test -run Review1Random ./view
var r1Tolerate = os.Getenv("R1_TOLERATE") != ""

func r1Seeds(def int) int {
	if n, err := strconv.Atoi(os.Getenv("DT_SEEDS")); err == nil {
		return n
	}
	if testing.Short() {
		return max(1, def/5)
	}
	return def
}

func TestReview1RandomEditing(t *testing.T) {
	for seed := 1; seed <= r1Seeds(60); seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { r1Run(t, int64(seed), seed%2 == 0, seed%3 == 0) })
	}
}

func r1Run(t *testing.T, seed int64, withAgent, crlf bool) {
	r := rand.New(rand.NewSource(seed * 7919))
	start := "\tfirst line\n    four spaces\n  two\n\nक्ष é 🇳🇱🇳 end\nlast"
	if seed%7 == 0 {
		start = ""
	}
	if crlf {
		start = strings.ReplaceAll(start, "\n", "\r\n")
	}
	x := newHarness(t, start)
	eol := x.ed.eol()
	model := start
	var am autoModel // enter's blanks (DECISIONS E5a)
	var beforeAuto []mAuto
	var undoStack, redoStack []modelState
	var trace []string
	step := 0
	defer func() {
		if p := recover(); p != nil {
			n := max(0, len(trace)-14)
			t.Fatalf("seed %d step %d: PANIC %v\nlast steps:\n  %s", seed, step, p, strings.Join(trace[n:], "\n  "))
		}
	}()
	fail := func(format string, a ...any) {
		t.Helper()
		n := max(0, len(trace)-14)
		t.Fatalf("seed %d step %d: %s\nlast steps:\n  %s", seed, step, fmt.Sprintf(format, a...), strings.Join(trace[n:], "\n  "))
	}
	log := func(format string, a ...any) { trace = append(trace, fmt.Sprintf(format, a...)) }
	spans := func() []modelSel {
		var out []modelSel
		for _, rg := range x.ed.Selections().Ranges() {
			out = append(out, modelSel{rg.From(), rg.To()})
		}
		return out
	}
	humanDid := func(before string) {
		if model != before {
			undoStack, redoStack = append(undoStack, modelState{before, beforeAuto}), nil
			am.pushed()
		}
	}
	heads := func() []int {
		var out []int
		for _, rg := range x.ed.Selections().Ranges() {
			out = append(out, rg.Head)
		}
		return out
	}
	// leaveNow: enter's blanks no caret is on are gone, at the end of each
	// command and event: joined to the open undo group, or, right after an
	// undo or redo, a group of their own.
	leaveNow := func() {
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
	// selLines is the model of Editor.selectedLines.
	selLines := func() []int {
		ls := r1Lines(model)
		var out []int
		for _, sp := range spans() {
			l0, l1 := r1LineOf(ls, sp.from), r1LineOf(ls, sp.to)
			if l1 > l0 && sp.to == ls[l1].start {
				l1--
			}
			for l := l0; l <= l1; l++ {
				if n := len(out); n == 0 || out[n-1] < l {
					out = append(out, l)
				}
			}
		}
		return out
	}

	for step = 0; step < 220; step++ {
		x.pause(time.Second)
		before := model
		beforeAuto = am.clone()
		exact := true
		undid := false
		x.frame()
		switch k := r.Intn(100); {
		case k < 18:
			txt := r1Text(r, 1+r.Intn(3))
			log("insert %q at %s", txt, x.sel())
			model = modelReplace(model, spans(), func(int) string { return txt })
			am.edit(spans(), func(int) string { return txt })
			x.doArgs("edit.insert", Args{Text: txt})
			humanDid(before)
		case k < 28:
			fwd := r.Intn(2) == 0
			log("delete fwd=%v at %s", fwd, x.sel())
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
		case k < 32:
			if r.Intn(3) == 0 { // a bracket pair typed, the caret between, then enter
				pair := []string{"{}", "()", "[]", "{ }", "(  )", "[\t]"}[r.Intn(6)]
				log("insert %q, cursor.charLeft", pair)
				model = modelReplace(model, spans(), func(int) string { return pair })
				am.edit(spans(), func(int) string { return pair })
				x.doArgs("edit.insert", Args{Text: pair})
				humanDid(before)
				x.do("cursor.charLeft")
				before, beforeAuto = model, am.clone()
			}
			log("newline at %s", x.sel())
			sp, text := modelEnter(before, spans(), eol, x.ed.unit())
			sp = am.enterSpans(spans(), sp)
			model = modelReplace(model, sp, text)
			am.edit(sp, text)
			x.do("edit.newline")
			am.mark(model, heads(), am.serial+1) // the step humanDid makes next
			humanDid(before)
		case k < 37:
			raw := r1Text(r, 1+r.Intn(5))
			log("paste %q at %s", raw, x.sel())
			txt := strings.ReplaceAll(raw, "\r\n", "\n")
			if eol != "\n" {
				txt = strings.ReplaceAll(txt, "\n", eol)
			}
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
			x.ed.lineCopy = "" // the line-paste rule is tested on its own
			x.doArgs("edit.paste", Args{Text: raw})
			humanDid(before)
		case k < 41: // cut: the selections, or the carets' whole lines
			log("cut at %s", x.sel())
			sp := spans()
			any := false
			for _, s := range sp {
				any = any || s.from != s.to
			}
			var clip strings.Builder
			if any {
				var nz []modelSel
				for _, s := range sp {
					if s.from != s.to {
						nz = append(nz, s)
					}
				}
				for i, s := range nz {
					clip.WriteString(model[s.from:s.to])
					if i+1 < len(nz) {
						clip.WriteString(eol)
					}
				}
				model = modelReplace(model, sp, func(int) string { return "" })
				am.edit(sp, func(int) string { return "" })
			} else {
				ls := r1Lines(model)
				var lsp []modelSel
				last := -1
				for _, s := range sp {
					l := r1LineOf(ls, s.to)
					if l == last {
						continue
					}
					last = l
					end := len(model)
					if l+1 < len(ls) {
						end = ls[l+1].start
					}
					lsp = append(lsp, modelSel{ls[l].start, end})
					clip.WriteString(model[ls[l].start:end])
					if !strings.HasSuffix(model[ls[l].start:end], "\n") {
						clip.WriteString(eol)
					}
				}
				model = modelReplace(model, lsp, func(int) string { return "" })
				am.edit(lsp, func(int) string { return "" })
			}
			x.do("clipboard.cut")
			if x.host.clip != clip.String() {
				fail("cut put %q on the clipboard, want %q", x.host.clip, clip.String())
			}
			humanDid(before)
		case k < 46: // indent / outdent, modelled from the documented rule
			out := r.Intn(2) == 0
			log("indent out=%v unit=%q at %s", out, x.ed.unit(), x.sel())
			ls := r1Lines(model)
			unit := x.ed.unit()
			var sp []modelSel
			var ins []string
			for _, l := range selLines() {
				c := ls[l].content
				if c == "" {
					continue
				}
				if !out {
					sp, ins = append(sp, modelSel{ls[l].start, ls[l].start}), append(ins, unit)
					continue
				}
				n := 0
				if c[0] == '\t' {
					n = 1
				} else {
					w := len(unit)
					if unit == "\t" {
						w = x.ed.TabWidth
					}
					for n < w && n < len(c) && c[n] == ' ' {
						n++
					}
				}
				if n > 0 {
					sp, ins = append(sp, modelSel{ls[l].start, ls[l].start + n}), append(ins, "")
				}
			}
			model = modelReplace(model, sp, func(i int) string { return ins[i] })
			am.edit(sp, func(i int) string { return ins[i] })
			if out {
				x.do("edit.outdent")
			} else {
				x.do("edit.indent")
			}
			humanDid(before)
		case k < 50:
			name := []string{"edit.tab", "delete.wordLeft", "delete.wordRight", "delete.lineEnd", "delete.lineStartHard", "delete.lineStart", "delete.docEnd"}[r.Intn(7)]
			if name == "delete.docEnd" && r.Intn(4) != 0 {
				name = "delete.wordLeft"
			}
			log("%s at %s", name, x.sel())
			x.do(name)
			model, exact = x.text(), false
			am.take(x.ed)
			humanDid(before)
		case k < 56: // an input-method composition, start to end, one cursor or several
			if r1Tolerate && len(x.ed.rs) > 1 { // TestReview1IMESeveralCursors
				x.ed.setSel(0, x.ed.sel.Main())
			}
			sp := spans()
			nUpd := r.Intn(3)
			cancel := withAgent && r.Intn(4) == 0
			agentAt := -1
			if withAgent && r.Intn(2) == 0 {
				agentAt = r.Intn(nUpd + 1)
			}
			log("ime at %s: %d updates, cancel=%v, agent at update %d", x.sel(), nUpd, cancel, agentAt)
			if len(sp) > 1 {
				exact = false
			}
			a, b := x.ed.Selection()
			x.ed.ReplaceText(min(a, b), max(a, b), "k")
			if x.text() == model { // refused (cannot happen here) or nothing typed
				fail("ime: first character not inserted")
			}
			cur := "k"
			if len(sp) == 1 {
				x.ed.SetMarkedRange(min(a, b), min(a, b)+1)
			} else { // the main caret moved by what the cursors before it typed
				_, h := x.ed.Selection()
				x.ed.SetMarkedRange(h-1, h)
			}
			tainted := len(sp) > 1
			var agentTxt string
			var agentOff int // in the coordinates of `before`, outside the main selection
			for u := 0; u <= nUpd; u++ {
				if u == agentAt {
					// the agent inserts somewhere outside the human's selections,
					// possibly exactly at either end of the marked text
					ms, me, ok := x.ed.MarkedRange()
					if !ok {
						fail("ime: no marked range")
					}
					bs, be := x.ed.byteAt(ms), x.ed.byteAt(me)
					// (exactly at an end of the marked text is TestReview1IMEAgentAtMarkEdge)
					cands := []int{0, x.ed.text.Len(), max(0, bs-1), min(x.ed.text.Len(), be+1)}
					at := x.ed.text.ClipOffset(cands[r.Intn(len(cands))], 0)
					if at == bs || at == be {
						at = 0
					}
					if at == bs || at == be {
						at = x.ed.text.Len()
					}
					if at == bs || at == be {
						break
					}
					agentTxt = fmt.Sprintf("⟦%d⟧", step)
					log("  agent inserts %q at %d (marked %d..%d)", agentTxt, at, bs, be)
					res, err := x.ed.AgentReplace(at, at, agentTxt)
					if err != nil || len(res.Conflicts) > 0 {
						agentTxt = ""
					}
					for _, ed := range res.Applied.Edits() { // a stale patch can land elsewhere than asked
						if ed.Start >= bs && ed.Start <= be {
							tainted = true // TestReview1IMEAgentAtMarkEdge
						}
					}
					_ = agentOff
					exact = false
					if agentTxt != "" && !strings.Contains(x.text(), agentTxt) {
						fail("ime: agent text missing right after its insert")
					}
				}
				ms, me, ok := x.ed.MarkedRange()
				if !ok && tainted {
					break
				}
				if !ok {
					fail("ime: marked range lost at update %d", u)
				}
				if got := x.ed.TextForRange(ms, me); got != cur && !tainted {
					fail("ime: marked text is %q, want %q", got, cur)
				}
				if u == nUpd {
					break
				}
				cur = []string{"か", "かん", "kan", "漢"}[r.Intn(4)]
				x.ed.ReplaceText(ms, me, cur)
			}
			ms, me, _ := x.ed.MarkedRange()
			final := "漢字"
			if cancel {
				final = ""
			}
			x.ed.ReplaceText(ms, me, final)
			x.ed.SetMarkedRange(0, 0)
			if _, _, ok := x.ed.MarkedRange(); ok {
				fail("ime: still composing after the end")
			}
			if agentTxt != "" && !tainted && !strings.Contains(x.text(), agentTxt) {
				fail("ime: the composition swallowed the agent's text %q", agentTxt)
			}
			if exact && !tainted {
				model = modelReplace(model, sp, func(int) string { return final })
				am.touch(sp)
				am.edit(sp, func(int) string { return final })
			} else {
				model = x.text()
				am.take(x.ed)
			}
			// A composition is one undo group. One that ends with the text it
			// began with is skipped by undo (the history's rule), but it
			// still empties the redo stack.
			humanDid(before)
			redoStack = nil
			if cancel {
				undoStack, redoStack = nil, nil
			}
		case k < 62:
			log("undo")
			res := x.doArgs("edit.undo", Args{})
			if !withAgent && len(undoStack) > 0 {
				undid = true
				redoStack = append(redoStack, modelState{model, am.clone()})
				st := undoStack[len(undoStack)-1]
				model, undoStack = st.text, undoStack[:len(undoStack)-1]
				am.restore(st.auto, heads())
				am.undone = true
			} else if !withAgent && x.text() != model {
				fail("undo with nothing to undo changed the text")
			} else {
				if res != Done && x.text() != model {
					fail("a failed undo changed the text")
				}
				if res == Done { // undo then redo is a round trip
					un := x.text()
					if x.doArgs("edit.redo", Args{}) == Done {
						if x.text() != model {
							fail("undo then redo is not a round trip:\n got  %q\n want %q", x.text(), model)
						}
						if x.doArgs("edit.undo", Args{}) != Done || x.text() != un {
							fail("undo, redo, undo: the second undo differs from the first")
						}
					}
				}
				am.undone = am.undone || x.text() != model
				model, exact = x.text(), false
				am.take(x.ed)
			}
		case k < 66:
			log("redo")
			x.do("edit.redo")
			if !withAgent && len(redoStack) > 0 {
				undid = true
				undoStack = append(undoStack, modelState{model, am.clone()})
				st := redoStack[len(redoStack)-1]
				model, redoStack = st.text, redoStack[:len(redoStack)-1]
				am.restore(st.auto, heads())
				am.undone = true
			} else if !withAgent && x.text() != model {
				fail("redo with nothing to redo changed the text")
			} else {
				am.undone = am.undone || x.text() != model
				model, exact = x.text(), false
				am.take(x.ed)
			}
		case k < 74 && withAgent:
			from := randOff()
			to := from
			if r.Intn(3) == 0 {
				to = min(len(model), from+r.Intn(10))
				for to < len(model) && !utf8.RuneStart(model[to]) {
					to++
				}
			}
			txt := []string{"́", "\n", "⟦A⟧", "‍", "🇳", "\r", "ag\n"}[r.Intn(7)]
			log("agent %d..%d -> %q", from, to, txt)
			res, err := x.ed.AgentReplace(from, to, txt)
			if err != nil {
				fail("agent edit: %v", err)
			}
			if (len(res.Conflicts) > 0 || res.Applied.IsEmpty()) && x.text() != model {
				fail("a refused agent edit changed the text")
			}
			if len(res.Conflicts) == 0 {
				am.editCS(res.Applied)
			}
			model, exact = x.text(), false
		case k < 77 && withAgent:
			log("undo agent turn")
			had := len(x.ed.agent.turns)
			x.do("agent.undoTurn")
			if len(x.ed.agent.turns) == had && x.text() != model {
				fail("a refused undo of an agent turn changed the text: %s", x.ed.Message())
			}
			model, exact = x.text(), false
			am.take(x.ed)
		case k < 90:
			name := "cursor." + motions[r.Intn(len(motions))]
			switch r.Intn(6) {
			case 0, 1:
				name = "select." + name[len("cursor."):]
			case 2:
				name = []string{"select.addCursorBelow", "select.addCursorAbove", "select.addNextOccurrence",
					"select.collapse", "select.word", "select.line", "select.all"}[r.Intn(7)]
			}
			log("%s at %s", name, x.sel())
			x.doArgs(name, Args{Count: 1 + r.Intn(3)})
			if r1Tolerate && strings.HasSuffix(name, ".lineStart") { // TestReview1LineStartInsideCluster
				x.ed.snapSelection(false)
			}
		case k < 95:
			p := port.Point{X: r.Float32() * testW, Y: r.Float32() * (testH - statusH)}
			m := []port.Mods{0, port.ModAlt, port.ModShift}[r.Intn(3)]
			clicks := 1 + r.Intn(3)
			log("press %v x%d mods %d", p, clicks, m)
			x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: clicks, Mods: m})
			leaveNow()
			if r.Intn(2) == 0 {
				x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: r.Float32() * testW, Y: r.Float32()*testH*1.4 - 50}})
				leaveNow()
			}
			x.release()
		case k < 97:
			d := (r.Float32() - 0.4) * 400
			log("scroll %v", d)
			x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: d, X: (r.Float32() - 0.5) * 100}})
		default:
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
			log("set selection %s", x.sel())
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
		set := x.ed.Selections()
		if set.MainIndex() < 0 || set.MainIndex() >= len(set.Ranges()) {
			fail("main index %d of %d", set.MainIndex(), len(set.Ranges()))
		}
		for _, rg := range set.Ranges() {
			for _, off := range []int{rg.Anchor, rg.Head} {
				if off < 0 || off > len(got) {
					fail("selection end %d outside [0, %d]", off, len(got))
				}
				if !b[off] {
					fail("selection end %d is inside a grapheme cluster (%q | %q)", off, got[max(0, off-8):off], got[off:min(len(got), off+8)])
				}
			}
			if rg.From() < prevTo || (rg.From() == prevTo && rg.Empty()) {
				fail("selections overlap or are unsorted: %s", x.sel())
			}
			prevTo = rg.To()
		}
		if x.ed.markS != x.ed.markE {
			fail("a marked range %d..%d is left open", x.ed.markS, x.ed.markE)
		}
		c := x.frame()
		if len(c.glyphs) == 0 {
			fail("nothing painted")
		}
		// scroll anchor: on a line start, dy within the line, not past the end
		e := x.ed
		if !e.anchor.ok {
			fail("no scroll anchor after a frame")
		}
		if l := e.anchorLine(); e.anchorOff != e.text.LineStart(l) {
			fail("scroll anchor %d is not at a line start", e.anchorOff)
		}
		if e.anchor.dy < 0 || e.anchor.dy >= e.lineH {
			fail("scroll anchor dy %v outside [0, %v)", e.anchor.dy, e.lineH)
		}
		if mk, ok := e.snap.Marker(e.anchor.id); !ok || mk.Start != e.anchorOff {
			fail("scroll anchor marker and offset disagree")
		}
		if n := e.snap.Markers().Len(); n > 1 {
			fail("%d markers in the buffer: scroll anchors leak", n)
		}
		// the main caret is on screen after a command (every op but scroll reveals it)
		for k, v := range e.lines {
			if k >= e.text.LineCount() || v != e.text.Line(k).String() {
				fail("cached text of line %d is stale: %q", k, v)
			}
		}
		// Modified must never say "clean" for a text that differs from the
		// one loaded, and after an undo or redo back to it must say clean.
		mod := x.doc.Modified()
		if !mod && got != start {
			fail("Modified() is false but the text differs from the saved one")
		}
		if undid && got == start && mod {
			fail("Modified() is true after undoing back to the saved text")
		}
		x.ed.StatusText()
	}
}
