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

// BIG (R106 ghost miss on retired no-base exclusive create over a hung store):
// A document opened before its folder exists has no base (d.base.entry is
// zero). When its first save starts, r.entry = d.base.entry (zero). If the
// save hangs inside Local.Replace and the person discards it (e.g. Quit ->
// Discard all over a hung save), retireRecLocked records the ghost under
// key "name:"+d.Path because r.entry.IsZero(). When the hung save finishes
// creating the file, Local.Read returns a non-zero id.Entry, so ghostOf
// looks up "entry:<dev>:<ino>:a.go", misses the ghost, and merge silently
// brings the discarded save's text back into the buffer (and a reopen shows
// no GhostNote).
func TestZZRWNobaseHungSaveDiscardedSilentlyMergesGhost(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	p := filepath.Join(dir, "a.go")

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r39Type(t, d, "", "DISCARDED\n")

	// Hold Save #1 (exclusive create) inside Local.Replace (hung store).
	var fired atomic.Bool
	held := make(chan struct{})
	release := make(chan struct{})
	st.mu.Lock()
	st.onReplace = func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error, bool) {
		if fired.CompareAndSwap(false, true) {
			close(held)
			<-release
			res, err := st.Local.Replace(ctx, name, expect, hash, data, opt)
			return res, err, true
		}
		return filestore.Result{}, nil, false
	}
	st.mu.Unlock()

	d.Save(false)
	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("exclusive create never reached Replace")
	}

	// Person discards over the hung save (as Quit -> Discard all does).
	d.Discard()
	d.WaitSave()
	if got := d.Buf.Snapshot().Text().String(); got != "" {
		t.Fatalf("premise: Discard did not reload empty buffer: %q", got)
	}

	// Hung save finishes and lands "DISCARDED\n" on disk.
	close(release)
	waitNoWrite(t)
	if got := readFile(t, p); got != "DISCARDED\n" {
		t.Fatalf("premise: hung save did not land: %q", got)
	}

	// Subsequent look + merge MUST ask about the ghost (R106), never silently
	// merge the discarded text back into the buffer.
	for range 20 {
		d.CheckDisk()
		d.MergeDisk(Agent)
		d.WaitSave()
		if d.Buf.Snapshot().Text().String() != "" || d.DiskConflict() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if got := d.Buf.Snapshot().Text().String(); got != "" {
		t.Fatalf("BIG: R106 violated — discarded no-base exclusive create was silently merged back into buffer: %q", got)
	}
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("BIG: R106 violated — ghost was not asked about: Status=(%v, %q)", sv, why)
	}
}
