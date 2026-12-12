package embed

import (
	"testing"
)

// Promise A: HELLO states the base "with a label saying how it was chosen",
// or an empty Base and "not resolved yet". The host's own Options.Base (the
// R25 host path, the commit the session's worktree was made from) is stated
// as Base with an empty BaseLabel: neither a how-chosen label nor "not
// resolved yet".
func TestZZHngHostBaseHelloHasLabel(t *testing.T) {
	root := baseRepo(t)
	head := baseGit(t, root, "rev-parse", "HEAD")
	_, l := serveNoFile(t, Options{Root: root, Base: head})
	c, err := dial(t, l, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	got := c.Workspace()
	if got.Base != head {
		t.Fatalf("HELLO.Base = %q, want the host's base %q", got.Base, head)
	}
	if got.BaseLabel == "" {
		t.Fatalf("HELLO with a host-supplied base states no label: %+v (want how it was chosen, e.g. \"host base\")", got)
	}
}
