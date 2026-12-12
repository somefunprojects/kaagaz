package embed

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The review marks hunt, finding 2, through embed.New and Editor.FileChanged
// (its ui forms, with the story, are in ui/zz_fab_ticks_2_test.go).
//
// The person has the review open on one changed file, the keys in the
// review. The agent, still at work, writes a tracked file that had no change
// yet (b.go) and a new file (c.go); the host reports each with FileChanged.
// Three seconds later the review lists neither and says nothing has changed
// since it loaded: FileChanged looks only at files that are open or already
// in the review. The control: the agent then writes a.go, which the review
// holds live, with no call from the host; within three seconds the review
// has reloaded by itself and lists all three.
func TestZZFabTicks2EmbedFileChangedForFileWithNoRowIsIgnored(t *testing.T) {
	root := baseRepo(t)
	baseWrite(t, root, "a.go", strings.Replace(sample, "return 1", "return 11", 1))
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	if err := r.ed.Run(CmdReviewPane); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the review shown", func() bool { return r.keysSide() == 1 })
	if s := r.reviewText(); !strings.Contains(s, "] a.go") || strings.Contains(s, "] b.go") {
		t.Fatalf("premise: the review as loaded:\n%s", s)
	}

	baseWrite(t, root, "b.go", "package a\n\nvar B = 22\n")
	if err := r.ed.FileChanged(filepath.Join(root, "b.go")); err != nil {
		t.Fatal(err)
	}
	baseWrite(t, root, "c.go", "package a\n\nvar C = 3\n")
	if err := r.ed.FileChanged(filepath.Join(root, "c.go")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	s := r.reviewText()
	first, _, _ := strings.Cut(s, "\n")
	if (!strings.Contains(s, "] b.go") || !strings.Contains(s, "] c.go")) && !strings.Contains(s, "changed since") {
		t.Errorf("3 s after the agent wrote b.go and c.go and the host called FileChanged for both: item for b.go=%v, for c.go=%v, and nothing says the tree changed; first line %q", strings.Contains(s, "] b.go"), strings.Contains(s, "] c.go"), first)
	}

	baseWrite(t, root, "a.go", strings.Replace(sample, "return 1", "return 111", 1))
	time.Sleep(3 * time.Second)
	s = r.reviewText()
	if !strings.Contains(s, "] b.go") || !strings.Contains(s, "] c.go") || !strings.Contains(s, "return 111") {
		t.Errorf("control: 3 s after a write to a.go (held live), the review has not reloaded by itself: b.go=%v c.go=%v", strings.Contains(s, "] b.go"), strings.Contains(s, "] c.go"))
	}
}

// The plainest form: a clean tree, the review open and empty ("0 reviewed ·
// 0 open", the review text's "workspace: no uncommitted work"). The agent
// makes its first write of the session, to a file that is not open, and the
// host reports it. Three seconds later the review still reads the same.
func TestZZFabTicks2EmbedFirstWriteOfASessionIsIgnored(t *testing.T) {
	root := baseRepo(t)
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	if err := r.ed.Run(CmdReviewPane); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the review shown", func() bool { return r.keysSide() == 1 })
	if s := r.reviewText(); !strings.Contains(s, "no uncommitted work") {
		t.Fatalf("premise: the review of a clean tree:\n%s", s)
	}
	baseWrite(t, root, "b.go", "package a\n\nvar B = 22\n")
	if err := r.ed.FileChanged(filepath.Join(root, "b.go")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	s := r.reviewText()
	if !strings.Contains(s, "] b.go") && !strings.Contains(s, "changed since") {
		t.Errorf("3 s after the agent's first write (b.go) and the host's FileChanged, the review has no item for it and says nothing changed:\n%s", s)
	}
}
