package embed

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestEmbedMergeBaseLocalAndTwoWorktrees(t *testing.T) {
	root := baseRepo(t)
	c1 := baseGit(t, root, "rev-parse", "HEAD")
	baseGit(t, root, "update-ref", "refs/remotes/origin/main", c1)
	baseGit(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	// Worktree 1 branches from c1.
	wt1 := filepath.Join(t.TempDir(), "wt1")
	baseGit(t, root, "worktree", "add", "-q", "-b", "feat1", wt1, c1)
	baseWrite(t, wt1, "a.go", sample+"// wt1 change\n")
	baseGit(t, wt1, "commit", "-q", "-am", "wt1")

	// Main advances to c2, origin/main advances to c2, worktree 2 branches from c2.
	baseWrite(t, root, "b.go", "package a\n\nvar B = 200\n")
	baseGit(t, root, "commit", "-q", "-am", "main-2")
	c2 := baseGit(t, root, "rev-parse", "HEAD")
	baseGit(t, root, "update-ref", "refs/remotes/origin/main", c2)

	wt2 := filepath.Join(t.TempDir(), "wt2")
	baseGit(t, root, "worktree", "add", "-q", "-b", "feat2", wt2, c2)
	baseWrite(t, wt2, "a.go", sample+"// wt2 change\n")
	baseGit(t, wt2, "commit", "-q", "-am", "wt2")

	r1 := newRig(t, Options{Root: wt1})
	r1.open("a.go", Lines{})
	s1 := r1.reviewText()
	first1, _, _ := strings.Cut(s1, "\n")
	if !strings.HasPrefix(first1, "base "+c1[:12]+" · merge base with origin/main") || !strings.Contains(s1, "wt1 change") {
		t.Fatalf("wt1 review = %q\n%s", first1, s1)
	}

	r2 := newRig(t, Options{Root: wt2})
	r2.open("a.go", Lines{})
	s2 := r2.reviewText()
	first2, _, _ := strings.Cut(s2, "\n")
	if !strings.HasPrefix(first2, "base "+c2[:12]+" · merge base with origin/main") || !strings.Contains(s2, "wt2 change") {
		t.Fatalf("wt2 review = %q\n%s", first2, s2)
	}
}

func TestEmbedMergeBaseRemoteFollowsFetch(t *testing.T) {
	remoteRepo := t.TempDir()
	baseGit(t, remoteRepo, "init", "-q", "-b", "main")
	baseWrite(t, remoteRepo, "app.go", "package app\n\nfunc V() int { return 1 }\n")
	baseGit(t, remoteRepo, "add", ".")
	baseGit(t, remoteRepo, "commit", "-q", "-m", "m1")
	m1 := baseGit(t, remoteRepo, "rev-parse", "HEAD")
	baseGit(t, remoteRepo, "update-ref", "refs/remotes/origin/main", m1)
	baseGit(t, remoteRepo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	baseWrite(t, remoteRepo, "other.go", "package app\n\nvar O = 1\n")
	baseGit(t, remoteRepo, "add", ".")
	baseGit(t, remoteRepo, "commit", "-q", "-m", "m2")
	m2 := baseGit(t, remoteRepo, "rev-parse", "HEAD")

	baseGit(t, remoteRepo, "switch", "-q", "-c", "feat")
	baseGit(t, remoteRepo, "branch", "-f", "main", m1)
	baseWrite(t, remoteRepo, "app.go", "package app\n\nfunc V() int { return 2 }\n")
	baseGit(t, remoteRepo, "commit", "-q", "-am", "feat-1")

	srv, err := server.New(server.Options{
		Root:         remoteRepo,
		WorkspaceID:  "ws-embed-mergebase",
		Machine:      "remote-box",
		PollInterval: 30 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	virtualRoot := "/remote/host/project"
	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: virtualRoot,
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(dctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
		BackoffMin:   5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	opened := make(chan Event, 8)
	fm := &fakeMaker{}
	ed, err := newEditor(Options{
		Root:     virtualRoot,
		Remote:   client,
		StateDir: t.TempDir(),
		OnEvent: func(ev Event) {
			if ev.Kind == EvOpened || ev.Kind == EvOpenFailed {
				opened <- ev
			}
		},
	}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ed.CloseDiscard()
		<-ed.Done()
	}()
	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("app.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-opened:
		if ev.Kind != EvOpened {
			t.Fatalf("expected EvOpened, got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for EvOpened")
	}
	if err := ed.Run(CmdReviewPane); err != nil {
		t.Fatal(err)
	}

	readReview := func() (string, string) {
		var txt, msg string
		done := make(chan struct{})
		ed.cl.do(func(_ port.Host, w *ui.Workspace) {
			txt = w.ReviewText()
			msg = w.Message()
			close(done)
		})
		<-done
		return txt, msg
	}

	deadline := time.Now().Add(5 * time.Second)
	var first string
	for time.Now().Before(deadline) {
		first, _ = readReview()
		if strings.Contains(first, "base "+m1[:12]+" · merge base with origin/main") && strings.Contains(first, "app.go") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(first, "base "+m1[:12]+" · merge base with origin/main") {
		t.Fatalf("remote initial review did not use merge base %s:\n%s", m1[:12], first)
	}

	// Simulate fetch advancing origin/main from m1 to m2.
	baseGit(t, remoteRepo, "update-ref", "refs/remotes/origin/main", m2)
	if err := os.WriteFile(filepath.Join(remoteRepo, "probe.txt"), []byte("p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.Run(CmdReviewReload); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	var after, msg string
	for time.Now().Before(deadline) {
		after, msg = readReview()
		if strings.Contains(after, "base "+m2[:12]+" · merge base with origin/main") && strings.Contains(after, "probe.txt") {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !strings.Contains(after, "base "+m2[:12]+" · merge base with origin/main") {
		t.Fatalf("remote review did not move to merge base %s:\n%s", m2[:12], after)
	}
	wantMsg := "Base moved to " + m2[:12] + " (merge base with origin/main)"
	if msg != wantMsg {
		t.Fatalf("remote move notice = %q, want %q", msg, wantMsg)
	}
}

func TestEmbedBaseGoneUnreachableHostBase(t *testing.T) {
	root := baseRepo(t)
	gone := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "a.go", sample+"// v2\n")
	baseGit(t, root, "commit", "-q", "-a", "--amend", "-m", "amended")
	baseGit(t, root, "reflog", "expire", "--expire=now", "--expire-unreachable=now", "--all")
	baseGit(t, root, "prune", "--expire=now")

	r := newRig(t, Options{Root: root, Base: gone})
	r.open("a.go", Lines{})
	s := r.reviewText()
	want := "Base commit " + gone[:12] + " is gone from the repository"
	if !strings.Contains(s, want) {
		t.Fatalf("review text = %q, want %q", s, want)
	}
}

func TestEmbedMergeBaseServedEarlyAndOpen(t *testing.T) {
	root := baseRepo(t)
	mb := baseGit(t, root, "rev-parse", "HEAD")
	baseGit(t, root, "switch", "-q", "-c", "feat")
	baseWrite(t, root, "a.go", sample+"// feat change\n")
	baseGit(t, root, "commit", "-q", "-am", "feat")
	featHead := baseGit(t, root, "rev-parse", "HEAD")

	r, l := serveNoFile(t, Options{Root: root})
	c, err := dial(t, l, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Workspace(); got.Base != "" || got.BaseLabel != "not resolved yet" {
		t.Fatalf("early HELLO before any resolve = %+v, want empty Base and BaseLabel \"not resolved yet\"", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), answerWait)
	defer cancel()

	early, err := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil {
		t.Fatalf("early ShowReview: %v", err)
	}
	wantHead := "base " + mb[:12] + " · merge base with main"
	if !strings.HasPrefix(early.Text, wantHead) || !strings.Contains(early.Text, "feat change") {
		t.Fatalf("early ShowReview = %q", early.Text)
	}
	c1b, err := dial(t, l, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	if got := c1b.Workspace(); got.Base != mb || got.BaseLabel != "merge base with main" {
		t.Fatalf("post-early-review HELLO = %+v, want base %q and label \"merge base with main\"", got, mb)
	}
	r.open("a.go", Lines{})
	_ = r.reviewText()
	late, err := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil {
		t.Fatalf("late ShowReview: %v", err)
	}
	if early.Text != late.Text {
		t.Fatalf("early vs late ShowReview mismatch:\n  early = %q\n  late  = %q", early.Text, late.Text)
	}
	c2, err := dial(t, l, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	if got := c2.Workspace(); got.Base != mb || got.BaseLabel != "merge base with main" {
		t.Fatalf("post-Open HELLO = %+v, want base %q and label \"merge base with main\"", got, mb)
	}

	// Advance main to featHead (merge base moves from mb to featHead) and reload.
	baseGit(t, root, "branch", "-f", "main", featHead)
	r.reloadSees(root, "moved.txt")
	c3, err := dial(t, l, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	if got := c3.Workspace(); got.Base != featHead || got.BaseLabel != "merge base with main" {
		t.Fatalf("post-move HELLO = %+v, want moved merge base %q and label \"merge base with main\"", got, featHead)
	}
}

// Off-default-branch steps moved from TestEmptyBaseDoesNotFollowHead: once HEAD
// leaves main (switch -c other, checkout --detach), R25a uses the merge base
// with main, and switching back to main restores the session-start pin.
func TestEmbedMergeBaseOffDefaultBranchSteps(t *testing.T) {
	root := baseRepo(t)
	older := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "second.go", "package a\n")
	baseGit(t, root, "add", ".")
	baseGit(t, root, "commit", "-q", "-m", "second")
	sessionBase := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "a.go", sample+"// edited\n")
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	r.wantBase(sessionBase, "a.go")

	// Commit on main (stays at session-start pin), then switch to branch "other"
	// where the merge base with main is main's tip.
	baseGit(t, root, "commit", "-q", "-am", "on-main")
	mainTip := baseGit(t, root, "rev-parse", "HEAD")
	baseGit(t, root, "switch", "-q", "-c", "other")
	r.reloadSees(root, "probe-other.txt")
	if s := r.reviewText(); !strings.HasPrefix(s, "base "+mainTip[:12]+" · merge base with main") {
		t.Fatalf("on branch other:\n%s", s)
	}

	// Detached HEAD at older: merge base with main is older.
	baseGit(t, root, "checkout", "-q", "--detach", older)
	r.reloadSees(root, "probe-detach.txt")
	if s := r.reviewText(); !strings.HasPrefix(s, "base "+older[:12]+" · merge base with main") {
		t.Fatalf("detached at older:\n%s", s)
	}

	// Switching back to main (no upstream) restores the session-start pin.
	baseGit(t, root, "switch", "-q", "main")
	r.reloadSees(root, "probe-main.txt")
	r.wantBase(sessionBase, "a.go", "probe-main.txt")
}

// Off-default-branch repository shapes moved from TestEmptyBaseShapesOfRepository:
// detached HEAD and linked worktrees on a feature branch review against the
// merge base with main (R25a).
func TestEmbedMergeBaseShapesOffDefaultBranch(t *testing.T) {
	for name, shape := range map[string]func(t *testing.T, repo string) Options{
		"detached": func(t *testing.T, repo string) Options {
			baseGit(t, repo, "checkout", "-q", "--detach")
			return Options{Root: repo}
		},
		"linked worktree": func(t *testing.T, repo string) Options {
			wt := filepath.Join(t.TempDir(), "lié")
			baseGit(t, repo, "worktree", "add", "-q", "-b", "agent/été", wt)
			baseGit(t, wt, "commit", "-q", "--allow-empty", "-m", "only here")
			return Options{Root: wt}
		},
		"linked worktree, packed, detached": func(t *testing.T, repo string) Options {
			wt := filepath.Join(t.TempDir(), "wt")
			baseGit(t, repo, "pack-refs", "--all", "--prune")
			baseGit(t, repo, "worktree", "add", "-q", "--detach", wt)
			return Options{Root: wt}
		},
	} {
		t.Run(name, func(t *testing.T) {
			repo := baseRepo(t)
			mainHead := baseGit(t, repo, "rev-parse", "HEAD")
			o := shape(t, repo)
			baseWrite(t, o.Root, "a.go", sample+"// edited\n")
			r := newRig(t, o)
			r.open("a.go", Lines{})
			s := r.reviewText()
			first, _, _ := strings.Cut(s, "\n")
			if !strings.HasPrefix(first, "base "+mainHead[:12]+" · merge base with main") || !strings.Contains(s, "a.go") {
				t.Fatalf("first line %q, want merge base %.12s with main and a.go:\n%s", first, mainHead, s)
			}
		})
	}
}

func TestEmbedRemoteMainSessionStartAndOfflineNotice(t *testing.T) {
	t.Run("connected at New says session start", func(t *testing.T) {
		repo := t.TempDir()
		baseGit(t, repo, "init", "-q", "-b", "main")
		baseWrite(t, repo, "app.go", "package app\n\nfunc V() int { return 1 }\n")
		baseGit(t, repo, "add", ".")
		baseGit(t, repo, "commit", "-q", "-m", "base")
		pinned := baseGit(t, repo, "rev-parse", "HEAD")

		srv, err := server.New(server.Options{Root: repo, WorkspaceID: "ws-rm-main", Machine: "box", PollInterval: 30 * time.Millisecond, PingInterval: -1})
		if err != nil {
			t.Fatal(err)
		}
		defer srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		client, err := remote.NewClient(ctx, remote.ClientOptions{
			Root: "/remote/project",
			Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
				c1, c2 := net.Pipe()
				go func() { _ = srv.ServeStream(dctx, c2) }()
				return c1, nil
			},
			PingInterval: -1,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		if err := client.WaitConnected(ctx); err != nil {
			t.Fatal(err)
		}
		fm := &fakeMaker{}
		ed, err := newEditor(Options{Root: "/remote/project", Remote: client, StateDir: t.TempDir()}, fm.make)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			ed.CloseDiscard()
			<-ed.Done()
		}()
		select {
		case <-ed.ready:
		case <-ctx.Done():
			t.Fatal("editor never ready")
		}
		if got := (lateControl{e: ed, id: "ws-rm-main"}).Workspace(); got.Base != "" || got.BaseLabel != "not resolved yet" {
			t.Fatalf("HELLO before load = %+v, want empty Base and BaseLabel \"not resolved yet\"", got)
		}
		v, err := (lateControl{e: ed, id: "ws-rm-main"}).Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		if err != nil {
			t.Fatal(err)
		}
		first, _, _ := strings.Cut(v.Text, "\n")
		if !strings.HasPrefix(first, "base "+pinned[:12]+" · session start") {
			t.Fatalf("header = %q, want base %.12s · session start", first, pinned)
		}
		if got := (lateControl{e: ed, id: "ws-rm-main"}).Workspace(); got.Base != pinned || got.BaseLabel != "session start" {
			t.Fatalf("HELLO after load = %+v, want session-start pin %q and label \"session start\"", got, pinned)
		}
	})

	t.Run("offline at New says pinned on connect", func(t *testing.T) {
		repo := t.TempDir()
		baseGit(t, repo, "init", "-q", "-b", "main")
		baseWrite(t, repo, "app.go", "package app\n\nfunc V() int { return 1 }\n")
		baseGit(t, repo, "add", ".")
		baseGit(t, repo, "commit", "-q", "-m", "base")

		srv, err := server.New(server.Options{Root: repo, WorkspaceID: "ws-rm-off", Machine: "box", PollInterval: 30 * time.Millisecond, PingInterval: -1})
		if err != nil {
			t.Fatal(err)
		}
		defer srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var online atomic.Bool
		client, err := remote.NewClient(ctx, remote.ClientOptions{
			Root: "/remote/project",
			Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
				if !online.Load() {
					return nil, errors.New("offline")
				}
				c1, c2 := net.Pipe()
				go func() { _ = srv.ServeStream(dctx, c2) }()
				return c1, nil
			},
			PingInterval: -1,
			BackoffMin:   15 * time.Millisecond,
			BackoffMax:   30 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		// Wait for initial dial attempt to fail so client is offline at New.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && client.Status().State != remote.StateReconnecting {
			time.Sleep(10 * time.Millisecond)
		}
		fm := &fakeMaker{}
		ed, err := newEditor(Options{Root: "/remote/project", Remote: client, StateDir: t.TempDir()}, fm.make)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			ed.CloseDiscard()
			<-ed.Done()
		}()
		select {
		case <-ed.ready:
		case <-ctx.Done():
			t.Fatal("editor never ready")
		}
		// Agent commits while remote was offline; then remote comes online.
		baseWrite(t, repo, "app.go", "package app\n\nfunc V() int { return 2 }\n")
		baseGit(t, repo, "commit", "-q", "-am", "while offline")
		headAfter := baseGit(t, repo, "rev-parse", "HEAD")
		online.Store(true)
		if err := client.WaitConnected(ctx); err != nil {
			t.Fatal(err)
		}
		// First and second review loads must honestly say pinned on connect, never "session start" or "HEAD, on main".
		for i := range 2 {
			v, err := (lateControl{e: ed, id: "ws-rm-off"}).Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			if err != nil {
				t.Fatalf("load %d: %v", i, err)
			}
			first, _, _ := strings.Cut(v.Text, "\n")
			want := "base " + headAfter[:12] + " · pinned on connect (offline at start)"
			if !strings.HasPrefix(first, want) {
				t.Fatalf("load %d header = %q, want prefix %q", i, first, want)
			}
		}
	})
}
