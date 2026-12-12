package ui

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
)

// ---------------------------------------------------------------- the Keys tab (job C of "everything is a tab")
//
// The header's "?" and the keys-list key (CmdKeysList) open one tab of
// kind keys in the focused side, or show the one there is: every command
// with its keys, read at each frame from the one source (KeyList), so a
// capture turned on or off shows at once. Typing filters it; it holds no
// code, so a command that acts on code says so and does nothing. Not kept
// across a restart (the session keeps file tabs only).

// keysTitle is what the Keys tab's strip entry and header say.
const keysTitle = "Keys"

// keysPane is the Keys tab's state: the filter typed, the list's scroll,
// and the tab that had the keys when it was asked for (a second esc goes
// back there).
type keysPane struct {
	filter string
	mark   [2]int  // an input method's composition in filter, in runes; empty: none
	scroll float32 // px from the first row
	back   *vtab
}

// keysCap is the most the filter holds, in runes: a paste of a page is
// cut, and said so.
const keysCap = 200

// keysTab is the Keys tab, nil if none is open.
func (w *Workspace) keysTab() *vtab {
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			if v.kind == kindKeys {
				return v
			}
		}
	}
	return nil
}

// keysShown is the Keys tab if role p's side shows it, else nil (job D:
// the Keys tab takes the list role, paneRight).
func (w *Workspace) keysShown(p paneID) *keysPane {
	side := noSide
	if p == paneLeft || p == paneRight {
		side = w.sideShowing(p == paneLeft)
	}
	if s := w.sideOf(side); s != nil && s.cur != nil && s.cur.kind == kindKeys {
		return s.cur.keys
	}
	return nil
}

// keysFocused is the Keys tab if it has the keys (no box open over it).
func (w *Workspace) keysFocused() *keysPane {
	if t := w.target(); t != paneLeft && t != paneRight {
		return nil
	}
	return w.focusedKeys()
}

// keysUnder is the Keys tab if it is what the person looks at: it has the
// keys, or the box open now (quick open, search) is over its side. A
// command from such a box acts as from the tab (run): never on a file tab
// hidden behind it.
func (w *Workspace) keysUnder() *keysPane {
	if w.target() == paneInput {
		return w.keysShown(w.inp.pane)
	}
	return w.keysFocused()
}

// openKeys is "?" and CmdKeysList: the Keys tab shown with the keys, a new
// one in the focused side if none is open.
func (w *Workspace) openKeys(h port.Host) {
	if w.keysFocused() != nil {
		return
	}
	p := w.kside
	v := w.keysTab()
	if v == nil {
		v = &vtab{kind: kindKeys, keys: &keysPane{}, order: w.nextOrder()}
		w.addTab(p, v)
	}
	w.switchTo(h, w.whereIs(v), v)
}

// keysRuns reports whether command id runs while the Keys tab has the
// keys: the window's commands. The others act on code, which it has none
// of (run says so).
func keysRuns(id string) bool {
	switch id {
	case CmdReviewPane, CmdReviewOrder, CmdFilePane, CmdOtherSide, CmdTabNext, CmdTabPrevious, CmdTabClose, CmdKeysList, CmdTabToSecond, CmdTabToFirst, CmdTabSplit, CmdSplitTurn,
		CmdSearch, CmdReplaceInFiles, CmdQuickOpen, CmdNewFile, CmdSymbolFile, CmdSymbolWorkspace, CmdSend, CmdRetry, CmdAbandon, CmdAllow, CmdDeny, CmdReviewReload, CmdShowBackground, CmdToggleTabMarks:
		return true
	}
	return false
}

// keysRefuse is the one sentence a code command says in the Keys tab.
func (w *Workspace) keysRefuse(id string) {
	what := w.keyHint(id)
	if what == "" {
		what = id
	}
	w.say("%s: unavailable in Keys tab — use in file or review tab", what)
}

// keysKey is a key that is no command while the Keys tab has the keys:
// esc ends a composition, else clears the filter, else goes back to the
// tab the keys came from; backspace edits the filter (cmd-backspace
// clears it); up, down, page up and page down scroll; the text table's
// paste key asks for the clipboard. Every other key does nothing here:
// typed text arrives through TextInput.
func (w *Workspace) keysKey(h port.Host, k *keysPane, s port.Stroke) bool {
	cmd := s.Mods&port.ModCmd != 0
	row := w.th.Space.NoticeRow
	switch {
	case s.Key == port.KeyEscape && s.Mods == 0:
		switch {
		case k.mark[0] != k.mark[1]:
			k.mark = [2]int{}
		case k.filter != "":
			k.filter, k.scroll = "", 0
		case k.back != nil && w.whereIs(k.back) != paneNone:
			w.switchTo(h, w.whereIs(k.back), k.back)
		default: // the tab it came from is closed: the other side
			w.otherSide(h)
		}
	case s.Key == port.KeyBackspace && cmd:
		k.filter, k.mark, k.scroll = "", [2]int{}, 0
	case s.Key == port.KeyBackspace:
		if n := k.Len(); n > 0 {
			k.ReplaceText(n-1, n, "")
		}
	case s.Key == port.KeyUp && !cmd:
		k.scroll -= row
	case s.Key == port.KeyDown && !cmd:
		k.scroll += row
	case s.Key == port.KeyPageUp, s.Key == port.KeyPageDown:
		page := max(row, w.rectOf(w.target()).Dy()-2*row)
		if s.Key == port.KeyPageUp {
			page = -page
		}
		k.scroll += page
	default:
		if c, ok := textBound(w.keymap().Text(), s); ok && c == "clipboard.paste" {
			keysHost{paneHost{h}, w}.RequestPaste()
		}
	}
	return true
}

// keyRow is one row of the Keys tab: keys, and what they do.
type keyRow struct{ keys, what string }

// keyRows is the Keys tab's rows for filter: KeyList's lines (the live
// keymap's, the text view's keys among them) without a key the host keeps
// (it never reaches the window), then one row naming those as the host's;
// with a filter, the rows whose keys or words hold it, case aside.
func (w *Workspace) keyRows(filter string) []keyRow {
	var rows []keyRow
	for _, line := range w.KeyList() {
		ks, what, _ := strings.Cut(line, "  ")
		var kept []string
		for _, one := range strings.Split(ks, " | ") {
			if f := strings.Fields(one); len(f) > 0 {
				if s, ok := ParseKey(f[0]); ok && w.reservedKey(s) {
					continue // the host's: not the window's to list
				}
				kept = append(kept, one)
			}
		}
		if len(kept) > 0 {
			rows = append(rows, keyRow{strings.Join(kept, " | "), what})
		}
	}
	if r := w.reserved(); len(r) > 0 {
		var ks []string
		for _, s := range r {
			ks = append(ks, KeyString(s))
		}
		rows = append(rows, keyRow{strings.Join(ks, " | "), "reserved by host"})
	}
	if f := strings.ToLower(filter); f != "" {
		rows = slices.DeleteFunc(rows, func(r keyRow) bool {
			return !strings.Contains(strings.ToLower(r.keys), f) && !strings.Contains(strings.ToLower(r.what), f)
		})
	}
	return rows
}

// keysClamp keeps k's scroll within its rows for a pane rect r and
// returns the rows and how many fit under the filter's line.
func (w *Workspace) keysClamp(k *keysPane, r port.Rect) ([]keyRow, int) {
	rows, row := w.keyRows(k.filter), w.th.Space.NoticeRow
	fit := max(1, int((r.Dy()-row-w.th.Space.Unit)/row))
	k.scroll = max(0, min(k.scroll, float32(max(0, len(rows)-fit))*row))
	return rows, fit
}

// paintKeys paints the Keys tab k in r: the filter's line, then the rows
// from the scroll, keys on the left in a column, what they do after.
func (w *Workspace) paintKeys(c port.Canvas, r port.Rect, k *keysPane, focused bool) {
	if !visible(r) {
		return
	}
	th, sp := &w.th, &w.th.Space
	c.Fill(r, th.Canvas)
	rows, fit := w.keysClamp(k, r)
	x, wide, row := r.Min.X+sp.Side, r.Dx()-2*sp.Side, sp.NoticeRow
	y := r.Min.Y + sp.Unit
	line, col := w.keysLine(k, wide), th.Text
	if k.filter == "" {
		line, col = "Filter keybindings…", th.Tertiary
	}
	tw := w.label(c, line, x, y, row, wide, col)
	if focused {
		if k.filter == "" {
			tw = 0
		}
		c.Fill(port.R(x+tw, y+sp.Unit, x+tw+max(1, sp.Divider), y+row-sp.Unit), th.CaretColor())
	}
	y += row
	if len(rows) == 0 {
		w.label(c, "no command matches '"+display.SafeLine(k.filter)+"'", x, y, row, wide, th.Secondary)
		return
	}
	first := int(k.scroll / row)
	keyW := float32(0)
	for _, kr := range rows[first:min(len(rows), first+fit)] {
		keyW = max(keyW, w.width(kr.keys))
	}
	keyW = min(keyW, wide*0.45)
	for _, kr := range rows[first:min(len(rows), first+fit)] {
		w.label(c, kr.keys, x, y, row, keyW, th.Secondary)
		w.label(c, kr.what, x+keyW+sp.Pad, y, row, wide-keyW-sp.Pad, th.Text)
		y += row
	}
}

// keysLine is the filter's line as shown: its end when it is wider than
// wide (the end is what is being typed).
func (w *Workspace) keysLine(k *keysPane, wide float32) string {
	s := display.SafeLine(k.filter)
	if w.width(s) <= wide {
		return s
	}
	rs := []rune(s)
	lo, hi := 0, len(rs)
	for lo < hi { // the first rune from which the rest fits
		mid := (lo + hi) / 2
		if w.width("…"+string(rs[mid:])) <= wide {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return "…" + string(rs[lo:])
}

// pressKeys is a press in the Keys tab's side q: the keys go to it.
func (w *Workspace) pressKeys(h port.Host, q paneID) {
	if w.comp != nil {
		w.parkComposer(h) // a press elsewhere keeps the comment as a draft
	}
	w.focusSide(h, q)
}

// ---------------------------------------------------------------- the filter as a text input
//
// The filter takes typed text, an input method's composition and a paste
// as any text does (TextInput routes to it while the tab has the keys).
// Offsets are runes; the caret is always at the end.

// keysIME is the Keys tab's port.TextInputClient.
type keysIME struct {
	w *Workspace
	*keysPane
}

func (k *keysPane) Len() int { return utf8.RuneCountInString(k.filter) }

func (k *keysPane) clamp(a, b int) (int, int) {
	n := k.Len()
	a, b = max(0, min(a, n)), max(0, min(b, n))
	return min(a, b), max(a, b)
}

func (k *keysPane) TextForRange(a, b int) string {
	a, b = k.clamp(a, b)
	return string([]rune(k.filter)[a:b])
}

func (k *keysPane) Selection() (int, int) { n := k.Len(); return n, n }

func (k *keysPane) SetSelection(int, int) {} // the caret stays at the end

func (k *keysPane) MarkedRange() (int, int, bool) {
	return k.mark[0], k.mark[1], k.mark[0] != k.mark[1]
}

func (k *keysPane) SetMarkedRange(a, b int) {
	a, b = k.clamp(a, b)
	k.mark = [2]int{a, b}
}

// ReplaceText puts text in place of [a, b) of the filter: a line break or
// a tab is a space, other control characters are dropped, and the filter
// holds at most keysCap runes. The list goes back to its top.
func (k *keysPane) ReplaceText(a, b int, text string) {
	a, b = k.clamp(a, b)
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, "�"))
	rs := []rune(k.filter)
	out := append(append(slices.Clone(rs[:a]), []rune(text)...), rs[b:]...)
	if len(out) > keysCap {
		out = out[:keysCap]
	}
	k.filter, k.scroll = string(out), 0
	if n := len(out); k.mark[1] > n {
		k.mark = [2]int{}
	}
}

// paste puts a pasted text at the filter's end, and says so if it was cut.
func (w *Workspace) keysPaste(k *keysPane, text string) {
	n := k.Len()
	k.ReplaceText(n, n, text)
	if n+utf8.RuneCountInString(text) > keysCap {
		w.say("Filter truncated to %d characters", keysCap)
	}
}

func (k keysIME) CaretGeom() (port.CaretGeom, bool) {
	w := k.w
	m := w.shaper
	if m == nil {
		return port.CaretGeom{}, false
	}
	fm := m.FontMetrics(w.uiFont)
	sp := &w.th.Space
	r := w.rectOf(w.target())
	x := sp.Side + w.width(w.keysLine(k.keysPane, r.Dx()-2*sp.Side))
	base := sp.Unit + (sp.NoticeRow-(fm.Ascent+fm.Descent))/2 + fm.Ascent
	return port.CaretGeom{X: x, Baseline: base, Ascent: fm.Ascent, Descent: fm.Descent}, true
}

// keysHints is the key strip while the Keys tab has the keys.
func (w *Workspace) keysHints(hs []hint) []hint {
	return append(hs, hint{"type", "filter"}, hint{"esc", "clear, then back"}, hint{w.keyHint(CmdTabClose), "close"})
}

// onHelp reports whether p is on a header's "?" as the last frame painted it.
func (w *Workspace) onHelp(p port.Point) bool {
	for q := range w.sides {
		if cur := w.sides[q].cur; cur != nil && cur == w.lay.headTab[q] && in(w.lay.helpRects[q], p) {
			return true
		}
	}
	return false
}
