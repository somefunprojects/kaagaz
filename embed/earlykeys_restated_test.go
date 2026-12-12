package embed

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Restated under the front's fallback (2026-12-05): the line is "keys
// dropped", with no number.

// TestZZEKTextAfterMeetInSameBatchIsCounted (zz_ek_batch_test.go): the view
// takes its text input once per input batch, so text later in the batch
// that install landed in goes to the input taken before it. Here that text
// is the only thing dropped, after the workspace has been met.
func TestZZEKRestateTextAfterMeetInSameBatchIsSaid(t *testing.T) {
	r, release := heldHandover(t)
	r.sf.on(func(c port.Client, h port.Host) {
		ti := c.TextInput() // the batch's text input, taken before install
		release()
		deadline := time.Now().Add(20 * time.Second)
		for r.ed.cl.ws.Load() == nil {
			if time.Now().After(deadline) {
				t.Error("premise: no install")
				return
			}
			time.Sleep(time.Millisecond)
		}
		c.Event(h, port.FocusEvent{Focused: true}) // meets the workspace
		ti.ReplaceText(0, 0, "b")
	})
	r.state(droppedLine, func(s State) bool { return s.Note == droppedLine })
	r.state("a.go reopened", func(s State) bool { return s.Path == "a.go" })
	if got := r.text(); got != sample {
		t.Fatalf("the stale input typed into the file: %q", got)
	}
}

// TestZZEK2TextBeforeTheReopenedFileIsSaid (zz_ek2_nofile_test.go): text
// typed after install, before the reopened file shows, is dropped and said.
func TestZZEK2RestateTextBeforeTheReopenedFileIsSaid(t *testing.T) {
	r, release := heldReopen(t)
	r.typeOK("q")
	r.typeOK("q")
	release()
	r.state(droppedLine, func(s State) bool { return s.Note == droppedLine })
	r.state("a.go reopened", func(s State) bool { return s.Path == "a.go" })
	if got := r.text(); got != sample {
		t.Fatalf("a dropped key typed into the file: %q", got)
	}
}
