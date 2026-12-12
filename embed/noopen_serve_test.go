package embed

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// serveWait mirrors cmd/kgz handshakeWait; used ONLY by answersWithin and
// TestServeAnswersWithNoFileOpen (already in scripts/check.serial).
const serveWait = 3 * time.Second

// answerWait bounds a failure in tests that only need an answer eventually,
// not the 3 s promise.
const answerWait = 30 * time.Second

// kgzWait bounds a failure, not a promise.
const kgzWait = answerWait

// answersWithin runs call and fails t unless it returns within serveWait
// (scaled by loadbudget): an answer, an error included, is what is promised;
// silence is the bug.
func answersWithin[T any](t *testing.T, what string, call func(ctx context.Context) (T, error)) (T, error) {
	t.Helper()
	budget := loadbudget.Budget(serveWait)
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	start := time.Now()
	v, err := call(ctx)
	if errors.Is(err, context.DeadlineExceeded) || time.Since(start) >= budget {
		t.Fatalf("%s: no answer within %s (budget %s for %s, factor %.2fx; err %v)", what, budget, budget, serveWait, loadbudget.Factor(), err)
	}
	return v, err
}

func gitInit(t *testing.T, root string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "one"},
	} {
		if out, err := testgit.Command(root, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

// serveNoFile is a served editor with no file open.
func serveNoFile(t *testing.T, o Options) (*rig, *inproc.Listener) {
	t.Helper()
	r := newRig(t, o)
	l := inproc.Listen("noopen")
	if err := r.ed.Serve(context.Background(), l, ServeOptions{Workspace: "ws-1"}); err != nil {
		t.Fatal(err)
	}
	return r, l
}

// The host's report (279c25e3, 7fe75bb7): an embedded editor with no file
// open never answered kgz. It answers at once, with the same HELLO it
// states once a file is open, and every request is answered.
func TestServeAnswersWithNoFileOpen(t *testing.T) {
	loadbudget.Watch(t)
	root := localRoot(t)
	gitInit(t, root)
	r, l := serveNoFile(t, Options{Root: root})

	dialBudget := loadbudget.Budget(serveWait)
	c, err := dial(t, l, "ws-1", dialBudget)
	if err != nil {
		t.Fatalf("kgz with no file open: %v (want an answer within %s)", err, dialBudget)
	}
	hello := c.Workspace()
	if hello.ID != "ws-1" || hello.Worktree == "" || hello.Base != "" || hello.BaseLabel != "not resolved yet" {
		t.Fatalf("HELLO with no file open states %+v, want ws-1, worktree, and unresolved base", hello)
	}
	if _, err := dial(t, l, "ws-other", loadbudget.Budget(serveWait)); !errors.Is(err, wire.ErrWorkspace) {
		t.Fatalf("a kgz of another workspace with no file open: %v, want refused", err)
	}

	// kgz review text: the review, with no file open.
	v, err := answersWithin(t, "review text", func(ctx context.Context) (wire.ViewInfo, error) {
		return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	})
	if err != nil || v.Text == "" {
		t.Fatalf("review text with no file open: %+v %v", v, err)
	}
	// kgz review (shown): answered, an error saying why, not silence.
	if _, err := answersWithin(t, "review", func(ctx context.Context) (wire.ViewInfo, error) {
		return c.Show(ctx, wire.ShowRequest{ID: "review", Kind: wire.ShowReview})
	}); err == nil || !strings.Contains(err.Error(), "no file") {
		t.Fatalf("review shown with no file open: %v, want a refusal naming why", err)
	}
	// kgz resolve: read-only, no workspace made.
	res, err := answersWithin(t, "resolve", func(ctx context.Context) (wire.Resolution, error) {
		return c.Resolve(ctx, wire.ResolveRequest{Refs: []wire.Ref{{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}}, {Path: "nope.go"}}})
	})
	if err != nil || len(res.Items) != 2 || res.Items[0].State != wire.Found || res.Items[1].State != wire.Missing {
		t.Fatalf("resolve with no file open: %+v %v", res, err)
	}
	if ws := r.ed.cl.ws.Load(); ws == nil || ws.HasFile() {
		t.Fatal("a read-only request opened a file (or no workspace: it is made before any file)")
	}
	// kgz save-all: nothing is unsaved.
	fr, err := answersWithin(t, "save-all", func(ctx context.Context) ([]wire.FileResult, error) {
		return c.Files(ctx, wire.FilesRequest{Do: "save-all"})
	})
	if err != nil || len(fr) != 0 {
		t.Fatalf("save-all with no file open: %+v %v", fr, err)
	}
	// kgz comment: the file becomes the first one open.
	ci, err := answersWithin(t, "comment", func(ctx context.Context) (wire.CommentInfo, error) {
		return c.Comment(ctx, wire.CommentRequest{ID: "c1", Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}}, Body: "why"})
	})
	if err != nil || ci.Drafts != 1 {
		t.Fatalf("comment with no file open: %+v %v", ci, err)
	}
	r.state("a.go open", func(s State) bool { return s.Path == "a.go" })
	// The same workspace identity once a file is open (Base is now resolved
	// after the review text load above).
	c2, err := dial(t, l, "ws-1", loadbudget.Budget(serveWait))
	if err != nil {
		t.Fatal(err)
	}
	if got := c2.Workspace(); got.ID != hello.ID || got.Worktree != hello.Worktree || got.Base == "" {
		t.Fatalf("HELLO identity changed when the first file opened: %+v, was %+v", got, hello)
	}
	// The first connection goes on, now against the workspace.
	if v, err := answersWithin(t, "open", func(ctx context.Context) (wire.ViewInfo, error) {
		return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "b.go"}})
	}); err != nil || v.Path != "b.go" {
		t.Fatalf("open after the first file: %+v %v", v, err)
	}
}

// kgz open (and show --refs) with no file open opens it as the first file;
// the pane hidden or shown makes no difference.
func TestServeNoFileOpenShowsFirstFile(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		t.Run(map[bool]string{false: "shown", true: "hidden"}[hidden], func(t *testing.T) {
			r, l := serveNoFile(t, Options{Root: localRoot(t)})
			r.ed.SetHidden(hidden)
			c, err := dial(t, l, "ws-1", answerWait)
			if err != nil {
				t.Fatalf("kgz with no file open, hidden %v: %v", hidden, err)
			}
			v, err := answersWithin(t, "open", func(ctx context.Context) (wire.ViewInfo, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "b.go", Lines: &wire.LineRange{From: 3, To: 3}}})
			})
			if err != nil || v.Path != "b.go" {
				t.Fatalf("open with no file open: %+v %v", v, err)
			}
			r.state("b.go shown", func(s State) bool { return s.Path == "b.go" && s.Selection == Lines{3, 3} })
			if _, err := answersWithin(t, "missing", func(ctx context.Context) (wire.ViewInfo, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "nope.go"}})
			}); !errors.Is(err, wire.ErrNotFound) {
				t.Fatalf("open of a missing file: %v, want not found", err)
			}
		})
	}
	t.Run("refs", func(t *testing.T) {
		r, l := serveNoFile(t, Options{Root: localRoot(t)})
		c, err := dial(t, l, "ws-1", answerWait)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := answersWithin(t, "show --refs", func(ctx context.Context) (wire.ViewInfo, error) {
			return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{
				{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}}, {Path: "b.go", Lines: &wire.LineRange{From: 1, To: 1}}}})
		}); err != nil {
			t.Fatalf("show --refs with no file open: %v", err)
		}
		r.state("a file open", func(s State) bool { return s.Path != "" })
	})
}

// A missing file asked first leaves no workspace and the next request is
// still answered.
func TestServeNoFileOpenMissingFirst(t *testing.T) {
	r, l := serveNoFile(t, Options{Root: localRoot(t)})
	c, err := dial(t, l, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := answersWithin(t, "comment", func(ctx context.Context) (wire.CommentInfo, error) {
		return c.Comment(ctx, wire.CommentRequest{ID: "c1", Ref: wire.Ref{Path: "nope.go", Lines: &wire.LineRange{From: 1, To: 1}}, Body: "x"})
	}); !errors.Is(err, wire.ErrNotFound) {
		t.Fatalf("comment on a missing file: %v, want not found", err)
	}
	if ws := r.ed.cl.ws.Load(); ws == nil || ws.HasFile() {
		t.Fatal("a refused request opened a file (or no workspace)")
	}
	if _, err := dial(t, l, "ws-1", answerWait); err != nil {
		t.Fatalf("kgz after a refusal: %v", err)
	}
}

// Sleep with no file open, then New on the same StateDir (an empty
// session): the new editor answers kgz with no file open.
func TestServeNoFileOpenAfterSleep(t *testing.T) {
	root, state := localRoot(t), t.TempDir()
	r := newRig(t, Options{Root: root, StateDir: state})
	if err := r.ed.Sleep(); err != nil {
		t.Fatalf("Sleep with no file open: %v", err)
	}
	select {
	case <-r.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Sleep with no file open did not finish")
	}
	r2, l := serveNoFile(t, Options{Root: root, StateDir: state})
	c, err := dial(t, l, "ws-1", answerWait)
	if err != nil {
		t.Fatalf("kgz after Sleep and New: %v", err)
	}
	if _, err := answersWithin(t, "review text", func(ctx context.Context) (wire.ViewInfo, error) {
		return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	}); err != nil {
		t.Fatalf("review text after Sleep and New: %v", err)
	}
	if ws := r2.ed.cl.ws.Load(); ws == nil || ws.HasFile() {
		t.Fatal("review text opened a file (or no workspace)")
	}
}

// Send with no file open says so at once; before, it was queued for a
// workspace nothing would make and the host heard nothing.
func TestSendNoFileOpen(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	waitFor(t, "loaded", func() bool {
		select {
		case <-r.ed.ready:
			return true
		default:
			return false
		}
	})
	if err := r.ed.Send(); !errors.Is(err, ErrNoFileOpen) {
		t.Fatalf("Send with no file open: %v, want ErrNoFileOpen", err)
	}
	r.open("a.go", Lines{})
	if err := r.ed.Send(); err != nil {
		t.Fatalf("Send with a file open: %v", err)
	}
}

// Review text with no file open is the workspace's review text: the same
// change set, said the same way, once a file opens.
func TestReviewTextNoFileOpenMatchesWorkspace(t *testing.T) {
	root := localRoot(t)
	if err := os.WriteFile(filepath.Join(root, "bin.dat"), []byte{0, 1, 2, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	gitInit(t, root)
	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte("package a\n\nvar B = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin.dat"), []byte{0, 1, 2, 4, 5}, 0o644); err != nil { // a binary side: one line in both
		t.Fatal(err)
	}
	r, l := serveNoFile(t, Options{Root: root})
	c, err := dial(t, l, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	text := func() string {
		v, err := answersWithin(t, "review text", func(ctx context.Context) (wire.ViewInfo, error) {
			return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		})
		if err != nil {
			t.Fatal(err)
		}
		return v.Text
	}
	early := text()
	if !strings.Contains(early, "b.go") || !strings.Contains(early, "bin.dat") {
		t.Fatalf("review text with no file open does not name the changed file:\n%s", early)
	}
	r.open("a.go", Lines{})
	// The workspace's review is built once shown (R102: a hidden review
	// does no work; until then its text says it is being built).
	if _, err := answersWithin(t, "review", func(ctx context.Context) (wire.ViewInfo, error) {
		return c.Show(ctx, wire.ShowRequest{ID: "review", Kind: wire.ShowReview})
	}); err != nil {
		t.Fatal(err)
	}
	var late string
	waitFor(t, "the workspace's review loaded", func() bool {
		late = text()
		// git's list may be up first (list only), the document after it
		return strings.Contains(late, "b.go") && !strings.Contains(late, "list only")
	})
	if early != late {
		t.Fatalf("review text with no file open:\n%s\nwith a file open:\n%s", early, late)
	}
}
