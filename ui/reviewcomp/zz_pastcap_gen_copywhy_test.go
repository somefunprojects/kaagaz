package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// A clean file new to the review in a reload while a file waits past the
// cap, its one changed line binding nothing (a hidden character): the
// patch places it past the cap (the not-ok carve-out; the reload's sameLive
// checks its place) and its copy's head says why as a full build's does,
// "over N files", not the line's cause (generator finding (e),
// TestZZGenFindingNotBindableCopyNamesHiddenNotCap).
func TestZZPastCapCarveOutCopySaysOverCap(t *testing.T) {
	for _, max := range []int{1, 2, 3} {
		t.Run(fmt.Sprintf("max=%d", max), func(t *testing.T) {
			r := &sbRig{t: t, old: map[string]string{}, now: map[string]string{}, opts: Options{MaxFiles: max}}
			r.bufs = &memBuffers{docs: map[string]*view.Document{}}
			for i := range max + 1 { // one past the cap: a file waits
				p := fmt.Sprintf("c%02d.go", i)
				r.old[p], r.now[p] = sbBody(p, false), sbBody(p, true)
				r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
			}
			const p = "z_test.go" // after them all (the Tests section)
			r.old[p], r.now[p] = sbBody(p, false), sbBody(p, false)
			r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
			r.doc = buildReviewDocWithDeletes(t, r.old, r.now)
			r.patched = New(r.bufs)
			t.Cleanup(r.patched.Close)
			r.patched.Update(r.doc, r.opts)
			if !r.patched.mb.Waiting() {
				t.Fatal("premise: no file waits past the cap")
			}
			r.now[p] = strings.Replace(r.old[p], "{ return 0 }", "{ return 0 } // ​", 1)
			r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
			r.reload("z_test.go written")
			if r.refused != 0 {
				t.Fatalf("premise: the reload's patch was refused (%v)", r.refusedAt)
			}
			whole := New(r.bufs)
			defer whole.Close()
			want := cwHead(t, whole.Update(r.doc, r.opts), r)
			got := cwHead(t, r.patched.Current(), r)
			if !strings.Contains(want, fmt.Sprintf("read-only copy: over %d files", max)) {
				t.Fatalf("premise: the rebuilt head is %q", want)
			}
			if got != want {
				t.Errorf("z_test.go's head: patched %q, rebuilt %q", got, want)
			}
		})
	}
}

// cwHead is the words of z_test.go's item head in s.
func cwHead(t *testing.T, s *Snapshot, r *sbRig) string {
	t.Helper()
	for _, it := range r.doc.Items {
		if it.NewPath != "z_test.go" {
			continue
		}
		id, ok := s.Head(it.Content)
		if !ok {
			t.Fatal("no head for z_test.go")
		}
		i, ok := s.Index(id)
		if !ok {
			t.Fatal("head not in the snapshot")
		}
		var words []string
		for _, c := range s.Item(i).Head.Cells {
			words = append(words, c.Text)
		}
		return strings.Join(words, "|")
	}
	t.Fatal("no item for z_test.go")
	return ""
}
