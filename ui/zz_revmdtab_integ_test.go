package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (Opus 5.5) attacks on a review item's table box at the
// workspace: edits in the file's tab, a reload, a disk change.

// mdRevKey is the box key of the table whose header line is head in text.
func mdRevKey(text, head string) string {
	for k, l := range strings.Split(text, "\n") {
		if l == head {
			return fmt.Sprintf("mdgrid:%d", k)
		}
	}
	return "?"
}

// An edit in the file's tab to a row of table A (unchanged, in context):
// A's item now marks one row changed, so its box goes; undoing the edit by
// hand brings it back. Table B's box stays throughout.
func TestRevMdTabTabEditTogglesBox(t *testing.T) {
	base, neu := mdRevTexts()
	r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "doc.md": base})
	defer r.close()
	r.write("doc.md", neu)
	r.open("doc.md") // the review's item shares the tab's document
	r.s.size = port.Point{X: 1100, Y: 8000}
	r.s.settle()
	if got, want := strings.Join(mdRevBoxes(r, "doc.md"), " "), mdRevWant(); got != want {
		t.Fatalf("premise: grid boxes %q, want %q", got, want)
	}
	r.edit("doc.md", "| 1 | 2 |", "| 1 | 9 |")
	r.s.settle()
	cur := r.l.W.tabs["doc.md"].doc.Buf.Snapshot().Text().String()
	if got, want := strings.Join(mdRevBoxes(r, "doc.md"), " "), mdRevKey(cur, "| c | d |"); got != want {
		t.Fatalf("table A's row edited in the tab: grid boxes %q, want only B's %q\n%s", got, want, strings.Join(r.l.W.ReviewList().Dump(), "\n"))
	}
	r.edit("doc.md", "| 1 | 9 |", "| 1 | 2 |")
	r.s.settle()
	if got, want := strings.Join(mdRevBoxes(r, "doc.md"), " "), mdRevWant(); got != want {
		t.Fatalf("the edit taken back: grid boxes %q, want %q", got, want)
	}
}

// A reload while the boxes show: the same boxes after it, none stale.
func TestRevMdTabReloadSameBoxes(t *testing.T) {
	r := mdRevRig(t)
	defer r.close()
	want := mdRevWant()
	if got := strings.Join(mdRevBoxes(r, "doc.md"), " "); got != want {
		t.Fatalf("premise: grid boxes %q, want %q", got, want)
	}
	r.reload()
	if got := strings.Join(mdRevBoxes(r, "doc.md"), " "); got != want {
		t.Fatalf("after a reload: grid boxes %q, want %q", got, want)
	}
}

// The file changes on disk (no tab open) so table A gets a changed row, and
// the review reloads: A's box goes, B's stays.
func TestRevMdTabDiskChangeReload(t *testing.T) {
	r := mdRevRig(t)
	defer r.close()
	_, neu := mdRevTexts()
	if got := strings.Join(mdRevBoxes(r, "doc.md"), " "); got != mdRevWant() {
		t.Fatalf("premise: grid boxes %q", got)
	}
	neu2 := strings.Replace(neu, "| 1 | 2 |", "| 1 | 9 |", 1)
	r.write("doc.md", neu2)
	r.l.W.CheckDisk("doc.md")
	r.s.settle()
	r.reload()
	if got, want := strings.Join(mdRevBoxes(r, "doc.md"), " "), mdRevKey(neu2, "| c | d |"); got != want {
		t.Fatalf("table A changed on disk, review reloaded: grid boxes %q, want only B's %q\n%s", got, want, strings.Join(r.l.W.ReviewList().Dump(), "\n"))
	}
}
