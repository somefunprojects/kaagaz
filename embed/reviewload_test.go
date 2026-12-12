package embed

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/claim"
)

// R61, embedded: the agent's terminal sits in the same window, so the
// window never loses focus. The terminal takes the keys, the agent writes
// a file the editor has not opened, the person clicks back into the
// editor: the editor's surface gets the keyboard, the pane looks at the
// tree and withdraws its verdict.
func TestR61EmbeddedClickBackFromTerminalWithdrawsClaim(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := localRoot(t)
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "base"},
	} {
		if out, err := testgit.Command(root, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(strings.Replace(sample, "return 1", "return 11", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	head, err := testgit.Command(root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t, Options{Root: root, Base: strings.TrimSpace(string(head))})
	r.open("a.go", Lines{})
	if err := r.ed.Run(CmdReviewPane); err != nil { // a review not shown does no work (front, 2026-11-26)
		t.Fatal(err)
	}
	r.ed.Focus()
	// the surface sends each FocusEvent from its own goroutine: wait until the
	// editor has taken each one in, so a late one cannot land after the next
	r.state("focused", func(s State) bool { return s.Focused })
	coverage := func() string {
		var s string
		r.sf.on(func(port.Client, port.Host) {
			if ws := r.ed.cl.ws.Load(); ws != nil {
				s, _ = ws.Coverage()
			}
		})
		return s
	}
	idle := func() bool {
		busy := true
		r.sf.on(func(port.Client, port.Host) { busy = r.ed.cl.ws.Load().Busy() })
		return !busy
	}
	verdict := " open" // the counts, as the review is built (editor speak, 2026-12-01: no verdict words)
	waitFor(t, "the review's verdict", func() bool { return idle() && strings.Contains(coverage(), verdict) })

	r.sf.Blur() // the host's terminal takes the keys
	r.state("the editor without the keyboard", func(s State) bool { return !s.Focused })
	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte("package a\n\nvar B = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", idle)
	if c := coverage(); !strings.Contains(c, verdict) || strings.Contains(c, claim.ChangedShort) {
		t.Fatalf("no moment yet (no watcher, no timer), and the coverage moved: %q", c)
	}

	r.ed.Focus() // the person clicks into the editor
	waitFor(t, "the notice", func() bool { return idle() && strings.Contains(coverage(), claim.ChangedSinceLoaded) })
	if c := coverage(); strings.Contains(c, "honest") || !strings.Contains(c, claim.ChangedSinceLoaded) {
		t.Fatalf("a verdict stands beside the notice: %q", c)
	}
}
