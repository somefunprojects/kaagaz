package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestZZP1Review2LateConfirmWipesNewerConfirm reproduces the guard bug in
// Workspace.confirm (ui/defconfirm.go:95-98):
//
//	if w.defConf != c || dropped || !w.onPlace(c) {
//		w.defConf = nil
//		return
//	}
//
// When a superseded confirm c1 finishes after a newer lookup's confirm c2 has
// been installed in w.defConf, c1 sees w.defConf != c1 and unconditionally
// clears w.defConf = nil, wiping out c2. When c2 subsequently completes with a
// Stale result, c2 sees w.defConf != c2 (it is nil) and silently drops the
// Stale warning.
func TestZZP1Review2LateConfirmWipesNewerConfirm(t *testing.T) {
	r := newDefRig(t)

	c1Entered := make(chan struct{})
	c1Release := make(chan struct{})
	c2Entered := make(chan struct{})
	c2Release := make(chan struct{})

	var mu sync.Mutex
	calls := 0
	r.w.SetDefFast(func(_ context.Context, q DefRequest) (wire.LookupResult, Confirm, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			// First lookup: jump to Helper in b.go; its confirm finishes late,
			// only after c1Release (simulating a confirm that ran past dropConfirm).
			return defAt("b.go"), func(_ context.Context) (wire.LookupResult, bool, error) {
				close(c1Entered)
				<-c1Release
				return wire.LookupResult{}, false, context.Canceled
			}, nil
		}
		// Second lookup: jump to Other in c.go; its confirm finds it moved to line 1.
		return defAt("c.go"), func(_ context.Context) (wire.LookupResult, bool, error) {
			close(c2Entered)
			<-c2Release
			moved := wire.LookupResult{
				Groups: []wire.HitGroup{{Hits: []wire.LookupHit{{Path: "c.go", Line: 1, Col: 1}}}},
			}
			return moved, false, nil
		}, nil
	})

	// Lookup 1: cmd-click Helper -> jumps to b.go and starts confirm c1.
	r.press(r.point("Helper"), port.ModCmd)
	r.until("lookup 1 landed in b.go", func() bool {
		r.frame()
		return r.w.Summary().File == "b.go"
	})
	select {
	case <-c1Entered:
	case <-time.After(5 * time.Second):
		t.Fatal("confirm c1 never started")
	}

	// Switch back to a.go and trigger Lookup 2 (Other -> c.go) while c1 is still in flight.
	if err := r.w.Open(r.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	r.frame()
	r.press(r.point("Other"), port.ModCmd)
	r.until("lookup 2 landed in c.go", func() bool {
		r.frame()
		return r.w.Summary().File == "c.go"
	})
	select {
	case <-c2Entered:
	case <-time.After(5 * time.Second):
		t.Fatal("confirm c2 never started")
	}

	// Release late confirm c1 first; let its UI callback run while c2 is active.
	close(c1Release)
	r.until("c1 UI callback drained (checks == 1)", func() bool {
		r.frame()
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		return r.w.checks == 1
	})

	// Now release confirm c2 with a moved (Stale) result.
	close(c2Release)
	r.until("c2 UI callback drained (checks == 0)", func() bool {
		r.frame()
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		return r.w.checks == 0
	})
	r.frame()

	if msg := r.w.Message(); !strings.Contains(msg, "Stale") || !strings.Contains(msg, "c.go:1") {
		t.Fatalf("late confirm c1 wiped newer confirm c2: strip=%q (want Stale · Other now c.go:1)", msg)
	}
}
