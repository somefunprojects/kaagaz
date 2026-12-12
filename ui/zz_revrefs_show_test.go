package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/wire"
)

// rev-refs (R62): attacks on dt show --refs over the control channel.

// R62 "any bad ref refuses the whole request and changes nothing on
// screen"; R31 "every call honours its context". A several-reference Show
// whose context ends before the UI goroutine takes it answers "the editor
// window did not take the request in time": the agent is told nothing was
// shown. But the job stays queued, and at the next frame the multibuffer
// opens anyway and takes the keys, with no answer to anyone and no focus
// event. An agent that retries (or sends another list) gets two
// multibuffers in a row, the person's keys moved twice. A file open has
// the order of opens (Opening) to stop a late show; the multibuffer has
// no guard.
func TestZZRevRefsTimedOutShowStillOpensLater(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "c1\nc2\n", "d.go": "d1\nd2\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	s.settle()
	focus := w.Focus()
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the agent's deadline passed while the window was busy (no frame ran)
	_, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Text: "c.go:1 d.go:2"})
	if err == nil {
		t.Fatal("a Show whose context had ended answered ok")
	}
	if !strings.Contains(err.Error(), "did not take the request") {
		t.Logf("answer: %v", err)
	}
	// the window draws its next frames
	for range 5 {
		s.frame()
	}
	if w.Multibuffer() != nil || w.Focus() != focus {
		t.Fatalf("answered %q, then the multibuffer opened anyway (focus %s, was %s):\n%s", err, w.Focus(), focus, w.MultibufferDump())
	}
}

// R59: "At open the multibuffer records the caret's target (first
// excerpt, first line) ... whatever order the files are read in." An
// agent's second dt show --refs replaces every excerpt (none named the
// same as before): the old caret's excerpt is gone, and openExcerpts sets
// target to 0 on every open but the first ("the new target, if fresh, is
// set below" sets nothing on a re-open). The caret then sits in whichever
// new excerpt was read first, and stays there: with e.go slow, it is in
// f.go, the second excerpt, though the person never touched anything.
func TestZZRevRefsReopenCaretFollowsReadOrder(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "c1\nc2\n", "d.go": "d1\nd2\n", "e.go": "e1\ne2\n", "f.go": "f1\nf2\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	s.settle()
	show := func(text string) {
		t.Helper()
		sh := make(chan error, 1)
		go func() {
			_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowRefs, Text: text})
			sh <- err
		}()
		if err := s.pumpUntil(sh); err != nil {
			t.Fatal(err)
		}
	}
	show("c.go:1-2 d.go:1-2")
	s.settle()
	if got := w.MultibufferCaret(); got != "c.go:1" {
		t.Fatalf("first open: caret at %s", got)
	}
	gate := g.gate(w.cfg.Root + "/e.go")
	show("e.go:1-2 f.go:1-2")
	s.until("f.go landed", func() bool { s.frame(); return strings.Contains(w.MultibufferDump(), "f1") })
	close(gate)
	s.until("e.go landed", func() bool { s.frame(); return strings.Contains(w.MultibufferDump(), "e1") })
	s.settle()
	if got := w.MultibufferCaret(); got != "e.go:1" {
		t.Fatalf("a new list of references, no input of the person's: the caret is at %s (the excerpt read first), not the first excerpt e.go:1", got)
	}
}

// A text of references (dt show --refs FILE, or ShowRequest.Text) names
// the same line twice in two spellings: ExtractRefs drops an exact repeat
// ("pkg/b.go:3 ... pkg/b.go:3" is one reference, the file is shown), but
// "pkg/b.go:3 ... ./pkg/b.go:3" is refused whole as "repeats reference 1".
// Prose written by an agent repeats itself; one reference named twice is
// still one reference (R62: one ref opens that file).
func TestZZRevRefsTextSameRefTwoSpellingsRefused(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Text: "see pkg/b.go:3, and again pkg/b.go:3"}); err != nil {
		t.Fatalf("an exact repeat: %v", err)
	}
	v, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Text: "see pkg/b.go:3, and again ./pkg/b.go:3"})
	if err != nil || v.Path != "pkg/b.go" {
		t.Fatalf("one line named in two spellings: %+v, %v", v, err)
	}
}

// The workspace's name of a found file is shown in the excerpt's head as
// it is: a file named with a bidi override (a cloned repository, a careless
// agent) reorders the head the person reads. Every other place the
// control channel shows a path escapes it (display.Safe in the strip and
// the errors); the multibuffer's head, now reachable by any agent through
// ShowRefs, does not.
func TestZZRevRefsExcerptHeadShowsRawBidi(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	name := "pkg/x‮og.b.go"
	if err := os.WriteFile(filepath.Join(x.root, filepath.FromSlash(name)), []byte("evil 1\nevil 2\n"), 0o644); err != nil {
		t.Skip("the file system refuses the name:", err)
	}
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{ref(t, "pkg/b.go:1"), {Path: name}}}); err != nil {
		t.Fatal(err)
	}
	d := x.waitMB(t, "b line 1", "evil 1")
	for _, line := range strings.Split(d, "\n") {
		if !strings.HasPrefix(line, "file:") {
			continue // only the heads: the file's own text is the file's
		}
		for _, r := range line {
			if display.Unsafe(r) {
				t.Fatalf("raw %U in the multibuffer's head: %q", r, line)
			}
		}
	}
}
