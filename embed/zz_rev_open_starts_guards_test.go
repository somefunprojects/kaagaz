package embed

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// Guard: ServeOptions.LookupNoStartOnOpen reaches serve.Options.NoStartOnOpen,
// zero value is on (false), and LookupWalkFirst does not alter it.
func TestZZRevOpenStartsGuardServeOptions(t *testing.T) {
	e := &Editor{}
	if o := e.serveOptions(ServeOptions{}); o.NoStartOnOpen {
		t.Fatalf("zero ServeOptions set NoStartOnOpen=%v, want false", o.NoStartOnOpen)
	}
	o := e.serveOptions(ServeOptions{
		LookupNoStartOnOpen: true,
		LookupIdle:          time.Minute,
		LookupCap:           2,
		LookupMemory:        3,
	})
	if !o.NoStartOnOpen || o.WalkFirst || o.Idle != time.Minute || o.Cap != 2 || o.MemLimit != 3 || o.Status == nil {
		t.Fatalf("NoStartOnOpen: %+v", o)
	}
	o2 := e.serveOptions(ServeOptions{LookupWalkFirst: true})
	if !o2.WalkFirst || o2.NoStartOnOpen {
		t.Fatalf("WalkFirst alone: %+v", o2)
	}
	o3 := e.serveOptions(ServeOptions{LookupWalkFirst: true, LookupNoStartOnOpen: true})
	if !o3.WalkFirst || !o3.NoStartOnOpen {
		t.Fatalf("both switches: %+v", o3)
	}
}

// Guard: an embedded Editor served with default ServeOptions (start-on-open on)
// starts nothing when the host opens a .go file (Editor.Open).
func TestZZRevOpenStartsGuardEmbedHostOpenStartsNothing(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	root := localRoot(t)
	if out, err := testgit.CommandPath(git, root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	r := newRig(t, Options{Root: root})
	if err := r.ed.Serve(context.Background(), inproc.Listen("rev-open-starts"), ServeOptions{Lookups: LookupGopls}); err != nil {
		t.Fatal(err)
	}
	r.open("a.go", Lines{})
	time.Sleep(250 * time.Millisecond)
	if st := r.ed.LookupStatus(); st != "" {
		t.Fatalf("host Open started lookups: status=%q", st)
	}
	if evs := r.h.seen(EvLookups); len(evs) != 0 {
		t.Fatalf("host Open emitted EvLookups: %+v", evs)
	}
	closeOK(t, r.ed)
	<-r.ed.Done()
}
