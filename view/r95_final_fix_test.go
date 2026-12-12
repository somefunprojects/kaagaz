package view

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Attack: queued cmd-S during an in-flight save when the file is deleted does
// NOT auto-confirm the newly discovered DiskConflict, AND a subsequent explicit
// cmd-S pressed AFTER the conflict is shown DOES confirm ("keep mine") and
// recreates the file with the user's text.
func TestR95FinalFixExplicitCmdSAfterDeletedConflictStillSaves(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	local := filestore.Local{Poll: time.Hour}
	if err := os.WriteFile(path, []byte("v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(release) })

	var mu sync.Mutex
	calls := 0
	st := &rev2h13HookStore{
		base: local,
		onReplace: func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			if n == 1 {
				select {
				case entered <- struct{}{}:
				default:
				}
				<-release
			}
			return local.Replace(ctx, name, expect, h, content, o)
		},
	}

	doc, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	rev2h13Edit(t, doc, "v2\n")
	if !doc.Save(false) {
		t.Fatal("first Save did not start")
	}
	<-entered

	// Queued cmd-S before conflict exists.
	rev2h13Edit(t, doc, "v3\n")
	if !doc.Save(false) {
		t.Fatal("queued Save did not queue")
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	relOnce.Do(func() { close(release) })
	doc.WaitSave()

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("queued cmd-S should not have recreated deleted file, stat err=%v", err)
	}
	if !doc.DiskConflict() {
		t.Fatalf("expected DiskConflict after deletion")
	}

	// Explicit second cmd-S AFTER conflict is shown MUST still save ("keep mine").
	if !doc.Save(false) {
		t.Fatal("explicit Save after DiskConflict did not start")
	}
	doc.WaitSave()

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("explicit Save after DiskConflict did not recreate file: %v", err)
	}
	if string(got) != "v1\nv2\nv3\n" {
		t.Fatalf("explicit Save wrote %q, want %q", string(got), "v1\nv2\nv3\n")
	}
	if doc.DiskConflict() {
		t.Fatal("DiskConflict should be cleared after explicit Save succeeded")
	}
}

// Attack: queued cmd-S during an in-flight Reload when the file is replaced
// with binary does NOT overwrite the binary file; explicit cmd-S after the
// conflict is shown DOES overwrite it.
func TestR95FinalFixQueuedCmdSDuringReloadNeverOverwritesBinaryConflict(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	local := filestore.Local{Poll: time.Hour}
	if err := os.WriteFile(path, []byte("v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	doc, err := OpenDocument(context.Background(), local, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	// Replace with binary and trigger DiskConflict via Save.
	bin := []byte{0xff, 0xfe, 0x00, 0x01, 0x80, 0x90}
	if err := os.WriteFile(path, bin, 0o600); err != nil {
		t.Fatal(err)
	}
	rev2h13Edit(t, doc, "v2\n")
	if !doc.Save(false) {
		t.Fatal("initial Save did not start")
	}
	doc.WaitSave()
	if !doc.DiskConflict() {
		t.Fatal("premise: expected DiskConflict after binary replacement")
	}

	// Explicit cmd-S after conflict is shown DOES overwrite binary file.
	if !doc.Save(false) {
		t.Fatal("explicit Save after binary DiskConflict did not start")
	}
	doc.WaitSave()

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(got, bin) || string(got) != "v1\nv2\n" {
		t.Fatalf("explicit Save after binary conflict got %q, want %q", got, "v1\nv2\n")
	}
}
