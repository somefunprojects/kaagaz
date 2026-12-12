package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// revred1Port wraps g84Port and optionally blanks the active session ID so
// agentport.Active succeeds while outbox.Send fails with ErrNoSession.
type revred1Port struct {
	*g84Port
	blankID bool
}

func (p *revred1Port) Sessions(ctx context.Context) ([]agentport.SessionInfo, error) {
	ss, err := p.g84Port.Sessions(ctx)
	if err != nil || !p.blankID {
		return ss, err
	}
	for i := range ss {
		ss[i].ID = ""
	}
	return ss, nil
}

func revred1Open(t *testing.T, base, now map[string]string, openFile string, blankID bool) (string, *Loop, *surface, *g84Port) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	uiMBGit(t, dir, "init", "-q", "-b", "main", root)
	for p, text := range base {
		uiMBWrite(t, root, p, text)
	}
	uiMBGit(t, root, "add", "-A")
	uiMBGit(t, root, "commit", "-q", "-m", "start")
	uiMBGit(t, root, "checkout", "-q", "-b", "feat")
	for p, text := range now {
		if text == "" {
			if err := os.Remove(filepath.Join(root, filepath.FromSlash(p))); err != nil {
				t.Fatal(err)
			}
		} else {
			uiMBWrite(t, root, p, text)
		}
	}
	gp := &g84Port{root: root}
	var ap agentport.Port = gp
	if blankID {
		ap = &revred1Port{g84Port: gp, blankID: true}
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: openFile, Font: testFont(), Port: ap, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	l.W.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	if !l.W.reviewShown() || l.W.rv.shown == nil {
		t.Fatalf("premise: review not shown (shown=%v, doc=%v)", l.W.reviewShown(), l.W.rv.shown)
	}
	return root, l, s, gp
}

// SERIOUS: takeTreeLook only spares strip notes starting with "not sent"
// (notSentHead). When CmdSend sends a comment on a.txt while refusing to save
// another dirty tab b.txt that has a disk conflict (deleted/changed by an
// agent), seal() warns "<file> not saved: <why> · sent batch ...". That exact
// agent write/delete is caught by the shown pane's tree look, whose strip line
// "<path> changed since the review loaded" immediately replaces the "not saved"
// warning — even when b.txt is not the active tab so the strip is the only
// notice on screen.
func TestZZRevRed1F2iiNotSavedWarningOverwrittenByLook(t *testing.T) {
	root, l, s, gp := revred1Open(t,
		map[string]string{"a.txt": "alpha\nbeta\n", "b.txt": "one\ntwo\n"},
		map[string]string{"a.txt": "alpha\nBETA\n", "b.txt": "one\nTWO\n"},
		"a.txt", false,
	)
	w := l.W

	// Hold periodic restat checks so the disk delete doesn't mark rv.moved
	// before CmdSend runs; we let a look land right after seal() sets the note.
	hold := make(chan struct{})
	prevRS := reviewRestat
	reviewRestat = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		select {
		case <-hold:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return prevRS(ctx, cs)
	}
	t.Cleanup(func() {
		select {
		case <-hold:
		default:
			close(hold)
		}
		reviewRestat = prevRS
	})

	// Edit b.txt (unsaved), then return to a.txt so b.txt is a background tab.
	if err := w.Open(s.h, "b.txt", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	bd := w.DocumentOf("b.txt")
	hyd2EditBuf(t, bd.Buf, 0, 0, "mine ")
	s.settle()
	if err := w.Open(s.h, "a.txt", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()

	// Add a draft comment on a.txt.
	ad := w.DocumentOf("a.txt")
	snap := ad.Buf.Snapshot()
	at := strings.Index(snap.Text().String(), "BETA")
	if at < 0 {
		t.Fatal("premise: BETA not in a.txt")
	}
	if _, err := l.Book.Add("a.txt", comments.Selection{Rev: uint64(snap.Rev()), Start: at, End: at + len("BETA")}, "check this", comments.Human); err != nil {
		t.Fatal(err)
	}

	// Agent deletes b.txt on disk; wait for b.txt's tab to see the conflict.
	if err := os.Remove(filepath.Join(root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); !bd.DiskConflict(); {
		if time.Now().After(end) {
			t.Fatal("premise: b.txt never entered disk conflict")
		}
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if w.rv.moved != "" {
		t.Fatalf("premise: rv.moved already set before send: %q", w.rv.moved)
	}

	// Send: a.txt's comment goes; b.txt is not saved and named in the strip.
	w.Run(s.h, CmdSend)
	s.until("send hand-over", func() bool { return len(gp.prompts()) == 1 })
	s.frame()
	if got := w.Message(); !strings.Contains(got, "b.txt not saved: deleted on disk") {
		t.Fatalf("premise: expected not-saved strip note, got %q", got)
	}

	// Now let the tree look catch b.txt's deletion while the note is still up (< 6 s).
	close(hold)
	w.lookAtTree()
	s.until("look marks moved", func() bool { return w.rv.moved != "" && !w.LookingAtTree() })
	s.frame()

	if got := w.Message(); !strings.Contains(got, "b.txt not saved: deleted on disk") {
		t.Fatalf("tree look replaced send's not-saved warning: got %q", got)
	}
}

// SERIOUS: When outbox.Send fails during seal(), seal() says
// "Batch N could not be sent: <err>". Because that refusal does not start with
// "not sent" (notSentHead), a tree look landing while the note is up replaces
// it with "<path> changed since the review loaded", hiding that the batch was
// not sent.
func TestZZRevRed1F2iiBatchCouldNotBeSentOverwrittenByLook(t *testing.T) {
	root, l, s, _ := revred1Open(t,
		map[string]string{"a.txt": "alpha\nbeta\n", "b.txt": "one\ntwo\n"},
		map[string]string{"a.txt": "alpha\nBETA\n", "b.txt": "one\nTWO\n"},
		"a.txt", true,
	)
	w := l.W

	ad := w.DocumentOf("a.txt")
	snap := ad.Buf.Snapshot()
	at := strings.Index(snap.Text().String(), "BETA")
	if at < 0 {
		t.Fatal("premise: BETA not in a.txt")
	}
	if _, err := l.Book.Add("a.txt", comments.Selection{Rev: uint64(snap.Rev()), Start: at, End: at + len("BETA")}, "check this", comments.Human); err != nil {
		t.Fatal(err)
	}

	w.Run(s.h, CmdSend)
	s.until("send failure note", func() bool { return strings.Contains(w.Message(), "could not be sent") })
	s.frame()

	// Agent edits b.txt on disk and the tree look lands while the refusal is up.
	uiMBWrite(t, root, "b.txt", "one\nTWO\nthree\n")
	w.lookAtTree()
	s.until("look marks moved", func() bool { return w.rv.moved != "" && !w.LookingAtTree() })
	s.frame()

	if got := w.Message(); !strings.Contains(got, "could not be sent") {
		t.Fatalf("tree look replaced failed-send note: got %q", got)
	}
}

// MINOR: Matching the strip note by strings.HasPrefix(w.msg, "not sent")
// false-positives on non-send notes that begin with a filename starting with
// "not sent" (e.g. "not sent.txt is deleted"), suppressing the look's
// "<path> changed since the review loaded" strip line for another file's change.
func TestZZRevRed1F2iiFilenameNotSentSuppressesChangedSince(t *testing.T) {
	root, l, s, _ := revred1Open(t,
		map[string]string{"not sent.txt": "draft\n", "d.txt": "d1\nd2\n", "n.txt": "ok\n"},
		map[string]string{"not sent.txt": "", "d.txt": "d1\nD2\n"},
		"n.txt", false,
	)
	w := l.W

	var delItem *reviewdoc.Item
	for _, it := range w.rv.shown.Items {
		if it.OldPath == "not sent.txt" || it.Header.Title == "not sent.txt" {
			delItem = it
			break
		}
	}
	if delItem == nil {
		t.Fatalf("premise: deleted item for 'not sent.txt' not found in review")
	}

	// Opening the deleted item from the review sets the non-send note
	// "not sent.txt is deleted".
	w.openReviewItemAt(s.h, delItem, 0, reviewPartTarget{}, false, false)
	s.frame()
	if got := w.Message(); got != "not sent.txt is deleted" {
		t.Fatalf("premise: expected %q, got %q", "not sent.txt is deleted", got)
	}

	// Another file changes on disk and the tree look lands while the note is up.
	uiMBWrite(t, root, "d.txt", "d1\nD2\nD3\n")
	w.lookAtTree()
	s.until("look marks moved", func() bool { return w.rv.moved != "" && !w.LookingAtTree() })
	s.frame()

	if got := w.Message(); !strings.Contains(got, "d.txt changed since the review loaded") {
		t.Fatalf("non-send note for file 'not sent.txt' suppressed changed-since strip line: got %q", got)
	}
}
