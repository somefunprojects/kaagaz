package embed

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// BIG: buildEarlyDoc calls reviewdoc.Open without CarryFromStore: e.autoBase,
// whereas ui's Workspace.loadReview passes CarryFromStore: autoBase. When
// marks exist in StateDir under a previous auto-base scope (e.g. branch
// rebased onto a newer main), kgz review text with no file open reports the
// item as unreviewed (0 of 1), disagreeing with the file-open review path on
// the same repo and StateDir (1 of 1).
func TestZZRtEarlyCarryFromStoreDisagreesWithFileOpen(t *testing.T) {
	root := baseRepo(t)
	m1 := baseGit(t, root, "rev-parse", "HEAD")

	// Feature branch with one change in a.go relative to m1.
	baseGit(t, root, "switch", "-q", "-c", "feat")
	baseWrite(t, root, "a.go", sample+"// reviewed work\n")
	baseGit(t, root, "commit", "-q", "-am", "feat-1")

	stateDir := t.TempDir()

	// Session 1: open file, show review, mark the item reviewed, close cleanly
	// so marks.json in stateDir records the mark under m1's scope.
	r1, l1 := serveNoFile(t, Options{Root: root, StateDir: stateDir, Layout: LayoutSplit})
	c1, err := dial(t, l1, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	r1.open("a.go", Lines{})
	if _, err := answersWithin(t, "show review s1", func(ctx context.Context) (wire.ViewInfo, error) {
		return c1.Show(ctx, wire.ShowRequest{ID: "review", Kind: wire.ShowReview})
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "s1 review loaded", func() bool {
		v, err := answersWithin(t, "s1 text", func(ctx context.Context) (wire.ViewInfo, error) {
			return c1.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		})
		return err == nil && strings.Contains(v.Text, "// reviewed work")
	})
	// Focus review, step onto the item, and tick it reviewed.
	r1.onWS(func(ws *ui.Workspace, h port.Host) {
		ws.Run(h, ui.CmdItemNext)
		ws.Run(h, ui.CmdMarkReviewed)
	})
	waitFor(t, "s1 item marked reviewed", func() bool {
		v, err := answersWithin(t, "s1 marked text", func(ctx context.Context) (wire.ViewInfo, error) {
			return c1.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		})
		return err == nil && strings.Contains(v.Text, "1 of 1 items reviewed")
	})
	closeOK(t, r1.ed)
	<-r1.ed.Done()

	// Advance main with an unrelated file and rebase feat onto m2 so auto-base
	// moves from m1 to m2 while a.go's diff is identical.
	baseGit(t, root, "switch", "-q", "main")
	baseWrite(t, root, "other.go", "package a\n\nvar Other = 1\n")
	baseGit(t, root, "add", "other.go")
	baseGit(t, root, "commit", "-q", "-m", "m2")
	m2 := baseGit(t, root, "rev-parse", "HEAD")
	if m2 == m1 {
		t.Fatal("m2 == m1")
	}
	baseGit(t, root, "switch", "-q", "feat")
	baseGit(t, root, "rebase", "-q", "main")

	// Session 2: fresh editor with NO file open (default LayoutFile, review
	// hidden per R102) on the same repo & StateDir (remove session.json so
	// Session 1's open tab is not reopened; keep marks.json).
	_ = os.Remove(filepath.Join(stateDir, "session.json"))
	r2, l2 := serveNoFile(t, Options{Root: root, StateDir: stateDir, Layout: LayoutFile})
	c2, err := dial(t, l2, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	var s2HasFile bool
	r2.onWS(func(ws *ui.Workspace, _ port.Host) { s2HasFile = ws.HasFile() })
	if s2HasFile {
		t.Fatal("premise: Session 2 must start with no file open")
	}
	var earlyFull string
	waitFor(t, "s2 early full review", func() bool {
		v, err := answersWithin(t, "s2 early text", func(ctx context.Context) (wire.ViewInfo, error) {
			return c2.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		})
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(v.Text, "list only, diffs still building:") {
			return false
		}
		earlyFull = v.Text
		return true
	})

	// Now open a file and show the review tab on the same editor/repo.
	r2.open("other.go", Lines{})
	if _, err := answersWithin(t, "show review s2", func(ctx context.Context) (wire.ViewInfo, error) {
		return c2.Show(ctx, wire.ShowRequest{ID: "review", Kind: wire.ShowReview})
	}); err != nil {
		t.Fatal(err)
	}
	var openFull string
	waitFor(t, "s2 file-open full review", func() bool {
		v, err := answersWithin(t, "s2 open text", func(ctx context.Context) (wire.ViewInfo, error) {
			return c2.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		})
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(v.Text, "The review document is being built") || strings.HasPrefix(v.Text, "list only") {
			return false
		}
		openFull = v.Text
		return true
	})
	if !strings.Contains(openFull, "1 of 1 items reviewed") {
		t.Fatalf("premise: file-open review did not carry mark from %s to %s:\n%s", m1[:12], m2[:12], openFull)
	}
	if earlyFull != openFull {
		t.Fatalf("BIG: early review text (no file open) disagrees with file-open review text on carried marks:\n--- early ---\n%s\n--- open ---\n%s", earlyFull, openFull)
	}
}

// BIG: When kgz review text caches an earlyBuild before a file is opened, then
// a file is opened and an item is marked reviewed in the review tab, and then
// the last file tab is closed (leaving the review tab open with HasFile()==false),
// kgz review text routes back to reviewTextEarly and returns the stale cached
// earlyBuild (0 of 1 reviewed) contradicting the live review tab (1 of 1 reviewed).
func TestZZRtEarlyStaleMarksAfterCloseLastFileWithReviewOpen(t *testing.T) {
	root := baseRepo(t)
	head := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "a.go", sample+"// edit to review\n")

	r, l := serveNoFile(t, Options{Root: root, Base: head, Layout: LayoutSplit})
	c, err := dial(t, l, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Prime earlyRev cache with no file open (0 of 1 reviewed).
	var before string
	waitFor(t, "early full review primed", func() bool {
		v, err := answersWithin(t, "early prime", func(ctx context.Context) (wire.ViewInfo, error) {
			return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		})
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(v.Text, "list only, diffs still building:") {
			return false
		}
		before = v.Text
		return true
	})
	if !strings.Contains(before, "0 of 1 items reviewed") {
		t.Fatalf("premise: expected 0 of 1 items reviewed initially, got:\n%s", before)
	}

	// 2. Open a.go, show review, and mark the item reviewed.
	r.open("a.go", Lines{})
	if _, err := answersWithin(t, "show review", func(ctx context.Context) (wire.ViewInfo, error) {
		return c.Show(ctx, wire.ShowRequest{ID: "review", Kind: wire.ShowReview})
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "workspace review loaded", func() bool {
		v, err := answersWithin(t, "open review", func(ctx context.Context) (wire.ViewInfo, error) {
			return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		})
		return err == nil && strings.Contains(v.Text, "// edit to review")
	})
	r.onWS(func(ws *ui.Workspace, h port.Host) {
		ws.Run(h, ui.CmdItemNext)
		ws.Run(h, ui.CmdMarkReviewed)
	})
	waitFor(t, "item marked reviewed in workspace", func() bool {
		v, err := answersWithin(t, "marked review", func(ctx context.Context) (wire.ViewInfo, error) {
			return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		})
		return err == nil && strings.Contains(v.Text, "1 of 1 items reviewed")
	})

	// 3. Close the last file tab while leaving the Review tab open.
	r.onWS(func(ws *ui.Workspace, h port.Host) {
		ws.Run(h, ui.CmdOtherSide)
		ws.Run(h, ui.CmdTabClose)
	})
	var hasFile bool
	r.onWS(func(ws *ui.Workspace, _ port.Host) {
		hasFile = ws.HasFile()
	})
	if hasFile {
		t.Fatal("premise: expected HasFile()==false after closing last file tab")
	}

	// 4. kgz review text must still show 1 of 1 items reviewed, not the stale
	// pre-open earlyRev cache (0 of 1 items reviewed).
	vAfter, err := answersWithin(t, "review text after closing last file", func(ctx context.Context) (wire.ViewInfo, error) {
		return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(vAfter.Text, "1 of 1 items reviewed") {
		t.Fatalf("BIG: after closing last file tab with Review open, kgz review text returned stale early cache instead of 1 of 1 reviewed:\n%s", vAfter.Text)
	}
}
