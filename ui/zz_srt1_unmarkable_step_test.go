package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func srt1ReviewRig(t *testing.T, setup func(repo string, git func(...string) string, write func(string, []byte)) string) (*Workspace, *surface) {
	t.Helper()
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		cmd := testgit.Command(repo, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name string, data []byte) {
		p := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	base := setup(repo, git, write)
	w := emptyWorkspace(t, nil, func(c *Config) {
		c.Root, c.Store = repo, filestore.Local{Poll: 300 * time.Millisecond}
		c.Base, c.BaseRef = base, "base"
	})
	s := newSurface(t, w)
	toReviewKeys(w, s) // pressed once the workspace takes commands: the cause of the land's reds of 2026-12-14
	s.until("the review loaded, built and painted", func() bool {
		cov, _ := w.Coverage()
		return w.reviewShown() && w.rv.shown != nil && !w.Busy() && !w.codeBuilding() && !strings.Contains(cov, "laying out") &&
			!strings.Contains(strings.Join(w.ReviewList().Dump(), "\n"), "loading")
	})
	s.settle()
	return w, s
}

// BIG: itemStep now stops on unmarkable, uncounted rows (.git internals and
// "not examined" nested repositories) that it skipped before this commit.
//
// Before f760762d9, itemStep only stopped at a head with no text if it was
// folded, so unmarkable rows outside Progress.Total were skipped. Now
// `!hasText(snap, target)` is true for nested/ ("not examined, not counted")
// and sub/.git (".git internals are not reviewed, marked, or counted"): Next
// and Previous item stop on them, CmdMarkReviewed fails with the raw error
// "not marked: reviewdoc: the item cannot be marked: ...", CmdOpenOld (and Old
// Version Follows Review) falsely says "No old version: added file", and
// CmdItemToFile fails trying to open a directory.
func TestZZSrt1ItemStepSkipsUncountedUnmarkableItems(t *testing.T) {
	check := func(t *testing.T, w *Workspace, s *surface) {
		t.Helper()
		// Step 1: lands on the one reviewable item (a.go) and ticks it.
		ran, before := w.Run(s.h, CmdItemNext), stepState(w)
		s.settle()
		if it := w.targetItem(); it == nil || it.NewPath != "a.go" {
			t.Fatalf("premise: first Next did not land on a.go (got %v, msg=%q); the key ran=%v; at the key: %s; now: %s", it, w.Message(), ran, before, stepState(w))
		}
		w.Run(s.h, CmdMarkReviewed)
		s.settle()
		if p := w.progressNow(); p.Reviewed != 1 {
			t.Fatalf("premise: a.go was not ticked: %+v", p)
		}

		// Step 2 (forward): no more markable items remain; Next must not stop on the unmarkable row.
		w.Run(s.h, CmdItemNext)
		s.settle()
		if it := w.targetItem(); it != nil && it.State == reviewdoc.Unmarkable {
			w.Run(s.h, CmdMarkReviewed)
			s.settle()
			markMsg := w.Message()
			w.Run(s.h, CmdOpenOld)
			s.settle()
			oldMsg := w.Message()
			t.Fatalf("Next item stopped on unmarkable row %q (%s); mark says %q, Open Old Version says %q",
				it.Header.Title, it.Unmarkable, markMsg, oldMsg)
		}
		if w.Message() != "No more review items" {
			t.Fatalf("after last markable item, Next said %q, want \"No more review items\"", w.Message())
		}

		// Step 3 (backward from nothing): Previous must land on a.go, not on the unmarkable row.
		w.dropAim()
		w.ReviewList().Unfocus(paneHost{s.h})
		w.Run(s.h, CmdItemPrevious)
		s.settle()
		if it := w.targetItem(); it == nil || it.State == reviewdoc.Unmarkable || it.NewPath != "a.go" {
			t.Fatalf("Previous item from end landed on %v (want a.go, msg=%q)", it, w.Message())
		}
	}

	t.Run("nested_repo_not_examined", func(t *testing.T) {
		w, s := srt1ReviewRig(t, func(repo string, git func(...string) string, write func(string, []byte)) string {
			write("a.go", []byte("package p\n\nfunc A() int {\n\treturn 1\n}\n"))
			git("add", ".")
			git("commit", "-qm", "one")
			base := git("rev-parse", "HEAD")
			write("a.go", []byte("package p\n\nfunc A() int {\n\treturn 2\n}\n"))
			nested := filepath.Join(repo, "nested")
			if err := os.MkdirAll(nested, 0o755); err != nil {
				t.Fatal(err)
			}
			if out, err := testgit.Command(nested, "init", "-q").CombinedOutput(); err != nil {
				t.Fatalf("nested git init: %v %s", err, out)
			}
			write("nested/n.txt", []byte("hello\n"))
			return base
		})
		if p := w.progressNow(); p.Total != 1 || p.NotExamined != 1 {
			t.Fatalf("premise: unexpected progress %+v", p)
		}
		check(t, w, s)
	})

	t.Run("git_internals", func(t *testing.T) {
		w, s := srt1ReviewRig(t, func(repo string, git func(...string) string, write func(string, []byte)) string {
			write("a.go", []byte("package p\n\nfunc A() int {\n\treturn 1\n}\n"))
			write("sub/tracked.txt", []byte("hi\n"))
			git("add", ".")
			git("commit", "-qm", "one")
			base := git("rev-parse", "HEAD")
			write("a.go", []byte("package p\n\nfunc A() int {\n\treturn 2\n}\n"))
			write("sub/.git/HEAD", []byte("ref: refs/heads/main\n"))
			return base
		})
		if p := w.progressNow(); p.Total != 1 || p.Internals != 1 {
			t.Fatalf("premise: unexpected progress %+v", p)
		}
		check(t, w, s)
	})
}
