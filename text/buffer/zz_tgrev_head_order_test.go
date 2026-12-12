package buffer

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/interleave"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Buffer.head() calls yield.Point("buffer.head") before b.cur.Load()
// (text/buffer/buffer.go:243). An event injected at buffer.head#1 therefore
// completes before the snapshot is loaded, so a decide-then-commit gap right
// after Snapshot() (or on the final unlocked head read before b.mu.Lock()) is
// never opened and interleave.Explore reports a false green.
func TestZZTgrevHeadYieldsAfterLoad(t *testing.T) {
	res := interleave.Explore(t, interleave.Scenario{
		Setup: func(testing.TB) interleave.World {
			b := New(rope.FromString("hello\n"), Options{})
			var stale bool
			return interleave.World{
				Op: func() {
					// Read head unlocked, then take b.mu and compare with b.cur.Load(),
					// matching apply's last loop iteration and maybeRestamp.
					s := b.Snapshot()
					b.mu.Lock()
					now := b.cur.Load()
					b.mu.Unlock()
					if !s.Fixed() && now.Fixed() {
						stale = true
					}
				},
				Events: []interleave.Event{
					{Name: "fix", Do: func() { b.Fix() }},
				},
				Check: func() error {
					if stale {
						return fmt.Errorf("Fix landed between Snapshot() and b.mu.Lock()")
					}
					return nil
				},
			}
		},
		Points: []string{"buffer.head"},
	})
	if len(res.Fails) == 0 {
		t.Fatalf("buffer.head yielded before b.cur.Load(), so fix never landed between Snapshot() and b.mu.Lock() (%s)", res.Summary())
	}
}
