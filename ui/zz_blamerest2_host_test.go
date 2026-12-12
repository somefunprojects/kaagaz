package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/view"
)

// rest2Host is a host blame (cfg.Blame) whose answer is the HEAD it read when
// the call began; armed, a call blocks after that read until released (a slow
// host that read HEAD before it moved).
type rest2Host struct {
	mu       sync.Mutex
	head     string
	blob     string
	blame    *gitlist.Blame
	armed    bool
	started  chan struct{}
	release  chan struct{}
	relOnce  sync.Once
	calls    int
	inFlight bool
}

func newRest2Host(head, blob string, bl *gitlist.Blame) *rest2Host {
	return &rest2Host{head: head, blob: blob, blame: bl, started: make(chan struct{}, 8), release: make(chan struct{})}
}

func (r *rest2Host) set(head string, bl *gitlist.Blame) {
	r.mu.Lock()
	r.head, r.blame = head, bl
	r.mu.Unlock()
}

func (r *rest2Host) arm() {
	r.mu.Lock()
	r.armed = true
	r.mu.Unlock()
}

func (r *rest2Host) unblock() { r.relOnce.Do(func() { close(r.release) }) }

func (r *rest2Host) fn(ctx context.Context, _ string, _ int64, wantText bool, prevHead, prevBlob string) (*gitlist.Blame, error) {
	r.mu.Lock()
	r.calls++
	head, blob, bl, armed := r.head, r.blob, r.blame, r.armed
	r.armed = false
	r.mu.Unlock()
	if armed {
		r.started <- struct{}{}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-r.release:
		}
	}
	if prevHead == head && prevBlob == blob {
		return &gitlist.Blame{Head: head, BlobID: blob, Unchanged: true}, nil
	}
	cp := *bl
	if !wantText {
		cp.HeadText = nil
	}
	return &cp, nil
}

func rest2Repo(t *testing.T, onDisk string) string {
	t.Helper()
	dir, _ := newBlameGitRepo(t)
	v1 := "package p\n\nfunc a() {}\nfunc b() {}\n"
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other.go"), []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, nil, "add", "a.go", "other.go")
	gitBlameExec(t, dir, []string{
		"GIT_AUTHOR_NAME=Alice",
		"GIT_AUTHOR_DATE=1795176000 +0000",
		"GIT_COMMITTER_DATE=1795176000 +0000",
	}, "commit", "-q", "-m", "commit-1")
	if onDisk != "" {
		if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(onDisk), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const (
	rest2V1 = "package p\n\nfunc a() {}\nfunc b() {}\n"
	rest2H1 = "1111111111111111111111111111111111111111"
	rest2H2 = "2222222222222222222222222222222222222222"
	rest2B1 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

// TestZZBlameRest2XHostBlameRestAfterAmend: a host blame (cfg.Blame) in an
// open file tab. HEAD is amended (same blob, new author); the person moves
// the caret to another line and rests. needCheck's rest term is gated on
// w.cfg.Blame == nil, so this rest, which began after HEAD moved, is answered
// by the entry checked before it, and the older HEAD's commit is newly painted
// on the new line. The promise ("each rest is counted, and blame checked
// before the current rest is checked again before it is painted") has no host
// exemption.
func TestZZBlameRest2XHostBlameRestAfterAmend(t *testing.T) {
	dir := rest2Repo(t, "")
	host := newRest2Host(rest2H1, rest2B1, boheadBlame(rest2H1, rest2B1, "Alice", "commit-1", []uint32{1, 1, 1, 1}, rest2V1))

	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD", Layout: LayoutFile, Blame: host.fn}, "a.go")
	frameAt(now)
	if v := w.reviewTab(); v != nil {
		w.closeReview(h, w.whereIs(v), v)
		frameAt(now)
	}
	ed := w.FileEditor()
	ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	waitBlame(t, w, now, frameAt)
	if !strings.Contains(w.blame.text, "commit-1") {
		t.Fatalf("premise: blame = %q, want commit-1", w.blame.text)
	}

	// HEAD amended: same blob, new commit and author.
	host.set(rest2H2, boheadBlame(rest2H2, rest2B1, "Bob", "commit-2", []uint32{1, 1, 1, 1}, rest2V1))

	// A new rest on another line, after HEAD moved.
	ed.SelectRange(h, ed.TextView().Text.LineStart(3), ed.TextView().Text.LineStart(3))
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	c := waitBlame(t, w, now, frameAt)
	if strings.Contains(w.blame.text, "commit-1") || hasCanvasText(c, "commit-1") {
		t.Errorf("host blame: a rest after HEAD moved newly painted older HEAD commit-1 on a new line: %q", w.blame.text)
	}
	if !strings.Contains(w.blame.text, "commit-2") {
		t.Errorf("host blame: after amend and a new rest, blame = %q, want commit-2", w.blame.text)
	}
}

// TestZZBlameRest2XHostReviewReopenSkipsInFlight: host blame, a.go open in a
// file tab and shown by a live Review excerpt. A focus return starts a HEAD
// check for a.go that read HEAD before it moved (slow host). While it runs,
// HEAD is amended and the Review tab is closed and reopened (focus stays on
// the file tab). stampReviewBlame skips a.go because its check is in flight
// ("that check is fresh"), but the check is older than the open: it lands
// commit-1 stamped with the current blameOpen. Focusing the Review excerpt of
// a.go and resting then paints commit-1: the Review open was answered by a
// check that began before it.
func TestZZBlameRest2XHostReviewReopenSkipsInFlight(t *testing.T) {
	vMod := rest2V1 + "\nfunc extra() {}\n"
	dir := rest2Repo(t, vMod)
	host := newRest2Host(rest2H1, rest2B1, boheadBlame(rest2H1, rest2B1, "Alice", "commit-1", []uint32{1, 1, 1, 1}, rest2V1))
	t.Cleanup(host.unblock)

	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD", Layout: LayoutSplit, Blame: host.fn}, "a.go")
	deadline := time.Now().Add(15 * time.Second)
	for {
		frameAt(now)
		if w.rv.shown != nil && w.rv.code.src != nil && w.rv.code.src.Current().Doc != nil && !w.gitUp() && !w.Busy() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("review code view did not load")
		}
		time.Sleep(5 * time.Millisecond)
	}
	tabA := w.tabs["a.go"]
	if tabA == nil || !w.rv.code.src.Shows(tabA.doc) {
		t.Fatal("premise: a.go not shown by a live Review excerpt")
	}

	ed := w.FileEditor()
	if ed == nil {
		t.Fatal("no file editor")
	}
	ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	waitBlame(t, w, now, frameAt)
	if !strings.Contains(w.blame.text, "commit-1") {
		t.Fatalf("premise: file-tab blame = %q, want commit-1", w.blame.text)
	}

	// A focus return (chgLook) starts a HEAD check that reads HEAD (still
	// commit-1) and then stalls.
	host.arm()
	w.Event(h, port.FocusEvent{Focused: false})
	w.Event(h, port.FocusEvent{Focused: true})
	frameAt(now)
	select {
	case <-host.started:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: no host HEAD check started after focus return")
	}
	if !w.blame.running || w.blame.runPath != "a.go" || w.blame.runDiff {
		t.Fatalf("premise: no HEAD check in flight for a.go (running=%v path=%q diff=%v)", w.blame.running, w.blame.runPath, w.blame.runDiff)
	}

	// HEAD moves; then the Review tab closes and opens again, focus on the file tab.
	host.set(rest2H2, boheadBlame(rest2H2, rest2B1, "Bob", "commit-2", []uint32{1, 1, 1, 1}, rest2V1))
	if v := w.reviewTab(); v != nil {
		w.closeReview(h, w.whereIs(v), v)
		frameAt(now)
	}
	w.reviewTabOpen()
	frameAt(now)
	if !w.blame.running || w.blame.runPath != "a.go" {
		t.Fatalf("premise: the old HEAD check is no longer in flight after the Review reopen")
	}

	host.unblock()
	waitBlame(t, w, now, frameAt)

	// Focus the Review excerpt of a.go and rest there.
	w.Run(h, CmdReviewPane)
	frameAt(now)
	snap := w.rv.code.src.Current()
	var id view.ItemID
	for i := range snap.Len() {
		if it := snap.Item(i); it.Text != nil && it.Text.Path == "a.go" {
			id = it.ID
			break
		}
	}
	if id == 0 {
		t.Fatal("premise: no live excerpt for a.go after reopen")
	}
	w.rv.code.list.FocusItem(paneHost{h}, id)
	frameAt(now)
	_, revEd := w.rv.code.list.Focused()
	if revEd == nil {
		t.Fatal("premise: review excerpt editor not focused")
	}
	txt := tabA.doc.Buf.Snapshot().Text()
	revEd.SelectRange(h, txt.LineStart(3), txt.LineStart(3))
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	c := waitBlame(t, w, now, frameAt)
	if strings.Contains(w.blame.text, "commit-1") || hasCanvasText(c, "commit-1") {
		t.Errorf("Review reopened after HEAD moved, its excerpt painted older HEAD commit-1 (an in-flight check older than the open answered it): %q", w.blame.text)
	}
	if !strings.Contains(w.blame.text, "commit-2") {
		t.Errorf("Review reopened after HEAD moved: excerpt blame = %q, want commit-2", w.blame.text)
	}
}
