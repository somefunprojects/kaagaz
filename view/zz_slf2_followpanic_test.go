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

// Q2 of round 2: with TestZZSLFFollowReadPanicLeavesAFolderHeldAfterClose
// skipped again (its rule P status check waits for the stale-look counter),
// no other test drives the quiet follow's read (placeForLook, quiet ->
// rebind -> rebindWhy) into a panic. This is that test without the status
// check: the folder the panicking read bound is released, and nothing is
// held after Close (R109).
func TestZZSLF2QuietFollowReadPanicReleasesFolder(t *testing.T) {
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
			panic("slf2: the quiet follow's read")
		}
	}
	st.mu.Unlock()
	func() {
		defer func() { _ = recover() }()
		d.CheckDisk()
	}()
	d.WaitSave()
	if !once.Load() {
		t.Fatal("premise: the quiet follow's read never panicked")
	}
	d.Close()
	if n := filestore.HeldDirs(); n != before {
		t.Fatalf("%d folders held after Close (%d before the open)", n, before)
	}
}
