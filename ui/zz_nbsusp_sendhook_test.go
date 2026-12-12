package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

// Suspicion 3: a comment already Changed (its lines no longer read as
// quoted) waits in a held batch. The outbox reads the batch (BatchNow),
// capturing NowText; the agent edits the same line again before the hook
// (AtSend) runs. R84's hook re-reads the file at send: what goes to the
// harness must not say the lines now read text they no longer read.
func TestZZNbSuspAtSendChangedItemStaleNowText(t *testing.T) {
	l, s, p, root := g84Loop(t, "")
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
	agent := func(line string) {
		t.Helper()
		text := strings.Replace(g84LoopNew, "target new", line, 1)
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		l.W.checkDisk()
		s.until("the agent's edit "+line, func() bool {
			return strings.Contains(l.W.DocumentOf("f.txt").Buf.Snapshot().Text().String(), line+"\n")
		})
		s.settle()
	}
	agent("target nEw")
	id := l.Book.Batches()[0].ID
	now, err := l.Book.BatchNow(id) // the outbox's read
	if err != nil {
		t.Fatal(err)
	}
	if it := now.Items[0]; it.Status != comments.Changed || !strings.Contains(it.NowText, "target nEw") {
		t.Fatalf("premise: not Changed with the newer text: %+v", it)
	}
	agent("target NEw") // between the read and the hook
	got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
	if got.Status == comments.Changed && !strings.Contains(got.NowText, "target NEw") {
		t.Errorf("sent as Changed, now reading %q; the file reads \"target NEw\" there", got.NowText)
	}
}
