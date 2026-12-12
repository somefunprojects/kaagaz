package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/reviewdoc/docview"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// The review as text (`kgz review text`, Control.Show with AsText) is built
// off the UI goroutine (DECISIONS.md, "the review text off the frame"): the
// frame takes what the text is made of in O(1) (reviewTextIn: the immutable
// document shown and the claim's few lines) and a goroutine makes the text
// from that alone. One build runs at a time; the last text made is kept for
// the next request of the same input (the pages after the first).

// reviewTextIn is what the review text is made of, taken on the UI goroutine
// in O(1): the document shown is immutable (Session.Doc), the rest is a few
// short strings.
type reviewTextIn struct {
	fixed  string            // the text when no document is shown (off, a failed load, nothing yet)
	errStr string            // underlying load error when rv.sess == nil && rv.err != ""
	doc    *reviewdoc.Doc    // the document shown, nil for fixed
	snap   *docview.Snapshot // doc's flat text if one was made already, else nil
	claim  []string          // claimLines: the base and what it can claim (R23, R61)
	git    *gitSrc           // git's list while it is up in place of a document, else nil (its file rows are immutable)
}

// listOnly heads the review text while git's list is up: git's changed
// paths, the review document not built yet (kgz review text while the
// review builds).
const listOnly = "list only, diffs still building"

// reviewTextIn takes what the review text is made of now. UI goroutine, O(1)
// (claimLines looks at the document's first row, its base).
func (w *Workspace) reviewTextIn() reviewTextIn {
	rv := &w.rv
	switch {
	case rv.off != "":
		return reviewTextIn{fixed: "Review unavailable: " + rv.off + ".\n"}
	case rv.sess == nil && rv.baseGone != "":
		return reviewTextIn{fixed: w.baseGoneLine() + ".\n"}
	case rv.sess == nil && rv.err != "":
		return reviewTextIn{
			fixed:  "Could not load review:\n" + rv.err + "\n\nPress " + w.keyName(CmdReviewReload) + " to retry.\n",
			errStr: rv.err,
		}
	case w.gitUp():
		// what the pane paints: git's list until gitSwap, even once the
		// document is installed (a first build over several frames, a
		// swap held a frame by a press); the swap marks the text dirty
		return reviewTextIn{git: w.rv.git.src}
	case rv.shown != nil:
		in := reviewTextIn{doc: rv.shown, claim: w.claimLines()}
		if rv.last != nil && rv.last.Doc() == rv.shown {
			in.snap = rv.last
		}
		return in
	}
	return reviewTextIn{fixed: reviewEmpty}
}

// reviewTextOnce builds the review text once off the UI goroutine and holds
// nothing (no rtext cache, no tab adoption, no sessionHead mutation). Used
// when no file is open, the review tab is hidden, or frames are not live.
// It joins its loader goroutine before returning so nothing runs after the answer.
func (w *Workspace) reviewTextOnce(ctx context.Context, room int) (*reviewTextBuild, error) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil, wire.Errorf(wire.CodeClosed, "the editor window closed")
	}
	off := w.rv.off
	baseOverride := w.rv.baseOverride
	sessionHead := w.rv.sessionHead
	byCalls := w.rv.byCalls // the text follows the layout (layout.go)
	w.mu.Unlock()
	if off != "" {
		return w.pageReviewTextOnce(ctx, reviewTextIn{fixed: "Review unavailable: " + off + ".\n"}, room)
	}
	autoBase := w.cfg.AutoBase && baseOverride == ""
	base := w.cfg.Base
	if baseOverride != "" {
		base = baseOverride
	}
	spec := reviewLoadSpec{
		base: base, baseOverride: baseOverride, autoBase: autoBase, sessionHead: sessionHead,
		deadline: reviewDeadline(0), scans: firstScans,
		read: testHookTreeRead, afterDB: testHookAfterDefaultBase, byCalls: byCalls,
	}
	runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	stopLife := context.AfterFunc(w.life, cancel)
	defer stopLife()

	coarseTry, coarseKept := 0, false
	var res *rvResult
	for {
		spec.deadline = reviewDeadline(coarseTry)
		loadCh := make(chan *rvResult, 1)
		if err := w.spawnUnlessClosed("review text once", func() {
			r := &rvResult{err: errors.New("review unavailable: internal error while loading (see the log)")}
			defer func() { loadCh <- r }()
			r = w.loadReviewSpec(runCtx, spec)
		}); err != nil {
			return nil, err
		}
		res = <-loadCh
		if ctx.Err() != nil || w.isClosed() || res.err != nil || res.torn || !refineCoarseStep(res.sess, &coarseTry, &coarseKept) {
			break
		}
	}
	return w.finishOnceResult(ctx, res, spec, room)
}

func (w *Workspace) finishOnceResult(ctx context.Context, res *rvResult, spec reviewLoadSpec, room int) (*reviewTextBuild, error) {
	if w.isClosed() {
		return nil, wire.Errorf(wire.CodeClosed, "the editor window closed")
	}
	if ctx.Err() != nil {
		return nil, wire.Errorf(wire.CodeCancelled, "review text cancelled: %v", ctx.Err())
	}
	if res.err != nil {
		if res.baseGone != "" {
			line := "Base commit " + claim.ShortID(res.baseGone) + " is gone from the repository"
			return w.pageReviewTextOnce(ctx, reviewTextIn{fixed: line + ".\n"}, room)
		}
		return nil, wire.Errorf(wire.CodeInternal, "could not load review: %s", display.SafeLine(res.err.Error()))
	}
	if res.sess == nil {
		return w.pageReviewTextOnce(ctx, reviewTextIn{fixed: reviewEmpty}, room)
	}
	if isHash(res.baseID) && (spec.autoBase || spec.baseOverride != "" || !isHash(spec.base)) {
		w.SetResolvedBase(res.baseID, res.baseSpec)
	}
	doc := res.sess.Doc()
	c := w.claimFor(doc, spec.baseOverride, res.baseID, res.baseSpec)
	in := reviewTextIn{
		doc:   doc,
		claim: []string{claim.Short(c, display.SafeLine)},
	}
	return w.pageReviewTextOnce(ctx, in, room)
}

func (w *Workspace) pageReviewTextOnce(ctx context.Context, in reviewTextIn, room int) (*reviewTextBuild, error) {
	stop := func() bool { return ctx.Err() != nil || w.isClosed() }
	if in.doc != nil && in.snap == nil {
		snap, ok := docview.FlatShortBinary(in.doc, stop)
		if !ok {
			if w.isClosed() {
				return nil, wire.Errorf(wire.CodeClosed, "the editor window closed")
			}
			return nil, ctx.Err()
		}
		in.snap = snap
	}
	src := newTextSrc(in)
	cuts, version, ok := cutPages(src, room, stop)
	if !ok {
		if w.isClosed() {
			return nil, wire.Errorf(wire.CodeClosed, "the editor window closed")
		}
		return nil, ctx.Err()
	}
	return &reviewTextBuild{in: in, room: room, src: src, cuts: cuts, version: version, lastG: -1}, nil
}

func (c *Control) serveReviewText(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	info := wire.ViewInfo{ID: r.ID, Kind: wire.ShowReview}
	room, err := wire.PageRoom(wire.FrameMax(wire.ShowFrameMax(ctx, r)), info)
	if err != nil {
		return info, err
	}
	var (
		useTab bool
		in     reviewTextIn
	)
	if c.w.HasFile() && c.w.canFrame() {
		if err := c.do(ctx, func(port.Host) error {
			useTab = c.w.HasFile() && c.w.canFrame() && c.w.reviewShown()
			if useTab {
				in = c.w.reviewTextIn()
			}
			return nil
		}); err != nil {
			return info, err
		}
	}
	var b *reviewTextBuild
	if useTab {
		if in.errStr != "" {
			return info, wire.Errorf(wire.CodeInternal, "could not load review: %s", display.SafeLine(in.errStr))
		}
		b, err = c.w.reviewPages(ctx, in, room)
	} else {
		b, err = c.w.reviewTextOnce(ctx, room)
	}
	if err != nil {
		return info, err
	}
	version := b.version
	if err := wire.CheckVersion(r.Version, version); err != nil {
		return info, err
	}
	page := max(r.Page, 1)
	if page > b.pages() {
		return info, wire.PageOutOfRange(page, b.pages(), version)
	}
	info.Text, info.Page, info.Pages, info.Version = b.pageText(page), page, b.pages(), version
	return info, nil
}

// same says whether in and o make the same text.
func (in reviewTextIn) same(o reviewTextIn) bool {
	return in.fixed == o.fixed && in.doc == o.doc && in.git == o.git && slices.Equal(in.claim, o.claim)
}

// reviewTextOut is a review text made.
type reviewTextOut struct {
	text  string
	lines []docview.LineRef
	snap  *docview.Snapshot // the document's flat text it was made from
}

// build makes the text of in on the calling goroutine: the document's rows
// flattened (docview), "No changes" for an empty one, the claim lines in
// place of the base row (spliceClaim). stop, if not nil, is asked as it goes
// and ends it (false). onUI counts the work for the frame's tests
// (internal/work): only a build on the UI goroutine is a frame's work.
func (in reviewTextIn) build(stop func() bool, onUI bool) (reviewTextOut, bool) {
	if in.git != nil {
		if onUI {
			work.Add(work.Rows, len(in.git.items))
		}
		text, ok := gitText(in.git, stop)
		return reviewTextOut{text: text}, ok
	}
	if in.doc == nil {
		return reviewTextOut{text: in.fixed}, true
	}
	snap := in.snap
	if snap == nil {
		var ok bool
		if snap, ok = docview.Flat(in.doc, stop); !ok {
			return reviewTextOut{}, false
		}
		if onUI {
			work.Add(work.Rows, len(in.doc.Rows))
		}
	}
	text, lines := reviewEmpty, []docview.LineRef(nil)
	if snap.Len() > 0 {
		e := snap.Entry(0)
		text, lines = e.Text, e.Lines
	}
	if len(in.doc.Items) == 0 && strings.TrimSpace(text) == "" {
		text, lines = claim.NoChangesFull+"\n", nil
	}
	if onUI {
		work.Add(work.Rows, len(lines))
	}
	if stop != nil && stop() {
		return reviewTextOut{}, false
	}
	text, lines = spliceClaim(in.claim, text, lines)
	return reviewTextOut{text: text, lines: lines, snap: snap}, true
}

// gitText is git's list as text: the list-only line with git's count,
// then each group's heading and its files a line each, as the pane shows
// them (names escaped for one line, gitCells). Any goroutine: it reads only
// s's file rows, which are made whole before s is shown and never change
// (setNote replaces the note row in a new snapshot, not in items).
func gitText(s *gitSrc, stop func() bool) (string, bool) {
	var b strings.Builder
	b.WriteString(listOnly + ": " + s.count + "\n")
	for i := 1; i < len(s.items); i++ {
		if stop != nil && i%1024 == 0 && stop() {
			return "", false
		}
		h := s.items[i].Head
		if h == nil {
			continue
		}
		if h.Kind == view.HeadFile {
			b.WriteString("  ")
		} else {
			b.WriteByte('\n')
		}
		for j, c := range h.Cells {
			if j > 0 && (c.Role != view.CellPath || h.Cells[j-1].Role != view.CellDir) { // a path follows its folder with no space
				b.WriteByte(' ')
			}
			b.WriteString(c.Text)
		}
		b.WriteByte('\n')
	}
	return b.String(), true
}

// testReviewTextBuild, if not nil, runs as a build of the control channel's
// text starts, on its goroutine; what it returns runs as the build ends
// (tests).
var testReviewTextBuild func() func()

// reviewTexts is the review text made off the UI goroutine for the control
// channel: at most one build at a time, and the last one made.
type reviewTexts struct {
	mu   sync.Mutex
	run  *reviewTextBuild // under way, nil if none
	done *reviewTextBuild // the last made whole
}

// reviewTextBuild is one build: the pages of one input's text at one page
// room. It owns only its input (an immutable document and a few strings)
// and keeps where each page begins (cuts), never the text: a page is made
// from its place when it is asked for (reviewpages.go). It ends when the
// cuts are made, when every caller waiting for it has gone (stop), or when
// the editor closes.
type reviewTextBuild struct {
	in      reviewTextIn
	room    int
	end     chan struct{} // closed when the build ends
	stop    atomic.Bool   // no caller waits any more
	waiters int           // under reviewTexts.mu

	// set before end is closed
	src     *textSrc
	cuts    []textPos
	version string // wire.TextVersion of the text, hashed as it is cut
	err     error

	// the last group of chunks made, for the next page (pages are asked
	// one after another)
	gmu    sync.Mutex
	lastG  int
	lastCs []string
}

func (b *reviewTextBuild) matches(in reviewTextIn, room int) bool {
	return b.room == room && b.in.same(in)
}

// reviewPages is the build of in's text cut into pages of room, made off the
// UI goroutine (the caller's goroutine waits; the frame does not). A
// request for the pages just made shares them; one for another input or
// room waits for the build under way to end, then builds its own: never
// two builds at once. It ends early when ctx does (the build stops if no
// one else waits for it) or the editor closes.
func (w *Workspace) reviewPages(ctx context.Context, in reviewTextIn, room int) (*reviewTextBuild, error) {
	rt := &w.rtext
	for {
		rt.mu.Lock()
		if d := rt.done; d != nil && d.matches(in, room) {
			rt.mu.Unlock()
			return d, nil
		}
		b := rt.run
		mine := b == nil
		if mine {
			b = &reviewTextBuild{in: in, room: room, end: make(chan struct{}), lastG: -1}
			rt.run = b
		}
		// only a caller of the same pages keeps a build going; one that
		// waits for its turn does not
		wants := b.matches(in, room)
		if wants {
			b.waiters++
		}
		rt.mu.Unlock()
		if mine {
			if err := w.spawnUnlessClosed("review text", func() { w.buildReviewText(b) }); err != nil {
				w.endReviewText(b, err)
			}
		}
		select {
		case <-b.end:
		case <-ctx.Done():
			if wants {
				w.leaveReviewText(b)
			}
			return nil, wire.Errorf(wire.CodeBusy, "the review text was not made in time (%v)", ctx.Err())
		}
		if wants {
			w.leaveReviewText(b)
		}
		switch {
		case b.err == nil && b.matches(in, room):
			return b, nil
		case b.err != nil && b.matches(in, room) && !errIs(b.err, wire.CodeCancelled):
			return nil, b.err // the editor closed, or the build failed
		}
		// another input's build, or one stopped because its callers had
		// gone before this one came: ours next (a closed editor refuses it)
	}
}

func errIs(err error, c wire.Code) bool {
	e, ok := err.(*wire.Error)
	return ok && e.Code == c
}

// leaveReviewText is a caller no longer waiting for b: the last one gone
// stops it.
func (w *Workspace) leaveReviewText(b *reviewTextBuild) {
	rt := &w.rtext
	rt.mu.Lock()
	b.waiters--
	if b.waiters == 0 {
		b.stop.Store(true)
	}
	rt.mu.Unlock()
}

// buildReviewText makes b's text on its own goroutine.
func (w *Workspace) buildReviewText(b *reviewTextBuild) {
	ended := false
	defer func() {
		if !ended { // a panic: the callers hear it, the next request builds again
			w.endReviewText(b, wire.Errorf(wire.CodeInternal, "internal error in the editor (review text)"))
		}
	}()
	if h := testReviewTextBuild; h != nil {
		defer h()()
	}
	stop := func() bool { return b.stop.Load() || w.isClosed() }
	src := newTextSrc(b.in)
	cuts, version, ok := cutPages(src, b.room, stop)
	var err error
	switch {
	case ok:
		b.src, b.cuts, b.version = src, cuts, version
	case w.isClosed():
		err = wire.Errorf(wire.CodeClosed, "the editor window closed")
	default:
		err = wire.Errorf(wire.CodeCancelled, "the review text was not asked for any more")
	}
	ended = true
	w.endReviewText(b, err)
}

// endReviewText ends b with err (nil: made whole, kept for the next asker).
func (w *Workspace) endReviewText(b *reviewTextBuild, err error) {
	rt := &w.rtext
	rt.mu.Lock()
	b.err = err
	if err == nil {
		rt.done = b
	}
	if rt.run == b {
		rt.run = nil
	}
	rt.mu.Unlock()
	close(b.end)
}

// isClosed says whether the window is closing (Close has begun). Any
// goroutine.
func (w *Workspace) isClosed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closed
}

// spawnUnlessClosed is spawn, refused once Close has begun: Close's wait
// for the workspace's goroutines (w.bg) never meets an Add made after it.
// Any goroutine.
func (w *Workspace) spawnUnlessClosed(what string, fn func()) error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return wire.Errorf(wire.CodeClosed, "the editor window closed")
	}
	w.bg.Add(1)
	w.mu.Unlock()
	safego.Go(what, w.panicked, func() {
		defer w.bg.Done()
		fn()
	})
	return nil
}
