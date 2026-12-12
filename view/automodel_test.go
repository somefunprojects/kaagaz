package view

import (
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/text/change"
)

// autoModel is the random tests' model of enter's blanks (DECISIONS E5a),
// written from the rule, not from autoindent.go: a line enter left holding
// only its blanks, the caret at their end, is the editor's; any edit that
// touches it makes it the person's (dropped); a caret leaving it takes the
// blanks out; enter on it leaves it empty. Offsets are of the model text.
type autoModel struct {
	ls []mAuto
	// undone: the person's last step in the history was an undo or redo,
	// so no group is open and a removal is an undo step of its own.
	undone bool
	// serial numbers the person's undo steps as they are made; top is the
	// newest one's. A removal joins the step that made its blanks only
	// while that step is the newest and open, else it is a step of its own.
	serial, top int
	gone        []mAuto // what the last leave removed
}

type mAuto struct {
	at   int
	ws   string
	step int // the serial of the enter's step; 0: not known (an undo brought it back)
}

// pushed is called for each new undo step of the person's.
func (m *autoModel) pushed() {
	m.serial++
	m.top, m.undone = m.serial, false
}

// joins reports whether removing the markers gone (of m.ls before leave)
// joins the open step.
func (m *autoModel) joins(gone []mAuto) bool {
	if m.undone {
		return false
	}
	for _, a := range gone {
		if a.step == 0 || a.step != m.top {
			return false
		}
	}
	return true
}

func (m *autoModel) clone() []mAuto { return slices.Clone(m.ls) }

// edit follows replacements of the model text (sorted, disjoint).
func (m *autoModel) edit(sp []modelSel, text func(i int) string) {
	sp = slices.Clone(sp)
	prev := 0
	for i, s := range sp { // cut as modelReplace cuts them
		sp[i].from = max(s.from, prev)
		sp[i].to = max(s.to, sp[i].from)
		prev = sp[i].to
	}
	var out []mAuto
	for _, a := range m.ls {
		end, shift, touched := a.at+len(a.ws), 0, false
		for i, s := range sp {
			if s.from == s.to && text(i) == "" {
				continue // replaces nothing with nothing: no edit
			}
			if s.from <= end && s.to >= a.at {
				touched = true
				break
			}
			if s.to < a.at {
				shift += len(text(i)) - (s.to - s.from)
			}
		}
		if !touched {
			out = append(out, mAuto{a.at + shift, a.ws, a.step})
		}
	}
	m.ls = out
}

// touch drops the markers spans touch, empty ones too (a composition
// that typed there and ended with nothing): typed, so the person's.
func (m *autoModel) touch(sp []modelSel) {
	m.ls = slices.DeleteFunc(m.ls, func(a mAuto) bool {
		return slices.ContainsFunc(sp, func(s modelSel) bool { return s.from <= a.at+len(a.ws) && s.to >= a.at })
	})
}

// editCS is edit for a change set (another writer's).
func (m *autoModel) editCS(cs change.Set) {
	eds := cs.Edits()
	sp := make([]modelSel, len(eds))
	for i, ed := range eds {
		sp[i] = modelSel{ed.Start, ed.End}
	}
	m.edit(sp, func(i int) string { return eds[i].Text })
}

// enterSpans is where enter replaces (out, modelEnter's for the spans
// orig): from the line's start on a line of enter's blanks, which is left
// empty.
func (m *autoModel) enterSpans(orig, out []modelSel) []modelSel {
	out = slices.Clone(out)
	for i, s := range orig {
		for _, a := range m.ls {
			if s.from == s.to && s.from >= a.at && s.from <= a.at+len(a.ws) {
				out[i].from = a.at
			}
		}
	}
	return out
}

// modelState is the model's text and markers, for its undo stacks.
type modelState struct {
	text string
	auto []mAuto
}

// mark adds a marker for every head (after an enter) that ends a line of
// blanks only.
func (m *autoModel) mark(text string, heads []int, step int) {
	for _, h := range heads {
		ls := strings.LastIndexByte(text[:h], '\n') + 1
		le := len(text)
		if k := strings.IndexByte(text[h:], '\n'); k >= 0 {
			le = h + k
			if k > 0 && text[le-1] == '\r' {
				le--
			}
		}
		ws := text[ls:h]
		if h != le || strings.HasSuffix(ws, "\r") || ws == "" || strings.Trim(ws, " \t") != "" {
			continue
		}
		if !slices.ContainsFunc(m.ls, func(a mAuto) bool { return a.at == ls }) {
			m.ls = append(m.ls, mAuto{ls, ws, step})
		}
	}
	slices.SortFunc(m.ls, func(a, b mAuto) int { return a.at - b.at })
}

func headOn(heads []int, a mAuto) bool {
	return slices.ContainsFunc(heads, func(h int) bool { return h >= a.at && h <= a.at+len(a.ws) })
}

// leave takes out the blanks of every marker no head is on. The heads are
// read after the editor did its part, so they are in the coordinates of the
// text without the blanks it took out: a removal is consistent when the
// heads, carried back through it, are on exactly the markers it keeps. A
// head at the start of the line after a removed one could have been at the
// end of that line before: then two removals are consistent, and the one
// whose text is got (the editor's) is taken, else the first.
func (m *autoModel) leave(text string, heads []int, got string) string {
	n := len(m.ls)
	m.gone = nil
	if n == 0 {
		return text
	}
	var outs []string
	var keeps, gones [][]mAuto
	for mask := 0; mask < 1<<min(n, 10); mask++ {
		pre := make([]int, len(heads))
		for i, h := range heads {
			pre[i] = h
			for k, a := range m.ls {
				if mask&(1<<k) != 0 && a.at < pre[i] { // ascending: pre[i] is carried back over the ones before
					pre[i] += len(a.ws)
				}
			}
		}
		ok := true
		var keep, goneOnes []mAuto
		var del []modelSel
		for k, a := range m.ls {
			gone := mask&(1<<k) != 0
			ok = ok && gone != headOn(pre, a)
			if gone {
				goneOnes = append(goneOnes, a)
				del = append(del, modelSel{a.at, a.at + len(a.ws)})
			} else {
				keep = append(keep, a)
			}
		}
		if !ok {
			continue
		}
		mm := autoModel{ls: keep}
		mm.edit(del, func(int) string { return "" })
		outs = append(outs, modelReplace(text, del, func(int) string { return "" }))
		keeps = append(keeps, mm.ls)
		gones = append(gones, goneOnes)
	}
	if len(outs) == 0 {
		return text + "\x00no consistent removal"
	}
	pick := slices.Index(outs, got)
	if pick < 0 {
		pick = 0
	}
	m.gone = gones[pick]
	m.ls = keeps[pick]
	return outs[pick]
}

// restore is the markers an undo or redo brings back: those recorded with
// the text it returns to that a head is on.
func (m *autoModel) restore(rec []mAuto, heads []int) {
	m.ls = nil
	for _, a := range rec {
		if headOn(heads, a) {
			a.step = 0 // its step is not the open one any more
			m.ls = append(m.ls, a)
		}
	}
}

// take is for steps the model does not predict: the editor's markers, of
// the open step if the editor says their group is its newest.
func (m *autoModel) take(e *Editor) {
	m.ls = nil
	top := e.topGroup()
	for _, a := range e.auto {
		step := 0
		if a.group != 0 && a.group == top && !m.undone {
			step = m.top
		}
		m.ls = append(m.ls, mAuto{a.at, a.ws, step})
	}
}
