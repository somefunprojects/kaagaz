package embed

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// rev-mh: dt search --show against an embedded editor whose Root is a
// directory inside a git worktree (embed.Options.Root is any directory the
// host names; miniharness happens to pick git's top level, a host need
// not). The lookups index the whole worktree and answer root-relative
// paths of the WORKTREE (wire.LookupHit.Path); dt --show (hitRefs) sends
// those paths unchanged as ShowRefs, and the editor resolves a relative
// path against ITS root. So "sub/x.go" becomes <top>/sub/sub/x.go: every
// hit is missing (or, worse, names another file that happens to exist at
// the doubled path) and the whole --show fails.
func TestZZRevMHShowHitsFromSubdirRoot(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	top := t.TempDir()
	if out, err := testgit.CommandPath(git, top, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	sub := filepath.Join(top, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"a.go": sample,
		"x.go": "package a\n\n// zzneedle one\nvar X = 1\n// zzneedle two\n",
	} {
		if err := os.WriteFile(filepath.Join(sub, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := newRig(t, Options{Root: sub})
	l := inproc.Listen("rev-mh-subdir")
	ctx := context.Background()
	if err := r.ed.Serve(ctx, l, ServeOptions{Workspace: "ws-sub"}); err != nil {
		t.Fatal(err)
	}
	r.open("a.go", Lines{})
	c, err := dial(t, l, "ws-sub", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var res wire.LookupResult
	waitFor(t, "lookups started", func() bool {
		res, err = c.Search(ctx, wire.SearchRequest{Pattern: "zzneedle"})
		return !errors.Is(err, wire.ErrBusy)
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	// what cmd/dt hitRefs sends: Path as answered, one line per hit
	var refs []wire.Ref
	for _, g := range res.Groups {
		for _, h := range g.Hits {
			if !h.External && !h.Stale {
				refs = append(refs, wire.Ref{Path: h.Path, Lines: &wire.LineRange{From: h.Line, To: h.Line}})
			}
		}
	}
	if len(refs) != 2 {
		t.Fatalf("search found %d hits, want the 2 in sub/x.go: %+v", len(refs), res)
	}
	t.Logf("hit refs as dt --show sends them: %v, %v", refs[0], refs[1])
	v, err := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: refs})
	if err != nil {
		t.Fatalf("dt search zzneedle --show in an editor rooted at a subdirectory of its worktree: %v", err)
	}
	for _, x := range v.Refs {
		if x.State != wire.Found || x.Path != "x.go" {
			t.Fatalf("resolved %+v, want x.go found", x)
		}
	}
}

// rev-mh: --show opens a multibuffer (ShowRefs over several refs, shown
// in the review pane's place); like dt show of one file (TestServeAnswersDt)
// it must not take the window's keyboard (R45/R46).
func TestZZRevMHShowRefsKeepsKeyboard(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	l := inproc.Listen("rev-mh-kbd")
	if err := r.ed.Serve(context.Background(), l, ServeOptions{Workspace: "ws-k"}); err != nil {
		t.Fatal(err)
	}
	r.open("a.go", Lines{})
	r.ed.Blur()
	r.state("blurred", func(s State) bool { return !s.Focused })
	asked := r.sf.asked.Load()
	c, err := dial(t, l, "ws-k", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	v, err := c.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{
		{Path: "a.go", Lines: &wire.LineRange{From: 3, To: 3}},
		{Path: "b.go", Lines: &wire.LineRange{From: 3, To: 3}},
	}})
	if err != nil {
		t.Fatalf("ShowRefs: %v", err)
	}
	t.Log(v.Note)
	time.Sleep(100 * time.Millisecond) // frames after the show
	if r.sf.Focused() || r.ed.State().Focused || r.sf.asked.Load() != asked {
		t.Fatal("dt --show (a multibuffer) took the window's keyboard")
	}
}

// rev-mh: Serve whose ctx ends before the first Open closes the listener
// and gives up; the later Open must not block on the hand-over (the
// channel is buffered) and the editor still closes.
func TestZZRevMHServeCtxEndsBeforeOpen(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	l := inproc.Listen("rev-mh-ctx")
	ctx, cancel := context.WithCancel(context.Background())
	if err := r.ed.Serve(ctx, l, ServeOptions{}); err != nil {
		t.Fatal(err)
	}
	cancel()
	dctx, dcancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer dcancel()
	waitFor(t, "listener closed", func() bool {
		rw, err := l.Dial(dctx)
		if err == nil {
			rw.Close()
		}
		return err != nil
	})
	r.open("a.go", Lines{})
	closeOK(t, r.ed)
	select {
	case <-r.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not finish")
	}
}
