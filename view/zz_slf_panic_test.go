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

// SMALL (a folder handle held for the life of the process).
//
// The quiet follow's read of the path (lookAway -> readBound) asks the
// store to bind the folder it resolves. When that read panics after the
// store bound it (a host store wrapping the local disk, as embed's does),
// readBound never reaches b.Take(), so the reference is nobody's: rule P
// ends the look in the unchecked question, as promised, but the folder
// stays held after Close. R109: "nothing holds one after Close"; each such
// panic costs one of the budget's folders (64 to 4096) until exit. The same
// read in placeForSave (the away answer) and reloadFn leaks the same way.
func TestZZSLFFollowReadPanicLeavesAFolderHeldAfterClose(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "base\n")
	before := filestore.HeldDirs()
	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	d.SetOnPanic(func(string, any, []byte) {})
	if err := os.Rename(dir, filepath.Join(top, "dir2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "OTHER\n")
	var once atomic.Bool
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) {
		if once.CompareAndSwap(false, true) {
			panic("slf: the read of the path")
		}
	}
	st.mu.Unlock()
	func() {
		defer func() { recover() }()
		d.CheckDisk()
	}()
	d.WaitSave()
	if !once.Load() {
		t.Fatal("premise: the read panicked")
	}
	if sv, why := d.Status(); !d.DiskConflict() {
		t.Fatalf("premise (rule P): not asked after a look's panic: (%v, %q)", sv, why)
	}
	d.Close()
	if n := filestore.HeldDirs(); n != before {
		t.Fatalf("SMALL: %d folders held after Close (%d before the open)", n, before)
	}
}
