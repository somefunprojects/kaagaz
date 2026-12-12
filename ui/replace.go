package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// ---------------------------------------------------------------- replace in the file
//
// DECISIONS, "Replace". The replace key opens find with a second line, the
// replacement (or adds it to the open find): find's matches, find's case
// rule (no regex, no whole word: find has neither). Enter in it replaces
// the current match and selects the next; a match not yet selected is
// selected first, so nothing changes that the person has not been shown.
// cmd-alt-enter or a click on "replace all" replaces every match as one
// undo group per file. Every edit goes through the file's editor as the
// person's (view.Editor.Replace): refused where typing would be, with the
// same words; found again when the text changed since it was found.

// replaceNotHere is the replace key's answer in the review pane.
const replaceNotHere = "Replace in file: file and results tabs only"

// replaceAllWords is the replace line's clickable words ("all" when narrow).
const replaceAllWords = "replace all"

// replaceTries is how often a replace finds again when the text keeps
// changing under it (an agent's edits) before it says so.
const replaceTries = 5

// query is the find line's text; replText the replace line's ("" in find).
func (in *input) query() string { return in.findLine().Text() }
func (in *input) findLine() *view.Editor {
	if in.onRepl {
		return in.other
	}
	return in.ed
}
func (in *input) replLine() *view.Editor {
	if in.onRepl {
		return in.ed
	}
	return in.other
}
func (in *input) replText() string {
	if !in.repl {
		return ""
	}
	return in.replLine().Text()
}

// closeOther closes the line without the keys, if any.
func (in *input) closeOther() {
	if in.other != nil {
		in.other.Close()
		in.otherDoc.Close()
		in.other, in.otherDoc = nil, nil
	}
}

// openReplace is the replace key: find's box with the replace line, the
// keys in it if the find line has text, else in the find line. The review
// pane says why not.
func (w *Workspace) openReplace(h port.Host) bool {
	if w.findInReview() {
		w.say("%s", replaceNotHere) // the review is read, not edited, from find
		return false
	}
	if w.inp == nil || w.inp.kind != inputFind {
		if pane, _ := w.findPane(); pane == paneNone {
			w.say("%s", replaceNotHere)
			return false
		}
		if !w.openFind(h, false) {
			return false
		}
	}
	in := w.inp
	if !in.repl {
		in.otherDoc, in.other = w.boxEditor(w.lastRepl)
		in.repl = true
	}
	if want := in.query() != ""; want != in.onRepl {
		w.replaceSwap(h)
	}
	in.ed.SelectRange(paneHost{h}, 0, len(in.ed.Text()))
	w.syncFocus(h)
	return true
}

// replaceSwap gives the keys to the other line of the box.
func (w *Workspace) replaceSwap(h port.Host) {
	in := w.inp
	if in.ed.Focused() {
		in.ed.Event(paneHost{h}, port.FocusEvent{Focused: false})
	}
	in.ed, in.other = in.other, in.ed
	in.doc, in.otherDoc = in.otherDoc, in.doc
	in.onRepl = !in.onRepl
	w.lay.inputText, w.lay.inputOther = w.lay.inputOther, w.lay.inputText
	w.syncFocus(h)
}

// replaceKey is a stroke in the box with the replace line: tab moves
// between the lines; in the replace line enter replaces one and
// cmd-alt-enter all, from either line (VS Code's; JetBrains has no key for it).
func (w *Workspace) replaceKey(h port.Host, s port.Stroke) bool {
	in := w.inp
	switch {
	case s.Key == port.KeyTab && s.Mods&^port.ModShift == 0:
		w.replaceSwap(h)
	case s.Key == port.KeyEnter && s.Mods == port.ModCmd|port.ModAlt: // from either line, as VS Code
		if in.kind == inputSearch {
			w.replaceFilesApply(h)
		} else {
			w.replaceAll(h)
		}
	case !in.onRepl:
		return false
	case s.Key == port.KeyEnter && s.Mods&^port.ModShift == 0:
		if in.kind == inputSearch {
			w.replaceFilesEnter(h)
		} else {
			w.replaceOne(h)
		}
	default:
		return false
	}
	return true
}

// replacePress is a press in the box: on "replace all" it replaces all;
// on the line without the keys it gives that line the keys, and the press
// goes on to it. It reports whether the press is done.
func (w *Workspace) replacePress(h port.Host, e port.PointerEvent) bool {
	box := w.inp
	if box == nil || !box.repl || e.Kind != port.PointerPress {
		return false
	}
	switch {
	case in(w.lay.inputAll, e.Pos):
		if e.Clicks <= 1 {
			if !box.onRepl {
				w.replaceSwap(h)
			}
			if box.kind == inputSearch {
				w.replaceFilesApply(h)
			} else {
				w.replaceAll(h)
			}
		}
		return true
	case in(w.lay.inputOther, e.Pos):
		w.replaceSwap(h)
	}
	return false
}

// replaceWhy is why the replacement cannot be used, or "".
func (w *Workspace) replaceWhy(q, r string) string {
	switch {
	case strings.ContainsAny(q, "\r\n"):
		return "Find: no line breaks"
	case strings.ContainsAny(r, "\r\n"):
		return "Replace: no line breaks"
	}
	return ""
}

// replaceTarget is the editor a replace in part p goes through and why
// not ("" and nil: a folded excerpt, which shows none of its text).
func (w *Workspace) replaceTarget(in *input, p findPart) (*view.Editor, string) {
	if ro := p.doc.ReadOnlyReason(); ro != "" {
		return nil, ro
	}
	if in.pane == paneLeft {
		return in.tab.ed, ""
	}
	if p.ti != nil && p.ti.Locked != "" {
		return nil, p.ti.Locked
	}
	return in.mb.list.EditorOf(p.id), ""
}

// replaceOne is enter in the replace line: the current match, if the
// latest frame painted its line as it is (view.Editor.SeenAsIs), is
// replaced and the next one selected (the first after the replacement: a
// replacement that holds the query is not replaced again until find comes
// round); else the current match is selected and shown, and the next
// enter replaces it. A folded excerpt's match is shown first (it opens).
func (w *Workspace) replaceOne(h port.Host) {
	in := w.inp
	f, r := in.find, in.replText()
	w.lastRepl = r
	for range replaceTries {
		w.findSync(h)
		if f.cur < 0 {
			return
		}
		if why := w.replaceWhy(f.query, r); why != "" {
			w.say("%s", why)
			return
		}
		m := f.ms[f.cur]
		p := f.parts[m.part]
		ed, why := w.replaceTarget(in, p)
		if ed == nil && why != "" {
			w.say("%s", why)
			return
		}
		base := p.snap.Rev()
		var res view.Replaced
		if ed != nil {
			res = ed.Replace(paneHost{h}, base, []change.Replace{{Start: m.a, End: m.b, Text: r}}, view.ReplaceOpts{Shown: in.pane == paneRight, CaretAfter: true, Seen: true})
		}
		if ed == nil || res.Unseen {
			f.wrapped, f.note, f.wasOn = "", "", false
			w.selectMatch(h, in, f, f.cur) // shown first: the next enter replaces it
			return
		}
		if res.Stale {
			continue // found again, then what is there now
		}
		if res.Why != "" {
			w.say("%s", res.Why)
			return
		}
		end := m.a + len(r)
		st := stamp{rev: base, a: m.b, b: m.b}
		if a, _, ok := st.at(p.doc.Buf.Snapshot()); ok {
			end = a
		}
		w.findSync(h)
		at := min(m.part, len(f.parts))
		for i, q := range f.parts {
			if q.id == p.id && q.doc == p.doc {
				at = i
			}
		}
		f.wrapped, f.note, f.wasOn = "", "", false // the current is the one chosen here
		if f.cur = f.after(at, end); f.cur >= 0 {
			if n := f.ms[f.cur]; n.part < at || n.part == at && n.a < end {
				f.wrapped = "wrapped to top"
			}
			w.selectMatch(h, in, f, f.cur)
		}
		return
	}
	w.say("File changed during replace — try again")
}

// replaceAll replaces every match find has now, file by file: one undo
// group per file. In a multibuffer only what its excerpts show (a folded
// excerpt's matches are left, and said). The box says how many.
func (w *Workspace) replaceAll(h port.Host) {
	in := w.inp
	f, r := in.find, in.replText()
	w.lastRepl = r
	w.findSync(h)
	if len(f.ms) == 0 {
		return
	}
	if why := w.replaceWhy(f.query, r); why != "" {
		w.say("%s", why)
		return
	}
	var docs []*view.Document // in the order find has them
	for _, m := range f.ms {
		if d := f.parts[m.part].doc; len(docs) == 0 || docs[len(docs)-1] != d {
			docs = append(docs, d)
		}
	}
	n, files := 0, 0
	var whys []string
	done := map[*view.Document]bool{}
	for _, d := range docs {
		if done[d] {
			continue
		}
		done[d] = true
		k, why := w.replaceDoc(h, in, d, r)
		if k > 0 {
			n, files = n+k, files+1
		}
		if why != "" {
			whys = append(whys, why)
		}
	}
	w.findSync(h)
	folded := 0
	if in.pane == paneRight {
		for _, m := range f.ms {
			if p := f.parts[m.part]; in.mb.list.EditorOf(p.id) == nil && p.doc.ReadOnlyReason() == "" && (p.ti == nil || p.ti.Locked == "") {
				folded++
			}
		}
	}
	f.wrapped = ""
	f.note = fmt.Sprintf("replaced %d", n)
	if in.pane == paneRight {
		f.note = fmt.Sprintf("replaced %d in %s", n, plural(files, "file"))
	}
	if folded > 0 {
		whys = append(whys, fmt.Sprintf("%d in folded excerpts skipped — unfold to replace", folded))
	}
	if len(whys) > 0 {
		w.say("%s", strings.Join(whys, "; "))
	}
}

// replaceDoc replaces find's matches in document d as one undo group,
// finding again while the text changed since: how many, and why some were
// not.
func (w *Workspace) replaceDoc(h port.Host, in *input, d *view.Document, r string) (int, string) {
	f := in.find
	for range replaceTries {
		w.findSync(h)
		var ed *view.Editor
		var edits []change.Replace
		var base buffer.Rev
		why := ""
		mixed := false
		for _, m := range f.ms {
			p := f.parts[m.part]
			if p.doc != d {
				continue
			}
			e, no := w.replaceTarget(in, p)
			if e == nil {
				why = cmpOr(why, no)
				continue
			}
			if ed == nil {
				ed, base = e, p.snap.Rev()
			}
			mixed = mixed || p.snap.Rev() != base
			edits = append(edits, change.Replace{Start: m.a, End: m.b, Text: r})
		}
		slices.SortFunc(edits, func(a, b change.Replace) int { return a.Start - b.Start })
		kept := edits[:0] // two excerpts showing the same lines: once
		for _, e := range edits {
			if len(kept) == 0 || e.Start >= kept[len(kept)-1].End {
				kept = append(kept, e)
			}
		}
		edits = kept
		if len(edits) == 0 {
			return 0, why
		}
		if mixed {
			continue // its excerpts were found at different revisions
		}
		res := ed.Replace(paneHost{h}, base, edits, view.ReplaceOpts{Shown: in.pane == paneRight})
		if res.Stale {
			continue
		}
		if res.Why != "" {
			return 0, res.Why
		}
		return len(edits), why
	}
	return 0, d.Path + ": file changed during replace — retry"
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
