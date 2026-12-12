package ui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"
	"weak"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// Inline git blame on the caret's line after rest:
//   - Whole-file `git blame --incremental` at HEAD under R104 guards (review/gitlist),
//     run off the UI thread once per (file, HEAD) and cached (LRU cap blameCacheMax).
//   - Mapped onto live buffer lines via the whole-file diff: when the file's
//     change-marks base blob matches HEAD's blob (t.chg.key == entry.blobID),
//     blame shares t.chg's diff with zero extra work. When Base != HEAD and
//     this file has commits since Base (or chgOn is false), blame never diffs
//     on keystrokes: it computes one HEAD diff off the UI thread only after
//     the caret rests.
//   - No new timer: rest delay uses the workspace frame clock (w.now) and the
//     existing Host.InvalidateAt tick. Per-frame UI cost is returning one
//     already-formatted Tail string for one line.

const (
	blameRest     = 700 * time.Millisecond
	blameCacheMax = 32
	blameMaxBytes = gitlist.DefaultBlameMaxBytes // 2 MiB size bound
)

type blameAim struct {
	tab  *tab
	ed   *view.Editor
	line int
	off  int
	rev  buffer.Rev
}

type blameEntry struct {
	path      string
	looked    uint64 // w.chgLook when last verified against HEAD
	reloads   uint64 // tab.chg.reloads when last verified against HEAD
	opened    uint64 // tab.blameOpen when last verified against HEAD: a view opened since re-checks once
	rest      uint64 // blameState.restSeq the last HEAD check started at: a later rest re-checks once
	head      string
	blobID    string
	blame     *gitlist.Blame
	headText  []byte // LF-normalized HEAD text when needed (dropped for hidden local/remote tabs)
	notInHead bool   // new/untracked file inside a git repo -> "Uncommitted"
	noBlame   bool   // over size bound, binary, or unreadable -> show nothing

	diffRev       buffer.Rev                  // used only when t.chg doesn't share HEAD's blob
	diffBuf       weak.Pointer[buffer.Buffer] // the buffer diffRev counts in: a reopened file's new buffer restarts at Rev 0
	diffSpans     []chgRange
	diffBaseLines [][2]int
	diffValid     bool
	used          uint64
}

type blameResult struct {
	seq           uint64
	path          string
	looked        uint64
	reloads       uint64
	opened        uint64 // tab.blameOpen at the job's start: a view opened since makes the result stale
	rest          uint64 // blameState.restSeq at the job's start
	diffOnly      bool
	diffRev       buffer.Rev
	diffBuf       weak.Pointer[buffer.Buffer]
	diffSpans     []chgRange
	diffBaseLines [][2]int
	diffOK        bool

	notRepo   bool
	cancelled bool
	blame     *gitlist.Blame
	headLF    []byte
	binary    bool
	err       error
}

type blameState struct {
	off        bool // toggled by CmdToggleBlame; false = on by default
	aim        blameAim
	aimReloads uint64    // aim.tab.chg.reloads last observed on aim
	at         time.Time // frame clock when aim last changed
	rested     bool      // true once w.now - at >= blameRest
	text       string    // formatted tail for aim (one string for one line)

	notRepoLook uint64 // w.chgLook when workspace was confirmed outside git
	entries     map[string]*blameEntry
	useSeq      uint64
	openSeq     uint64 // counts file views opened (addTab): tab.blameOpen
	restSeq     uint64 // counts rests (moving -> rested): a HEAD check started before a rest does not answer it

	running    bool
	runSeq     uint64
	runPath    string
	runLook    uint64
	runReloads uint64
	runOpened  uint64 // tab.blameOpen the running job started at
	runDiff    bool
	runRev     buffer.Rev
	cancel     context.CancelFunc
	res        *blameResult
	listerMu   sync.Mutex
	lister     *gitlist.Lister // lazy, closed in Workspace.Close
	listerEnd  bool            // closed: no more is made (a review paint's read after Close)
}

// blameAvailable reports whether git blame can run for this workspace: locally
// on a local workspace root, or remotely through Config.Blame. A remote
// workspace or custom ReviewLoad host without Config.Blame runs no local git.
func (w *Workspace) blameAvailable() bool {
	if w.cfg.Blame != nil {
		return true
	}
	return !w.cfg.Remote && w.cfg.ReviewLoad == nil && w.cfg.Root != ""
}

// blameBusy reports whether a blame or blame-diff job is in flight or has a
// result not yet taken by stepBlame.
func (w *Workspace) blameBusy() bool {
	if w.blame.running {
		return true
	}
	w.mu.Lock()
	has := w.blame.res != nil
	w.mu.Unlock()
	return has
}

// toggleBlame implements CmdToggleBlame ("Toggle Git Blame").
func (w *Workspace) toggleBlame(h port.Host) bool {
	b := &w.blame
	b.off = !b.off
	if b.off {
		b.text = ""
		b.rested = false
		w.cancelBlame()
		w.say("Git blame off")
	} else {
		// Appear promptly on the line the caret is already resting on.
		b.aim = w.blameAimNow()
		b.aimReloads = 0
		if b.aim.tab != nil {
			b.aimReloads = b.aim.tab.chg.reloads
		}
		b.at = w.now.Add(-blameRest)
		b.rested = false
		b.text = ""
		w.say("Git blame on")
	}
	h.Invalidate()
	return true
}

// stampReviewBlame marks each file a live review excerpt shows as opened
// again (addTab of the review's view), so its blame re-checks HEAD once on
// rest.
func (w *Workspace) stampReviewBlame() {
	if w.rv.code.src == nil {
		return
	}
	b := &w.blame
	b.openSeq++
	for _, t := range w.tabs {
		if w.rv.code.src.Shows(t.doc) {
			t.blameOpen = b.openSeq
		}
	}
}

func (w *Workspace) cancelBlame() {
	b := &w.blame
	if b.cancel != nil {
		b.cancel()
		b.cancel = nil
	}
	b.running = false
	b.runPath = ""
	b.runDiff = false
}

// closeBlame ends the lazy gitlist.Lister after bg.Wait in Workspace.Close.
func (w *Workspace) closeBlame() {
	b := &w.blame
	b.listerMu.Lock()
	l := b.lister
	b.lister, b.listerEnd = nil, true
	b.listerMu.Unlock()
	if l != nil {
		_ = l.Close()
	}
}

func (w *Workspace) blameLister(ctx context.Context) (*gitlist.Lister, error) {
	b := &w.blame
	b.listerMu.Lock()
	l, end := b.lister, b.listerEnd
	b.listerMu.Unlock()
	if l != nil {
		return l, nil
	}
	if end {
		return nil, &gitlist.Error{Kind: gitlist.Closed, Call: "git cat-file"}
	}
	nl, err := gitlist.New(ctx, w.cfg.Root, gitlist.Options{})
	if err != nil {
		return nil, err
	}
	b.listerMu.Lock()
	if b.listerEnd {
		b.listerMu.Unlock()
		_ = nl.Close()
		return nil, &gitlist.Error{Kind: gitlist.Closed, Call: "git cat-file"}
	}
	if b.lister == nil {
		b.lister = nl
		b.listerMu.Unlock()
		return nl, nil
	}
	existing := b.lister
	b.listerMu.Unlock()
	_ = nl.Close()
	return existing, nil
}

// blameAimNow returns the focused file tab or review code excerpt and its
// caret's line and offset. Read-only outside files (stdlib, module cache)
// return a zero aim so nothing is shown or queried for them.
func (w *Workspace) blameAimNow() blameAim {
	switch {
	case w.focusIs(kindFile):
		t := w.focusedFile()
		ed := w.focusedEditor()
		if t == nil || ed == nil || w.isLib(t.path) {
			return blameAim{}
		}
		snap := t.doc.Buf.Snapshot()
		off := clampOff(ed.Selections().Main().Head, snap.Text().Len())
		return blameAim{tab: t, ed: ed, line: snap.Text().OffsetToPoint(off).Line, off: off, rev: snap.Rev()}

	case w.focusIs(kindReview) && w.rv.code.list != nil && !w.gitUp():
		id, ed := w.rv.code.list.Focused()
		if id == 0 || ed == nil {
			return blameAim{}
		}
		p := w.rv.code.src.Current().PathOf(id)
		if p == "" || w.isLib(p) {
			return blameAim{}
		}
		t := w.tabs[p]
		if t == nil || ed.Doc != t.doc {
			return blameAim{}
		}
		snap := t.doc.Buf.Snapshot()
		off := clampOff(ed.Selections().Main().Head, snap.Text().Len())
		return blameAim{tab: t, ed: ed, line: snap.Text().OffsetToPoint(off).Line, off: off, rev: snap.Rev()}
	}
	return blameAim{}
}

func clampOff(off, n int) int {
	if off < 0 {
		return 0
	}
	if off > n {
		return n
	}
	return off
}

// diskReloaded reports whether t has an in-flight or just-landed disk reload/merge
// since aimReloads (so a buffer rev change in stepBlame is from disk, not human typing).
func diskReloaded(t *tab, aimReloads uint64) bool {
	if t.chg.reloads != aimReloads || t.doc.Busy() {
		return true
	}
	hash, _ := t.doc.SeenHash()
	return hash != t.seen
}

// testBlameStep, when set (tests), runs as stepBlame returns.
var testBlameStep func()

// stepBlame advances blame state on the UI goroutine before painting a frame.
// The host is called outside blame's guard: a fault there is the host's (R100).
func (w *Workspace) stepBlame(h port.Host) {
	if wake := w.stepBlameGuarded(); !wake.IsZero() && h != nil {
		h.InvalidateAt(wake)
	}
}

// stepBlameGuarded runs stepBlameIn; blame is decoration, so a fault in it
// costs the label, not the frame (outside Strict).
func (w *Workspace) stepBlameGuarded() (wake time.Time) {
	b := &w.blame
	if !w.cfg.Strict {
		defer safego.Catch("git blame", func(what string, r any, stack []byte) {
			wake = time.Time{}
			b.off, b.rested, b.text = true, false, ""
			w.cancelBlame()
			b.runSeq++ // what the cancelled job sends back is stale
			w.mu.Lock()
			b.res = nil
			w.mu.Unlock()
			display.Logf("ui: internal error in %s, blame turned off: %v\n%s", what, r, display.Lines(stack))
			w.say("Git blame off: internal error")
		})
	}
	if testBlameStep != nil {
		defer testBlameStep()
	}
	return w.stepBlameIn()
}

// stepBlameIn is stepBlame's own work; wake is when the next frame is due.
func (w *Workspace) stepBlameIn() (wake time.Time) {
	b := &w.blame
	w.takeBlameResult()
	if b.off || !w.blameAvailable() {
		b.text = ""
		return
	}
	w.trimBlameHeadText()

	aim := w.blameAimNow()
	if aim != b.aim {
		sameView := aim.tab != nil && b.aim.tab == aim.tab && b.aim.ed == aim.ed
		if b.rested && sameView && diskReloaded(aim.tab, b.aimReloads) {
			// A disk reload/merge (e.g. git checkout) updated the buffer while
			// the caret was already resting: follow the new rev without
			// resetting the rest timer.
			b.aim = aim
			b.aimReloads = aim.tab.chg.reloads
		} else {
			sameFile := aim.tab != nil && b.aim.tab != nil && aim.tab.path == b.aim.tab.path
			b.aim = aim
			b.aimReloads = 0
			if aim.tab != nil {
				b.aimReloads = aim.tab.chg.reloads
			}
			b.at = w.now
			b.rested = false
			b.text = ""
			if b.running && !sameFile {
				w.cancelBlame()
			}
			if aim.tab != nil && b.notRepoLook != w.chgLook {
				wake = w.now.Add(blameRest)
			}
			return
		}
	} else if aim.tab != nil {
		b.aimReloads = aim.tab.chg.reloads
	}
	if aim.tab == nil || b.notRepoLook == w.chgLook {
		b.text = ""
		return
	}
	if !b.rested {
		if b.at.IsZero() || w.now.Before(b.at) {
			b.at = w.now
		}
		if w.now.Sub(b.at) < blameRest {
			wake = b.at.Add(blameRest)
			return
		}
		b.rested = true
		b.restSeq++
	}

	t := aim.tab
	snap := t.doc.Buf.Snapshot()
	if snap.Text().Len() > int(blameMaxBytes) || isBinarySnap(snap) {
		b.text = ""
		return
	}

	e := b.entries[t.path]
	// Refresh on change-marks signals (chgLook, t.chg.reloads), once after a
	// view of the file opens (reopen or split: HEAD may have moved, a past
	// noBlame may no longer hold, a host blame skips the rest check), plus at
	// most one cheap HEAD check per rest, started at or after the rest began
	// (never per frame while resting/blinking). A check already running when
	// a rest begins (an edit, a caret move or a closed split keeps it) lands,
	// but does not answer that rest: HEAD may have moved since it started, so
	// it is checked again (cheap when unchanged) before anything is painted.
	needCheck := e == nil || e.looked != w.chgLook || e.reloads != t.chg.reloads || e.opened != t.blameOpen ||
		(w.cfg.Blame == nil && !e.noBlame && e.rest != b.restSeq)
	if needCheck {
		if !b.running || b.runPath != t.path || b.runDiff || b.runLook != w.chgLook || b.runReloads != t.chg.reloads || b.runOpened != t.blameOpen {
			w.startBlameJob(t, e, snap)
		}
		return
	}
	if b.running && b.runPath == t.path && !b.runDiff {
		// A HEAD check for this file is in flight (HEAD may have moved): paint
		// nothing new from the entry it may replace (text already shown stays);
		// its result wakes us.
		return
	}
	b.useSeq++
	e.used = b.useSeq

	if e.noBlame {
		b.text = ""
		return
	}
	if e.notInHead {
		if isTrailingEmptyLine(snap.Text(), aim.line) {
			b.text = ""
			return
		}
		b.text = "Uncommitted"
		return
	}

	// Shared diff path: when Base's text blob equals HEAD's blob, reuse tab.chg's
	// whole-file diff without running a second diff.
	sharedBlob := !t.chg.noBase && t.chg.key != "" && t.chg.key == e.blobID
	if sharedBlob {
		if t.chg.diffed == aim.rev && t.chg.rev == aim.rev && !t.chg.running {
			e.headText = nil // tab.chg owns the diff; drop any cached HEAD bytes
			b.text = formatLineBlame(e.blame, snap.Text(), t.chg.spans, t.chg.gitLines, aim.line, w.now)
			return
		}
		if t.chg.running && t.chg.diffed == aim.rev {
			// tab.chg is already diffing this revision; wait for it to wake us.
			return
		}
	}

	// Non-shared path (Base != HEAD and file has commits since Base, or chgOn
	// is false, or file > chgLiveMax): diff once on rest, never on keystrokes.
	if e.diffValid && e.diffRev == aim.rev && e.diffBuf == weak.Make(t.doc.Buf) {
		b.text = formatLineBlame(e.blame, snap.Text(), e.diffSpans, e.diffBaseLines, aim.line, w.now)
		return
	}
	if w.cfg.Blame != nil && e.headText == nil && e.blobID != "" {
		b.text = ""
		return
	}
	if !b.running || b.runPath != t.path || !b.runDiff || b.runRev != aim.rev {
		w.startBlameDiffJob(t, e, snap)
	}
	return
}

func (w *Workspace) takeBlameResult() {
	b := &w.blame
	w.mu.Lock()
	res := b.res
	b.res = nil
	w.mu.Unlock()
	if res == nil || res.seq != b.runSeq {
		return
	}
	b.running, b.cancel, b.runPath, b.runDiff = false, nil, "", false
	if res.cancelled {
		return
	}
	if res.looked != w.chgLook {
		return
	}
	if t := w.tabs[res.path]; t != nil && (res.reloads != t.chg.reloads || res.opened != t.blameOpen) {
		return
	}
	if res.notRepo {
		b.notRepoLook = res.looked
		b.text = ""
		return
	}
	if b.entries == nil {
		b.entries = map[string]*blameEntry{}
	}
	e := b.entries[res.path]
	if res.err != nil {
		// Record failure for this look/rev so a broken git or remote does not
		// spin-retry on every frame; retries on the next chgLook or edit.
		if res.diffOnly {
			if e != nil {
				e.diffRev, e.diffValid = res.diffRev, false
				e.noBlame = true
			}
			return
		}
		if e == nil {
			e = &blameEntry{path: res.path}
			b.entries[res.path] = e
		}
		b.useSeq++
		e.used = b.useSeq
		e.looked = res.looked
		e.reloads = res.reloads
		e.opened = res.opened
		e.rest = res.rest
		e.noBlame = true
		w.evictBlameCache()
		return
	}
	if res.diffOnly {
		if e != nil {
			if res.headLF != nil && len(res.headLF) <= chgLiveMax {
				e.headText = res.headLF
			}
			if res.binary {
				e.noBlame = true
			} else if res.diffOK {
				e.diffRev, e.diffBuf, e.diffSpans, e.diffBaseLines, e.diffValid = res.diffRev, res.diffBuf, res.diffSpans, res.diffBaseLines, true
			}
		}
		return
	}
	if e == nil {
		e = &blameEntry{path: res.path}
		b.entries[res.path] = e
	}
	b.useSeq++
	e.used = b.useSeq
	e.looked = res.looked
	e.reloads = res.reloads
	e.opened = res.opened
	e.rest = res.rest
	w.evictBlameCache()
	bl := res.blame
	if bl == nil {
		e.noBlame = true
		return
	}
	if bl.Unchanged && e.head == bl.Head && e.blobID == bl.BlobID {
		// HEAD and blob did not change: keep existing blame and diff cache.
		return
	}
	e.head = bl.Head
	e.blobID = bl.BlobID
	e.notInHead = bl.NotInHead
	e.noBlame = bl.TooBig || bl.Binary || res.binary
	e.blame = bl
	e.diffValid = false
	e.diffSpans = nil
	e.diffBaseLines = nil
	maxKeep := chgLiveMax
	if w.cfg.Blame != nil {
		// Remote has no local blob store: keep up to blameMaxBytes (2 MiB) for
		// the active tab; trimBlameHeadText drops it when switching away.
		maxKeep = int(blameMaxBytes)
	}
	switch {
	case res.headLF != nil && len(res.headLF) <= maxKeep:
		e.headText = res.headLF
	case bl.BlobID != "" && len(bl.Lines) == 0 && !bl.NotInHead && !bl.TooBig && !bl.Binary:
		e.headText = []byte{} // committed 0-byte file: empty base, not dropped
	default:
		e.headText = nil
	}
	if res.diffOK {
		e.diffRev, e.diffBuf, e.diffSpans, e.diffBaseLines, e.diffValid = res.diffRev, res.diffBuf, res.diffSpans, res.diffBaseLines, true
	}
}

func (w *Workspace) evictBlameCache() {
	b := &w.blame
	for len(b.entries) > blameCacheMax {
		var oldestKey string
		var oldestUse uint64
		for k, e := range b.entries {
			if oldestKey == "" || e.used < oldestUse {
				oldestKey, oldestUse = k, e.used
			}
		}
		delete(b.entries, oldestKey)
	}
}

func (w *Workspace) trimBlameHeadText() {
	for p, e := range w.blame.entries {
		if len(e.headText) == 0 {
			continue
		}
		if w.cfg.Blame != nil && len(e.headText) <= chgLiveMax {
			continue
		}
		t := w.tabs[p]
		if t == nil || (!w.sideShows(t) && w.blame.aim.tab != t) {
			e.headText = nil
			if w.cfg.Blame != nil {
				// Remote has no local blob store: if this >512 KiB file is
				// revisited later, re-fetch its HEAD text once on rest.
				e.head, e.blobID = "", ""
				e.looked = w.chgLook - 1
			}
		}
	}
}

func (w *Workspace) spawnBlame(what, path string, looked, reloads uint64, diffOnly bool, rev buffer.Rev, fn func(context.Context, *blameResult)) {
	w.cancelBlame()
	b := &w.blame
	ctx, cancel := context.WithCancel(w.life)
	b.runSeq++
	seq := b.runSeq
	b.running, b.runPath, b.runLook, b.runReloads, b.runDiff, b.runRev, b.cancel = true, path, looked, reloads, diffOnly, rev, cancel

	w.spawnLayer("blame", what, func() {
		defer cancel()
		r := &blameResult{seq: seq, path: path, looked: looked, reloads: reloads, diffOnly: diffOnly, diffRev: rev}
		defer func() {
			if ctx.Err() != nil {
				r.cancelled = true
			}
			w.mu.Lock()
			if b.res == nil || r.seq >= b.res.seq {
				b.res = r
			}
			w.mu.Unlock()
			w.wakeUp()
		}()
		fn(ctx, r)
	})
}

func (w *Workspace) startBlameJob(t *tab, prev *blameEntry, snap *buffer.Snapshot) {
	path := t.path
	chgKey := ""
	if !t.chg.noBase {
		chgKey = t.chg.key
	}
	var prevHead, prevBlob string
	if prev != nil && !prev.notInHead && !prev.noBlame {
		prevHead, prevBlob = prev.head, prev.blobID
	}
	remoteFn := w.cfg.Blame
	buf, opened := weak.Make(t.doc.Buf), t.blameOpen

	rest := w.blame.restSeq

	defer func() { w.blame.runOpened = opened }()
	w.spawnBlame("git blame", path, w.chgLook, t.chg.reloads, false, snap.Rev(), func(ctx context.Context, r *blameResult) {
		r.diffBuf, r.opened, r.rest = buf, opened, rest
		var bl *gitlist.Blame
		var err error
		if remoteFn != nil {
			// Remote: always ask for text unless unchanged, since remote has no local chgKey.
			bl, err = remoteFn(ctx, path, blameMaxBytes, true, prevHead, prevBlob)
			if err != nil {
				r.err = err
				return
			}
			if bl != nil && bl.NotRepo {
				r.notRepo = true
				return
			}
		} else {
			l, lerr := w.blameLister(ctx)
			if lerr != nil {
				if gitlist.KindOf(lerr) == gitlist.NotRepo {
					r.notRepo = true
					return
				}
				r.err = lerr
				return
			}
			// Request HEAD text only when we might not share t.chg's base blob.
			wantText := chgKey == ""
			bl, err = l.BlameIfChanged(ctx, "", path, blameMaxBytes, wantText, prevHead, prevBlob)
			if err != nil {
				r.err = err
				return
			}
			if bl != nil && !bl.Unchanged && !bl.NotInHead && !bl.TooBig && !bl.Binary && bl.BlobID != "" && bl.BlobID != chgKey && bl.HeadText == nil {
				data, berr := l.Blob(ctx, bl.BlobID, blameMaxBytes)
				if berr != nil {
					r.err = berr
					return
				}
				bl.HeadText = data
			}
		}

		r.blame = bl
		if bl == nil || bl.Unchanged || bl.NotInHead || bl.TooBig || bl.Binary {
			return
		}
		if len(bl.HeadText) > 0 {
			lf, noText := chgText(bl.HeadText)
			bl.HeadText = nil
			if noText {
				r.binary = true
				return
			}
			r.headLF = lf
			spans, _, baseLines, ok := chgDiffGit(ctx, lf, snap)
			r.diffRev, r.diffSpans, r.diffBaseLines, r.diffOK = snap.Rev(), spans, baseLines, ok
		} else if bl.BlobID != "" && bl.BlobID != chgKey {
			// Empty file at HEAD (0 bytes): diff against empty base.
			spans, _, baseLines, ok := chgDiffGit(ctx, nil, snap)
			r.diffRev, r.diffSpans, r.diffBaseLines, r.diffOK = snap.Rev(), spans, baseLines, ok
		}
	})
}

func (w *Workspace) startBlameDiffJob(t *tab, e *blameEntry, snap *buffer.Snapshot) {
	blobID := e.blobID
	headLF := e.headText
	buf, opened := weak.Make(t.doc.Buf), t.blameOpen

	w.spawnBlame("git blame diff", t.path, e.looked, e.reloads, true, snap.Rev(), func(ctx context.Context, r *blameResult) {
		r.diffBuf, r.opened = buf, opened
		if headLF == nil && blobID != "" {
			l, lerr := w.blameLister(ctx)
			if lerr != nil {
				r.err = lerr
				return
			}
			raw, err := l.Blob(ctx, blobID, blameMaxBytes)
			if err != nil {
				r.err = err
				return
			}
			if len(raw) > 0 {
				var noText bool
				headLF, noText = chgText(raw)
				if noText {
					r.binary = true
					return
				}
				r.headLF = headLF
			}
		}
		spans, _, baseLines, ok := chgDiffGit(ctx, headLF, snap)
		r.diffSpans, r.diffBaseLines, r.diffOK = spans, baseLines, ok
	})
}

// blameDecor returns the single faint Tail decoration for ed's caret line when
// blame is active and rested on ed. O(1) on the UI thread per frame.
func (w *Workspace) blameDecor(t *tab, ed *view.Editor, snap *buffer.Snapshot, from, to int) (decor.Span, bool) {
	b := &w.blame
	if b.off || !b.rested || b.text == "" || b.aim.tab != t || b.aim.ed != ed || b.aim.rev != snap.Rev() {
		return decor.Span{}, false
	}
	text := snap.Text()
	if b.aim.line < 0 || b.aim.line >= text.LineCount() {
		return decor.Span{}, false
	}
	ls, le := text.LineStart(b.aim.line), text.LineEnd(b.aim.line)
	if le < from || ls > to {
		return decor.Span{}, false
	}
	return decor.Span{From: le, To: le, Tail: b.text}, true
}

// blameDecorReview is blameDecor for a live excerpt in the review's code view.
func (w *Workspace) blameDecorReview(t *tab, it *view.TextItem, snap *buffer.Snapshot, from, to int) (decor.Span, bool) {
	b := &w.blame
	if b.off || !b.rested || b.text == "" || b.aim.tab != t || b.aim.rev != snap.Rev() || w.rv.code.list == nil {
		return decor.Span{}, false
	}
	id, ed := w.rv.code.list.Focused()
	if id == 0 || ed != b.aim.ed {
		return decor.Span{}, false
	}
	if it.Window != nil {
		if win, ok := it.Window(snap); ok && (b.aim.line < win.First || b.aim.line > win.Last) {
			return decor.Span{}, false
		}
	}
	return w.blameDecor(t, ed, snap, from, to)
}

func isTrailingEmptyLine(text rope.Rope, line int) bool {
	if line <= 0 || line != text.LineCount()-1 {
		return false
	}
	return text.LineStart(line) == text.Len()
}

var errHeadFull = errors.New("head full")

type headWriter struct {
	buf [8000]byte
	n   int
}

func (h *headWriter) Write(p []byte) (int, error) {
	k := copy(h.buf[h.n:], p)
	h.n += k
	if h.n >= len(h.buf) {
		return k, errHeadFull
	}
	return len(p), nil
}

func (h *headWriter) WriteString(s string) (int, error) {
	k := copy(h.buf[h.n:], s)
	h.n += k
	if h.n >= len(h.buf) {
		return k, errHeadFull
	}
	return len(s), nil
}

// isBinarySnap judges snap by the change set's rule (NUL in the first 8000 raw
// bytes, before any BOM is stripped), reading at most 8000 encoded bytes.
func isBinarySnap(snap *buffer.Snapshot) bool {
	var hw headWriter
	if err := snap.Encode(&hw); err != nil && !errors.Is(err, errHeadFull) {
		return false
	}
	return changeset.IsBinary(hw.buf[:hw.n])
}

// isBinaryRope is kept only for tests (ui/utf8cut_test.go, ui/zz_b4_marks_test.go).
func isBinaryRope(text rope.Rope) bool {
	n := text.Len()
	if n == 0 {
		return false
	}
	return changeset.IsBinary([]byte(text.Slice(0, text.ClipOffset(min(n, 8000), rope.Left)).String()))
}

func formatLineBlame(bl *gitlist.Blame, text rope.Rope, spans []chgRange, baseLines [][2]int, bufLine int, now time.Time) string {
	if bl == nil || bufLine < 0 || bufLine >= text.LineCount() || isTrailingEmptyLine(text, bufLine) {
		return ""
	}
	headLine, changed := mapBufLineToBase(text, spans, baseLines, bufLine)
	if changed {
		return "Uncommitted"
	}
	if len(bl.Lines) == 0 {
		return "" // committed 0-byte file, unchanged
	}
	if headLine < 0 || headLine >= len(bl.Lines) {
		return "Uncommitted"
	}
	ci := bl.Lines[headLine]
	if ci == 0 || int(ci) >= len(bl.Commits) {
		return ""
	}
	return formatBlameCommit(bl.Commits[ci], now)
}

func formatBlameCommit(c gitlist.BlameCommit, now time.Time) string {
	author := truncateRunes(display.SafeLine(c.Author), 32)
	if author == "" {
		author = "Unknown"
	}
	when := formatRelativeTime(c.AuthorTime, now)
	subj := truncateRunes(display.SafeLine(c.Summary), 72)
	if subj == "" {
		return author + ", " + when
	}
	return author + ", " + when + " · " + subj
}

func formatRelativeTime(unixSec int64, now time.Time) string {
	if unixSec <= 0 {
		return "unknown"
	}
	d := now.Sub(time.Unix(unixSec, 0))
	if d < time.Minute {
		return "just now"
	}
	if d < time.Hour {
		return pluralUnit(int(d/time.Minute), "min")
	}
	if d < 24*time.Hour {
		return pluralUnit(int(d/time.Hour), "hour")
	}
	days := int(d / (24 * time.Hour))
	if days < 30 {
		return pluralUnit(days, "day")
	}
	months := days / 30
	if months < 12 {
		return pluralUnit(months, "month")
	}
	return pluralUnit(days/365, "year")
}

func pluralUnit(n int, unit string) string {
	if n <= 1 {
		return "1 " + unit + " ago"
	}
	return fmt.Sprintf("%s %ss ago", strconv.Itoa(n), unit)
}

func truncateRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return s[:i] + "…"
		}
		n++
	}
	return s
}
