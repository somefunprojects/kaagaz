package embed

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Reviewer (rev-be-flake) attack on be-flake's "a superseded open is not
// shown but still becomes a tab" (ui/DECISIONS.md, "Order fixed, and no
// open lost"; the manager's ruling: every open asked for is a tab), at the
// host's other entry point: Editor.Open.

// zzFlakeStore holds the Stat of one file until the caller's context ends,
// and the Read of another until released.
type zzFlakeStore struct {
	*memStore
	slowStat, slowRead string
	release            chan struct{}
}

func (s *zzFlakeStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	if name == s.slowStat {
		<-ctx.Done()
		return filestore.Identity{}, ctx.Err()
	}
	return s.memStore.Stat(ctx, name)
}

func (s *zzFlakeStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if name == s.slowRead {
		select {
		case <-s.release:
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		}
	}
	return s.memStore.Read(ctx, name)
}

func (r *rig) zzFileState(path string) string {
	var st string
	r.sf.on(func(port.Client, port.Host) { st, _ = r.ed.cl.ws.Load().FileState(path) })
	return st
}

// zzSupersededEnded: R96 changes the outcome; an Open overtaken by the
// person ends opened in the background (or cancelled, esc).
func (r *rig) zzSupersededEnded(path string) bool {
	for _, ev := range r.h.seen(EvOpened) {
		if ev.Path == path && ev.Background {
			return true
		}
	}
	for _, ev := range r.h.seen(EvOpenFailed) {
		if ev.Path == path && errors.Is(ev.Err, ui.ErrCancelled) {
			return true
		}
	}
	return false
}

// Two host Opens, each superseded by the person showing another file: d.go
// while its read is under way, b.go while the store is asked whether it
// exists. Both report superseded to the host; d.go becomes a tab when its
// read lands, b.go never does. Whether a host's Open leaves a tab depends
// on which I/O it was in when the person moved on: the timing class
// be-flake fixed for the control socket's opens.
func TestZZRevFlakeEmbedOpenSupersededDuringCheckIsATabToo(t *testing.T) {
	st := &zzFlakeStore{
		memStore: newMemStore(map[string]string{
			"/mem/ws/a.go": sample, "/mem/ws/b.go": "package b\n", "/mem/ws/c.go": "package c\n", "/mem/ws/d.go": "package d\n",
		}),
		slowStat: "/mem/ws/b.go", slowRead: "/mem/ws/d.go", release: make(chan struct{}),
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("c.go", Lines{})
	r.open("a.go", Lines{})
	showByPerson := func(name string) {
		r.sf.on(func(c port.Client, h port.Host) {
			if err := r.ed.cl.ws.Load().Open(h, name, nil); err != nil {
				t.Error(err)
			}
		})
	}

	// d.go: superseded during its read
	if err := r.ed.Open("d.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "d.go's read", func() bool {
		var files []string
		r.sf.on(func(port.Client, port.Host) { files, _ = r.ed.cl.ws.Load().Reading() })
		return len(files) == 1 && files[0] == "d.go"
	})
	showByPerson("c.go")
	close(st.release) // R96: nothing ends it before its read lands
	waitFor(t, "d.go's Open to end in the background", func() bool { return r.zzSupersededEnded("d.go") })
	waitFor(t, "d.go a tab (be-flake: overtaken, still a tab)", func() bool { return r.zzFileState("d.go") == "tab" })

	// b.go: superseded during its check
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	showByPerson("a.go")
	// R96 changes the outcome: the person showing a.go does not end b.go's
	// hung check (it holds nothing back); esc on its note does, and a
	// cancelled Open is no tab
	waitFor(t, "b.go's note", func() bool { return strings.Contains(r.message(), "opening b.go") })
	r.sf.key(port.KeyEscape, 0)
	waitFor(t, "b.go's Open to end cancelled", func() bool { return r.zzSupersededEnded("b.go") })
	waitFor(t, "the workspace idle", func() bool {
		var busy bool
		r.sf.on(func(port.Client, port.Host) { busy = r.ed.cl.ws.Load().Loading() })
		return !busy
	})
	if got := r.zzFileState("b.go"); got == "tab" {
		t.Fatalf("b.go's host Open cancelled during its check left %q", got)
	}
}
