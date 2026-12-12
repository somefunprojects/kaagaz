package embed

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// showRefsHangGuard bounds each wait below only so that a hang fails the
// test instead of the whole run. It is not a budget: nothing here promises
// an answer in any time (TestServeAnswersWithNoFileOpen keeps kgzWait for
// that promise).
const showRefsHangGuard = 2 * time.Minute

// TestZZShowRefsRestateNoOpenShowAsTextNonReview restates
// TestZZHydEmbedRestateNoOpenShowAsTextNonReview/show_refs (itself a
// restatement of TestZZHydMailboxRestatedNoOpenShowAsTextNonReview/show_refs
// and TestZZHyd2NoOpenShowAsTextNonReview/show_refs). The promise is that
// Show(ShowRefs, AsText) is refused as ErrBadRequest, before and after a file
// is open, and opens no tab. The refusal itself is at once (ui showShape,
// after readyControl); what the 3 s kgzWait used to bound under load was the
// way there: each editor's ready (root spelling, workspace made) and, inside
// the dial's handshake, Serve's lookup set-up (serve.Late: workspace.Open and
// OpenFolder, which run git). No gopls, index build or mailbox drain is on
// that path. So each step here waits on its own condition, bounded only by
// showRefsHangGuard.
func TestZZShowRefsRestateNoOpenShowAsTextNonReview(t *testing.T) {
	t.Run("show_refs", func(t *testing.T) {
		root := localRoot(t)
		r1, l1 := serveNoFile(t, Options{Root: root})
		c1 := dialReady(t, r1, l1)
		r2, l2 := serveNoFile(t, Options{Root: root})
		c2 := dialReady(t, r2, l2)
		r2.open("b.go", Lines{})

		show := func(c *wire.Client) error {
			ctx, cancel := context.WithTimeout(context.Background(), showRefsHangGuard)
			defer cancel()
			_, err := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, AsText: true, Text: "plain prose without refs"})
			return err
		}
		earlyErr, lateErr := show(c1), show(c2)
		if !errors.Is(earlyErr, wire.ErrBadRequest) || !errors.Is(lateErr, wire.ErrBadRequest) {
			t.Errorf("Show(ShowRefs, AsText: true): before = %v, after = %v (want both ErrBadRequest)", earlyErr, lateErr)
		}
		if ws := r1.ed.cl.ws.Load(); ws == nil || ws.HasFile() || r1.ed.State().Path != "" {
			t.Errorf("Show(ShowRefs, AsText: true) opened a file tab: %q", r1.ed.State().Path)
		}
	})
}

// dialReady waits for r's editor to be ready, then for the handshake of a
// dt dialled to l (answered once Serve's lookups are set up).
func dialReady(t *testing.T, r *rig, l *inproc.Listener) *wire.Client {
	t.Helper()
	select {
	case <-r.ed.ready:
	case <-time.After(showRefsHangGuard):
		t.Fatal("the editor was not ready (hang guard)")
	}
	c, err := dial(t, l, "ws-1", showRefsHangGuard)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
