package embed

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// Q3. A shared service stops on an internal error during the load (before
// the workspace): serviceDown says "<service> stopped: internal error (...)"
// through sayLine, queued for the strip. One key was pressed meanwhile. At
// the first frame the queued line and sayLost's job run back to back, and
// the count replaces the error (it does not start "session: "), so the
// error line is never painted: the strip and State.Note say only "1 key
// dropped". (The host had EvNote and EvServiceDown; the strip never shows
// it, unlike the accepted "later note replaces the line", where the
// replaced line was on screen first.)
func TestZZEK2LoadInternalErrorStaysBesideTheCount(t *testing.T) {
	r, release := heldHandover(t)
	r.typeOK("z")
	service := "zz-ek2 test service"
	safego.ServiceDown(service, "test: a "+service+" goroutine", "zz-ek2 bug", []byte("stack"))
	waitFor(t, "EvServiceDown", func() bool {
		for _, ev := range r.h.seen(EvServiceDown) {
			if ev.Service == service {
				return true
			}
		}
		return false
	})
	if r.ed.cl.ws.Load() != nil {
		t.Fatal("premise: the workspace came before the error")
	}
	release()
	select {
	case <-r.ed.ready:
	case <-time.After(20 * time.Second):
		t.Fatal("not ready")
	}
	r.state("a.go reopened", func(s State) bool { return s.Path == "a.go" })
	waitFor(t, "the reopen done", func() bool { return !r.ed.reopening.Load() })
	r.settle()
	note, strip := r.ed.State().Note, r.strip()
	if !strings.Contains(strip, "dropped") {
		t.Fatalf("premise: no count in the strip: %q", strip)
	}
	if !strings.Contains(strip, "stopped: internal error") || !strings.Contains(note, "stopped: internal error") {
		t.Fatalf("the load's internal-error line was never shown: the strip says %q, State.Note %q", strip, note)
	}
}
