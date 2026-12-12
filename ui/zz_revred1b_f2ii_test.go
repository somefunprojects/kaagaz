package ui

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// revred1bRetryPort fails the first Send with ErrUncertain and holds the
// second Send until release is closed (or ctx ends) so a tree look can land
// while CmdRetry's strip note is up.
type revred1bRetryPort struct {
	*g84Port
	mu      sync.Mutex
	calls   int
	release chan struct{}
}

func (p *revred1bRetryPort) Send(ctx context.Context, id agentport.SessionID, pr agentport.Prompt) (agentport.Acceptance, error) {
	p.mu.Lock()
	p.calls++
	n := p.calls
	p.mu.Unlock()
	if n == 1 {
		return agentport.Acceptance{}, agentport.ErrUncertain
	}
	select {
	case <-p.release:
	case <-ctx.Done():
		return agentport.Acceptance{}, ctx.Err()
	}
	return p.g84Port.Send(ctx, id, pr)
}

// MINOR: retryUncertain (CmdRetry) is part of the send path ("sends the oldest
// uncertain batch again"), posting "Resending batch N (may arrive twice)" or
// "Could not resend batch N: <err>", but does not run defer w.sendNotes()().
// A tree look landing while that note is up replaces it with
// "<path> changed since the review loaded".
func TestZZRevRed1bF2iiRetryUncertainOverwrittenByLook(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	uiMBGit(t, dir, "init", "-q", "-b", "main", root)
	uiMBWrite(t, root, "a.txt", "alpha\nbeta\n")
	uiMBWrite(t, root, "b.txt", "one\ntwo\n")
	uiMBGit(t, root, "add", "-A")
	uiMBGit(t, root, "commit", "-q", "-m", "start")
	uiMBGit(t, root, "checkout", "-q", "-b", "feat")
	uiMBWrite(t, root, "a.txt", "alpha\nBETA\n")
	uiMBWrite(t, root, "b.txt", "one\nTWO\n")

	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	rp := &revred1bRetryPort{g84Port: &g84Port{root: root}, release: release}
	l, err := OpenLoop(LoopOptions{
		Root:     root,
		StateDir: filepath.Join(dir, "state"),
		Open:     "a.txt",
		Font:     testFont(),
		Port:     rp,
		Strict:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	w := l.W
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	if !w.reviewShown() || w.rv.shown == nil {
		t.Fatalf("premise: review not shown (shown=%v, doc=%v)", w.reviewShown(), w.rv.shown)
	}

	ad := w.DocumentOf("a.txt")
	snap := ad.Buf.Snapshot()
	at := strings.Index(snap.Text().String(), "BETA")
	if at < 0 {
		t.Fatal("premise: BETA not in a.txt")
	}
	if _, err := l.Book.Add("a.txt", comments.Selection{Rev: uint64(snap.Rev()), Start: at, End: at + len("BETA")}, "check this", comments.Human); err != nil {
		t.Fatal(err)
	}

	w.Run(s.h, CmdSend)
	s.until("batch uncertain", func() bool {
		bs := l.Book.Batches()
		return len(bs) == 1 && bs[0].Delivery == comments.Uncertain && !w.sealing
	})
	s.settle()

	// Retry the uncertain batch: strip shows "Resending batch 1 (may arrive twice)".
	w.Run(s.h, CmdRetry)
	s.frame()
	if got := w.Message(); !strings.Contains(got, "Resending batch 1") {
		t.Fatalf("premise: expected resend note, got %q", got)
	}

	// File changes on disk and the tree look lands while the resend note is up (< 6 s).
	uiMBWrite(t, root, "b.txt", "one\nTWO\nthree\n")
	w.lookAtTree()
	s.until("look marks moved", func() bool { return w.rv.moved != "" && !w.LookingAtTree() })
	s.frame()

	if got := w.Message(); !strings.Contains(got, "Resending batch 1") {
		t.Fatalf("tree look replaced CmdRetry's resend note: got %q", got)
	}
}

// MINOR: takeTreeLook skips its own changed-since w.say while a send note is
// up (w.msgSend == w.msgN), but immediately calls w.refreshReview(). When a
// prior reload failed (rv.err != "" && rv.baseGone == ""), refreshReview()
// unconditionally calls w.say("Could not reload review: %s", rv.err),
// overwriting the active send refusal note anyway.
func TestZZRevRed1bF2iiTakeTreeLookRefreshOverwritesSendNoteOnPrevReloadErr(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	uiMBGit(t, dir, "init", "-q", "-b", "main", root)
	uiMBWrite(t, root, "a.txt", "alpha\nbeta\n")
	uiMBWrite(t, root, "b.txt", "one\ntwo\n")
	uiMBGit(t, root, "add", "-A")
	uiMBGit(t, root, "commit", "-q", "-m", "start")
	uiMBGit(t, root, "checkout", "-q", "-b", "feat")
	uiMBWrite(t, root, "a.txt", "alpha\nBETA\n")
	uiMBWrite(t, root, "b.txt", "one\nTWO\n")

	var loads atomic.Int32
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	ap := &revred1Port{g84Port: &g84Port{root: root}, blankID: true}
	w, err := New(Config{
		Root:   root,
		Base:   "main",
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   ap,
		Font:   testFont(),
		Strict: true,
		ReviewLoad: func(ctx context.Context, base string, opts changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			if loads.Add(1) == 1 {
				cs, err := changeset.Load(ctx, root, base, "", opts)
				return cs, nil, err
			}
			return nil, nil, errors.New("transient git error")
		},
	}, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	s := newSurface(t, w)
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	if !w.reviewShown() || w.rv.shown == nil {
		t.Fatalf("premise: review not shown (shown=%v, doc=%v)", w.reviewShown(), w.rv.shown)
	}

	// Trigger a failed reload so rv.err is set while rv.shown keeps the loaded review.
	before := w.ReviewLoads()
	w.Run(s.h, CmdReviewReload)
	s.until("failed reload landed", func() bool { return w.ReviewLoads() > before && !w.rv.loading })
	s.settle()
	if w.rv.err == "" || w.rv.shown == nil {
		t.Fatalf("premise: expected failed reload with shown doc (err=%q, shown=%v)", w.rv.err, w.rv.shown)
	}

	// Send fails in seal() -> "Batch 1 could not be sent: ...", marked by sendNotes().
	ad := w.DocumentOf("a.txt")
	snap := ad.Buf.Snapshot()
	at := strings.Index(snap.Text().String(), "BETA")
	if at < 0 {
		t.Fatal("premise: BETA not in a.txt")
	}
	if _, err := book.Add("a.txt", comments.Selection{Rev: uint64(snap.Rev()), Start: at, End: at + len("BETA")}, "check this", comments.Human); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdSend)
	s.until("send failure note", func() bool { return strings.Contains(w.Message(), "could not be sent") })
	s.frame()
	if w.msgSend != w.msgN {
		t.Fatalf("premise: expected send note marked (msgSend=%d, msgN=%d)", w.msgSend, w.msgN)
	}

	// File changes on disk and the tree look lands while the send refusal is up (< 6 s).
	uiMBWrite(t, root, "b.txt", "one\nTWO\nthree\n")
	w.lookAtTree()
	s.until("look marks moved", func() bool { return w.rv.moved != "" && !w.LookingAtTree() })
	s.frame()

	if got := w.Message(); !strings.Contains(got, "could not be sent") {
		t.Fatalf("takeTreeLook's refreshReview replaced send refusal note: got %q", got)
	}
}
