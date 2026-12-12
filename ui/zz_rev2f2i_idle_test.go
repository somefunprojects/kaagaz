package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Round 2 (Opus): a host's idle wait (embed's settledForShot: !Busy) under a
// steady report stream (every 20 ms) of an unchanged path with no row. After
// the first look, every 2 s window has an idle frame: for a file not open
// and for the open one.
func TestZZRev2F2iSteadyStreamLeavesIdleFrames(t *testing.T) {
	for _, c := range []struct{ name, path string }{{"not_open", "m.txt"}, {"open", "n.txt"}} {
		t.Run(c.name, func(t *testing.T) {
			r := unaccOpen(t, map[string]string{"m.txt": "m\n"})
			w := r.l.W
			text := map[string]string{"m.txt": "m\n", "n.txt": "one\n"}[c.path]
			var windows []int
			idle, frames, busy := 0, 0, 0
			start := time.Now()
			winStart := start
			for time.Since(start) < 7*time.Second {
				uiMBWrite(t, r.root, c.path, text)
				w.CheckDisk(filepath.Join(r.root, c.path))
				r.s.frame()
				frames++
				if w.Busy() {
					busy++
				} else {
					idle++
				}
				if time.Since(winStart) >= 2*time.Second {
					if time.Since(start) > 3*time.Second {
						windows = append(windows, idle)
					}
					idle, winStart = 0, time.Now()
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Logf("%s: Busy %d of %d frames; idle frames per 2 s window after 3 s: %v", c.path, busy, frames, windows)
			for _, n := range windows {
				if n == 0 {
					t.Fatalf("a 2 s window with no idle frame under a steady stream: %v", windows)
				}
			}
			if strings.Contains(r.cov(), "changed since") {
				t.Fatalf("an unchanged path marked: %q", r.cov())
			}
		})
	}
}
