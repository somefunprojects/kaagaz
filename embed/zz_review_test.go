package embed

// Adversarial review (d-rev-embed). Each test fails only because of a
// defect; see the comment on each.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// Root is a path the host names, e.g. a symlinked checkout or /tmp on macOS
// (/tmp is /private/tmp). newEditor quietly replaces it by its canonical
// spelling, and rel() then refuses the host's own spelling: Open and
// FileChanged of an absolute path under Options.Root, exactly as given,
// fail with "not inside the workspace". The doc promises "absolute under
// Root" works.
func TestZZReviewOpenAbsolutePathUnderRootAsGiven(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "a.go"), []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, Options{Root: link})
	abs := filepath.Join(link, "a.go") // the host's spelling of Root
	if err := r.ed.Open(abs, Lines{From: 3, To: 3}); err != nil {
		t.Fatalf("Open(%s) with Root %s: %v", abs, link, err)
	}
	if err := r.ed.FileChanged(abs); err != nil {
		t.Fatalf("FileChanged(%s) with Root %s: %v", abs, link, err)
	}
}

// Close throws away unsaved edits, and with two files open the host cannot
// even see them: State.Dirty covers only the file shown. Here a.go is
// edited, b.go is opened, State says clean, Close is called (as a window
// close intercept would after checking Dirty) and the edit is gone from
// disk with no event, no error and no way to ask. "Nothing lost" fails.
func TestZZReviewCloseLosesUnsavedEditsTheHostCannotSee(t *testing.T) {
	root := localRoot(t)
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// unsaved work\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.open("b.go", Lines{})
	s := r.state("b.go shown", func(s State) bool { return s.Path == "b.go" })
	hostSeesDirty := s.Dirty
	r.saveAllClose() // R95: SaveAll, then Close
	data, _ := os.ReadFile(filepath.Join(r.ed.root, "a.go"))
	if !hostSeesDirty && !strings.Contains(string(data), "unsaved work") {
		t.Fatalf("an unsaved edit in a.go was dropped by Close while State.Dirty=false (State %+v); disk %q", s, data)
	}
}

// Deliver may answer Queued ("the agent's turn on it has not begun"), but
// embed gives the host no way to say later that the turn began or ended:
// Ready only reports the session idle. So the batch claims "queued" for
// ever, after the agent has long worked on it: the delivery state stops
// being honest (R26). Here the host answers Queued, the agent takes it,
// the host calls Ready (the only signal it has), and State still says
// queued.
func TestZZReviewQueuedBatchClaimsQueuedForEver(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.h.answer = func(int, Batch) (Reach, error) { return Queued, nil }
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "why 1")
	r.ed.Send()
	r.state("queued", func(s State) bool { return s.Last.Delivery == comments.Queued })
	r.ed.Ready() // the session is idle again: its turn on the batch is over
	time.Sleep(300 * time.Millisecond)
	if s := r.ed.State(); s.Last.Delivery == comments.Queued {
		t.Fatalf("after the session went idle the batch still claims %q (%q); embed has no call to move a Queued batch on", s.Last.Delivery, s.Last.Detail)
	}
}

// README's "Ten lines" Deliver returns HandedOver and never calls Ready
// (only the table mentions it). A host that copies the snippet gets its
// first batch out and every later batch held for ever ("waiting for you to
// say the previous batch was taken"). This test is that host.
func TestZZReviewReadmeTenLinesSecondBatchNeverGoes(t *testing.T) {
	var typed []string
	r := newRig(t, Options{Root: localRoot(t), Deliver: func(_ context.Context, b Batch) (Reach, error) {
		typed = append(typed, b.Text) // term.Type(b.Text)
		return HandedOver, nil
	}})
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "first")
	r.ed.Send()
	r.state("first handed over", func(s State) bool { return s.Last.Delivery == comments.HandedOver })
	r.comment("a.go", Lines{8, 8}, "second")
	r.ed.Send()
	r.state("second sealed", func(s State) bool { return s.Batches == 2 })
	time.Sleep(500 * time.Millisecond)
	if s := r.ed.State(); s.Last.Delivery != comments.HandedOver {
		t.Fatalf("README host: second batch is %q (%q) and never goes; the ten lines omit Ready", s.Last.Delivery, s.Last.Detail)
	}
}
