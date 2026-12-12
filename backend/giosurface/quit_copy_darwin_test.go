//go:build darwin && !ios

package giosurface

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

// The quit's copy puts the text on the pasteboard byte for byte or not at
// all: the attacks rev-paste's test leaves out, on its stand-in pasteboard
// (testdata/revpastecopy), which never reaches the person's.
func TestTheQuitsCopyIsByteForByteOrRefused(t *testing.T) {
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("no clang")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "_cgo_export.h"), []byte("extern void dtqWillTerminate(void);\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "copy")
	if out, err := exec.Command(clang, "-fobjc-arc", "-framework", "AppKit", "-I", dir, "-I", ".",
		filepath.Join("testdata", "revpastecopy", "main.m"), "quit_darwin.m", "-o", bin).CombinedOutput(); err != nil {
		t.Fatalf("building the probe: %v\n%s", err, out)
	}
	copyText := func(text string) ([]byte, error) {
		cmd := exec.Command(bin)
		cmd.Env = append(os.Environ(), "HOME="+dir)
		cmd.Stdin = strings.NewReader(text)
		return cmd.Output()
	}
	mb20 := strings.Repeat("0123456789abcde\n", 20<<20/16)
	for _, c := range []struct{ name, text string }{
		{"two U+FEFF first", "\ufeff\ufeffx"},
		{"only several U+FEFF", "\ufeff\ufeff\ufeff"},
		{"U+FEFF at a line's start and at the end", "a\r\n\ufeffb\ufeff"},
		{"U+FEFF before NUL", "\ufeff\x00"},
		{"NUL alone", "\x00"},
		{"non-BMP after U+FEFF", "\ufeff\U0001F600\U00010000\U0010FFFF"},
		{"U+FFFE, which looks like a swapped mark", "\ufffeab"},
		{"20 MB", mb20},
		{"20 MB after U+FEFF", "\ufeff" + mb20},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := copyText(c.text)
			if err != nil {
				t.Fatalf("the probe: %v", err)
			}
			units := utf16.Encode([]rune(c.text))
			want := make([]byte, 0, 2*len(units))
			for _, u := range units {
				want = append(want, byte(u>>8), byte(u))
			}
			got, err := hex.DecodeString(string(out))
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("the pasteboard got %d bytes (%.24x), want %d (%.24x), as UTF-16 (%v)", len(got), got, len(want), want, err)
			}
		})
	}
	// No NSString holds these, so none can be copied byte for byte: the copy
	// says no (the probe's status 4), and the last take then saves nothing
	// after it.
	for _, c := range []struct{ name, text string }{
		{"a stray byte", "a\xffb"},
		{"a cut sequence", "ab\xe6\x97"},
		{"an overlong form", "\xc0\xaf"},
		{"an encoded surrogate", "\xed\xa0\x80"},
		{"past U+10FFFF", "\xf4\x90\x80\x80"},
		{"a stray byte after U+FEFF", "\ufeff\xff"},
		{"half of U+FEFF", "\xef\xbb"},
	} {
		t.Run("invalid UTF-8: "+c.name, func(t *testing.T) {
			out, err := copyText(c.text)
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 4 {
				t.Errorf("the copy was taken, or the probe failed: %v, %.60q", err, out)
			}
		})
	}
}
