package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// ---------------------------------------------------------------- Go to symbol
//
// Two kinds of the input slot (find.go):
//   - inputSymbolFile (CmdSymbolFile): top-level Go declarations in the
//     focused file from ed.Outline(), filtered locally with smart-case
//     subsequence; Enter re-resolves against live ed.Outline() so an agent
//     edit while the picker is open never lands on a stale offset.
//   - inputSymbolWorkspace (CmdSymbolWorkspace): Go declarations across the
//     workspace from SetSymbols (index.Symbols locally, remote.OpIndexSymbols
//     over RPC), queried asynchronously off the UI goroutine; Enter refuses
//     open files with unsaved edits (R74) and jumps via w.jumpTo (R87).

const (
	inputSymbolFile      inputKind = 5
	inputSymbolWorkspace inputKind = 6
)

const symWSLimit = 200

// WorkspaceSymbol is one Go declaration returned by a workspace symbol query.
type WorkspaceSymbol struct {
	Name      string
	Kind      string // "func", "method", "type", "field", "const", "var"
	Container string // receiver or enclosing type
	Pkg       string
	Path      string // slash path relative to workspace root
	Line      int    // 1-based line number
	Col       int    // 1-based byte column
	Test      bool
}

// WorkspaceSymbols is the answer to a SymbolsFunc query.
type WorkspaceSymbols struct {
	Symbols   []WorkspaceSymbol
	Total     int
	Truncated bool
	Changed   bool
	Short     string   // workspace walk truncated (e.g. folder cap)
	Notes     []string // honest notes (changed, truncated frame, etc.)
}

// SymbolsFunc queries Go declarations across the workspace, off the UI goroutine.
type SymbolsFunc func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error)

// SetSymbols gives the window the workspace symbol service (lookup/serve or
// remote.Client); nil: none. Any goroutine.
func (w *Workspace) SetSymbols(fn SymbolsFunc) { w.symbolsFn.Store(&fn) }

// SetSymbols is Workspace.SetSymbols.
func (c *Control) SetSymbols(fn SymbolsFunc) { c.w.SetSymbols(fn) }

type symbolFileEntry struct {
	label string // display.SafeLine(OutlineEntry.Label)
	lower string
	nth   int // occurrence index of label in the file's outline
}

type symbolFile struct {
	all     []symbolFileEntry
	rev     buffer.Rev
	reading bool
	query   string
	rows    []symbolFileEntry
	sel     int
	top     int
	moved   bool // true once user navigated or typed
}

type symbolWS struct {
	query  string
	asked  bool
	seq    int
	cancel func()
	asking bool
	res    WorkspaceSymbols
	rows   []WorkspaceSymbol
	err    error
	sel    int
	top    int
}

const (
	symFileNotHere = "Go to symbol in file: open a Go file"
	symFileNotGo   = "Go to symbol in file: Go files only"
	symFileTooBig  = "Go to symbol in file: file too large"
	symFileEmpty   = "no Go declarations in this file"
	symWSNoService = "Go to symbol in workspace: no symbol index"
)

// openSymbolFile is CmdSymbolFile: opens the input slot over the file pane
// with the current Go file's top-level declarations, selecting the one at the
// caret. Works at any width (does not depend on the header crumb).
func (w *Workspace) openSymbolFile(h port.Host) bool {
	if w.inp != nil && w.inp.kind == inputSymbolFile {
		w.inp.ed.SelectRange(paneHost{h}, 0, len(w.inp.ed.Text()))
		return true
	}
	if w.keysUnder() != nil || w.cur == nil || w.cur.ed == nil {
		w.say("%s", symFileNotHere)
		return false
	}
	if p := w.target(); !w.HasFile() || (p != paneLeft || !w.focusIs(kindFile)) && (w.inp == nil || w.inp.pane != paneLeft) {
		w.say("%s", symFileNotHere)
		return false
	}
	ed := w.cur.ed
	if !view.IsGo(w.cur.doc.Path) {
		w.say("%s", symFileNotGo)
		return false
	}
	es, rev, at, ready, ok := ed.Outline()
	if !ok {
		w.say("%s", symFileTooBig)
		return false
	}
	if ready && len(es) == 0 {
		w.say("%s", symFileEmpty)
		return false
	}
	w.closeDrop(h)
	in := w.openInput(h, inputSymbolFile, paneLeft, "")
	sf := &symbolFile{rev: rev, reading: !ready}
	if ready {
		sf.all = buildSymbolFileEntries(es)
		sf.rows = sf.all
		if at >= 0 && at < len(sf.rows) {
			sf.sel = at
		}
	}
	in.symFile = sf
	w.syncFocus(h)
	return true
}

func buildSymbolFileEntries(es []view.OutlineEntry) []symbolFileEntry {
	out := make([]symbolFileEntry, len(es))
	nth := map[string]int{}
	for i, e := range es {
		lbl := display.SafeLine(e.Label)
		out[i] = symbolFileEntry{label: lbl, lower: strings.ToLower(lbl), nth: nth[lbl]}
		nth[lbl]++
	}
	return out
}

// symbolFileSync keeps an open file-symbol picker synced with both the
// input box text and live changes to ed.Outline() (background parse finishing
// or an agent editing the file).
func (w *Workspace) symbolFileSync(h port.Host) {
	in := w.inp
	if in == nil || in.symFile == nil || in.tab == nil || in.tab.ed == nil {
		return
	}
	sf := in.symFile
	es, rev, at, ready, ok := in.tab.ed.Outline()
	if !ok {
		w.closeInput(h, true)
		w.say("Outline unavailable: file is too large")
		return
	}
	if !ready {
		sf.reading = true
		sf.all, sf.rows = nil, nil
		sf.sel, sf.top = 0, 0
		return
	}
	q := in.ed.Text()
	dirty := q != sf.query
	if sf.reading || rev != sf.rev || sf.all == nil {
		sf.reading = false
		sf.rev = rev
		sf.all = buildSymbolFileEntries(es)
		dirty = true
	}
	if !dirty {
		return
	}
	var keep symbolFileEntry
	hasKeep := q == sf.query && sf.sel >= 0 && sf.sel < len(sf.rows)
	if hasKeep {
		keep = sf.rows[sf.sel]
	}
	if q != sf.query && q != "" {
		sf.moved = true
	}
	sf.query = q
	sf.rows = filterSymbolFile(sf.all, q)
	sf.sel = 0
	if q == "" && !sf.moved && at >= 0 && at < len(sf.rows) {
		sf.sel = at
	} else if hasKeep {
		for i, r := range sf.rows {
			if r.label == keep.label && r.nth == keep.nth {
				sf.sel = i
				break
			}
		}
	}
}

func filterSymbolFile(all []symbolFileEntry, q string) []symbolFileEntry {
	if q == "" {
		return all
	}
	fold := strings.IndexFunc(q, unicode.IsUpper) < 0
	if fold {
		q = strings.ToLower(q)
	}
	type scored struct {
		idx   int
		tier  int
		runs  int
		start int
	}
	var hits []scored
	for i, e := range all {
		s := e.label
		if fold {
			s = e.lower
		}
		var tier, runs, start int
		switch {
		case s == q:
			tier, runs, start = 0, 1, 0
		case strings.HasPrefix(s, q):
			tier, runs, start = 1, 1, 0
		case strings.Contains(s, q):
			tier, runs, start = 2, 1, strings.Index(s, q)
		default:
			r, st, ok := leftmost(s, q)
			if !ok {
				continue
			}
			tier, runs, start = 3, r, st
		}
		hits = append(hits, scored{idx: i, tier: tier, runs: runs, start: start})
	}
	slices.SortStableFunc(hits, func(a, b scored) int {
		if a.tier != b.tier {
			return a.tier - b.tier
		}
		if a.runs != b.runs {
			return a.runs - b.runs
		}
		if a.start != b.start {
			return a.start - b.start
		}
		if la, lb := len(all[a.idx].label), len(all[b.idx].label); la != lb {
			return la - lb
		}
		return a.idx - b.idx
	})
	out := make([]symbolFileEntry, len(hits))
	for i, hit := range hits {
		out[i] = all[hit.idx]
	}
	return out
}

// jumpSymbolFile re-resolves the chosen declaration against live ed.Outline()
// and jumps to its line start via w.jumpTo (R87), or refuses honestly if gone.
// It captures the row the person saw BEFORE re-reading ed.Outline(), so an
// agent edit that deleted or shifted rows never jumps to a different symbol.
func (w *Workspace) jumpSymbolFile(h port.Host, idx int) {
	in := w.inp
	if in == nil || in.symFile == nil {
		return
	}
	sf := in.symFile
	if sf.reading {
		w.symbolFileSync(h)
		if w.inp == nil || w.inp.symFile == nil {
			return
		}
		if w.inp.symFile.reading {
			w.say("Loading symbols — try again")
		} else {
			w.say("Symbols ready — press Enter to jump")
			h.Invalidate()
		}
		return
	}
	if idx < 0 || idx >= len(sf.rows) {
		return
	}
	row := sf.rows[idx]
	ed := in.tab.ed
	es, rev, _, ready, ok := ed.Outline()
	switch {
	case !ok:
		w.closeInput(h, true)
		w.say("Outline unavailable: file is too large")
		return
	case !ready:
		w.say("Loading symbols — try again")
		return
	}
	n := 0
	for _, e := range es {
		if display.SafeLine(e.Label) != row.label {
			continue
		}
		if n++; n <= row.nth {
			continue
		}
		w.closeInput(h, false)
		if m := ed.Selections(); len(m.Ranges()) > 1 || !m.Main().Empty() || m.Main().Head != e.Off {
			w.jumpTo(h, ed, e.Off, e.Off)
		} else {
			w.quietly(func() { w.jumpTo(h, ed, e.Off, e.Off) })
		}
		w.setFocus(h, paneLeft)
		return
	}
	w.say("%s is no longer in the file", row.label)
	sf.rev = rev - 1
	sf.all = nil
	w.symbolFileSync(h)
	h.Invalidate()
}

// openSymbolWorkspace is CmdSymbolWorkspace: opens the input slot to search
// Go declarations across the workspace asynchronously.
func (w *Workspace) openSymbolWorkspace(h port.Host) {
	if w.inp != nil && w.inp.kind == inputSymbolWorkspace {
		w.inp.ed.SelectRange(paneHost{h}, 0, len(w.inp.ed.Text()))
		return
	}
	p := w.symbolsFn.Load()
	if p == nil || *p == nil {
		w.say("%s", symWSNoService)
		return
	}
	w.closeDrop(h)
	pane := paneLeft
	if !visible(w.bodyOf(w.fileSide())) && visible(w.bodyOf(w.listSide())) {
		pane = paneRight
	}
	in := w.openInput(h, inputSymbolWorkspace, pane, w.lastSymWS)
	in.symWS = &symbolWS{}
	w.symbolWSSync()
	w.syncFocus(h)
}

// symbolWSSync dispatches a new async workspace symbol query when the input
// box's text changed (or on initial open).
func (w *Workspace) symbolWSSync() {
	in := w.inp
	if in == nil || in.symWS == nil {
		return
	}
	s := in.symWS
	q := in.ed.Text()
	if s.asked && q == s.query {
		return
	}
	s.asked = true
	s.query = q
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	p := w.symbolsFn.Load()
	if p == nil || *p == nil {
		s.asking = false
		s.rows = nil
		s.err = errors.New(symWSNoService)
		return
	}
	fn := *p
	s.seq++
	seq := s.seq
	s.asking = true
	s.err = nil
	ctx, cancel := context.WithCancel(w.life)
	s.cancel = cancel
	w.loader("workspace symbols", func() {
		defer cancel()
		res, err := fn(ctx, q, symWSLimit)
		w.post(func(h port.Host) {
			if w.inp != in || in.symWS == nil || in.symWS.seq != seq {
				return // stale response: closed, switched, or superseded by a newer query
			}
			in.symWS.asking = false
			in.symWS.cancel = nil
			if err != nil {
				in.symWS.err = err
				in.symWS.rows = nil
			} else {
				in.symWS.err = nil
				in.symWS.res = res
				in.symWS.rows = res.Symbols
				in.symWS.sel = 0
				in.symWS.top = 0
			}
			h.Invalidate()
		})
	})
}

// jumpSymbolWS opens sym.Path in the file side (R88) and jumps to sym.Line
// via w.jumpTo (R87), refusing open unsaved files (R74).
func (w *Workspace) jumpSymbolWS(h port.Host, sym WorkspaceSymbol) {
	safeName := display.SafeLine(sym.Path)
	abs := w.storePath(sym.Path)
	rel, err := w.rel(abs)
	if err != nil {
		w.say("Failed to open %s: %s", safeName, display.SafeLine(err.Error()))
		return
	}
	// R74: never silently jump by disk line number into an open unsaved file.
	if t := w.tabs[rel]; t != nil && t.doc.Modified() {
		w.say("%s has unsaved changes — save or use Go to symbol in file", safeName)
		return
	}
	w.closeInput(h, false)
	back, hasBack := w.here()
	wasOnSameFile := w.focusIs(kindFile) && w.cur != nil && w.cur.path == rel
	was := w.tabs[rel]
	line := sym.Line
	p := w.openThen(h, abs, func(h port.Host, t *tab, err error) {
		if err == nil && (was == nil || w.fileTab(was) == nil) && !t.doc.OnDisk() {
			if w.fileTab(t) == nil {
				w.letGo(t)
			} else if t != w.cur {
				w.closeTab(h, t.path)
			}
			err = errors.New("file no longer exists on disk")
		}
		if err != nil {
			w.say("Failed to open %s: %s", safeName, display.SafeLine(err.Error()))
			return
		}
		if t.doc.Modified() {
			w.say("%s has unsaved changes — save or use Go to symbol in file", safeName)
			return
		}
		text := t.ed.TextView().Text
		if !symbolLineMatches(rel, t, sym) {
			if was == nil {
				if w.fileTab(t) == nil {
					w.letGo(t)
				} else if t != w.cur {
					w.closeTab(h, t.path)
				}
			}
			w.say("%s moved from %s:%d — refresh symbol index", display.SafeLine(sym.Name), safeName, line)
			return
		}
		off := text.LineStart(line - 1)
		m := t.ed.Selections()
		caretMoved := len(m.Ranges()) > 1 || !m.Main().Empty() || m.Main().Head != off
		if hasBack && (!wasOnSameFile || caretMoved) {
			w.departed(back)
		}
		w.quietly(func() {
			w.show(t)
			w.setFocus(h, paneLeft)
			w.jumpTo(h, t.ed, off, off)
		})
	})
	if p != nil {
		w.dropFor = &opening{p, safeName}
	}
}

// symbolLineMatches reports whether sym.Line exists in t and still contains
// sym.Name as a whole identifier in code (not in a comment or string).
func symbolLineMatches(rel string, t *tab, sym WorkspaceSymbol) bool {
	text := t.ed.TextView().Text
	if sym.Line < 1 || sym.Line > text.LineCount() {
		return false
	}
	if sym.Name == "" {
		return true
	}
	lineStart := text.LineStart(sym.Line - 1)
	lineEnd := text.LineEnd(sym.Line - 1)
	if sym.Col > 0 {
		bomShift := 0
		if sym.Line == 1 {
			if _, format, ok := t.doc.SeenAs(); ok && format.BOM {
				bomShift = len("\ufeff")
			}
		}
		at := lineStart + sym.Col - 1 - bomShift
		if at >= lineStart && at <= lineEnd {
			got, a, ok := nameAt(text, at)
			if ok && a == at && got == sym.Name && inCode(rel, text, at) {
				return true
			}
		}
		return false
	}
	lineStr := text.Line(sym.Line - 1).String()
	for pos := 0; pos < len(lineStr); {
		idx := strings.Index(lineStr[pos:], sym.Name)
		if idx < 0 {
			return false
		}
		at := lineStart + pos + idx
		if got, a, ok := nameAt(text, at); ok && a == at && got == sym.Name && inCode(rel, text, at) {
			return true
		}
		pos += idx + len(sym.Name)
	}
	return false
}

// symbolKey handles key strokes for both inputSymbolFile and inputSymbolWorkspace.
func (w *Workspace) symbolKey(h port.Host, s port.Stroke, id string) bool {
	in := w.inp
	ctl := s.Mods == port.ModCtrl && s.Key == port.KeyRune
	step := max(1, w.lay.symRows-1)
	if w.lay.symRows == 0 {
		step = 10
	}
	switch {
	case s.Key == port.KeyEnter && s.Mods == 0:
		if s.Repeat {
			return true // a held enter acts once
		}
		if in.symFile != nil {
			if in.ed.Text() != in.symFile.query {
				w.symbolFileSync(h)
			}
			if w.inp != nil && w.inp.symFile != nil {
				w.jumpSymbolFile(h, w.inp.symFile.sel)
			}
		} else if in.symWS != nil {
			w.symbolWSSync()
			if sw := in.symWS; !sw.asking && len(sw.rows) > 0 && sw.sel >= 0 && sw.sel < len(sw.rows) {
				w.jumpSymbolWS(h, sw.rows[sw.sel])
			}
		}
	case s.Key == port.KeyEscape && s.Mods == 0:
		w.closeInput(h, true)
	case s.Key == port.KeyUp && s.Mods == 0, ctl && s.Rune == 'P':
		w.moveSymbolSel(h, -1)
	case s.Key == port.KeyDown && s.Mods == 0, ctl && s.Rune == 'N':
		w.moveSymbolSel(h, 1)
	case s.Key == port.KeyPageUp && s.Mods == 0:
		w.moveSymbolSel(h, -step)
	case s.Key == port.KeyPageDown && s.Mods == 0:
		w.moveSymbolSel(h, step)
	case id != "" && w.slotKeeps(id):
		w.run(h, id)
	case id != "":
		w.closeInput(h, false)
		w.run(h, id)
	case s.Key == port.KeyTab, s.Key.FNumber() != 0:
	default:
		return false
	}
	return true
}

func (w *Workspace) moveSymbolSel(h port.Host, d int) {
	in := w.inp
	if in == nil {
		return
	}
	if in.symFile != nil {
		w.symbolFileSync(h)
		if w.inp != nil && w.inp.symFile != nil && len(w.inp.symFile.rows) > 0 {
			sf := w.inp.symFile
			sf.moved = true
			sf.sel = max(0, min(len(sf.rows)-1, sf.sel+d))
		}
	} else if in.symWS != nil {
		w.symbolWSSync()
		if sw := in.symWS; len(sw.rows) > 0 {
			sw.sel = max(0, min(len(sw.rows)-1, sw.sel+d))
		}
	}
}

func (w *Workspace) symbolSay() (string, port.Color) {
	in := w.inp
	if in == nil {
		return "", 0
	}
	if in.symFile != nil {
		if in.symFile.reading {
			return "reading…", w.th.Secondary
		}
		if len(in.symFile.all) > 0 {
			return fmt.Sprintf("%d of %d", len(in.symFile.rows), len(in.symFile.all)), w.th.Secondary
		}
		return "", 0
	}
	if sw := in.symWS; sw != nil {
		if sw.asking && len(sw.rows) > 0 {
			return "searching…", w.th.Secondary
		}
		if !sw.asking && sw.err == nil && !sw.res.Changed && sw.res.Total > 0 {
			if sw.res.Truncated {
				return fmt.Sprintf("%d of %d", len(sw.rows), sw.res.Total), w.th.Secondary
			}
			return fmt.Sprintf("%d", sw.res.Total), w.th.Secondary
		}
	}
	return "", 0
}

func (w *Workspace) symbolNote() string {
	in := w.inp
	if in == nil {
		return ""
	}
	if sf := in.symFile; sf != nil {
		switch {
		case sf.reading:
			return "Loading symbols…"
		case len(sf.all) == 0:
			return symFileEmpty
		case len(sf.rows) == 0:
			return "no symbol matches"
		}
		return ""
	}
	if sw := in.symWS; sw != nil {
		switch {
		case sw.asking && len(sw.rows) == 0:
			return "searching workspace symbols…"
		case sw.err != nil:
			return "workspace symbols failed: " + display.SafeLine(sw.err.Error())
		case sw.res.Changed:
			if len(sw.res.Notes) > 0 {
				return display.SafeLine(sw.res.Notes[0])
			}
			return "workspace changed: refresh"
		}
		var parts []string
		if sw.res.Short != "" {
			parts = append(parts, display.SafeLine(sw.res.Short))
		}
		if sw.res.Truncated {
			parts = append(parts, fmt.Sprintf("showing %d of %d: type more to narrow", len(sw.rows), sw.res.Total))
		}
		for _, n := range sw.res.Notes {
			if n != "" {
				parts = append(parts, display.SafeLine(n))
			}
		}
		if len(sw.rows) == 0 && !sw.asking {
			parts = append(parts, "no matching Go symbols")
		}
		return strings.Join(parts, " · ")
	}
	return ""
}

func (w *Workspace) symbolRowCount() (n int, sel, top *int) {
	in := w.inp
	if in == nil {
		return 0, nil, nil
	}
	if in.symFile != nil {
		return len(in.symFile.rows), &in.symFile.sel, &in.symFile.top
	}
	if in.symWS != nil {
		return len(in.symWS.rows), &in.symWS.sel, &in.symWS.top
	}
	return 0, nil, nil
}

func (w *Workspace) laySymbol() {
	w.lay.sym, w.lay.symRows = port.Rect{}, 0
	in, box := w.inp, w.lay.inputBox
	if in == nil || (in.symFile == nil && in.symWS == nil) || box.Dy() <= 0 {
		return
	}
	if in.symFile != nil {
		w.symbolFileSync(w.host)
		if w.inp == nil || w.inp.symFile == nil {
			return
		}
	} else {
		w.symbolWSSync()
	}
	rowH := w.th.Space.NoticeRow
	total, sel, top := w.symbolRowCount()
	note := w.symbolNote() != ""
	n := total
	if note {
		n++
	}
	bottom := w.bodyOf(in.at).Max.Y
	if bottom <= box.Max.Y {
		if in.pane == paneRight {
			bottom = w.bodyOf(w.listSide()).Max.Y
		} else {
			bottom = w.bodyOf(w.fileSide()).Max.Y
		}
	}
	n = max(1, min(n, int((bottom-box.Max.Y-w.th.Space.Divider)/rowH)))
	w.lay.sym = port.R(box.Min.X, box.Max.Y, box.Max.X, box.Max.Y+float32(n)*rowH+w.th.Space.Divider)
	vis := min(n, total)
	if note && vis == n {
		vis = max(0, n-1)
	}
	w.lay.symRows = vis
	if total > 0 && vis > 0 {
		*sel = max(0, min(*sel, total-1))
		*top = max(0, min(*top, *sel, total-vis), *sel-vis+1)
	} else {
		*top = 0
	}
}

func (w *Workspace) paintSymbol(c port.Canvas) {
	w.laySymbol()
	r := w.lay.sym
	if r.Dy() <= 0 {
		return
	}
	in, th, sp := w.inp, &w.th, &w.th.Space
	rowH := sp.NoticeRow
	c.Fill(r, th.Floating)
	c.Fill(port.R(r.Min.X, r.Max.Y-sp.Divider, r.Max.X, r.Max.Y), th.Hairline)
	y, room := r.Min.Y, r.Dx()-2*sp.Pad
	if sf := in.symFile; sf != nil {
		for i := sf.top; i < sf.top+w.lay.symRows; i++ {
			if i == sf.sel {
				c.Fill(port.R(r.Min.X, y, r.Max.X, y+rowH), th.Tints.Selection)
			}
			w.label(c, sf.rows[i].label, r.Min.X+sp.Pad, y, rowH, room, th.Text)
			y += rowH
		}
	} else if sw := in.symWS; sw != nil {
		for i := sw.top; i < sw.top+w.lay.symRows; i++ {
			if i == sw.sel {
				c.Fill(port.R(r.Min.X, y, r.Max.X, y+rowH), th.Tints.Selection)
			}
			sym := sw.rows[i]
			left := formatWorkspaceSymbol(sym)
			right := display.SafeLine(fmt.Sprintf("%s:%d", sym.Path, sym.Line))
			x := r.Min.X + sp.Pad
			x += w.label(c, left, x, y, rowH, room, th.Text) + sp.Gap
			w.label(c, right, x, y, rowH, r.Max.X-sp.Pad-x, th.Secondary)
			y += rowH
		}
	}
	if note := w.symbolNote(); note != "" && y < r.Max.Y-sp.Divider {
		w.label(c, note, r.Min.X+sp.Pad, y, rowH, room, th.Secondary)
	}
}

func formatWorkspaceSymbol(s WorkspaceSymbol) string {
	name := s.Name
	if s.Container != "" {
		name = s.Container + "." + name
	}
	if s.Kind != "" {
		return display.SafeLine(s.Kind + " " + name)
	}
	return display.SafeLine(name)
}

func (w *Workspace) pressSymbol(h port.Host, e port.PointerEvent) {
	in := w.inp
	if in == nil {
		return
	}
	k := int((e.Pos.Y - w.lay.sym.Min.Y) / w.th.Space.NoticeRow)
	if e.Clicks > 1 || e.Pos.Y < w.lay.sym.Min.Y || k >= w.lay.symRows {
		return
	}
	if sf := in.symFile; sf != nil {
		idx := sf.top + k
		if idx >= len(sf.rows) {
			return
		}
		w.jumped = true
		w.jumpSymbolFile(h, idx)
		return
	}
	if sw := in.symWS; sw != nil {
		idx := sw.top + k
		if idx >= len(sw.rows) {
			return
		}
		w.jumped = true
		w.jumpSymbolWS(h, sw.rows[idx])
	}
}

func (w *Workspace) scrollSymbol(dy float32) {
	total, sel, top := w.symbolRowCount()
	vis := w.lay.symRows
	if vis <= 0 || total <= 0 {
		return
	}
	if w.inp != nil && w.inp.symFile != nil {
		w.inp.symFile.moved = true
	}
	*top = max(0, min(*top+int(dy/w.th.Space.NoticeRow), total-vis))
	*sel = max(*top, min(*sel, *top+vis-1))
}

// SymbolFileRows returns the open file-symbol picker's rows and selected index
// (nil, -1 when not open), synced first (for tests).
func (w *Workspace) SymbolFileRows() ([]string, int) {
	if w.inp == nil || w.inp.symFile == nil {
		return nil, -1
	}
	w.symbolFileSync(nopHost{})
	if w.inp == nil || w.inp.symFile == nil {
		return nil, -1
	}
	out := make([]string, len(w.inp.symFile.rows))
	for i, r := range w.inp.symFile.rows {
		out[i] = r.label
	}
	return out, w.inp.symFile.sel
}

// SymbolWorkspaceRows returns the open workspace-symbol picker's rows and
// selected index (nil, -1 when not open), for tests.
func (w *Workspace) SymbolWorkspaceRows() ([]WorkspaceSymbol, int) {
	if w.inp == nil || w.inp.symWS == nil {
		return nil, -1
	}
	return slices.Clone(w.inp.symWS.rows), w.inp.symWS.sel
}
