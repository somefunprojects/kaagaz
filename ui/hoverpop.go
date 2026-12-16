package ui

// Hover on rest, B1 (no paint): the pointer still on a name in a clean Go
// file tab asks gopls's hover once, off the UI goroutine, and keeps the
// answer's text (hoverShown) only while it is still true of the name under
// the pointer in the text the tab shows. Every refusal and error is
// silence: nothing kept, no strip word, no log line. Passive: it takes no
// key, focus or pointer shape, and adds nothing to Busy. ui/DECISIONS.md,
// "Hover on rest".

import (
	"context"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// HoverFunc is gopls's hover text at r (r.Seen: the disk bytes the clean
// tab last read), or "" and why (lookup/serve's hoverFunc). Any goroutine.
type HoverFunc func(ctx context.Context, r DefRequest) (text, why string, err error)

// SetHover gives the window the hover a rest asks; nil (or a nil func): none.
// Any goroutine.
func (w *Workspace) SetHover(fn HoverFunc) { w.hoverFn.Store(&fn) }

// SetHover is Workspace.SetHover.
func (c *Control) SetHover(fn HoverFunc) { c.w.SetHover(fn) }

// SetOpened gives the window the func told the absolute path of each .go file
// the person's own act opens, never while a Go-relevant document is unsaved
// (its feed would move a click's); called on the UI goroutine, it must not
// block or read the disk. nil: none. Any goroutine.
func (c *Control) SetOpened(fn func(path string)) { c.w.openedFn.Store(&fn) }

// opened tells SetOpened's func of name at the person's own acts only (R124:
// quick open, a drop row, a result, a definition landing, a followed
// reference, reopen, a pointer press on a tab), never from a show: a show
// has a host's and a close's paths too.
func (w *Workspace) opened(name string) {
	if fn := w.openedFn.Load(); fn != nil && *fn != nil && strings.HasSuffix(name, ".go") && !w.goUnsaved(true) {
		(*fn)(w.storePath(name))
	}
}

// hoverDwell is how long the pointer stays still before a rest asks: the
// front's rest time (RULINGS 2026-12-13, the popup's duties), long enough
// that a pointer crossing the text asks nothing.
const hoverDwell = 500 * time.Millisecond

// hoverTimer is the rest's one timer (a *time.Timer; a test may set its own
// before the first arm).
type hoverTimer interface {
	Reset(time.Duration) bool
	Stop() bool
}

// hoverNow is the rest's clock: the timer's own when it has one (a test's
// timer, which says when time has passed), else the wall clock.
func (w *Workspace) hoverNow() time.Time {
	if c, ok := w.hov.timer.(interface{ Now() time.Time }); ok {
		return c.Now()
	}
	return time.Now()
}

// hoverRest is the whole rest, UI goroutine only. key zero: nothing; armed:
// the dwell runs; cancel set: asked; text set: the hover shown; key alone:
// answered or refused at key, asked no more while the pointer stays there.
type hoverRest struct {
	gen    uint64             // moves on when an ask in flight ends: its late answer is dropped
	timer  hoverTimer         // made at the first arm, then Reset: one for the workspace's life
	armed  bool               // the timer runs for key
	due    time.Time          // when key's dwell ends (hoverNow): a fire before it is an older arm's
	cancel context.CancelFunc // the ask in flight; nil none
	key    hoverKey           // the token the rest is on
	text   string             // the answer as the box shows it (hoverLines), kept while key holds; "" none
	drawn  bool               // the last frame painted text's box
	wait   bool               // answered "gopls loading": asked once more when the load is swept (HoverAgain)
	swept  bool               // the load was swept while the ask was in flight
	again  bool               // this rest was asked once more: never twice
}

// HoverAgain (any goroutine): gopls's load was swept; a rest answered "gopls loading" asks once more.
func (c *Control) HoverAgain() { c.w.post(c.w.hoverSwept) }

func (w *Workspace) hoverSwept(port.Host) {
	w.hov.swept = w.hov.cancel != nil
	if w.hov.wait && !w.hov.again {
		w.hov.wait, w.hov.again, w.hov.armed, w.hov.due = false, true, true, w.hoverNow()
		w.hoverRested(nil)
	}
}

// hoverKey is one name in one clean file tab's text as the pointer rests
// on it: equal keys are the same name in the same text and disk bytes.
type hoverKey struct {
	fn       *HoverFunc // the provider (SetHover's own): a new SetHover is another key
	t        *tab
	ed       *view.Editor
	side     paneID
	rev      buffer.Rev
	from, to int
	seen     filestore.Hash
	format   buffer.Format
}

// hoverShown is the hover shown: the answer while its key still holds, ""
// none. What B2 paints. UI goroutine.
func (w *Workspace) hoverShown() string {
	if w.hov.text == "" || !w.hoverHolds() {
		return ""
	}
	return w.hov.text
}

// hoverKeyAt is the name under window point p a rest may ask about: hover
// on, the window focused, the pointer in it with no button and no modifier,
// no close prompt, menu, dropdown, input slot or comment box up, in a file pane's
// Go tab (not an outside file), in code by current cached tokens, and the
// tab clean, on disk, hashed, sure, with no save in flight or in doubt.
// Bounded: the layout's lookups, a refWindow read and the tokens of the
// span; nothing proportional to the file. TextView is read before SeenAs
// and StampSure: a reload landing between them moves the revision, or (same
// text) the format StampSure reads under its lock, and is refused here.
func (w *Workspace) hoverKeyAt(p port.Point) (hoverKey, bool) {
	fn := w.hoverFn.Load()
	if fn == nil || *fn == nil || w.closed || !w.winFocused || !w.ptr.in || w.ptr.down || w.ptr.mods != 0 || w.modal != nil || w.dropdown.open() || w.inp != nil || w.comp != nil {
		return hoverKey{}, false
	}
	tg, ok := w.textTargetAt(p)
	if !ok || tg.list != nil || !strings.HasSuffix(tg.tab.path, ".go") || w.isLib(tg.tab.path) {
		return hoverKey{}, false
	}
	dh := w.nameIn(tg, w.tokenCode)
	if dh.ed == nil {
		return hoverKey{}, false
	}
	d := tg.tab.doc
	seen, format, hashed := d.SeenAs()
	snap, onDisk, mod, now, sure := d.StampSure()
	if snap.Rev() != dh.rev || now != format || !hashed || !onDisk || mod || !sure || d.Busy() || d.InDoubt() {
		return hoverKey{}, false
	}
	side, _ := w.sideAt(p)
	return hoverKey{fn: fn, t: tg.tab, ed: dh.ed, side: side, rev: dh.rev, from: dh.from, to: dh.to, seen: seen, format: format}, true
}

// tokenCode is inHoverCode with no tokenizing: not code unless current
// cached tokens say so.
func (w *Workspace) tokenCode(path string, buf *buffer.Buffer, rev buffer.Rev, _ rope.Rope, from, to int) bool {
	code, known := w.codeByTokens(path, buf, rev, from, to)
	return code && known
}

// hoverHolds reports whether the rest's key is what the pointer is on now.
func (w *Workspace) hoverHolds() bool {
	k, ok := w.hoverKeyAt(w.ptr.at)
	return ok && k == w.hov.key
}

// hoverEvent follows the pointer after e (Event): a move keeps the rest
// on the same token, else ends it and arms the timer anew when the
// pointer is on a name; a key release changes nothing; any other event
// ends it (keys, presses, scrolls and typed text also end it in touch).
func (w *Workspace) hoverEvent(e port.Event) {
	switch e := e.(type) {
	case port.KeyRelease:
		return
	case port.PointerEvent:
		if e.Kind == port.PointerMove {
			w.hoverMoved()
			return
		}
	}
	w.hoverEnd()
}

func (w *Workspace) hoverMoved() {
	hp := &w.hov
	k, ok := w.hoverKeyAt(w.ptr.at)
	if ok && k == hp.key && !hp.armed {
		return // asked, shown or refused on this token: kept, never asked twice
	}
	w.hoverEnd()
	if !ok {
		return // no timer for a rest on no name (P1)
	}
	hp.key, hp.armed, hp.due = k, true, w.hoverNow().Add(hoverDwell)
	if hp.timer == nil {
		hp.timer = time.AfterFunc(hoverDwell, func() { // the timer's goroutine: guarded as safego.Go's are (R100)
			defer safego.Catch("hover rest", w.panicked)
			w.hoverFired()
		})
		return
	}
	hp.timer.Reset(hoverDwell) // the one timer, never one per move (P2)
}

// hoverFired is the timer's: it posts "look now" to the UI goroutine.
func (w *Workspace) hoverFired() {
	defer safego.Catch("hover rest", w.panicked) // the timer's own goroutine (R100)
	w.post(w.hoverRested)
}

// hoverEnd ends the rest: the timer, the ask in flight (cancelled, its
// answer dropped by gen) and the text. It never waits; it asks a frame only
// when the last frame drew the box and the window may still paint (R98):
// the box comes off, and a move asks no frame of its own.
func (w *Workspace) hoverEnd() {
	hp := &w.hov
	if hp.armed {
		hp.timer.Stop() // a fire already under way finds nothing armed, or a later due
	}
	if hp.cancel != nil {
		hp.cancel()
		hp.gen++
	}
	if hp.drawn && w.host != nil && !w.closed && !w.gate.Decided() {
		w.host.Invalidate()
	}
	hp.armed, hp.cancel, hp.key, hp.text, hp.drawn, hp.wait, hp.swept, hp.again = false, nil, hoverKey{}, "", false, false, false, false
}

// hoverCheck drops the rest when its key no longer holds (Frame, after
// layout): the same bounded test as hoverKeyAt, nothing at all when idle.
func (w *Workspace) hoverCheck() {
	if w.hov.key != (hoverKey{}) && !w.hoverHolds() {
		w.hoverEnd()
	}
}

// hoverRested is a fire's post, "look now": nothing armed, nothing; before
// due (an older arm's fire), the timer is Reset for the rest of the dwell;
// at or past due, the token under the pointer, if it still holds and no
// open Go file is unsaved (the service would refuse), is asked once off the
// UI goroutine through w.loader, as cmd-click's lookup is: Close does not
// wait for it and Busy does not count it. A post lost (a panic earlier in
// its drain) leaves the rest armed and asking nothing: the next move arms
// anew; it costs that one rest.
func (w *Workspace) hoverRested(port.Host) {
	hp := &w.hov
	if !hp.armed {
		return
	}
	if left := hp.due.Sub(w.hoverNow()); left > 0 {
		hp.timer.Reset(left)
		return
	}
	hp.armed = false
	k := hp.key
	if !w.hoverHolds() || w.goUnsaved(false) {
		return // key kept: no second ask on this token
	}
	fn, snap := *k.fn, k.t.doc.Buf.Snapshot()
	if snap.Rev() != k.rev { // an agent's edit since hoverHolds: k.from may be past the text
		return
	}
	pt := snap.Text().OffsetToPoint(k.from)
	mark, known := diskCol(k.format, snap, pt.Line+1, pt.Col+1) // cmd-click's disk column (BOM)
	if !known {
		return
	}
	req := DefRequest{Path: k.t.path, Line: pt.Line + 1, Col: pt.Col + 1 + mark, Name: snap.Text().Slice(k.from, k.to).String(), Seen: k.seen}
	life := w.life
	if life == nil { // a Workspace not made by New (tests)
		life = context.Background()
	}
	ctx, cancel := context.WithCancel(life) // Close's endLife ends it too
	hp.cancel = cancel
	gen := hp.gen
	w.loader("hover", func() {
		var text, why string
		err := context.Canceled // kept if fn panics: the answer still comes, as silence
		defer func() { w.post(func(port.Host) { w.hoverAnswered(gen, text, why, err, cancel) }) }()
		text, why, err = fn(ctx, req) // the word only says whether the load's sweep asks once more
	})
}

// goUnsaved reports whether an open .go document's text may not be its file's
// (CloseState().Pending: unsaved, in doubt, or a save in flight; ui's own .go
// test); with mods, any the feed sends (lookup.GoRelevant). A rest leaves
// go.mod and the rest out: the service then refuses "unsaved buffer".
func (w *Workspace) goUnsaved(mods bool) bool {
	names, docs := w.openDocs()
	for _, n := range names {
		if (strings.HasSuffix(n, ".go") || mods && lookup.GoRelevant(n)) && docs[n].CloseState().Pending() {
			return true
		}
	}
	return false
}

// hoverAnswered takes an answer in: kept only if its ask is the one in
// flight and its key still holds; else dropped. An error or a refusal
// keeps the key with no text: silence, and no second ask there.
func (w *Workspace) hoverAnswered(gen uint64, text, why string, err error, cancel context.CancelFunc) {
	cancel()
	hp := &w.hov
	if gen != hp.gen || hp.cancel == nil {
		return
	}
	hp.cancel = nil
	if !w.hoverHolds() {
		w.hoverEnd()
		return
	}
	if err == nil {
		hp.text = strings.Join(hoverLines(hoverText(strings.ReplaceAll(text, "\r\n", "\n"))), "\n")
	}
	if hp.wait = err == nil && hp.text == "" && why == "gopls loading"; hp.swept {
		w.hoverSwept(nil)
	}
}

// hoverText is gopls's text made safe to show (display.Safe), without its
// doc links' targets (a line that is only "[x]: file:///…", a path on this
// machine; prose that mentions one stays); "" when only blanks are left.
// B2 cuts it to what it paints.
func hoverText(s string) string {
	lines := strings.Split(s, "\n")
	kept := lines[:0]
	for _, ln := range lines {
		label, target, link := strings.Cut(ln, "]: file://")
		if !link || !strings.HasPrefix(label, "[") || strings.ContainsAny(label[1:]+target, "[] \t") {
			kept = append(kept, ln)
		}
	}
	if s = strings.Join(kept, "\n"); strings.TrimSpace(s) == "" {
		return ""
	}
	return display.Safe(s)
}

const hoverMax = 6 // the most lines the hover's box shows

// paintHover paints hoverShown (the key checked on this frame's layout) in a
// box on top of its name's row, the text's left at the name's (CharInView),
// inside its pane's text area (Editor.TextSpan: never over the gutter or the
// scrollbar's zone) and under the usable top (the sticky band's bottom this
// frame, else the body's top): the whole lines that fit between it and the
// row, none and nothing painted when not one does. Nothing when no glyph
// fits across. No hit, key, focus or shape. Frame, after the panes, under popups.
func (w *Workspace) paintHover(c port.Canvas) {
	text, k, hp := w.hoverShown(), w.hov.key, &w.hov
	hp.drawn = false
	if text == "" || w.shaper == nil {
		return
	}
	x, top, ok := k.ed.CharInView(k.from)
	body, th, sp := w.lay.body[k.side], &w.th, &w.th.Space
	lh, line, wide := th.RowHeight(th.Code), max(1, sp.Divider), float32(0)
	n, usable := strings.Count(text, "\n")+1, float32(0) // the usable top: the body's, or the band's bottom
	if _, band, on := k.ed.StickyBand(); on {
		usable = band.Max.Y
	}
	// whole lines that fit between the usable top and the row; the lines
	// dropped carry no mark (only hoverLines marks a cut text)
	n = min(n, int((top-usable-2*line)/lh))
	for ls := strings.Split(text, "\n"); n > 0 && strings.TrimSpace(ls[n-1]) == ""; n-- { // no blank last row
	}
	if !ok || n < 1 {
		return
	}
	width := func(t string) float32 { return w.cache.Get(w.shaper, t, th.Code).Width }
	i := 0
	for ln := range strings.SplitSeq(text, "\n") {
		if i++; i > n {
			break
		}
		wide = max(wide, width(ln))
	}
	tl, tr := k.ed.TextSpan()
	left, right := body.Min.X+tl, min(body.Max.X, body.Min.X+tr)
	pad := sp.BoxPad + line
	bw, bh := min(wide+2*pad, right-left), float32(n)*lh+2*line
	by := body.Min.Y + (top - bh)          // n fits: top-bh >= usable; summed this way no rounding puts it above the body
	first, _, _ := strings.Cut(text, "\n") // never blank (hoverLines)
	if bw <= 2*pad || view.Fit(first, bw-2*pad, width) == "" {
		return
	}
	bx := max(left, min(body.Min.X+x-pad, right-bw))
	c.PushClip(body)
	defer c.Pop()
	c.Fill(port.R(bx, by, bx+bw, by+bh), th.ControlBorder)
	c.Fill(port.R(bx+line, by+line, bx+bw-line, by+bh-line), th.Floating)
	i = 0
	for ln := range strings.SplitSeq(text, "\n") {
		if i == n {
			break
		}
		w.labelIn(c, ln, th.Code, bx+pad, by+line+float32(i)*lh, lh, bw-2*pad, th.Text)
		i++
	}
	hp.drawn = true
}

// hoverCut is s cut to fit labelIn's 400-byte cap with its ellipsis: the
// one place a line's mark is made, never removed by the painter's cap.
// Ellipses at the cut are dropped first, so the line ends in exactly one.
func hoverCut(s string) string {
	return strings.TrimRight(s[:cutAt(s, 400-len("…"))], "…") + "…"
}

// hoverLines is the text as the box shows it: no fence lines, no blank lines
// at either end, no CR, tabs as 4 spaces, hoverCut past 400 bytes, at most
// hoverMax, the last marked when text follows. Reads 401 bytes of each line
// (blanks after them to 64 KiB) and no line after the 7th with text. nil: nothing.
func hoverLines(text string) []string {
	var out []string
	blank := 0 // blank lines met since the last kept: kept only before text
	for rest, more := text, true; more && len(out) <= hoverMax; {
		var ln string
		ln, rest, more = strings.Cut(rest, "\n")
		p := ln[:cutAt(ln, 401)]
		// cut only when text, not blanks, follows the bytes read; blanks are
		// read on to 64 KiB (goplsclient.HoverCap), more counts as text
		tail := ln[len(p):]
		long := len(tail) > 64<<10 || strings.TrimLeft(tail, " \t\r") != ""
		if p = strings.TrimRight(strings.ReplaceAll(strings.TrimSuffix(p, "\r"), "\t", "    "), " "); long || len(p) > 400 {
			p = hoverCut(p)
		}
		switch {
		case strings.HasPrefix(strings.TrimSpace(p), "```"):
		case p == "":
			blank += min(len(out), 1)
		default:
			for ; blank > 0 && len(out) <= hoverMax; blank-- {
				out = append(out, "")
			}
			out = append(out, p)
		}
	}
	if len(out) > hoverMax {
		out = out[:hoverMax]
		out[hoverMax-1] = hoverCut(out[hoverMax-1])
	}
	return out
}
