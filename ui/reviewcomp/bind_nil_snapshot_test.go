package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// A UTF-8 file edited in one clean hunk while another line carries a stray
// invalid UTF-8 byte opens read-only ("not UTF-8"), so mbuf.Builder.read sets
// f.Doc != nil, f.Err != nil, and f.Now == nil. bind records b.seg.docs before
// returning f.Err and must not dereference a nil f.Now snapshot.
func TestBindReadOnlyNilSnapshotNoPanic(t *testing.T) {
	var oldB, newB strings.Builder
	oldB.WriteString("package p\n\n")
	newB.WriteString("package p\n\n")
	for i := range 80 {
		fmt.Fprintf(&oldB, "func F%d() int { return %d }\n", i, i)
		switch i {
		case 10:
			fmt.Fprintf(&newB, "func F%d() int { return %d }\n", i, i+1000)
		case 60:
			fmt.Fprintf(&newB, "func F%d() int { return %d } // caf\xe9\n", i, i)
		default:
			fmt.Fprintf(&newB, "func F%d() int { return %d }\n", i, i)
		}
	}
	doc := buildReviewDocWithDeletes(t,
		map[string]string{"src/main.go": oldB.String()},
		map[string]string{"src/main.go": newB.String()})
	d, err := view.NewDocumentBytes([]byte(newB.String()), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if ro := d.ReadOnlyReason(); ro == "" {
		t.Fatal("premise: document with stray non-UTF-8 byte must be read-only")
	}

	bufs := &memBuffers{docs: map[string]*view.Document{"src/main.go": d}}
	src := New(bufs)
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	snap := src.Update(doc, opts)
	if snap == nil || snap.Len() == 0 {
		t.Fatal("expected non-empty snapshot")
	}

	// Reload on the same Source after the stray byte is fixed: b.seg.docs must
	// see the new document and rebind cleanly as live.
	fixed := strings.ReplaceAll(newB.String(), "caf\xe9", "cafe")
	dFixed, err := view.NewDocumentBytes([]byte(fixed), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dFixed.Close)
	bufs.docs["src/main.go"] = dFixed
	doc2 := buildReviewDocWithDeletes(t,
		map[string]string{"src/main.go": oldB.String()},
		map[string]string{"src/main.go": fixed})
	snap2 := src.Update(doc2, opts)
	settle(t, src, doc2, opts)
	if snap2 == nil || snap2.Len() == 0 {
		t.Fatal("expected non-empty snapshot after fix")
	}
	if ft := src.tints[dFixed]; ft == nil || ft.noBase || len(ft.at(dFixed.Buf.Snapshot())) == 0 {
		t.Errorf("after fixing stray byte on reload, expected live green tint, got %+v", ft)
	}
}
