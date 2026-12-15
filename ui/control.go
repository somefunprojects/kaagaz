package ui

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/fileid"
	"github.com/somefunprojects/kaagaz/internal/posixpath"
	"github.com/somefunprojects/kaagaz/internal/tourcheck"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// This file is the editor's side of the control channel (package wire): the
// workspace as a wire.Editor.
//
// A view and the window are kept apart here (DECISIONS, "Views and the
// window"): a view is what a host asked to see, addressed by the ID it
// chose (a file at a range, the review, references); the Workspace is one
// window that holds views in its two panes. Control speaks of views only;
// where a view lands is the window's business.

// maxResolveBytes bounds a file read to resolve a reference.
const maxResolveBytes = 32 << 20

// Control is the workspace's wire.Editor. Show and Comment change what the
// window shows, so they run on the UI goroutine at the next frame (the
// window is woken); Resolve reads files on the caller's goroutine and
// touches no view.
type Control struct {
	w     *Workspace
	hub   *wire.Hub
	focus atomic.Pointer[wire.ViewInfo]
	ws    wire.Workspace

	// Comments added under a request ID, for retries (UI goroutine only).
	byID    map[string]keyedComment
	idOrder []string
}

// keyedComment is what a Comment with an ID added.
type keyedComment struct {
	path, body string
	lines      wire.LineRange
	id         string
}

// maxCommentIDs bounds how many request IDs are remembered for retries.
const maxCommentIDs = 1024

var _ wire.Editor = (*Control)(nil)

// NewControl returns the workspace's wire.Editor over hub (the same hub a
// text route over it, wire.TextRoute, uses). Call it before the window runs
// or on the UI goroutine.
func NewControl(w *Workspace, hub *wire.Hub) *Control {
	c := &Control{w: w, hub: hub, byID: map[string]keyedComment{}}
	c.ws = workspaceOf(w.cfg)
	c.focus.Store(&wire.ViewInfo{ID: "", Kind: wire.ShowFile, Path: w.cur.path})
	hub.SetState(func() []wire.Event {
		return []wire.Event{{Kind: wire.EvFocus, View: c.focus.Load()}}
	})
	return c
}

// Hub is the control's hub.
func (c *Control) Hub() *wire.Hub { return c.hub }

// baseNotResolved is the informational HELLO BaseLabel stated before the
// workspace has resolved its review base.
const baseNotResolved = "not resolved yet"

// Workspace implements wire.Identified: what the editor states in every
// handshake, so that a host reattaching to another workspace, worktree or
// base is refused instead of being served this one.
//
// HELLO never spawns git or calls cfg.ReviewBase (front ruling 2026-12-04):
// it states the base the workspace last resolved (w.resolvedBase, set by
// SetResolvedBase or a review load) and how that base was chosen (BaseLabel),
// or an empty Base with BaseLabel "not resolved yet" when none has been
// resolved yet.
func (c *Control) Workspace() wire.Workspace {
	ws := c.ws
	if c.w == nil {
		return ws
	}
	c.w.mu.Lock()
	rb, rbl := c.w.resolvedBase, c.w.resolvedBaseLabel
	c.w.mu.Unlock()
	if isHash(rb) {
		ws.Base = rb
		ws.BaseLabel = rbl
	}
	return ws
}

// SetResolvedBase records the commit hash and how-chosen label of the active
// review base for HELLO (Control.Workspace). Safe from any goroutine.
func (w *Workspace) SetResolvedBase(id, label string) {
	if !isHash(id) {
		return
	}
	w.mu.Lock()
	w.resolvedBase = id
	w.resolvedBaseLabel = label
	w.mu.Unlock()
}

// Identity is what a control made for cfg's workspace states in every
// handshake (Control.Workspace), known before the workspace is: an embedded
// editor with no file open states the same (embed's Serve). It asks the
// disk (the root's identity): never on a UI or host thread.
func Identity(cfg Config) wire.Workspace { return workspaceOf(cfg) }

// workspaceOf is the identity of cfg's workspace: the host's id (the
// editor's KGZ_WORKSPACE), the worktree root's identity (its real path, the
// machine, and the directory's device and inode: a worktree recreated at
// the same path is another one), and the base manifest (the session
// snapshot's id, else an explicit commit hash given as Base when not in
// AutoBase mode) with its how-chosen BaseLabel (or "not resolved yet" before
// a review load resolves it).
func workspaceOf(cfg Config) wire.Workspace {
	var wt string
	if !isRemoteConfig(cfg) {
		wt = worktreeID(cfg.Root)
	}
	ws := wire.Workspace{ID: os.Getenv(sock.EnvWorkspace), Worktree: wt}
	switch {
	case cfg.NoBase != "":
	case cfg.AutoBase:
		ws.BaseLabel = baseNotResolved
	case isHash(cfg.Base):
		ws.Base = cfg.Base
		ws.BaseLabel = cfg.BaseRef
		if ws.BaseLabel == "" {
			ws.BaseLabel = "host base"
		}
	case cfg.Base != "":
		ws.BaseLabel = baseNotResolved
	}
	return ws
}

func worktreeID(root string) string {
	real, err := diskguard.EvalSymlinks(root)
	if err != nil {
		return ""
	}
	fi, err := diskguard.Stat(real)
	if err != nil {
		return ""
	}
	host, _ := os.Hostname()
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00", host, real)
	if v := reflect.ValueOf(fi.Sys()); v.Kind() == reflect.Pointer && !v.IsNil() && v.Elem().Kind() == reflect.Struct {
		for _, f := range []string{"Dev", "Ino"} {
			if x := v.Elem().FieldByName(f); x.IsValid() && x.CanInterface() {
				fmt.Fprintf(h, "%v\x00", x.Interface())
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}

func isHash(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// do runs fn on the UI goroutine at the next frame and waits for it.
//
// One rule for every queued request: what the caller was told failed never
// applies. The job and the caller's deadline race for the request once
// (state): if the deadline wins, the caller is told "did not take the
// request in time" and the job, when its frame comes, does nothing; if the
// job wins, it runs (on the UI goroutine, briefly) and the caller waits for
// its answer, whatever the deadline.
func (c *Control) do(ctx context.Context, fn func(h port.Host) error) error {
	const (
		queued int32 = iota
		taken
		abandoned
	)
	var state atomic.Int32
	done := make(chan error, 1)
	w := c.w
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return wire.Errorf(wire.CodeClosed, "the editor window is closing")
	}
	w.jobs = append(w.jobs, job{
		run: func(h port.Host) {
			// a caller that gave up (its context ended: esc on a search,
			// a deadline) is told it failed; its job never runs
			if ctx.Err() != nil || !state.CompareAndSwap(queued, taken) {
				return // the caller was told it failed
			}
			done <- w.shield("control request", func() error { return fn(h) })
		},
		abort: func() { done <- wire.Errorf(wire.CodeClosed, "the editor window closed") },
	})
	w.mu.Unlock()
	w.wakeUp()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		if state.CompareAndSwap(queued, abandoned) {
			return wire.Errorf(wire.CodeClosed, "the editor window did not take the request in time (%v)", ctx.Err())
		}
		return <-done // taken: it runs now, and its answer is the true one
	}
}

// runJobs runs the requests that wait for the UI goroutine. Called from the
// frame.
func (w *Workspace) runJobs(h port.Host) { w.drain(h, &w.jobs) }

// runPosted runs what Post queued, at the top of Frame, before anything of
// the frame (as embed's own queue ran before the view's Frame): a host's
// Run of the comment key judges what the last frame painted, which the
// frame forgets before runJobs. Never at an Event: a posted job may show
// another file (an Open's show), and drained at an Event it would put a
// key typed on one file into another (mailbox design, attack 1;
// TestMailboxKeysLandInTheFileShownAtThePress fails 2 in 200 so). ui's own
// jobs (a file landing above all) stay at runJobs' place.
func (w *Workspace) runPosted(h port.Host) { w.drain(h, &w.posted) }

// drain runs and empties the queue q (w.jobs or w.posted), past the close
// gate.
func (w *Workspace) drain(h port.Host, q *[]job) {
	w.mu.Lock()
	jobs := *q
	*q = nil
	w.mu.Unlock()
	if len(jobs) == 0 {
		return
	}
	// R98: what arrived (a language server's answer, a load, an agent's or
	// a host's request, a timer's result) passes the close gate as input
	// does; once a close has decided it is dropped whole.
	if !w.gate.Enter() {
		for _, j := range jobs {
			j.abort()
		}
		return
	}
	defer w.gate.Leave()
	for _, j := range jobs {
		j.run(h)
	}
}

// job is a request waiting for the UI goroutine.
type job struct {
	run   func(h port.Host)
	abort func() // the window closed first
}

// abortJobs fails the requests still waiting; the window is closing.
func (w *Workspace) abortJobs() {
	w.mu.Lock()
	jobs := append(w.posted, w.jobs...)
	w.jobs, w.posted = nil, nil
	w.closed = true
	w.mu.Unlock()
	for _, j := range jobs {
		j.abort()
	}
}

// Show implements wire.Editor.
func (c *Control) Show(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	asked, _ := ctx.Value(askedIn{}).(bool) // the search box's (job E); a program's: not
	c.hub.Asked(r.From)
	if err := showShape(r); err != nil { // what kind and options may be asked (checks, check.go)
		return wire.ViewInfo{}, err
	}
	switch r.Kind {
	case wire.ShowReviewPlaces: // kgz review places (agentorder.go)
		return c.showPlaces(ctx, r)
	case wire.ShowReviewOrder: // kgz review order
		return c.setOrder(ctx, r)
	}
	if r.AsText {
		return c.serveReviewText(ctx, r)
	}
	// A request to show a file is asked now (workspace.go, "the order of
	// opens"), before any I/O: resolving the reference reads the disk. Its
	// "opening…" note goes however it ends; a request that shows nothing
	// (not found, no reference found) ends (End).
	//
	// Several references are a multibuffer (R62; DECISIONS.md, "dt show
	// --refs"): it is shown in the review pane's place and reads its files
	// itself, so it shows no file of the order of opens (that order is the
	// file pane's). (It is asked like any other, and ends once the
	// references are checked and are several.)
	var refs []wire.Ref
	var more bool
	if r.Kind == wire.ShowRefs {
		refs, more = gather(r.Refs, r.Text)
	}
	multi := false
	var o *Opening
	if r.Kind == wire.ShowFile || r.Kind == wire.ShowRefs || r.Kind == wire.ShowTour {
		o = c.w.Place()
		defer func() {
			if o != nil {
				o.End()
			}
		}()
	}
	var info wire.ViewInfo
	var xs []mbExcerpt
	first := "" // show --refs with no file open: the file opened first (below)
	chk := c.checks()
	switch r.Kind {
	case wire.ShowFile:
		var err error
		if info, err = chk.showFile(ctx, r); err != nil {
			return info, err
		}
	case wire.ShowRefs:
		var err error
		if info, xs, multi, err = chk.showRefs(ctx, r, refs, more); err != nil {
			return info, err
		}
		switch {
		case multi && !c.w.HasFile() && !asked:
			// no file open yet (NewEmpty): the first reference's file opens
			// as the first one, shown, and the multibuffer beside it (as when
			// the first file made the workspace; embed DECISIONS, "Serve with
			// no file open")
			first = xs[0].path
		case multi:
			o.End()
			o = nil
		}
	case wire.ShowTour:
		// a tour is a multibuffer, as several references are (one stop
		// too): its words and its stops in one results tab (tour.go)
		var err error
		if info, xs, err = chk.showTour(ctx, r); err != nil {
			return info, err
		}
		if err := c.catchUp(ctx, xs); err != nil {
			return wire.ViewInfo{}, wire.Errorf(wire.CodeBusy, "Timed out bringing in the stops' files (%v)", err)
		}
		multi = true
		if !c.w.HasFile() {
			first = xs[0].path // as several references with no file open
		}
		// with a file open, o is kept to the landing: a late tour does
		// not take the pane (Opening.Settle, below)
	case wire.ShowReview:
		info = wire.ViewInfo{ID: r.ID, Kind: wire.ShowReview}
	default:
		return info, wire.Errorf(wire.CodeUnsupported, "views of kind %q are not built", display.Safe(string(r.Kind)))
	}
	// The same ID focuses the view it named before: that view's file is
	// the one read and shown. A multibuffer is always the one asked for
	// now (its references are the request's), and never stands in for a
	// file.
	if r.ID != "" && !multi {
		c.w.mu.Lock()
		if prev, ok := c.w.views[r.ID]; ok && prev.Kind == info.Kind && (prev.Kind == wire.ShowReview || prev.Path != "") {
			info = prev
			info.Background = false // this request's own outcome
		}
		c.w.mu.Unlock()
	}
	// The file is read here, off the UI goroutine (workspace.go, "loading
	// files"); the UI goroutine only shows it, or makes it a tab only when
	// something asked later is on screen or the person used the screen
	// meanwhile ("the order of opens").
	show := o != nil && info.Kind != wire.ShowReview && info.Path != ""
	if first != "" {
		if err := o.For(first); err != nil {
			return wire.ViewInfo{}, wire.Errorf(wire.CodeNotFound, "%s could not be opened: %v", display.Safe(first), err)
		}
		if err := o.Load(ctx); err != nil {
			return wire.ViewInfo{}, openErr(first, err)
		}
	}
	if show {
		if err := o.For(info.Path); err != nil {
			return wire.ViewInfo{}, wire.Errorf(wire.CodeNotFound, "%s could not be opened: %v", display.Safe(info.Path), err)
		}
		if err := o.Load(ctx); err != nil {
			return wire.ViewInfo{}, openErr(info.Path, err)
		}
	}
	var kept *wire.ViewInfo // the view as asked, when a late Show found its file in front (Opening.Kept)
	err := c.do(ctx, func(h port.Host) error {
		w := c.w
		switch {
		case info.Kind == wire.ShowReview:
			if v := w.reviewTabOpen(); !w.held() { // keys held after a refusal stay held: only the person's press ends it
				w.toReview(h)
			} else {
				p := w.whereIs(v)
				w.setCur(p, v) // shown, the keys still held
				if w.lay.onePane && w.kside != p {
					w.kside = p
					w.settle()
					if w.shaper != nil {
						w.relayout()
					}
					w.syncFocus(h)
				}
			}
			w.say("review shown (asked from %s)", origin(r.From))
		case multi:
			if first != "" {
				if err := o.Show(h, nil); err != nil {
					return openErr(first, err)
				}
			}
			if r.Kind == wire.ShowTour {
				// late as any Show is late (wire.ViewInfo.Background): the
				// first file's own landing with no file open, else o's
				late := o.Background()
				if first == "" {
					late = o.Settle()
				}
				info.Background = late
				if err := w.openTourAs(h, r.Title, r.Tour, xs, asked, late); err != nil {
					return wire.Errorf(wire.CodeBadRequest, "no tour shown: %s", display.Safe(err.Error()))
				}
				if !late { // behind: its tab says it is ready (openTourBehind)
					w.say("Tour: %s, %d stop(s), from %s", display.SafeLine(r.Title), len(xs), origin(r.From))
				}
				break
			}
			// asked by its program: the search box's is "search"
			if err := w.openResultsFrom(h, byShow+r.From.Program, cmp.Or(r.Title, resultsTitle), xs, false, asked); err != nil {
				return wire.Errorf(wire.CodeBadRequest, "no multibuffer shown: %s", display.Safe(err.Error()))
			}
			w.say("%d references shown (asked from %s)", len(xs), origin(r.From))
		case show:
			if d := w.documentOf(info.Path); r.Hits && d != nil && d.Modified() {
				// a hit's line counts on the disk (R67, R74): never
				// mapped into unsaved text, refused at the landing
				return &unsavedHit{wire.Errorf(wire.CodeUnsupported, "%s has unsaved changes (search read from disk) — save and search again", display.Safe(info.Path)).(*wire.Error)}
			}
			t, _ := w.loadedTab(info.Path)
			if t != nil && info.Lines != nil && !t.doc.Modified() {
				// saved meanwhile (undone back to the file): the
				// disk's count again, as resolve gives it
				if n := t.doc.Buf.Snapshot().Text().LineCount(); info.Lines.From > n {
					return wire.Errorf(wire.CodeNotFound, "%s: the file has %d line(s)", display.Safe(info.Path), n)
				}
			}
			if err := o.Show(h, info.Lines); err != nil {
				return openErr(info.Path, err)
			}
			unsaved := ""
			if t != nil {
				if f := unsavedLines(t, info.Lines); f != nil {
					unsaved = f[0]
				}
			}
			if o.Kept() { // late, its file in front already: not moved (R96), nothing in the background
				asked := info
				kept = &asked // a later Show of r.ID is of the lines asked
				if info.Lines != nil {
					info.Note = strings.TrimSuffix(fmt.Sprintf("not moved to line %d: screen in use; %s", info.Lines.From, unsaved), "; ") // then the unsaved note
				}
				info.Lines = nil
				break
			}
			if unsaved != "" {
				// the agent hears what the person reads (showAt said it, or will when shown)
				info.Note = unsaved
			}
			if o.Background() {
				// something newer is on screen, or the person used it
				// meanwhile: open in its tab, not shown; the strip says
				// how to show it
				info.Background = true
				break
			}
			if unsaved == "" {
				w.say("%s shown (asked from %s)", display.Safe(wire.Ref{Path: info.Path, Lines: info.Lines}.String()), origin(r.From))
			}
		default:
			w.say("nothing to show: %s", display.Safe(info.Note))
		}
		if r.ID != "" {
			w.mu.Lock()
			w.views[r.ID] = *cmp.Or(kept, &info)
			w.mu.Unlock()
		}
		return nil
	})
	if err != nil {
		return wire.ViewInfo{}, err
	}
	if info.Background || kept != nil {
		return info, nil // the focus did not move
	}
	shown := info
	c.focus.Store(&shown)
	c.hub.Publish(wire.Event{Kind: wire.EvFocus, View: &shown})
	return info, nil
}

// bufferLines is res with its lines as asked when its file is open with
// unsaved edits: the caret goes to the buffer's lines as numbered (front,
// 2026-11-24, never mapped: R74), so the disk's count neither refuses nor
// cuts them; the landing clamps them to the buffer and says so
// (unsavedLines). Any goroutine.
func (c *Control) bufferLines(res wire.Resolved) wire.Resolved {
	if res.Ref.Lines == nil || res.Path == "" || (res.State != wire.Found && res.State != wire.OutOfRange && res.State != wire.Missing) {
		return res
	}
	_, docs := c.w.openDocs()
	if d := docs[res.Path]; d == nil || !d.Modified() {
		return res
	}
	l := *res.Ref.Lines
	l.To = max(l.To, l.From)
	res.State, res.Lines, res.Detail = wire.Found, &l, ""
	return res
}

// openErr is the control error of an open that failed. One the person
// cancelled (esc) is final (CodeCancelled), not "busy": retrying would
// open what the person turned down. A request whose context ended first
// (its deadline: a slow store) did not fail to find the file: CodeBusy,
// which a caller may retry; not CodeNotFound.
func openErr(path string, err error) error {
	switch {
	case errors.Is(err, ErrCancelled):
		return wire.Errorf(wire.CodeCancelled, "%s not shown: cancelled", display.Safe(path))
	case errors.Is(err, errClosed):
		return wire.Errorf(wire.CodeClosed, "%s not shown: the editor window closed", display.Safe(path))
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return wire.Errorf(wire.CodeBusy, "%s not shown in time: %v", display.Safe(path), err)
	}
	return wire.Errorf(wire.CodeNotFound, "%s could not be opened: %v", display.Safe(path), err)
}

// lineSpan is the byte range of lines (1-based, inclusive) in t's text now,
// clamped to the text.
func lineSpan(t *tab, l wire.LineRange) (int, int) {
	text := t.doc.Buf.Snapshot().Text()
	n := text.LineCount()
	from, to := min(max(l.From, 1), n), min(max(l.To, l.From, 1), n)
	return text.LineStart(from - 1), text.LineEnd(to - 1)
}

// Resolve implements wire.Editor.
func (c *Control) Resolve(ctx context.Context, r wire.ResolveRequest) (wire.Resolution, error) {
	c.hub.Asked(r.From)
	refs, more := gather(r.Refs, r.Text)
	var out wire.Resolution
	for _, x := range refs {
		if err := ctx.Err(); err != nil {
			return wire.Resolution{}, err
		}
		res := c.resolve(ctx, x)
		if err := ctx.Err(); err != nil {
			return wire.Resolution{}, err
		}
		out.Items = append(out.Items, res)
	}
	if more {
		out.Items = append(out.Items, wire.Resolved{State: wire.Refused, Detail: fmt.Sprintf("only the first %d references were read", wire.MaxRefs)})
	}
	return out, nil
}

// Files is dt save-all and dt discard-all (R95): the one save or the one
// discard of every file not clean, one result per file. A discard leaves
// one line in the editor naming the files. Neither closes anything.
func (c *Control) Files(ctx context.Context, r wire.FilesRequest) ([]wire.FileResult, error) {
	c.hub.Asked(r.From)
	if err := filesShape(r); err != nil {
		return nil, err
	}
	// R105: as embed's SaveAll and DiscardAll, after input under way (a
	// rename or replace across files holding the gate, R98) is taken in
	if err := c.w.InputEnded(ctx); errors.Is(err, errClosed) {
		return nil, wire.Errorf(wire.CodeClosed, "nothing done: the editor window closed")
	} else if err != nil {
		return nil, wire.Errorf(wire.CodeBusy, "nothing done: %v", err)
	}
	var docs []*view.Document
	for _, f := range c.w.CloseStates() {
		if !f.Clean() {
			docs = append(docs, f.Doc)
		}
	}
	var res []FileResult
	switch r.Do {
	case "save-all":
		res = c.w.SaveDocs(ctx, docs)
	case "discard-all":
		res = c.w.DiscardDocs(ctx, docs)
		var names []string
		for _, x := range res {
			if x.Outcome == FileDiscarded {
				names = append(names, x.Path)
			}
		}
		if len(names) > 0 {
			c.w.post(func(h port.Host) {
				c.w.say("kgz discard-all: dropped unsaved text of %s", display.SafeLine(strings.Join(names, ", ")))
				h.Invalidate()
			})
		}
	}
	out := make([]wire.FileResult, len(res))
	for i, x := range res {
		out[i] = wire.FileResult{Path: x.Path, Outcome: x.Outcome.String(), Why: x.Why}
	}
	return out, nil
}

// inputWait bounds InputEnded, as embed's inputWait bounds its SaveAll's.
const inputWait = 2 * time.Second

// InputEnded waits for input under way to be taken in, holding no lock
// (R101), within ctx and inputWait, as embed's SaveAll does (R105): above
// all a multi-file apply (rename, replace across files) holding the close
// gate (R98), so a save or discard of every file not clean after it sees
// the whole change or none of it. Past the bound it names the holds;
// errClosed once a close decided or Close began, after any wake. Off the
// UI goroutine; it blocks.
func (w *Workspace) InputEnded(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, inputWait)
	defer cancel()
	for {
		_, ok, moved := w.gate.LookOrWait()
		if ok {
			w.gate.Unlook()
		}
		switch closed := w.gate.Decided() || w.isClosed(); {
		case closed:
			return errClosed
		case ok:
			return nil
		}
		select {
		case <-moved:
		case <-ctx.Done():
			if w.gate.Decided() || w.isClosed() {
				return errClosed
			}
			if hs := w.gate.Holding(); len(hs) > 0 {
				return fmt.Errorf("still %s", strings.Join(hs, ", "))
			}
			return fmt.Errorf("input under way did not end in time (%w)", ctx.Err())
		}
	}
}

// Comment implements wire.Editor: a draft comment on the lines, as if the
// person had selected them and pressed cmd-K. It is not sent.
func (c *Control) Comment(ctx context.Context, r wire.CommentRequest) (wire.CommentInfo, error) {
	c.hub.Asked(r.From)
	body, res, err := c.checks().comment(ctx, r)
	if err != nil {
		return wire.CommentInfo{}, err
	}
	if err := c.w.Load(ctx, res.Path); err != nil {
		return wire.CommentInfo{}, openErr(res.Path, err)
	}
	var info wire.CommentInfo
	err = c.do(ctx, func(h port.Host) error {
		w := c.w
		if r.ID != "" {
			if k, ok := c.byID[r.ID]; ok {
				// A retry: answer what the first request added.
				if k.path != res.Path || k.body != body || k.lines != *res.Lines {
					return wire.Errorf(wire.CodeBadRequest, "comment id %s was used for another comment", display.Safe(clip(r.ID, 60)))
				}
				info = wire.CommentInfo{ID: k.id, Drafts: w.drafts()}
				return nil
			}
		}
		t, err := w.loadedTab(res.Path)
		if err != nil {
			return wire.Errorf(wire.CodeNotFound, "%s could not be opened: %v", display.Safe(res.Path), err)
		}
		a, b := lineSpan(t, *res.Lines)
		snap := t.doc.Buf.Snapshot()
		sel := comments.Selection{Rev: uint64(snap.Rev()), Start: a, End: b, Quote: snap.Text().Slice(a, b).String(), Line: a == b}
		v, err := w.cfg.Book.AddVia(t.path, sel, body, viaName(r.From))
		w.bookChanged()
		if err != nil {
			return wire.Errorf(wire.CodeBadRequest, "comment not added: %v", err)
		}
		w.traySel = v.ID
		info = wire.CommentInfo{ID: string(v.ID), Drafts: w.drafts()}
		if r.ID != "" {
			c.remember(r.ID, keyedComment{path: res.Path, body: body, lines: *res.Lines, id: info.ID})
		}
		w.say("Comment from %s on %s: %d in draft batch%s", origin(r.From), display.Safe(res.Path), info.Drafts, w.keySaid(CmdSend, " (%s sends)"))
		return nil
	})
	return info, err
}

// remember records a comment added under a request ID, forgetting the
// oldest beyond maxCommentIDs. UI goroutine.
func (c *Control) remember(id string, k keyedComment) {
	c.byID[id] = k
	c.idOrder = append(c.idOrder, id)
	if len(c.idOrder) > maxCommentIDs {
		delete(c.byID, c.idOrder[0])
		c.idOrder = c.idOrder[1:]
	}
}

// Subscribe implements wire.Editor.
func (c *Control) Subscribe(ctx context.Context, r wire.SubscribeRequest, fn func(wire.Event)) (func(), error) {
	return c.hub.Subscribe(ctx, r, fn)
}

// Ack implements wire.Editor.
func (c *Control) Ack(ctx context.Context, a wire.Ack) error { return c.hub.Ack(ctx, a) }

// Taken implements wire.Editor.
func (c *Control) Taken(ctx context.Context, r wire.TakenRequest) error {
	return c.hub.Taken(ctx, r)
}

func origin(o wire.Origin) string {
	s := o.Program
	if s == "" {
		s = "outside"
	}
	if o.Session != "" {
		s += " in session " + o.Session
	}
	return display.Safe(clip(s, 60))
}

// viaName is the program a comment came through, as Comment.Via keeps it:
// the first word of the program the request names ("kgz comment": "kgz"), or
// "kgz". It is untrusted: shown only through viaLabel.
func viaName(o wire.Origin) string {
	f := strings.Fields(o.Program)
	if len(f) == 0 {
		return "kgz"
	}
	return f[0][:cutAt(f[0], comments.MaxVia)]
}

// gather is the references given, then those found in text (strict), at
// most wire.MaxRefs.
func gather(refs []wire.Ref, text string) ([]wire.Ref, bool) {
	more := false
	if text != "" {
		found, m := wire.ExtractRefs(text)
		refs, more = append(refs, found...), m
	}
	if len(refs) > wire.MaxRefs {
		refs, more = refs[:wire.MaxRefs], true
	}
	return refs, more
}

// maxListed bounds the references an error of excerpts lists one by one.
const maxListed = 20

// excerpts checks the references of a multibuffer, all before anything is
// shown (R62): each must be found, and no two may name the same lines of
// one file (the same range twice, or ranges that overlap; a reference
// without lines is the whole file). Any that fails refuses the request,
// one line per reference that failed, so the editor is left as it was.
// The excerpts are in the order given, named by the workspace's name of
// the file, so two spellings of one file are one file here.
func (c *Control) excerpts(res []wire.Resolved) ([]mbExcerpt, error) {
	return excerptsOf(res, c.shortRef)
}

// excerptsOf is excerpts with short naming a reference in what it says.
func excerptsOf(res []wire.Resolved, short func(wire.Ref) string) ([]mbExcerpt, error) {
	return excerptsNamed(res, short, "references")
}

// excerptsNamed is excerptsOf, its refusal counting what (a tour's
// "stops").
func excerptsNamed(res []wire.Resolved, short func(wire.Ref) string, what string) ([]mbExcerpt, error) {
	ok, bad, code := tourcheck.CheckResolvedRefs(res, short)
	return excerptsFromChecked(len(res), ok, bad, code, what)
}

func excerptsFromChecked(total int, ok []tourcheck.CheckedRef, bad wire.TourProblems, code wire.Code, what string) ([]mbExcerpt, error) {
	if code == "" {
		xs := make([]mbExcerpt, 0, len(ok))
		for _, k := range ok {
			xs = append(xs, mbExcerpt{spec: k.Spec, path: k.Path, ranges: []mbuf.Lines{{First: k.First, Last: k.Last}}})
		}
		return xs, nil
	}
	n := len(bad)
	shown := bad
	if len(shown) > maxListed {
		shown = shown[:maxListed]
	}
	msg := fmt.Sprintf("%d of %d %s cannot be shown; nothing was shown:\n  %s", n, total, what, strings.Join(shown, "\n  "))
	if n > len(shown) {
		msg += fmt.Sprintf("\n  (and %d more)", n-len(shown))
	}
	return nil, &wire.Error{Code: code, Msg: msg}
}

// shortRef is r as a person reads it: relative to the workspace when it
// is inside it (dt sends absolute paths).
func (c *Control) shortRef(r wire.Ref) string { return shortRefIn(c.w.cfg.Root, c.w.ids == nil, r) }

// shortRefIn is shortRef for the workspace at root (remote: its paths are
// POSIX text, never this disk's).
func shortRefIn(root string, remote bool, r wire.Ref) string {
	if remote {
		if strings.HasPrefix(r.Path, "/") && !strings.ContainsRune(r.Path, 0) {
			if rel, ok := posixpath.Rel(root, r.Path, false); ok {
				r.Path = rel
			}
		}
		return r.String()
	}
	if filepath.IsAbs(r.Path) && !strings.ContainsRune(r.Path, 0) {
		p := fileid.Real(r.Path)
		if rel, err := filepath.Rel(root, p); err == nil && within(root, p) {
			r.Path = filepath.ToSlash(rel)
		}
	}
	return r.String()
}

// asErr is a failed resolution as the error Show and Comment return.
func asErr(r wire.Resolved) error {
	code := wire.CodeNotFound
	switch r.State {
	case wire.Found:
		return nil
	case wire.Outside:
		code = wire.CodeOutside
	case wire.Unsupported:
		code = wire.CodeUnsupported
	case wire.Refused:
		code = wire.CodeBadRequest
	}
	return wire.Errorf(code, "%s: %s", display.Safe(r.Ref.String()), r.Detail)
}

// resolve checks one reference against the workspace: the path is confined
// to the root after symlinks, must be a regular file of bounded size, and
// the lines must exist. Nothing is executed.
func (c *Control) resolve(ctx context.Context, r wire.Ref) wire.Resolved {
	if bad, ok := refShape(r); !ok {
		return bad
	}
	if c.w.ids == nil {
		return c.resolveRemote(ctx, r)
	}
	return resolveLocal(c.w.cfg.Root, c.w.rel, r)
}

// catchUp brings into each open document of xs' files what is on disk
// now, before a tour's stops are bound: the check read the lines named on
// disk, and an agent that wrote a file just before kgz tour must not get
// its stops bound to the buffer's older text (tours landing 2, review).
// It runs here, off the UI goroutine (R102), and keeps nothing.
func (c *Control) catchUp(ctx context.Context, xs []mbExcerpt) error {
	_, open := c.w.openDocs()
	var docs []*view.Document
	for _, x := range xs {
		if d := open[x.path]; d != nil && !slices.Contains(docs, d) {
			docs = append(docs, d)
		}
	}
	for _, d := range docs {
		d.CheckDisk()
		if d.CanMergeDisk() {
			d.MergeDisk(view.Agent)
		}
		d.WaitSave()
	}
	return ctx.Err()
}

// refShape refuses r by its text alone (ok false; bad says why).
func refShape(r wire.Ref) (bad wire.Resolved, ok bool) {
	out := wire.Resolved{Ref: r}
	if r.Path == "" {
		out.State, out.Detail = wire.Unsupported, "only PATH[:LINE[-LINE]] references are resolved; symbols are not yet"
		return out, false
	}
	if strings.ContainsRune(r.Path, 0) || len(r.Path) > 4096 {
		out.State, out.Detail = wire.Refused, "not a usable path"
		return out, false
	}
	if l := r.Lines; l != nil && (l.From < 1 || l.To < l.From) {
		// wire.ParseRef refuses these; a request built by a program may not
		out.State, out.Detail = wire.Refused, "lines are 1-based and the range must not run backwards"
		return out, false
	}
	return out, true
}

// resolveLocal is resolve on this disk for the workspace at root, name
// giving the workspace's one name for a path (Workspace.rel). It asks the
// file system: never on a UI goroutine.
func resolveLocal(root string, name func(string) (string, error), r wire.Ref) wire.Resolved {
	out := wire.Resolved{Ref: r}
	p := filepath.FromSlash(r.Path)
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	real, err := diskguard.EvalSymlinks(p)
	if err != nil {
		if os.IsNotExist(err) {
			if !within(root, fileid.Real(p)) {
				out.State, out.Detail = wire.Outside, "not inside the workspace "+display.Safe(root)
				return out
			}
			out.State, out.Detail = wire.Missing, "no such file"
			if name, err := name(p); err == nil {
				out.Path = name // an open buffer may still hold it (bufferLines)
			}
			return out
		}
		out.State, out.Detail = wire.Refused, display.Safe(err.Error())
		return out
	}
	if !within(root, real) {
		out.State, out.Detail = wire.Outside, "not inside the workspace "+display.Safe(root)
		return out
	}
	fi, err := diskguard.Stat(real)
	switch {
	case err != nil:
		out.State, out.Detail = wire.Refused, display.Safe(err.Error())
		return out
	case !fi.Mode().IsRegular():
		out.State, out.Detail = wire.Refused, "not a regular file"
		return out
	case fi.Size() > maxResolveBytes:
		out.State, out.Detail = wire.Refused, fmt.Sprintf("larger than %d MiB", maxResolveBytes>>20)
		return out
	}
	// The workspace's one name for the file (rel): what a tab, an excerpt
	// or a comment of it is keyed by, whatever spelling was asked for.
	if name, err := name(p); err == nil {
		out.Path = name
	} else {
		rel, _ := filepath.Rel(root, real)
		out.Path = filepath.ToSlash(rel)
	}
	f, err := diskguard.Open(real)
	if err != nil {
		out.State, out.Detail = wire.Refused, display.Safe(err.Error())
		return out
	}
	defer f.Close()
	n, err := countLines(io.LimitReader(f, maxResolveBytes+1))
	if err != nil {
		out.State, out.Detail = wire.Refused, display.Safe(err.Error())
		return out
	}
	out.Total = n
	if r.Lines != nil {
		if r.Lines.From > n {
			out.State, out.Detail = wire.OutOfRange, fmt.Sprintf("the file has %d line(s)", n)
			return out
		}
		l := *r.Lines
		if l.To > n {
			l.To = n
			out.Detail = fmt.Sprintf("the file has %d line(s); the range was cut there", n)
		}
		out.Lines = &l
	}
	out.State = wire.Found
	return out
}

// readText is the text of the workspace's file name (its workspace name,
// as resolve gives it), or nil if it is over max bytes or cannot be read:
// an open document's text now (what its excerpts show, unsaved edits
// included), else the disk's or the remote store's. Off the UI goroutine
// (R102).
func (c *Control) readText(ctx context.Context, name string, max int64) []byte {
	if _, open := c.w.openDocs(); open[name] != nil {
		t := open[name].Buf.Snapshot().Text()
		if int64(t.Len()) > max {
			return nil
		}
		return []byte(t.String())
	}
	p := c.w.storePath(name)
	id, err := c.w.cfg.Store.Stat(ctx, p)
	if err != nil || !id.Exists || id.Size > max {
		return nil
	}
	b, _, err := c.w.cfg.Store.Read(ctx, p)
	if err != nil || int64(len(b)) > max {
		return nil
	}
	return b
}

// resolveRemote resolves r using POSIX path confinement and c.w.cfg.Store
// without ever touching the local filesystem (no EvalSymlinks, os.Stat,
// os.Open, or fileid.Real).
func (c *Control) resolveRemote(ctx context.Context, r wire.Ref) wire.Resolved {
	return resolveRemoteIn(ctx, c.w.cfg.Root, c.w.cfg.Store, r)
}

// resolveRemoteIn is resolveRemote for the remote workspace at root whose
// files store holds.
func resolveRemoteIn(ctx context.Context, root string, store filestore.Store, r wire.Ref) wire.Resolved {
	out := wire.Resolved{Ref: r}
	root = path.Clean(filepath.ToSlash(root))
	rel, ok := posixpath.Rel(root, r.Path, false)
	if !ok {
		out.State, out.Detail = wire.Outside, "not inside the workspace "+display.Safe(root)
		return out
	}
	storePath := posixpath.Join(root, rel)
	if ctx == nil {
		ctx = context.Background()
	}
	id, err := store.Stat(ctx, storePath)
	switch {
	case errors.Is(err, wire.ErrOutside):
		out.State, out.Detail = wire.Outside, "not inside the workspace "+display.Safe(root)
		return out
	case errors.Is(err, filestore.ErrNotRegular):
		out.State, out.Detail = wire.Refused, "not a regular file"
		return out
	case err != nil:
		out.State, out.Detail = wire.Refused, display.Safe(err.Error())
		return out
	case !id.Exists:
		out.State, out.Detail = wire.Missing, "no such file"
		out.Path = rel
		return out
	case id.Kind != filestore.Absent && id.Kind != filestore.Regular:
		out.State, out.Detail = wire.Refused, "not a regular file"
		return out
	case id.Size > maxResolveBytes:
		out.State, out.Detail = wire.Refused, fmt.Sprintf("larger than %d MiB", maxResolveBytes>>20)
		return out
	}
	data, readID, err := store.Read(ctx, storePath)
	switch {
	case errors.Is(err, wire.ErrOutside):
		out.State, out.Detail = wire.Outside, "not inside the workspace "+display.Safe(root)
		return out
	case errors.Is(err, filestore.ErrNotRegular):
		out.State, out.Detail = wire.Refused, "not a regular file"
		return out
	case err != nil:
		out.State, out.Detail = wire.Refused, display.Safe(err.Error())
		return out
	case !readID.Exists:
		out.State, out.Detail = wire.Missing, "no such file"
		out.Path = rel
		return out
	}
	if len(data) > maxResolveBytes {
		out.State, out.Detail = wire.Refused, fmt.Sprintf("larger than %d MiB", maxResolveBytes>>20)
		return out
	}
	n := bytes.Count(data, []byte{'\n'}) + 1
	out.Path = rel
	out.Total = n
	if r.Lines != nil {
		if r.Lines.From > n {
			out.State, out.Detail = wire.OutOfRange, fmt.Sprintf("the file has %d line(s)", n)
			return out
		}
		l := *r.Lines
		if l.To > n {
			l.To = n
			out.Detail = fmt.Sprintf("the file has %d line(s); the range was cut there", n)
		}
		out.Lines = &l
	}
	out.State = wire.Found
	return out
}

// within reports whether p is root or under it (both cleaned, real paths).
func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// countLines counts lines as the buffer does (rope.LineCount): one more
// than the newlines, so a final newline starts an empty last line.
func countLines(r io.Reader) (int, error) {
	buf := make([]byte, 64<<10)
	n := 1
	for {
		k, err := r.Read(buf)
		n += bytes.Count(buf[:k], []byte{'\n'})
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return 0, err
		}
	}
}

// Root is the workspace directory the control serves (for the server half
// that builds its lookup service).
func (c *Control) Root() string { return c.w.cfg.Root }

// Unsaved is an open file with edits not saved: its workspace name and the
// buffer's text when listed.
type Unsaved struct {
	Path string
	Text *buffer.Snapshot
}

// Unsaved lists the open files with unsaved edits, sorted by name. Any
// goroutine; it does not wait for a frame (the lookup feed asks before
// every query, also from a window with no frames running).
func (c *Control) Unsaved() []Unsaved {
	names, docs := c.w.openDocs()
	var out []Unsaved
	for _, name := range names {
		if d := docs[name]; d.Modified() {
			out = append(out, Unsaved{name, d.Buf.Snapshot()})
		}
	}
	return out
}

// unsavedHit is Show's refusal of one search hit into a file with unsaved
// edits (R74's rule for disk lines): recognised by its type, never by its
// code; it crosses the channel as the *wire.Error it wraps.
type unsavedHit struct{ e *wire.Error }

func (u *unsavedHit) Error() string { return u.e.Error() }
func (u *unsavedHit) Unwrap() error { return u.e }
