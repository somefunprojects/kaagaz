package ui

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// This file is what a host embedding the workspace calls (package embed, a
// side pane in a harness): the same actions the window's own keys reach,
// without feeding it keys or diffing its state. Every method here is for
// the UI goroutine, like the rest of Workspace.

// Layout is how the window is divided.
type Layout uint8

const (
	// LayoutSplit is the window: the file and the review side by side, the
	// divider movable.
	LayoutSplit Layout = iota
	// LayoutFile is a narrow side pane: the file alone, full width. The
	// review is hidden until asked for (cmd-2, or a host showing it) and
	// then has the whole pane; cmd-1 or esc goes back to the file.
	LayoutFile
)

// Open shows path (under Root, or absolute inside it) in the file pane,
// reading it through Config.Store (no local-disk resolution), selects lines
// (1-based, inclusive, clamped to the text; nil selects nothing) and gives
// the file pane the keyboard. An open tab is reused, unsaved edits and all.
//
// A file not open yet is read off the UI goroutine (workspace.go, "loading
// files"): Open returns at once and the file is shown, and the lines
// selected, when the read lands; until then the pane shows what it showed
// and the strip says "opening…". A read error is then said in the strip
// (and OnChange called). A host that wants the read's error returned calls
// Load first, off the UI goroutine; Open then shows the tab at once. The
// error returned is a path outside the workspace, or the read's when the
// file was not open and could not be.
func (w *Workspace) Open(h port.Host, path string, lines *wire.LineRange) error {
	w.hostCall("Open")
	var err error
	now := true
	w.openThen(h, path, func(h port.Host, t *tab, e error) {
		if e != nil {
			err = e
			if !now {
				w.say("Failed to open %s: %v", display.Safe(path), e)
			}
			return
		}
		w.showAt(h, t, lines)
	})
	now = false
	w.changed()
	return err
}

// showAt shows t in the file pane with the keyboard and selects lines: a
// host's or an agent's Open (hostLeave: a run of them is one step back).
func (w *Workspace) showAt(h port.Host, t *tab, lines *wire.LineRange) {
	w.hostLeave()
	w.quietly(func() { w.showLines(h, t, lines) })
	if f := unsavedLines(t, lines); f != nil {
		w.sayForms(f)
	}
}

// unsavedLines is the line said when lines named from outside (dt open,
// dt show, a host's Open) land in t while it has unsaved edits, as forms
// for sayForms (the full sentence first: what dt is told), nil otherwise.
// The sender counted on disk; the caret goes to the buffer's lines as
// numbered, never mapped (R74), and this line says so (front,
// 2026-11-24). When any line asked is past the buffer's end (lineSpan
// clamps there) every form says how many lines the buffer has. Narrow, the
// path shortens first; "has unsaved edits" and the line are in every form.
func unsavedLines(t *tab, lines *wire.LineRange) []string {
	if lines == nil || !t.doc.Modified() {
		return nil
	}
	what := fmt.Sprintf("line %d is", lines.From)
	if lines.To > lines.From {
		what = fmt.Sprintf("lines %d-%d are", lines.From, lines.To)
	}
	tail := ""
	if n := t.doc.Buf.Snapshot().Text().LineCount(); max(lines.From, lines.To) > n {
		tail = fmt.Sprintf(" (what you see has %d lines)", n)
		if lines.From > n {
			tail = fmt.Sprintf(" (what you see has %d lines: cursor is on the last)", n)
		}
	}
	full, base := display.Safe(t.path), display.Safe(shortPath(t.path))
	long := ": " + what + " counted in what you see, the sender counted on disk" + tail
	short := ": " + what + " counted in what you see" + tail
	return []string{
		full + " has unsaved edits" + long,
		base + " has unsaved edits" + long,
		base + " has unsaved edits" + short,
		"has unsaved edits" + short,
	}
}

// showLines is showAt for the person's own jump (follow), the place left
// recorded as any jump's.
func (w *Workspace) showLines(h port.Host, t *tab, lines *wire.LineRange) {
	w.leave()
	w.nav.quiet++ // recorded: the show and the jump are one
	defer func() { w.nav.quiet-- }()
	w.show(t) // a box left by it is kept as a draft, and the keys go nowhere (hostComposer)
	if !w.held() {
		w.setFocus(h, paneLeft)
	}
	if lines != nil {
		a, b := lineSpan(t, *lines)
		t.ed.Jump(paneHost{h}, a, b)
		t.ed.HostSelected()
		t.placed = true // a request put its caret: a session's PutBack leaves it
	}
}

// SetOnChange sets fn to be called, on the UI goroutine, at the end of an
// event, a frame or a call of this file, whenever something a host shows
// has changed since the last call: the file shown, which files have unsaved
// edits, the main selection, where the keys go, whether the window has
// them, the comments and batches (a delivery moving on included: it wakes
// the window), the transient message, the open files, and whether a
// review load waits for the review to be shown (ReviewDue). fn may call the
// Workspace; what it changes is reported at the next event or frame. nil
// stops the calls.
func (w *Workspace) SetOnChange(fn func()) {
	w.onChange = fn
	w.lastSeen = hostState{}
}

// hostState is what SetOnChange watches; a change of any field is a call.
type hostState struct {
	file, dirty, msg string
	msgN             uint64
	selA, selB       int
	focus            paneID
	winFocused       bool
	book             uint64
	tabs             int
	conflict         bool
	fonts            int // FontIssues' count of loads
	caretIn          string
	btnLine          int
	btnAt            port.Point
	reviewDue        bool
}

func (w *Workspace) hostState() hostState {
	s := hostState{file: w.cur.path, dirty: strings.Join(w.Dirty(), "\x00"), msg: w.msg, msgN: w.msgN,
		focus: w.target(), winFocused: w.winFocused, book: w.bookVer.Load(), tabs: len(w.tabs), fonts: w.fonts.gen}
	r := w.cur.ed.Selections().Main()
	s.selA, s.selB = r.From(), r.To()
	s.caretIn = w.CaretIn()
	s.reviewDue = w.ReviewDue()
	if l, at, _, ok := w.CommentButton(); ok {
		s.btnLine, s.btnAt = l, at
	}
	for _, t := range w.tabs {
		s.conflict = s.conflict || t.doc.DiskConflict()
	}
	return s
}

// changed calls the host's OnChange if what it watches moved. Not
// re-entered: a change made from inside fn is seen at the next call.
func (w *Workspace) changed() {
	if w.onChange == nil || w.inChange || w.closed {
		return
	}
	s := w.hostState()
	if s == w.lastSeen {
		return
	}
	w.lastSeen = s
	w.inChange = true
	defer func() { w.inChange = false }()
	fn := w.onChange
	w.guard("OnChange", fn)
}

// Dirty lists the open files (workspace names, sorted) that are unsaved
// (FileState.Unsaved: unsaved, a save in flight or in doubt, a failed save,
// a disk conflict; not a merge of the disk's text into a clean document):
// the one source of truth with CloseStates().
func (w *Workspace) Dirty() []string {
	var out []string
	for _, f := range w.CloseStates() {
		if f.Unsaved() {
			out = append(out, f.Path)
		}
	}
	return out
}

// Send sends the draft comments as one batch, as cmd-enter does: an open
// comment box is added first, the open files are saved, then the batch is
// sealed and handed to the outbox. What happened is in Message, and the
// batch's way in the Book.
func (w *Workspace) Send() {
	if w.closed {
		return
	}
	if w.comp != nil {
		if w.confirmComment(nopHost{}) {
			w.send()
		}
		w.syncFocus(nopHost{})
	} else {
		w.send()
	}
	w.wakeUp() // a send waits for saves: the next frame finishes it
	w.changed()
}

// CheckDisk reads path (an open file, any tab) again now, as a change
// notice from the store would: for a host store that cannot watch. The read
// is off the UI goroutine; what it finds is taken in at the next frame (a
// change beside unsaved edits merges or shows the conflict, as always). A
// file in the loaded review marks the review dirty only when disk bytes
// differ from the loaded review (including when its review buffer has not
// landed yet or already read the new bytes). A path with no row in the
// review (a new file, a move's new name, a first write to a tracked file,
// open or not) asks for R61's look at the tree (lookForUnaccounted).
func (w *Workspace) CheckDisk(path string) {
	w.hostCall("CheckDisk")
	if w.closed {
		return
	}
	w.namedThen(path, func(name string, err error) {
		if err != nil || w.closed {
			return
		}
		if w.rv.loading && (w.rv.load == nil || w.inReview(name)) {
			// A review load is in flight: it may have read the file before
			// this write, and the load held now is older than it, so no hash
			// compare can tell. Ask for one more load once it lands (again is
			// one flag: a storm of calls costs one load). Before the first
			// load lands, whether name is in it is not known yet.
			w.rv.again = true
		}
		inReview := w.inReview(name)
		revSum, haveSum := w.reviewTargetSum(name)
		t, ok := w.tabs[name]
		if !ok {
			w.mu.Lock()
			f := w.flights[name]
			w.mu.Unlock()
			if f != nil && !f.settled() {
				// First read is still in flight: it may have read pre-write
				// bytes (before Watch started) or may land holding the
				// post-write bytes. Re-check on the UI goroutine when it lands.
				f.then = append(f.then, func(_ port.Host, landed *tab, ferr error) {
					if w.closed {
						return
					}
					in := inReview || w.inReview(name)
					if ferr == nil && landed != nil && w.tabs[landed.path] == landed {
						in = in || w.inReview(landed.path)
						rs, hs := w.reviewTargetSum(landed.path)
						w.checkTabDisk(landed.path, landed, in, rs, hs)
						if !in {
							w.lookForUnaccounted(landed.path)
						}
						return
					}
					if in {
						rs, hs := w.reviewTargetSum(name)
						w.checkReviewDisk(name, rs, hs)
					} else {
						w.lookForUnaccounted(name)
					}
				})
				return
			}
			if inReview {
				w.checkReviewDisk(name, revSum, haveSum)
			} else {
				w.lookForUnaccounted(name)
			}
			return
		}
		w.checkTabDisk(name, t, inReview, revSum, haveSum)
		if !inReview {
			w.lookForUnaccounted(name) // a tab's merge reloads only when the pane is shown
		}
	})
}

func (w *Workspace) inReview(name string) bool {
	return w.rv.load != nil && len(w.rv.byName[w.rv.load][name]) > 0
}

// reviewTargetSum is the SHA-256 of name as the loaded review read it on the
// target side, or false when the file was absent there or no change set is
// held. UI goroutine.
func (w *Workspace) reviewTargetSum(name string) (filestore.Hash, bool) {
	if w.rv.load == nil || w.rv.load.ChangeSet == nil || w.rv.shown == nil || w.rv.shown.Ledger != w.rv.load {
		return filestore.Hash{}, false
	}
	cs := w.rv.load.ChangeSet
	names := w.rv.names[w.rv.load]
	for _, cid := range w.rv.byName[w.rv.load][name] {
		it, ok := w.rv.shown.Item(cid)
		if !ok || it.NewPath == "" {
			continue
		}
		n := it.NewPath
		if r, ok := names[it.NewPath]; ok && r.err == nil {
			n = r.name
		}
		if n == name {
			if sum, ok := cs.TargetSum(it.NewPath); ok {
				return filestore.Hash(sum), true
			}
		}
	}
	return filestore.Hash{}, false
}

// checkReviewDisk marks the review dirty for an unopened in-review file only
// when disk differs from the loaded review's target hash (or no hash is held).
func (w *Workspace) checkReviewDisk(name string, revSum filestore.Hash, haveSum bool) {
	shown := w.reviewShown()
	if !haveSum || w.cfg.Store == nil {
		w.reviewDirty.Store(true)
		if shown {
			w.wakeUp()
		}
		return
	}
	sp := w.storePath(name)
	w.mu.Lock()
	w.checks++
	w.mu.Unlock()
	w.spawn("disk check", func() {
		defer func() {
			w.mu.Lock()
			w.checks--
			w.mu.Unlock()
			if shown {
				w.wakeUp()
			}
		}()
		data, id, err := w.cfg.Store.Read(w.life, sp)
		dirty := err != nil || !id.Exists
		if !dirty {
			h := id.Hash
			if !id.Hashed {
				h = sha256.Sum256(data)
			}
			dirty = h != revSum
		}
		if dirty {
			w.reviewDirty.Store(true)
		}
	})
}

func (w *Workspace) checkTabDisk(name string, t *tab, inReview bool, revSum filestore.Hash, haveSum bool) {
	w.mu.Lock()
	w.checks++
	w.mu.Unlock()
	w.spawn("disk check", func() {
		defer w.wakeUp()
		defer func() {
			w.mu.Lock()
			w.checks--
			w.mu.Unlock()
		}()
		t.doc.CheckDisk()
		w.lookEntry(name, t.doc) // where the file is, looked at again (R108)
		if inReview {
			st, _ := t.doc.Status()
			can := t.doc.CanMergeDisk()
			if !t.doc.Busy() {
				switch {
				case st == view.SaveDiskChanged && can:
					// poll() will MergeDisk and pollTab will reload the review.
				case st == view.SaveDiskChanged || can:
					// Non-mergeable disk change (deleted, conflict, rule-W away)
					// or a pending change masked by SaveFailed.
					w.reviewDirty.Store(true)
				default:
					// Disk matches t.doc's seen bytes; reload only if those
					// bytes differ from what the loaded review read.
					seen, hasSeen := t.doc.SeenHash()
					if !haveSum || !hasSeen || seen != revSum {
						w.reviewDirty.Store(true)
					}
				}
			}
		}
	})
}

// SetTheme makes t the theme everything is painted with (R32) and asks for
// a frame: the window's own chrome, every open file, the review pane in
// both of its forms, the comment boxes and the box a comment is written
// in, the gutter marks and the ranges of comments. Unset roles take note
// 14's defaults for t.Light; an unset part of the code face takes
// Config.Font's, the face the workspace was opened with. In a window of
// its own an unset code size, or the one painted now, is the size the keys
// chose (R78): a theme and a zoom don't undo each other.
//
// The theme is checked as it is applied (view.Theme.Check) and the pairs
// of colours below the contrast asked of them are returned, and kept for
// ThemeIssues. They are reported, never repaired: what to change is the
// call of whoever made the theme.
//
// Faces and sizes are roles like colours (R47(4)): a new code or interface
// face or size lays everything out again at the next frame, every view
// keeping its caret and scroll place (the caret's line stays where it was
// on screen, under the pointer if the pointer was on it: view.Editor).
// Font files in t.Fonts are handed to the frame's shaper at that frame;
// one it refuses is reported (FontIssues, OnChange) and the role naming it
// is painted in the default face instead.
func (w *Workspace) SetTheme(t view.Theme) []view.ContrastIssue {
	w.fonts.due = true
	if w.cfg.Keys == nil && (t.Code.Size <= 0 || t.Code.Size == w.th.Code.Size) {
		t.Code.Size = w.codeSize
	}
	th := w.resolve(t)
	if th.Code.Size != w.th.Code.Size || th.UI(view.StepUI, 400).Size != w.th.UI(view.StepUI, 400).Size {
		w.sizeChanged()
	}
	w.codeSize = th.Code.Size
	return w.applyTheme(th)
}

// sizeChanged takes back what frames at the old size showed, until a frame
// at the new one shows it again: what a one-press undo would count (R60c).
func (w *Workspace) sizeChanged() {
	if w.comp != nil && w.lay.compBox.Dy() > 0 {
		w.revealComposer() // it was in view: it stays in view
	}
	w.forgetPainted(false) // the aim stays: until the frame the screen is as painted (R36)
	w.cancelUndo()         // the highlight moved: a pending undo is off
}

func (w *Workspace) forgetPainted(aim bool) {
	for _, t := range w.tabs {
		for _, ed := range w.fileEditors(t) {
			if ed.ForgetPainted(); aim {
				ed.ForgetAim()
			}
		}
	}
	lists := []*view.List{w.rv.code.list} // every list, shown or not: one a frame did not paint is aimed at nothing
	for _, p := range w.results() {
		lists = append(lists, p.list)
	}
	for _, l := range lists {
		if l == nil {
			continue
		}
		if l.ForgetPainted(); aim {
			l.ForgetAim()
		}
	}
}

// fontLoad is where the theme's font files stand with the frame's shaper.
type fontLoad struct {
	due    bool        // the font files of th not handed to shaper yet
	shaper port.Shaper // the shaper they were last handed to
	issues []view.FontIssue
	gen    int // counts loads, for a host to tell a new report from an old one
}

// loadFonts hands the theme's font files to s when the theme or the
// shaper is new (frame goroutine, before anything is shaped). Files it
// refuses are reported and their roles fall back to the default faces.
func (w *Workspace) loadFonts(s port.Shaper) {
	if !w.fonts.due && w.fonts.shaper == s {
		return
	}
	w.fonts.due, w.fonts.shaper = false, s
	if w.th.CodeFont == "" && w.th.InterfaceFont == "" && len(w.fonts.issues) == 0 {
		return
	}
	issues := w.th.LoadFonts(s)
	w.fonts.issues = issues
	w.fonts.gen++
	if len(issues) > 0 {
		w.applyTheme(w.th.FallBack(issues))
		w.say("%v; the default face is used", issues[0])
	}
}

// FontIssues are the font files of the theme the backend refused at the
// last load (each with its reason), and a count of loads: a load that
// refused nothing has issues nil and a new count. Their faces are painted
// in the default face.
func (w *Workspace) FontIssues() ([]view.FontIssue, int) { return w.fonts.issues, w.fonts.gen }

// applyTheme makes the resolved theme th the one everything paints with.
func (w *Workspace) applyTheme(th view.Theme) []view.ContrastIssue {
	if was := w.th.Space.NoticeRow; w.dropdown.open() && was > 0 {
		w.dropdown.scroll *= th.Space.NoticeRow / was // the same rows
	}
	w.th = th
	w.thIssues = w.th.Check()
	w.uiFont = w.th.UI(view.StepSmall, 400)
	w.cache = view.NewShapeCache()
	seen := map[*view.Editor]bool{}
	blockStyle := w.th.ListStyle().Blocks
	set := func(ed *view.Editor) {
		if ed != nil && !seen[ed] {
			seen[ed] = true
			ed.SetTheme(w.th)
			if ed.RowBlocks != nil {
				ed.Blocks = blockStyle
			}
		}
	}
	for _, t := range w.tabs {
		for _, ed := range w.fileEditors(t) {
			set(ed)
		}
	}
	if w.cur != nil {
		set(w.cur.ed)
	}
	if w.comp != nil {
		set(w.comp.ed)
	}
	if w.inp != nil {
		set(w.inp.ed)
		set(w.inp.other)
	}
	if l := w.rv.code.list; l != nil {
		l.SetTheme(w.th)
	}
	for _, p := range w.results() { // every results tab, shown or not
		p.list.SetTheme(w.th)
	}
	if cv := &w.rv.code; cv.doc != nil && cv.src != nil && cv.list != nil {
		// the composite holds the colours of added rows (codeOptions):
		// build it again from the same document, the reader where he is
		cv.words = "" // none are: so refreshCode builds
		w.refreshCode()
	}
	for _, u := range w.box.flows {
		u.f.SetTheme(w.th.Code, w.flowTheme(u.by))
	}
	w.wakeUp()
	return w.thIssues
}

// Theme is the theme the workspace paints with, resolved: note 14's dark
// one, in Config.Font, until SetTheme gives another.
func (w *Workspace) Theme() view.Theme { return w.th }

// ThemeIssues are the pairs of colours of the theme in use that fall below
// the contrast asked of them, as found when it was applied; none for note
// 14's themes.
func (w *Workspace) ThemeIssues() []view.ContrastIssue { return w.thIssues }

// resolve is t resolved for this workspace: what t leaves unset of the
// code face is Config.Font's before it is note 14's (the family only when
// t hands over no bytes for the face: those are known by their own).
func (w *Workspace) resolve(t view.Theme) view.Theme {
	f := w.cfg.Font
	if t.Code.Family == "" && t.CodeFont == "" {
		t.Code.Family = f.Family
	}
	if t.Code.Weight == 0 {
		t.Code.Weight = f.Weight
	}
	if t.Code.Size <= 0 {
		t.Code.Size = f.Size
	}
	t.SolidCaret = t.SolidCaret || w.cfg.SolidCaret
	return t.Resolve()
}

// newEditor is a text view of doc in the workspace's theme.
func (w *Workspace) newEditor(doc *view.Document) *view.Editor {
	doc.Hist.SetSession(w.sess) // the person's undo order of this workspace (history.Session)
	return w.newBoxEditor(doc)
}

// newBoxEditor is newEditor for a box's text (a comment's): not in the
// window's undo session, as the find box is not: typing there is no edit
// of a file and must not clear a file's redo; its own undo stays its own.
func (w *Workspace) newBoxEditor(doc *view.Document) *view.Editor {
	ed := view.NewEditor(doc, w.th.Code)
	ed.SetTheme(w.th)
	ed.ShareUndo(&w.undo)
	return ed
}

// ---------------------------------------------------------------- following a reference

// refWindow bounds the text read around the caret for a reference.
const refWindow = 256

// refUnderCaret is the PATH:LINE[-LINE] reference on the caret's line of
// the file pane: the one the caret is in, else the line's only one.
func (w *Workspace) refUnderCaret() (wire.Ref, bool) {
	snap := w.cur.doc.Buf.Snapshot()
	head := w.cur.ed.Selections().Main().Head
	k := refKey{w.cur, uint64(snap.Rev()), head}
	if w.refAt.key != k { // the key strip asks at every frame
		w.refAt.key = k
		w.refAt.ref, w.refAt.ok = w.findRef(snap.Text(), head)
	}
	return w.refAt.ref, w.refAt.ok
}

type refKey struct {
	t    *tab
	rev  uint64
	head int
}

type refMemo struct {
	key refKey
	ref wire.Ref
	ok  bool
}

func (w *Workspace) findRef(text rope.Rope, head int) (wire.Ref, bool) {
	if head > text.Len() {
		return wire.Ref{}, false
	}
	// Only refWindow bytes either side of the caret are read: this runs for
	// the key strip at every frame, and a line may be long.
	ln := text.OffsetToPoint(head).Line
	start, end := text.LineStart(ln), text.LineEnd(ln)
	cutL, cutR := start < head-refWindow, end > head+refWindow
	if cutL {
		start = text.ClipOffset(head-refWindow, rope.Right) // never inside a character
	}
	if cutR {
		end = text.ClipOffset(head+refWindow, rope.Left)
	}
	line := text.Slice(start, end).String()
	if r, from, to, ok := wire.RefAt(line, head-start); ok {
		if cutL && from == 0 || cutR && (to == len(line) || to == len(line)-1 && line[to] == '-') {
			return wire.Ref{}, false // the window cut it short ("-" at the edge: its range)
		}
		r.Label = clip(strings.TrimSpace(line), 80)
		return r, true
	}
	if !cutL && !cutR { // the line whole, and its only one
		if refs, _ := wire.ExtractRefs(line); len(refs) == 1 {
			refs[0].Label = clip(strings.TrimSpace(line), 80)
			return refs[0], true
		}
	}
	return wire.Ref{}, false
}

// follow is the reference-follow action (alt-enter in the file pane): the
// reference under the caret opens here when it names a file of this
// workspace; otherwise, or when elsewhere is asked (alt-shift-enter), it
// goes to the host (Config.OpenElsewhere).
func (w *Workspace) follow(h port.Host, elsewhere bool) {
	r, ok := w.refUnderCaret()
	if !ok {
		w.say("No PATH:LINE reference under cursor")
		return
	}
	// Whether the file exists is asked of the store off the UI goroutine
	// (workspace.go, "loading files"); the answer is taken in at a frame.
	// A follow here is a request to show a file: it is asked now, at the
	// key, before any I/O, so an open asked before it never takes the
	// screen back from it, and one asked after it does ("the order of
	// opens"). A follow that shows nothing here ends. (alt-shift-enter
	// shows nothing here and asks nothing.)
	var at *place
	if !elsewhere {
		at = w.takePlace()
	}
	name, err := w.rel(r.Path)
	if err != nil {
		w.followed(h, r, false, elsewhere, at)
		return
	}
	// The check is pending like any request: its note is in the strip
	// ("following PATH…"), and its Stat runs under the request's context,
	// so esc or Close cancels it ("the order of opens").
	// alt-shift-enter's check has no place; Close cancels it.
	note := fmt.Sprintf("following %s…", shortPath(name))
	ctx := w.life
	var owner any = new(int)
	if at != nil {
		ctx, owner = at.ctx, at
	}
	if ctx == nil {
		ctx = context.Background()
	}
	w.mu.Lock()
	w.checks++ // Loading and Busy until the answer is taken in
	if at != nil && !w.ended(at) {
		at.note = note
	}
	w.mu.Unlock()
	w.sayOpening(owner, note)
	w.loader("reference check", func() {
		id, err := w.cfg.Store.Stat(ctx, w.storePath(name))
		w.postDone(w.checkDone, func(h port.Host) {
			w.mu.Lock()
			if at != nil && at.note == note {
				at.note = ""
			}
			w.mu.Unlock()
			w.unsayOpening(owner)
			if at != nil && w.ended(at) {
				h.Invalidate()
				return // cancelled (esc) or closed meanwhile: it says nothing more
			}
			inside := err == nil && id.Exists
			if inside {
				r.Path = name
			}
			w.followed(h, r, inside, elsewhere, at)
			w.changed()
			h.Invalidate()
		})
	})
}

// followed ends follow once it is known whether r names a file of this
// workspace; at is its place in the order of opens (when !elsewhere).
func (w *Workspace) followed(h port.Host, r wire.Ref, inside, elsewhere bool, at *place) {
	shown := display.Safe(r.String())
	if inside && !elsewhere {
		// cancelled meanwhile: openAt opens nothing
		w.openAt(h, at, r.Path, func(h port.Host, t *tab, err error) {
			if err != nil {
				w.say("%s could not be opened: %v", shown, err)
				return
			}
			w.opened(t.path)
			w.showLines(h, t, r.Lines)
		})
		return
	}
	if at != nil {
		w.withdraw(at) // nothing shown here
	}
	if w.cfg.OpenElsewhere == nil {
		if inside {
			w.say("nowhere else to open %s%s", shown, w.keySaid(CmdFollow, ": %s opens it here"))
		} else {
			w.say("%s is not a file of this workspace", shown)
		}
		return
	}
	w.cfg.OpenElsewhere(r)
	w.say("%s handed to the host", shown)
}

// ---------------------------------------------------------------- review availability

// reviewOff says why there is no review here ("" when there is one). The
// review compares against a commit of the git repository holding Root;
// without one it is simply unavailable, which is not an error (ruling
// from stream A): a folder that is not a git work tree, or files that
// are not on this machine's disk (a host store).
// ReviewOff is why the review of a workspace made with cfg is off ("" if
// it is not): what its review text says in "Review unavailable: …" (embed's
// review text with no file open). It may ask the disk (gitTop).
func ReviewOff(cfg Config) string { return reviewOff(cfg) }

func reviewOff(cfg Config) string {
	if cfg.ReviewLoad != nil {
		return display.SafeLine(cfg.NoBase)
	}
	st := cfg.Store
	for u, ok := st.(interface{ Unwrap() filestore.Store }); ok; u, ok = st.(interface{ Unwrap() filestore.Store }) {
		st = u.Unwrap() // a host's wrapper (embed's) of the store it gave
	}
	switch st.(type) {
	case filestore.Local, *filestore.Local:
	default:
		return "the files are not on this machine's disk"
	}
	if _, ok := gitTop(cfg.Root); !ok {
		return "this folder is not in a git work tree"
	}
	if cfg.NoBase != "" {
		return display.SafeLine(cfg.NoBase)
	}
	return ""
}

// gitTop is the nearest directory from dir up that holds a .git, or the
// file system's root and false.
func gitTop(dir string) (string, bool) {
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if _, err := diskguard.Stat(filepath.Join(d, ".git")); err == nil {
			return d, true
		}
		if filepath.Dir(d) == d {
			return d, false
		}
	}
}

// ReviewLoads is how many review loads have landed: data for tests (a
// review not shown loads nothing, reviewShown).
func (w *Workspace) ReviewLoads() int { return w.rv.loads }

// ReviewDue reports whether a review load waits for the review to be
// shown (a change, a reload asked while it was off the screen): what the
// review would show is older than the tree. Off the screen is any review
// not shown (reviewShown): its side hidden (LayoutFile), another tab in
// front of it, or its tab closed (standalone cmd-W; the embed never closes
// it); showing it again loads. Busy does not count it: Busy is work under
// way, and none will run until the person shows the review; an idle wait
// would never end. A change of it is an OnChange call.
func (w *Workspace) ReviewDue() bool {
	return w.rv.off == "" && !w.reviewShown() && (w.rv.again || w.rv.againNext || w.reviewDirty.Load())
}

// LookingAtTree reports whether a look at the tree (R61), the shown
// review's own check among them, is under way or landed and not yet
// taken in: what a test that drives frames waits on so that the look
// reads the disk before its next step writes it. UI goroutine.
func (w *Workspace) LookingAtTree() bool {
	w.mu.Lock()
	landed := w.treeRes != nil || w.chk.stop != nil // the shown review's check counts
	w.mu.Unlock()
	return w.rv.looking || landed
}

// ReviewUnavailable is why the review is unavailable, or "".
func (w *Workspace) ReviewUnavailable() string { return w.rv.off }
