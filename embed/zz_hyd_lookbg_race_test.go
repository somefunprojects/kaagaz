package embed

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG: Editor.SetLook checks e.isClosed() before acquiring e.lookMu and stores
// into e.look unconditionally before e.cl.do. When SetLook races Close or
// Sleep (passing e.isClosed() before e.closed is set, then storing after
// e.cl.drop/stopAdmitting), or runs after the editor stopped on a panic
// (e.fault != nil, where e.cl.drop already ran and e.post drops EvLook),
// Editor.Look() advances to the new look even though the workspace job and
// EvLook were both dropped.
func TestZZHydLookbgSetLookAfterStopDoesNotAdvanceLook(t *testing.T) {
	hcLax(t)
	first := view.Theme{Canvas: 0x112233ff}
	r := newRig(t, Options{Root: localRoot(t), Look: &first})
	r.open("a.go", Lines{})
	waitFor(t, "initial look applied", func() bool {
		var got port.Color
		r.sf.on(func(port.Client, port.Host) { got = r.ed.cl.ws.Load().Theme().Canvas })
		return got == first.Canvas
	})

	r.ed.cl.do(func(port.Host, *ui.Workspace) { panic("stop editor") })
	waitFor(t, "EvStopped", func() bool { return len(r.h.seen(EvStopped)) == 1 })

	nLook := len(r.h.seen(EvLook))
	second := view.Theme{Light: true, Canvas: 0xaabbccff}
	_ = r.ed.SetLook(second)
	time.Sleep(30 * time.Millisecond)

	if len(r.h.seen(EvLook)) != nLook {
		t.Fatalf("EvLook sent after stop")
	}
	if got, ok := r.ed.Look(); !ok || got.Canvas != first.Canvas {
		t.Fatalf("Editor.Look() after SetLook on stopped editor = %08x, %v; want %08x (job and EvLook were dropped)", uint32(got.Canvas), ok, uint32(first.Canvas))
	}
}
