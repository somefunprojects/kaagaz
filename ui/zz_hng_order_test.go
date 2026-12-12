package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// Q2: HELLO states the base "the workspace last resolved". Two writers set
// it: the review load (poll) and embed's early review text
// (SetResolvedBase). Neither orders them. A review load that resolved the
// old merge base X before main moved lands after an early-text resolve of
// the new merge base Y, and HELLO goes back to X: a host that attached in
// between (remembering Y) is refused, and one remembering X is accepted
// although the editor has seen the base move.
func TestZZHngOlderResolveDoesNotOverwriteNewer(t *testing.T) {
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, repo, "init", "-q", "-b", "main")
	uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "main")
	oldMB := uiMBGit(t, repo, "rev-parse", "HEAD")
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

	old := testHookAfterDefaultBase
	fired := false
	testHookAfterDefaultBase = func() {
		if fired {
			return
		}
		fired = true
		// the load resolved oldMB; now main moves to featHead and the
		// early review text (embed) resolves and states it first
		uiMBGit(t, repo, "branch", "-f", "main", featHead)
		w.SetResolvedBase(featHead, "merge base with main")
	}
	t.Cleanup(func() { testHookAfterDefaultBase = old })

	sf := textsurface.New(w, textsurface.Options{Cols: 120, Rows: 40})
	w.Run(nopHost{}, CmdReviewPane)
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		sf.Frame(time.Now())
		if fired && !w.Busy() && !strings.HasPrefix(w.ReviewText(), reviewEmpty) {
			break
		}
	}
	if !fired {
		t.Fatal("hook never ran")
	}
	if got := ctl.Workspace(); got.Base != featHead {
		t.Fatalf("HELLO after an older load landed = %+v, want the newer resolve %q (old merge base %q)", got, featHead, oldMB)
	}
}
