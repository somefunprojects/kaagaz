package ui

import (
	"fmt"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// ---------------------------------------------------------------- the close modal: drawing and input (R95)
//
// The close modal (closemodal.go: OpenCloseModal, its requests, the one
// save and discard) as the person sees and answers it. It names the
// documents not clean now (one or two by name, more counted by state,
// read from each document's close state at every frame: agent edits and
// disk events show, and never answer it), and why a Save all left a file.
//
// Keys: enter and cmd-S Save all, cmd-D Discard all (macOS's save-panel
// key; cmd is ctrl off macOS), esc Cancel. The buttons answer by a click,
// pressed and let go on the button. Until answered it takes every input:
// keys, typed text, the input method, a paste, scroll, presses, commands
// (Run). Only a focus change passes. Nothing behind it is touched when it
// opens, so Cancel leaves the keys where they were. A key that was down
// when it opened never answers it: it must be let go, or another key
// pressed, first (heldKeyEvent, modalHeld).

var modalButtons = [3]string{"Save all", "Discard all", "Cancel"}

// modalHold is what of the held-key record the modal reads (embedded in
// the workspace; heldKeyEvent keeps it).
type modalHold struct {
	keyDown   bool // the last key pressed (heldKey) is not let go
	modalHeld bool // that key was down when the modal opened
	// quitWanted: the modal's answer asked the program to quit; the frame's
	// close step makes the check and quits (closeStep).
	quitWanted bool
	// quitDrops: that answer was Discard all (Outcome.Drops): the quit's
	// check counts these as no obstacle at the revision the person saw,
	// whatever runs on them (R97), and drops them once the gate shut
	quitDrops []Drop
}

// modalEvent takes every event while the modal is up, but a focus change.
func (w *Workspace) modalEvent(h port.Host, e port.Event) bool {
	switch e := e.(type) {
	case port.FocusEvent:
		return false
	case port.Stroke:
		w.modalKey(h, e)
	case port.PointerEvent:
		w.modalPointer(h, e)
	case port.PasteEvent:
		if w.pasteAsk != nil {
			w.pasteAsk = pasteDone // the answer to a request, dropped: a later paste is not taken for it
		}
	}
	return true
}

// modalKey: enter and cmd-S save all, cmd-D discards all, esc cancels.
// Nothing else acts, zoom included.
func (w *Workspace) modalKey(h port.Host, s port.Stroke) {
	w.modalHeld = w.keyDown // an answering key, held, does not answer again (a Save all that left files)
	switch {
	case s.Key == port.KeyEnter && s.Mods == 0,
		s.Key == port.KeyRune && s.Mods == port.ModCmd && (s.Rune == 'S' || s.Rune == 's'):
		w.chooseClose(ChooseSaveAll)
	case s.Key == port.KeyRune && s.Mods == port.ModCmd && (s.Rune == 'D' || s.Rune == 'd'):
		w.chooseClose(ChooseDiscardAll)
	case s.Key == port.KeyEscape && s.Mods == 0:
		w.chooseClose(ChooseCancel)
	}
}

// modalPointer: a button is pressed and let go on it, the primary button,
// one click. Every other press, drag and release is taken and does nothing.
func (w *Workspace) modalPointer(h port.Host, e port.PointerEvent) {
	m := w.modal
	at := -1
	for i, r := range m.btn {
		if in(r, e.Pos) {
			at = i
		}
	}
	before := m.down
	switch e.Kind {
	case port.PointerPress:
		w.enterHeld, w.keyDown, w.modalHeld = false, false, false // a press ends a hold, as everywhere (frame.go)
		m.down = -1
		if e.Button == port.ButtonPrimary && e.Clicks <= 1 {
			m.down = at
		}
	case port.PointerDrag:
		if at != m.down {
			m.down = -1
		}
	case port.PointerRelease:
		if a := m.down; a >= 0 && a == at {
			m.down = -1
			w.chooseClose([3]CloseChoice{ChooseSaveAll, ChooseDiscardAll, ChooseCancel}[a])
		} else {
			m.down = -1
		}
	}
	if m.down != before {
		h.Invalidate()
	}
}

// modalLines is what the modal says: its title, then a line per file not
// clean now (one or two by name, more counted by state), then why each
// file a Save all left is not saved.
func (w *Workspace) modalLines() (title string, lines, whys []string) {
	m := w.modal
	switch m.why {
	case CloseTab:
		title = "Save changes before closing?"
	case CloseHostSleep:
		title = "Save changes before sleeping?"
	default:
		title = "Save changes before quitting?"
	}
	type row struct{ name, state string }
	var rows []row
	waiting := true // every row is a save under way (R97): the modal waits for it
	for _, d := range m.docs {
		if st := closeWords(d); st != "" {
			rows = append(rows, row{display.SafeLine(shortPath(w.docName(d))), st})
			waiting = waiting && st == "saving"
		}
	}
	var holds []string
	if m.why != CloseTab {
		holds = w.gate.Holding() // a multi-file apply under way: the close waits for it (R98)
	}
	switch {
	case m.busy:
		title = "Saving…"
	case waiting && len(m.left) == 0 && len(rows) == 1:
		title = "Saving " + rows[0].name + "…"
	case waiting && len(m.left) == 0 && len(rows) > 1:
		title = fmt.Sprintf("Saving %d files…", len(rows))
	case waiting && len(m.left) == 0 && len(holds) > 0:
		title = "Waiting…"
	}
	if len(rows) <= 2 {
		for _, r := range rows {
			lines = append(lines, r.name+": "+r.state)
		}
	} else {
		var order []string
		count := map[string]int{}
		for _, r := range rows {
			if count[r.state] == 0 {
				order = append(order, r.state)
			}
			count[r.state]++
		}
		var parts []string
		for _, st := range order {
			parts = append(parts, fmt.Sprintf("%d %s", count[st], st))
		}
		lines = []string{fmt.Sprintf("%d files: %s", len(rows), strings.Join(parts, ", "))}
	}
	for _, h := range holds {
		lines = append(lines, display.SafeLine(h)+"…")
	}
	verb := " not saved: "
	named := map[string]bool{}
	for _, r := range m.left {
		why := r.Why
		if why == "" {
			why = r.Outcome.String()
		}
		named[r.Path] = true
		whys = append(whys, display.SafeLine(shortPath(r.Path))+verb+display.SafeLine(why))
	}
	// A save the person asked for that failed while the modal was up (or
	// before it): the file is unsaved, and why is said here (R97), not in
	// a log line.
	for _, d := range m.docs {
		if why := d.SaveFailure(); why != "" && closeWords(d) != "" {
			if name := w.docName(d); !named[name] {
				named[name] = true
				whys = append(whys, display.SafeLine(shortPath(name))+" not saved: "+display.SafeLine(why))
			}
		}
	}
	return title, lines, whys
}

// closeWords is a document's close state in words, "" when clean.
func closeWords(d *view.Document) string {
	cs := d.CloseState()
	switch {
	case cs.DiskConflict:
		if _, why := d.Status(); why == "deleted" || strings.Contains(why, "deleted") {
			return "deleted on disk"
		}
		return "changed on disk"
	case cs.Writing && cs.Kept != view.KeptDiscarded:
		return "saving" // a save of the text as it is now runs, or is asked behind what runs (R97)
	case cs.Kept == view.KeptInDoubt:
		return "save unconfirmed"
	case cs.Kept == view.KeptUnsaved:
		return "unsaved"
	case cs.Kept == view.KeptDiscarded:
		if cs.Flight != view.FlightNone {
			return "discarding"
		}
		return ""
	case cs.Flight == view.FlightSave:
		return "saving"
	case cs.Flight != view.FlightNone:
		return "loading from disk"
	}
	return ""
}

// ModalText is everything the modal says, one line each, "" with none
// (tests, the rig).
func (w *Workspace) ModalText() string {
	if w.modal == nil {
		return ""
	}
	t, lines, whys := w.modalLines()
	return strings.Join(append(append([]string{t}, lines...), whys...), "\n")
}

// ModalButton is the middle of button i (Save all, Discard all, Cancel)
// as the last frame painted it (tests, the rig).
func (w *Workspace) ModalButton(i int) (port.Point, bool) {
	if w.modal == nil || i < 0 || i >= len(w.modal.btn) {
		return port.Point{}, false
	}
	r := w.modal.btn[i]
	return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}, r.Dx() > 0
}

// paintModal paints the modal centred over the window: a box with the
// title, the files, why each is still named, the keys, and the buttons in
// a row, or one under another where the row does not fit (320 px).
func (w *Workspace) paintModal(c port.Canvas) {
	m := w.modal
	if m == nil || w.shaper == nil {
		return
	}
	m.btn = [3]port.Rect{}
	th, sp := &w.th, &w.th.Space
	title, lines, whys := w.modalLines()
	keys := "enter save all · " + KeyString(port.Stroke{Key: port.KeyRune, Rune: 'D', Mods: port.ModCmd}) + " discard all · esc cancel"
	row := sp.NoticeRow
	margin := sp.Unit * 2
	wide := min(w.size.X-2*margin, 36*sp.Side)
	inner := wide - 2*sp.Pad
	bw := float32(0)
	for _, b := range modalButtons {
		bw = max(bw, w.width(b)+2*sp.Pad)
	}
	stack := 3*bw+2*sp.Gap > inner
	btnRows := 1
	if stack {
		btnRows = 3
	}
	n := 2 + len(lines) + len(whys) // the title and the keys
	tall := float32(n)*row + 2*sp.Pad
	tall += float32(btnRows)*(row+sp.Unit*2) + float32(btnRows-1)*sp.Unit + sp.Pad
	tall = min(tall, w.size.Y-2*margin)
	x, y := (w.size.X-wide)/2, max(margin, (w.size.Y-tall)/3)
	box := port.R(x, y, x+wide, y+tall)
	line := sp.Divider
	c.Fill(box, th.ControlBorder)
	c.Fill(port.R(box.Min.X+line, box.Min.Y+line, box.Max.X-line, box.Max.Y-line), th.Floating)
	c.PushClip(box)
	defer c.Pop()
	tx, ty := box.Min.X+sp.Pad, box.Min.Y+sp.Pad
	put := func(s string, col port.Color) {
		w.label(c, s, tx, ty, row, inner, col)
		ty += row
	}
	put(title, th.Text)
	for _, l := range lines {
		put(l, th.Text)
	}
	for _, l := range whys {
		put(l, th.NeedsYou)
	}
	put(keys, th.Secondary)
	ty += sp.Pad
	bh := row + sp.Unit*2
	for i, b := range modalButtons {
		var r port.Rect
		if stack {
			r = port.R(tx, ty, tx+inner, ty+bh)
			ty += bh + sp.Unit
		} else {
			right := box.Max.X - sp.Pad - float32(3-i)*bw - float32(2-i)*sp.Gap
			r = port.R(right, ty, right+bw, ty+bh)
		}
		if r.Max.Y > box.Max.Y {
			continue // too short a window: the keys still answer
		}
		w.modal.btn[i] = r
		c.Fill(r, th.ControlBorder)
		fill := th.Floating
		if m.down == i {
			fill = th.Hairline
		}
		c.Fill(port.R(r.Min.X+line, r.Min.Y+line, r.Max.X-line, r.Max.Y-line), fill)
		col := th.Text
		if i == 0 {
			col = th.You // the default answer (enter)
		}
		lw := min(w.width(b), r.Dx()-2*sp.Unit)
		w.label(c, b, r.Min.X+(r.Dx()-lw)/2, r.Min.Y, r.Dy(), lw, col)
	}
}
