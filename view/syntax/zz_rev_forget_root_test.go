package syntax

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Review of t3/syntax-forget (823ffda9). The promise: "the service is never
// what keeps a buffer alive". runtime.AddCleanup(b, s.freed, k) makes the
// cleanup's function a GC root while b lives, and s.freed is bound to s. So
// s, and everything s's callbacks reach, stays reachable from the runtime.
// The real owner (ui.Workspace) gives the service SetWake(closure over w)
// and SetOnPanic(w.ownerReport): through them s reaches w, w.tabs, every
// tab's document, and so its Buffer. The Buffer is then reachable from its
// own cleanup and is never freed, the cleanup never runs, and the owner,
// the service and all their buffers become immortal. Before the change the
// map was a plain cycle (owner -> service -> buffer -> owner) that the
// collector frees whole.

// owner stands for ui.Workspace: it holds its buffers and gives the
// service callbacks bound to itself.
type revOwner struct {
	svc   *Service
	bufs  []*buffer.Buffer
	wakes atomic.Int32
}

func (o *revOwner) report(string, any, []byte) {}

func revFreed(p weak.Pointer[buffer.Buffer]) bool {
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		runtime.GC()
		if p.Value() == nil {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

// An owner dropped without forgetting its buffers (a holder that forgot to
// call Forget: the case the weak key is there for) must not keep them.
func TestZZRevForgetOwnerCallbacksDoNotPinBuffers(t *testing.T) {
	p := func() weak.Pointer[buffer.Buffer] {
		o := &revOwner{svc: NewService(okSource{})}
		o.svc.SetWake(func() { o.wakes.Add(1) })
		o.svc.SetOnPanic(o.report)
		b := buffer.New(rope.FromString("package x\n"), buffer.Options{})
		o.bufs = append(o.bufs, b)
		o.svc.Tokens(b, "f.go")
		o.svc.Wait(b)
		return weak.Make(b)
	}()
	if !revFreed(p) {
		t.Fatal("owner, service and buffer all unreachable, yet the buffer is never freed: " +
			"its cleanup (bound to the service, whose wake/onPanic reach the owner) roots it")
	}
}

// DECISIONS names "a stale Tokens of a buffer already forgotten (a closed
// editor painting once more)" as freed by the weak key. With the owner's
// callbacks bound, it is not: one Tokens after Forget pins the buffer, the
// service and the owner for good.
func TestZZRevForgetPaintAfterForgetIsFreed(t *testing.T) {
	p := func() weak.Pointer[buffer.Buffer] {
		o := &revOwner{svc: NewService(okSource{})}
		o.svc.SetWake(func() { o.wakes.Add(1) })
		b := buffer.New(rope.FromString("package x\n"), buffer.Options{})
		o.bufs = append(o.bufs, b)
		o.svc.Tokens(b, "f.go")
		o.svc.Wait(b)
		o.svc.Forget(b)         // the owner's release
		o.svc.Tokens(b, "f.go") // a closed editor paints once more
		o.svc.Wait(b)
		return weak.Make(b)
	}()
	if !revFreed(p) {
		t.Fatal("a Tokens after Forget, then the owner dropped: the buffer is never freed")
	}
}
