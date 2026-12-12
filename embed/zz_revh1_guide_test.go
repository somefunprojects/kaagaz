package embed

// Review rev-h1: embed/README.md (the integration guide) held against the
// code. Each test takes a sentence of the README literally.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// README section 7: "The keys as Commands() reports them on this branch,
// with no Shortcuts". The table is parsed from the README and compared,
// row by row, with Commands() under each preset and with capture on.
func TestZZRevH1KeysTableIsCommands(t *testing.T) {
	data, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	type row struct{ ids, vs, jb, cap []string }
	var rows []row
	in := false
	idRe := regexp.MustCompile("`([a-zA-Z]+\\.[a-zA-Z]+)`")
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "| ID | VS Code preset") {
			in = true
			continue
		}
		if !in {
			continue
		}
		if !strings.HasPrefix(line, "|") {
			if len(rows) > 0 {
				break
			}
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) != 4 || strings.HasPrefix(strings.TrimSpace(cells[0]), "---") {
			continue
		}
		var ids []string
		for _, m := range idRe.FindAllStringSubmatch(cells[0], -1) {
			ids = append(ids, m[1])
		}
		split := func(c string) []string {
			c = strings.TrimSpace(c)
			if c == "same" {
				return nil
			}
			return strings.Split(c, " / ")
		}
		r := row{ids: ids, vs: split(cells[1]), jb: split(cells[2]), cap: split(cells[3])}
		if r.jb == nil {
			r.jb = r.vs
		}
		if r.cap == nil {
			r.cap = r.vs
		}
		rows = append(rows, r)
	}
	if len(rows) < 20 {
		t.Fatalf("parsed %d rows of the README's key table", len(rows))
	}
	live := map[string]map[string][]string{}
	for _, m := range []struct {
		name string
		p    Preset
		cap  bool
	}{{"vs", PresetVSCode, false}, {"jb", PresetJetBrains, false}, {"cap", PresetVSCode, true}} {
		r := newRig(t, Options{Root: localRoot(t), Keymap: Keymap{Preset: m.p}})
		r.ed.SetCapture(m.cap)
		live[m.name] = map[string][]string{}
		for _, c := range r.ed.Commands() {
			live[m.name][c.ID] = c.Keys
		}
	}
	listed := map[string]bool{}
	for _, r := range rows {
		for col, want := range map[string][]string{"vs": r.vs, "jb": r.jb, "cap": r.cap} {
			if len(want) != len(r.ids) {
				t.Errorf("README row %v: %s column has %d entries for %d IDs", r.ids, col, len(want), len(r.ids))
				continue
			}
			for i, id := range r.ids {
				listed[id] = true
				got, ok := live[col][id]
				if !ok {
					t.Errorf("README names %s, which Commands() does not list", id)
					continue
				}
				w := strings.Split(strings.TrimSpace(want[i]), ", ")
				if w[0] == "—" { // changed (job B, R86): no key
					w = nil
				}
				if !slices.Equal(got, w) {
					t.Errorf("%s, %s: README says %q, Commands() says %q", id, col, w, got)
				}
			}
		}
	}
	for id := range live["vs"] {
		if !listed[id] {
			t.Errorf("Commands() lists %s, which the README's key table leaves out", id)
		}
	}
}

// README sections 1, 6 and 8: the close duty as the quick start does it.
// State().Dirty and Unsaved() before, Close saves with the conditional
// save, Done, then Err: nil when saved; ErrUnsaved with the file in
// Unsaved() when the disk changed meanwhile; CloseDiscard names what was
// dropped and Err does not report it.
func TestZZRevH1CloseDutyAsWritten(t *testing.T) {
	edit := func(t *testing.T) (*rig, string) {
		root := localRoot(t)
		r := newRig(t, Options{Root: root})
		r.open("a.go", Lines{From: 1, To: 1})
		r.sf.key(port.KeyUp, port.ModCmd)
		r.typeOK("// edit\n")
		r.state("dirty", func(s State) bool { return s.Dirty })
		if u := r.ed.Unsaved(); len(u) != 1 || !strings.HasSuffix(u[0], "a.go") {
			t.Fatalf("Unsaved() before Close = %q, want a.go named", u)
		}
		return r, filepath.Join(r.ed.root, "a.go")
	}
	done := func(t *testing.T, ed *Editor) {
		go func() {}() // the README: wait off the main thread; here there is none
		select {
		case <-ed.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("Done did not close")
		}
	}

	t.Run("saved", func(t *testing.T) {
		r, p := edit(t)
		rep := r.saveAllClose() // R95: SaveAll, then Close
		if rep.err != nil {
			t.Fatalf("Err after a clean save-and-close: %v", rep.err)
		}
		if b, _ := os.ReadFile(p); !strings.HasPrefix(string(b), "// edit\n") {
			t.Fatalf("SaveAll+Close did not save: %q", b)
		}
		if len(rep.unsaved) != 0 {
			t.Fatalf("Unsaved() after a good save = %q", rep.unsaved)
		}
	})
	t.Run("discard", func(t *testing.T) {
		r, p := edit(t)
		r.ed.CloseDiscard()
		r.ed.Close() // the first of the two decides
		done(t, r.ed)
		if err := r.ed.Err(); err != nil {
			t.Fatalf("Err after CloseDiscard = %v, want nil", err)
		}
		if u := r.ed.Unsaved(); len(u) != 1 {
			t.Fatalf("Unsaved() after CloseDiscard = %q, want the dropped file", u)
		}
		if b, _ := os.ReadFile(p); string(b) != sample {
			t.Fatalf("CloseDiscard saved: %q", b)
		}
	})
}

// README section 1: "A file that does not exist is not an error from
// Open: it ends as EvOpenFailed."
func TestZZRevH1MissingFileIsAnEvent(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	if err := r.ed.Open("nope.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatalf("Open of a missing file returned %v", err)
	}
	waitFor(t, "EvOpenFailed for nope.go", func() bool {
		for _, ev := range r.h.seen(EvOpenFailed) {
			if ev.Path == "nope.go" && ev.Lines == (Lines{1, 1}) {
				return true
			}
		}
		return false
	})
}

// README sections 4 and 9: without Serve, go to definition says "no lookup
// service here (not a git worktree)" even inside a git worktree.
func TestZZRevH1NoLookupsWithoutServe(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	root := localRoot(t)
	if out, err := testgit.CommandPath(git, root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{From: 3, To: 3}) // func One() int
	r.sf.key(port.KeyHome, 0)
	for range 6 { // onto "One"
		r.sf.key(port.KeyRight, 0)
	}
	if err := r.ed.Run(CmdDefinition); err != nil {
		t.Fatal(err)
	}
	r.state("the no-lookup note", func(s State) bool {
		return strings.Contains(s.Note, "No lookup outside a git worktree")
	})
}

// README section 5: "It takes a lock: kgz and the pane cannot both hold one
// workspace's sidecar"; PerUser{Dir: ""} is os.UserConfigDir()/kaagaz/comments.
func TestZZRevH1BookLockAndDefaultDir(t *testing.T) {
	root := t.TempDir()
	dir := t.TempDir()
	b1, err := comments.OpenWorkspace(root, comments.PerUser{Dir: dir}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b1.Close()
	if b2, err := comments.OpenWorkspace(root, comments.PerUser{Dir: dir}, comments.Options{}); err == nil {
		b2.Close()
		t.Fatal("a second Book on the same workspace's sidecar was opened")
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		t.Skip(err)
	}
	sc, err := comments.PerUser{}.Sidecar(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sc, filepath.Join(cfg, "kaagaz", "comments")+string(filepath.Separator)) {
		t.Fatalf("PerUser{} sidecar %s is not under %s", sc, filepath.Join(cfg, "kaagaz", "comments"))
	}
}

// README section 4: DT_WORKSPACE is "the same string as
// ServeOptions.Workspace". Taken literally both ways: a host that gives no
// Workspace but sets DT_WORKSPACE in the agent's environment is refused
// too, and a dt with no DT_WORKSPACE is answered by any workspace.
func TestZZRevH1WorkspaceIDBothWays(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	l := inproc.Listen("revh1")
	if err := r.ed.Serve(context.Background(), l, ServeOptions{}); err != nil {
		t.Fatal(err)
	}
	r.open("a.go", Lines{})
	if _, err := dial(t, l, "session-7", 10*time.Second); !errors.Is(err, wire.ErrWorkspace) {
		t.Fatalf("dt stating DT_WORKSPACE to a Serve with no Workspace: %v, want refused", err)
	}
	if _, err := dial(t, l, "", 10*time.Second); err != nil {
		t.Fatalf("dt with no DT_WORKSPACE: %v, want answered", err)
	}
}

// README section 2, Callbacks: Deliver's "ctx ends after 30 s or at
// Close". A route that types into a terminal stops when ctx ends; a Close
// must end it.
func TestZZRevH1DeliverCtxEndsAtClose(t *testing.T) {
	loadbudget.Watch(t)
	entered := make(chan struct{})
	ended := make(chan time.Time, 1)
	o := Options{Root: localRoot(t), Deliver: func(ctx context.Context, b Batch) (Reach, error) {
		close(entered)
		<-ctx.Done()
		ended <- time.Now()
		return 0, ctx.Err()
	}}
	r := newRig(t, o)
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{3, 3}, "x")
	if err := r.ed.Send(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("Deliver was not called")
	}
	closed := time.Now()
	closeOK(t, r.ed)
	select {
	case at := <-ended:
		if d := at.Sub(closed); d > loadbudget.Budget(5*time.Second) {
			t.Fatalf("Deliver's ctx ended %v after Close", d)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Deliver's ctx did not end at Close")
	}
}
