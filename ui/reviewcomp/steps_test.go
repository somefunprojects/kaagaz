package reviewcomp

import (
	"fmt"
	"strings"
	"testing"
)

// manyHunks is a file of n lines and the same file with every 4th line
// changed: a review of many items.
func manyHunks(n int) (old, neu []byte) {
	var a, b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&a, "line %d\n", i)
		if i%4 == 0 {
			fmt.Fprintf(&b, "changed %d\n", i)
		} else {
			fmt.Fprintf(&b, "line %d\n", i)
		}
	}
	return []byte(a.String()), []byte(b.String())
}

// shape is what a snapshot shows: each item's id, kind and head words.
func shape(s *Snapshot) string {
	var b strings.Builder
	for i := 0; i < s.Len(); i++ {
		it := s.Item(i)
		fmt.Fprintf(&b, "%d %d", it.ID, it.Kind)
		if it.Head != nil {
			for _, c := range it.Head.Cells {
				b.WriteString("|" + c.Text)
			}
		}
		if it.Text != nil && it.Text.Doc != nil {
			b.WriteString("|" + it.Text.Doc.Buf.Snapshot().Text().String())
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// TestStepsBuildWhatUpdateBuilds: a build in the smallest steps (R102)
// makes the composite one Update makes; until its last step the snapshot
// shown is the last one, whole.
func TestStepsBuildWhatUpdateBuilds(t *testing.T) {
	old, neu := manyHunks(400)
	doc, bufs := buildReviewDoc(t, "f.txt", old, neu)
	if len(doc.Rows) < 20 {
		t.Fatalf("want a review of many rows, got %d", len(doc.Rows))
	}
	whole := New(bufs)
	t.Cleanup(whole.Close)
	want := shape(whole.Update(doc, Options{}))

	src := New(bufs)
	t.Cleanup(src.Close)
	first := src.Current()
	src.Begin(doc, Options{})
	steps := 0
	for !src.Step(1, 0) {
		steps++
		if !src.Building() || src.Current() != first {
			t.Fatalf("step %d: the snapshot shown changed before the build was done", steps)
		}
	}
	if steps < 10 {
		t.Fatalf("a budget of one tick took only %d steps", steps)
	}
	if src.Building() {
		t.Fatal("still building after the last step")
	}
	if got := shape(src.Current()); got != want {
		t.Fatalf("built in %d steps:\n%s\nUpdate:\n%s", steps, got, want)
	}
}

// TestBeginDropsTheBuildUnderWay: a reload mid-build (Begin again) drops
// what the first build made; the snapshot is the second document's, and
// every live excerpt the Source keeps is one its snapshot shows.
func TestBeginDropsTheBuildUnderWay(t *testing.T) {
	old, neu := manyHunks(400)
	doc, bufs := buildReviewDoc(t, "f.txt", old, neu)
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc, Options{})
	// the same document again, built with other context: other excerpts
	src.Begin(doc, Options{Context: 1})
	for i := 0; i < 5; i++ {
		src.Step(64, 0)
	}
	if !src.Building() {
		t.Fatal("the first build is done already: the test needs a bigger review")
	}
	src.Begin(doc, Options{Context: 2})
	src.Step(0, 0)
	snap := src.Current()
	shown := map[*excerpt]bool{}
	for i := 0; i < snap.Len(); i++ {
		if lv := snap.liveOf(snap.Item(i).ID); lv != nil {
			shown[lv] = true
		}
	}
	for k, lv := range src.live {
		if !shown[lv] {
			t.Errorf("live excerpt %s kept but not shown", k)
		}
	}
	if len(shown) == 0 {
		t.Fatal("no live excerpt shown")
	}
}
