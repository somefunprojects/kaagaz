package embed

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
)

// The outbox reads its gate from its own entries (bookSink has no SendGate),
// the Book's Held -> Sending claim from the whole Book. Where they disagree
// the pump's gateReason branch `continue`s straight back to the same batch:
// a spin with the outbox's lock held. These run the real path (embed over a
// host-kept Book) and fail by a watchdog instead of hanging the package.

// deadbWatchdog panics (the only way out of a goroutine spinning under a
// lock) if the test has not finished within d.
func deadbWatchdog(t *testing.T, d time.Duration, what string) {
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		select {
		case <-done:
		case <-time.After(d):
			panic(fmt.Sprintf("HANG (%s): %s still running after %v: the outbox's pump spins on the Book's ErrGated", t.Name(), what, d))
		}
	}()
}

// Two Editors over one Options.Book (embed allows it: the Book is the
// host's). Window A hands a batch over and the host has not said Ready.
// Window B sends a batch to the same session. B's outbox does not know A's
// batch; the Book refuses B's claim. B must show Held, not hang.
func TestZZDeadbTwoWindowsOneBookDoesNotHang(t *testing.T) {
	deadbWatchdog(t, 10*time.Second, "a send in a second window over the same Book")
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
	keep := ev12With(func(o *Options) { o.Book = book })

	a := ev12New(t, root, head, "", keep)
	// One live Editor per Book (front's ruling, h11): a second is refused;
	// b is a's own next send, held behind a's untaken hand-over.
	if ed, err := New(Options{Root: root, Book: book}); ed != nil || !errors.Is(err, ErrBookInUse) {
		t.Fatalf("New over a Book another live Editor holds: %v, %v; want ErrBookInUse", ed, err)
	}
	b := a
	a.answers(func(int, Batch) (Reach, error) { return HandedOverWait, nil })
	a.comment12(ev12File, 10, "from a")
	a.send()
	a.state("a's batch handed over", func(st State) bool { return st.Last.Delivery == comments.HandedOver })

	b.comment12(ev12File, 10, "from b")
	b.send()
	b.state("b's batch held behind a's untaken hand-over", func(st State) bool { return st.Last.Delivery == comments.Held })
}
