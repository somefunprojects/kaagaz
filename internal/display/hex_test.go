package display

import (
	"fmt"
	"strings"
	"testing"
)

func TestHexLine(t *testing.T) {
	b := append([]byte("\x89PNG\r\n\x1a\n"), 0, 1, 2, 0xff, 0xfe, 7, 0, 1)
	want := "00000010  89 50 4e 47 0d 0a 1a 0a  00 01 02 ff fe 07 00 01  |.PNG............|"
	if got := HexLine(16, b); got != want {
		t.Errorf("HexLine:\n got %q\nwant %q", got, want)
	}
	want = "100000000  41 5c 7f                                          |A\\.|"
	if got := HexLine(1<<32, []byte("A\\\x7f")); got != want {
		t.Errorf("HexLine short line:\n got %q\nwant %q", got, want)
	}
	// Against fmt, over every byte value: the hex column is the bytes.
	for c := range 256 {
		got := HexLine(0, []byte{byte(c)})
		if !strings.HasPrefix(got, fmt.Sprintf("00000000  %02x ", c)) {
			t.Fatalf("byte %#x: %q", c, got)
		}
		for _, r := range got {
			if r < 0x20 || r > 0x7e {
				t.Fatalf("byte %#x: the line holds %q", c, r)
			}
		}
	}
}
