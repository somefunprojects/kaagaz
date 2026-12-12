package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

const changedNotice = "changed since the review loaded"

// noticeRig is a remote review whose look (ReviewMoved) says main.go
// changed while moved is set, and whose load fails while fail is set
// (failGeneric, or failBaseGone: the named base is missing).
type noticeRig struct {
	w     *Workspace
	moved atomic.Bool
	fail  atomic.Int32
	pump  func()
}

const (
	failNone = iota
	failGeneric
	failBaseGone
)

func newNoticeRig(t *testing.T) *noticeRig {
	t.Helper()
	root := "/remote/ui-notice"
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	r := &noticeRig{}
	w, err := New(Config{
		Root:   root,
		Remote: true,
		Store:  newMemStore(map[string]string{filepath.Join(root, "main.go"): "package main\n\nfunc Main() {\n\tprintln(\"new\")\n}\n"}),
		Font:   testFont(),
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
		Strict: true,
		Base:   "main", // a named base: a missing one is "base gone" (baseGoneLine), not "Could not reload"
		ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			switch r.fail.Load() {
			case failGeneric:
				return nil, nil, errors.New("server restarted")
			case failBaseGone:
				return nil, nil, fmt.Errorf("server: %w", changeset.ErrBaseMissing)
			}
			cs, facts := makeSyntheticRemoteCS(root)
			return cs, facts, nil
		},
		ReviewMoved: func(context.Context, *changeset.ChangeSet) (string, error) {
			if r.moved.Load() {
				return "main.go", nil
			}
			return "", nil
		},
	}, "main.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	r.w = w
	var cv testCanvas
	r.pump = func() {
		w.Frame(nopHost{}, port.FrameInfo{Size: port.Point{X: 1000, Y: 600}, Scale: 1}, &cv, testShaper{})
	}
	r.until(t, "the review loads", func() bool { return len(w.ReviewItems()) > 0 && !w.rv.loading && !w.rv.looking })
	return r
}

func (r *noticeRig) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		r.pump()
		if ok() {
			return
		}
	}
	t.Fatalf("never: %s (msg %q, moved %q)", what, r.w.msg, r.w.rv.moved)
}

// noticeUp puts the notice up by the look that says it (takeTreeLook).
func (r *noticeRig) noticeUp(t *testing.T) {
	t.Helper()
	r.moved.Store(true)
	r.w.lookAtTree()
	r.until(t, "the notice is said", func() bool { return r.w.rv.moved != "" && !r.w.rv.looking })
	if !strings.Contains(r.w.msg, "main.go "+changedNotice) {
		t.Fatalf("notice not in the strip: %q", r.w.msg)
	}
}

// reload runs the load that takes the change in, as ctrl-alt-L does.
func (r *noticeRig) reload(t *testing.T, fail int32) {
	t.Helper()
	r.moved.Store(false)
	r.fail.Store(fail)
	loads := r.w.rv.loads
	r.w.loadReview()
	r.until(t, "the reload lands", func() bool { return r.w.rv.loads > loads && !r.w.rv.loading && !r.w.rv.looking })
}

func TestReloadClearsChangedNotice(t *testing.T) {
	r := newNoticeRig(t)
	r.noticeUp(t)
	r.reload(t, failNone)
	if r.w.rv.moved != "" {
		t.Fatalf("reload left moved %q", r.w.rv.moved)
	}
	if strings.Contains(r.w.msg, changedNotice) {
		t.Fatalf("a reload that took the change in left the notice up: %q", r.w.msg)
	}
}

func TestReloadKeepsOtherMessage(t *testing.T) {
	r := newNoticeRig(t)
	r.noticeUp(t)
	r.w.say("not saved: disk full")
	r.reload(t, failNone)
	if r.w.rv.moved != "" {
		t.Fatalf("reload left moved %q", r.w.rv.moved)
	}
	if r.w.msg != "not saved: disk full" {
		t.Fatalf("a reload took down a message about something else: %q", r.w.msg)
	}
}

// a reload that fails takes nothing in: moved stays (the head still says
// it). A base gone says no strip note of its own (refreshReview), so the
// notice must be the strip's still, word for word; a generic failure's
// "Could not reload review" replaces it, as on editor before this piece.
func TestReloadFailedKeepsChangedNotice(t *testing.T) {
	t.Run("base-gone", func(t *testing.T) {
		r := newNoticeRig(t)
		r.noticeUp(t)
		want := r.w.msg
		r.reload(t, failBaseGone)
		if r.w.rv.baseGone == "" {
			t.Fatalf("the load did not fail as base gone (err %q)", r.w.rv.err)
		}
		if r.w.rv.moved == "" {
			t.Fatal("a failed reload cleared moved")
		}
		if r.w.msg != want {
			t.Fatalf("a failed reload took the true notice down: %q, want %q", r.w.msg, want)
		}
	})
	t.Run("generic", func(t *testing.T) {
		r := newNoticeRig(t)
		r.noticeUp(t)
		r.reload(t, failGeneric)
		if r.w.rv.moved == "" {
			t.Fatal("a failed reload cleared moved")
		}
		if !strings.Contains(r.w.msg, changedNotice) && !strings.Contains(r.w.msg, "server restarted") {
			t.Fatalf("a failed reload left the strip saying neither the change nor the failure: %q", r.w.msg)
		}
	})
}
