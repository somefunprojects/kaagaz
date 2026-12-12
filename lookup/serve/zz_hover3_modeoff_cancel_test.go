package serve

// Review finding (hover plumbing r3, lookup/serve, SMALL):
// offGate.LookupHover checks `case m2 == front.ModeOff:` after the inner call
// without guarding on `err == nil` (unlike offGate.Lookup and
// offGate.LookupFast). When ctx is cancelled while ModeOff is set during the
// call, offGate.LookupHover swallows ctx.Err() and returns ("", NoteLookupsOff, nil).

import (
	"context"
	"errors"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/lookup/front"
)

type cancelAwareHoverService struct {
	nonHoversService
	started chan struct{}
}

func (c *cancelAwareHoverService) LookupHover(ctx context.Context, _ lookup.Request) (string, string, error) {
	close(c.started)
	<-ctx.Done()
	return "", "", ctx.Err()
}

func TestZZHover3ModeOffDuringCallSwallowsCtxErr(t *testing.T) {
	fr := front.New(front.Options{})
	t.Cleanup(func() { fr.Shutdown(context.Background()) })
	h := fr.Handle(t.TempDir(), front.ModeGopls, nil)
	svc := &cancelAwareHoverService{started: make(chan struct{})}

	ctx, cancel := context.WithCancel(context.Background())
	type out struct {
		text, why string
		err       error
	}
	ch := make(chan out, 1)
	go func() {
		text, why, err := offGate{svc, h}.LookupHover(ctx, lookup.Request{})
		ch <- out{text, why, err}
	}()
	<-svc.started
	h.SetMode(front.ModeOff)
	cancel()

	got := <-ch
	if !errors.Is(got.err, context.Canceled) || got.why != "" || got.text != "" {
		t.Fatalf("SMALL (cancel/offGate): offGate.LookupHover swallowed ctx.Err() when ModeOff raced cancel: text=%q why=%q err=%v; want \"\", \"\", context.Canceled",
			got.text, got.why, got.err)
	}
}
