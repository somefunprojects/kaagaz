package ui

import (
	"context"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func gitBlameExec(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = testgit.Env(env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newBlameGitRepo(t *testing.T) (string, int64) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, nil, "init", "-q", "-b", "main")
	gitBlameExec(t, dir, nil, "config", "user.name", "A. Author")
	gitBlameExec(t, dir, nil, "config", "user.email", "a@example.com")
	baseUnix := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC).Unix()
	src := "package main\n\nfunc gate() error {\n\treturn retry()\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, nil, "add", "main.go")
	gitBlameExec(t, dir, []string{
		"GIT_AUTHOR_NAME=A. Author",
		"GIT_AUTHOR_DATE=1795176000 +0000", // 2026-11-21 12:00:00 UTC (3 days before Nov 24)
		"GIT_COMMITTER_DATE=1795176000 +0000",
	}, "commit", "-q", "-m", "fix the gate's retry")
	return dir, baseUnix
}

type blameHost struct {
	testHost
	invAt []time.Time
}

func (h *blameHost) InvalidateAt(at time.Time) { h.invAt = append(h.invAt, at) }

func openBlameWS(t *testing.T, cfg Config, open string) (*Workspace, *blameHost, func(time.Time) *testCanvas) {
	t.Helper()
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	if cfg.Book == nil {
		cfg.Book = book
	}
	if cfg.Marks == nil {
		cfg.Marks = reviewdoc.NewMemStore()
	}
	if cfg.Port == nil {
		cfg.Port = fake.New()
	}
	if cfg.Font.Size == 0 {
		cfg.Font = testFont()
	}
	if cfg.Store == nil {
		cfg.Store = filestore.Local{Poll: time.Hour}
	}
	cfg.SolidCaret = true
	w, err := New(cfg, open)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	w.SetWake(func() {})
	h := &blameHost{}
	sh := testShaper{W: 8}
	frameAt := func(now time.Time) *testCanvas {
		h.invAt = nil
		c := &testCanvas{keep: true}
		w.Frame(h, port.FrameInfo{Size: port.Point{X: 1200, Y: 600}, Scale: 1, Now: now}, c, sh)
		return c
	}
	return w, h, frameAt
}

func waitBlame(t *testing.T, w *Workspace, now time.Time, frameAt func(time.Time) *testCanvas) *testCanvas {
	t.Helper()
	var c *testCanvas
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c = frameAt(now)
		if !w.Busy() && !w.blameBusy() {
			return frameAt(now)
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("blame did not settle (busy=%v blameBusy=%v)", w.Busy(), w.blameBusy())
	return c
}

func hasCanvasText(c *testCanvas, needle string) bool {
	for _, s := range c.texts {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

func TestBlameRestFormatUnsavedShiftAndToggle(t *testing.T) {
	dir, _ := newBlameGitRepo(t)
	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour) // exactly 3 days later
	w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "main.go")

	// Frame 0: caret just landed — NO blame yet, ONE InvalidateAt scheduled for rest.
	c := frameAt(now)
	want := "A. Author, 3 days ago · fix the gate's retry"
	if hasCanvasText(c, want) {
		t.Fatalf("blame painted before caret rested: %v", c.texts)
	}
	if len(h.invAt) == 0 {
		t.Fatal("expected InvalidateAt scheduled for caret rest")
	}

	// Move caret while under blameRest: still no blame.
	now = now.Add(300 * time.Millisecond)
	ed := w.FileEditor()
	ed.SelectRange(h, ed.TextView().Text.LineStart(3), ed.TextView().Text.LineStart(3))
	c = frameAt(now)
	if hasCanvasText(c, want) {
		t.Fatal("blame painted while caret moved")
	}

	// Rest past blameRest (700 ms): blame runs off-UI and appears on caret's line.
	now = now.Add(blameRest + 50*time.Millisecond)
	c = waitBlame(t, w, now, frameAt)
	if !hasCanvasText(c, want) {
		t.Fatalf("expected blame %q after rest, got texts=%v (blame.text=%q)", want, c.texts, w.blame.text)
	}
	// Once rested, steady frame schedules 0 InvalidateAt calls.
	frameAt(now)
	if len(h.invAt) != 0 {
		t.Fatalf("expected 0 InvalidateAt once rested, got %v", h.invAt)
	}
	// Shared diff check: Base == HEAD so t.chg shares the diff; blame entry has no headText retained.
	if e := w.blame.entries["main.go"]; e == nil || e.headText != nil {
		t.Fatalf("expected shared diff with t.chg (headText nil), got entry=%+v", e)
	}

	// Unsaved edit: insert 2 lines above line 3 -> new lines read "Uncommitted",
	// and original line 3 (now line 5) shifts accurately to the original commit!
	snap := w.cur.doc.Buf.Snapshot()
	insAt := snap.Text().LineStart(2)
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: insAt, End: insAt, Text: "// added 1\n// added 2\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	frameAt(now) // sync ed to the new buffer rev before placing caret
	// Caret on newly inserted line 2.
	snap = w.cur.doc.Buf.Snapshot()
	ed.SelectRange(h, snap.Text().LineStart(2), snap.Text().LineStart(2))
	c = frameAt(now)
	if hasCanvasText(c, "Uncommitted") {
		t.Fatal("Uncommitted appeared before rest")
	}
	now = now.Add(blameRest + 50*time.Millisecond)
	c = waitBlame(t, w, now, frameAt)
	if !hasCanvasText(c, "Uncommitted") {
		t.Fatalf("expected Uncommitted on unsaved line, got %q (line=%d rev=%d chg.rev=%d chg.spans=%v)", w.blame.text, w.blame.aim.line, snap.Rev(), w.cur.chg.rev, w.cur.chg.spans)
	}
	// Move caret to shifted original line 5 (`return retry()`).
	ed.SelectRange(h, snap.Text().LineStart(5), snap.Text().LineStart(5))
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	c = waitBlame(t, w, now, frameAt)
	if !hasCanvasText(c, want) {
		t.Fatalf("shifted line 5 blame = %q, want %q", w.blame.text, want)
	}

	// Toggle Git Blame off -> clears blame immediately.
	w.Run(h, CmdToggleBlame)
	c = frameAt(now)
	if hasCanvasText(c, want) || w.blame.text != "" {
		t.Fatalf("blame still shown after toggle off: %q", w.blame.text)
	}
	// Toggle Git Blame back on -> restores blame on caret's line.
	w.Run(h, CmdToggleBlame)
	c = waitBlame(t, w, now, frameAt)
	if !hasCanvasText(c, want) {
		t.Fatalf("blame not restored after toggle on: %q", w.blame.text)
	}
}

func TestBlameBaseNotHeadMergeBase(t *testing.T) {
	dir, _ := newBlameGitRepo(t)
	baseOID := gitBlameExec(t, dir, nil, "rev-parse", "HEAD")

	// Add a branch commit on main.go so Base (merge-base) != HEAD.
	branchSrc := "package main\n\nfunc gate() error {\n\treturn retry()\n}\n\nfunc branchFn() {}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(branchSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, []string{
		"GIT_AUTHOR_NAME=B. Branch",
		"GIT_AUTHOR_DATE=1795262400 +0000", // 2 days before Nov 24
		"GIT_COMMITTER_DATE=1795262400 +0000",
	}, "commit", "-q", "-am", "branch helper")

	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: baseOID}, "main.go")
	ed := w.FileEditor()
	ed.SelectRange(h, ed.TextView().Text.LineStart(6), ed.TextView().Text.LineStart(6)) // func branchFn() {}
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	c := waitBlame(t, w, now, frameAt)
	want := "B. Branch, 2 days ago · branch helper"
	if !hasCanvasText(c, want) {
		t.Fatalf("branch-committed line with Base!=HEAD got %q, want %q", w.blame.text, want)
	}

	// Typing keystrokes runs NO blame diff while typing (only once after rest).
	for i := 0; i < 3; i++ {
		snap := w.cur.doc.Buf.Snapshot()
		pos := snap.Text().LineEnd(6)
		cs, err := change.New(snap.Text().Len(), change.Replace{Start: pos, End: pos, Text: " "})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		now = now.Add(50 * time.Millisecond)
		frameAt(now)
		if w.blame.running && w.blame.runDiff {
			t.Fatalf("blame started a diff during typing on keystroke %d", i)
		}
	}
	now = now.Add(blameRest + 50*time.Millisecond)
	c = waitBlame(t, w, now, frameAt)
	if !hasCanvasText(c, "Uncommitted") {
		t.Fatalf("edited branch line after rest got %q, want Uncommitted", w.blame.text)
	}
}

func TestBlameReviewCodeView(t *testing.T) {
	dir, _ := newBlameGitRepo(t)
	// Edit main.go on disk so the review has an item for main.go.
	edited := "package main\n\nfunc gate() error {\n\treturn retry()\n}\n\nfunc extra() {}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD", Layout: LayoutSplit}, "main.go")
	// Wait for review to load and build its composite.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		frameAt(now)
		if w.rv.shown != nil && w.rv.code.src.Current().Doc != nil && !w.gitUp() && !w.Busy() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if w.rv.shown == nil || w.rv.code.src.Current().Doc == nil {
		t.Fatal("review code view did not load")
	}
	// Focus review pane and step into the excerpt's code.
	w.Run(h, CmdReviewPane)
	frameAt(now)
	snap := w.rv.code.src.Current()
	var excerptID view.ItemID
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Text != nil && it.Text.Path == "main.go" {
			excerptID = it.ID
			break
		}
	}
	if excerptID == 0 {
		t.Fatal("no live excerpt in review code view")
	}
	w.rv.code.list.FocusItem(paneHost{h}, excerptID)
	frameAt(now)
	_, revEd := w.rv.code.list.Focused()
	if revEd == nil {
		t.Fatal("review excerpt editor not focused")
	}
	revEd.SelectRange(h, w.tabs["main.go"].doc.Buf.Snapshot().Text().LineStart(3), w.tabs["main.go"].doc.Buf.Snapshot().Text().LineStart(3))
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	c := waitBlame(t, w, now, frameAt)
	want := "A. Author, 3 days ago · fix the gate's retry"
	if !hasCanvasText(c, want) {
		t.Fatalf("review code view blame = %q, want %q", w.blame.text, want)
	}
}

func TestBlameNeighboursUI(t *testing.T) {
	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)

	// 1. Not in git -> nothing shown, notRepo cached.
	t.Run("NotInGit", func(t *testing.T) {
		nonGit, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(nonGit, "plain.go"), []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		w, _, frameAt := openBlameWS(t, Config{Root: nonGit}, "plain.go")
		frameAt(now)
		now2 := now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now2, frameAt)
		if w.blame.text != "" || w.blame.notRepoLook != w.chgLook {
			t.Fatalf("non-git: text=%q notRepoLook=%d chgLook=%d", w.blame.text, w.blame.notRepoLook, w.chgLook)
		}
	})

	// 2. New/untracked file in git repo -> "Uncommitted".
	t.Run("NewFile", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		if err := os.WriteFile(filepath.Join(dir, "fresh.go"), []byte("package main\nfunc fresh() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		w, _, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "fresh.go")
		frameAt(now)
		now2 := now.Add(blameRest + 50*time.Millisecond)
		c := waitBlame(t, w, now2, frameAt)
		if !hasCanvasText(c, "Uncommitted") {
			t.Fatalf("new file in git: text=%q", w.blame.text)
		}
	})

	// 3. File over size bound (2 MiB) -> nothing shown.
	t.Run("OverSizeBound", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		huge := strings.Repeat("0123456789abcdef\n", int(blameMaxBytes/17)+100)
		if err := os.WriteFile(filepath.Join(dir, "huge.txt"), []byte(huge), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, nil, "add", "huge.txt")
		gitBlameExec(t, dir, nil, "commit", "-q", "-m", "huge file")
		w, _, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "huge.txt")
		frameAt(now)
		now2 := now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now2, frameAt)
		if w.blame.text != "" {
			t.Fatalf("file over 2 MiB showed blame: %q", w.blame.text)
		}
	})

	// 4. Read-only outside file (stdlib / module cache) -> nothing shown, 0 blame runs.
	t.Run("OutsideLibFile", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		extDir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		extFile := filepath.Join(extDir, "http.go")
		if err := os.WriteFile(extFile, []byte("package http\nfunc Get() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var calls atomic.Int32
		w, h, frameAt := openBlameWS(t, Config{
			Root: dir,
			Blame: func(context.Context, string, int64, bool, string, string) (*gitlist.Blame, error) {
				calls.Add(1)
				return nil, nil
			},
		}, "main.go")
		if !w.addLib(extFile, "net/http · go1.25") {
			t.Fatal("addLib returned false")
		}
		frameAt(now) // establish UI goroutine before host Open (R102)
		if err := w.Open(h, extFile, nil); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			frameAt(now)
			if w.cur != nil && w.cur.path == extFile && !w.Busy() {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		now2 := now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now2, frameAt)
		if w.blame.text != "" || calls.Load() != 0 {
			t.Fatalf("outside lib file showed %q with %d blame calls", w.blame.text, calls.Load())
		}
	})

	// 5. Remote workspace: calls Config.Blame (never runs local git).
	t.Run("RemoteBlameHook", func(t *testing.T) {
		var remoteCalls atomic.Int32
		ms := &memStore{files: map[string][]byte{"/remote/ws/a.go": []byte("package a\nfunc r() {}\n")}}
		w, _, frameAt := openBlameWS(t, Config{
			Root:   "/remote/ws",
			Remote: true,
			Store:  ms,
			Blame: func(_ context.Context, rel string, _ int64, _ bool, _, _ string) (*gitlist.Blame, error) {
				remoteCalls.Add(1)
				return &gitlist.Blame{
					Head:   "1111111111111111111111111111111111111111",
					BlobID: "2222222222222222222222222222222222222222",
					Commits: []gitlist.BlameCommit{
						{},
						{Hash: "1111111111111111111111111111111111111111", Author: "Remote Dev", AuthorTime: 1795176000, Summary: "remote edit"},
					},
					Lines:    []uint32{1, 1},
					HeadText: []byte("package a\nfunc r() {}\n"),
				}, nil
			},
		}, "a.go")
		frameAt(now)
		now2 := now.Add(blameRest + 50*time.Millisecond)
		c := waitBlame(t, w, now2, frameAt)
		want := "Remote Dev, 3 days ago · remote edit"
		if remoteCalls.Load() != 1 || !hasCanvasText(c, want) {
			t.Fatalf("remote blame calls=%d text=%q want %q", remoteCalls.Load(), w.blame.text, want)
		}
	})

	// 6. Detached HEAD and rebase in progress (conflict lines -> Uncommitted; untouched -> HEAD commit).
	t.Run("DetachedAndRebase", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		head := gitBlameExec(t, dir, nil, "rev-parse", "HEAD")
		gitBlameExec(t, dir, nil, "checkout", "-q", "--detach", head)
		w, _, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "main.go")
		frameAt(now)
		c := waitBlame(t, w, now.Add(blameRest+50*time.Millisecond), frameAt)
		want := "A. Author, 3 days ago · fix the gate's retry"
		if !hasCanvasText(c, want) {
			t.Fatalf("detached HEAD blame = %q, want %q", w.blame.text, want)
		}

		// Rebase in progress on a branch with a conflict.
		gitBlameExec(t, dir, nil, "checkout", "-q", "main")
		gitBlameExec(t, dir, nil, "checkout", "-q", "-b", "feat")
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc gate() error {\n\treturn retryFeat()\n}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, nil, "commit", "-q", "-am", "feat retry")
		gitBlameExec(t, dir, nil, "checkout", "-q", "main")
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc gate() error {\n\treturn retryMain()\n}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=M. Main",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "-q", "-am", "main retry")
		gitBlameExec(t, dir, nil, "checkout", "-q", "feat")
		if err := testgit.Command(dir, "rebase", "main").Run(); err == nil {
			t.Fatal("expected rebase conflict")
		}
		w2, h2, frameAt2 := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "main.go")
		frameAt2(now)
		// Line 0 ("package main") is untouched -> shows original commit.
		c2 := waitBlame(t, w2, now.Add(blameRest+50*time.Millisecond), frameAt2)
		if !hasCanvasText(c2, want) {
			t.Fatalf("rebase untouched line blame = %q, want %q", w2.blame.text, want)
		}
		// Line 3 has conflict markers -> Uncommitted.
		ed2 := w2.FileEditor()
		ed2.SelectRange(h2, ed2.TextView().Text.LineStart(3), ed2.TextView().Text.LineStart(3))
		frameAt2(now)
		c2 = waitBlame(t, w2, now.Add(blameRest+50*time.Millisecond), frameAt2)
		if !hasCanvasText(c2, "Uncommitted") {
			t.Fatalf("rebase conflict line blame = %q, want Uncommitted", w2.blame.text)
		}
	})
}

func TestBlameFrameCost8kLines(t *testing.T) {
	dir, _ := newBlameGitRepo(t)
	var sb strings.Builder
	sb.WriteString("package gen\n\n")
	for i := range 8000 {
		sb.WriteString("func F() int { return 1 }\n")
		_ = i
	}
	if err := os.WriteFile(filepath.Join(dir, "big.go"), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, nil, "add", "big.go")
	gitBlameExec(t, dir, []string{
		"GIT_AUTHOR_NAME=A. Author",
		"GIT_AUTHOR_DATE=1795176000 +0000",
		"GIT_COMMITTER_DATE=1795176000 +0000",
	}, "commit", "-q", "-m", "add 8k file")

	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "big.go")
	ed := w.FileEditor()
	ed.SelectRange(h, ed.TextView().Text.LineStart(4000), ed.TextView().Text.LineStart(4000))
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	waitBlame(t, w, now, frameAt)
	if !strings.Contains(w.blame.text, "add 8k file") {
		t.Fatalf("8k file blame = %q", w.blame.text)
	}
	// Measure UI-thread stepBlame + blameDecor cost over 100 steady frames.
	snap := w.cur.doc.Buf.Snapshot()
	t0 := time.Now()
	for range 100 {
		w.stepBlame(h)
		_, _ = w.blameDecor(w.cur, ed, snap, 0, snap.Text().Len())
	}
	perFrame := time.Since(t0) / 100
	t.Logf("8k-line steady UI cost (stepBlame+blameDecor): %v/frame", perFrame)
	if perFrame > loadbudget.Budget(500*time.Microsecond) {
		t.Fatalf("UI per-frame blame cost too high: %v", perFrame)
	}
}

func TestBlameNoPollingWhileRestingAndRefreshOnRest(t *testing.T) {
	dir, _ := newBlameGitRepo(t)
	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD", Layout: LayoutFile}, "main.go")
	w.Event(h, port.FocusEvent{Focused: true})
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	c := waitBlame(t, w, now, frameAt)
	if !hasCanvasText(c, "A. Author") {
		t.Fatalf("initial blame = %q", w.blame.text)
	}

	// Resting across 20 simulated caret-blink frames (>10s) must spawn 0 git jobs.
	seqResting := w.blame.runSeq
	for range 20 {
		now = now.Add(530 * time.Millisecond)
		frameAt(now)
	}
	if w.blame.runSeq != seqResting {
		t.Fatalf("blame polled while caret rested across blink frames: runSeq %d -> %d", seqResting, w.blame.runSeq)
	}

	// After an outside commit --amend with no focus bounce or file change,
	// moving the caret and resting performs 1 HEAD check and picks up the new commit.
	gitBlameExec(t, dir, []string{
		"GIT_AUTHOR_NAME=B. Committer",
		"GIT_AUTHOR_DATE=1795262400 +0000",
		"GIT_COMMITTER_DATE=1795262400 +0000",
	}, "commit", "--amend", "--reset-author", "-q", "-m", "amended commit")

	ed := w.FileEditor()
	ed.SelectRange(h, ed.TextView().Text.LineStart(3), ed.TextView().Text.LineStart(3))
	frameAt(now)
	seqBeforeRest := w.blame.runSeq
	now = now.Add(blameRest + 50*time.Millisecond)
	c2 := waitBlame(t, w, now, frameAt)
	if !hasCanvasText(c2, "B. Committer") {
		t.Fatalf("blame after caret move+rest = %q, want B. Committer", w.blame.text)
	}
	if got := w.blame.runSeq - seqBeforeRest; got != 1 {
		t.Fatalf("expected 1 git check on caret rest transition, got %d", got)
	}
}
