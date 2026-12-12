package history

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/yield"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

func dc5r5Apply(b *buffer.Buffer, tx buffer.Tx, edits ...change.Replace) error {
	s := b.Snapshot()
	cs, err := change.New(s.Text().Len(), edits...)
	if err != nil {
		return err
	}
	tx.Base, tx.Changes = s.Rev(), cs
	_, err = b.Apply(tx)
	return err
}

func dc5r5UndoUntilNothing(b *buffer.Buffer, limit int, undo func() (buffer.Result, error)) (string, error) {
	for range limit {
		if _, err := undo(); errors.Is(err, ErrNothing) {
			return b.Snapshot().Text().String(), nil
		} else if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("undo did not reach ErrNothing in %d presses; text %q", limit, b.Snapshot().Text().String())
}

// TestDC5R5EmptyGroupRetireStrandsConcurrentJoin (BIG, Q1):
// A turn's group g is net-empty (inserts "a", then deletes "a"). revert(g)
// submits an empty HeadOnly Tx. Buffer.Apply sees head.rev == tx.Base and
// p.cs.IsEmpty(), unlocks b.mu, and returns {Applied: empty, Stale: false}
// without committing an entry or running h.onApply, so h.turns[turn] still
// points to g. If the agent commits a new edit ("LIVE ") in the same turn
// between Apply's b.mu.Unlock() and revert's h.mu.Lock(); h.retire(g),
// onApply appends "LIVE " to g.Entries and revert immediately retires g
// without checking whether g grew, stranding "LIVE " with no group to undo it.
func TestDC5R5EmptyGroupRetireStrandsConcurrentJoin(t *testing.T) {
	const initial = "alpha\nbeta\n"
	const maxTrials = 2000

	for trial := range maxTrials {
		b, h, _ := setup(initial)
		turn := b.BeginTurn(agent)
		editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(0, "a"))
		editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, del(0, 1))

		s := b.Snapshot()
		cs, err := change.New(s.Text().Len(), ins(0, "LIVE "))
		if err != nil {
			h.Close()
			t.Fatal(err)
		}
		joinTx := buffer.Tx{Actor: agent, Base: s.Rev(), Turn: turn, Changes: cs}

		// Park the agent's Apply right before b.mu.Lock (at its 3rd buffer.head:
		// cur, SnapshotAt, head), then start UndoTurn and release the agent as
		// revert's Apply reaches its own b.mu.Lock (4th buffer.head: inverse,
		// cur, SnapshotAt, head). When revert wins b.mu first, it hits
		// p.cs.IsEmpty(), unlocks b.mu, and hands b.mu to the waiting agent
		// before revert locks h.mu to call retire(g).
		agentReady := make(chan struct{})
		releaseAgent := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseAgent) }) }
		var agentHeads, undoHeads atomic.Int32
		var inAgent atomic.Bool
		var wg sync.WaitGroup
		var joinErr atomic.Pointer[error]

		restore := yield.Set(t, func(point string) {
			if point != "buffer.head" {
				return
			}
			if inAgent.Load() {
				if agentHeads.Add(1) == 3 {
					inAgent.Store(false)
					close(agentReady)
					<-releaseAgent
				}
				return
			}
			if undoHeads.Add(1) == 4 {
				release()
			}
		})

		// Start a background reader calling Groups (public API) so h.mu has
		// realistic contention, just like a UI frame polling Groups while an
		// agent edits and UndoTurn retires a net-empty group.
		stopReader := make(chan struct{})
		var readerWG sync.WaitGroup
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			for {
				select {
				case <-stopReader:
					return
				default:
					h.Groups(human)
				}
			}
		}()

		inAgent.Store(true)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Apply(joinTx); err != nil {
				joinErr.Store(&err)
			}
		}()
		<-agentReady

		_, err = h.UndoTurn(turn)
		release()
		close(stopReader)
		wg.Wait()
		readerWG.Wait()
		restore()
		if p := joinErr.Load(); p != nil {
			h.Close()
			t.Fatalf("trial %d: agent join failed: %v", trial, *p)
		}
		if err != nil {
			h.Close()
			t.Fatalf("trial %d: UndoTurn: %v", trial, err)
		}

		got, uerr := dc5r5UndoUntilNothing(b, 8, func() (buffer.Result, error) { return h.UndoTurn(turn) })
		undo, _ := h.Groups(agent)
		h.Close()
		if uerr != nil {
			t.Fatalf("trial %d: undoUntilNothing: %v", trial, uerr)
		}
		if got != initial || strings.Contains(got, "LIVE ") {
			t.Fatalf("trial %d: concurrent join during empty-group retire was stranded: text %q, want %q (agent undo stack %+v)", trial, got, initial, undo)
		}
	}
}
