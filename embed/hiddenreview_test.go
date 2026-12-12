package embed

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// The front's promise (2026-11-26): in the embedded editor a review that is
// not shown does no work at all (no git load, no composite build, no
// rebuild for a file read); it starts when shown and stops when hidden
// again: the gate the standalone editor's closed tab has (f9045415), for a
// tab that is open but off the screen (LayoutFile shows one side at a time).
func TestHiddenEmbeddedReviewDoesNoWork(t *testing.T) {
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
	r := newRig(t, Options{Root: root, Base: strings.TrimSpace(string(head))}) // LayoutFile, the default
	r.open("a.go", Lines{})
	r.ed.Focus()

	type probe struct {
		loads int
		comp  *reviewcomp.Snapshot
		code  bool
		busy  bool
		keys  int
	}
	look := func() probe {
		var p probe
		r.sf.on(func(port.Client, port.Host) {
			ws := r.ed.cl.ws.Load()
			p = probe{ws.ReviewLoads(), ws.ReviewComposite(), ws.CodeView(), ws.Busy(), ws.KeysSide()}
		})
		return p
	}
	// frames run every 3ms (fakeSurface.loop): let many go by, then the
	// workspace must be idle with nothing done for the review
	settle := func() probe {
		time.Sleep(300 * time.Millisecond)
		var p probe
		waitFor(t, "idle", func() bool { p = look(); return !p.busy })
		return p
	}
	run := func(cmd string) {
		if err := r.ed.Run(cmd); err != nil {
			t.Fatal(err)
		}
	}
	edit := func(s string) { // the open file changed and saved: the review is due again (pollTab)
		r.sf.typeText(s)
		run(CmdSave)
		r.state("saved", func(st State) bool { return !st.Dirty })
	}

	p0 := look()
	if p0.keys != 0 {
		t.Fatalf("the file side has not the keys at open: side %d", p0.keys)
	}
	edit("// hidden\n")
	p := settle()
	if p.loads != 0 || p.code || p.comp != p0.comp {
		t.Fatalf("the hidden review worked: loads %d, code view %v, composite rebuilt %v", p.loads, p.code, p.comp != p0.comp)
	}

	r.state("the host told a load waits", func(s State) bool { return s.ReviewDue })
	if len(r.h.seen(EvReviewDue)) == 0 {
		t.Fatal("no EvReviewDue")
	}
	run(CmdReviewPane) // the review takes the pane
	waitFor(t, "the review shown and loaded", func() bool { p = look(); return p.keys == 1 && p.loads > 0 && p.code && !p.busy })

	r.state("nothing due once loaded", func(s State) bool { return !s.ReviewDue })
	run(CmdFilePane) // back to the file: the review hidden again
	waitFor(t, "the file side", func() bool { return look().keys == 0 })
	shown := settle()
	edit("// hidden again\n")
	edit("// and again\n")
	p = settle()
	if !strings.Contains(r.text(), "// and again") {
		t.Fatalf("the edits did not land: %q", r.text())
	}
	if p.loads != shown.loads || p.comp != shown.comp {
		t.Fatalf("the review hidden again worked: loads %d→%d, composite rebuilt %v", shown.loads, p.loads, p.comp != shown.comp)
	}

	run(CmdReviewPane) // shown again: what waited is loaded now
	waitFor(t, "the review loaded again", func() bool {
		p = look()
		return p.keys == 1 && p.loads > shown.loads && p.comp != shown.comp && !p.busy
	})
}
