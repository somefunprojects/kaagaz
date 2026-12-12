package view

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// small (rule S, last review): a look refused as stale sets lookOwed "so it
// runs again"; its retry clears lookOwed at entry. If that retry panics (a
// host store's Read), lookPanicked bumps lookSeq and nothing else: the look
// that was owed is owed no more, and nothing is scheduled. The tab goes on
// showing the file as it was, with the change on disk never looked at
// until some later event.
//
// On 73aec4c70 the first look here commits what it read (the change), so
// the tab says so; the panic never happens because nothing retries.
//
// Promise attacked: "A look refused as stale sets lookOwed, so it runs
// again" and "A panicking look bumps lookSeq and writes nothing else" (it
// has written lookOwed = false).
func TestZZRSFPanickingRetryLookLeavesNothingOwed(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.go")
	writeAside(t, p, "base\n")
	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	d.SetOnPanic(func(string, any, []byte) {})

	// L1 is held before its read.
	hold, held, release := srHoldOnce()
	st.mu.Lock()
	st.onBeforeRd = func(context.Context, string) { hold() }
	st.mu.Unlock()
	l1 := make(chan any, 1)
	go func() {
		defer func() { l1 <- recover() }()
		d.CheckDisk()
	}()
	<-held

	// L2, a whole look, finds nothing new and commits: lookSeq moves.
	d.CheckDisk()

	// The file changes; L1 reads it, is refused as stale, and retries. The
	// retry's read panics.
	writeAside(t, p, "agent\n")
	var reads atomic.Int32
	st.mu.Lock()
	st.onBeforeRd = nil
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) {
		if reads.Add(1) == 1 {
			panic("rsf: the retry's read panics")
		}
	}
	st.mu.Unlock()
	close(release)
	if r := <-l1; r == nil {
		t.Fatalf("premise: the retry look panicked (reads=%d)", reads.Load())
	}

	owed := false
	d.locked(func() { owed = d.lookOwed })
	sv, why := d.Status()
	if sv != SaveDiskChanged && !owed {
		t.Fatalf("the file holds a change no look committed, the refused look's retry panicked, and no look is owed: Status=(%v, %q) lookOwed=%v", sv, why, owed)
	}
}
