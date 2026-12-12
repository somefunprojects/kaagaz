package ui

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

func newEmptyGitWorkspace(t *testing.T, root string, cfgEdit func(*Config)) (*Workspace, *Control) {
	t.Helper()
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	cfg := Config{
		Root:     root,
		AutoBase: true,
		Layout:   LayoutFile,
		Font:     testFont(),
		Book:     book,
		Marks:    reviewdoc.NewMemStore(),
		Port:     agent,
		Strict:   true,
	}
	if cfgEdit != nil {
		cfgEdit(&cfg)
	}
	w, err := NewEmpty(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		w.Close()
		book.Close()
	})
	return w, NewControl(w, wire.NewHub(nil))
}

func makeGitNoFileRepo(t *testing.T) (root string, base string) {
	t.Helper()
	gitIsolate(t)
	root = filepath.Join(t.TempDir(), "ws")
	all := ScratchFiles("")
	all["a.go"] = "package main\n\nfunc A() int { return 1 }\n"
	head, err := NewScratchWorkspace(root, all)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "a.go", "package main\n\nfunc A() int { return 2 }\n")
	writeFile(t, root, "added.txt", "hello no file\n")
	return root, head
}

// TestReviewTextNoFilePreWakeAndHidden verifies STEP 1: Control.Show(AsText)
// answers with no file open BEFORE SetWake (0 frames) and while hidden
// (SetFrameLive(false), 0 frames), waiting for the full review text, joining its
// loader before returning (on answer and on ctx timeout), and leaving no
// background work running.
func TestReviewTextNoFilePreWakeAndHidden(t *testing.T) {
	root, _ := makeGitNoFileRepo(t)
	var delay atomic.Int64
	var finished atomic.Bool
	was := testHookTreeRead
	testHookTreeRead = func() {
		if d := time.Duration(delay.Load()); d > 0 {
			time.Sleep(d)
		}
		finished.Store(true)
	}
	t.Cleanup(func() { testHookTreeRead = was })

	w, ctl := newEmptyGitWorkspace(t, root, nil)
	if w.canFrame() {
		t.Fatal("expected NewEmpty before SetWake to have canFrame=false")
	}

	// Slow full load (>250ms): one-shot waits for the full review, joins its loader, and returns full text.
	delay.Store(int64(250 * time.Millisecond))
	finished.Store(false)
	ctx1, cancel1 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel1()
	v1, err := ctl.Show(ctx1, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil {
		t.Fatalf("pre-wake slow ask failed: %v", err)
	}
	if !finished.Load() {
		t.Fatal("pre-wake ask returned before its loader finished")
	}
	if strings.HasPrefix(v1.Text, listOnly) || !strings.Contains(v1.Text, "func A()") || !strings.Contains(v1.Text, "added.txt") {
		t.Fatalf("expected full review text, got:\n%s", v1.Text)
	}
	if w.ReviewLoads() != 0 {
		t.Fatalf("expected ReviewLoads == 0 before review tab shown, got %d", w.ReviewLoads())
	}
	if wsInfo := ctl.Workspace(); wsInfo.Base == "" {
		t.Fatal("expected Workspace().Base to be recorded after pre-wake ask")
	}

	// Cancelled ctx while loader is running: returns an error (never partial text) and joins loader.
	var onTreeEnter atomic.Pointer[func()]
	baseHook := func() {
		if fn := onTreeEnter.Load(); fn != nil && *fn != nil {
			(*fn)()
		}
		if d := time.Duration(delay.Load()); d > 0 {
			time.Sleep(d)
		}
		finished.Store(true)
	}
	testHookTreeRead = baseHook
	delay.Store(int64(50 * time.Millisecond))
	finished.Store(false)
	startedCancel := make(chan struct{})
	var cancelOnce sync.Once
	ctxCancel, cancelAsk := context.WithCancel(context.Background())
	signalStart := func() { cancelOnce.Do(func() { close(startedCancel) }) }
	onTreeEnter.Store(&signalStart)
	go func() {
		<-startedCancel
		cancelAsk()
	}()
	_, errCancel := ctl.Show(ctxCancel, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if errCancel == nil {
		t.Fatal("expected cancelled ask to fail cleanly")
	}
	if !finished.Load() {
		t.Fatal("cancelled ask returned before its loader finished")
	}
	onTreeEnter.Store(nil)
	delay.Store(0)

	// Now simulate Attach followed by SetHidden(true) with 0 frames drawn.
	var frames atomic.Int32
	w.SetWake(func() { frames.Add(1) })
	w.SetFrameLive(false)
	writeFile(t, root, "hidden_edit.txt", "written while hidden\n")
	ctx3, cancel3 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel3()
	v3, err := ctl.Show(ctx3, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil {
		t.Fatalf("hidden ask failed: %v", err)
	}
	if !strings.Contains(v3.Text, "hidden_edit.txt") {
		t.Fatalf("expected hidden edit in review text, got:\n%s", v3.Text)
	}
	if w.ReviewLoads() != 0 {
		t.Fatalf("hidden ask ran UI ReviewLoads=%d, want 0", w.ReviewLoads())
	}
}

// TestReviewTextNoFileParityAndFreshness checks byte-for-byte parity with an
// attached open review tab (including carried marks across commits), plus
// freshness on disk edits, git commits, branch moves, missing git, and remote.
func TestReviewTextNoFileParityAndFreshness(t *testing.T) {
	root, _ := makeGitNoFileRepo(t)
	marksDir := t.TempDir()
	marksPath := filepath.Join(marksDir, "marks.json")

	// Open a file, mark items, commit on default branch, so CarryFromStore applies.
	store1, err := reviewdoc.OpenFileStore(marksPath)
	if err != nil {
		t.Fatal(err)
	}
	state1 := filepath.Join(t.TempDir(), "state")
	l, err := OpenLoop(LoopOptions{Root: root, MergeBase: true, StateDir: state1, Open: Sample, Font: testFont(), Marks: store1, ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	s := newSurface(t, l.W)
	s.c.keep = true
	s.until("review loaded with file", func() bool {
		return l.W.rv.shown != nil && !l.W.rv.loading && !l.W.gitUp()
	})
	l.W.markItem(l.W.rv.shown.Items[0])
	s.frame()
	tabTextDone := make(chan struct{})
	var tabText string
	var tabErr error
	tabCtl := NewControl(l.W, wire.NewHub(nil))
	go func() {
		tabText, _, tabErr = allPages(context.Background(), tabCtl, 1<<20)
		close(tabTextDone)
	}()
	s.until("tab text ready", func() bool {
		select {
		case <-tabTextDone:
			return true
		default:
			return false
		}
	})
	if tabErr != nil {
		t.Fatal(tabErr)
	}
	_ = l.Close()

	// Fresh workspace with NO file open and same marks store must produce identical text.
	store2, err := reviewdoc.OpenFileStore(marksPath)
	if err != nil {
		t.Fatal(err)
	}
	w, ctl := newEmptyGitWorkspace(t, root, func(c *Config) {
		c.Marks = store2
	})
	noFileText, _, err := allPages(context.Background(), ctl, 1<<20)
	if err != nil {
		t.Fatalf("no-file review text: %v", err)
	}
	if noFileText != tabText {
		t.Fatalf("no-file text differed from review tab:\n--- no-file ---\n%s\n--- tab ---\n%s", noFileText, tabText)
	}

	// Commit current changes while keeping Base="HEAD" on another empty workspace.
	runGit(t, root, "add", "a.go", "added.txt")
	runGit(t, root, "commit", "-q", "-m", "commit change")
	wHead, ctlHead := newEmptyGitWorkspace(t, root, func(c *Config) {
		c.AutoBase = false
		c.Base = "HEAD"
	})
	_ = wHead
	writeFile(t, root, "fresh.txt", "before ask\n")
	vBefore, err := ctlHead.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil || !strings.Contains(vBefore.Text, "fresh.txt") {
		t.Fatalf("expected fresh.txt, err=%v text=\n%s", err, vBefore.Text)
	}

	// Edit on disk with no FileChanged notification -> next ask sees updated text.
	writeFile(t, root, "fresh.txt", "after disk edit\n")
	vDisk, err := ctlHead.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil || !strings.Contains(vDisk.Text, "after disk edit") {
		t.Fatalf("expected updated disk edit, err=%v text=\n%s", err, vDisk.Text)
	}

	// Move HEAD via git commit -> next ask with Base="HEAD" sees no changes left.
	runGit(t, root, "add", "fresh.txt")
	runGit(t, root, "commit", "-q", "-m", "head moved")
	vMoved, err := ctlHead.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil || strings.Contains(vMoved.Text, "fresh.txt") {
		t.Fatalf("expected clean HEAD after commit, err=%v text=\n%s", err, vMoved.Text)
	}
	_ = w

	// Unreachable explicit base reports baseGone identically to the review tab.
	_, ctlGone := newEmptyGitWorkspace(t, root, func(c *Config) {
		c.AutoBase = false
		c.Base = "0000000000000000000000000000000000000000"
	})
	vGone, err := ctlGone.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil || !strings.Contains(vGone.Text, "is gone from the repository") {
		t.Fatalf("expected base-gone message, err=%v text=\n%s", err, vGone.Text)
	}

	// Non-git directory matches ReviewOff; missing git binary on a git repo fails cleanly with retry message.
	nonGit := t.TempDir()
	_, ctlNoGit := newEmptyGitWorkspace(t, nonGit, nil)
	vNoGit, err := ctlNoGit.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil || !strings.Contains(vNoGit.Text, "Review unavailable:") {
		t.Fatalf("expected review-unavailable message for non-git dir, err=%v text=\n%s", err, vNoGit.Text)
	}
	t.Run("missing_git", func(t *testing.T) {
		t.Setenv("PATH", "")
		_, ctlMissingGit := newEmptyGitWorkspace(t, root, nil)
		_, err := ctlMissingGit.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		var we *wire.Error
		if !errors.As(err, &we) || !strings.Contains(err.Error(), "could not load review:") {
			t.Fatalf("expected *wire.Error when git binary missing, got err=%v", err)
		}
	})

	// Remote ReviewLoad works before Attach without touching local disk, and returns *wire.Error on load failure.
	_, ctlRemote := newEmptyGitWorkspace(t, "/remote/ws", func(c *Config) {
		c.RootCanonical = true
		c.Remote = true
		c.ReviewLoad = func(ctx context.Context, base string, opts changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return nil, nil, errors.New("remote review offline")
		}
	})
	_, err = ctlRemote.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	var we *wire.Error
	if !errors.As(err, &we) || !strings.Contains(err.Error(), "remote review offline") {
		t.Fatalf("expected *wire.Error with remote error, got err=%v", err)
	}

	// File-open Control.Show(AsText) on a failed review load returns *wire.Error,
	// while Workspace.ReviewText() retains "Could not load review:" for the pane.
	t.Run("file_open_load_error", func(t *testing.T) {
		rootFail, _ := makeGitNoFileRepo(t)
		bookFail, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { bookFail.Close() })
		wFail, err := New(Config{
			Root: rootFail, AutoBase: true,
			Layout: LayoutSplit, Font: testFont(), Book: bookFail, Marks: reviewdoc.NewMemStore(),
			Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
			Strict: true,
			ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
				return nil, nil, errors.New("boom load")
			},
		}, Sample)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { wFail.Close() })
		sFail := newSurface(t, wFail)
		sFail.c.keep = true
		sFail.until("review failed", func() bool {
			return !wFail.rv.loading && wFail.rv.err != ""
		})
		if txt := wFail.ReviewText(); !strings.HasPrefix(txt, "Could not load review:") {
			t.Fatalf("Workspace.ReviewText() = %q, want Could not load review: prefix", txt)
		}
		ctlFail := NewControl(wFail, wire.NewHub(nil))
		doneFail := make(chan error, 1)
		go func() {
			_, e := ctlFail.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			doneFail <- e
		}()
		sFail.until("Show failed", func() bool {
			select {
			case err = <-doneFail:
				return true
			default:
				return false
			}
		})
		var weFile *wire.Error
		if !errors.As(err, &weFile) || !strings.Contains(err.Error(), "boom load") {
			t.Fatalf("Control.Show(AsText) on file-open load error = %v, want *wire.Error with boom load", err)
		}
	})

	// Hidden review tab with a file open (LayoutFile) serves fresh one-shot without
	// triggering background tab reloads.
	t.Run("file_open_hidden_tab_oneshot", func(t *testing.T) {
		rootHid, _ := makeGitNoFileRepo(t)
		bookHid, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { bookHid.Close() })
		wHid, err := New(Config{
			Root: rootHid, AutoBase: true, Layout: LayoutFile, Font: testFont(),
			Book: bookHid, Marks: reviewdoc.NewMemStore(),
			Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
			Strict: true,
		}, Sample)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { wHid.Close() })
		sHid := newSurface(t, wHid)
		sHid.frame()
		if wHid.reviewShown() {
			t.Fatal("premise: expected reviewShown()==false in LayoutFile")
		}
		ctlHid := NewControl(wHid, wire.NewHub(nil))
		type res struct {
			v   wire.ViewInfo
			err error
		}
		chHid := make(chan res, 1)
		go func() {
			v, e := ctlHid.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			chHid <- res{v, e}
		}()
		var got res
		sHid.until("hidden tab one-shot", func() bool {
			select {
			case got = <-chHid:
				return true
			default:
				return false
			}
		})
		if got.err != nil || !strings.Contains(got.v.Text, "added.txt") {
			t.Fatalf("hidden review tab one-shot = (%v, %q), want added.txt", got.err, got.v.Text)
		}
		if wHid.ReviewLoads() != 0 || wHid.rv.sess != nil {
			t.Fatalf("hidden review tab one-shot mutated tab state: loads=%d sess=%v", wHid.ReviewLoads(), wHid.rv.sess != nil)
		}
	})
}

// TestReviewTextNoFileConcurrencyAndCleanup checks: two concurrent asks each
// run their own stateless build (two builds, no shared state/cache); completed
// asks leave no held tab session, page build, or leaked goroutines; Close
// mid-build unblocks callers cleanly.
func TestReviewTextNoFileConcurrencyAndCleanup(t *testing.T) {
	root, _ := makeGitNoFileRepo(t)
	var loads atomic.Int32
	hold := make(chan struct{})
	started := make(chan struct{})
	var startOnce sync.Once
	was := testHookTreeRead
	testHookTreeRead = func() {
		if loads.Add(1) == 2 {
			startOnce.Do(func() { close(started) })
		}
		<-hold
	}
	released := false
	release := func() {
		if !released {
			released = true
			close(hold)
		}
	}
	t.Cleanup(func() {
		release()
		testHookTreeRead = was
	})

	gBefore := runtime.NumGoroutine()
	w, ctl := newEmptyGitWorkspace(t, root, nil)
	ctx := context.Background()

	// Two concurrent asks run two independent one-shot builds cleanly.
	t.Run("concurrent_two_builds", func(t *testing.T) {
		type ans struct {
			v   wire.ViewInfo
			err error
		}
		ch1, ch2 := make(chan ans, 1), make(chan ans, 1)
		go func() {
			v, e := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			ch1 <- ans{v, e}
		}()
		go func() {
			v, e := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			ch2 <- ans{v, e}
		}()
		<-started
		release()

		a1, a2 := <-ch1, <-ch2
		if a1.err != nil || a2.err != nil {
			t.Fatalf("concurrent asks failed: %v / %v", a1.err, a2.err)
		}
		if a1.v.Text != a2.v.Text || a1.v.Version != a2.v.Version {
			t.Fatalf("concurrent asks returned different outputs")
		}
		if got := loads.Load(); got != 2 {
			t.Fatalf("two concurrent asks ran %d builds, want 2", got)
		}
		if w.rv.shown != nil || w.rv.sess != nil || w.ReviewLoads() != 0 {
			t.Fatalf("after one-shot answer: shown=%v sess=%v loads=%d, want nil/nil/0", w.rv.shown != nil, w.rv.sess != nil, w.ReviewLoads())
		}
		w.rtext.mu.Lock()
		rtDone, rtRun := w.rtext.done, w.rtext.run
		w.rtext.mu.Unlock()
		if rtDone != nil || rtRun != nil {
			t.Fatalf("after one-shot answer: rtext held done=%v run=%v", rtDone != nil, rtRun != nil)
		}
	})

	// Close mid-build unblocks caller cleanly and leaves no goroutines.
	hold2 := make(chan struct{})
	started2 := make(chan struct{})
	var start2Once sync.Once
	testHookTreeRead = func() {
		start2Once.Do(func() { close(started2) })
		<-hold2
	}
	t.Cleanup(func() {
		select {
		case <-hold2:
		default:
			close(hold2)
		}
	})
	w2, ctl2 := newEmptyGitWorkspace(t, root, nil)
	closedCh := make(chan error, 1)
	go func() {
		_, err := ctl2.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		closedCh <- err
	}()
	<-started2
	close(hold2)
	w2.Close()
	if err := <-closedCh; err != nil && !errIs(err, wire.CodeClosed) {
		t.Logf("close mid-build returned: %v", err)
	}
	w.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= gBefore+4 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > gBefore+4 {
		t.Fatalf("goroutines leaked: before=%d after=%d", gBefore, got)
	}

	// Multi-page ask returns all pages cleanly and retains nothing in rtext.done or rv.shown.
	testHookTreeRead = was
	bigRepo, _ := makeGitNoFileRepo(t)
	for i := 0; i < 150; i++ {
		name := "pkg/file_" + string(rune('a'+i/26)) + string(rune('a'+i%26)) + "_long_item_name.go"
		writeFile(t, bigRepo, name, "package p\n\nfunc Func_"+string(rune('A'+i%26))+"() int { return 12345 }\n")
	}
	wPage, ctlPage := newEmptyGitWorkspace(t, bigRepo, nil)
	p1, err := ctlPage.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if p1.Pages < 2 {
		t.Fatalf("expected multi-page review for FrameMax=1536, got %d pages", p1.Pages)
	}
	for p := 2; p <= p1.Pages; p++ {
		pn, err := ctlPage.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536, Page: p, Version: p1.Version})
		if err != nil {
			t.Fatalf("page %d: %v", p, err)
		}
		_ = pn
	}
	wPage.rtext.mu.Lock()
	endRT := wPage.rtext.done
	wPage.rtext.mu.Unlock()
	if endRT != nil || wPage.rv.shown != nil || wPage.rv.sess != nil {
		t.Fatalf("after final page: rtext.done=%v shown=%v sess=%v, want all nil", endRT != nil, wPage.rv.shown != nil, wPage.rv.sess != nil)
	}
	wPage.Close()
}
