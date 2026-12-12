package ui

// The host's acceptance test (notes/from-host-2026-11-26e.md): an ignored
// directory of many files is one line of the review text, however many
// files are in it, and a binary file elsewhere in the change is one line.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestReviewTextIgnoredDirIsOneLine: .git/info/exclude excludes bigdump/,
// which holds 1,000 small text files and 10 binary ones; one text file and
// one binary file changed elsewhere. The whole review text (every page) is
// under 4 KB, has exactly one line about ignored paths, no line naming a
// file inside bigdump/, and the changed binary file is one line
// "+binary, N bytes, sha256 <12 hex>" with N and the hash its own.
func TestReviewTextIgnoredDirIsOneLine(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	noise := func(n int) string {
		b := make([]byte, n)
		rnd.Read(b)
		return "\x00" + string(b)
	}
	blob := noise(3000)
	root, err := filepath.EvalSymlinks(grepo(t, map[string]string{"main.go": "package main\n\nfunc main() {}\n"}, map[string]string{}))
	if err != nil {
		t.Fatal(err)
	}
	ex := filepath.Join(root, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(ex), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ex, []byte("bigdump/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"main.go":           "package main\n\nfunc main() { println(1) }\n",
		"assets/blob.bin":   blob,
		"assets/readme.txt": "a text file beside the binary\n",
	}
	for i := range 1000 {
		files[fmt.Sprintf("bigdump/d%02d/f%04d.txt", i%20, i)] = fmt.Sprintf("small text file %d\n", i)
	}
	for i := range 10 {
		files[fmt.Sprintf("bigdump/bin/b%02d.dat", i)] = noise(500)
	}
	gwrite(t, root, files)

	g := gopen(t, gscene{root: root, open: "main.go"}, reviewdoc.NewMemStore())
	g.frame()
	g.land()
	g.rest()
	g.settle(t)
	ctl := NewControl(g.w, wire.NewHub(nil))
	var text string
	var pages int
	if _, _, err := g.serve(t, func() (err error) { text, pages, err = allPages(context.Background(), ctl, wire.MaxFrame); return err }); err != nil {
		t.Fatal(err)
	}
	t.Logf("review text: %d bytes in %d page(s)", len(text), pages)
	if testing.Verbose() {
		t.Logf("\n%s", text)
	}
	if len(text) >= 4<<10 {
		t.Errorf("the review text is %d bytes (want under 4096)", len(text))
	}
	if lines := ignoredLines(text); len(lines) != 1 {
		t.Errorf("want exactly one line about ignored paths, got %d: %q", len(lines), lines)
	}
	if strings.Contains(text, "bigdump/d") || strings.Contains(text, "bigdump/bin") || strings.Contains(text, "f0001.txt") || strings.Contains(text, ".dat") {
		t.Errorf("the review text has an entry for a file in the ignored directory:\n%.1500s", text)
	}
	for _, it := range g.w.ReviewItems() {
		if strings.Contains(it.Path, "bigdump") {
			t.Errorf("an item for the ignored %s", it.Path)
		}
	}
	// the changed binary file: one line, its own size and hash
	want := fmt.Sprintf("+binary, %d bytes, sha256 %x", len(blob), sha256.Sum256([]byte(blob)))[:len("+binary, ")+len(fmt.Sprint(len(blob)))+len(" bytes, sha256 ")+12]
	re := regexp.MustCompile(`(?m)^[-+]binary, \d+ bytes, sha256 [0-9a-f]{12}$`)
	got := re.FindAllString(text, -1)
	if len(got) != 1 || got[0] != want {
		t.Errorf("want one binary line %q, got %q", want, got)
	}
	if !strings.Contains(text, "assets/readme.txt") || !strings.Contains(text, "+a text file beside the binary") {
		t.Errorf("the text file beside the binary lost its entry")
	}
}
