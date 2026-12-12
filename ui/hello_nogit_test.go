package ui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestHelloControlWorkspaceNeverSpawnsGitOrCallsReviewBase(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell trap test uses POSIX script")
	}
	repo := t.TempDir()
	uiMBGit(t, repo, "init", "-q", "-b", "main")
	uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "main")
	mb := uiMBGit(t, repo, "rev-parse", "HEAD")
	uiMBGit(t, repo, "switch", "-q", "-c", "feat")
	uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 2\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "feat")
	featHead := uiMBGit(t, repo, "rev-parse", "HEAD")

	// Install a trap git binary first on PATH: if Workspace() spawns git, the
	// marker file appears and the test fails.
	fakeBin := t.TempDir()
	marker := filepath.Join(fakeBin, "git-was-spawned")
	script := "#!/bin/sh\necho spawned > " + marker + "\nexit 1\n"
	if err := os.WriteFile(filepath.Join(fakeBin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))

	// Case 1: local AutoBase with ReviewBase nil (formerly called gitlist.ResolveBase).
	wLocal := &Workspace{cur: &tab{}, cfg: Config{
		Root:     repo,
		Base:     featHead, // session-start fallback pin must not leak as HELLO.Base
		BaseRef:  "HEAD",
		AutoBase: true,
	}}
	ctlLocal := NewControl(wLocal, wire.NewHub(nil))
	ws := ctlLocal.Workspace()
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("Control.Workspace() spawned git")
	}
	if ws.Base != "" || ws.BaseLabel != "not resolved yet" {
		t.Fatalf("local unresolved HELLO = %+v, want empty Base and BaseLabel \"not resolved yet\"", ws)
	}

	// Case 2: cfg.ReviewBase hook set (formerly called by Control.Workspace()).
	var hookCalled atomic.Bool
	wHook := &Workspace{cur: &tab{}, cfg: Config{
		Root:     repo,
		Base:     featHead,
		AutoBase: true,
		ReviewBase: func(ctx context.Context, sessionHead string) (string, error) {
			hookCalled.Store(true)
			return mb, nil
		},
	}}
	ctlHook := NewControl(wHook, wire.NewHub(nil))
	wsHook := ctlHook.Workspace()
	if hookCalled.Load() {
		t.Fatal("Control.Workspace() called cfg.ReviewBase")
	}
	if wsHook.Base != "" || wsHook.BaseLabel != "not resolved yet" {
		t.Fatalf("hook unresolved HELLO = %+v, want empty Base and BaseLabel \"not resolved yet\"", wsHook)
	}

	// Case 3: SetResolvedBase sets both Base and BaseLabel; invalid hashes are ignored.
	wLocal.SetResolvedBase(mb, "merge base with main")
	wsAfter := ctlLocal.Workspace()
	if wsAfter.Base != mb || wsAfter.BaseLabel != "merge base with main" {
		t.Fatalf("after SetResolvedBase: %+v, want Base=%q BaseLabel=\"merge base with main\"", wsAfter, mb)
	}
	wLocal.SetResolvedBase("not-a-hash", "bad")
	if got := ctlLocal.Workspace(); got.Base != mb || got.BaseLabel != "merge base with main" {
		t.Fatalf("invalid SetResolvedBase overwrote state: %+v", got)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("Control.Workspace() spawned git after SetResolvedBase")
	}

	// Case 4: Explicit hash, explicit ref, and NoBase.
	if got := workspaceOf(Config{Root: repo, Base: mb}); got.Base != mb || got.BaseLabel != "host base" {
		t.Fatalf("explicit hash workspaceOf = %+v", got)
	}
	if got := workspaceOf(Config{Root: repo, Base: mb, BaseRef: "HEAD"}); got.Base != mb || got.BaseLabel != "HEAD" {
		t.Fatalf("explicit BaseRef workspaceOf = %+v", got)
	}
	if got := workspaceOf(Config{Root: repo, Base: "main"}); got.Base != "" || got.BaseLabel != "not resolved yet" {
		t.Fatalf("unresolved ref name workspaceOf = %+v", got)
	}
	if got := workspaceOf(Config{Root: repo, NoBase: "not a repo", AutoBase: true}); got.Base != "" || got.BaseLabel != "" {
		t.Fatalf("NoBase workspaceOf = %+v", got)
	}
}

func TestHelloControlWorkspaceUpdatesAfterReviewLoad(t *testing.T) {
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, repo, "init", "-q", "-b", "main")
	uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "main")
	mb := uiMBGit(t, repo, "rev-parse", "HEAD")
	uiMBGit(t, repo, "switch", "-q", "-c", "feat")
	uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 2\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "feat")
	featHead := uiMBGit(t, repo, "rev-parse", "HEAD")

	w := emptyWorkspace(t, nil, func(c *Config) {
		c.Root = repo
		c.Base = featHead
		c.BaseRef = "HEAD"
		c.AutoBase = true
		c.Store = filestore.Local{Poll: 300 * time.Millisecond}
	})
	ctl := NewControl(w, wire.NewHub(nil))
	if got := ctl.Workspace(); got.Base != "" || got.BaseLabel != "not resolved yet" {
		t.Fatalf("before review load: %+v, want empty Base and \"not resolved yet\"", got)
	}

	sf := textsurface.New(w, textsurface.Options{Cols: 120, Rows: 40})
	w.Run(nopHost{}, CmdReviewPane)
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		sf.Frame(time.Now())
		if !w.Busy() && !strings.HasPrefix(w.ReviewText(), reviewEmpty) {
			break
		}
	}
	got := ctl.Workspace()
	if got.Base != mb || got.BaseLabel != "merge base with main" {
		t.Fatalf("after review load: %+v, want Base=%q BaseLabel=\"merge base with main\"", got, mb)
	}
}
