// Promise broken (review 1 of ui): "A panic does not take the text down" (DECISIONS 8, R19):
// the guard covers only the UI goroutine; a panic in the review loader goroutine (ui's own)
// or in the outbox worker that ui starts kills the process with the unsaved text.
// Repro: a mark store (or agent Port) that panics; type, wait one reload; the process exits 2.
package ui

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/demoagent"
)

type zzSessionsPanicPort struct {
	agentport.Port
	armed *bool
}

func (p zzSessionsPanicPort) Sessions(ctx context.Context) ([]agentport.SessionInfo, error) {
	if *p.armed {
		panic("zz: sessions bug")
	}
	return p.Port.Sessions(ctx)
}

// Checked: a panic on the UI goroutine in the middle of a send leaves no half
// state: no batch sealed, drafts still drafts, the next send works.
func TestZZReview1PanicMidSendLeavesNoHalfState(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, ScratchFiles("")); err != nil {
		t.Fatal(err)
	}
	root, _ = comments.Canonical(root)
	base, _ := changeset.Head(context.Background(), root)
	book, err := comments.OpenWorkspace(root, comments.PerUser{Dir: filepath.Join(dir, "c")}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	agent := demoagent.New(root)
	agent.Batch = book.Batch
	armed := false
	w, err := New(Config{Root: root, Base: base, Font: testFont(), Book: book,
		Marks: reviewdoc.NewFileStore(filepath.Join(dir, "marks.json")),
		Port:  zzSessionsPanicPort{agent.Port(), &armed}}, Sample)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := newSurface(t, w)
	s.settle()
	d := s.driver()
	d.GoTo("func Dist")
	d.Chord('K', 0)
	d.Type("say the unit")
	d.Key(port.KeyEnter, 0)
	armed = true
	d.Press("ctrl-alt-enter")
	s.settle()
	if n, _ := w.Panics(); n != 1 {
		t.Fatalf("%d panics caught, want 1", n)
	}
	if sm := w.Summary(); sm.Drafts != 1 || sm.Batches != 0 {
		t.Fatalf("after a panic mid-send: %+v", sm)
	}
	armed = false
	d.Press("ctrl-alt-enter")
	s.settle()
	if sm := w.Summary(); sm.Drafts != 0 || sm.Batches != 1 {
		t.Fatalf("the send after the panic: %+v (%q)", sm, w.Message())
	}
}
