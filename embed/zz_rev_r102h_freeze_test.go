package embed

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Promise (R102): no Frame and no host-thread call (Open, SetFrame, Focus, Blur,
// keys, Event, Run, SetLook, SetHidden, SetScale, FileChanged) grows with the
// number of changed files or exceeds 50 ms, even at 2000 changed files with the
// review pane focused.
func TestZZRevR102H2000FilesReviewFocusedBudget(t *testing.T) {
	root, head := freezeRepo(t, 2000, 12)
	fr := newFreezeRig(t, Options{Root: root, Base: head})
	fr.openFile(t, "a.go")
	wait := fr.reviewIn(45 * time.Second)
	t.Logf("2000 files review landed in %v", wait)

	mark := fr.rec.mark()

	// Exercise all host-thread calls with the review pane focused so per-frame
	// review hints, lanes, layout, and event handling run.
	fr.host("Run(CmdReviewPane)", func() { _ = fr.ed.Run(CmdReviewPane) })
	fr.sf.key('j', 0)
	fr.scroll(3, 60)
	fr.host("SetFrame", func() { fr.ed.SetFrame(0, 0, 1100, 760) })
	fr.sf.key('k', 0)
	fr.host("Blur", func() { fr.ed.Blur() })
	fr.host("Focus", func() { fr.ed.Focus() })
	fr.host("SetScale", func() { fr.ed.SetScale(1.25) })
	fr.host("SetLook", func() { _ = fr.ed.SetLook(view.DefaultTheme(false)) })
	fr.host("SetHidden(true)", func() { fr.ed.SetHidden(true) })
	fr.host("SetHidden(false)", func() { fr.ed.SetHidden(false) })
	fr.host("Run(CmdFilePane)", func() { _ = fr.ed.Run(CmdFilePane) })
	fr.host("Open(f00001.go)", func() { _ = fr.ed.Open("pkg001/sub00/f00001.go", Lines{}) })
	fr.host("Run(CmdReviewPane) #2", func() { _ = fr.ed.Run(CmdReviewPane) })
	fr.sf.key(port.KeyDown, 0)
	fr.scroll(3, -40)
	fr.host("Run(CmdReviewReload)", func() { _ = fr.ed.Run(CmdReviewReload) })
	fr.host("FileChanged(a.go)", func() { _ = fr.ed.FileChanged("a.go") })
	fr.scroll(3, 40)

	fr.requireUnder(t, "2000 files review focused + host calls", mark)
}

func freezeHugeHunkRepo(t *testing.T, nHunks int) (string, string) {
	t.Helper()
	dir := t.TempDir()
	var oldB, newB strings.Builder
	for i := 0; i < nHunks; i++ {
		fmt.Fprintf(&oldB, "// hunk %05d old\nfunc f%05d() int { return %d }\n// c1\n// c2\n// c3\n// c4\n", i, i, i)
		fmt.Fprintf(&newB, "// hunk %05d new\nfunc f%05d() int { return %d }\n// c1\n// c2\n// c3\n// c4\n", i, i, i+1)
	}
	p := filepath.Join(dir, "huge.go")
	if err := os.WriteFile(p, []byte(oldB.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	freezeGit(t, dir, "init", "-q")
	freezeGit(t, dir, "config", "user.email", "t@e")
	freezeGit(t, dir, "config", "user.name", "t")
	freezeGit(t, dir, "add", ".")
	freezeGit(t, dir, "commit", "-q", "-m", "base")
	head := strings.TrimSpace(freezeGit(t, dir, "rev-parse", "HEAD"))
	if err := os.WriteFile(p, []byte(newB.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, head
}

// Single huge file with many hunks (5000 hunks): no Frame slice or host call may exceed 50 ms.
func TestZZRevR102HSingleHugeFileManyHunksBudget(t *testing.T) {
	root, head := freezeHugeHunkRepo(t, 5000)
	fr := newFreezeRig(t, Options{Root: root, Base: head})
	fr.openFile(t, "huge.go")
	wait := fr.reviewIn(30 * time.Second)
	t.Logf("single huge file (5000 hunks) review landed in %v", wait)

	fr.host("Run(CmdReviewPane)", func() { _ = fr.ed.Run(CmdReviewPane) })
	fr.scroll(5, 80)
	fr.sf.key('j', 0)

	fr.requireUnder(t, "single huge file 5000 hunks", 0)
}

// Single huge blob with 1 hunk (60,000 modified lines): check Frame budget on one massive item.
func TestZZRevR102HSingleMassiveBlobOneHunkBudget(t *testing.T) {
	dir := t.TempDir()
	var oldB, newB strings.Builder
	for i := 0; i < 60000; i++ {
		fmt.Fprintf(&oldB, "line %05d old content payload\n", i)
		fmt.Fprintf(&newB, "line %05d new content payload\n", i)
	}
	p := filepath.Join(dir, "blob.go")
	if err := os.WriteFile(p, []byte(oldB.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	freezeGit(t, dir, "init", "-q")
	freezeGit(t, dir, "config", "user.email", "t@e")
	freezeGit(t, dir, "config", "user.name", "t")
	freezeGit(t, dir, "add", ".")
	freezeGit(t, dir, "commit", "-q", "-m", "base")
	head := strings.TrimSpace(freezeGit(t, dir, "rev-parse", "HEAD"))
	if err := os.WriteFile(p, []byte(newB.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	fr := newFreezeRig(t, Options{Root: dir, Base: head})
	fr.openFile(t, "blob.go")
	wait := fr.reviewIn(30 * time.Second)
	t.Logf("single 60k-line 1-hunk file review landed in %v", wait)

	fr.host("Run(CmdReviewPane)", func() { _ = fr.ed.Run(CmdReviewPane) })
	fr.scroll(5, 80)
	fr.sf.key('j', 0)

	fr.requireUnder(t, "single 60k-line 1-hunk file", 0)
}
