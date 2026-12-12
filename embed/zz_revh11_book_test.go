package embed

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
)

// Review of h11: editors sharing one Options.Book (one gate, session
// "host"). A held send says why in one line, goes when the reason clears
// with nothing more from the person, and a window's state never holds
// another window for ever.

type revh11 struct {
	t          *testing.T
	book       *comments.Book
	root, head string
	keep       ev12Opt
}

func revh11Book(t *testing.T) *revh11 {
	t.Helper()
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
	return &revh11{t: t, book: book, root: root, head: head, keep: ev12With(func(o *Options) { o.Book = book })}
}

func (r *revh11) editor() *ev12 { return ev12New(r.t, r.root, r.head, "", r.keep) }

// revh11Refused: New over the Book a live Editor holds is refused, saying
// what to do (front's ruling, h11: one live Editor per Book).
func revh11Refused(t *testing.T, r *revh11) {
	t.Helper()
	ed, err := New(Options{Root: r.root, Book: r.book})
	if ed != nil || !errors.Is(err, ErrBookInUse) || !strings.Contains(err.Error(), "Close or Sleep") {
		t.Fatalf("New over a Book another live Editor holds: %v, %v; want ErrBookInUse", ed, err)
	}
}

// (a) B's batch is held behind A's hand-over that no one has said taken.
// The host (and the person) read State.Last: its Detail must say why B's
// batch waits, not leave it as a batch merely queued.
func TestZZRevH11HeldReasonReachesState(t *testing.T) {
	for _, c := range []struct {
		name  string
		reach Reach
		err   error
		state comments.DeliveryState
		why   string
	}{
		{"untaken", HandedOverWait, nil, comments.HandedOver, "taken"},
		{"uncertain", 0, errors.New("the link dropped mid-send"), comments.Uncertain, "uncertain"},
	} {
		t.Run(c.name, func(t *testing.T) {
			deadbWatchdog(t, 60*time.Second, "b held behind a")
			r := revh11Book(t)
			a := r.editor()
			b := a // one Editor per Book (front's ruling, h11): b is a's next send
			a.answers(func(int, Batch) (Reach, error) { return c.reach, c.err })
			a.comment12(ev12File, 10, "from a")
			a.send()
			a.state("a's batch", func(st State) bool { return st.Last.Delivery == c.state })
			b.comment12(ev12File, 10, "from b")
			b.send()
			b.state("b held", func(st State) bool { return st.Last.Delivery == comments.Held })
			b.quiet()
			if st := b.ed.State(); !strings.Contains(st.Last.Detail, c.why) {
				t.Fatalf("b's batch waits behind a's %s batch; State.Last says %s %q, not why", c.name, st.Last.Delivery, st.Last.Detail)
			}
		})
	}
}

// (b) A's batch is uncertain and A's window is closed. B's send waits
// behind it. B's tray names the uncertain batch and offers to abandon it;
// the person abandons it in B. B's batch must then go: nothing else is left
// that could ever open the gate.
func TestZZRevH11AbandonInOtherWindowOpensGate(t *testing.T) {
	deadbWatchdog(t, 60*time.Second, "b behind a closed window's uncertain batch")
	r := revh11Book(t)
	a := r.editor()
	revh11Refused(t, r) // front's ruling (h11): one live Editor per Book
	a.answers(func(int, Batch) (Reach, error) { return 0, errors.New("the link dropped mid-send") })
	a.comment12(ev12File, 10, "from a")
	a.send()
	a.state("a uncertain", func(st State) bool { return st.Last.Delivery == comments.Uncertain })
	closeOK(t, a.ed)
	<-a.ed.Done()
	b := r.editor() // a has let go
	b.comment12(ev12File, 10, "from b")
	b.send()
	b.state("b held", func(st State) bool { return st.Last.Delivery == comments.Held })
	if err := b.ed.Run(CmdAbandon); err != nil {
		t.Fatal(err)
	}
	b.settle()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st := b.ed.State(); st.Last.Delivery != comments.Held {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	var ab comments.Batch
	if bs := r.book.Batches(); len(bs) > 0 {
		ab = bs[0]
	}
	t.Fatalf("after abandon in b: a's batch %s, b's batch still held (b says %q); nothing can open the gate now", ab.Delivery, b.note())
}

// (b) A window opened after another's batch is uncertain adopts it (it is
// bound to "host" like its own). The person gives it up in A, where it was
// sent. B's next send must go: the Book holds nothing any more.
func TestZZRevH11LateWindowAdoptsAndStaysBlocked(t *testing.T) {
	deadbWatchdog(t, 60*time.Second, "b opened after a's uncertain batch")
	r := revh11Book(t)
	a := r.editor()
	a.answers(func(int, Batch) (Reach, error) { return 0, errors.New("the link dropped mid-send") })
	a.comment12(ev12File, 10, "from a")
	a.send()
	a.state("a uncertain", func(st State) bool { return st.Last.Delivery == comments.Uncertain })
	revh11Refused(t, r) // front's ruling (h11): one live Editor per Book
	if err := a.ed.Run(CmdAbandon); err != nil {
		t.Fatal(err)
	}
	a.settle()
	if ab := r.book.Batches()[0]; ab.Delivery != comments.Failed {
		t.Fatalf("a's batch after abandon in a: %s", ab.Delivery)
	}
	closeOK(t, a.ed)
	<-a.ed.Done()
	b := r.editor() // a has let go
	b.comment12(ev12File, 10, "from b")
	b.send()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st := b.ed.State(); st.Last.Delivery == comments.HandedOver {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	st := b.ed.State()
	t.Fatalf("a's batch was abandoned in a; b's batch still %s %q, %d deliveries (b adopted a's uncertain batch and never hears it was given up)", st.Last.Delivery, st.Last.Detail, len(b.deliveries()))
}

// A window opened while another's batch is at the agent (Queued) must not
// change that batch: it is live in A, A follows its turn. B adopting it
// (its host Port cannot be asked) makes it Uncertain in the Book, which
// shows A's live batch as UNCERTAIN and gates both windows behind it.
func TestZZRevH11LateWindowLeavesLiveBatchAlone(t *testing.T) {
	deadbWatchdog(t, 60*time.Second, "b opened beside a's queued batch")
	r := revh11Book(t)
	a := r.editor()
	a.answers(func(int, Batch) (Reach, error) { return Queued, nil })
	a.comment12(ev12File, 10, "from a")
	a.send()
	a.state("a queued", func(st State) bool { return st.Last.Delivery == comments.Queued })
	revh11Refused(t, r) // front's ruling (h11): one live Editor per Book
	time.Sleep(200 * time.Millisecond)
	if ab := r.book.Batches()[0]; ab.Delivery != comments.Queued {
		t.Fatalf("opening a second window turned a's live batch %s %q", ab.Delivery, ab.Detail)
	}
}
