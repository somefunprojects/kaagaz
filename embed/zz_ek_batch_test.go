package embed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Q4 (judgement for the front, not counted as a bug by default). A
// load-time session note the person needs ("tabs file damaged: none
// reopened") is said before install; keys pressed during the handover make
// meet say "1 key dropped", which takes its place in State.Note and the
// strip. The host saw the EvNote once; the strip never shows it.
func TestZZEKDroppedLineHidesLoadTimeWarning(t *testing.T) {
	r, release := heldHandover(t)
	r.typeOK("z")
	if err := os.WriteFile(filepath.Join(r.ed.opts.StateDir, "session.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	release()
	select {
	case <-r.ed.ready:
	case <-time.After(20 * time.Second):
		t.Fatal("not ready")
	}
	waitFor(t, "the reopen done", func() bool { return !r.ed.reopening.Load() })
	r.settle()
	warned := false
	for _, ev := range r.h.seen(EvNote) {
		warned = warned || strings.Contains(ev.State.Note, "tabs file damaged")
	}
	if !warned {
		t.Skip("premise: the damaged tabs file was not read (the closing editor rewrote it)")
	}
	note, strip := r.ed.State().Note, r.strip()
	if !strings.Contains(strip, "tabs file damaged") || !strings.Contains(note, "tabs file damaged") {
		t.Fatalf("the load's warning is gone: note %q, strip %q", note, strip)
	}
}
