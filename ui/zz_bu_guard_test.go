package ui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/gitlist"
)

type panicInvalidateHost struct {
	blameHost
	arm bool
}

func (h *panicInvalidateHost) InvalidateAt(at time.Time) {
	if h.arm {
		h.arm = false
		panic("host InvalidateAt fault")
	}
	h.blameHost.InvalidateAt(at)
}

// stepBlame's defer catch wraps port.Host.InvalidateAt and non-blame calls.
// A panic in the host's InvalidateAt must reach the workspace's R100 guard
// (Panics / OnPanic), not be swallowed and misreported as a git-blame fault.
func TestZZBUBlameGuardDoesNotSwallowHostPanic(t *testing.T) {
	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	var onPanic atomic.Int32
	ms := &memStore{files: map[string][]byte{"/remote/ws/a.go": []byte("package a\n")}}
	w, _, _ := openBlameWS(t, Config{
		Root:    "/remote/ws",
		Remote:  true,
		Store:   ms,
		Strict:  false,
		OnPanic: func(string, any, []byte) { onPanic.Add(1) },
		Blame: func(context.Context, string, int64, bool, string, string) (*gitlist.Blame, error) {
			return &gitlist.Blame{NotInHead: true}, nil
		},
	}, "a.go")

	ph := &panicInvalidateHost{arm: true}
	w.Frame(ph, port.FrameInfo{Size: port.Point{X: 1200, Y: 600}, Scale: 1, Now: now}, &testCanvas{keep: true}, testShaper{W: 8})

	n, _ := w.Panics()
	if n == 0 || onPanic.Load() == 0 {
		t.Fatalf("host InvalidateAt panic swallowed by stepBlame guard: Panics=%d OnPanic=%d blame.off=%v msg=%q",
			n, onPanic.Load(), w.blame.off, w.msg)
	}
	if w.blame.off {
		t.Fatalf("blame turned off on unrelated host InvalidateAt panic (msg=%q)", w.msg)
	}
}
