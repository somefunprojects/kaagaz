package embed

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// hungStore is a memStore whose writes never come back until released.
type hungStore struct {
	*memStore
	release chan struct{}
}

func (h *hungStore) Replace(ctx context.Context, name string, e filestore.Expect, hash filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	<-h.release
	return h.memStore.Replace(ctx, name, e, hash, b, o)
}

// A store that does not answer cannot keep Done from closing: after
// CloseWait the files whose saves had not come back are reported.
func TestCloseGivesUpOnAHungStore(t *testing.T) {
	st := &hungStore{newMemStore(map[string]string{"/mem/ws/a.go": sample}), make(chan struct{})}
	defer close(st.release)
	r := newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 200 * time.Millisecond})
	r.open("a.go", Lines{})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// mine\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	done := make(chan r95Report, 1)
	go func() { done <- r.saveAllClose() }() // R95: SaveAll, then Close
	var rep r95Report
	select {
	case rep = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("SaveAll+Close never finished: a hung store holds SaveAll")
	}
	if !slices.Equal(rep.unsaved, []string{"a.go"}) || !slices.Equal(rep.unknown, []string{"a.go"}) ||
		!errors.Is(rep.err, ErrUnsaved) {
		t.Fatalf("Unsaved %v, Unknown %v, Err %v", rep.unsaved, rep.unknown, rep.err)
	}
}

// CloseDiscard drops unsaved edits: nothing written, named in Unsaved, no
// error.
func TestCloseDiscardDropsEdits(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": sample})
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// dropped\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.ed.CloseDiscard()
	r.ed.Close() // the first call decides
	<-r.ed.Done()
	if st.get("/mem/ws/a.go") != sample {
		t.Fatal("CloseDiscard saved")
	}
	if !slices.Equal(r.ed.Unsaved(), []string{"a.go"}) || r.ed.Err() != nil {
		t.Fatalf("Unsaved %v, Err %v", r.ed.Unsaved(), r.ed.Err())
	}
}

// FileChanged reaches a file open in another tab (ws.CheckDisk), with a
// store that cannot watch.
func TestFileChangedReachesAnyOpenFile(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package a\n"})
	st.noWatch = true
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	r.open("b.go", Lines{})
	st.set("/mem/ws/a.go", sample+"// agent\n")
	r.ed.FileChanged("a.go")
	time.Sleep(100 * time.Millisecond)
	r.open("a.go", Lines{})
	waitFor(t, "the agent's edit in a.go", func() bool { return strings.HasSuffix(r.text(), "// agent\n") })
}

// A reference outside the workspace, followed with alt-enter, goes to
// Options.OpenElsewhere.
func TestOpenElsewhereIsCalled(t *testing.T) {
	got := make(chan Ref, 1)
	st := newMemStore(map[string]string{"/mem/ws/a.go": "package a\n\n// see other/x.go:3\n"})
	r := newRig(t, Options{Root: "/mem/ws", Store: st, OpenElsewhere: func(ref Ref) { got <- ref }})
	r.open("a.go", Lines{From: 3, To: 3})
	r.sf.key(port.KeyEnter, port.ModAlt)
	select {
	case ref := <-got:
		if ref.Path != "other/x.go" || ref.Lines.From != 3 {
			t.Fatalf("ref %+v", ref)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("OpenElsewhere not called (note %q)", r.ed.State().Note)
	}
}

// Open of a file that does not exist fails; it is not made as a new one.
func TestOpenMissingFails(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": sample})
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.ed.Open("nope.go", Lines{})
	waitFor(t, "EvOpenFailed", func() bool { return len(r.h.seen(EvOpenFailed)) == 1 })
}

// oneHungStore is a memStore whose writes of one file never come back
// until released.
type oneHungStore struct {
	*memStore
	slow    string
	release chan struct{}
}

func (h *oneHungStore) Replace(ctx context.Context, name string, e filestore.Expect, hash filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	if name == h.slow {
		<-h.release
	}
	return h.memStore.Replace(ctx, name, e, hash, b, o)
}

// Close reports per file: a file whose save landed is not reported, one
// whose save did not come back is in Unsaved and Unknown.
func TestCloseReportsEachFileOutcome(t *testing.T) {
	st := &oneHungStore{newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": sample}), "/mem/ws/b.go", make(chan struct{})}
	defer close(st.release)
	r := newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 300 * time.Millisecond})
	for _, f := range []string{"a.go", "b.go"} {
		r.open(f, Lines{})
		r.sf.key(port.KeyUp, port.ModCmd)
		r.typeOK("// mine\n")
	}
	r.state("two dirty", func(s State) bool { return s.Unsaved == 2 })
	rep := r.saveAllClose() // R95: SaveAll, then Close
	if st.get("/mem/ws/a.go") == sample {
		t.Fatal("a.go was not saved")
	}
	if !slices.Equal(rep.unsaved, []string{"b.go"}) || !slices.Equal(rep.unknown, []string{"b.go"}) ||
		!errors.Is(rep.err, ErrUnsaved) || strings.Contains(rep.err.Error(), "a.go") {
		t.Fatalf("Unsaved %v, Unknown %v, Err %v", rep.unsaved, rep.unknown, rep.err)
	}
}
