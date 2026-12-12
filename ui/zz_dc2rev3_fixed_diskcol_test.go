package ui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// SMALL (ui/definition.go:1015): diskCol checks snap.ReadOnly() instead of
// snap.BadBytes() to decide whether a U+FFFD rune on the line came from
// undecodable bytes (1 disk byte -> 3 buffer bytes). On a valid UTF-8 Fixed
// document (e.g., an outside library file such as unicode/utf8/utf8.go opened
// via SetFixed), a literal U+FFFD is 3 bytes both on disk and in the buffer,
// yet diskCol returns known=false for every column at or after it, refusing
// gopls lookup queries and definition landings on that line.
func TestZZDC2Rev3DiskColFixedValidUTF8WithLiteralFFFD(t *testing.T) {
	line := "const RuneError = '\ufffd'; var Foo = 1\n"
	col := strings.Index(line, "Foo") + 1

	b, err := buffer.Open(bytes.NewReader([]byte(line)), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if s := b.Snapshot(); s.ReadOnly() || s.BadBytes() {
		t.Fatalf("premise: valid UTF-8 with literal U+FFFD opened readOnly=%v badBytes=%v", s.ReadOnly(), s.BadBytes())
	}
	if _, known := diskCol(b.Snapshot().Format(), b.Snapshot(), 1, col); !known {
		t.Fatalf("premise: before Fix(), diskCol returned known=false on valid UTF-8")
	}

	b.Fix()
	s := b.Snapshot()
	if !s.Fixed() || s.BadBytes() {
		t.Fatalf("premise: after Fix() fixed=%v badBytes=%v", s.Fixed(), s.BadBytes())
	}
	if _, known := diskCol(s.Format(), s, 1, col); !known {
		t.Fatalf("diskCol on valid UTF-8 Fixed buffer with literal U+FFFD returned known=false, want true")
	}

	// Negative control: actual invalid UTF-8 bytes before Foo must stay unknown
	// whether Fixed or not.
	bad, err := buffer.Open(bytes.NewReader([]byte("const x = '\xff'; var Foo = 1\n")), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	badCol := strings.Index(bad.Snapshot().Text().String(), "Foo") + 1
	if _, known := diskCol(bad.Snapshot().Format(), bad.Snapshot(), 1, badCol); known {
		t.Fatalf("diskCol on roBytes buffer past bad byte returned known=true, want false")
	}
	bad.Fix()
	if _, known := diskCol(bad.Snapshot().Format(), bad.Snapshot(), 1, badCol); known {
		t.Fatalf("diskCol on Fixed+BadBytes buffer past bad byte returned known=true, want false")
	}
}
