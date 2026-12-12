package embed

import (
	"context"
	"errors"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// lostStore answers every Replace "outcome unknown" and writes nothing:
// a host store whose connection dropped. The write may still land later.
type lostStore struct{ *memStore }

func (l *lostStore) Replace(context.Context, string, filestore.Expect, filestore.Hash, []byte, filestore.Options) (filestore.Result, error) {
	return filestore.Result{}, filestore.ErrUnknownOutcome
}

// Review of h8: a save in doubt, then undo to the file's text. The
// workspace's own close asks (view.Document.Unwritten: the save failure
// stands), but State().Dirty, Unsaved and Sleep read Modified alone, so
// Sleep closes the editor while the person's save is still unconfirmed
// (and may land after it, over what the person last saw).
func TestZZRevH8SleepRefusesWhileASaveIsInDoubt(t *testing.T) {
	st := &lostStore{newMemStore(map[string]string{"/mem/ws/a.go": sample})}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// mine\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.sf.chord('S', port.ModCmd)
	r.settle()
	r.sf.chord('Z', port.ModCmd)
	r.settle()
	if got := st.get("/mem/ws/a.go"); got != sample {
		t.Fatalf("setup: a.go %q", got)
	}
	err := r.ed.Sleep()
	if err == nil {
		t.Fatalf("Sleep closed the editor with a save in doubt (State.Dirty=%v, Unsaved=%v)", r.ed.State().Dirty, r.ed.Unsaved())
	}
	if !errors.Is(err, ErrNotAsleep) {
		t.Fatal(err)
	}
}
