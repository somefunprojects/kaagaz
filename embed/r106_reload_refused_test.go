package embed

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// Front ruling 2026-11-26: a reload asked while a save is under way is
// refused with one line, never waited for and never silent, through the
// host's API (Reload: ErrSaveUnderWay) as through the person's key
// (TextReload, cmd-alt-shift-R: State.Note says it). The save goes on and lands.
func TestR106ReloadDuringASaveIsRefusedWithAReason(t *testing.T) {
	deadbWatchdog(t, 60*time.Second, "reload during a save")
	st := &gateStore{memStore: newMemStore(map[string]string{"/mem/ws/a.go": "package a\n\nvar A = 1\n"}),
		name: "a.go", entered: make(chan struct{}), release: make(chan struct{})}
	released := false
	release := func() {
		if !released {
			released = true
			close(st.release)
		}
	}
	t.Cleanup(release)
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// mine\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.sf.chord('S', 0)
	<-st.entered // the save is in the host's Store, held

	if err := r.ed.Reload("a.go"); !errors.Is(err, ErrSaveUnderWay) || err.Error() != "reload after the save ends" {
		t.Fatalf("Reload during a save: %v, want ErrSaveUnderWay", err)
	}
	r.sf.spec("cmd-alt-shift-r") // the person's key (TextReload, VS Code preset)
	said := ""
	waitFor(t, "the key's refusal said in the editor", func() bool {
		r.onWS(func(ws *ui.Workspace, _ port.Host) { said = ws.FileEditor().Message() })
		return said == "reload after the save ends"
	})

	release()
	r.state("saved", func(s State) bool { return !s.Dirty })
	if got := st.get("/mem/ws/a.go"); !strings.HasPrefix(got, "// mine\n") {
		t.Fatalf("the save did not land: %q", got)
	}
	if err := r.ed.Reload("a.go"); err != nil {
		t.Fatalf("Reload once the save ended: %v", err)
	}
}
