package buffer

import (
	"bytes"
	"errors"
	"testing"
)

// Re-check of the roWhy bitmask (fix-dc2): a Fixed buffer's Save must write
// exactly the file's bytes at every step: never empty raw, never stale raw,
// never the U+FFFD text of an undecodable file. And no step may turn Fixed
// off or let an edit land.
func TestZZDC2Rev2FixedSaveBytes(t *testing.T) {
	open := func(t *testing.T, data string) *Buffer {
		t.Helper()
		b, err := Open(bytes.NewReader([]byte(data)), Options{})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	saved := func(t *testing.T, b *Buffer) string {
		t.Helper()
		var w bytes.Buffer
		if _, err := b.Save(&w); err != nil {
			t.Fatalf("Save: %v", err)
		}
		return w.String()
	}
	reload := func(t *testing.T, b *Buffer, data string) {
		t.Helper()
		if _, err := b.ReloadReadOnly(open(t, data).Snapshot()); err != nil {
			t.Fatalf("ReloadReadOnly(%q): %v", data, err)
		}
	}
	stillFixed := func(t *testing.T, b *Buffer, step string) {
		t.Helper()
		s := b.Snapshot()
		if !s.Fixed() || !s.ReadOnly() {
			t.Fatalf("%s: fixed=%v readOnly=%v, want both true", step, s.Fixed(), s.ReadOnly())
		}
		_, err := b.Apply(Tx{Actor: 1, Base: s.Rev(), Changes: mustSet(t, s.Text().Len(), rp(0, 0, "X"))})
		if !errors.Is(err, ErrReadOnly) {
			t.Fatalf("%s: Apply = %v, want ErrReadOnly", step, err)
		}
	}
	utf16le := "\xff\xfeh\x00i\x00\r\x00\n\x00" // BOM + "hi\r\n"
	badUTF16 := "\xff\xfeh\x00\x00\xd8"         // BOM + 'h' + lone high surrogate

	steps := []struct {
		name string
		run  func(t *testing.T) // ends with the buffer checked
	}{
		{"valid UTF-8, edited, then Fix", func(t *testing.T) {
			b := open(t, "one\n")
			s := b.Snapshot()
			if _, err := b.Apply(Tx{Actor: 1, Base: s.Rev(), Changes: mustSet(t, s.Text().Len(), rp(0, 0, "zero "))}); err != nil {
				t.Fatal(err)
			}
			b.Fix()
			stillFixed(t, b, "after Fix")
			if got := saved(t, b); got != "zero one\n" {
				t.Fatalf("Save = %q, want %q", got, "zero one\n")
			}
		}},
		{"valid UTF-16LE CRLF with BOM, Fix", func(t *testing.T) {
			b := open(t, utf16le)
			b.Fix()
			stillFixed(t, b, "after Fix")
			if got := saved(t, b); got != utf16le {
				t.Fatalf("Save = %q, want %q", got, utf16le)
			}
		}},
		{"empty file, Fix, reload non-empty", func(t *testing.T) {
			b := open(t, "")
			b.Fix()
			if got := saved(t, b); got != "" {
				t.Fatalf("Save = %q, want empty", got)
			}
			reload(t, b, "now\n")
			stillFixed(t, b, "after reload")
			if got := saved(t, b); got != "now\n" {
				t.Fatalf("Save after reload = %q, want %q (raw left stale/empty)", got, "now\n")
			}
		}},
		{"Fix valid, reload valid, reload bad, reload valid UTF-16", func(t *testing.T) {
			b := open(t, "a\n")
			b.Fix()
			reload(t, b, "b\n")
			stillFixed(t, b, "after reload b")
			if got := saved(t, b); got != "b\n" {
				t.Fatalf("Save = %q, want %q", got, "b\n")
			}
			reload(t, b, "c \xff\n")
			stillFixed(t, b, "after reload bad")
			if got := saved(t, b); got != "c \xff\n" {
				t.Fatalf("Save = %q, want the bad bytes %q", got, "c \xff\n")
			}
			reload(t, b, utf16le)
			stillFixed(t, b, "after reload UTF-16")
			if got := saved(t, b); got != utf16le {
				t.Fatalf("Save = %q, want %q (raw of the bad file kept?)", got, utf16le)
			}
			if f := b.Snapshot().Format(); f.Encoding != UTF16LE || !f.BOM {
				t.Fatalf("format after UTF-16 reload = %+v", f)
			}
		}},
		{"bad UTF-8, Fix, reload valid, reload bad UTF-16", func(t *testing.T) {
			b := open(t, "x \xfe\n")
			b.Fix()
			stillFixed(t, b, "after Fix")
			if got := saved(t, b); got != "x \xfe\n" {
				t.Fatalf("Save = %q, want %q", got, "x \xfe\n")
			}
			reload(t, b, "y\n")
			stillFixed(t, b, "after reload valid")
			if got := saved(t, b); got != "y\n" {
				t.Fatalf("Save = %q, want %q (stale raw of the bad file?)", got, "y\n")
			}
			reload(t, b, badUTF16)
			stillFixed(t, b, "after reload bad UTF-16")
			if got := saved(t, b); got != badUTF16 {
				t.Fatalf("Save = %q, want %q", got, badUTF16)
			}
		}},
		{"Fix is idempotent on both bits", func(t *testing.T) {
			b := open(t, "q \xff\n")
			b.Fix()
			rev := b.Snapshot().Rev()
			b.Fix()
			stillFixed(t, b, "after second Fix")
			if b.Snapshot().Rev() != rev {
				t.Fatalf("second Fix moved the revision")
			}
			if got := saved(t, b); got != "q \xff\n" {
				t.Fatalf("Save = %q", got)
			}
		}},
	}
	for _, st := range steps {
		t.Run(st.name, st.run)
	}
}

// Q5 of the re-check: a buffer that is read-only only for its bytes (never
// fixed) still becomes editable when a reload brings valid text; the bit
// carried forward must be roFixed alone, never roBytes.
func TestZZDC2Rev2BadBytesNotFixedStillHeals(t *testing.T) {
	b, err := Open(bytes.NewReader([]byte("bad \xff\n")), Options{})
	if err != nil {
		t.Fatal(err)
	}
	good, err := Open(bytes.NewReader([]byte("good\n")), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ReloadReadOnly(good.Snapshot()); err != nil {
		t.Fatal(err)
	}
	s := b.Snapshot()
	if s.ReadOnly() || s.Fixed() {
		t.Fatalf("after reload with valid text: readOnly=%v fixed=%v, want editable", s.ReadOnly(), s.Fixed())
	}
	if _, err := b.Apply(Tx{Actor: 1, Base: s.Rev(), Changes: mustSet(t, s.Text().Len(), rp(0, 0, "X"))}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	var w bytes.Buffer
	if _, err := b.Save(&w); err != nil || w.String() != "Xgood\n" {
		t.Fatalf("Save = (%q, %v), want Xgood", w.String(), err)
	}
}
