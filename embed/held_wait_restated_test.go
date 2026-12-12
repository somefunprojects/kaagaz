package embed

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
)

// TestZZRevWhyNotSentinelsStayApartRestated is TestZZRevWhyNotSentinelsStayApart
// (embed/zz_rev_whynot_test.go) with its wait on the error's own text in
// State.Last.Detail: waiting on State.Last.Delivery == c.state && BatchErr != nil
// read State() before BatchErr(), which could pair an old "waiting to send"
// Detail with a post-Deliver cause.
func TestZZRevWhyNotSentinelsStayApartRestated(t *testing.T) {
	for _, c := range []struct {
		name      string
		err       error
		state     comments.DeliveryState
		says      string
		is, isNot []error
	}{
		{"busy", fmt.Errorf("%w: mid-paste", ErrBusy), comments.Held, "mid-paste", []error{ErrBusy}, []error{ErrNotSent, ErrRefused}},
		{"not sent", fmt.Errorf("pty: %w", ErrNotSent), comments.Held, "pty", []error{ErrNotSent}, []error{ErrBusy, ErrRefused}},
		{"refused", fmt.Errorf("%w: too big", ErrRefused), comments.Rejected, "too big", []error{ErrRefused}, []error{ErrBusy, ErrNotSent}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, Options{Root: localRoot(t)})
			r.h.answer = func(int, Batch) (Reach, error) { return 0, c.err }
			r.open("a.go", Lines{})
			r.comment("a.go", Lines{4, 4}, "x")
			r.ed.Send()
			s := r.state(string(c.state), func(s State) bool {
				return s.Last.Delivery == c.state && strings.Contains(s.Last.Detail, c.says)
			})
			err := r.ed.BatchErr(s.Last.ID)
			for _, x := range c.is {
				if !errors.Is(err, x) {
					t.Errorf("%v is not %v", err, x)
				}
			}
			for _, x := range c.isNot {
				if errors.Is(err, x) {
					t.Errorf("%v is also %v", err, x)
				}
			}
			if c.state == comments.Held && !strings.Contains(s.Last.Detail, c.err.Error()[strings.LastIndex(c.err.Error(), " ")+1:]) {
				t.Errorf("Detail %q lost the reason of %q", s.Last.Detail, c.err)
			}
		})
	}
}

// TestHeldByThePersonSaysSoRestated is TestHeldByThePersonSaysSo
// (embed/zz_reason_text_test.go) with its wait also requiring "taken" in
// State.Last.Detail: a newly sealed batch enters Held as "waiting to send"
// before the outbox pump sets the hand-over gate reason.
func TestHeldByThePersonSaysSoRestated(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.h.answer = func(int, Batch) (Reach, error) { return HandedOverWait, nil }
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "why 1")
	r.ed.Send()
	r.state("first waiting", func(s State) bool { return s.Last.Delivery == comments.HandedOver })
	r.comment("a.go", Lines{7, 7}, "and this")
	r.ed.Send()
	s := r.state("held", func(s State) bool {
		return s.Batches == 2 && s.Last.Delivery == comments.Held && strings.Contains(s.Last.Detail, "taken")
	})
	if !strings.Contains(s.Last.Detail, "taken") {
		t.Fatalf("held behind a hand-over, Detail %q does not say it waits for you", s.Last.Detail)
	}
}

// TestCloseErrNamesTheReasonsRestated is TestCloseErrNamesTheReasons
// (embed/zz_reason_text_test.go) without its pre-Deliver Held wait and 50 ms
// sleep: the hung case waits on a channel closed when Deliver is entered, and
// the error cases wait on the expected text in State.Last.Detail so Close
// never beats Deliver.
func TestCloseErrNamesTheReasonsRestated(t *testing.T) {
	for _, c := range []struct {
		name      string
		answer    func(rel <-chan struct{}, enter func()) func(int, Batch) (Reach, error)
		waitEnter bool
		says      string
	}{
		{"hung past Close", func(rel <-chan struct{}, enter func()) func(int, Batch) (Reach, error) {
			return func(int, Batch) (Reach, error) {
				enter()
				<-rel
				return HandedOver, nil
			}
		}, true, "had not returned"},
		{"failed", func(<-chan struct{}, func()) func(int, Batch) (Reach, error) {
			return func(int, Batch) (Reach, error) { return 0, fmt.Errorf("link broke: %w", &paneErr{6}) }
		}, false, "pane 6 closed"},
		{"not sent", func(<-chan struct{}, func()) func(int, Batch) (Reach, error) {
			return func(int, Batch) (Reach, error) { return 0, fmt.Errorf("%w: pty 2 is gone", ErrNotSent) }
		}, false, "pty 2 is gone"},
		{"busy", func(<-chan struct{}, func()) func(int, Batch) (Reach, error) {
			return func(int, Batch) (Reach, error) {
				return 0, fmt.Errorf("%w: terminal is mid-paste", ErrBusy)
			}
		}, false, "terminal is mid-paste"},
	} {
		t.Run(c.name, func(t *testing.T) {
			release := make(chan struct{})
			defer close(release)
			entered := make(chan struct{})
			var enterOnce sync.Once
			r := newRig(t, Options{Root: localRoot(t), CloseWait: 150 * time.Millisecond})
			r.h.answer = c.answer(release, func() { enterOnce.Do(func() { close(entered) }) })
			r.open("a.go", Lines{From: 3, To: 3})
			r.comment("a.go", Lines{From: 3, To: 3}, "the first")
			if err := r.ed.Send(); err != nil {
				t.Fatal(err)
			}
			if c.waitEnter {
				select {
				case <-entered:
				case <-time.After(15 * time.Second):
					t.Fatal("Deliver never entered")
				}
			} else {
				r.state("the reason", func(s State) bool {
					return s.Batches == 1 && strings.Contains(s.Last.Detail, c.says)
				})
			}
			closeOK(t, r.ed)
			<-r.ed.Done()
			err := r.ed.Err()
			if !errors.Is(err, ErrUnsent) {
				t.Fatalf("SILENT: Err %v", err)
			}
			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("Err %q does not give the reason %q", err, c.says)
			}
		})
	}
}
