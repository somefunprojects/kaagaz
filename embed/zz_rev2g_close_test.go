package embed

// rev2-fl12-g (second fresh reviewer of job G, R84): Close's sentence about
// comments that go with the Editor's own Book.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
)

// CloseDiscard drops unsaved edits because the person chose to; it says
// nothing of comments. The comments never sent, and the batch that may
// have reached the agent, go with the in-memory Book all the same: Err must
// say so (ErrUnsent), as Close does.
func TestZZRev2gCloseDiscardSaysWhatWasNotSent(t *testing.T) {
	for _, hung := range []bool{false, true} {
		name := "a draft"
		if hung {
			name = "a draft and a hung delivery"
		}
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			defer close(release)
			o := Options{Root: localRoot(t), CloseWait: 150 * time.Millisecond}
			if hung {
				o.Deliver = func(context.Context, Batch) (Reach, error) { <-release; return HandedOver, nil }
			}
			r := newRig(t, o)
			r.open("a.go", Lines{From: 3, To: 3})
			if hung {
				r.comment("a.go", Lines{From: 3, To: 3}, "the first")
				if err := r.ed.Send(); err != nil {
					t.Fatal(err)
				}
				r.state("on its way", func(s State) bool { return s.Batches == 1 && s.Last.Delivery != comments.Sealed })
			}
			r.comment("a.go", Lines{From: 5, To: 5}, "never sent")
			r.ed.CloseDiscard()
			<-r.ed.Done()
			if err := r.ed.Err(); !errors.Is(err, ErrUnsent) {
				t.Errorf("BIG: CloseDiscard took the Editor's own Book with a comment never sent, and said nothing: Err %v", err)
			}
		})
	}
}
