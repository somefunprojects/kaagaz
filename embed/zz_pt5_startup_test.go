package embed

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/port"
)

// BIG: makeWorkspace calls unbounded ws.WaitTop(e.ctx) before installing ws
// and closing e.ready. When gitTop takes 2 s (slow disk / stalled ancestor),
// the first real workspace frame (and Open) is blocked for the full 2 s — even
// when using a non-local host Store that needs no local disk access.
func TestZZPt5SlowWaitTopDelaysFirstWorkspaceFrame(t *testing.T) {
	root := "/mem/ws-pt5-slowtop"
	want := filepath.Join(filepath.Clean(root), ".git")
	var once sync.Once
	stop := diskguard.Observe(func(op, path string) {
		if op == "stat" && strings.HasSuffix(path, ".git") && path == want {
			once.Do(func() { time.Sleep(2 * time.Second) })
		}
	})
	defer stop()

	st := newMemStore(map[string]string{root + "/a.go": sample})
	start := time.Now()
	r := newRig(t, Options{Root: root, Store: st, Layout: LayoutFile})

	// Confirm the blank-canvas Frame runs immediately (UI thread is not frozen).
	r.sf.on(func(port.Client, port.Host) {})
	blankElapsed := time.Since(start)

	// Measure when the first real workspace frame (ws installed) arrives.
	waitFor(t, "workspace installed", func() bool {
		return r.ed.cl.ws.Load() != nil
	})
	wsElapsed := time.Since(start)
	t.Logf("blank Frame=%v, workspace installed=%v", blankElapsed, wsElapsed)

	if wsElapsed >= time.Second {
		t.Fatalf("BIG: unbounded WaitTop delayed workspace install / first workspace frame by %v (blank Frame took %v)", wsElapsed, blankElapsed)
	}
}
