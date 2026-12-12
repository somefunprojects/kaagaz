package ui

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

// SMALL (Promise 2):
// Promise 2 says "Reloading review…" shows only while the reload runs, not
// for the note's full 6 s. When cmd-alt-R is pressed twice (queueing a second
// reload via w.rv.again) and the user hides the review tab before load 1
// finishes, load 1 ends (w.rv.loading == false) and load 2 does not start
// while hidden (!w.reviewShown()), yet ui/review.go:877 refuses to clear
// "Reloading review…" because w.rv.again and w.reviewDirty remain true.
func TestZZRev1PaneWordsReloadNoteStaysWhenPaneHidden(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	uiMBGit(t, dir, "init", "-q", "-b", "main", root)
	uiMBWrite(t, root, "a.txt", "alpha\nbeta\n")
	uiMBGit(t, root, "add", "-A")
	uiMBGit(t, root, "commit", "-q", "-m", "start")
	uiMBGit(t, root, "checkout", "-q", "-b", "feat")
	uiMBWrite(t, root, "a.txt", "alpha\nBETA\n")

	var loads atomic.Int32
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	ap := fake.New(agentport.SessionInfo{ID: "s1", Title: "agent", Active: true, State: agentport.StateIdle})

	w, err := New(Config{
		Root:   root,
		Base:   "main",
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   ap,
		Font:   testFont(),
		Strict: true,
		ReviewLoad: func(ctx context.Context, base string, opts changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			if loads.Add(1) == 2 {
				select {
				case entered <- struct{}{}:
				default:
				}
				select {
				case <-release:
				case <-ctx.Done():
					return nil, nil, ctx.Err()
				}
			}
			cs, err := changeset.Load(ctx, root, base, "", opts)
			return cs, nil, err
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

	// First reload starts and blocks inside ReviewLoad.
	if !w.Run(s.h, CmdReviewReload) {
		t.Fatal("premise: first CmdReviewReload returned false")
	}
	s.frame()
	<-entered
	if !w.rv.loading || w.Message() != "Reloading review…" {
		t.Fatalf("premise: expected loading=true and reload note, got loading=%v msg=%q", w.rv.loading, w.Message())
	}

	// Second reload queues w.rv.again=true while load 1 is still running.
	if !w.Run(s.h, CmdReviewReload) || !w.rv.again {
		t.Fatalf("premise: second CmdReviewReload did not queue again (again=%v msg=%q)", w.rv.again, w.Message())
	}

	// Hide the review tab (focus it and close it) before load 1 lands.
	if w.Focus() != "review" {
		w.Run(s.h, CmdReviewPane)
	}
	if !w.Run(s.h, CmdTabClose) {
		t.Fatal("premise: CmdTabClose returned false")
	}
	s.frame()
	if w.reviewShown() {
		t.Fatal("premise: review pane is still shown")
	}

	// Let load 1 finish: no reload is running now (loading == false) because
	// the review tab is hidden.
	close(release)
	s.until("load 1 finished", func() bool { return !w.rv.loading })
	s.frame()

	if w.rv.loading {
		t.Fatal("premise: a reload is still running")
	}
	if m := w.Message(); m == "Reloading review…" {
		t.Errorf("no reload is running after hiding the review pane (loading=%v, again=%v, dirty=%v), yet note %q stands",
			w.rv.loading, w.rv.again, w.reviewDirty.Load(), m)
	}
}

// SMALL (Promise 4 — other "1 lines"-style plurals left in the Review pane):
// ui/agentorder.go:752 says "Agent order: 1 stops" when setting a 1-stop order.
func TestZZRev1PaneWordsAgentOrderOneStop(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w, s := r.l.W, r.s
	title, parts, ps := wire.ParseOrder("# one stop\n\ncheck\nk.txt:2\n")
	if len(ps) > 0 {
		t.Fatalf("premise: ParseOrder: %v", ps)
	}
	for i := range parts {
		parts[i].Stop.Path = filepath.Join(r.root, parts[i].Stop.Path)
	}
	ctrl := NewControl(w, wire.NewHub(nil))
	done := make(chan error, 1)
	go func() {
		_, err := ctrl.Show(context.Background(), wire.ShowRequest{
			Kind:  wire.ShowReviewOrder,
			Title: title,
			Tour:  parts,
		})
		done <- err
	}()
	var err error
	s.until("ShowReviewOrder answered", func() bool {
		select {
		case err = <-done:
			return true
		default:
			return false
		}
	})
	if err != nil {
		t.Fatalf("premise: ShowReviewOrder failed: %v", err)
	}
	s.settle()
	if m := w.Message(); strings.Contains(m, "1 stops") {
		t.Errorf("1-stop agent order strip note uses plural: %q", m)
	}
}
