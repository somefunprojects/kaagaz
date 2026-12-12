package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZCrlfBinRevUTF16NoTintNoBadge: a3.go crlf (badged, settled), then
// rewritten as UTF-16LE with a byte order mark and no NUL byte (two CJK
// letters, no line break): the change set calls it text, but its buffer
// is not UTF-8, so it has no tint and is painted by its parts. Its head
// must not say "line endings changed" (it has no CR LF; the paint shows
// nothing of endings), on either side, before or after settle.
func TestZZCrlfBinRevUTF16NoTintNoBadge(t *testing.T) {
	r := cbrSeven(t)
	r.opts.MaxFiles = 7
	r.reload()
	r.write("a3.go", badgeBody(3, "crlf"), badgeBody(3, "crlf"))
	r.settle()
	r.want("premise", "a3.go", []string{"line endings changed"})

	u16 := "\xff\xfe\x01\x4e\x01\x4e" // BOM, 丁丁
	d, err := view.NewDocumentBytes([]byte(u16), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if d.Buf.Snapshot().Format().Encoding == buffer.UTF8 {
		t.Fatal("premise: buffer is UTF-8")
	}
	r.bufs.docs["a3.go"] = d // the file reopened in its new encoding
	r.now["a3.go"] = u16
	r.reload()
	r.wantBadges("utf-16", "a3.go", []string{""})
	r.settle()
	r.want("utf-16, settled", "a3.go", []string{""})
}
