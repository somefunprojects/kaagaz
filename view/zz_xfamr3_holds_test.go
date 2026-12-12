// Cross-family review round 3 of view.Document.HoldsBytes (commit c9cee9d99).

package view

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// SMALL: Reload guards d.bringing(text) with `if id.Hashed` (view/document.go:1798).
// When reloading a deleted file, reloadRead returns Identity{Exists: false, Hashed: false},
// so d.ext.isLanding stays false across Buf.Apply -> d.mu.Lock(). Inside that window
// while the reload is actively landing, Document.HoldsBytes fails to refuse and
// evaluates holdsLocked against the stale pre-reload d.format (e.g. BOM: true),
// certifying that the newly-emptied buffer holds the 3-byte BOM file "\xef\xbb\xbf".
func TestZZXfamR3HoldsBytesDuringUnhashedDeletedReload(t *testing.T) {
	t.Run("deleted BOM file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "a.go")
		if err := os.WriteFile(path, []byte("\xef\xbb\xbfpackage p\nfunc Foo() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		st := filestore.Local{Poll: time.Hour}
		d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)

		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}

		bomOnlyHash := sha256.Sum256([]byte("\xef\xbb\xbf"))
		var observed, holdsDuringLanding atomic.Bool
		var gotFmt buffer.Format
		cancel := d.Buf.Subscribe(func(ev buffer.Event) {
			if ev.After.Text().Len() != 0 {
				return
			}
			observed.Store(true)
			f, ok := d.HoldsBytes(ev.After, bomOnlyHash)
			if ok {
				gotFmt = f
				holdsDuringLanding.Store(true)
			}
		})
		defer cancel()

		if !d.Reload() {
			t.Fatal("setup: Reload did not start")
		}
		d.WaitSave()

		if !observed.Load() {
			t.Fatal("setup: subscriber did not observe Reload's empty-buffer commit")
		}
		if holdsDuringLanding.Load() {
			t.Fatalf("HoldsBytes returned (format=%+v, ok=true) for BOM-only hash while an unhashed reload of a deleted file was landing; want ok=false", gotFmt)
		}
	})

	t.Run("deleted plain UTF-8 file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "b.go")
		if err := os.WriteFile(path, []byte("package p\nfunc Foo() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		st := filestore.Local{Poll: time.Hour}
		d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)

		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}

		emptyHash := sha256.Sum256(nil)
		var observed, holdsDuringLanding atomic.Bool
		cancel := d.Buf.Subscribe(func(ev buffer.Event) {
			if ev.After.Text().Len() != 0 {
				return
			}
			observed.Store(true)
			if _, ok := d.HoldsBytes(ev.After, emptyHash); ok {
				holdsDuringLanding.Store(true)
			}
		})
		defer cancel()

		if !d.Reload() {
			t.Fatal("setup: Reload did not start")
		}
		d.WaitSave()

		if !observed.Load() {
			t.Fatal("setup: subscriber did not observe Reload's empty-buffer commit")
		}
		if holdsDuringLanding.Load() {
			t.Fatal("HoldsBytes returned ok=true for empty hash while an unhashed reload of a deleted file was landing; want ok=false")
		}
	})
}
