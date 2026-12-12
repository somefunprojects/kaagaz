package view_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// TestZZXfamr3StampSureFalseDuringReloadOfDeletedFile attacks Document.StampSure
// at the !id.Hashed edge of Document.Reload (view/document.go reloadFn).
//
// reloadFn only calls defer d.bringing(text)() when id.Hashed is true. When the
// file was deleted on disk (ENOENT), filestore.Local.Read returns id.Exists=false
// and id.Hashed=false, so d.ext.isLanding remains false across d.Buf.Apply (which
// replaces the buffer text with "") until reloadFn takes d.mu and commits
// d.seen=id (Exists=false) and d.format=ns.Format(). Inside that window
// StampSure returns sure=true with a torn stamp: new text "" paired with stale
// onDisk=true and stale format (e.g. BOM=true).
func TestZZXfamr3StampSureFalseDuringReloadOfDeletedFile(t *testing.T) {
	cases := []struct {
		name    string
		initial []byte
		wantBOM bool
	}{
		{"EmptyFile", nil, false},
		{"BOMOnlyFile", []byte{0xEF, 0xBB, 0xBF}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "a.go")
			if err := os.WriteFile(p, tc.initial, 0o644); err != nil {
				t.Fatal(err)
			}
			d, err := view.OpenDocument(context.Background(), filestore.Local{}, p, buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()

			if !d.OnDisk() {
				t.Fatal("premise: existing file opened with OnDisk=false")
			}

			// Make an unsaved edit so Reload applies a buffer transaction.
			cur := d.Buf.Snapshot()
			cs, err := change.New(cur.Text().Len(), change.Replace{Start: cur.Text().Len(), End: cur.Text().Len(), Text: "// draft\n"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: cur.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
			if !d.Modified() {
				t.Fatal("premise: document not modified")
			}

			// Delete the file on disk, then Reload.
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}

			observed := make(chan struct{})
			var (
				gotText   string
				gotOnDisk bool
				gotMod    bool
				gotFmt    buffer.Format
				gotSure   bool
			)
			seen := false
			cancel := d.Buf.Subscribe(func(ev buffer.Event) {
				if seen {
					return
				}
				seen = true
				snap, onDisk, mod, f, sure := d.StampSure()
				gotText = snap.Text().String()
				gotOnDisk = onDisk
				gotMod = mod
				gotFmt = f
				gotSure = sure
				close(observed)
			})
			defer cancel()

			if !d.Reload() {
				t.Fatal("premise: Reload did not start")
			}
			select {
			case <-observed:
			case <-time.After(10 * time.Second):
				t.Fatal("premise: Reload never applied")
			}

			if gotText != "" {
				t.Fatalf("premise: expected reloaded deleted text \"\", got %q", gotText)
			}
			if !gotOnDisk || gotFmt.BOM != tc.wantBOM {
				t.Fatalf("premise: expected stale onDisk=true BOM=%v before reloadFn d.mu commit, got onDisk=%v fmt=%+v", tc.wantBOM, gotOnDisk, gotFmt)
			}
			if gotSure {
				t.Errorf("StampSure() returned sure=true during Reload of deleted file while stamp is torn (text=%q, stale onDisk=%v, mod=%v, stale fmt=%+v)",
					gotText, gotOnDisk, gotMod, gotFmt)
			}
		})
	}
}
