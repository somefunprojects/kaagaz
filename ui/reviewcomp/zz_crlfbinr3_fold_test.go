package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Round 3 of the crlf/binary badge (5e7f8c2b0). badgeOf reads the File
// this build read (mbuf Read), else the tab's buffer, else the earlier
// tint's own document. A folded file's head (foldedRow -> fileHead) is
// written without the build reading the file at all, so for a file no tab
// holds badgeOf falls back to the earlier tint's document: the UTF-8 crlf
// text the file no longer is.

func zzR3Docs(t *testing.T) (old, now map[string]string, bufs *memBuffers) {
	old, now = map[string]string{}, map[string]string{}
	bufs = &memBuffers{docs: map[string]*view.Document{}}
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
	return
}

func zzR3UTF16(t *testing.T) (*view.Document, string) {
	u16 := "\xff\xfe\x01\x4e\x01\x4e" // BOM, 丁丁
	d, err := view.NewDocumentBytes([]byte(u16), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if d.Buf.Snapshot().Format().Encoding == buffer.UTF8 {
		t.Fatal("premise: buffer is UTF-8")
	}
	return d, u16
}

// TestZZCrlfBinR3FoldedClosedUTF16NoBadge: a3.go crlf, unfolded, badged
// and settled; then the person folds it while it is rewritten on disk as
// UTF-16 (no tab holds it). The folded head's paint has no tint; it must
// say no "line endings changed", before or after settle, and a source
// that never saw the crlf text must agree.
func TestZZCrlfBinR3FoldedClosedUTF16NoBadge(t *testing.T) {
	old, now, bufs := zzR3Docs(t)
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

	d, u16 := zzR3UTF16(t)
	bufs.docs["a3.go"] = d
	now["a3.go"] = u16
	doc = buildReviewDocWithDeletes(t, old, now)
	opts.FoldFiles = map[string]bool{"a3.go": true}
	src.Update(doc, opts)
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "" {
		t.Errorf("folded closed a3.go now UTF-16: head badges %q, want none", got)
	}
	settle(t, src, doc, opts)
	src.Update(doc, opts)
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "" {
		t.Errorf("folded closed a3.go now UTF-16, settled: head badges %q, want none", got)
	}
	fresh := New(zzBLClosed{bufs})
	t.Cleanup(fresh.Close)
	fresh.Update(doc, opts)
	settle(t, fresh, doc, opts)
	fresh.Update(doc, opts)
	if got := cbrBadges(fresh.Current(), "a3.go"); len(got) != 1 || got[0] != "" {
		t.Errorf("control, fresh source: head badges %q, want none", got)
	}
}
