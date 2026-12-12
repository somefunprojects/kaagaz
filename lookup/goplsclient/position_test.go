package goplsclient

import (
	"testing"
	"unicode/utf8"
)

func TestPositionConversion(t *testing.T) {
	// Mix ASCII, 2-byte UTF-8 (é = 2 bytes, 1 UTF-16), 3-byte UTF-8 (日 = 3 bytes, 1 UTF-16),
	// and 4-byte UTF-8 (😀 = 4 bytes, 2 UTF-16 surrogate pair), plus tab.
	line := "\t/* café 日本語 😀 */ pkga.Greet()"

	greetByte := len("\t/* café 日本語 😀 */ pkga.")
	// UTF-16 units before "Greet":
	// \t (1) + "/* caf" (6) + é (1) + " " (1) + 日本語 (3) + " " (1) + 😀 (2) + " */ pkga." (9) = 24
	const wantGreetUTF16 = 24

	if got := byteOffsetToUTF16(line, greetByte); got != wantGreetUTF16 {
		t.Fatalf("byteOffsetToUTF16(greet): got %d, want %d", got, wantGreetUTF16)
	}
	if got := utf16ToByteOffset(line, wantGreetUTF16); got != greetByte {
		t.Fatalf("utf16ToByteOffset(greet): got %d, want %d", got, greetByte)
	}
	if greetByte == wantGreetUTF16 {
		t.Fatal("test invariant broken: byte offset must differ from UTF-16 offset")
	}

	// Verify round-trip at every valid rune boundary in the line.
	for i := 0; i <= len(line); {
		u16 := byteOffsetToUTF16(line, i)
		back := utf16ToByteOffset(line, u16)
		if back != i {
			t.Fatalf("round-trip failed at byte %d: u16=%d -> byte %d", i, u16, back)
		}
		if i == len(line) {
			break
		}
		_, size := utf8.DecodeRuneInString(line[i:])
		i += size
	}
}

func TestPositionEdgeCases(t *testing.T) {
	line := "a😀b" // byte offsets: 'a'=0, '😀'=1..5, 'b'=5..6; UTF-16: 'a'=0, '😀'=1..3, 'b'=3..4

	// Negative and past-end clamping.
	if got := byteOffsetToUTF16(line, -5); got != 0 {
		t.Fatalf("negative byte offset: got %d, want 0", got)
	}
	if got := byteOffsetToUTF16(line, 100); got != 4 {
		t.Fatalf("past-end byte offset: got %d, want 4", got)
	}
	if got := utf16ToByteOffset(line, -3); got != 0 {
		t.Fatalf("negative UTF-16 offset: got %d, want 0", got)
	}
	if got := utf16ToByteOffset(line, 100); got != len(line) {
		t.Fatalf("past-end UTF-16 offset: got %d, want %d", got, len(line))
	}

	// Mid-UTF-8-rune clamps to start of rune.
	if got := byteOffsetToUTF16(line, 3); got != 1 {
		t.Fatalf("mid-rune byte offset 3: got %d, want 1", got)
	}
	// Mid-surrogate-pair (UTF-16 col 2 points at low surrogate of 😀) clamps to start of 😀 (byte 1).
	if got := utf16ToByteOffset(line, 2); got != 1 {
		t.Fatalf("mid-surrogate UTF-16 offset 2: got %d, want 1", got)
	}

	// Empty line.
	if got := byteOffsetToUTF16("", 5); got != 0 {
		t.Fatalf("empty line byteOffsetToUTF16: got %d, want 0", got)
	}
	if got := utf16ToByteOffset("", 5); got != 0 {
		t.Fatalf("empty line utf16ToByteOffset: got %d, want 0", got)
	}
}

func TestLineAt(t *testing.T) {
	text := "first\r\nsecond\nthird\n"
	cases := []struct {
		line int
		want string
		ok   bool
	}{
		{-1, "", false},
		{0, "first", true},
		{1, "second", true},
		{2, "third", true},
		{3, "", true},
		{4, "", false},
	}
	for _, tc := range cases {
		got, ok := lineAt(text, tc.line)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("lineAt(%d): got (%q, %v), want (%q, %v)", tc.line, got, ok, tc.want, tc.ok)
		}
	}

	if got, ok := lineAt("", 0); !ok || got != "" {
		t.Fatalf("lineAt empty line 0: got (%q, %v), want (\"\", true)", got, ok)
	}
	if _, ok := lineAt("", 1); ok {
		t.Fatal("lineAt empty line 1: expected ok=false")
	}
}
