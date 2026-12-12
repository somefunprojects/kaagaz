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

func hiddenrevRepo(t *testing.T) (root, head string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root = localRoot(t)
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
	h, err := testgit.Command(root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return root, strings.TrimSpace(string(h))
}

type hiddenrevProbe struct {
	loads int
	comp  *reviewcomp.Snapshot
	busy  bool
	keys  int
}

func (r *rig) hiddenrevLook() hiddenrevProbe {
	var p hiddenrevProbe
	r.sf.on(func(port.Client, port.Host) {
		ws := r.ed.cl.ws.Load()
		p = hiddenrevProbe{ws.ReviewLoads(), ws.ReviewComposite(), ws.Busy(), ws.KeysSide()}
	})
	return p
}

func (r *rig) hiddenrevSettle() hiddenrevProbe {
	r.t.Helper()
	time.Sleep(300 * time.Millisecond)
	var p hiddenrevProbe
	waitFor(r.t, "idle", func() bool { p = r.hiddenrevLook(); return !p.busy })
	return p
}

// The promise: a review not on the screen does no work. In the embedded

// side pane (LayoutFile) a person searching opens a multibuffer: it goes on

// the review's side and takes the screen, the review's tab behind it. While

// the person reads the results, the agent writes the open file: the review

// is not on the screen, yet it loads and builds its composite on the UI

// goroutine (the freeze the change was to end). [The builder's own

// **Doubt**: "a review tab behind another tab of a shown side still counts

// as shown"; this test says it should not.]

func TestZZRevHiddenrevBehindResultsDoesNoWork(t *testing.T) {
	root, head := hiddenrevRepo(t)
	r := newRig(t, Options{Root: root, Base: head})
	r.open("a.go", Lines{})
	r.ed.Focus()
	if err := r.ed.Run(CmdReviewPane); err != nil { // loaded once, as a person looks
		t.Fatal(err)
	}
	waitFor(t, "the review loaded", func() bool { p := r.hiddenrevLook(); return p.keys == 1 && p.loads > 0 && !p.busy })
	r.sf.on(func(_ port.Client, h port.Host) {
		if err := r.ed.cl.ws.Load().OpenMultibuffer(h, []string{"a.go:1-3"}); err != nil {
			t.Error(err)
		}
	})
	front := "results"
	waitFor(t, "the results in front", func() bool {
		code := true
		r.sf.on(func(port.Client, port.Host) { code = r.ed.cl.ws.Load().CodeView() })
		return !code && r.keysSide() == 1
	})
	before := r.hiddenrevSettle()
	// the agent writes the open file twice (MergeDisk: the review is due)
	for i, s := range []string{"return 111", "return 1111"} {
		if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(strings.Replace(sample, "return 1", s, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the agent's write taken in", func() bool { return strings.Contains(r.text(), s) })
		_ = i
	}
	after := r.hiddenrevSettle()
	if after.loads != before.loads || after.comp != before.comp {
		t.Fatalf("the review behind the results (%s in front) worked: loads %d→%d, composite rebuilt %v",
			front, before.loads, after.loads, after.comp != before.comp)
	}
}

// Many hidden edits, then shown: the review shown is the current one (the

// last edit's text in it), not the one loaded before hiding, and the folds

// first wanted are not lost.

// zz_hunt_a3's promise (R89: Base "" pins to HEAD at New, the remote too)

// under the new rule that a hidden review loads nothing: the agent commits

// BEFORE the review was ever shown, so the first load is after the commit.

// The base must still be the commit HEAD named at New, app.go still listed.
