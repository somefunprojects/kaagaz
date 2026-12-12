package embed

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/ui"
)

func TestZZRevHiddenrevInheritedRemovedLineDraftSends(t *testing.T) {
	deadbWatchdog(t, 60*time.Second, "inherited removed-line draft")
	root, head := h11Repo(t)
	book := h11DiskBook(t, root)
	keep := ev12With(func(o *Options) { o.Book = book })
	a := ev12New(t, root, head, "", keep)
	a.comment12(ev12Removed, 10, "on the removed line")
	a.settle()
	a.ed.Close()
	b := ev12New(t, root, head, "", keep)
	b.state("b has a's draft", func(st State) bool { return st.Drafts == 1 })
	b.send()
	b.wantOne(ev12At(ev12Removed, 10, "on the removed line"))
}

func TestZZRevHiddenrevShownAfterHiddenEditsIsCurrent(t *testing.T) {
	root, head := hiddenrevRepo(t)
	r := newRig(t, Options{Root: root, Base: head})
	r.open("a.go", Lines{})
	r.ed.Focus()
	for i := range 4 {
		s := "return " + strings.Repeat("7", i+2)
		if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(strings.Replace(sample, "return 1", s, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the agent's write taken in", func() bool { return strings.Contains(r.text(), s) })
		// flap: shown for one frame now and then while the edits come in
		if i%2 == 1 {
			if err := r.ed.Run(CmdReviewPane); err != nil {
				t.Fatal(err)
			}
			if err := r.ed.Run(CmdFilePane); err != nil {
				t.Fatal(err)
			}
		}
	}
	final := "return 77777"
	r.hiddenrevSettle()
	txt := r.reviewText() // shows it, waits for rest
	if !strings.Contains(txt, "77777") {
		t.Fatalf("the review shown after hidden edits is not current (want %q):\n%s", final, txt)
	}
	for _, stale := range []string{"return 77\n", "return 777\n", "return 7777\n"} {
		if strings.Contains(txt, stale) {
			t.Fatalf("the review shown carries a stale edit %q:\n%s", stale, txt)
		}
	}
}

func TestZZRevHiddenrevRemoteBasePinnedWhenCommitPrecedesFirstShow(t *testing.T) {
	remoteRepo := t.TempDir()
	baseGit(t, remoteRepo, "init", "-q", "-b", "main")
	baseWrite(t, remoteRepo, "app.go", "package app\n\nfunc V() int { return 1 }\n")
	baseGit(t, remoteRepo, "add", ".")
	baseGit(t, remoteRepo, "commit", "-q", "-m", "base")
	pinnedBase := baseGit(t, remoteRepo, "rev-parse", "HEAD")
	baseWrite(t, remoteRepo, "app.go", "package app\n\nfunc V() int { return 2 }\n")

	srv, err := server.New(server.Options{Root: remoteRepo, WorkspaceID: "ws-hiddenrev-pin", Machine: "remote-box", PollInterval: 30 * time.Millisecond, PingInterval: -1})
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
	ed, err := newEditor(Options{Root: virtualRoot, Remote: client, StateDir: t.TempDir(), OnEvent: func(ev Event) {
		if ev.Kind == EvOpened || ev.Kind == EvOpenFailed {
			opened <- ev
		}
	}}, fm.make)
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
	time.Sleep(200 * time.Millisecond) // frames go by with the review hidden

	baseGit(t, remoteRepo, "commit", "-q", "-am", "agent commit")
	if err := os.WriteFile(filepath.Join(remoteRepo, "probe.txt"), []byte("probe\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.Run(CmdReviewPane); err != nil { // first shown now
		t.Fatal(err)
	}
	read := func() string {
		var txt string
		done := make(chan struct{})
		ed.cl.do(func(_ port.Host, w *ui.Workspace) { txt = w.ReviewText(); close(done) })
		<-done
		return txt
	}
	var txt string
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(40 * time.Millisecond) {
		if txt = read(); strings.Contains(txt, "probe.txt") {
			break
		}
	}
	if !strings.Contains(txt, "probe.txt") {
		t.Fatalf("the review shown never loaded:\n%s", txt)
	}
	if !strings.Contains(txt, pinnedBase[:12]) || !strings.Contains(txt, "app.go") {
		t.Fatalf("base moved with the commit made while the review was hidden (pinned %s); app.go gone:\n%s", pinnedBase[:12], txt)
	}
}

// R95 under the hidden review: text typed in the review's live excerpt of a

// file with no tab is held only by the review's composite. The review is

// hidden, the review falls due (an agent's write, cmd-R) and is not loaded.

// Close must refuse naming that file; the text stays, and the review shown

// again still has it.

func TestZZRevHiddenrevUnsavedOnlyInReviewSurvivesHiddenAndClose(t *testing.T) {
	root, head := h11Repo(t)
	p := ev12New(t, root, head, "")
	p.into(ev12Review, ev12Path)
	_, end := p.seeLine(10, ev12Fresh)
	p.press(port.Point{X: end.X + 1, Y: end.Y}, 1, 0)
	p.typeOK(" zzkept")
	p.settle()
	if !p.ed.State().Dirty {
		t.Fatal("the typing in the review left no unsaved edit")
	}
	if err := p.ed.Run(CmdFilePane); err != nil { // the review hidden
		t.Fatal(err)
	}
	p.settle()
	p.agent("other.go", ev12Other+"\n// agent\n") // the review falls due, hidden
	if err := p.ed.Run(CmdReviewReload); err != nil {
		t.Fatal(err)
	}
	p.settle()
	if err := p.ed.Close(); err == nil {
		t.Fatal("R95: Close went with unsaved text typed in the hidden review's excerpt")
	}
	if u := p.ed.Unsaved(); !slices.Contains(u, ev12Path) {
		t.Fatalf("Unsaved %v does not name %s", u, ev12Path)
	}
	var txt string
	p.ui(func(ws *ui.Workspace) {
		if d := ws.DocumentOf(ev12Path); d != nil {
			txt = d.Buf.Snapshot().Text().String()
		}
	})
	if !strings.Contains(txt, "zzkept") {
		t.Fatalf("the unsaved text is gone from %s: %q", ev12Path, txt)
	}
	p.reviewKey() // shown again: cmd-R's reload runs now and the composite is built anew
	p.settle()
	txt = ""
	p.ui(func(ws *ui.Workspace) {
		if d := ws.DocumentOf(ev12Path); d != nil {
			txt = d.Buf.Snapshot().Text().String()
		}
	})
	if !strings.Contains(txt, "zzkept") || !slices.Contains(p.ed.Unsaved(), ev12Path) {
		t.Fatalf("the review shown again lost the unsaved edit (unsaved %v): %q", p.ed.Unsaved(), txt)
	}
}
