package comments

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

// The claim to send (Held -> Sending) is won exactly once, however many
// callers race for it; the losers get ErrTransition and nothing changes.
func TestSendingClaimIsWonOnce(t *testing.T) {
	for range 50 {
		b, _, _ := three(t)
		bt := must(b.Seal(SealOptions{}))(t)
		ok(t, b.SetDelivery(bt.ID, DeliveryUpdate{State: Held, Target: "s1"}))
		var won, lost atomic.Int32
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := b.SetDelivery(bt.ID, DeliveryUpdate{State: Sending})
				switch {
				case err == nil:
					won.Add(1)
				case errors.Is(err, ErrTransition):
					lost.Add(1)
				default:
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		if won.Load() != 1 || lost.Load() != 7 {
			t.Fatalf("%d callers won the claim, %d lost", won.Load(), lost.Load())
		}
	}
}

// Across processes the claim is exclusive because a sidecar has one Book: a
// second open of the same sidecar is refused.
func TestSecondOpenOfASidecarIsRefused(t *testing.T) {
	name := filepath.Join(t.TempDir(), "c.jsonl")
	j := must(OpenFileJournal(name, FileOptions{}))(t)
	defer j.Close()
	if j2, err := OpenFileJournal(name, FileOptions{}); !errors.Is(err, ErrLocked) {
		if j2 != nil {
			j2.Close()
		}
		t.Fatalf("second open: %v, want ErrLocked", err)
	}
}

// What an agent or a port reports is stored with its control, invisible and
// direction-changing characters escaped, so every display of it is safe.
func TestAgentTextIsStoredEscaped(t *testing.T) {
	b, _, ids := three(t)
	bt := must(b.Seal(SealOptions{}))(t)
	deliver(t, b, bt.ID, Held, Sending)
	ok(t, b.SetDelivery(bt.ID, DeliveryUpdate{State: Delivered, Detail: "x\x1b[2Jy‮"}))
	ok(t, b.ReportOutcome(bt.ID, ids[0], Replied, "a\x07b⁦c"))
	got, _ := b.Batch(bt.ID)
	if got.Detail != `x\x1b[2Jy\u{202e}` {
		t.Fatalf("detail stored as %q", got.Detail)
	}
	v, _ := b.Get(ids[0])
	if n := v.Notes[len(v.Notes)-1].Text; n != `a\x07b\u{2066}c` {
		t.Fatalf("note stored as %q", n)
	}
}
