package embed

// Adversarial review 4 of the slow-load change (a3539b0). The missing test
// of the show job's panic path: an Open whose show panics still reports
// exactly one outcome.

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
)

// A panic inside the show (here the workspace's OnChange, called by
// Opening.Show) ends the Open with exactly one EvOpenFailed carrying the
// panic, and no EvOpened. The workspace is made strict (panics reach the
// job), the job's re-panic is off (strict false once it exists).
func TestZZSlowLoadReview4ShowPanicPostsOneOutcome(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{}) // the workspace, strict
	strict.Store(false)
	t.Cleanup(func() { strict.Store(true) })
	var fired atomic.Bool
	r.sf.on(func(port.Client, port.Host) {
		ws := r.ed.cl.ws.Load()
		ws.SetOnChange(func() {
			if ws.Summary().File == "b.go" && !fired.Swap(true) {
				panic("boom in show")
			}
		})
	})
	nOK, nFail := len(r.h.seen(EvOpened)), len(r.h.seen(EvOpenFailed))
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "an outcome", func() bool {
		return len(r.h.seen(EvOpened)) > nOK || len(r.h.seen(EvOpenFailed)) > nFail
	})
	time.Sleep(300 * time.Millisecond) // a second outcome, if any
	if !fired.Load() {
		t.Fatal("the show did not panic: the test did not reach the path")
	}
	oks, fails := r.h.seen(EvOpened)[nOK:], r.h.seen(EvOpenFailed)[nFail:]
	if len(oks) != 0 || len(fails) != 1 {
		t.Fatalf("outcomes of an Open whose show panicked: %d EvOpened, %d EvOpenFailed; want 0 and 1", len(oks), len(fails))
	}
	var pe *safego.Error
	if !errors.As(fails[0].Err, &pe) || fails[0].Path != "b.go" {
		t.Fatalf("EvOpenFailed %+v: want the panic, for b.go", fails[0])
	}
}
