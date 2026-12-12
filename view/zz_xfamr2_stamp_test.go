package view_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func utf16LEWithBOM(s string) []byte {
	var buf bytes.Buffer
	b := buffer.New(rope.FromString(s), buffer.Options{})
	_ = view.EncodeAs(&buf, b.Snapshot(), buffer.Format{Encoding: buffer.UTF16LE, BOM: true})
	return buf.Bytes()
}

// TestZZXfamr2StampNotTornDuringMergeFormatChange attacks Document.Stamp's
// promise that (text, onDisk, mod, format) are one consistent snapshot whose
// EncodeAs(text, format) is what a save of that text would write.
//
// In Document.merge, d.applyExact updates d.Buf to the incoming text (while
// d.bringing makes Modified false), BEFORE commitMergeLocked acquires d.mu
// and sets d.format = format. Observing Stamp() in that window (synchronously
// via Buf.Subscribe, before d.mu is taken by commitMergeLocked) returns the
// NEW text paired with the OLD format: EncodeAs(text, format) produces bytes
// that match neither the pre-merge file, nor the post-merge disk file, nor
// what a save of this document would write.
func TestZZXfamr2StampNotTornDuringMergeFormatChange(t *testing.T) {
	t1 := "package a\n\nfunc A() int { return 222 }\n"
	t2 := "package a\n\nfunc A() int { return 333 }\n"
	bomT1 := append([]byte{0xEF, 0xBB, 0xBF}, []byte(t1)...)
	u16T1 := utf16LEWithBOM(t1)

	cases := []struct {
		name     string
		newBytes []byte
		wantEnc  buffer.Encoding
		wantBOM  bool
	}{
		{"UTF8BOM", bomT1, buffer.UTF8, true},
		{"UTF16LEBOM", u16T1, buffer.UTF16LE, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "a.go")
			if err := os.WriteFile(p, []byte(t2), 0o644); err != nil {
				t.Fatal(err)
			}
			d, err := view.OpenDocument(context.Background(), filestore.Local{}, p, buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()

			if err := os.WriteFile(p, tc.newBytes, 0o644); err != nil {
				t.Fatal(err)
			}

			observed := make(chan struct{}, 1)
			var (
				gotText   string
				gotOnDisk bool
				gotMod    bool
				gotFmt    buffer.Format
				gotBytes  []byte
			)
			seen := false
			cancel := d.Buf.Subscribe(func(ev buffer.Event) {
				if ev.Entry.Actor != view.Agent || seen {
					return
				}
				seen = true
				snap, onDisk, mod, f := d.Stamp()
				var buf bytes.Buffer
				_ = view.EncodeAs(&buf, snap, f)
				gotText = snap.Text().String()
				gotOnDisk = onDisk
				gotMod = mod
				gotFmt = f
				gotBytes = buf.Bytes()
				close(observed)
			})
			defer cancel()

			deadline := time.Now().Add(10 * time.Second)
			for {
				select {
				case <-observed:
					goto check
				default:
				}
				if time.Now().After(deadline) {
					t.Fatal("premise: merge never applied the agent edit")
				}
				d.CheckDisk()
				d.MergeDisk(view.Agent)
				time.Sleep(5 * time.Millisecond)
			}

		check:
			if gotText != t1 {
				t.Fatalf("premise: expected merged text %q, got %q", t1, gotText)
			}
			if !gotOnDisk || gotMod {
				t.Fatalf("premise: expected onDisk=true mod=false in landing window, got onDisk=%v mod=%v", gotOnDisk, gotMod)
			}
			if gotFmt.Encoding != tc.wantEnc || gotFmt.BOM != tc.wantBOM {
				t.Errorf("Stamp() returned torn snapshot during merge: new text paired with stale format %+v (want Encoding=%v BOM=%v); EncodeAs wrote %d bytes (matches disk=%v, matches no-BOM t1=%v)",
					gotFmt, tc.wantEnc, tc.wantBOM, len(gotBytes), bytes.Equal(gotBytes, tc.newBytes), bytes.Equal(gotBytes, []byte(t1)))
			}
		})
	}
}

// TestZZXfamr2StampNotTornDuringReloadFormatChange checks the same torn
// Stamp() window in Document.Reload: d.Buf.Apply replaces the buffer with the
// disk text while d.bringing makes Modified false, before reloadFn takes d.mu
// and updates d.format = ns.Format().
func TestZZXfamr2StampNotTornDuringReloadFormatChange(t *testing.T) {
	t1 := "package a\n\nfunc A() int { return 222 }\n"
	bomT1 := append([]byte{0xEF, 0xBB, 0xBF}, []byte(t1)...)

	dir := t.TempDir()
	p := filepath.Join(dir, "a.go")
	if err := os.WriteFile(p, []byte(t1), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := view.OpenDocument(context.Background(), filestore.Local{}, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// Make an unsaved edit so Reload applies a buffer transaction.
	cur := d.Buf.Snapshot()
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: cur.Text().Len(), End: cur.Text().Len(), Text: "// dirty\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: cur.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !d.Modified() {
		t.Fatal("premise: document not modified")
	}

	if err := os.WriteFile(p, bomT1, 0o644); err != nil {
		t.Fatal(err)
	}

	observed := make(chan struct{}, 1)
	var (
		gotText  string
		gotMod   bool
		gotFmt   buffer.Format
		gotBytes []byte
	)
	seen := false
	cancel := d.Buf.Subscribe(func(ev buffer.Event) {
		if seen {
			return
		}
		seen = true
		snap, _, mod, f := d.Stamp()
		var buf bytes.Buffer
		_ = view.EncodeAs(&buf, snap, f)
		gotText = snap.Text().String()
		gotMod = mod
		gotFmt = f
		gotBytes = buf.Bytes()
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

	if gotText != t1 || gotMod {
		t.Fatalf("premise: expected reloaded text with mod=false, got text match=%v mod=%v", gotText == t1, gotMod)
	}
	if !gotFmt.BOM {
		t.Errorf("Stamp() returned torn snapshot during Reload: reloaded text paired with stale format %+v (want BOM=true); EncodeAs wrote %d bytes (matches disk=%v, matches no-BOM t1=%v)",
			gotFmt, len(gotBytes), bytes.Equal(gotBytes, bomT1), bytes.Equal(gotBytes, []byte(t1)))
	}
}

// TestZZXfamr2StampNotTornDuringReloadOnDiskChange checks that Document.Stamp
// also tears onDisk during Reload when a missing file (opened with onDisk=false)
// is created empty on disk and reloaded: between d.Buf.Apply (text becomes "")
// and reloadFn's d.mu lock (d.seen.Exists = true), Stamp() returns
// (text="", onDisk=false, mod=false), which tabLoaded treats as an absent file.
func TestZZXfamr2StampNotTornDuringReloadOnDiskChange(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "absent.go")
	d, err := view.OpenDocument(context.Background(), filestore.Local{}, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.OnDisk() {
		t.Fatal("premise: missing file opened with OnDisk=true")
	}

	cur := d.Buf.Snapshot()
	cs, err := change.New(0, change.Replace{Start: 0, End: 0, Text: "draft\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: cur.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	// File is now created on disk (empty, 0 bytes, Exists=true).
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	observed := make(chan struct{}, 1)
	var (
		gotText   string
		gotOnDisk bool
		gotMod    bool
	)
	seen := false
	cancel := d.Buf.Subscribe(func(ev buffer.Event) {
		if seen {
			return
		}
		seen = true
		snap, onDisk, mod, _ := d.Stamp()
		gotText = snap.Text().String()
		gotOnDisk = onDisk
		gotMod = mod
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

	if gotText != "" || gotMod {
		t.Fatalf("premise: expected reloaded empty text with mod=false, got text=%q mod=%v", gotText, gotMod)
	}
	if !gotOnDisk {
		t.Errorf("Stamp() returned torn snapshot during Reload: reloaded empty file paired with stale onDisk=false (file exists on disk)")
	}
}
