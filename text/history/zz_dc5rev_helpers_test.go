package history

import (
	"strings"
	"sync"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// dc5rApply applies edits (positions in the text at tx.Base) without
// testing.T, so it can run inside a buffer subscriber or a goroutine.
func dc5rApply(b *buffer.Buffer, tx buffer.Tx, edits ...change.Replace) (buffer.Result, error) {
	s, err := b.SnapshotAt(tx.Base)
	if err != nil {
		return buffer.Result{}, err
	}
	tx.Changes, err = change.New(s.Text().Len(), edits...)
	if err != nil {
		return buffer.Result{}, err
	}
	return b.Apply(tx)
}

// dc5rJoinAfterUndo subscribes (after h, so h has recorded the undo first)
// a subscriber that, the first time it sees an undo entry h submitted,
// has the agent make one more edit in turn: "THREE " before "beta". That
// edit is committed at once, right after the undo's entry, and recorded by
// h before revert's Apply returns, while the turn's group is still live:
// an edit that joins the turn while the undo is in flight. extra, if not
// nil, runs right after it (still inside the subscriber).
func dc5rJoinAfterUndo(b *buffer.Buffer, h *History, turn buffer.TurnID, extra func(after buffer.Rev) error) (fired func() bool, errs func() []error) {
	var mu sync.Mutex
	var did bool
	var es []error
	cancel := b.Subscribe(func(ev buffer.Event) {
		n, ok := ev.Entry.Note.(*note)
		if !ok || n.h != h {
			return
		}
		mu.Lock()
		if did {
			mu.Unlock()
			return
		}
		did = true
		mu.Unlock()
		at := ev.Entry.Rev
		s, _ := b.SnapshotAt(at)
		idx := strings.Index(s.Text().String(), "beta")
		res, err := dc5rApply(b, buffer.Tx{Actor: agent, Base: at, Turn: turn}, ins(idx, "THREE "))
		if err == nil && extra != nil {
			err = extra(res.Rev)
		}
		if err != nil {
			mu.Lock()
			es = append(es, err)
			mu.Unlock()
		}
	})
	_ = cancel // lives as long as the buffer
	return func() bool { mu.Lock(); defer mu.Unlock(); return did },
		func() []error { mu.Lock(); defer mu.Unlock(); return es }
}
