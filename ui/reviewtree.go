package ui

import (
	"context"
	"errors"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/review/changeset"
)

// The review's claim is of the tree as the load read it (ruling R61). The
// pane looks at the tree again (changeset.ChangeSet.Moved: names and stats)
// at these moments only: when a load is let in (which covers changes during
// the load and the reload key), when the review pane gets the keys, when the
// editor's surface gets the keyboard back (the window's return; embedded,
// a click from the host's terminal into the editor), and before a mark is
// recorded (reading); and when the host reports a write (CheckDisk) to a
// path the load holds no row for (lookForUnaccounted), a look that runs and
// is taken in with the pane hidden too; and, while the pane is shown and
// says nothing changed, of its own each 2 s (checkReview). No watcher, no
// reload of its own. The look runs off the UI goroutine under the
// workspace's context (Close ends it); until it returns the coverage line
// says the claim is unconfirmed (not for checkReview's own, which wakes no
// frame unless it has something to take in: runCheck). A
// change found replaces the verdict with claim.ChangedSinceLoaded, in the
// coverage line and over the claim's lines, until a load is let in: a later
// clean look does not take it back (the person was told the reload key reloads). A
// look that did not finish (time out, panic) leaves the claim unconfirmed.
// Marks are still accepted (R55).

type treeLook struct {
	cs    *changeset.ChangeSet
	moved string
	done  bool // the look finished: moved is its answer
	cut   bool // it was cancelled: no word of its own (an error, its bound or a panic is the final one)
	host  bool // the host's (lookForUnaccounted): taken in with the pane hidden
	stat  bool // the rows' stats only (checkReview): no git list
	check bool // the shown review's own (runCheck): fullNext set by it
	took  time.Duration
}

// shownCheck is the shown review's own check (checkReview), under w.mu. It
// runs on its timer's goroutine so that a check that finds nothing wakes
// no frame: an idle editor with the review shown draws what it would with
// the review hidden. poll says whether it may run (on: checkReview, no
// other look or load under way) and hands it what it reads of the UI's;
// it arms the first timer, and each check that finds nothing arms the
// next 2 s on.
type shownCheck struct {
	on            bool
	cs            *changeset.ChangeSet // the load it checks
	unsure        bool                 // rv.unsure: a whole look that finished takes it back, on the UI goroutine
	restat, moved func(context.Context, *changeset.ChangeSet) (string, error)
	timer         *time.Timer        // the next check's; nil: none set
	stop          context.CancelFunc // the check under way's; nil: none runs
	due           bool               // hidden since the last look landed: the next check is due at once
	gen           int                // a timer of an older gen is disowned
}

// reviewMoved is the look itself; testHookTreeRead runs in a load just
// after the tree was read. Variables for tests (a look held, a write during
// a load), read on the UI goroutine.
var reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
	return cs.Moved(ctx)
}

var reviewRestat = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
	return cs.Restat(ctx)
}

var testHookTreeRead func()

// lookAtTree starts a look at the tree against the load the pane shows,
// or asks for another when one is under way.
func (w *Workspace) lookAtTree() { w.lookAtTreeFor(false) }

// lookAtTreeFor is lookAtTree; host: the host's look (poll starts it when
// lookForUnaccounted asked), which runs with the pane hidden too.
func (w *Workspace) lookAtTreeFor(host bool) {
	rv := &w.rv
	if rv.load == nil || rv.load.ChangeSet == nil || rv.off != "" || w.closed {
		return
	}
	if !host && !w.reviewShown() {
		rv.lookOnShow = true // no one looks at it: the look waits for it to be shown (poll)
		return
	}
	if rv.looking {
		rv.lookAgain = true
		return
	}
	w.mu.Lock()
	c := &w.chk
	c.on = false // no check starts beside this look; poll turns it on again after
	c.stopTimer()
	busy := c.stop != nil || w.treeRes != nil && w.treeRes.check // off now: it is taken in whatever it says
	w.mu.Unlock()
	if busy { // this look starts once the check is taken in (takeTreeLook); the verdict waits as for any look
		rv.looking = true
		if host {
			rv.hostAsk = true // the host's look, with its gaps, starts at the poll after (as after any look)
		} else {
			rv.lookAgain = true
		}
		return
	}
	rv.looking = true
	cs, look := rv.load.ChangeSet, reviewMoved
	if w.cfg.ReviewMoved != nil {
		look = w.cfg.ReviewMoved
	}
	ctx, cancel := context.WithTimeout(w.life, 60*time.Second)
	w.spawnLayer("review", "review tree look", func() {
		res := &treeLook{cs: cs, host: host} // a look that panicked did not finish
		start := time.Now()
		defer func() {
			res.took = time.Since(start)
			w.mu.Lock()
			w.treeRes = res
			w.mu.Unlock()
			w.wakeUp()
		}()
		defer cancel()
		moved, err := look(ctx, cs)
		if err == nil {
			res.moved, res.done = moved, true
		}
		res.cut = errors.Is(err, context.Canceled)
	})
}

// pollCheck is poll's word to the shown review's check: on while
// checkReview holds and no other look or load is under way; hidden,
// closed or marked, the check under way ends too (and hands over what it
// says, as any look) and the next is due at once. It arms the first
// check, 2 s after the last look landed, or at once when due.
func (w *Workspace) pollCheck() {
	rv := &w.rv
	shown := w.checkReview()
	on := shown && !rv.looking && !rv.loading
	w.mu.Lock()
	defer w.mu.Unlock()
	c := &w.chk
	c.on, c.unsure, c.restat, c.moved = on, rv.unsure, reviewRestat, reviewMoved
	if !on {
		c.cs = nil
		c.stopTimer()
		if !shown {
			c.due = true
			if c.stop != nil {
				c.stop()
			}
		}
		return
	}
	if c.cs != rv.load.ChangeSet {
		c.cs = rv.load.ChangeSet
		c.stopTimer()
	}
	if c.timer == nil && c.stop == nil && w.treeRes == nil {
		w.armCheck()
	}
}

// stopTimer ends the next check's wait. Under w.mu.
func (c *shownCheck) stopTimer() {
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
		c.gen++ // one that fired already and waits for w.mu does nothing
	}
}

// armCheck sets the next check 2 s on, or at once when due. Under w.mu.
func (w *Workspace) armCheck() {
	c := &w.chk
	c.gen++
	gen := c.gen
	d := 2 * time.Second
	if c.due {
		c.due, d = false, 0
	}
	c.timer = time.AfterFunc(d, func() { // the timer's goroutine: guarded as safego.Go's are (R100)
		defer safego.Catch("review check", func(what string, r any, stack []byte) { w.layerPanicked("review", what, r, stack) })
		w.runCheck(gen)
	})
}

// runCheck is the shown review's check, on its timer's goroutine: the
// rows' stats only (Restat) before fullNext, the whole look from it. A
// check that finished and found nothing, and that takes back no
// unconfirmed, arms the next and wakes nothing; any other result (a
// change, a look that did not finish, an unconfirmed to take back) is
// handed to the UI goroutine (takeTreeLook) with a wake, as any look's
// is, and so is any result once poll or an asked look turned the check
// off meanwhile (one a hide cancelled; a look asked while it ran waits
// for it: lookAgain, or hostAsk for the host's).
func (w *Workspace) runCheck(gen int) {
	w.mu.Lock()
	c := &w.chk
	if w.closed || !c.on || c.gen != gen || c.cs == nil {
		w.mu.Unlock()
		return
	}
	c.timer = nil
	cs, stat := c.cs, time.Now().Before(w.rv.fullNext)
	look := c.moved
	if stat {
		look = c.restat
	}
	ctx, cancel := context.WithTimeout(w.life, 60*time.Second)
	c.stop = cancel
	w.bg.Add(1) // Close waits for it: closed is set under w.mu before its Wait
	w.mu.Unlock()
	defer w.bg.Done() // after a panic's report (the Catch below runs first)
	defer safego.Catch("review check", func(what string, r any, stack []byte) { w.layerPanicked("review", what, r, stack) })

	res := &treeLook{cs: cs, stat: stat, check: true} // a look that panicked did not finish
	start := time.Now()
	func() {
		defer safego.Catch("review check", func(what string, r any, stack []byte) { w.layerPanicked("review", what, r, stack) })
		moved, err := look(ctx, cs)
		if err == nil {
			res.moved, res.done = moved, true
		}
		res.cut = errors.Is(err, context.Canceled) // a hide's cancel: no word of its own
	}()
	res.took = time.Since(start)
	cancel()

	w.mu.Lock()
	c.stop = nil
	if !stat {
		w.rv.fullNext = time.Now().Add(max(10*time.Second, 50*res.took))
	}
	quiet := res.done && res.moved == "" && (stat || !c.unsure)
	wake := false
	switch {
	case c.on && quiet && !w.closed:
		w.armCheck() // found nothing: the next
	case !w.closed:
		w.treeRes, wake = res, true // something to say, or poll or a look turned it off meanwhile: taken in as any look's
	}
	w.mu.Unlock()
	if wake {
		w.wakeUp()
	}
}

// endCheck stops the shown review's check for good (Close).
func (w *Workspace) endCheck() {
	w.mu.Lock()
	defer w.mu.Unlock()
	c := &w.chk
	c.on, c.cs = false, nil
	c.stopTimer()
	if c.stop != nil {
		c.stop()
	}
	c.gen++
}

// takeTreeLook takes in a finished look (poll). A look of a load the pane
// no longer shows says nothing of the one it shows.
func (w *Workspace) takeTreeLook() bool {
	w.mu.Lock()
	res := w.treeRes
	w.treeRes = nil
	w.mu.Unlock()
	if res == nil {
		return false
	}
	rv := &w.rv
	rv.looking = false
	if !res.stat && !res.check { // the check set its own
		w.mu.Lock()
		rv.fullNext = time.Now().Add(max(10*time.Second, 50*res.took))
		w.chk.due = false // the next check 2 s after this look (poll says due again while hidden)
		w.mu.Unlock()
	}
	if res.host {
		rv.hostN++
		rv.hostNext = time.Now().Add(hostGap(rv.hostN))
		if rv.hostAsk { // a report came during the look: its wake fired then
			time.AfterFunc(hostGap(rv.hostN), func() { // the timer's goroutine: guarded as safego.Go's are (R100)
				defer safego.Catch("host look wake", w.panicked)
				w.wakeUp()
			})
		}
	}
	if !w.reviewShown() && !res.host {
		// hidden since the look began: nothing is said of a review no one
		// looks at; it looks again when shown
		rv.lookAgain, rv.lookOnShow = false, true
		return true
	}
	if rv.load != nil && res.cs == rv.load.ChangeSet {
		if !res.stat || !res.done { // the rows' stats as loaded confirm nothing
			was := rv.unchecked
			rv.unsure = !res.done
			if !res.cut { // a cancelled look leaves the word as it was ("not checked" stays)
				rv.unchecked = !res.done
			}
			if rv.unchecked != was {
				w.refreshReview() // the claim's lines say it (claim.NotCheckedReload)
			}
		}
		if res.moved != "" && rv.moved == "" {
			rv.moved = res.moved
			if w.msg == "" || w.msgSend != w.msgN || w.msgN == 0 || !w.msgAt.IsZero() && w.now.Sub(w.msgAt) >= msgFor {
				// what the send said stands till its time is up: the header says this one too
				w.sayNote(w.movedNote(res.moved))
			}
			w.refreshReview() // the claim's lines carry the notice
		}
	}
	if rv.lookAgain {
		rv.lookAgain = false
		w.lookAtTree()
	}
	return true
}

// movedNote is the strip's notice of a change since the load (takeTreeLook);
// the reload that takes the change in takes it down (poll), by its words.
func (w *Workspace) movedNote(name string) string {
	return display.SafeLine(name) + " changed since the review loaded" + w.keySaid(CmdReviewReload, ": %s reloads")
}

// checkReview reports whether the shown review checks the tree itself
// (F2(ii)): a look 2 s after the last one landed (runCheck), the rows' stats
// only (Restat, ~1 ms per 300 rows) but the whole look from fullNext on,
// max(10 s, 50x the last whole look's time) after it. Until the head says
// changed since loaded, with no host call or focus change, a listed file's
// change is seen within ~2 s and any other within ~12 s. Never while the
// pane is hidden or closed (F2(i)'s host looks are for that), nor for a
// remote workspace, whose every look is a call to it.
func (w *Workspace) checkReview() bool {
	rv := &w.rv
	return rv.load != nil && rv.load.ChangeSet != nil && rv.moved == "" && rv.off == "" && !w.closed &&
		!w.cfg.Remote && w.cfg.ReviewMoved == nil && w.reviewShown()
}

// hostGap is the least time from one host look's end to the next one's
// start: 1 s after the first of a load, doubling to 8 s. A host reporting
// without end (a build into a folder ignored since the load) costs at most
// 4 looks in a load's first 15 s and one each 8 s after.
func hostGap(n int) time.Duration { return time.Second << min(max(n-1, 0), 3) }

// lookForUnaccounted is a host's notice (CheckDisk) of a write to name, a
// path the loaded review holds no row for: a new file, a move's new name,
// a first write to a tracked file, open or not. It asks for the host's
// look at the tree, whose git list decides, as git does, whether it is a
// change (ignore rules, tracked files, case); a change found says
// "changed since loaded" as any look's does, and nothing reloads. A notice
// during a load waits for it to land. On the UI goroutine, no file system
// call: let go are names outside the tree and .git's insides; a name
// with "." or ".." segments is never let go by them (a remote store
// resolves links before "..").
func (w *Workspace) lookForUnaccounted(name string) {
	rv := &w.rv
	if rv.load == nil || rv.load.ChangeSet == nil || name == "" || name == "." ||
		path.IsAbs(name) || filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
		return // no review, or not inside the tree (a library file is named by its own path)
	}
	segs := strings.Split(name, "/")
	if !slices.Contains(segs, ".") && !slices.Contains(segs, "..") {
		if slices.ContainsFunc(segs, func(s string) bool { return strings.EqualFold(s, ".git") }) {
			return // R48: .git's bytes are never a reason; git lists nothing there
		}
	}
	if !rv.hostAsk {
		rv.hostAsk = true
		time.AfterFunc(max(time.Until(rv.hostNext), 0), func() { // the timer's goroutine: guarded as safego.Go's are (R100)
			defer safego.Catch("host look wake", w.panicked)
			w.wakeUp()
		})
	}
}
