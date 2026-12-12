package ui

import (
	"context"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
)

// uncertainPort answers its first Send with ErrUncertain (delivery unknown),
// then hands over as g84Port does.
type uncertainPort struct {
	*g84Port
	mu     sync.Mutex
	failed bool
}

func (p *uncertainPort) Send(ctx context.Context, id agentport.SessionID, pr agentport.Prompt) (agentport.Acceptance, error) {
	p.mu.Lock()
	first := !p.failed
	p.failed = true
	p.mu.Unlock()
	if first {
		return agentport.Acceptance{}, agentport.ErrUncertain
	}
	return p.g84Port.Send(ctx, id, pr)
}

// A tab opened on bytes that are not text, its batch uncertain, the tab
// closed, the batch retried: the file never changed, so its comment does
// not reach the agent as changed since (AtSend reads it with no tab).
func TestSendNoConflictRetriedUncertainNonTextTabClosed(t *testing.T) {
	x := newSendNCWith(t, func(p *g84Port) agentport.Port { return &uncertainPort{g84Port: p} })
	sendnc2Write(t, x, "bad.txt", []byte("alpha \xff\xfe\nbeta\n"))
	sendnc2Open(t, x, "bad.txt")
	if !x.l.W.DocumentOf("bad.txt").Buf.Snapshot().BadBytes() {
		t.Fatal("premise: bad.txt not read from bytes that are not text")
	}
	x.comment(t, "bad.txt", "beta", "on it")
	x.l.W.Run(x.s.h, CmdSend)
	x.s.until("uncertain", func() bool {
		bs := x.l.Book.Batches()
		return len(bs) == 1 && bs[0].Delivery == comments.Uncertain
	})
	x.s.settle()
	if err := x.l.W.closeTabNow(x.s.h, x.l.W.tabs["bad.txt"], true); err != nil {
		t.Fatal(err)
	}
	x.s.settle()
	x.l.W.retryUncertain()
	x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
	x.s.settle()
	if it := x.p.prompts()[0].Items; len(it) != 1 || it[0].Status == comments.ChangedSince {
		t.Errorf("bad.txt, untouched on disk, went as %+v: the agent is told it changed", it)
	}
}
