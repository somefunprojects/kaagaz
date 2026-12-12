package gitlist

import (
	"context"
	"testing"
	"time"
)

// R117 B review 2, question 4 (before this branch: list.go and index.go
// are unchanged from editor). List promises "a Close while List runs
// stops its calls and List returns Closed". Close cancels l.closed, then
// marks the blob reader closed. A List that starts between the two (or
// passes its isClosed look just before Close) arms AfterFunc(l.closed,
// cancel); that cancel runs in a goroutine of its own, and when it lands
// before withPrivateIndex's ctxError, List returns that error, Timeout
// "cancelled", before its own l.closed check. TestZZRevManyListersClose
// meets this order now and then in a whole-package run. Here the Lister
// stays between Close's two steps and List is asked many times: every
// answer must be Closed.
func TestZZR117BBytes2ListClosedBeforeIndexCopy(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a", "one\n")
	commitAll(t, dir)
	write(t, dir, "a", "two\n")
	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.closeLists() // Close's first step; blobs.close not yet
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	other := map[string]int{}
	const tries = 3000
	for range tries {
		if _, err := l.List(ctx, ""); KindOf(err) != Closed {
			other[errString(err)]++
		}
	}
	if len(other) > 0 {
		t.Errorf("List on a Lister being closed, %d tries: answers other than Closed: %v", tries, other)
	}
}

func errString(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}
