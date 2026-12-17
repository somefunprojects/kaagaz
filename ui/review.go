package ui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/fileid"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/review/gitobj"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/reviewdoc/docview"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// reviewPane shows the review document of the change from the session base
// to the working tree, as code (codeview.go: the composite of live excerpts
// in a view.List). The document's row text (docview.NewFlat, the "[x] ==
// why:" form) is kept as data for ReviewText, ReviewItems and the probes;
// no frame paints it (R69).
type reviewPane struct {
	// plan is the last load's: what it changed of the rows of the document
	// before it (reviewcomp.PlanReload), for the code view's patch
	plan *reviewcomp.Reload
	sess *reviewdoc.Session
	src  *docview.Source
	// shown is the document the pane shows. A reload in flight may have
	// moved the session on already; everything the pane says (coverage,
	// items, states) is of the document the reader sees.
	shown *reviewdoc.Doc
	// Old Version Follows Review (oldFollowStep): on, the item last followed, the tab it placed. Not stored.
	oldFollow bool
	oldAt     reviewdoc.ContentID
	oldTab    *mbPane
	oldQuiet  bool // openEntries leaves the keys and the way back alone
	// text is the shown document's row text (or what stands in its place:
	// loading, an error, no review), lines its lines; lines[i].Start is a
	// byte offset of text.
	lines     []docview.LineRef
	text      string
	textDirty bool
	loading   bool
	again     bool
	// againNext: a full load is owed behind a save's rows (front's speed
	// ruling, one rule): it starts at a poll where no save's load is
	// pending and, since the latest save's rows landed (landed: the poll
	// and the frames begun and ended then), a frame has ended (painted
	// them) or, no frame begun, a poll has passed (a host that paints
	// none). Starting any full load pays it; a save's rows landing set it
	// again. A burst of saves owes one full load, after the last rows
	// paint, never beside the frame that lands or paints them.
	againNext bool
	landed    [3]uint64 // polls, frames begun, frames ended when the latest save's rows landed
	polls     uint64    // polls run
	begun     uint64    // frames begun (frame.go)
	ended     uint64    // frames ended
	// foldLoad: the load awaited is the first shown, or cmd-R's: what is
	// reviewed in it folds (R69a). No other load folds.
	foldLoad bool
	// foldHidden: that load landed while the review was not shown
	// (reviewShown); it folds the frame the review is shown, against the
	// composite built then, not a stale one.
	foldHidden bool
	// lookOnShow: a look at the tree (R61) was asked while the review was
	// not shown; it is made the frame the review is shown.
	lookOnShow bool
	// saved: the paths (under Root) whose content on disk the editor
	// changed or brought in since the last load began (pollTab). The next
	// load reads them first (changeset.Refresh over lastCS) and loads in full
	// right after: a save's rows are current before the whole tree is read.
	// lastCS and lastFacts are the change set and facts the last load let in
	// came from; nil until a local load of the working tree lands.
	saved     map[string]bool
	lastCS    *changeset.ChangeSet
	lastFacts *wsfacts.Facts
	// lastGen: code.foldGen when lastCS's load began (codeView.startGen)
	lastGen uint64
	fasts   int // the loads let in that were a save's refresh
	// torn: the torn retries the next load's request has had (5 at most).
	// It lives on the request: a load carries it (spec, rvResult) and
	// tornReq names its request. cmd-R and "Use HEAD as base" start a
	// request at 0 (freshLoad), even mid-load: a load of an older request
	// lands without touching the count. Never keyed on again (CheckDisk
	// sets it during every load).
	torn    int
	tornReq uint64
	err     string
	loads   int
	// coarse counts the loads in a row that came back with a diff cut
	// short by the clock (coarseTries); coarseKept says the pane gave up
	// refining and shows such a document.
	coarse     int
	coarseKept bool
	// long shows the long form of the claim in place of its one line (b).
	long bool
	// off says why there is no review here (reviewOff); "" when there is.
	off string
	// code is the pane as code: the composite of live excerpts
	// (codeview.go).
	code codeView
	// paint is where the code view's paint reads a file's base (paintBase),
	// made again when the shown load's base is another
	paint *reviewcomp.BaseText
	// painted: the last frame painted the code view (shown.go).
	painted bool
	// The gate of what the pane shows (refreshReview). load is the load of
	// the working tree that poll let in (a load is known by its ledger: a
	// mark builds another document of the same one); last is the document
	// view last shown of it. The loader moves the session on off the UI
	// goroutine, so the session's document may be of a load that poll has
	// not let in, or has decided not to show (refineCoarse).
	load    *ledger.Ledger
	lastDoc *reviewdoc.Doc
	last    *docview.Snapshot
	// names is, per load (its ledger), the workspace name of every path of
	// its change, decided by the load off the UI goroutine (nameChange,
	// R102): the pane, its builder and every action on an item name a
	// review path from here and never ask the file system. Kept for the
	// loads the pane or the session may still show (keepNames).
	names map[*ledger.Ledger]map[string]reviewName
	// byName is, per load, the items of each file by its workspace name
	// (both sides), made with names off the UI goroutine: foldNotes asks
	// for the files with unsaved edits only.
	byName map[*ledger.Ledger]map[string][]reviewdoc.ContentID
	// The tree as loaded (reviewtree.go): looking says a look at the tree
	// is under way, lookAgain that another was asked meanwhile; moved is
	// the first path a look of load found changed, "" for none; unsure that
	// the last look of load did not finish, unchecked that the last look not
	// cancelled ended without an answer: the head's final word
	// (claim.NotChecked), over unsure's.
	looking, lookAgain, unsure, unchecked bool
	moved                                 string
	// hostAsk: the host reported a path the load holds no row for
	// (lookForUnaccounted); the host's look starts at the first poll at or
	// after hostNext with no look or load under way, hostN host looks of
	// this load spacing them (hostGap).
	hostAsk  bool
	hostNext time.Time
	hostN    int
	// fullNext: from when the shown review's own check (runCheck) is a
	// whole look; under w.mu, as the check runs off the UI goroutine.
	fullNext time.Time
	// git is git's list, shown until the first composite is built
	// (gitlistpane.go)
	git gitPane
	// order is the review's call order (callorder.go), made with each load
	// off the UI goroutine and taken from a load let in whole; callAt is
	// the order key of the item the last call-order step landed on. Held
	// here only, never stored.
	order  *callOrder
	callAt string
	// agent is the order an agent set (agentorder.go), nil for none;
	// agentWalk its walk over a call order let in (made again off the UI
	// goroutine when another is let in: orderAgain); agentAt the id of the
	// place the walk last landed on, "" for none yet.
	agent     *agentOrder
	agentWalk *orderWalk
	agentAt   string
	// here is the place the walk is on, highlighted (stopHere), nil for none
	here *stopMark
	// hide is the sections the review shows as their row alone (Show/Hide
	// Generated Files, Show/Hide Test Files, a press on a section's row):
	// for the session's review, never stored. Generated hidden at first
	// (defaultHidden).
	hide reviewcomp.Hidden
	// byCalls is the review's layout (layout.go): each section in call
	// order, or (false) in rank order. One bool for the workspace's
	// review, never stored; call order at first (initReview). Set on the
	// UI goroutine under mu (reviewTextOnce reads it). sessCalls: the
	// session's layout; relaying: a relayout under way (fitLayout).
	byCalls, sessCalls, relaying bool
	// reloadNote is the msgN of the reload key's note, taken away when
	// the reload ends unless a newer note stands (0: none)
	reloadNote uint64
	// jumpAfter: a comment to show in the review once the composite that
	// shows its section is built (a press on it in the tray found it in a
	// hidden section: jumpToBase)
	jumpAfter comments.ID
	// baseID and baseSpec are the latest loaded auto-base commit id and its
	// header description (e.g. "merge base with main"), when cfg.AutoBase.
	baseID, baseSpec string
	// sessionHead is HEAD as pinned in memory at session start (used only when
	// HEAD is on the default branch with no upstream; R25a). Zero new stored state.
	sessionHead string
	// baseGone is the unreachable host-supplied base commit when the last
	// load failed with ErrBaseMissing ("" otherwise).
	baseGone string
	// baseOverride replaces cfg.Base after "Use HEAD as base" is activated.
	baseOverride string
}

// defaultHidden is what the review hides until the person says otherwise:
// generated and binary files.
var defaultHidden = reviewcomp.Hidden(0).With(reviewdoc.SectionGenerated, true).With(reviewdoc.SectionBinary, true)

type rvResult struct {
	sess *reviewdoc.Session
	err  error
	torn bool
	// ledger is the load's, names its paths' workspace names (nameChange),
	// byName its items by file (itemsByName)
	ledger *ledger.Ledger
	names  map[string]reviewName
	byName map[string][]reviewdoc.ContentID
	// plan: what the reload changed of the rows (reviewcomp.PlanReload),
	// worked out here, for the code view to make again only that
	plan *reviewcomp.Reload
	// order is the call order after this load (nextCallOrder)
	order *callOrder
	// cs and facts: what the load read (nil for a remote load); fast: only
	// the saved paths were read (changeset.Refresh), a full load follows
	cs    *changeset.ChangeSet
	facts *wsfacts.Facts
	fast  bool
	// startGen: the foldGen the load began at (codeView.startGen)
	startGen uint64
	// startSeen: the open tabs' file bytes when the load began (codeView.startSeen)
	startSeen map[string]tabSeen
	// tornTries, tornReq: the request's torn retries when the load began
	// and its request (reviewPane.torn)
	tornTries int
	tornReq   uint64
	// baseID and baseSpec are the auto-base resolved for this load ("" when not AutoBase).
	baseID, baseSpec string
	// sessionHead is updated when the first load pins session-start HEAD or
	// recovers from a pruned sessionHead.
	sessionHead string
	// carriedFrom is non-empty when Open carried marks from a prior scope on reopen.
	carriedFrom string
	// baseGone is the unreachable host-supplied base when ErrBaseMissing occurred.
	baseGone string
}

// itemsByName is the items of doc by the workspace name of their files
// (either side), from names: off the UI goroutine, with the load.
func itemsByName(doc *reviewdoc.Doc, names map[string]reviewName) map[string][]reviewdoc.ContentID {
	out := map[string][]reviewdoc.ContentID{}
	for _, it := range doc.Items {
		for _, p := range [2]string{it.NewPath, it.OldPath} {
			n := p
			if r, ok := names[p]; ok && r.err == nil {
				n = r.name
			}
			if p != "" && !slices.Contains(out[n], it.Content) {
				out[n] = append(out[n], it.Content)
			}
		}
	}
	return out
}

// reviewName is a review path's workspace name (Workspace.rel), or why it
// has none.
type reviewName struct {
	name string
	err  error
}

// nameChange names every path of cs (new and old sides) as rel would, off
// the UI goroutine (the review's loader; R102): each directory is listed
// once for the whole change (fileid.Batch), not once per file and
// ancestor. Remote workspaces name by text and need none of it (nil).
func (w *Workspace) nameChange(cs *changeset.ChangeSet) map[string]reviewName {
	if w.ids == nil || cs == nil {
		return nil
	}
	b := w.ids.Batch()
	names := make(map[string]reviewName, 2*len(cs.Files))
	for _, f := range cs.Files {
		for _, p := range [2]string{f.NewPath, f.OldPath} {
			if _, ok := names[p]; ok || p == "" {
				continue
			}
			abs := filepath.Join(cs.Dir, filepath.FromSlash(p))
			n, err := b.Name(abs)
			if err != nil { // spelled through a link (R73), as rel
				n, err = b.Name(fileid.Real(abs))
			}
			if err != nil {
				err = fmt.Errorf("%s is not inside the workspace %s", abs, w.cfg.Root)
			}
			names[p] = reviewName{name: n, err: err}
		}
	}
	return names
}

// keepNames keeps the names of the loads the pane shows or may show next
// (the load let in, the document last shown, the session's own) and drops
// the rest.
func (w *Workspace) keepNames() {
	rv := &w.rv
	keep := func(l *ledger.Ledger) bool {
		return l == rv.load || rv.lastDoc != nil && rv.lastDoc.Ledger == l || rv.sess != nil && rv.sess.Doc().Ledger == l ||
			rv.code.doc != nil && rv.code.doc.Ledger == l || // a build under way of an older load names by it (R102 names)
			rv.code.src != nil && rv.code.src.Current().Doc != nil && rv.code.src.Current().Doc.Ledger == l // the load painted while a newer one is built (changedFolded)
	}
	for l := range rv.names {
		if !keep(l) {
			delete(rv.names, l)
			delete(rv.byName, l)
		}
	}
	for l := range rv.code.startGen {
		if !keep(l) {
			delete(rv.code.startGen, l) // unknown is begun at 0: never seen since an open
			delete(rv.code.startSeen, l)
		}
	}
}

const reviewEmpty = "The review document is being built…\n"

// A file's line diff is given a bounded time (changeset.Options.Deadline),
// measured by the clock: when it runs out the diff is still exact but
// coarse, and the review is another document (other hunks, other items).
// A second is ample for anything but a pathological file, yet on a loaded
// machine the loader can be kept off the processor for longer than that,
// and the pane then showed, and kept, a review that depended on the load
// (the scenario zz-panerev-reload-keeps-place waited 20 s for 3 items and
// had 31). So a coarse load is not the last word: it is read again with
// more time, coarseTries times, before it is shown; only a diff still
// coarse then is shown as it is, and kept until a load comes back fine.
const coarseTries = 2

// firstScans is the walk's passes for a load while no review is shown
// (changeset.Options.MaxScans): about a second of an 800-file tree under
// constant writes, against 8 passes and 6.35 s of pauses.
const firstScans = 3

// reviewDeadline is the time a file's diff gets in the try-th load after
// a coarse one (0: the usual load). A variable for tests.
var reviewDeadline = func(try int) time.Duration { return time.Second << (2 * try) }

// testHookAfterDefaultBase, if set by tests, runs between DefaultBase and
// changeset.Load on the first attempt of an auto-base load.
var testHookAfterDefaultBase func()

func (w *Workspace) initReview() {
	sessionHead := ""
	if w.cfg.AutoBase {
		sessionHead = w.cfg.Base
	}
	w.rv = reviewPane{text: reviewEmpty, foldLoad: true, hide: defaultHidden, sessionHead: sessionHead, byCalls: true}
	w.initCodeView()
}

func (w *Workspace) activeBase() string {
	if w.rv.baseOverride != "" {
		return w.rv.baseOverride
	}
	if w.cfg.AutoBase {
		return w.rv.baseID
	}
	return w.cfg.Base
}

func (w *Workspace) baseGoneLine() string {
	if w.rv.baseGone == "" {
		return ""
	}
	return "Base commit " + claim.ShortID(w.rv.baseGone) + " is gone from the repository"
}

// UseHeadAsBase switches an unreachable host-supplied base to HEAD and reloads
// the review and file change marks. No ref is written into the repository.
func (w *Workspace) UseHeadAsBase(h port.Host) { w.useHeadAsBase(h) }

func (w *Workspace) useHeadAsBase(h port.Host) {
	if w.rv.baseGone == "" {
		return
	}
	w.mu.Lock()
	w.rv.baseGone = ""
	w.rv.baseOverride = "HEAD"
	w.mu.Unlock()
	w.rv.err = ""
	w.rv.foldLoad = true
	w.freshLoad()
	w.rv.lastCS, w.rv.lastFacts = nil, nil
	w.chgLook++
	w.loadReview()
	h.Invalidate()
}

// freshLoad starts a load request the person asked for: its torn
// retries count from 0, whatever a load under way had.
func (w *Workspace) freshLoad() {
	w.rv.torn = 0
	w.rv.tornReq++
}

func isBaseMissing(err error) bool {
	return errors.Is(err, changeset.ErrBaseMissing) || strings.Contains(err.Error(), "base commit missing")
}

// loadReview reads the change set again, off the UI goroutine, and builds
// (or reloads) the review session from it.
func (w *Workspace) loadReview() {
	w.startGitList() // before the first document: git's list, at once (R103 stage 1)
	if w.rv.loading || w.rv.relaying {
		w.rv.again = true
		return
	}
	w.rv.loading = true
	if w.rv.sess == nil {
		w.rv.sessCalls = w.rv.byCalls // the session it opens is laid out in it
	}
	sess, order, hide, files := w.rv.sess, w.rv.order, w.rv.hide, maps.Clone(w.rv.code.foldFiles)
	deadline, read, afterDB := reviewDeadline(w.rv.coarse), testHookTreeRead, testHookAfterDefaultBase
	autoBase := w.cfg.AutoBase && w.rv.baseOverride == ""
	sessionHead := w.rv.sessionHead
	baseOverride := w.rv.baseOverride
	base := w.cfg.Base
	if baseOverride != "" {
		base = baseOverride
	}
	// Nothing shown yet: the walk stops repeating sooner while an agent
	// writes, so that a review (said to be read while written) appears in
	// a bounded time and the next load refines it (R102 liveness).
	scans := 0
	if w.rv.shown == nil {
		scans = firstScans
	}
	// a save goes first: its paths read alone over the last load, the full
	// load right after (refresh.go)
	// load after the save, and the open files with it: an agent's change a
	// tab takes in while the save is read must not land its rows older
	// than its buffer (the caret in them was lost so)
	var fast, open []string
	last, lastFacts := w.rv.lastCS, w.rv.lastFacts
	if len(w.rv.saved) > 0 && last != nil && sess != nil && !w.rv.foldLoad && w.cfg.ReviewLoad == nil {
		for p := range w.rv.saved {
			fast = append(fast, p)
		}
		slices.Sort(fast)
		for _, t := range w.tabs {
			open = append(open, t.path)
		}
		slices.Sort(open)
	}
	w.rv.saved = nil
	if len(fast) == 0 {
		w.rv.againNext = false // a full load: the one owed behind saves, if any
	}
	spec := reviewLoadSpec{
		sess: sess, order: order, hide: hide, files: files,
		fast: fast, open: open, last: last, lastFacts: lastFacts,
		base: base, baseOverride: baseOverride, autoBase: autoBase, sessionHead: sessionHead,
		deadline: deadline, scans: scans, warmSrc: w.rv.code.src,
		read: read, afterDB: afterDB,
		startGen: w.rv.code.foldGen, lastGen: w.rv.lastGen, startSeen: w.tabsSeen(),
		tornTries: w.rv.torn, tornReq: w.rv.tornReq, byCalls: w.rv.byCalls,
	}
	w.spawnLayer("review", "review loader", func() {
		// the result is handed over whatever happens, a panic included:
		// the pane must not wait for a load that died; the panic is the
		// review's, not the editor's (R100: report and run)
		res := &rvResult{sess: sess, err: errors.New("review unavailable: internal error while loading (see the log)"), tornTries: spec.tornTries, tornReq: spec.tornReq}
		defer func() {
			w.mu.Lock()
			w.rvRes = res
			w.mu.Unlock()
			w.wakeUp()
		}()
		ctx, cancel := context.WithTimeout(w.life, 60*time.Second) // Close ends it
		defer cancel()
		res = w.loadReviewSpec(ctx, spec)
	})
}

type reviewLoadSpec struct {
	sess         *reviewdoc.Session
	order        *callOrder
	hide         reviewcomp.Hidden
	files        map[string]bool
	fast         []string
	open         []string
	last         *changeset.ChangeSet
	lastFacts    *wsfacts.Facts
	base         string
	baseOverride string
	autoBase     bool
	sessionHead  string
	deadline     time.Duration
	scans        int
	warmSrc      *reviewcomp.Source
	read         func()
	afterDB      func()
	// startGen: code.foldGen now; lastGen: of last's load (a save's
	// refresh reuses its files)
	startGen, lastGen uint64
	startSeen         map[string]tabSeen // the open tabs' (a fast load reads their files again too)
	tornTries         int                // reviewPane.torn
	tornReq           uint64             // reviewPane.tornReq
	byCalls           bool               // reviewPane.byCalls: a session opened is laid out in it
}

func (w *Workspace) loadReviewSpec(ctx context.Context, spec reviewLoadSpec) *rvResult {
	res := &rvResult{sess: spec.sess, startGen: spec.startGen, startSeen: spec.startSeen, tornTries: spec.tornTries, tornReq: spec.tornReq}
	opts := changeset.Options{Deadline: spec.deadline, MaxScans: spec.scans, Memo: w.objMemo, BaseBlobs: gitguard.Blobs, Git: gitsource.Git}
	var cs *changeset.ChangeSet
	var facts *wsfacts.Facts
	var err error
	loadBase, autoSpec := spec.base, ""
	var db gitlist.DefaultBaseResult
	if spec.autoBase && w.cfg.ReviewLoad == nil {
		if db, err = gitlist.ResolveBase(ctx, w.cfg.Root, gitlist.ResolveBaseRequest{SessionHead: spec.sessionHead}, gitlist.Options{}); err == nil {
			loadBase, autoSpec = db.ID, db.Spec()
			if db.Kind == gitlist.BaseOnDefault && spec.sessionHead == "" {
				res.sessionHead = db.ID
				autoSpec = "session start"
			} else if db.Kind == gitlist.BaseNoDefault && spec.sessionHead == "" {
				res.sessionHead = db.ID
			}
			res.baseID, res.baseSpec = db.ID, autoSpec
		}
	}
	tryFast := err == nil && len(spec.fast) > 0 && (!spec.autoBase || (spec.last != nil && spec.last.Base.ID == loadBase))
	if tryFast {
		if rels, ok := refreshPaths(w.cfg.Root, spec.last.Dir, spec.fast); ok {
			var also []string
			for _, p := range spec.open {
				if rel, ok := refreshPaths(w.cfg.Root, spec.last.Dir, []string{p}); ok { // a tab outside the review's tree has no rows
					also = append(also, rel...)
				}
			}
			if c, rerr := spec.last.Refresh(ctx, rels, also, w.objMemo); rerr == nil {
				if f := wsfacts.GatherAfterSave(ctx, c, "", w.objMemo, spec.lastFacts); f != nil {
					cs, facts, res.fast, res.startGen = c, f, true, spec.lastGen
					if autoSpec != "" {
						autoNamed(&cs.Base, autoSpec)
					}
				}
			}
		}
	}
	if err == nil {
		switch {
		case res.fast:
		case w.cfg.ReviewLoad != nil:
			reqBase := loadBase
			if spec.autoBase {
				reqBase = ""
			}
			if cs, facts, err = w.cfg.ReviewLoad(ctx, reqBase, opts); err == nil {
				if cs == nil {
					err = errors.New("remote review loader returned nil change set")
				} else if spec.autoBase {
					res.baseID, res.baseSpec = cs.Base.ID, cs.Base.Spec
				} else if spec.baseOverride == "" {
					cs.Base = w.named(cs.Base)
					if !isHash(spec.base) {
						res.baseID = cs.Base.ID
						if cs.Base.ByName {
							res.baseSpec = cs.Base.Spec
						}
					}
				} else {
					res.baseID = cs.Base.ID
					if cs.Base.ByName {
						res.baseSpec = cs.Base.Spec
					}
				}
			}
		default:
			if spec.autoBase && spec.afterDB != nil {
				spec.afterDB()
			}
			cs, err = changeset.Load(ctx, w.cfg.Root, loadBase, "", opts)
			if spec.autoBase && errors.Is(err, changeset.ErrBaseMissing) {
				if db2, err2 := gitlist.ResolveBase(ctx, w.cfg.Root, gitlist.ResolveBaseRequest{SessionHead: spec.sessionHead}, gitlist.Options{}); err2 != nil {
					err = err2
				} else {
					loadBase, autoSpec = db2.ID, db2.Spec()
					if db2.Kind == gitlist.BaseOnDefault && spec.sessionHead == "" {
						res.sessionHead = db2.ID
						autoSpec = "session start"
					} else if db2.Kind == gitlist.BaseNoDefault && spec.sessionHead == "" {
						res.sessionHead = db2.ID
					}
					res.baseID, res.baseSpec = db2.ID, autoSpec
					cs, err = changeset.Load(ctx, w.cfg.Root, loadBase, "", opts)
					if errors.Is(err, changeset.ErrBaseMissing) {
						err = fmt.Errorf("default base commit %s is no longer in the repository", claim.ShortID(loadBase))
					}
				}
			}
			if err == nil {
				if spec.autoBase {
					autoNamed(&cs.Base, autoSpec)
				} else if spec.baseOverride == "" {
					cs.Base = w.named(cs.Base)
					if !isHash(spec.base) {
						res.baseID = cs.Base.ID
						if cs.Base.ByName {
							res.baseSpec = cs.Base.Spec
						}
					}
				} else {
					res.baseID = cs.Base.ID
					if cs.Base.ByName {
						res.baseSpec = cs.Base.Spec
					}
				}
			}
		}
	}
	if err != nil && !spec.autoBase && spec.baseOverride == "" && spec.base != "" && isBaseMissing(err) {
		res.baseGone = spec.base
	}
	if spec.read != nil {
		spec.read()
	}
	var l *ledger.Ledger
	// Each Go file parsed once per load: Split's analyses go to this
	// load's document build and end with it (gounits.Analyses).
	an := gounits.NewAnalyses()
	defer an.Done()
	if err == nil {
		res.torn = cs.Torn
		if w.cfg.ReviewLoad == nil && !res.fast {
			// One unit per Go declaration; the workspace facts (read
			// without git) only add warnings. A save's refresh read
			// them above (GatherAfterSave).
			facts = wsfacts.GatherWith(ctx, cs, "", w.objMemo)
		}
		if w.cfg.ReviewLoad == nil {
			res.cs, res.facts = cs, facts
		}
		l, err = ledger.Build(gounits.SplitWith(cs, an))
	}
	if err == nil {
		res.ledger, res.names = l, w.nameChange(cs) // here, not in the frame that shows it (R102)
	}
	if err == nil {
		if spec.sess == nil {
			lens, pure := layoutLens(spec.byCalls)
			res.sess, err = reviewdoc.Open(w.cfg.Marks, l, reviewdoc.Options{Facts: facts, Analyses: an, CarryFromStore: spec.autoBase, Lens: lens, LensReadsNoMarks: pure})
			if err == nil && res.sess != nil {
				res.carriedFrom = res.sess.CarriedFrom()
			}
		} else {
			from := spec.sess.Doc()
			if err = spec.sess.ReloadShared(l, facts, an); err == nil {
				if from.Scope == spec.sess.Doc().Scope {
					res.plan = reviewcomp.PlanReloadFolding(from, spec.sess.Doc(), spec.hide, spec.files) // every byte of both: here, not on the UI goroutine
				}
			}
		}
	}
	if err == nil && res.sess != nil {
		doc := res.sess.Doc()
		res.byName = itemsByName(doc, res.names)
		res.order = nextCallOrder(spec.order, doc) // here, not in a frame or a key press (R102)
		if spec.warmSrc != nil {
			spec.warmSrc.Warm(doc) // big items' lines, here, not in the frame that builds them (R102)
		}
	}
	res.err = err
	return res
}

// poll takes in what happened off the UI goroutine. It is cheap and runs
// on every event and frame.
func (w *Workspace) poll(h port.Host) {
	w.rv.polls++
	w.hereLapsed() // the agent order's highlight (agentorder.go)
	w.noticeBook()
	w.mu.Lock()
	note := w.panicNote
	w.panicNote = false
	w.mu.Unlock()
	if note {
		w.sayNote("Internal error (see terminal) — edits kept, save them")
	}
	if b, ok := w.cfg.Marks.(reviewdoc.Behind); ok {
		// the marks store writes behind the marks (Stage 0): a write that
		// failed is said once, where a mark's error is said; the marks stay
		if err := b.Failure(); err != nil {
			w.say("Review marks not saved: %s (kept for this session)", display.SafeLine(err.Error()))
		}
	}
	w.noteEntries()
	saving := false
	for _, t := range w.tabs {
		st, _ := t.doc.Status()
		if st == view.SaveSaving {
			saving = true
		}
		// A change of the file on disk is another actor's edit: bring it
		// in beside what the user typed, or show the conflict.
		if st == view.SaveDiskChanged && t.doc.CanMergeDisk() {
			t.doc.MergeDisk(view.Agent)
			saving = true
		}
		saving = saving || w.sendPending && t.doc.Busy() // a send reads after what is under way
		w.pollTab(t)
		if w.pollChanges(t) {
			h.Invalidate()
		}
	}
	w.dropDriftedFolds()
	w.foldNotes()
	for _, p := range w.results() {
		if p.m.Promote() { // a copy's file opened: its excerpts show the tab's text
			h.Invalidate()
		}
		w.searchMoved(p) // a file settled since: its hash recorded now, shown or not
	}
	if mb := w.listResults(); mb != nil {
		w.mbNotes(mb)
	}
	if w.sendPending && !saving {
		w.finishSend()
		h.Invalidate()
	}
	if len(w.sendHeld) > 0 && !w.sendPending && !w.sealing && !w.outboxBusy() {
		w.releaseSendFiles() // the batch is handed over (or none was made): the send's files go
	}
	w.mu.Lock()
	res := w.rvRes
	w.rvRes = nil
	w.mu.Unlock()
	if res != nil {
		w.rv.loading = false
		w.rv.loads++
		if res.ledger != nil && (res.names != nil || res.byName != nil) { // a remote workspace names no paths (nameChange): its file index by review path all the same
			if w.rv.names == nil {
				w.rv.names = map[*ledger.Ledger]map[string]reviewName{}
				w.rv.byName = map[*ledger.Ledger]map[string][]reviewdoc.ContentID{}
			}
			w.rv.names[res.ledger] = res.names
			w.rv.byName[res.ledger] = res.byName
		}
		if res.ledger != nil { // whether let in or read again (refineCoarse): a failed retry may let it in
			if w.rv.code.startGen == nil {
				w.rv.code.startGen = map[*ledger.Ledger]uint64{}
			}
			w.rv.code.startGen[res.ledger] = res.startGen
			if w.rv.code.startSeen == nil {
				w.rv.code.startSeen = map[*ledger.Ledger]map[string]tabSeen{}
			}
			w.rv.code.startSeen[res.ledger] = res.startSeen
		}
		w.rv.plan = res.plan
		if w.rv.foldLoad {
			// the load the person asked for (cmd-R, R59a: failed reads read
			// again) or the first: laid out whole, not patched
			w.rv.plan = nil
		}
		if res.err != nil {
			w.rv.baseGone = res.baseGone
			if res.baseGone != "" {
				w.rv.err = w.baseGoneLine()
			} else {
				w.rv.err = res.err.Error()
			}
		} else {
			w.rv.baseGone = ""
			w.rv.err = ""
			if w.rv.sess == nil {
				w.rv.sess = res.sess
				w.rv.src = docview.NewFlat(w.rv.sess.Doc)
			}
		}
		if res.err == nil && !res.torn && res.cs != nil {
			w.rv.lastCS, w.rv.lastFacts, w.rv.lastGen = res.cs, res.facts, res.startGen
		}
		if res.fast {
			w.rv.fasts++
			w.rv.againNext = true // the full load behind the save's rows is owed (fullStarts)
			w.rv.landed = [3]uint64{w.rv.polls, w.rv.begun, w.rv.ended}
		}
		// a working tree read while it was being written: read it again,
		// the retry inheriting its request's count; a load of a request a
		// fresh one replaced leaves the fresh one's count; a save's refresh
		// neither counts nor ends a torn one (the full load owed behind it,
		// againNext, reads the tree and carries the count)
		if res.tornReq == w.rv.tornReq && !res.fast {
			if res.torn && res.tornTries < 5 {
				w.rv.torn = res.tornTries + 1
				w.rv.again = true
			} else if !res.torn && res.err == nil { // a failed read does not end a torn one
				w.rv.torn = 0
			}
		}
		// a document whose diff the clock cut short is read again before
		// it is shown (refineCoarse)
		if res.err != nil || res.torn || !w.refineCoarse() {
			// the one place a load is let into the pane
			if res.err == nil && w.cfg.AutoBase && w.rv.baseOverride == "" && res.baseID != "" {
				w.mu.Lock()
				if res.sessionHead != "" {
					w.rv.sessionHead = res.sessionHead
				}
				prev := w.rv.baseID
				w.rv.baseID, w.rv.baseSpec = res.baseID, res.baseSpec
				w.mu.Unlock()
				if (prev != "" && prev != res.baseID) || (prev == "" && res.carriedFrom != "") {
					w.say("Base moved to %s (%s)", claim.ShortID(res.baseID), display.SafeLine(res.baseSpec))
				}
			}
			if res.err == nil && isHash(res.baseID) && (w.cfg.AutoBase || w.rv.baseOverride != "" || !isHash(w.cfg.Base)) {
				w.mu.Lock()
				w.resolvedBase = res.baseID
				w.resolvedBaseLabel = res.baseSpec
				w.mu.Unlock()
			}
			if res.err == nil && !res.torn && res.order != nil {
				w.rv.order = res.order // a load not let in, or torn, leaves it (callorder.go)
				w.orderAgain()         // an agent's order follows it (agentorder.go)
			}
			if w.rv.sess != nil {
				if l := w.rv.sess.Doc().Ledger; l != w.rv.load {
					if w.rv.moved != "" && w.msg == w.movedNote(w.rv.moved) {
						w.msg = "" // its change is in the load: no longer true (mb-rebind-gone)
					}
					w.rv.load, w.rv.moved, w.rv.unsure, w.rv.unchecked, w.rv.hostN = l, "", false, false, 0
				}
				w.lookAtTree() // what changed while it was read (R61)
			}
			prevScope := ""
			if w.rv.shown != nil {
				prevScope = w.rv.shown.Scope
			}
			w.refreshReview()
			if w.rv.shown != nil && ((prevScope != "" && w.rv.shown.Scope != prevScope) || (w.baseDoc != nil && w.baseDoc.Scope != w.rv.shown.Scope)) {
				w.attachBases(w.rv.shown)
			}
			if res.err == nil {
				w.chgLook++ // a load read the base anew: so do the file tabs (changediff.go)
			}
			w.keepNames()
			// again: the load awaited is still to come (torn, or cmd-R came
			// while this one was being read)
			// a torn or coarse one whose reading again failed is still awaited
			if w.rv.foldLoad && !w.rv.again && w.rv.sess != nil && (res.err == nil || w.rv.torn+w.rv.coarse == 0) {
				w.rv.foldLoad = false
				if res.err == nil && w.rv.shown != nil {
					if w.reviewShown() {
						w.autoFold(w.rv.shown.Items...)
					} else {
						w.rv.foldHidden = true
					}
				}
			}
		}
		w.fitLayout() // a switch while it was read, or the session it opened
		h.Invalidate()
	}
	w.takeGitList(h)
	if w.takeTreeLook() {
		h.Invalidate()
	}
	if rv := &w.rv; rv.hostAsk && !rv.looking && !rv.loading && !time.Now().Before(rv.hostNext) {
		rv.hostAsk = false
		w.lookAtTreeFor(true)
	}
	if w.rv.off != "" {
		w.reviewDirty.Store(false) // nothing to load: not an error
	} else if w.reviewShown() && !w.rv.loading && (w.rv.again || w.reviewDirty.Load() || w.fullStarts()) {
		w.rv.again = false
		w.reviewDirty.Store(false)
		w.loadReview()
	}
	if w.rv.reloadNote != 0 && !w.rv.loading && (!w.rv.again && !w.reviewDirty.Load() || !w.reviewShown()) { // hidden: none runs until shown
		if w.msgN == w.rv.reloadNote {
			w.msg = "" // the header's "reloading…" said it while it ran
		}
		w.rv.reloadNote = 0
	}
	if w.reviewShown() {
		// the plain line is of this moment (R77); and the review shown
		// again builds what landed while it was hidden (refreshCode is a
		// no-op when built from this document already)
		w.refreshCode()
		if w.rv.foldHidden && w.rv.shown != nil {
			w.rv.foldHidden = false
			w.autoFold(w.rv.shown.Items...)
		}
		if w.rv.lookOnShow {
			w.rv.lookOnShow = false
			if !w.rv.loading { // a load under way looks when it lands: a look now would race it
				w.lookAtTree()
			}
		}
	}
	w.pollCheck()
}

// fullStarts reports whether the full load owed behind a save's rows
// starts at this poll (againNext's rule): the review shown and on, no load
// under way and no save's load pending, and a frame ended since the rows
// landed, or no frame begun and a poll passed. The frame asks for the next
// only on it, so a hidden or off review owes the load at rest.
func (w *Workspace) fullStarts() bool {
	rv := &w.rv
	if !rv.againNext || len(rv.saved) > 0 || rv.loading || rv.off != "" || !w.reviewShown() {
		return false
	}
	return rv.ended > rv.landed[2] || rv.begun == rv.landed[1] && rv.polls > rv.landed[0]
}

// pollTab takes in what changed of t's file since the last poll: a save or
// a merge reloads the review and checkpoints its comments; a conflict is
// said.
func (w *Workspace) pollTab(t *tab) {
	hash, _ := t.doc.SeenHash()
	note := t.doc.MergeNote()
	if hash != t.seen {
		t.seen = hash
		t.chg.relook(w) // a save or a merge: the base is read again with the diff (changediff.go)
		w.reviewDirty.Store(true)
		if w.rv.saved == nil {
			w.rv.saved = map[string]bool{}
		}
		w.rv.saved[t.path] = true
		if saved := t.doc.Buf.Saved(); saved != t.saved {
			t.saved = saved
			if s, err := t.doc.Buf.SnapshotAt(saved); err == nil {
				w.cfg.Book.Checkpoint(t.path, s)
			}
		}
	}
	if note != t.lastNote {
		t.lastNote = note
		if note != "" && t.doc.DiskConflict() { // "" says nothing: the key line names the conflict (awayWarning), never a bare "a.go: "
			w.say("%s: %s", shortPath(t.path), note)
		}
	}
}

// reading is asked before a mark is made or taken back: true means the
// session holds a load that the pane does not show (refreshReview), and the
// mark must not be made, for the pane could not show it. It says so.
func (w *Workspace) reading() bool {
	rv := &w.rv
	if w.codeBuilding() && rv.code.src.Current().Doc != rv.shown {
		// the pane still shows the last document while the new one is
		// laid out (stepCode): the mark could not be shown
		w.say("Review reloading — mark again after")
		w.wakeUp()
		return true
	}
	if rv.sess == nil || rv.sess.Doc().Ledger == rv.load {
		w.lookAtTree() // the mark is made; the claim waits for the look (R61)
		return false
	}
	w.say("Review reloading — mark again after")
	w.wakeUp()
	return true
}

// refineCoarse runs when a load came in. If the document has a diff the
// clock cut short and there are tries left (coarseTries), it is read again
// with more time and, meanwhile, not shown: the pane keeps the document it
// shows (were the coarse one shown, the reader would see his items become
// others and come back, with a banner for each change). It reports whether
// it did that.
func refineCoarseStep(sess *reviewdoc.Session, coarseCount *int, kept *bool) bool {
	coarse := false
	if sess != nil {
		for _, it := range sess.Doc().Items {
			coarse = coarse || it.Header.Coarse
		}
	}
	switch {
	case !coarse:
		*coarseCount, *kept = 0, false
	case *kept:
		// known to stay coarse: the usual time, no further tries
	case *coarseCount < coarseTries:
		*coarseCount++
		return true
	default:
		*coarseCount, *kept = 0, true
	}
	return false
}

func (w *Workspace) refineCoarse() bool {
	if refineCoarseStep(w.rv.sess, &w.rv.coarse, &w.rv.coarseKept) {
		w.rv.again = true
		return true
	}
	return false
}

// refreshReview takes in the document to show: its row text (ReviewText)
// and, deferred, the code view's composite of it.
//
// It is the one gate of what the pane shows, whoever asks (poll, a mark,
// b): the document shown is the session's only while that is of the load
// poll let in (rv.load). While the session is ahead (a coarse load being
// read again, a load poll has not taken in yet) the pane keeps the document
// it shows; only poll moves it on, when the reader is to see the new load.
func (w *Workspace) refreshReview() {
	rv := &w.rv
	defer w.refreshCode() // the code view shows the same document
	rv.shown = nil
	var doc *reviewdoc.Doc
	if rv.sess != nil {
		if doc = rv.sess.Doc(); doc.Ledger != rv.load {
			doc = rv.lastDoc
		}
		rv.lastDoc = doc
	}
	switch {
	case rv.off != "":
	case rv.sess == nil && rv.err != "":
	case doc != nil:
		rv.shown = doc
		if rv.err != "" && rv.baseGone == "" {
			// the document shown is the last one that could be built
			w.say("Could not reload review: %s", rv.err)
		}
	}
	rv.textDirty = true
	w.oldShown() // the same step: no frame paints an old version beside a document without its base
}

// ensureReviewText lazily builds rv.text and rv.lines on demand for
// ReviewText and ReviewItems (probes, tests, the demo), on the calling
// goroutine; no frame paints them (R69). The control channel's text
// (Control.Show with AsText) is the same build made off the UI goroutine
// (reviewtext.go).
func (w *Workspace) ensureReviewText() {
	rv := &w.rv
	if !rv.textDirty {
		return
	}
	rv.textDirty = false
	in := w.reviewTextIn()
	in.lapsed = nil // the document's own text; kgz review text alone says the pane's lapses
	out, _ := in.build(nil, w.onUI())
	if out.snap != nil {
		rv.last = out.snap
	}
	rv.text, rv.lines = out.text, out.lines
}

// reviewNoteText returns the short note shown in paintReviewNote while no
// document is shown, without flattening the review document.
func (w *Workspace) reviewNoteText() string {
	rv := &w.rv
	switch {
	case w.firstBuild():
		return "Loading review: " + w.buildWords() + w.gitNote()
	case rv.off != "":
		return "Review unavailable: " + rv.off + "."
	case rv.sess == nil && rv.baseGone != "":
		return w.baseGoneLine()
	case rv.sess == nil && rv.err != "":
		return "Could not load review:\n" + rv.err + "\n\nPress " + w.keyName(CmdReviewReload) + " to retry."
	default:
		return "Loading review…" + w.gitNote()
	}
}

// Coverage is the review pane's title line: how far the review is, and
// whether the tree moved since the load (R61). While the review's check
// fails (R81) it is in the warning colour; the one warning line is the
// pane's. The pane's first line
// (claimLines) names the base and its source.
//
// While the composite is being built (R102: a slice a frame), the line
// says how far: "laying out 340 of 2000 files… · " before the counts, the
// last composite (if any) shown below it meanwhile.
func (w *Workspace) Coverage() (string, port.Color) {
	s, col := w.coverage()
	if bw := w.buildWords(); bw != "" && w.rv.shown != nil {
		s = bw + " · " + s
	}
	return s, col
}

// claim is the claim of the shown document (review/claim), or of the
// configured base while none is shown.
func (w *Workspace) claim() claim.Claim {
	return w.claimFor(w.rv.shown, w.rv.baseOverride, w.rv.baseID, w.rv.baseSpec)
}

func (w *Workspace) claimFor(doc *reviewdoc.Doc, baseOverride, baseID, baseSpec string) claim.Claim {
	if doc != nil {
		for _, r := range doc.Rows {
			if b, ok := r.(*reviewdoc.BaseRow); ok {
				return b.Claim()
			}
		}
	}
	if baseOverride != "" {
		base := changeset.Rev{Spec: baseOverride, ID: baseOverride, Tree: baseOverride, ByName: true, Source: changeset.SourceRepository, ReadByHost: w.cfg.ReviewLoad != nil}
		return claim.Claim{Base: base, Dir: w.cfg.Root}
	}
	if w.cfg.AutoBase && baseID != "" {
		base := changeset.Rev{Spec: baseSpec, ID: baseID, Tree: baseID, ByName: true, Source: changeset.SourceRepository, ReadByHost: w.cfg.ReviewLoad != nil}
		return claim.Claim{Base: base, Dir: w.cfg.Root}
	}
	// Anything but a full object id is a name the load resolves through refs
	// (changeset's rule): the claim must say so (R23).
	_, isID := gitobj.AlgoOf(w.cfg.Base)
	base := changeset.Rev{Spec: w.cfg.Base, ID: w.cfg.Base, Tree: w.cfg.Base, ByName: !isID, Source: changeset.SourceRepository, ReadByHost: w.cfg.ReviewLoad != nil}
	return claim.Claim{Base: w.named(base), Dir: w.cfg.Root}
}

// autoNamed names base as the base rule chose it (R25a). A session-start
// pin states no age: "session start · 4 months old" would read as the
// session's age.
func autoNamed(base *changeset.Rev, spec string) {
	base.Spec, base.ByName = spec, true
	if spec == "session start" {
		base.Time = 0
	}
}

// named is base as the claim names it: by the ref its id was read through,
// if Config.BaseRef says there was one.
func (w *Workspace) named(base changeset.Rev) changeset.Rev {
	if w.cfg.BaseRef != "" {
		base.Spec, base.ByName = w.cfg.BaseRef, true
	}
	return base
}

// claimLines is what the review pane says of the base: the short form of
// the claim on one line, or, after b, the long form.
func (w *Workspace) claimLines() []string {
	c := w.claim()
	// the key is in the bottom strip ("b the base in full"): the line
	// itself stays one row at the pane's usual width
	out := []string{claim.Short(c, display.SafeLine)}
	if w.rv.long {
		out = claim.LongForm(c, display.SafeLine).Lines()
	}
	if w.rv.long {
		out = append(out, "(b: collapse)")
	}
	if w.rv.moved != "" {
		// the claim below is of the tree as loaded (R61)
		out = append([]string{claim.WithdrawnReload(w.keyName(CmdReviewReload))}, out...)
	} else if w.rv.unchecked {
		out = append([]string{claim.NotCheckedReload(w.keyName(CmdReviewReload))}, out...)
	}
	if w.rv.baseGone != "" {
		out = append([]string{w.baseGoneLine()}, out...)
	}
	return out
}

// spliceClaim puts the claim lines (claimLines) in place of the document's
// base row, or on top when it has none, and moves the line offsets with
// them. Any goroutine: it reads its arguments only.
func spliceClaim(claimLines []string, text string, lines []docview.LineRef) (string, []docview.LineRef) {
	var b strings.Builder
	b.Grow(len(text) + 256)
	out := make([]docview.LineRef, 0, len(lines)+len(claimLines)+1)
	put := func(row reviewdoc.Row) {
		for _, l := range claimLines {
			out = append(out, docview.LineRef{Start: b.Len(), Row: row, Line: reviewdoc.Line{Kind: reviewdoc.LineBase, Text: l, Excerpt: -1, Part: -1, BaseOff: -1}})
			b.WriteString(l)
			b.WriteByte('\n')
		}
	}
	at := -1
	for i, l := range lines {
		if _, ok := l.Row.(*reviewdoc.BaseRow); ok {
			at = i
			break
		}
	}
	if at < 0 {
		put(nil)
		out = append(out, docview.LineRef{Start: b.Len()})
		b.WriteByte('\n')
		shift := b.Len()
		b.WriteString(text)
		if lines == nil {
			return b.String(), nil
		}
		for _, l := range lines {
			l.Start += shift
			out = append(out, l)
		}
		return b.String(), out
	}
	for i, l := range lines {
		end := len(text)
		if i+1 < len(lines) {
			end = lines[i+1].Start
		}
		if _, ok := l.Row.(*reviewdoc.BaseRow); ok {
			if i == at {
				put(l.Row)
			}
			continue
		}
		l.Start = b.Len()
		out = append(out, l)
		b.WriteString(text[lines[i].Start:end])
	}
	return b.String(), out
}

func (w *Workspace) coverage() (string, port.Color) {
	rv := &w.rv
	if rv.off != "" {
		return "unavailable", w.th.Secondary
	}
	if rv.shown == nil {
		if rv.err != "" {
			return "NOT BUILT", w.th.Removed
		}
		return "loading…", w.th.Secondary
	}
	p := w.progressNow()
	s := claim.Marks(p.Reviewed, p.Unreviewed+p.LapsedItems, p.Unmarkable, p.Lapsed)
	if n := w.hiddenFiles(); n > 0 { // never "shown": what a hidden section holds is counted, not seen
		s += " · " + claim.FilesHidden(n)
	}
	if p.NotExamined > 0 { // shown, outside the count, and the review not done while any is
		s += " · " + claim.NotExaminedWayOut(p.NotExamined) // narrow: NotExaminedCount (coverageForms)
	}
	col := w.th.Secondary
	moved := ""
	if rv.moved != "" {
		moved = " · " + claim.ChangedReload(w.keyName(CmdReviewReload))
	}
	switch {
	case !p.Complete: // the check failed (R81): the warning colour, whatever else holds
		col = w.th.Removed
	case p.Torn || moved != "" || rv.err != "" || rv.unchecked || p.Lapsed > 0:
		col = w.th.NeedsYou
	} // all reviewed stays Secondary: done is grey (note 14 §3)
	if p.Torn {
		return s + " · " + tornWords + moved, col
	}
	// the claim is of the tree as loaded (R61): a change found replaces the
	// verdict; a look under way holds a verdict back (one cancelled too),
	// and one that ended without an answer is said. The counts keep their
	// colour.
	c := w.claim() // no verdict (R77): only what is wrong is said; the header names the base apart (baseLabel)
	verdict := ""
	switch {
	case moved != "":
		verdict = moved
	case rv.err != "": // nor over a load that failed (R77)
		verdict = " · " + claim.NotReloadedShort
	case rv.looking && c.Base.Source == changeset.SourceRepository: // a look under way withholds the base's standing
		verdict = " · " + claim.Unconfirmed
	case rv.unchecked: // over a check under way: the shown review's check (runCheck) is not rv.looking, and says nothing while it runs
		verdict = " · " + claim.NotChecked
	case rv.unsure:
		verdict = " · " + claim.Unconfirmed
	}
	if rv.loading {
		return s + verdict + " · reloading…", col
	}
	return s + verdict, col
}

// baseLabel is the review header's name of the base (claim.Label), or ""
// with no review built: a quiet counter, the first to go (paintHeaders).
func (w *Workspace) baseLabel() string {
	if w.rv.shown == nil || w.rv.off != "" {
		return ""
	}
	return string(claim.Label(w.claim(), display.SafeLine))
}

// progressNow is the review's progress of this moment, as the lanes count
// it (Snapshot.laneNow): an item changed under its mark since the load is
// not reviewed now but open and lapsed, until the review loads again. The
// claim stays of the tree as loaded (R61); the counts do not vouch for
// lines the screen shows changed (R36).
func (w *Workspace) progressNow() reviewdoc.Progress {
	p := w.rv.shown.Progress()
	p.Stale = w.rv.unchecked || w.rv.moved != "" // "not checked", "changed since loaded": not done (front, 2026-12-11)
	if w.rv.code.src == nil {
		return p
	}
	ids, ok := w.lapsedShown()
	n := len(ids)
	if !ok { // nothing painted yet (the first build), or no ledger: the painted snapshot's own count
		n = w.rv.code.src.Current().ReviewedDrifted()
	}
	if n > 0 {
		p.Reviewed, p.LapsedItems, p.Lapsed = p.Reviewed-n, p.LapsedItems+n, p.Lapsed+n
	}
	return p
}

// lapsedShown is the items the shown document holds ticked that are changed
// now, each once: a live excerpt drifted in the painted snapshot (at the
// item's own lines), or its file's open tab not what the load read
// (changedFolded: by the whole file, for an item with no rows of its own).
// The state is the shown document's, whatever the painted one says: one
// document's count, never more than it holds ticked, also while another
// load is still painted (a sliced reload's build: the judging is that
// load's, so a tab that already matches the new one can read changed for
// those frames; DECISIONS). ok is false with no painted document or ledger.
func (w *Workspace) lapsedShown() (out []reviewdoc.ContentID, ok bool) {
	cur := w.rv.code.src.Current()
	if d := cur.Doc; d == nil || d.Ledger == nil || w.rv.shown.Ledger == nil {
		return nil, false
	}
	var seen map[reviewdoc.ContentID]bool
	for _, cs := range [][]reviewdoc.ContentID{cur.DriftedItems(), w.changedFoldedList()} {
		for _, c := range cs {
			if it, has := w.rv.shown.Item(c); has && it.State == reviewdoc.Reviewed && !seen[c] {
				if seen == nil {
					seen = map[reviewdoc.ContentID]bool{}
				}
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	return out, true
}

// coverageCounts is the coverage line's counts alone (claim.Marks), "" while
// there is no document.
func (w *Workspace) coverageCounts() (string, bool) {
	if w.rv.off != "" || w.rv.shown == nil {
		return "", false
	}
	p := w.progressNow()
	return claim.Marks(p.Reviewed, p.Unreviewed+p.LapsedItems, p.Unmarkable, p.Lapsed), true
}

const tornWords = "read while files were changing"

// coverageForms are the coverage's shorter forms, "+N" the parts folded
// (the order they give way in: ui/DECISIONS).
func coverageForms(cov, counts string) (forms []string, warn bool) {
	parts, n := strings.Split(cov, " · "), strings.Count(counts, " · ")+1
	for i, p := range parts { // the way out is said wide only: narrow, "not done: N not examined"
		if c, _, ok := strings.Cut(p, " not examined: "); ok {
			if k, err := strconv.Atoi(strings.ReplaceAll(c, ",", "")); err == nil {
				parts[i] = claim.NotExaminedCount(k)
				forms = append(forms, strings.Join(parts, " · "))
			}
		}
	}
	for least := 1; counts != "" && least <= 5; least++ {
		var keep []string
		for i, p := range parts {
			rank := 3
			switch {
			case strings.HasSuffix(p, " not examined"):
				rank = 5 // not done while any is: never folded into +N
			case strings.HasPrefix(p, claim.ChangedShort+": ") && strings.HasSuffix(p, " reloads") || p == claim.NotReloadedShort || p == claim.NotChecked || p == tornWords:
				rank = 5
			case strings.HasSuffix(p, claim.HiddenWord):
				rank = 3 // the files hidden: kept with the counts
			case i >= n:
				rank = 0
			case p == "0 open" && counts == claim.Marks(0, 0, 0, 0): // nothing outranks it: not a bare "+1"
				rank = 4
			case strings.HasPrefix(p, "0 "):
				rank = 1
			case strings.HasSuffix(p, " open") || strings.HasSuffix(p, " lapsed"):
				rank = 4
			case strings.HasSuffix(p, " not markable"):
				rank = 2
				if strings.Contains(cov, " not examined") {
					rank = 5 // beside it, never folded under it
				}
			}
			if rank >= least {
				keep, warn = append(keep, p), warn || rank >= 5
			}
		}
		if len(keep) > 0 && len(keep) < len(parts) {
			forms = append(forms, strings.Join(keep, " · ")+" · +"+strconv.Itoa(len(parts)-len(keep)))
		}
	}
	return forms, warn
}

// ReviewText is the review document's row text: data for probes and
// tests, not painted (R69).
func (w *Workspace) ReviewText() string {
	w.ensureReviewText()
	return w.rv.text
}

// ---------------------------------------------------------------- lines and items

func itemOf(l docview.LineRef) *reviewdoc.Item {
	if r, ok := l.Row.(*reviewdoc.ItemRow); ok && r != nil {
		return r.Item
	}
	return nil
}

// ReviewItems lists the items of the review document in order, each with
// its title, lane, state and the offset of its title line in ReviewText
// (-1 if it is not shown).
type ReviewItem struct {
	Title, Lane, State, Path string
	Reasons                  []string
	Off                      int
}

func (w *Workspace) ReviewItems() []ReviewItem {
	rv := &w.rv
	if rv.shown == nil {
		return nil
	}
	w.ensureReviewText()
	titleOff := make(map[*reviewdoc.Item]int, len(rv.shown.Items))
	for _, l := range rv.lines {
		if l.Line.Kind == reviewdoc.LineTitle {
			if it := itemOf(l); it != nil {
				if _, exists := titleOff[it]; !exists {
					titleOff[it] = l.Start
				}
			}
		}
	}
	out := make([]ReviewItem, 0, len(rv.shown.Items))
	for _, it := range rv.shown.Items {
		off := -1
		if o, ok := titleOff[it]; ok {
			off = o
		}
		ri := ReviewItem{Title: it.Header.Title, Lane: it.Lane.String(), State: it.State.String(), Path: it.NewPath, Off: off}
		for _, r := range it.Reasons {
			ri.Reasons = append(ri.Reasons, r.String())
		}
		out = append(out, ri)
	}
	return out
}

// refreshPaths turns paths under root (slash-separated, as tabs name them)
// into paths relative to dir, the change set's top, as changeset.Refresh
// takes them; ok is false when one is not under dir.
func refreshPaths(root, dir string, paths []string) ([]string, bool) {
	realDir := fileid.Real(dir)
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		abs := filepath.Join(root, filepath.FromSlash(p))
		abs = filepath.Join(fileid.Real(filepath.Dir(abs)), filepath.Base(abs)) // the file itself as named: a link is its own path
		rel, err := filepath.Rel(realDir, abs)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return nil, false
		}
		out = append(out, filepath.ToSlash(rel))
	}
	return out, true
}
