package ui

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Send answers no question (front's ruling): a modified tab whose file the
// person is asked about (deleted, or replaced with non-text content) is not
// saved, the strip names it and why, the batch still goes, and a comment in
// that file is not sent (the seal reads the disk, R84).

type sendNC struct {
	l    *Loop
	s    *surface
	p    *g84Port
	root string
}

func newSendNC(t *testing.T) *sendNC {
	t.Helper()
	return newSendNCWith(t, nil)
}

// newSendNCWith is newSendNC whose port is wrap(the g84Port), nil: as is.
func newSendNCWith(t *testing.T, wrap func(*g84Port) agentport.Port) *sendNC {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"a.txt": "alpha\nbeta\n", "b.txt": "one\ntwo\n", "c.txt": "three\nfour\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p := &g84Port{root: root}
	var ap agentport.Port = p
	if wrap != nil {
		ap = wrap(p)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a.txt", Font: testFont(), Port: ap, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	l.W.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	return &sendNC{l: l, s: s, p: p, root: root}
}

// edit opens name and types "mine " at its start, unsaved.
func (x *sendNC) edit(t *testing.T, name string) *view.Document {
	t.Helper()
	if err := x.l.W.Open(x.s.h, name, nil); err != nil {
		t.Fatal(err)
	}
	x.s.settle()
	d := x.l.W.DocumentOf(name)
	hyd2EditBuf(t, d.Buf, 0, 0, "mine ")
	x.s.settle()
	if !d.Modified() {
		t.Fatalf("premise: %s not modified", name)
	}
	return d
}

// comment adds a draft on the first occurrence of quote in name's tab.
func (x *sendNC) comment(t *testing.T, name, quote, body string) comments.ID {
	t.Helper()
	d := x.l.W.DocumentOf(name)
	snap := d.Buf.Snapshot()
	at := strings.Index(snap.Text().String(), quote)
	if at < 0 {
		t.Fatalf("premise: %q not in %s", quote, name)
	}
	v, err := x.l.Book.Add(name, comments.Selection{Rev: uint64(snap.Rev()), Start: at, End: at + len(quote)}, body, comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	return v.ID
}

// asked waits until d's question stands, with the reason want.
func (x *sendNC) asked(t *testing.T, d *view.Document, want string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !d.DiskConflict(); {
		if time.Now().After(end) {
			t.Fatalf("premise: %s never asked about", d.Path)
		}
		x.s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	x.s.settle()
	if _, why := d.Status(); why != want {
		t.Fatalf("premise: %s's question is %q, want %q", d.Path, why, want)
	}
}

func (x *sendNC) gone(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(x.root, name)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is on disk again (stat err %v): the send recreated it; strip %q", name, err, x.l.W.Message())
	}
}

func (x *sendNC) drafted(id comments.ID) bool {
	return slices.ContainsFunc(x.l.Book.Draft(), func(d comments.DraftItem) bool { return d.ID == id })
}

// Attack cases 1 and 2: the comment in the deleted file is not sent and says
// why; the comment in a.txt goes unchanged; b.txt stays deleted and asked.
func TestSendNoConflictCommentInDeletedFile(t *testing.T) {
	x := newSendNC(t)
	bd := x.edit(t, "b.txt")
	x.comment(t, "a.txt", "alpha", "on a")
	inB := x.comment(t, "b.txt", "two", "on b")
	if err := os.Remove(filepath.Join(x.root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	x.asked(t, bd, "deleted")

	x.l.W.Run(x.s.h, CmdSend)
	x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
	x.s.settle()

	x.gone(t, "b.txt")
	if !bd.DiskConflict() || !bd.Modified() {
		t.Errorf("b.txt's question or text went: asked %v, modified %v", bd.DiskConflict(), bd.Modified())
	}
	msg := x.l.W.Message()
	for _, want := range []string{"not sent, file deleted", "b.txt:2", "b.txt not saved: deleted on disk", "sent batch 1 (1 comment(s))"} {
		if !strings.Contains(msg, want) {
			t.Errorf("strip %q lacks %q", msg, want)
		}
	}
	pr := x.p.prompts()[0]
	if len(pr.Items) != 1 {
		t.Fatalf("the agent got %d items, want 1 (a.txt's): %+v", len(pr.Items), pr.Items)
	}
	it := pr.Items[0]
	if it.Path != "a.txt" || it.Body != "on a" || it.Anchor.Quote != "alpha" || it.Anchor.Lines.First != 1 || it.Status != comments.Current {
		t.Errorf("a.txt's comment changed on the way: %+v", it)
	}
	if strings.Contains(pr.Text, "b.txt") || strings.Contains(pr.Compact, "b.txt") {
		t.Errorf("the agent was told of b.txt: %q", pr.Text)
	}
	for _, f := range pr.Files {
		if strings.Contains(f.Path, "b.txt") {
			t.Errorf("the agent was handed b.txt: %+v", pr.Files)
		}
	}
	if !x.drafted(inB) {
		t.Error("the comment on b.txt is not kept as a draft")
	}
}

// Attack cases 3, 4 and 5: two refused files, no comments in them, one of
// them replaced with non-text content: both named, the batch goes.
func TestSendNoConflictTwoFilesNamed(t *testing.T) {
	x := newSendNC(t)
	bd := x.edit(t, "b.txt")
	cd := x.edit(t, "c.txt")
	x.comment(t, "a.txt", "beta", "on a")
	if err := os.Remove(filepath.Join(x.root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	bin := []byte("\x00\x01\x02\xff\xfe binary\x00")
	if err := os.WriteFile(filepath.Join(x.root, "c.txt"), bin, 0o644); err != nil {
		t.Fatal(err)
	}
	x.asked(t, bd, "deleted")
	x.asked(t, cd, "replaced with non-text content")

	x.l.W.Run(x.s.h, CmdSend)
	x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
	x.s.settle()

	x.gone(t, "b.txt")
	if got, err := os.ReadFile(filepath.Join(x.root, "c.txt")); err != nil || string(got) != string(bin) {
		t.Errorf("c.txt was written over the agent's content: %q, %v", got, err)
	}
	msg := x.l.W.Message()
	for _, want := range []string{"b.txt not saved: deleted on disk", "c.txt not saved: replaced with non-text content", "sent batch 1 (1 comment(s)) to the terminal"} {
		if !strings.Contains(msg, want) {
			t.Errorf("strip %q lacks %q", msg, want)
		}
	}
	if strings.Contains(msg, notSentHead) {
		t.Errorf("strip %q says a comment was not sent", msg)
	}
	if it := x.p.prompts()[0].Items; len(it) != 1 || it[0].Path != "a.txt" || it[0].Anchor.Quote != "beta" || it[0].Anchor.Lines.First != 2 {
		t.Errorf("the agent got %+v, want a.txt's comment on line 2", it)
	}
}

// Attack case 8: every draft is in the refused file: nothing goes, the
// strip says why and names the file.
func TestSendNoConflictEveryDraftRefused(t *testing.T) {
	x := newSendNC(t)
	bd := x.edit(t, "b.txt")
	inB := x.comment(t, "b.txt", "one", "on b")
	if err := os.Remove(filepath.Join(x.root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	x.asked(t, bd, "deleted")

	x.l.W.Run(x.s.h, CmdSend)
	x.s.settle()

	x.gone(t, "b.txt")
	msg := x.l.W.Message()
	for _, want := range []string{"not sent, file deleted", "b.txt:1", "b.txt not saved: deleted on disk"} {
		if !strings.Contains(msg, want) {
			t.Errorf("strip %q lacks %q", msg, want)
		}
	}
	if n := len(x.p.prompts()); n != 0 {
		t.Errorf("the agent got %d prompts, want none", n)
	}
	if !x.drafted(inB) {
		t.Error("the comment on b.txt is not kept as a draft")
	}
}

// Attack case 6: the person answers (cmd-S) between pressing send and the
// seal: the file is theirs, not named as not saved, and its comment goes
// with the text and lines they saved.
func TestSendNoConflictAnsweredBeforeSeal(t *testing.T) {
	x := newSendNC(t)
	bd := x.edit(t, "b.txt")
	x.comment(t, "b.txt", "two", "on b")
	if err := os.Remove(filepath.Join(x.root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	x.asked(t, bd, "deleted")

	x.l.W.Run(x.s.h, CmdSend)
	if !x.l.W.sendPending || !bd.DiskConflict() {
		t.Fatalf("premise: the seal ran already (pending %v), or b.txt is not asked (%v)", x.l.W.sendPending, bd.DiskConflict())
	}
	if !bd.Save(false) { // the person's cmd-S: the answer "mine"
		t.Fatal("premise: cmd-S did not start")
	}
	x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
	x.s.settle()

	if got, err := os.ReadFile(filepath.Join(x.root, "b.txt")); err != nil || string(got) != "mine one\ntwo\n" {
		t.Fatalf("premise: the person's save: %q, %v", got, err)
	}
	if msg := x.l.W.Message(); strings.Contains(msg, "not saved") || strings.Contains(msg, notSentHead) {
		t.Errorf("strip %q, after the person saved b.txt", msg)
	}
	if it := x.p.prompts()[0].Items; len(it) != 1 || it[0].Path != "b.txt" || it[0].Anchor.Quote != "two" || it[0].Anchor.Lines.First != 2 || it[0].Status != comments.Current {
		t.Errorf("the agent got %+v, want b.txt's comment on line 2", it)
	}
}

// Attack case 9: nothing modified, nothing asked: the strip is as before.
func TestSendNoConflictNothingModified(t *testing.T) {
	x := newSendNC(t)
	x.comment(t, "a.txt", "alpha", "on a")
	x.l.W.Run(x.s.h, CmdSend)
	x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
	x.s.settle()
	if msg, want := x.l.W.Message(), "Sent batch 1 (1 comment(s)) to the terminal"; msg != want {
		t.Errorf("strip %q, want %q", msg, want)
	}
}
