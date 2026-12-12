package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Late review of c717565e0 (badgeOf reads the buffer open now, mb.Open,
// else the tint's own document). A file not open in any tab has no
// mb.Open; the review reads it through Acquire. When it is rewritten on
// disk as UTF-16 (text to the change set, not UTF-8 to its buffer), the
// review's buffer for it is the new one (Acquire), but badgeOf falls back
// to the earlier build's tint's document, still the UTF-8 crlf text, and
// lends its "line endings changed" to a head whose paint has no tint.

// zzBLClosed is memBuffers with no file open in a tab: Open is nil.
type zzBLClosed struct{ *memBuffers }

func (zzBLClosed) Open(string) *view.Document { return nil }

func TestZZBadgeLateClosedFileUTF16NoBadge(t *testing.T) {
	old, now := map[string]string{}, map[string]string{}
	bufs := &memBuffers{docs: map[string]*view.Document{}}
	for i, p := range badgeFiles {
		old[p] = badgeBody(i, "unchanged")
		v := "unchanged"
		if i < 4 {
			v = "changed"
		}
		now[p] = badgeBody(i, v)
	}
	now["a3.go"] = badgeBody(3, "crlf")
	for p, body := range now {
		d := view.NewDocument(body, buffer.Options{})
		t.Cleanup(d.Close)
		bufs.docs[p] = d
	}
	opts := Options{MaxFiles: 7}
	src := New(zzBLClosed{bufs})
	t.Cleanup(src.Close)
	doc := buildReviewDocWithDeletes(t, old, now)
	src.Update(doc, opts)
	settle(t, src, doc, opts)
	src.Update(doc, opts)
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "line endings changed" {
		t.Fatalf("premise: a3.go badges %q", got)
	}

	u16 := "\xff\xfe\x01\x4e\x01\x4e" // BOM, 丁丁
	d, err := view.NewDocumentBytes([]byte(u16), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if d.Buf.Snapshot().Format().Encoding == buffer.UTF8 {
		t.Fatal("premise: buffer is UTF-8")
	}
	bufs.docs["a3.go"] = d // read anew from disk (no tab holds it)
	now["a3.go"] = u16
	doc = buildReviewDocWithDeletes(t, old, now)
	src.Update(doc, opts)
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "" {
		t.Errorf("closed a3.go now UTF-16: head badges %q, want none", got)
	}
	settle(t, src, doc, opts)
	src.Update(doc, opts)
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "" {
		t.Errorf("closed a3.go now UTF-16, settled: head badges %q, want none", got)
	}

	// control: the same with the file open in a tab
	open := New(bufs)
	t.Cleanup(open.Close)
	open.Update(doc, opts)
	settle(t, open, doc, opts)
	open.Update(doc, opts)
	if got := cbrBadges(open.Current(), "a3.go"); len(got) != 1 || got[0] != "" {
		t.Errorf("control, open: head badges %q, want none", got)
	}
}
