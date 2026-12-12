package filestore

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Restates TestZZWstOneWatchCallbackRunsTwiceAtOnce against Local.Watch:
// one watch's callback never runs twice at once and is never handed an older
// look after a newer one.
func TestWatchStatCallbackNeverRunsTwiceAtOnce(t *testing.T) {
	fs := newMemfs(volume{excl: true})
	n := fs.put("/cb.txt", "0", 0o644)
	sm := newSyncMemSys(fs)
	l := Local{Poll: time.Millisecond, sys: sm}

	var in, overlaps, calls atomic.Int32
	var mu sync.Mutex
	var order []int64

	cancel, err := l.Watch("/cb.txt", func(id Identity) {
		if in.Add(1) > 1 {
			overlaps.Add(1)
		}
		mu.Lock()
		order = append(order, id.Size)
		mu.Unlock()
		_ = fmt.Sprint(id.Size)
		time.Sleep(3 * time.Millisecond) // outlasts three polls: a second delivery started meanwhile would overlap
		calls.Add(1)
		in.Add(-1)
	})
	if err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		size := 1
		for {
			select {
			case <-stop:
				return
			default:
			}
			size++
			data := strings.Repeat("a", size)
			sm.do(func(fs *memfs) { fs.writeInto(n, data, false) })
			time.Sleep(time.Millisecond / 2)
		}
	}()

	deadline := time.Now().Add(3 * time.Second)
	for calls.Load() < 40 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	close(stop)
	wg.Wait()
	cancel()

	if calls.Load() < 10 {
		t.Fatalf("premise: callback ran only %d times", calls.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	back := 0
	for k := 1; k < len(order); k++ {
		if order[k] < order[k-1] {
			back++
		}
	}
	if o := overlaps.Load(); o > 0 || back > 0 {
		t.Fatalf("after %d callbacks, one watch ran twice at once %d time(s) and went backwards %d time(s)", len(order), o, back)
	}
}
