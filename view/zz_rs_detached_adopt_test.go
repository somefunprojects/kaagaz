package view

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// SMALL: A detached (retired) exclusive-create save that finishes Replace
// after Discard + Reload bound a different folder still calls adoptAt with
// created=true, clobbering d.at and d.entry back to the retired folder and
// causing the next Save on the live folder to fail.
func TestZZRSDetachedExclusiveCreateClobbersReboundIdentity(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(top, "missing", "sub")
	p := filepath.Join(sub, "a.go")

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	r39Type(t, d, "", "DISCARDED\n")

	// Let S1's exclusive Replace succeed in Local (creating missing/sub/a.go),
	// then block before Replace returns to write().
	repHeld := make(chan struct{})
	repRelease := make(chan struct{})
	var repOnce atomic.Bool
	st.mu.Lock()
	st.onReplace = func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error, bool) {
		if repOnce.CompareAndSwap(false, true) {
			res, err := st.Local.Replace(ctx, name, expect, hash, data, opt)
			close(repHeld)
			<-repRelease
			return res, err, true
		}
		return filestore.Result{}, nil, false
	}
	st.mu.Unlock()

	d.Save(false)
	select {
	case <-repHeld:
	case <-time.After(5 * time.Second):
		t.Fatal("exclusive create never finished Local.Replace")
	}

	// Replace missing/sub with a new folder dir2 holding "fresh\n", then
	// Discard (detaches S1) and Reload so d.at and d.base point to dir2.
	if err := os.RemoveAll(filepath.Join(top, "missing")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "fresh\n")

	d.Discard()
	d.WaitSave()
	liveAt := d.HeldAt()
	if !liveAt.Valid() {
		t.Fatalf("premise: Discard reload did not bind new folder")
	}

	// Release detached S1: adoptAt must not overwrite d.at/d.entry with S1's retired folder.
	close(repRelease)
	// Wait briefly for detached write goroutine to finish adoptAt + detachedEnd.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if d.HeldAt() != liveAt {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if d.HeldAt() != liveAt {
		t.Errorf("detached retired exclusive-create save clobbered d.at (live=%p, got=%p)", liveAt.Dir, d.HeldAt().Dir)
	}

	r39Type(t, d, "fresh", "mine ")
	d.Save(false)
	d.WaitSave()
	if sv, why := d.Status(); sv != SaveSaved {
		t.Fatalf("save to intact live folder failed after detached adoptAt: (%v, %q)", sv, why)
	}
}
