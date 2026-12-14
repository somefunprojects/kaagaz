package filestore

import (
	"crypto/sha256"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// "Every open small file is re-hashed within about liveWatches * Poll."
// The sweep fires when (ticks + phase) mod N == 0 with N read fresh on each
// tick, so that holds only while N stands still. Here one or two other
// documents open and close between the victim's ticks, each time leaving an
// N that does not divide the victim's next (ticks + phase). N never exceeds
// the starting count plus a handful, and the victim, rewritten with the same
// stat (the case the sweep exists for), is not re-read in 12 times N ticks;
// it would not be for as long as the pattern lasts. This schedule is chosen
// by the test (it knows the counter); documents opening and closing at
// random only make the wait random with no upper bound.
func TestZZWst2SweepStarvedWhileNChangesBetweenTicks(t *testing.T) {
	// Other documents: their own disk, a poll of an hour.
	ofs := newMemfs(volume{excl: true})
	const spare = 12
	for i := range spare {
		ofs.put(fmt.Sprintf("/o%d.txt", i), "o", 0o644)
	}
	others := Local{Poll: time.Hour, sys: newSyncMemSys(ofs)}
	var open []func()
	// The victim's poll may still run a look after its cancel returns
	// (Watch promises calls only until cancel): the hook holds openMu and
	// checks on, so the closer stops it first, then takes open alone.
	var on atomic.Bool
	var openMu sync.Mutex
	defer func() {
		on.Store(false)
		openMu.Lock()
		defer openMu.Unlock()
		for _, c := range open {
			c()
		}
	}()

	fs := newMemfs(volume{excl: true})
	n := fs.put("/v.txt", "old", 0o644)
	hs := &wst2Sys{syncMemSys: newSyncMemSys(fs), base: "v.txt"}
	l := Local{Poll: 3 * time.Millisecond, sys: hs}

	setOpen := func(k int) {
		for len(open) > k {
			open[len(open)-1]()
			open = open[:len(open)-1]
		}
		for len(open) < k {
			c, err := others.Watch(fmt.Sprintf("/o%d.txt", len(open)), func(Identity) {})
			if err != nil {
				panic(err)
			}
			open = append(open, c)
		}
	}
	var phase uint64
	var ticks, maxN, looks atomic.Int64
	hs.hook = func() { // on the victim's goroutine, at the start of each look
		openMu.Lock()
		defer openMu.Unlock()
		if !on.Load() {
			return
		}
		looks.Add(1)
		next := uint64(ticks.Add(1)) + phase + 1 // the victim's next (ticks + phase)
		base := liveWatches.Load() - int64(len(open))
		k := 0
		for k < spare && next%uint64(base+int64(k)) == 0 {
			k++
		}
		setOpen(k)
		if now := liveWatches.Load(); now > maxN.Load() {
			maxN.Store(now)
		}
	}

	// So that the victim's first tick is no sweep either: enough other
	// documents open before it that N does not divide its first count.
	for k := 0; k < spare; k++ {
		first := watchPhase.Load() + uint64(k) + 2 // phase the victim will get, plus tick 1
		if first%uint64(liveWatches.Load()+int64(k)+1) != 0 {
			setOpen(k)
			break
		}
	}

	var mu sync.Mutex
	var got []Identity
	cancel, err := l.Watch("/v.txt", func(id Identity) {
		mu.Lock()
		got = append(got, id)
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	phase = watchPhase.Load() // the victim was the last to register
	on.Store(true)

	text := "NEW"
	hs.do(func(fs *memfs) { fs.writeInto(n, text, true) }) // same size, same times
	want := Hash(sha256.Sum256([]byte(text)))
	noticed := func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, id := range got {
			if id.Hashed && id.Hash == want {
				return true
			}
		}
		return false
	}
	deadline := time.Now().Add(30 * time.Second)
	for !noticed() && time.Now().Before(deadline) {
		if m := maxN.Load(); m > 0 && looks.Load() >= 12*m+50 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond)
	if !noticed() {
		t.Fatalf("a same-stat rewrite was not noticed in %d looks while the number of live watches never exceeded %d: no sweep fell on this watch", looks.Load(), maxN.Load())
	}
}
