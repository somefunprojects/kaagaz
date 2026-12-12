package embed

import (
	"context"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// Promise 6 through embed: the mode set before Serve's lookups exist
// holds; each status change is one EvLookups, in order; StopLookups and
// SetLookupMode are safe at any time; Close is not slowed by the lookups
// and no EvLookups comes after it.
func TestH4LookupModeAndStatus(t *testing.T) {
	loadbudget.Watch(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	root := localRoot(t)
	if out, err := testgit.CommandPath(git, root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	r := newRig(t, Options{Root: root})
	r.ed.StopLookups() // nothing yet: no effect
	r.ed.SetLookupMode(LookupIndex)
	if err := r.ed.Serve(context.Background(), inproc.Listen("h4"), ServeOptions{Lookups: LookupGopls}); err != nil {
		t.Fatal(err)
	}
	r.open("a.go", Lines{})
	waitFor(t, "status off", func() bool { return r.ed.LookupStatus() == "off" })
	r.ed.SetLookupMode(LookupOff) // still off: no event
	r.ed.SetLookupMode(LookupGopls)
	waitFor(t, "status stopped", func() bool { return r.ed.LookupStatus() == "stopped" })
	r.ed.StopLookups()
	waitFor(t, "two EvLookups", func() bool { return len(r.h.seen(EvLookups)) == 2 })
	var got []LookupStatus
	for _, e := range r.h.seen(EvLookups) {
		got = append(got, e.Lookups)
	}
	if !slices.Equal(got, []LookupStatus{"off", "stopped"}) {
		t.Fatalf("EvLookups %q, want [off stopped]", got)
	}
	start := time.Now()
	closeOK(t, r.ed)
	r.ed.SetLookupMode(LookupIndex) // after close: no event
	<-r.ed.Done()
	if d := time.Since(start); d > loadbudget.Budget(time.Second) {
		t.Fatalf("Close took %v with lookups served", d)
	}
	time.Sleep(50 * time.Millisecond)
	if n := len(r.h.seen(EvLookups)); n != 2 {
		t.Fatalf("%d EvLookups, an event came after Close", n)
	}
}
