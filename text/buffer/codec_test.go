package buffer

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

func utf16Bytes(s string, bigEndian, bom bool) []byte {
	var out []byte
	units := utf16.Encode([]rune(s))
	if bom {
		units = append([]uint16{0xFEFF}, units...)
	}
	for _, u := range units {
		if bigEndian {
			out = append(out, byte(u>>8), byte(u))
		} else {
			out = append(out, byte(u), byte(u>>8))
		}
	}
	return out
}

func TestOpenFormats(t *testing.T) {
	cases := []struct {
		name     string
		file     []byte
		opts     Options
		text     string
		format   Format
		readOnly bool
	}{
		{"empty", nil, Options{}, "", Format{}, false},
		{"lf", []byte("a\nb\n"), Options{}, "a\nb\n", Format{EOL: LF}, false},
		{"crlf", []byte("a\r\nb\r\n"), Options{}, "a\r\nb\r\n", Format{EOL: CRLF}, false},
		{"mixed", []byte("a\r\nb\nc\r\n"), Options{}, "a\r\nb\nc\r\n", Format{EOL: CRLF, MixedEOL: true}, false},
		{"lone cr", []byte("a\rb\n"), Options{}, "a\rb\n", Format{LoneCR: true}, false},
		{"trailing cr", []byte("a\r"), Options{}, "a\r", Format{LoneCR: true}, false},
		{"utf8 bom", append([]byte{0xEF, 0xBB, 0xBF}, "héllo"...), Options{}, "héllo", Format{BOM: true}, false},
		{"utf16le bom", utf16Bytes("hé😀\r\n", false, true), Options{}, "hé😀\r\n", Format{Encoding: UTF16LE, BOM: true, EOL: CRLF}, false},
		{"utf16be bom", utf16Bytes("hé😀", true, true), Options{}, "hé😀", Format{Encoding: UTF16BE, BOM: true}, false},
		{"utf16le forced", utf16Bytes("x\ny", false, false), Options{Encoding: UTF16LE}, "x\ny", Format{Encoding: UTF16LE}, false},
		{"bom beats option", append([]byte{0xEF, 0xBB, 0xBF}, 'x'), Options{Encoding: UTF16BE}, "x", Format{BOM: true}, false},
		{"invalid utf8", []byte("a\xffb\xc3"), Options{}, "a�b�", Format{}, true},
		{"odd utf16", append(utf16Bytes("ab", false, true), 'x'), Options{}, "ab�", Format{Encoding: UTF16LE, BOM: true}, true},
		{"unpaired surrogate", append(utf16Bytes("a", true, true), 0xD8, 0x00, 0x00, 'b'), Options{}, "a�b", Format{Encoding: UTF16BE, BOM: true}, true},
	}
	for _, c := range cases {
		b, err := Open(bytes.NewReader(c.file), c.opts)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		s := b.Snapshot()
		if s.Text().String() != c.text || s.Format() != c.format || s.ReadOnly() != c.readOnly {
			t.Errorf("%s: got %q %+v read-only %v; want %q %+v %v", c.name, s.Text().String(), s.Format(), s.ReadOnly(), c.text, c.format, c.readOnly)
		}
		var out bytes.Buffer
		if _, err := b.Save(&out); err != nil {
			t.Fatalf("%s: Save: %v", c.name, err)
		}
		if !bytes.Equal(out.Bytes(), c.file) {
			t.Errorf("%s: E1: saved %q, opened %q", c.name, out.Bytes(), c.file)
		}
		if c.readOnly {
			if _, err := b.Apply(Tx{Changes: mustSet(t, s.Text().Len())}); !errors.Is(err, ErrReadOnly) {
				t.Errorf("%s: edit of a read-only buffer: %v", c.name, err)
			}
		}
	}
}

// TestSaveAfterEdit checks that edits are re-encoded in the file's
// encoding and that Saved and the save pin follow.
func TestSaveAfterEdit(t *testing.T) {
	b, err := Open(bytes.NewReader(utf16Bytes("ab\r\n", false, true)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(Tx{Changes: mustSet(t, 4, change.Replace{Start: 2, End: 2, Text: "😀"})}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	rev, err := b.Save(&out)
	if err != nil || rev != 1 || b.Saved() != 1 {
		t.Fatalf("Save: rev %d saved %d err %v", rev, b.Saved(), err)
	}
	if want := utf16Bytes("ab😀\r\n", false, true); !bytes.Equal(out.Bytes(), want) {
		t.Errorf("saved %x, want %x", out.Bytes(), want)
	}
}

func TestSaveFile(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(name, []byte("old\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := OpenFile(name, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(Tx{Changes: mustSet(t, 5, change.Replace{Start: 0, End: 3, Text: "new"})}); err != nil {
		t.Fatal(err)
	}
	if rev, err := b.SaveFile(name); err != nil || rev != 1 {
		t.Fatalf("SaveFile: %d %v", rev, err)
	}
	got, _ := os.ReadFile(name)
	fi, _ := os.Stat(name)
	if string(got) != "new\r\n" || fi.Mode().Perm() != 0o600 {
		t.Errorf("file %q mode %v", got, fi.Mode())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temporary files left: %v", entries)
	}
	if _, err := b.SaveFile(filepath.Join(dir, "missing", "f.txt")); err == nil {
		t.Error("SaveFile into a missing directory succeeded")
	}
}

// FuzzRoundTrip checks E1 on arbitrary bytes and every encoding option:
// opening and saving gives the same bytes, valid or not.
func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte("a\r\nb\nc\r"), uint8(0))
	f.Add(utf16Bytes("hé😀\r\n", false, true), uint8(0))
	f.Add([]byte{0xFE, 0xFF, 0xD8, 0x3D}, uint8(2))
	f.Add([]byte("\xef\xbb\xbfx\xff"), uint8(1))
	f.Fuzz(func(t *testing.T, data []byte, enc uint8) {
		b, err := Open(bytes.NewReader(data), Options{Encoding: Encoding(enc % 3)})
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if _, err := b.Save(&out); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out.Bytes(), data) {
			t.Fatalf("round trip: %q -> %q", data, out.Bytes())
		}
		s := b.Snapshot()
		f := s.Format()
		text := s.Text().String()
		crlf := strings.Count(text, "\r\n")
		lf := strings.Count(text, "\n") - crlf
		if f.MixedEOL != (crlf > 0 && lf > 0) || (f.EOL == CRLF) != (crlf > lf) {
			t.Fatalf("line endings of %q: %+v", text, f)
		}
		if f.LoneCR != (strings.Count(text, "\r") > crlf) {
			t.Fatalf("lone CR of %q: %+v", text, f)
		}
	})
}

// TestMarkSaved checks the two-step save: nothing is recorded until the
// caller confirms, and only snapshots of this buffer, not older than the
// last save, are accepted.
func TestMarkSaved(t *testing.T) {
	b := New(rope.FromString("ab"), Options{})
	b.Apply(Tx{Changes: mustSet(t, 2, change.Replace{Start: 2, End: 2, Text: "c"})})
	s := b.Snapshot()
	var out bytes.Buffer
	if err := s.Encode(&out); err != nil || b.Saved() != 0 {
		t.Fatalf("Encode recorded a save: %v %d", err, b.Saved())
	}
	if err := b.MarkSaved(s); err != nil || b.Saved() != 1 {
		t.Fatalf("MarkSaved: %v, saved %d", err, b.Saved())
	}
	old, _ := b.SnapshotAt(0)
	if err := b.MarkSaved(old); !errors.Is(err, ErrRev) {
		t.Errorf("MarkSaved of an older revision: %v", err)
	}
	other := New(rope.FromString("ab"), Options{})
	if err := b.MarkSaved(other.Snapshot()); !errors.Is(err, ErrRev) {
		t.Errorf("MarkSaved of another buffer's snapshot: %v", err)
	}
	if err := b.MarkSaved(nil); !errors.Is(err, ErrRev) {
		t.Errorf("MarkSaved(nil): %v", err)
	}
}

func TestReloadReadOnly(t *testing.T) {
	b, err := Open(bytes.NewReader([]byte("bad \xff\n")), Options{})
	if err != nil {
		t.Fatal(err)
	}
	valid, err := Open(bytes.NewReader([]byte("good\r\n")), Options{})
	if err != nil {
		t.Fatal(err)
	}
	rev, err := b.ReloadReadOnly(valid.Snapshot())
	if err != nil {
		t.Fatalf("ReloadReadOnly valid: %v", err)
	}
	s := b.Snapshot()
	if s.Rev() != rev || s.ReadOnly() || s.Text().String() != "good\r\n" || s.Format().EOL != CRLF {
		t.Fatalf("after valid reload: rev=%d ro=%v text=%q fmt=%+v", s.Rev(), s.ReadOnly(), s.Text().String(), s.Format())
	}
	if en, ok := s.Entry(rev); !ok || en.Actor != 0 {
		t.Fatalf("expected actor 0 entry, got %+v ok=%v", en, ok)
	}
	if _, err := b.ReloadReadOnly(valid.Snapshot()); err == nil {
		t.Fatal("ReloadReadOnly on editable buffer succeeded")
	}

	bFixed := New(rope.FromString("old\n"), Options{})
	bFixed.Fix()
	bad, err := Open(bytes.NewReader([]byte("bad \xfe\n")), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bFixed.ReloadReadOnly(bad.Snapshot()); err != nil {
		t.Fatalf("ReloadReadOnly on fixed buffer: %v", err)
	}
	sf := bFixed.Snapshot()
	if !sf.Fixed() || sf.Text().String() != "bad \ufffd\n" {
		t.Fatalf("after fixed reload: fixed=%v text=%q", sf.Fixed(), sf.Text().String())
	}
	var out bytes.Buffer
	if err := sf.Encode(&out); err != nil || string(out.Bytes()) != "bad \xfe\n" {
		t.Fatalf("fixed Encode = %q, err=%v", out.Bytes(), err)
	}
}
