package ui

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

// The outbox reads a held batch (BatchNow) while the file is not attached,
// then the document is attached (a reopen, a session restored) before the
// hook (AtSend) runs. Nothing touched the file: it goes as current, not as
// changed since (the flake of G84 "open, untouched" and ev12 multibuffer).
func TestG84AtSendAttachedBetweenReadAndHook(t *testing.T) {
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
	if err := l.Book.Detach("f.txt"); err != nil {
		t.Fatal(err)
	}
	now, err := l.Book.BatchNow(id) // the outbox's read, not attached
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Book.Attach("f.txt", buf); err != nil {
		t.Fatal(err)
	}
	if it := now.Items[0]; it.Status != comments.Unchecked || it.Since == nil {
		t.Fatalf("premise: read while detached should be unchecked with a sealed place: %+v", it)
	}
	got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
	if got.Status != comments.Current || got.Since != nil {
		t.Errorf("untouched file sent as %q (since %+v), want current", got.Status, got.Since)
	}
}
