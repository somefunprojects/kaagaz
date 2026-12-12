package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

func testFont() port.FontSpec { return port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14} }

// newLoop makes a scratch workspace in a temporary directory and opens the
// loop on it, with the agent driven by hand.
func newLoop(t testing.TB) (*Loop, LoopOptions) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, ScratchFiles("")); err != nil {
		t.Fatal(err)
	}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	// the marks store writes behind the marks: written before TempDir is
	// removed (a temporary file it makes meanwhile fails the removal)
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
	})
	return l, o
}

// The whole loop, steps 1 to 6 of the brief, through the real input paths
// on a headless surface; then a restart.
func TestLoopEndToEnd(t *testing.T) {
	l, o := newLoop(t)
	s := newSurface(t, l.W)
	s.play(DemoScript(l))
	s.settle()
	before := l.W.Summary()
	text := l.W.Text()
	review := l.W.ReviewText()
	if before.Drafts != 1 || before.Sent != 3 || before.Batches != 2 || before.Reviewed == 0 || before.Lapsed == 0 {
		t.Fatalf("end state: %+v", before)
	}
	// the tray paints the delivery states; the review's title its counts
	// (R55: the line with the verdict needs a wider pane than this window's;
	// R78 follow-up: open and lapsed outrank "0 marked unread", and what is
	// folded is marked; the title, with no plain-text switch beside it now,
	// is whole; R81: without the verdict the counts' first short form fits
	// beside the title cut, which view.LayoutHeader prefers)
	s.c.keep = true
	s.frame()
	painted := strings.Join(s.c.texts, "\n")
	for _, wantText := range []string{"done: edited", "done: replied", "draft", "Review", " open · ", " lapsed", "cmd-K"} { // R115: the counts fit whole now (no "+N" form)
		if !strings.Contains(painted, wantText) {
			t.Errorf("the window does not show %q", wantText)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	// restart: same directories, a new process's worth of state
	l2, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	s2 := newSurface(t, l2.W)
	s2.settle()
	after := l2.W.Summary()
	if after != before {
		t.Fatalf("after a restart the state is\n%+v, it was\n%+v", after, before)
	}
	if l2.W.Text() != text {
		t.Fatalf("after a restart the file reads differently")
	}
	if l2.W.ReviewText() != review {
		t.Fatalf("after a restart the review document reads differently:\n%s\n--- was ---\n%s", l2.W.ReviewText(), review)
	}
	if n := len(l2.W.CommentRanges()); n < 3 {
		t.Fatalf("after a restart %d comment ranges are marked in the file, want at least 3", n)
	}
}
