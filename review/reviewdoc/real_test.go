package reviewdoc

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

// Three commits of this repository's own history: a base and two later
// states, as if an agent had worked on from the first to the second.
const (
	realBase   = "0e336ceea64c941c8f9a36516394d4ab18241186"
	realFirst  = "0630012558e046b8d7176ca70a8321d8029cad2c"
	realSecond = "583db1a3f29c815ebd4ca442bda7ab69d9f3ddd8"
)

func loadReal(t *testing.T, target string) *ledger.Ledger {
	t.Helper()
	cs, err := changeset.Load(context.Background(), filepath.Join("..", ".."), realBase, target, changeset.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return build(t, cs)
}

// TestRepositoryHistory is the demonstration: a real change set from this
// repository through the ledger, the review document built and proved
// complete (ledger.Verify included), items marked, the marks persisted in a
// file, and the change set reloaded with later content.
func TestRepositoryHistory(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	for _, id := range []string{realBase, realFirst, realSecond} {
		if err := testgit.Command("", "cat-file", "-e", id+"^{commit}").Run(); err != nil {
			t.Skipf("commit %s is not in this clone", id)
		}
	}
	path := filepath.Join(t.TempDir(), "marks.json")
	o := Options{}

	l1 := loadReal(t, realFirst)
	s, err := Open(flushed(t, NewFileStore(path)), l1, o)
	if err != nil {
		t.Fatal(err)
	}
	d := s.Doc()
	if err := d.Covered(); err != nil {
		t.Fatalf("the check fails: %v", err)
	}
	if len(d.Items) != len(l1.Units) || len(d.Items) == 0 {
		t.Fatalf("%d items for %d units", len(d.Items), len(l1.Units))
	}
	perLane := map[Lane]int{}
	for _, it := range d.Items {
		perLane[it.Lane]++
		if len(it.Reasons) == 0 {
			t.Fatalf("%s has no reason", it.Header.Title)
		}
	}
	t.Logf("first load: %d items; lanes %v", len(d.Items), perLane)
	t.Logf("first item: %s (%v) %v", d.Items[0].Header.Title, d.Items[0].Lane, d.Items[0].Reasons)

	// Mark every third item, remembering exactly what was shown.
	type shownBytes struct{ old, new [][]byte }
	marked := map[ContentID]shownBytes{}
	for i, it := range d.Items {
		if i%3 != 0 {
			continue
		}
		var sb shownBytes
		for _, e := range it.Excerpts {
			for _, pt := range e.Parts {
				sb.old, sb.new = append(sb.old, pt.Old), append(sb.new, pt.New)
			}
		}
		marked[it.Content] = sb
		if err := s.Mark(it.Content); err != nil {
			t.Fatal(err)
		}
	}
	p1 := s.Doc().Progress()
	if p1.Reviewed != len(marked) || p1.Lapsed != 0 || p1.Done() {
		t.Fatalf("progress %q, marked %d", p1, len(marked))
	}
	t.Logf("after marking: %s", p1)

	// A new session on the same file: the marks are there.
	s, err = Open(flushed(t, NewFileStore(path)), loadReal(t, realFirst), o)
	if err != nil {
		t.Fatal(err)
	}
	if p := s.Doc().Progress(); p != p1 {
		t.Fatalf("reopened: %q, was %q", p, p1)
	}

	// The change set is loaded again with later content.
	if err := s.Reload(loadReal(t, realSecond)); err != nil {
		t.Fatal(err)
	}
	d = s.Doc()
	if err := d.Covered(); err != nil {
		t.Fatalf("second load not complete: %v", err)
	}
	p2 := d.Progress()
	t.Logf("after reload with later content: %s (%d items show a lapsed mark, %d lapsed marks near no item)",
		p2, p2.LapsedItems, len(d.Orphans))
	if p2.Reviewed+p2.Lapsed != len(marked) {
		t.Fatalf("%d marks became %d reviewed + %d lapsed", len(marked), p2.Reviewed, p2.Lapsed)
	}
	if p2.Reviewed == 0 || p2.Lapsed == 0 {
		t.Fatalf("expected some marks to carry and some to lapse: %q", p2)
	}
	for _, it := range d.Items {
		if it.State != Reviewed {
			continue
		}
		sb, ok := marked[it.Content]
		if !ok {
			t.Fatalf("%s is reviewed but was never marked", it.Header.Title)
		}
		i := 0
		for _, e := range it.Excerpts {
			for _, pt := range e.Parts {
				if !bytes.Equal(pt.Old, sb.old[i]) || !bytes.Equal(pt.New, sb.new[i]) {
					t.Fatalf("%s is reviewed with bytes that were not shown when it was marked", it.Header.Title)
				}
				i++
			}
		}
	}

	// Back to the first content: every mark applies again.
	if err := s.Reload(loadReal(t, realFirst)); err != nil {
		t.Fatal(err)
	}
	if p := s.Doc().Progress(); p != p1 {
		t.Fatalf("back to the first content: %q, was %q", p, p1)
	}
}
