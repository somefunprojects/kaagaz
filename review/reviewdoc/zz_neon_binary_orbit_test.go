package reviewdoc

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Finding (SMALL): a binary file truncated to 0 bytes has no text on either
// side and BinaryFacts reports "modified · binary · ... → 0 B · bytes not
// shown", yet Section() puts it in SectionCode (and CallOrder visits it)
// because changeset sets FileChange.Content from the empty target (Text).
func TestZZNeonBinaryTruncatedToEmptyStaysInBinary(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0, 1, 2, 0xff, 0xfe, 7}, 40)...)
	r := r1NewRepo(t)
	base := r.commit(map[string]string{
		"main.go":      "package main\n\nfunc main() {}\n",
		"img/logo.png": string(png),
	})
	if err := os.WriteFile(filepath.Join(r.dir, "img/logo.png"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, "main.go"), []byte("package main\n\nfunc main() { println() }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.git("-c", "core.autocrlf=false", "add", "-A")
	r.git("-c", "core.autocrlf=false", "commit", "-q", "-m", "truncate png")
	d := r.doc(base, r.git("rev-parse", "HEAD"))

	it := byPath(t, d, "img/logo.png")
	if f, ok := it.BinaryFacts(0); !ok || !strings.Contains(f, "binary") {
		t.Fatalf("premise: img/logo.png BinaryFacts = %q %v", f, ok)
	}
	if it.Section() != SectionBinary {
		t.Errorf("img/logo.png truncated to 0 bytes: section is %v, want SectionBinary", it.Section())
	}
	if slices.Contains(CallOrder(d.Items), it) {
		t.Errorf("img/logo.png truncated to 0 bytes: still included in CallOrder")
	}
}
