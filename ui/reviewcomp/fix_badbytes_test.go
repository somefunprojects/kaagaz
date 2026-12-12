package reviewcomp

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
)

// TestFixedBadBytesMbufAndFileWhy checks that a Fixed document with
// undecodable bytes is refused by mbuf (never showing U+FFFD text as if it
// were the file's bytes) and reaches fileWhy's "invalid UTF-8" / "invalid
// UTF-16" reason, while a valid Fixed document with a disk error keeps
// f.Err.Error().
func TestFixedBadBytesMbufAndFileWhy(t *testing.T) {
	badUTF8, err := view.NewDocumentBytes([]byte("bad \xff\n"), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(badUTF8.Close)
	badUTF8.SetFixed("outside file")

	doc := buildReviewDocWithDeletes(t,
		map[string]string{"bad.go": "good\n"},
		map[string]string{"bad.go": "bad \xff\n"})
	src := New(&memBuffers{docs: map[string]*view.Document{"bad.go": badUTF8}})
	t.Cleanup(src.Close)
	snap := src.Update(doc, tintOpts(tintTheme()))

	f := src.mb.File("bad.go")
	if f.Err == nil || !strings.Contains(f.Err.Error(), "not valid UTF-8") {
		t.Fatalf("mbuf on Fixed+BadBytes doc: Err=%v, want error containing 'not valid UTF-8'", f.Err)
	}
	if f.Now != nil {
		t.Fatalf("mbuf exposed U+FFFD snapshot on Fixed+BadBytes doc")
	}
	if got := fileWhy(f); got != "invalid UTF-8" {
		t.Fatalf("fileWhy(Fixed+BadBytes UTF-8) = %q, want %q", got, "invalid UTF-8")
	}

	var whys []string
	for i := range snap.Len() {
		if it := snap.Item(i); it.Head != nil {
			for _, c := range it.Head.Cells {
				if c.Text != "" {
					whys = append(whys, c.Text)
				}
			}
		}
	}
	if !slices.ContainsFunc(whys, func(s string) bool { return strings.Contains(s, "invalid UTF-8") }) {
		t.Fatalf("expected 'invalid UTF-8' in header cells for Fixed+BadBytes file, got %v", whys)
	}

	badUTF16, err := view.NewDocumentBytes([]byte("\xff\xfeh\x00\x00\xd8"), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(badUTF16.Close)
	badUTF16.SetFixed("outside file")
	if got := fileWhy(&mbuf.File{Doc: badUTF16, Err: errors.New("read-only")}); got != "invalid UTF-16" {
		t.Fatalf("fileWhy(Fixed+BadBytes UTF-16) = %q, want %q", got, "invalid UTF-16")
	}

	validFixed, err := view.NewDocumentBytes([]byte("good\n"), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(validFixed.Close)
	validFixed.SetFixed("outside file")
	if got := fileWhy(&mbuf.File{Doc: validFixed, Err: errors.New("disk read failed")}); got != "disk read failed" {
		t.Fatalf("fileWhy(Fixed valid + disk err) = %q, want %q", got, "disk read failed")
	}
}
