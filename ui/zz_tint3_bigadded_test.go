package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// MUST BE TRUE (R102, and the reader's work: the code they type into stays
// on the screen): a new file of 3000 lines (about 150 KB, every line added)
// is shown in the review. The reader types one character on its third
// line. The whole file is one added hunk: the diff of the base (nothing)
// and the buffer is trivial whatever its size. No frame after the
// keystroke may take the item's code away ("loading…" in its place): the
// typed line and the lines around it stay painted, added and tinted.
func TestZZTint3TypingInBigAddedFileKeepsCode(t *testing.T) {
	var b strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&b, "added line %04d ADDED padding padding padding pad\n", i)
	}
	r := newTintRigFiles(t, map[string]string{}, map[string]string{"big/new.txt": b.String()}, 1)
	r.toTop()
	tab := r.w.tabs["big/new.txt"]
	if tab == nil {
		t.Fatal("premise: big/new.txt is not open for the review")
	}
	r.frame()
	if _, a, _ := r.c.check(r.w, "ADDED", "GONE"); a == 0 {
		t.Fatal("premise: no added row of big/new.txt painted")
	}
	text := tab.doc.Buf.Snapshot().Text().String()
	at := strings.Index(text, "added line 0002 ")
	human(t, tab.doc, at, at, "z")
	var bad []string
	deadline := time.Now().Add(5 * time.Second)
	for i := 0; i < 30 || r.w.Busy(); i++ {
		r.frame()
		loading := false
		for _, l := range r.c.lines(r.w.reviewRect().Min.X) {
			if strings.Contains(l.text, "loading") {
				loading = true
			}
		}
		miss, a, _ := r.c.check(r.w, "ADDED", "GONE")
		switch {
		case loading || a == 0:
			bad = append(bad, fmt.Sprintf("frame %d: the typed-into item's code is gone (loading %v, %d added rows)", i, loading, a))
		case len(miss) > 0:
			bad = append(bad, fmt.Sprintf("frame %d: added row %q unmarked", i, miss[0].text))
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if len(bad) > 0 {
		t.Fatal(strings.Join(bad[:min(len(bad), 6)], "\n"))
	}
}
