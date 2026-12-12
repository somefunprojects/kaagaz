package embed

// R84 at Close: what was never sent is a draft as ever, and with the
// Editor's own Book it is said; what may have reached the agent is said as
// uncertain, never made a draft.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
)

func TestG84CloseSaysWhatWasNotSent(t *testing.T) {
	loadbudget.Watch(t)
	for _, c := range []struct {
		name    string
		deliver func(release <-chan struct{}, enter, exit func()) func(context.Context, Batch) (Reach, error)
		wait    func(t *testing.T, r *rig, entered <-chan struct{})
		slowRel bool
		// the first batch: never sent, or maybe at the agent
		never, maybe int
	}{
		{"hung", func(rel <-chan struct{}, enter, exit func()) func(context.Context, Batch) (Reach, error) {
			return func(context.Context, Batch) (Reach, error) {
				defer exit()
				enter()
				<-rel
				return HandedOver, nil
			}
		}, func(t *testing.T, _ *rig, entered <-chan struct{}) {
			select {
			case <-entered:
			case <-time.After(15 * time.Second):
				t.Fatal("Deliver never entered")
			}
		}, false, 1, 1},
		{"slow, past the limit", func(rel <-chan struct{}, enter, exit func()) func(context.Context, Batch) (Reach, error) {
			return func(context.Context, Batch) (Reach, error) {
				defer exit()
				enter()
				<-rel
				return HandedOver, nil
			}
		}, func(t *testing.T, _ *rig, entered <-chan struct{}) {
			select {
			case <-entered:
			case <-time.After(15 * time.Second):
				t.Fatal("Deliver never entered")
			}
		}, true, 1, 1},
		{"busy", func(<-chan struct{}, func(), func()) func(context.Context, Batch) (Reach, error) {
			return func(context.Context, Batch) (Reach, error) { return 0, ErrBusy }
		}, func(_ *testing.T, r *rig, _ <-chan struct{}) {
			r.state("busy", func(s State) bool {
				return s.Batches == 1 && s.Last.Delivery == comments.Held && strings.Contains(s.Last.Detail, "agent is working")
			})
		}, false, 2, 0},
		{"failed", func(<-chan struct{}, func(), func()) func(context.Context, Batch) (Reach, error) {
			return func(context.Context, Batch) (Reach, error) { return 0, errors.New("link broke") }
		}, func(_ *testing.T, r *rig, _ <-chan struct{}) {
			r.state("uncertain", func(s State) bool {
				return s.Batches == 1 && s.Last.Delivery == comments.Uncertain
			})
		}, false, 1, 1},
		{"handed over, waiting", func(<-chan struct{}, func(), func()) func(context.Context, Batch) (Reach, error) {
			return func(context.Context, Batch) (Reach, error) { return HandedOverWait, nil }
		}, func(_ *testing.T, r *rig, _ <-chan struct{}) {
			r.state("handed over", func(s State) bool {
				return s.Batches == 1 && s.Last.Delivery == comments.HandedOver
			})
		}, false, 1, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			release := make(chan struct{})
			var relOnce sync.Once
			rel := func() { relOnce.Do(func() { close(release) }) }
			defer rel()
			entered := make(chan struct{})
			var enterOnce sync.Once
			exited := make(chan struct{})
			var exitOnce sync.Once
			r := newRig(t, Options{
				Root:      localRoot(t),
				CloseWait: 150 * time.Millisecond,
				Deliver: c.deliver(release,
					func() { enterOnce.Do(func() { close(entered) }) },
					func() { exitOnce.Do(func() { close(exited) }) },
				),
			})
			r.open("a.go", Lines{From: 3, To: 3})
			r.comment("a.go", Lines{From: 3, To: 3}, "the first")
			if err := r.ed.Send(); err != nil {
				t.Fatal(err)
			}
			c.wait(t, r, entered)
			r.comment("a.go", Lines{From: 5, To: 5}, "never sent")
			start := time.Now()
			closeOK(t, r.ed)
			r.ed.Close() // twice
			<-r.ed.Done()
			if d := time.Since(start); d > loadbudget.Budget(2*time.Second) {
				t.Errorf("Close took %v", d)
			}
			err := r.ed.Err()
			if !errors.Is(err, ErrUnsent) {
				t.Fatalf("SILENT: Err %v", err)
			}
			for _, want := range []string{
				itoa(c.never) + " never sent", itoa(c.maybe) + " uncertain",
			} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Err %q does not say %q", err, want)
				}
			}
			if c.slowRel {
				rel()
				select {
				case <-exited:
				case <-time.After(15 * time.Second):
					t.Fatal("slow Deliver never returned")
				}
			}
			if again := r.ed.Err(); again.Error() != err.Error() {
				t.Errorf("the report moved after Done: %q, was %q", again, err)
			}
		})
	}
}

func itoa(n int) string { return string(rune('0' + n)) }

// The host's journaled Book keeps the drafts and the batch, and makes no
// draft of what may have reached the agent: opened again, it is uncertain.
func TestG84CloseKeepsTheHostsBook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "comments.jsonl")
	j, err := comments.OpenFileJournal(path, comments.FileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	book, err := comments.OpenBook(j, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	defer close(release)
	r := newRig(t, Options{Root: localRoot(t), Book: book, CloseWait: 150 * time.Millisecond,
		Deliver: func(context.Context, Batch) (Reach, error) { <-release; return HandedOver, nil }})
	r.open("a.go", Lines{From: 3, To: 3})
	r.comment("a.go", Lines{From: 3, To: 3}, "the first")
	r.ed.Send()
	r.state("sending", func(s State) bool { return s.Last.Delivery == comments.Sending })
	r.comment("a.go", Lines{From: 5, To: 5}, "never sent")
	closeOK(t, r.ed)
	<-r.ed.Done()
	if err := r.ed.Err(); errors.Is(err, ErrUnsent) {
		t.Errorf("the host's Book keeps them, yet Err says gone: %v", err)
	}
	if d := book.Draft(); len(d) != 1 || d[0].Body != "never sent" {
		t.Errorf("drafts %+v", d)
	}
	book.Close()
	j2, err := comments.OpenFileJournal(path, comments.FileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	again, err := comments.OpenBook(j2, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if bs := again.Batches(); len(bs) != 1 || bs[0].Delivery != comments.Uncertain {
		t.Errorf("the batch that may have arrived: %+v", bs)
	}
	if d := again.Draft(); len(d) != 1 || d[0].Body != "never sent" {
		t.Errorf("drafts after reopening %+v", d)
	}
}

// Replaces TestZZReview3CloseHungDeliverReportsSavedFileAsLost's Err() == nil,
// which R84 overrules: a saved file is never reported unsaved or lost, and
// Err names only the comments.
func TestG84CloseHungDeliverSavedFileNotLost(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": sample})
	block := make(chan struct{})
	defer close(block)
	entered := make(chan struct{}, 1)
	r := newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 300 * time.Millisecond})
	r.h.answer = func(int, Batch) (Reach, error) {
		entered <- struct{}{}
		<-block // ignores ctx
		return HandedOver, nil
	}
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "why")
	r.ed.Send()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Deliver never called")
	}
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// mine\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	rep := r.saveAllClose() // R95: SaveAll, then Close
	if st.get("/mem/ws/a.go") == sample {
		t.Skip("a.go was not saved")
	}
	err := rep.err
	if len(rep.unsaved) != 0 || errors.Is(err, ErrUnsaved) {
		t.Fatalf("a.go is saved, yet Unsaved %v, Err %v", rep.unsaved, err)
	}
	if !errors.Is(err, ErrUnsent) || strings.Contains(err.Error(), "a.go") || !strings.Contains(err.Error(), "1 uncertain") {
		t.Fatalf("Err %v: want ErrUnsent naming the one uncertain comment, not a.go", err)
	}
}

// Every close says what the Editor's own Book never sent; a host's Book
// keeps it, and Err says nothing of it.
func TestG84EveryCloseSaysUnsent(t *testing.T) {
	for _, discard := range []bool{false, true} {
		for _, own := range []bool{true, false} {
			for _, state := range []string{"draft only", "held", "hung", "failed"} {
				t.Run(fmt.Sprintf("discard %v/own book %v/%s", discard, own, state), func(t *testing.T) {
					release := make(chan struct{})
					defer close(release)
					o := Options{Root: localRoot(t), CloseWait: 150 * time.Millisecond}
					switch state {
					case "held":
						o.Deliver = func(context.Context, Batch) (Reach, error) { return 0, ErrBusy }
					case "hung":
						o.Deliver = func(context.Context, Batch) (Reach, error) { <-release; return HandedOver, nil }
					case "failed":
						o.Deliver = func(context.Context, Batch) (Reach, error) { return 0, errors.New("link broke") }
					}
					var book *comments.Book
					if !own {
						b, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
						if err != nil {
							t.Fatal(err)
						}
						book, o.Book = b, b
						defer b.Close()
					}
					r := newRig(t, o)
					r.open("a.go", Lines{From: 3, To: 3})
					if state != "draft only" {
						r.comment("a.go", Lines{From: 3, To: 3}, "the first")
						r.ed.Send()
						r.state("on its way", func(s State) bool { return s.Batches == 1 && s.Last.Delivery != comments.Sealed })
					}
					r.comment("a.go", Lines{From: 5, To: 5}, "never sent")
					r.sf.typeText("unsaved ")
					var saveErr, closeErr error
					if discard {
						r.ed.CloseDiscard()
					} else {
						_, saveErr = r.ed.SaveAll(context.Background()) // R95: SaveAll, then Close
						closeErr = r.ed.Close()
					}
					closeOK(t, r.ed)
					select { // a bound on failure: a Close that did not close says why instead of hanging
					case <-r.ed.Done():
					case <-time.After(60 * time.Second):
						t.Fatalf("the editor never closed: SaveAll err %v, Close err %v", saveErr, closeErr)
					}
					err := r.ed.Err()
					if own != errors.Is(err, ErrUnsent) {
						t.Errorf("Err %v, own Book %v", err, own)
					}
					if !own && len(book.Draft()) == 0 {
						t.Error("the host's Book lost the draft")
					}
				})
			}
		}
	}
}
