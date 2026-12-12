package ui

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// Finding 1 (review rv/fable-save-merge, R39/R40(a)): sending comments
// answers a question the person was never asked to answer.
//
// The person has unsaved edits in b.txt. An agent deletes b.txt (a rename, a
// git mv). The editor asks, as it should: "deleted: cmd-S writes your text,
// cmd-alt-R loads the file". The person does not answer; they comment on
// a.txt and send. Workspace.send saves every modified tab with the plain
// Save, which is the answer "mine" to whatever question stands: b.txt is
// written back to disk, its tab says saved, and nothing says the agent's
// delete was undone. Save all and the close prompt refuse such a file
// (SaveNoConflict: "never overwrites or recreates a conflicted file"); send
// does not.
func TestZZFabSaveMerge1SendRecreatesFileTheAgentDeleted(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(root, "a.txt"), filepath.Join(root, "b.txt")
	for p, text := range map[string]string{a: "alpha\nbeta\n", b: "one\ntwo\n"} {
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "b.txt", Font: testFont(), Port: &g84Port{root: root}, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	l.W.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()

	// the person types in b.txt and does not save
	bd := l.W.DocumentOf("b.txt")
	hyd2EditBuf(t, bd.Buf, 0, 0, "mine ")
	s.settle()

	// and comments on a.txt
	if err := l.W.Open(s.h, "a.txt", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	ad := l.W.DocumentOf("a.txt")
	if _, err := l.Book.Add("a.txt", comments.Selection{Rev: uint64(ad.Buf.Snapshot().Rev()), Start: 0, End: 5}, "the words", comments.Human); err != nil {
		t.Fatal(err)
	}

	// the agent deletes b.txt; the editor asks about it
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); !bd.DiskConflict(); {
		if time.Now().After(end) {
			t.Fatal("premise: the delete was never asked about")
		}
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	s.settle()
	if _, why := bd.Status(); why != "deleted" {
		t.Fatalf("premise: the question is %q, want deleted", why)
	}

	// the person sends the comment on a.txt; no cmd-S on b.txt
	l.W.Run(s.h, CmdSend)
	s.settle()

	if _, err := os.Stat(b); !errors.Is(err, fs.ErrNotExist) {
		st, why := bd.Status()
		t.Errorf("send wrote b.txt back over the agent's delete, unasked (stat err %v); its tab: state %d %q, still asked %v; the strip: %q",
			err, st, why, bd.DiskConflict(), l.W.Message())
	}
}
