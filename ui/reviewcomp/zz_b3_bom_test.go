package reviewcomp

import (
	"bytes"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// A UTF-8 file with a byte order mark is text under the one rule, and
// stays a painted line diff: BOM kept, BOM added, BOM removed.
func TestZZB3BOMFileStaysText(t *testing.T) {
	bom := "\xef\xbb\xbf"
	body := b3Body(20, "")
	cases := []struct{ name, old, now string }{
		{"bom/keep.txt", bom + body + "old\n", bom + body + "new\n"},
		{"bom/add.txt", body + "old\n", bom + body + "new\n"},
		{"bom/drop.txt", bom + body + "old\n", body + "new\n"},
		{"bom/utf8.txt", bom + body + "café old\n", bom + body + "café new\n"},
	}
	oldFiles, newFiles := map[string]string{}, map[string]string{}
	docs := map[string]*view.Document{}
	for _, c := range cases {
		oldFiles[c.name], newFiles[c.name] = c.old, c.now
		d, err := view.NewDocumentBytes([]byte(c.now), buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		docs[c.name] = d
	}
	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	src := New(&memBuffers{docs: docs})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	src.Update(doc, opts)
	snap := ubSettle(t, src, doc, opts)
	for _, c := range cases {
		its := b3Items(doc, c.name)
		if len(its) == 0 {
			t.Errorf("%s: no item", c.name)
			continue
		}
		for _, it := range its {
			if f := b3Facts(it); len(f) != 0 {
				t.Errorf("%s: R81a row %q on a UTF-8 file with a BOM", c.name, f)
			}
			if h := bbItemHead(snap, it.Content); bytes.Contains([]byte(h), []byte("binary")) {
				t.Errorf("%s: head %q", c.name, h)
			}
		}
		d := docs[c.name]
		if ft := src.tints[d]; ft == nil || ft.noBase || len(ft.at(d.Buf.Snapshot())) == 0 {
			t.Errorf("%s: no live green tint (tint %+v)", c.name, ft)
		}
	}
}
