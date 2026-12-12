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

// Final adversarial R95 review (e72cc4e6): failing tests only.

// BIG 1 (Never #2 — Wrong bytes saved):
// When cmd-S (Save(false)) is pressed while an earlier save is in flight and
// before any DiskConflict exists, saveLocked queues d.asked with
// noConflict=false. If the in-flight save discovers that the file was deleted
// on disk (setting state=SaveDiskChanged, diskRead=true, disk={Exists:false}),
// Document.end immediately replays d.asked into saveLocked, which treats the
// pre-conflict queued cmd-S as answering "keep mine" (shown = d.disk) and
// silently recreates the deleted file on disk without ever asking the user.
func TestZZR95FinalQueuedCmdSNeverRecreatesDeletedDiskConflict(t *testing.T) {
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

	// Edit 1 + first cmd-S enters Store.Replace and blocks.
	rev2h13Edit(t, doc, "v2\n")
	if !doc.Save(false) {
		t.Fatal("premise: first Save(false) did not start")
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: first Save never entered Store.Replace")
	}

	// While first save is in flight (no DiskConflict yet), user edits and presses
	// cmd-S again, queuing d.asked.
	if doc.DiskConflict() {
		t.Fatal("premise: unexpected DiskConflict before deletion")
	}
	rev2h13Edit(t, doc, "v3\n")
	if !doc.Save(false) {
		t.Fatal("premise: queued Save(false) did not queue")
	}

	// File is deleted on disk before first save's Replace runs.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	relOnce.Do(func() { close(release) })
	doc.WaitSave()

	if data, err := os.ReadFile(path); err == nil {
		t.Fatalf("queued cmd-S from before deletion silently recreated deleted file on disk with %q (DiskConflict=%v)", string(data), doc.DiskConflict())
	}
	if !doc.DiskConflict() {
		t.Fatalf("expected DiskConflict after file was deleted on disk, got state=%+v", doc.CloseState())
	}
}

// BIG 1b (Never #2 — Wrong bytes saved):
// Same root cause as above when the file on disk is replaced by binary bytes
// while a save is in flight and a second cmd-S was queued before the conflict
// existed: Document.end replays d.asked, adopts shown = d.disk (the binary
// file's identity), and silently overwrites the binary file on disk.
func TestZZR95FinalQueuedCmdSNeverOverwritesBinaryDiskConflict(t *testing.T) {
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
		t.Fatal("premise: first Save(false) did not start")
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: first Save never entered Store.Replace")
	}

	// Queue a second cmd-S before the binary conflict exists.
	rev2h13Edit(t, doc, "v3\n")
	if !doc.Save(false) {
		t.Fatal("premise: queued Save(false) did not queue")
	}

	// Replace the file on disk with binary bytes.
	bin := []byte{0xff, 0xfe, 0x00, 0x01, 0x80, 0x90}
	if err := os.WriteFile(path, bin, 0o600); err != nil {
		t.Fatal(err)
	}
	relOnce.Do(func() { close(release) })
	doc.WaitSave()

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, bin) {
		t.Fatalf("queued cmd-S from before binary replacement silently overwrote binary file on disk: got %q, want %x (DiskConflict=%v)", got, bin, doc.DiskConflict())
	}
	if !doc.DiskConflict() {
		t.Fatalf("expected DiskConflict after binary replacement on disk, got state=%+v", doc.CloseState())
	}
}
