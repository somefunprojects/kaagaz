package embed

// The host can always learn why a comment batch was not sent or is held
// (front, 2026-11-26): State.Last.Detail and the tray note say it, and
// Close's Err names it for what never went.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

// paneErr is an error type a host returns: reachable with errors.As.
type paneErr struct{ Pane int }

func (e *paneErr) Error() string { return fmt.Sprintf("pane %d closed", e.Pane) }

var reasonRoutes = []struct {
	name  string
	err   error
	state comments.DeliveryState
	says  string
}{
	{"not sent", fmt.Errorf("%w: %w", ErrNotSent, &paneErr{3}), comments.Held, "pane 3 closed"},
	{"busy", fmt.Errorf("%w: terminal is mid-paste", ErrBusy), comments.Held, "terminal is mid-paste"},
	{"refused", fmt.Errorf("%w: 90 KB is too big", ErrRefused), comments.Rejected, "90 KB is too big"},
	{"deliver error", fmt.Errorf("link broke: %w", &paneErr{5}), comments.Uncertain, "pane 5 closed"},
}

func TestReasonShowsInStateLastDetail(t *testing.T) {
	for _, c := range reasonRoutes {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, Options{Root: localRoot(t)})
			r.h.answer = func(int, Batch) (Reach, error) { return 0, c.err }
			r.open("a.go", Lines{})
			r.comment("a.go", Lines{4, 4}, "why 1")
			r.ed.Send()
			// Held first reads "waiting to send": the reason is there once Deliver has answered.
			s := r.state("the reason", func(s State) bool {
				return s.Last.Delivery == c.state && strings.Contains(s.Last.Detail, c.says)
			})
			if !strings.Contains(s.Last.Detail, c.says) {
				t.Fatalf("State.Last.Detail %q does not name the cause %q", s.Last.Detail, c.says)
			}
		})
	}
}

// What the person sees: the tray note for a batch the route refused to take
// or may have lost, the comment's own label for a held one.
func TestReasonShowsInStatusText(t *testing.T) {
	for _, c := range reasonRoutes {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, Options{Root: localRoot(t)})
			r.h.answer = func(int, Batch) (Reach, error) { return 0, c.err }
			r.open("a.go", Lines{})
			r.comment("a.go", Lines{4, 4}, "why 1")
			r.ed.Send()
			r.state(string(c.state), func(s State) bool { return s.Last.Delivery == c.state })
			ws := r.ed.cl.ws.Load()
			id := r.ed.bk().Batches()[0].Items[0].Comment
			var note, label string
			switch c.state {
			case comments.Held, comments.Uncertain, comments.Rejected:
				waitFor(t, "the tray note", func() bool { note = ws.TrayNote(); return strings.Contains(note, c.says) })
			}
			label = ws.DeliveryOf(id)
			if c.state == comments.Held && !strings.Contains(label, c.says) {
				t.Errorf("the comment's label %q does not name the cause %q", label, c.says)
			}
		})
	}
}
