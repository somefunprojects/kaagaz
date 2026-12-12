package ui

import (
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func uiMBGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func uiMBWrite(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMergeBaseFetchMoveMarkCarryAndNoLoop(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, repo, "init", "-q", "-b", "main")
	uiMBWrite(t, repo, "a.go", "package p\n\nfunc A() int { return 1 }\n")
	uiMBWrite(t, repo, "b.go", "package p\n\nfunc B() int { return 1 }\n")
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "main-1")
	m1 := uiMBGit(t, repo, "rev-parse", "HEAD")
	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m1)
	uiMBGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	// Create a second commit on main (m2) that changes b.go's base side (1 -> 10), leaving a.go untouched.
	// Keep origin/main at m1 initially so the merge base is m1, and branch feat from m2!
	// When "git fetch" later moves origin/main from m1 -> m2, the merge base of feat and origin/main moves m1 -> m2!
	uiMBWrite(t, repo, "b.go", "package p\n\nfunc B() int { return 10 }\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "main-2")
	m2 := uiMBGit(t, repo, "rev-parse", "HEAD")
	// Reset local main back to m1 so origin/main is at m1 initially.
	uiMBGit(t, repo, "switch", "-q", "-c", "feat")
	uiMBGit(t, repo, "branch", "-f", "main", m1)

	// On feat, change both a.go (1 -> 2) and b.go (10 -> 99), and commit!
	uiMBWrite(t, repo, "a.go", "package p\n\nfunc A() int { return 2 }\n")
	uiMBWrite(t, repo, "b.go", "package p\n\nfunc B() int { return 99 }\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "feat-changes")

	l, err := OpenLoop(LoopOptions{
		Root:        repo,
		MergeBase:   true,
		StateDir:    filepath.Join(dir, "state"),
		Open:        "a.go",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()

	if got, want := l.W.baseLabel(), "base "+m1[:12]+" · merge base with origin/main"; got != want {
		t.Fatalf("initial baseLabel = %q, want %q", got, want)
	}
	if strings.Contains(l.W.Message(), "Base moved") {
		t.Fatalf("initial load should not say Base moved: %q", l.W.Message())
	}

	// Tick both a.go and b.go under base m1.
	doc1 := l.W.rv.shown
	if doc1 == nil || len(doc1.Items) != 2 {
		t.Fatalf("initial items = %d, want 2", len(doc1.Items))
	}
	for _, it := range doc1.Items {
		if err := l.W.rv.sess.Mark(it.Content); err != nil {
			t.Fatalf("Mark %s: %v", it.NewPath, err)
		}
	}
	l.W.refreshReview()
	s.settle()
	if p := l.W.rv.shown.Progress(); p.Reviewed != 2 {
		t.Fatalf("after marking: %+v", p)
	}

	// Verify file-tab change marks follow the new base at reload:
	// open b.go before move (m1 had B=1, working tree has B=99 -> diff shows 1 changed line),
	// then after move to m2 (m2 has B=10, working tree has B=99 -> diff re-reads m2's blob).
	l.W.Open(s.h, "b.go", nil)
	s.settle()
	bTab := l.W.tabs["b.go"]
	if bTab == nil || len(bTab.chg.spans) == 0 || !strings.Contains(string(bTab.chg.base), "return 1 ") {
		t.Fatalf("b.go change marks before base move: spans=%v base=%q", bTab.chg.spans, string(bTab.chg.base))
	}

	// Simulate `git fetch` moving origin/main from m1 to m2!
	// Now b.go's base side changed (1 -> 10), while its new side in the working tree did NOT change (still 99).
	// a.go's base side and new side are both unchanged.
	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m2)
	loadsBefore := l.W.ReviewLoads()
	l.W.Run(s.h, CmdReviewReload)
	s.until("reloaded against m2", func() bool {
		return l.W.ReviewLoads() > loadsBefore && !l.W.Busy()
	})
	s.settle()
	if !strings.Contains(string(bTab.chg.base), "return 10") {
		t.Fatalf("b.go change marks did not follow moved base m2: base=%q", string(bTab.chg.base))
	}

	if got, want := l.W.baseLabel(), "base "+m2[:12]+" · merge base with origin/main"; got != want {
		t.Fatalf("moved baseLabel = %q, want %q", got, want)
	}
	wantMsg := "Base moved to " + m2[:12] + " (merge base with origin/main)"
	if got := l.W.Message(); got != wantMsg {
		t.Fatalf("move notice = %q, want %q", got, wantMsg)
	}

	// Verify mark carry: a.go stays Reviewed, b.go MUST reopen (Unreviewed)!
	doc2 := l.W.rv.shown
	if doc2 == nil {
		t.Fatal("nil doc after reload")
	}
	for _, it := range doc2.Items {
		switch it.NewPath {
		case "a.go":
			if it.State != reviewdoc.Reviewed {
				t.Errorf("a.go (unchanged across base move): state = %v, want Reviewed", it.State)
			}
		case "b.go":
			if it.State != reviewdoc.Unreviewed {
				t.Errorf("b.go (base side changed, new side unchanged): state = %v, want Unreviewed", it.State)
			}
		}
	}

	// Verify no reload loop: settle frames and reload once more with unchanged base m2.
	loadsAfterMove := l.W.ReviewLoads()
	for range 5 {
		s.frame()
	}
	if l.W.ReviewLoads() != loadsAfterMove {
		t.Fatalf("reload looped: loads went %d -> %d", loadsAfterMove, l.W.ReviewLoads())
	}

	// Clear message, reload again: base did not move, so "Base moved" must NOT be said again.
	l.W.msg = ""
	l.W.Run(s.h, CmdReviewReload)
	s.until("second reload", func() bool {
		return l.W.ReviewLoads() > loadsAfterMove && !l.W.Busy()
	})
	s.settle()
	if strings.Contains(l.W.Message(), "Base moved") {
		t.Fatalf("said Base moved a second time when base did not move: %q", l.W.Message())
	}
}

func TestMergeBaseHeaderFallbackCases(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, repo string) (wantID, wantSuffix string)
	}{
		{
			name: "on_default_branch_no_upstream",
			setup: func(t *testing.T, repo string) (string, string) {
				uiMBGit(t, repo, "init", "-q", "-b", "main")
				uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
				uiMBGit(t, repo, "add", ".")
				uiMBGit(t, repo, "commit", "-q", "-m", "c1")
				h := uiMBGit(t, repo, "rev-parse", "HEAD")
				uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 2\n")
				return h, "session start"
			},
		},
		{
			name: "on_default_branch_with_upstream",
			setup: func(t *testing.T, repo string) (string, string) {
				uiMBGit(t, repo, "init", "-q", "-b", "main")
				uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
				uiMBGit(t, repo, "add", ".")
				uiMBGit(t, repo, "commit", "-q", "-m", "c1")
				m1 := uiMBGit(t, repo, "rev-parse", "HEAD")
				uiMBGit(t, repo, "remote", "add", "origin", "https://example.invalid/repo.git")
				uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m1)
				uiMBGit(t, repo, "branch", "--set-upstream-to=origin/main", "main")
				uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 2\n")
				uiMBGit(t, repo, "commit", "-q", "-am", "local-ahead")
				return m1, "merge base with origin/main"
			},
		},
		{
			name: "no_default_branch",
			setup: func(t *testing.T, repo string) (string, string) {
				uiMBGit(t, repo, "init", "-q", "-b", "custom")
				uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
				uiMBGit(t, repo, "add", ".")
				uiMBGit(t, repo, "commit", "-q", "-m", "c1")
				h := uiMBGit(t, repo, "rev-parse", "HEAD")
				uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 2\n")
				return h, "HEAD, no default branch"
			},
		},
		{
			name: "no_common_history",
			setup: func(t *testing.T, repo string) (string, string) {
				uiMBGit(t, repo, "init", "-q", "-b", "main")
				uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
				uiMBGit(t, repo, "add", ".")
				uiMBGit(t, repo, "commit", "-q", "-m", "main")
				uiMBGit(t, repo, "checkout", "-q", "--orphan", "orphan")
				uiMBGit(t, repo, "rm", "-rfq", ".")
				uiMBWrite(t, repo, "a.go", "package p\n\nvar O = 1\n")
				uiMBGit(t, repo, "add", ".")
				uiMBGit(t, repo, "commit", "-q", "-m", "orphan")
				h := uiMBGit(t, repo, "rev-parse", "HEAD")
				uiMBWrite(t, repo, "a.go", "package p\n\nvar O = 2\n")
				return h, "HEAD, no common history with main"
			},
		},
		{
			name: "detached_head",
			setup: func(t *testing.T, repo string) (string, string) {
				uiMBGit(t, repo, "init", "-q", "-b", "main")
				uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
				uiMBGit(t, repo, "add", ".")
				uiMBGit(t, repo, "commit", "-q", "-m", "main")
				m := uiMBGit(t, repo, "rev-parse", "HEAD")
				uiMBGit(t, repo, "checkout", "-q", "--detach")
				uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 2\n")
				uiMBGit(t, repo, "commit", "-q", "-am", "detached")
				return m, "merge base with main"
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			repo := filepath.Join(dir, "repo")
			if err := os.MkdirAll(repo, 0o755); err != nil {
				t.Fatal(err)
			}
			wantID, wantSuffix := tc.setup(t, repo)
			l, err := OpenLoop(LoopOptions{
				Root:        repo,
				MergeBase:   true,
				StateDir:    filepath.Join(dir, "state"),
				Open:        "a.go",
				Font:        testFont(),
				ManualAgent: true,
				Strict:      true,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			s := newSurface(t, l.W)
			s.settle()
			want := "base " + wantID[:12] + " · " + wantSuffix
			if got := l.W.baseLabel(); got != want {
				t.Fatalf("baseLabel = %q, want %q", got, want)
			}
		})
	}
}

func TestBaseGoneForHostSuppliedBaseAndUseHeadAction(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, repo, "init", "-q", "-b", "main")
	uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "c1")
	gone := uiMBGit(t, repo, "rev-parse", "HEAD")

	// Open with host-supplied Base = gone.
	l, err := OpenLoop(LoopOptions{
		Root:        repo,
		Base:        gone,
		StateDir:    filepath.Join(dir, "state"),
		Open:        "a.go",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()

	// Amend and prune `gone` from the object store.
	uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 2\n")
	uiMBGit(t, repo, "commit", "-q", "-a", "--amend", "-m", "amended")
	head := uiMBGit(t, repo, "rev-parse", "HEAD")
	uiMBGit(t, repo, "reflog", "expire", "--expire=now", "--expire-unreachable=now", "--all")
	uiMBGit(t, repo, "prune", "--expire=now")
	uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 3\n")

	loads := l.W.ReviewLoads()
	l.W.Run(s.h, CmdReviewReload)
	s.until("base gone reload", func() bool { return l.W.ReviewLoads() > loads && !l.W.Busy() })
	s.settle()

	wantBanner := "Base commit " + gone[:12] + " is gone from the repository"
	if l.W.baseGoneLine() != wantBanner {
		t.Fatalf("baseGoneLine = %q, want %q", l.W.baseGoneLine(), wantBanner)
	}
	if txt := l.W.ReviewText(); !strings.Contains(txt, wantBanner) {
		t.Fatalf("mid-session base-gone ReviewText missing %q:\n%s", wantBanner, txt)
	}
	// Verify the banner carries the "Use HEAD as base" button with ActUseHead.
	snap := l.W.ReviewComposite()
	foundBtn := false
	for i := range snap.Len() {
		if h := snap.Item(i).Head; h != nil && h.Kind == view.HeadBanner {
			for _, c := range h.Cells {
				if c.Role == view.CellButton && c.Text == "Use HEAD as base" && c.Action == reviewcomp.ActUseHead {
					foundBtn = true
				}
			}
		}
	}
	if !foundBtn {
		t.Fatal("base-gone banner missing 'Use HEAD as base' action button")
	}

	// Activate "Use HEAD as base": reloads against HEAD without writing any ref.
	loads = l.W.ReviewLoads()
	l.W.codeAction(s.h, 0, reviewcomp.ActUseHead)
	s.until("reloaded against HEAD", func() bool { return l.W.ReviewLoads() > loads && !l.W.Busy() })
	s.settle()
	if l.W.baseGoneLine() != "" {
		t.Fatalf("baseGoneLine still set: %q", l.W.baseGoneLine())
	}
	if got, want := l.W.baseLabel(), "base "+head[:12]+" · HEAD"; got != want {
		t.Fatalf("after Use HEAD as base: baseLabel = %q, want %q", got, want)
	}

	// Also verify opening directly with an already-gone host-supplied base (rv.shown == nil):
	// paintReviewNote paints the "Use HEAD as base" button and clicking it switches to HEAD.
	l2, err := OpenLoop(LoopOptions{
		Root:        repo,
		Base:        gone,
		StateDir:    filepath.Join(dir, "state2"),
		Open:        "a.go",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	s2 := newSurface(t, l2.W)
	s2.settle()
	if got := l2.W.ReviewText(); got != wantBanner+".\n" {
		t.Fatalf("cold base-gone ReviewText = %q, want %q", got, wantBanner+".\n")
	}
	btn := l2.W.lay.baseGoneBtn
	if btn.Dx() <= 0 || btn.Dy() <= 0 {
		t.Fatalf("paintReviewNote did not lay out 'Use HEAD as base' button: %+v", btn)
	}
	loads2 := l2.W.ReviewLoads()
	s2.driver().Click(port.Point{X: (btn.Min.X + btn.Max.X) / 2, Y: (btn.Min.Y + btn.Max.Y) / 2}, 1)
	s2.until("cold base-gone reloaded against HEAD", func() bool { return l2.W.ReviewLoads() > loads2 && !l2.W.Busy() })
	s2.settle()
	if got, want := l2.W.baseLabel(), "base "+head[:12]+" · HEAD"; got != want {
		t.Fatalf("after clicking cold Use HEAD as base: baseLabel = %q, want %q", got, want)
	}
}

func TestMergeBaseHeaderShot(t *testing.T) {
	outPath := os.Getenv("KGZ_MERGEBASE_SHOT")
	if outPath == "" {
		t.Skip("KGZ_MERGEBASE_SHOT not set")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, repo, "init", "-q", "-b", "main")
	uiMBWrite(t, repo, "diff.go", "package diff\n\nfunc Sum(xs []int) int {\n\tt := 0\n\tfor i := 0; i < len(xs); i++ {\n\t\tt += xs[i]\n\t}\n\treturn t\n}\n")
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "main")
	m := uiMBGit(t, repo, "rev-parse", "HEAD")
	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m)
	uiMBGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	uiMBGit(t, repo, "switch", "-q", "-c", "feat/merge-base")
	uiMBWrite(t, repo, "diff.go", "package diff\n\nfunc Sum(xs []int) int {\n\tt := 0\n\tfor _, x := range xs {\n\t\tt += x\n\t}\n\treturn t\n}\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "simplify loop")

	w := emptyWorkspace(t, nil, func(c *Config) {
		c.Root = repo
		c.Store = filestore.Local{Poll: 300 * time.Millisecond}
		c.AutoBase = true
	})
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 1200, Height: 600, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	h := nopHost{}
	w.Run(h, CmdReviewPane)
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		o.Frame(time.Now())
		cov, _ := w.Coverage()
		if w.reviewShown() && w.rv.shown != nil && len(w.rv.shown.Items) >= 1 && !w.codeBuilding() &&
			!strings.Contains(cov, "laying out") && !strings.Contains(strings.Join(w.ReviewList().Dump(), "\n"), "loading") {
			break
		}
	}
	for range 5 {
		o.Frame(time.Now())
	}
	if got, want := w.baseLabel(), "base "+m[:12]+" · merge base with origin/main"; got != want {
		t.Fatalf("header baseLabel = %q, want %q", got, want)
	}
	img, _, err := o.Render()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestMBRetryDefaultBaseWhenPrunedBeforeLoad(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Run("recovers_on_retry", func(t *testing.T) {
		dir := t.TempDir()
		repo := filepath.Join(dir, "repo")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		uiMBGit(t, repo, "init", "-q", "-b", "main")
		uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
		uiMBGit(t, repo, "add", ".")
		uiMBGit(t, repo, "commit", "-q", "-m", "m1")
		m1 := uiMBGit(t, repo, "rev-parse", "HEAD")
		uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m1)
		uiMBGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

		// Branch feat off m1; hook will rewrite main+feat onto a new root m2 and prune m1
		// between ResolveBase and changeset.Load.
		uiMBGit(t, repo, "switch", "-q", "-c", "feat")
		uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 2\n")
		uiMBGit(t, repo, "commit", "-q", "-am", "feat-1")

		var once sync.Once
		var m2 string
		old := testHookAfterDefaultBase
		testHookAfterDefaultBase = func() {
			once.Do(func() {
				// Replace m1 with a new amended root m2, move origin/main + main to m2,
				// rebase feat onto m2, and prune m1 so m1 is gone before changeset.Load!
				uiMBGit(t, repo, "switch", "-q", "main")
				uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 10\n")
				uiMBGit(t, repo, "commit", "-q", "-a", "--amend", "-m", "m2")
				m2 = uiMBGit(t, repo, "rev-parse", "HEAD")
				uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m2)
				uiMBGit(t, repo, "switch", "-q", "feat")
				uiMBGit(t, repo, "reset", "-q", "--hard", m2)
				uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 20\n")
				uiMBGit(t, repo, "commit", "-q", "-am", "feat-rebased")
				uiMBGit(t, repo, "reflog", "expire", "--expire=now", "--expire-unreachable=now", "--all")
				uiMBGit(t, repo, "prune", "--expire=now")
			})
		}
		t.Cleanup(func() { testHookAfterDefaultBase = old })

		l, err := OpenLoop(LoopOptions{
			Root:        repo,
			MergeBase:   true,
			StateDir:    filepath.Join(dir, "state"),
			Open:        "a.go",
			Font:        testFont(),
			ManualAgent: true,
			Strict:      true,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		s := newSurface(t, l.W)
		s.settle()
		if m2 == "" || m2 == m1 {
			t.Fatalf("hook did not move m1=%s to m2=%s", m1, m2)
		}
		if got, want := l.W.baseLabel(), "base "+m2[:12]+" · merge base with origin/main"; got != want {
			t.Fatalf("after retry: baseLabel = %q, want %q (err=%q)", got, want, l.W.rv.err)
		}
		if l.W.baseGoneLine() != "" {
			t.Fatalf("auto-base must not show base-gone banner: %q", l.W.baseGoneLine())
		}
	})

	t.Run("still_gone_fails_with_one_plain_line", func(t *testing.T) {
		dir := t.TempDir()
		repo := filepath.Join(dir, "repo")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		uiMBGit(t, repo, "init", "-q", "-b", "main")
		uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
		uiMBGit(t, repo, "add", ".")
		uiMBGit(t, repo, "commit", "-q", "-m", "m1")
		m1 := uiMBGit(t, repo, "rev-parse", "HEAD")
		// Delete m1's loose object directly after DefaultBase while keeping refs pointing to m1:
		// retry sees m1 again, changeset.Load fails with ErrBaseMissing again -> one plain line.
		var once sync.Once
		old := testHookAfterDefaultBase
		testHookAfterDefaultBase = func() {
			once.Do(func() {
				_ = os.Remove(filepath.Join(repo, ".git", "objects", m1[:2], m1[2:]))
			})
		}
		t.Cleanup(func() { testHookAfterDefaultBase = old })

		l, err := OpenLoop(LoopOptions{
			Root:        repo,
			MergeBase:   true,
			StateDir:    filepath.Join(dir, "state"),
			Open:        "a.go",
			Font:        testFont(),
			ManualAgent: true,
			Strict:      true,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		s := newSurface(t, l.W)
		s.settle()
		if l.W.baseGoneLine() != "" {
			t.Fatalf("auto-base must not set baseGoneLine: %q", l.W.baseGoneLine())
		}
		if l.W.rv.err == "" || strings.Contains(l.W.rv.err, "\n") || strings.Contains(strings.ToLower(l.W.rv.err), "retry") {
			t.Fatalf("expected one plain error line without duplicate retry wording, got %q", l.W.rv.err)
		}
	})
}

func TestMBDetachedBaseCommentRefusedAtSendAndKept(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, repo, "init", "-q", "-b", "main")
	oldA1 := "package p\n\nfunc A() int {\n\treturn 1\n}\n"
	uiMBWrite(t, repo, "a.go", oldA1)
	uiMBWrite(t, repo, "b.go", "package p\n\nfunc B() int {\n\treturn 10\n}\n")
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "m1")
	m1 := uiMBGit(t, repo, "rev-parse", "HEAD")
	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m1)
	uiMBGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	uiMBWrite(t, repo, "a.go", "package p\n\nfunc A() int {\n\treturn 99\n}\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "m2")
	m2 := uiMBGit(t, repo, "rev-parse", "HEAD")

	uiMBGit(t, repo, "switch", "-q", "-c", "feat")
	uiMBGit(t, repo, "branch", "-f", "main", m1)
	uiMBWrite(t, repo, "b.go", "package p\n\nfunc B() int {\n\treturn 20\n}\n")
	uiMBGit(t, repo, "commit", "-q", "-am", "feat")

	p := &g84Port{root: repo}
	l, err := OpenLoop(LoopOptions{
		Root:      repo,
		MergeBase: true,
		StateDir:  filepath.Join(dir, "state"),
		Open:      "a.go",
		Font:      testFont(),
		Port:      p,
		Strict:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()

	scope1 := l.W.rv.shown.Scope
	startA := strings.Index(oldA1, "\treturn 1\n")
	v, err := l.Book.AddBase("a.go", comments.BaseSelection{
		Base:  scope1,
		Label: l.W.rv.shown.BaseLabel(),
		Text:  oldA1,
		Start: startA,
		End:   startA + len("\treturn 1\n"),
		Quote: "\treturn 1\n",
	}, "check removed return 1", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	l.W.BookChanged()
	s.frame()

	// Move origin/main to m2: a.go leaves the diff; base draft becomes Unchecked (never dropped) and refused at send.
	uiMBGit(t, repo, "update-ref", "refs/remotes/origin/main", m2)
	loads := l.W.ReviewLoads()
	l.W.Run(s.h, CmdReviewReload)
	s.until("reloaded against m2", func() bool {
		return l.W.ReviewLoads() > loads && !l.W.Busy() && l.W.rv.shown != nil && l.W.rv.shown.Scope != scope1
	})
	s.settle()

	got, ok := l.W.baseView(v.ID)
	if !ok {
		t.Fatal("detached base draft was dropped")
	}
	if got.Status != comments.Unchecked || got.NowBase != "" {
		t.Fatalf("detached base draft = (status=%v nowBase=%q), want (Unchecked, \"\")", got.Status, got.NowBase)
	}
	l.W.Run(s.h, CmdSend)
	s.settle()
	if n := len(p.prompts()); n != 0 {
		t.Fatalf("sent %d batches containing detached stale-scope base draft, want 0", n)
	}
	if _, ok := l.W.baseView(v.ID); !ok {
		t.Fatal("detached base draft disappeared after refused send")
	}
}
