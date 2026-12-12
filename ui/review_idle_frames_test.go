package ui

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// The shown review's own check (F2(ii)) wakes no frame unless it found
// something: an idle editor with the review shown draws what it does when
// the review does not check. These tests drive frames as a host does, only when
// the workspace asked for one (a wake, Invalidate, InvalidateAt), and count
// them.

type idleRig struct {
	t    *testing.T
	root string
	w    *Workspace
	sf   *textsurface.Surface
}

// idleOpen opens a workspace on a small tree with one change (k.txt), the
// review shown, no file watch poll (its wakes are not the review's).
func idleOpen(t *testing.T) *idleRig {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	r := &idleRig{t: t, root: filepath.Join(dir, "ws")}
	uiMBGit(t, dir, "init", "-q", "-b", "main", r.root)
	uiMBWrite(t, r.root, "k.txt", "k1\nk2\n")
	uiMBWrite(t, r.root, "n.txt", "one\n")
	uiMBWrite(t, r.root, "d.txt", "d1\nd2\n")
	uiMBGit(t, r.root, "add", "-A")
	uiMBGit(t, r.root, "commit", "-q", "-m", "start")
	uiMBWrite(t, r.root, "k.txt", "k1\nK2\n")
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	w, err := New(Config{
		Root:       r.root,
		Base:       "HEAD",
		Font:       testFont(),
		Book:       book,
		Marks:      reviewdoc.NewMemStore(),
		Port:       fake.New(),
		Store:      filestore.Local{Poll: 24 * time.Hour},
		MadeOnHost: true,
	}, "n.txt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	r.w = w
	r.sf = textsurface.New(w, textsurface.Options{Cols: 160, Rows: 39})
	settleTextSurface(t, r.sf, w)
	if !w.reviewShown() || !w.checkReview() || len(w.ReviewItems()) == 0 {
		t.Fatalf("premise: the review is not shown and checking (shown=%v check=%v items=%d)", w.reviewShown(), w.checkReview(), len(w.ReviewItems()))
	}
	return r
}

// frames runs for d as a host does: a frame only when one was asked for.
// It stops early when until says so.
func (r *idleRig) frames(d time.Duration, until func() bool) (n int, ok bool) {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		n += r.tick()
		if until != nil && until() {
			return n, true
		}
	}
	return n, false
}

// tick draws a frame if one was asked for (1) or not (0).
func (r *idleRig) tick() int {
	now := time.Now()
	if wake := r.sf.WakeAt(); r.sf.Dirty() || !wake.IsZero() && !now.Before(wake) {
		r.sf.Frame(now)
		return 1
	}
	return 0
}

// together drives the rigs' frames side by side for d; how many each drew.
func together(d time.Duration, rigs ...*idleRig) []int {
	n := make([]int, len(rigs))
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		for i, r := range rigs {
			n[i] += r.tick()
		}
	}
	return n
}

// checksOff is the rig as it was before F2(ii): the shown review does not
// check the tree of its own (a host's look, as a remote's, turns it off).
// Its frames are the idle editor's own (the caret's blink, ~2 a second).
func (r *idleRig) checksOff() {
	r.w.cfg.ReviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) { return cs.Moved(ctx) }
	r.sf.Frame(time.Now())
	if r.w.checkReview() {
		r.t.Fatal("premise: the review still checks")
	}
}

// wholeSoon makes the next check a whole look (fullNext due now).
func (r *idleRig) wholeSoon() {
	r.w.mu.Lock()
	r.w.rv.fullNext = time.Now()
	r.w.mu.Unlock()
}

func (r *idleRig) cov() string { s, _ := r.w.Coverage(); return s }

// countLooksBy counts stat checks and whole looks per load (a ChangeSet).
func countLooksBy(t *testing.T) (stats, wholes func(*changeset.ChangeSet) int) {
	var mu sync.Mutex
	st, wh := map[*changeset.ChangeSet]int{}, map[*changeset.ChangeSet]int{}
	rs, rm := reviewRestat, reviewMoved
	reviewRestat = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		mu.Lock()
		st[cs]++
		mu.Unlock()
		return rs(ctx, cs)
	}
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		mu.Lock()
		wh[cs]++
		mu.Unlock()
		return rm(ctx, cs)
	}
	t.Cleanup(func() { reviewRestat, reviewMoved = rs, rm })
	get := func(m map[*changeset.ChangeSet]int) func(*changeset.ChangeSet) int {
		return func(cs *changeset.ChangeSet) int { mu.Lock(); defer mu.Unlock(); return m[cs] }
	}
	return get(st), get(wh)
}

// The guard: 5 s idle with the review shown and nothing changing, both
// kinds of check run (stats each 2 s, one whole look), and the editor
// draws no more frames than the same one whose review does not check
// (the caret's blink). On editor before this test each check drew two
// more (its timer's wake, then its result's): 4 to 6 more here.
func TestReviewIdleFramesShownReviewDrawsNoFrameForItsChecks(t *testing.T) {
	on, off := idleOpen(t), idleOpen(t)
	off.checksOff()
	stats, wholes := countLooksBy(t)
	on.sf.Frame(time.Now()) // poll takes in the hooks
	on.wholeSoon()
	cs := on.w.rv.load.ChangeSet
	n := together(5*time.Second, on, off)
	if s, h := stats(cs), wholes(cs); s < 1 || h < 1 {
		t.Fatalf("premise: 5 s shown and idle: %d stat checks, %d whole looks (want >= 1 each)", s, h)
	}
	if n[0] > n[1]+1 {
		t.Errorf("5 s idle with the review shown drew %d frames, %d without its checks: its checks that found nothing drew frames", n[0], n[1])
	}
	if c := on.cov(); strings.Contains(c, claim.ChangedShort) || strings.Contains(c, claim.Unconfirmed) {
		t.Errorf("idle checks said something: %q", c)
	}
}

// A change between two checks still wakes a frame and shows within the
// check's 2 s (a listed file: the stat check), and a new file within the
// whole look's turn, with frames only when asked for.
func TestReviewIdleFramesChangeBetweenChecksStillShows(t *testing.T) {
	t.Run("listed", func(t *testing.T) {
		r := idleOpen(t)
		r.frames(time.Second, nil) // half way between two checks
		uiMBWrite(t, r.root, "k.txt", "k1\nK2\nk3\n")
		start := time.Now()
		if _, ok := r.frames(3500*time.Millisecond, func() bool { return strings.Contains(r.cov(), claim.ChangedShort) }); !ok {
			t.Fatalf("a listed file's change not shown in 3.5 s: %q", r.cov())
		}
		if d := time.Since(start); d > 2500*time.Millisecond {
			t.Errorf("a listed file's change shown after %v (want within the 2 s check)", d)
		}
		if !strings.Contains(r.w.Message(), "k.txt changed since the review loaded") {
			t.Errorf("strip %q", r.w.Message())
		}
	})
	t.Run("new_file", func(t *testing.T) {
		r := idleOpen(t)
		r.frames(time.Second, nil)
		r.wholeSoon()
		uiMBWrite(t, r.root, "brandnew.txt", "new\n")
		if _, ok := r.frames(3500*time.Millisecond, func() bool { return strings.Contains(r.cov(), claim.ChangedShort) }); !ok {
			t.Fatalf("a new file not shown by the whole look in 3.5 s: %q", r.cov())
		}
	})
}

// A hidden review, a remote one, a closed review tab and a closed
// workspace run no check timer and wake nothing.
func TestReviewIdleFramesNoTimerHiddenRemoteOrClosed(t *testing.T) {
	for _, tc := range []string{"hidden", "remote", "review_closed", "workspace_closed"} {
		t.Run(tc, func(t *testing.T) {
			r := idleOpen(t)
			w := r.w
			stats, wholes := countLooksBy(t)
			cs := w.rv.load.ChangeSet
			switch tc {
			case "hidden":
				w.cfg.Layout = LayoutFile
				w.Run(r.sf, CmdFilePane)
			case "remote":
				w.cfg.Remote = true
			case "review_closed":
				v := w.reviewTab()
				if v == nil {
					t.Fatal("premise: no review tab")
				}
				w.closeReview(r.sf, w.whereIs(v), v)
			case "workspace_closed":
				w.Close()
			}
			if tc != "workspace_closed" {
				settleTextSurface(t, r.sf, w)
				if w.checkReview() {
					t.Fatal("premise: the review still checks")
				}
			}
			var wakes atomic.Int32
			w.SetWake(func() { wakes.Add(1) })
			time.Sleep(2500 * time.Millisecond)
			if n, s, h := wakes.Load(), stats(cs), wholes(cs); n+int32(s+h) > 0 {
				t.Errorf("%s: %d wakes, %d stat checks, %d whole looks in 2.5 s", tc, n, s, h)
			}
		})
	}
}

// Two windows, each with its review shown: each checks its own tree, draws
// no frame for it, and shows its own change.
func TestReviewIdleFramesTwoWorkspaces(t *testing.T) {
	a, b, off := idleOpen(t), idleOpen(t), idleOpen(t)
	off.checksOff()
	stats, _ := countLooksBy(t)
	a.sf.Frame(time.Now())
	b.sf.Frame(time.Now())
	csA, csB := a.w.rv.load.ChangeSet, b.w.rv.load.ChangeSet
	n := together(4500*time.Millisecond, a, b, off)
	if stats(csA) < 1 || stats(csB) < 1 {
		t.Fatalf("premise: checks %d and %d in 4.5 s", stats(csA), stats(csB))
	}
	if n[0] > n[2]+1 || n[1] > n[2]+1 {
		t.Errorf("idle: %d and %d frames drawn, %d without checks", n[0], n[1], n[2])
	}
	uiMBWrite(t, b.root, "k.txt", "k1\nK2\nb\n")
	for end := time.Now().Add(3500 * time.Millisecond); time.Now().Before(end) && !strings.Contains(b.cov(), claim.ChangedShort); {
		together(20*time.Millisecond, a, b)
	}
	if !strings.Contains(b.cov(), claim.ChangedShort) || strings.Contains(a.cov(), claim.ChangedShort) {
		t.Errorf("b's change: a %q, b %q", a.cov(), b.cov())
	}
}

// A check that panics or times out is handed to the UI goroutine (the
// claim is unconfirmed) and the next check is still set.
func TestReviewIdleFramesCheckPanicOrTimeoutRearms(t *testing.T) {
	for _, tc := range []string{"panic", "timeout"} {
		t.Run(tc, func(t *testing.T) {
			r := idleOpen(t)
			w := r.w
			w.cfg.Strict = false
			var downs atomic.Int32
			w.cfg.OnServiceDown = func(string, string, any, []byte) { downs.Add(1) }
			var calls atomic.Int32
			prev := reviewRestat
			reviewRestat = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
				if calls.Add(1) == 1 {
					if tc == "panic" {
						panic("injected check panic")
					}
					return "", context.DeadlineExceeded
				}
				return prev(ctx, cs)
			}
			t.Cleanup(func() { reviewRestat = prev })
			r.sf.Frame(time.Now())
			if _, ok := r.frames(3*time.Second, func() bool { return r.w.rv.unsure }); !ok {
				t.Fatalf("the failed check was not taken in: calls %d, cov %q", calls.Load(), r.cov())
			}
			if tc == "panic" && downs.Load() != 1 {
				t.Errorf("the panic was reported %d times (want 1)", downs.Load())
			}
			if _, ok := r.frames(3*time.Second, func() bool { return calls.Load() >= 2 }); !ok {
				t.Fatalf("no check after the failed one in 3 s (%d)", calls.Load())
			}
		})
	}
}

// Close while a check runs: Close waits for it and nothing wakes after.
func TestReviewIdleFramesCloseDuringCheck(t *testing.T) {
	r := idleOpen(t)
	started := make(chan struct{}, 1)
	prev := reviewRestat
	reviewRestat = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return "", ctx.Err()
	}
	t.Cleanup(func() { reviewRestat = prev })
	r.sf.Frame(time.Now())
	if _, ok := r.frames(4*time.Second, func() bool { return len(started) > 0 }); !ok {
		t.Fatal("premise: no check started")
	}
	var wakes atomic.Int32
	r.w.SetWake(func() { wakes.Add(1) })
	r.w.Close()
	n := wakes.Load()
	time.Sleep(2500 * time.Millisecond)
	if m := wakes.Load(); m != n {
		t.Errorf("%d wakes after Close returned", m-n)
	}
}
