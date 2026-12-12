package ui

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type hookReadStore struct {
	filestore.Store
	onRead func(path string)
}

func (s *hookReadStore) Read(ctx context.Context, path string) ([]byte, filestore.Identity, error) {
	if s.onRead != nil {
		s.onRead(path)
	}
	return s.Store.Read(ctx, path)
}

// Attack 3 + Attack 1: release detaches from Book before deleting w.names, and
// install writes w.names before attaching to Book. While w.names[path] != nil
// and Book is detached (v.Status == Unchecked), an empty-line point comment
// (QuoteLen == 0) bypasses both the Unchecked-Saved branch and `case d == nil`,
// runs SnapshotAt(0) with v.Now == {0, 0}, checks an empty prefix `want == ""`,
// and returns (true, false) leaving Status == Unchecked even when the file on
// disk was edited.
func TestZZHydSendraceNamedDetachedEmptyLineComment(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	fpath := filepath.Join(root, "f.txt")
	if err := os.WriteFile(fpath, []byte("one\n\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &g84Port{root: root, busy: true}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "f.txt", Font: testFont(), Port: p, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	l.W.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()

	doc := l.W.DocumentOf("f.txt")
	snap := doc.Buf.Snapshot()
	// Offset 4 is the empty line 2 in "one\n\nthree\n".
	if _, err := l.Book.Add("f.txt", comments.Selection{
		Rev: uint64(snap.Rev()), Start: 4, End: 4, Line: true,
	}, "empty line comment", comments.Human); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Book.Seal(comments.SealOptions{}); err != nil {
		t.Fatal(err)
	}
	id := l.Book.Batches()[0].ID

	// Simulate the window in release() (after Book.Detach, before delete(w.names))
	// or install() (after w.names[name]=doc, before Book.Attach).
	if err := l.Book.Detach("f.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fpath, []byte("one\nchanged\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now, err := l.Book.BatchNow(id)
	if err != nil {
		t.Fatal(err)
	}
	got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
	if got.Status != comments.ChangedSince {
		t.Fatalf("empty-line comment on changed file while named-but-detached: status=%q (since=%+v), want %q",
			got.Status, got.Since, comments.ChangedSince)
	}
}

// Attack 2: attach/detach churn faster than 4 re-reads on an untouched file
// makes stands() ping-pong Current <-> Unchecked until try == atSendTries-1,
// delivering the untouched file's comment as status="changed-since" with
// changed_while_waiting="true".
func TestZZHydSendraceAttachDetachChurnUntouched(t *testing.T) {
	l, s, p, _ := g84Loop(t, "")
	p.busy = true
	d := s.driver()
	if err := d.GoTo("target new"); err != nil {
		t.Fatal(err)
	}
	l.W.Run(s.h, CmdComment)
	d.Type("the words")
	d.Press("ctrl-alt-enter")
	s.until("held", func() bool {
		bs := l.Book.Batches()
		return len(bs) == 1 && bs[0].Delivery == comments.Held
	})
	id := l.Book.Batches()[0].ID
	buf := l.W.DocumentOf("f.txt").Buf
	now, err := l.Book.BatchNow(id)
	if err != nil {
		t.Fatal(err)
	}

	var reads atomic.Int32
	origStore := l.W.cfg.Store
	l.W.cfg.Store = &hookReadStore{
		Store: origStore,
		onRead: func(string) {
			n := reads.Add(1)
			if n%2 == 1 {
				_ = l.Book.Detach("f.txt")
			} else {
				_, _ = l.Book.Attach("f.txt", buf)
			}
		},
	}
	got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
	if got.Status != comments.Current || got.Since != nil {
		t.Fatalf("untouched file under attach/detach churn sent as status=%q (since=%+v), want current",
			got.Status, got.Since)
	}
}
