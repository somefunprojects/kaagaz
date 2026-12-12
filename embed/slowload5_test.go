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

// ctxStatStore is a memStore whose Stat of one file waits until its
// context ends.
type ctxStatStore struct {
	*memStore
	slow string
}

func (s *ctxStatStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	if name == s.slow {
		<-ctx.Done()
		return filestore.Identity{}, ctx.Err()
	}
	return s.memStore.Stat(ctx, name)
}

// An Open whose check hangs holds nothing back: the person shows another
// file meanwhile (R96: that does not end it), and esc on its note cancels
// it: its Stat's context ends, and it reports cancelled.
func TestSlowLoadSupersedeCancelsAnOpensCheck(t *testing.T) {
	st := &ctxStatStore{
		memStore: newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package b\n", "/mem/ws/c.go": "package c\n"}),
		slow:     "/mem/ws/b.go",
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("c.go", Lines{})
	r.open("a.go", Lines{})
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	r.sf.on(func(c port.Client, h port.Host) {
		if err := r.ed.cl.ws.Load().Open(h, "c.go", nil); err != nil {
			t.Error(err)
		}
	})
	waitFor(t, "c.go shown", func() bool { return r.shown() == "c.go" })
	waitFor(t, "b.go's note", func() bool { return strings.Contains(r.message(), "opening b.go") })
	r.sf.key(port.KeyEscape, 0)
	waitFor(t, "b.go's Open to end cancelled", func() bool {
		for _, ev := range r.h.seen(EvOpenFailed) {
			if ev.Path == "b.go" && errors.Is(ev.Err, ui.ErrCancelled) {
				return true
			}
		}
		return false
	})
	if f := r.shown(); f != "c.go" {
		t.Fatalf("shown %q", f)
	}
}
