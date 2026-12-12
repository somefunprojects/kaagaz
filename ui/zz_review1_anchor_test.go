// Promise checked (review 1 of ui): the comment box holds "what the user saw" (DECISIONS 2):
// an agent edit merged while the box is open must not move the comment off that text.
// Repro: cmd-K on "func Dist", the agent inserts lines above on disk, enter.
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func TestZZReview1AgentMergeWhileComposingKeepsAnchor(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()
	d := s.driver()
	const target = "func Dist(p, q Point) float64 {"
	if err := d.Select(target); err != nil {
		t.Fatal(err)
	}
	d.Chord('K', 0)
	d.Type("rename p to a")
	// the agent writes the file meanwhile: new lines above, and the line itself untouched
	p := filepath.Join(l.W.cfg.Root, Sample)
	theirs := strings.Replace(SampleText, "// Dist returns", "// added by the agent\n// and another\n// Dist returns", 1)
	if err := os.WriteFile(p, []byte(theirs), 0o644); err != nil {
		t.Fatal(err)
	}
	s.until("the merge", func() bool { return strings.Contains(l.W.Text(), "added by the agent") })
	d.Key(port.KeyEnter, 0)
	s.frame()
	if l.W.Composing() {
		t.Fatalf("comment not added: %q", l.W.Message())
	}
	rs := l.W.CommentRanges()
	if len(rs) != 1 {
		t.Fatalf("%d ranges, want 1", len(rs))
	}
	if got := l.W.Text()[rs[0][0]:rs[0][1]]; got != target {
		t.Fatalf("the comment typed while the agent's edit arrived sits on %q, want %q", got, target)
	}
	// the batch item quotes what the user saw
	d.Press("ctrl-alt-enter")
	s.settle()
	bs := l.Book.Batches()
	if len(bs) != 1 || len(bs[0].Items) != 1 || bs[0].Items[0].Anchor.Quote != target {
		t.Fatalf("batch %+v", bs)
	}
}
