//go:build darwin && !ios

package giosurface

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

// rev-paste: what a copy puts on the clipboard is the text, byte for byte. A
// cut deletes what was copied, so what the copy drops is nowhere. Gio's
// write (3047f16) went through UTF-16 and kept all of these.
func TestZZRevPasteACopyIsTheTextItCopied(t *testing.T) {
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
	for _, c := range []struct{ name, text string }{
		{"plain", "old\n"},
		{"CRLF", "a\r\nb\r\n"},
		{"non-ASCII", "日本👍🏽 é\n"},
		{"NUL", "a\x00b"},
		{"empty", ""},
		{"huge", strings.Repeat("line\n", 200_000)},
		{"U+FEFF inside", "a\ufeffb"},
		{"U+FEFF first", "\ufeffhead\n"},
		{"U+FEFF alone", "\ufeff"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cmd := exec.Command(bin)
			cmd.Env = append(os.Environ(), "HOME="+dir)
			cmd.Stdin = strings.NewReader(c.text)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("the probe: %v", err)
			}
			var want strings.Builder
			for _, u := range utf16.Encode([]rune(c.text)) {
				fmt.Fprintf(&want, "%04x", u)
			}
			if got := string(out); got != want.String() {
				t.Errorf("the clipboard got %.60s, want %.60s (UTF-16)", got, want.String())
			}
		})
	}
}
