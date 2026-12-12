package view

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Restates TestZZS3NDetachedSaveGhostLostWhenDiscardLookAlreadyRead
// (d8abc9949, zz_s3n_attack_test.go; ruling 2026-12-03): the same
// scenario and assertion, with its fixed 20 ms sleep (review round 2:
// a test fault under load) replaced by an event.

// waitNoWrite waits until no goroutine runs a document's save (write).
func waitNoWrite(t *testing.T) {
	t.Helper()
	buf := make([]byte, 1<<20)
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		n := runtime.Stack(buf, true)
		if !strings.Contains(string(buf[:n]), "view.(*Document).write(") {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the detached save never ended")
}

func TestRuleWRestatedDetachedSaveGhostLostWhenDiscardLookAlreadyRead(t *testing.T) {
	top := t.TempDir()
	p := filepath.Join(top, "a.go")
	writeAside(t, p, "base\n")

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	r39Type(t, d, "base", "GHOST ")

	// Hold Save #1 inside Store.Replace.
	var repFired atomic.Bool
	repHeld := make(chan struct{})
	repRelease := make(chan struct{})
	st.mu.Lock()
	st.onReplace = func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error, bool) {
		if repFired.CompareAndSwap(false, true) {
			close(repHeld)
			<-repRelease
			res, err := st.Local.Replace(ctx, name, expect, hash, data, opt)
			return res, err, true
		}
		return filestore.Result{}, nil, false
	}
	st.mu.Unlock()

	d.Save(false)
	select {
	case <-repHeld:
	case <-time.After(5 * time.Second):
		t.Fatal("save never reached Replace")
	}

	// Pass Discard reload's Read #1 (reloadRead), hold Read #2 (look(afterOther))
	// AFTER it reads "base\n".
	var reads atomic.Int32
	afterReadHeld := make(chan struct{})
	afterReadRelease := make(chan struct{})
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) {
		if reads.Add(1) == 2 {
			close(afterReadHeld)
			<-afterReadRelease
		}
	}
	st.mu.Unlock()

	d.Discard()
	select {
	case <-afterReadHeld:
	case <-time.After(5 * time.Second):
		t.Fatal("discard look(afterOther) never finished reading")
	}

	// Now Save #1 writes "GHOST base\n" and calls detachedEnd() while
	// FlightDiscard is still in flight.
	close(repRelease)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if readFile(t, p) == "GHOST base\n" {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	// The event, in place of a fixed 20 ms: the detached save's goroutine
	// has ended (its detachedEnd, which looks and bails on busy, is the
	// last thing it does).
	waitNoWrite(t)

	// Release FlightDiscard's look(afterOther) with its pre-ghost "base\n".
	close(afterReadRelease)
	d.WaitSave()

	sv, why := d.Status()
	if sv == SaveIdle {
		t.Fatalf("detached save ghost dropped by detachedEnd while FlightDiscard was in flight: status=(%v, %q), disk=%q, buf=%q",
			sv, why, readFile(t, p), d.Buf.Snapshot().Text().String())
	}
}
