package embed

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/decor"
)

func cmGitEmbed(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.autocrlf=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func cmMarksCount(r *rig) int {
	r.t.Helper()
	var n int
	r.sf.on(func(_ port.Client, _ port.Host) {
		ws := r.ed.cl.ws.Load()
		ed := ws.FileEditor()
		if ed == nil || ed.Decor == nil {
			return
		}
		snap := ed.Doc.Buf.Snapshot()
		for _, sp := range ed.Decor(snap, 0, snap.Text().Len()) {
			if sp.Tick == decor.TickChange {
				n++
			}
		}
	})
	return n
}

func cmWaitMarks(r *rig) {
	r.t.Helper()
	waitFor(r.t, "change marks settle", func() bool {
		var settling bool
		r.sf.on(func(_ port.Client, _ port.Host) {
			settling = r.ed.cl.ws.Load().MarksSettling()
		})
		return !settling
	})
}

func TestZZCMSleepWakeWithBaseMove(t *testing.T) {
	for _, baseOpt := range []string{"HEAD", ""} {
		name := "base=" + baseOpt
		if baseOpt == "" {
			name = "base=pinned-empty"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if _, err := ui.NewScratchWorkspace(root, map[string]string{
				"a.go": "package a\n\nvar A = 1\n",
			}); err != nil {
				t.Fatal(err)
			}
			// Modify a.go on disk so it differs from HEAD.
			if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nvar A = 2\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			stateDir := t.TempDir()
			o := Options{Root: root, StateDir: stateDir, Base: baseOpt, CloseWait: time.Second}
			r := newRig(t, o)
			r.open("a.go", Lines{})
			cmWaitMarks(r)
			if got := cmMarksCount(r); got != 1 {
				t.Fatalf("before Sleep: %d change marks, want 1", got)
			}

			if err := r.ed.Sleep(); err != nil {
				t.Fatalf("Sleep: %v", err)
			}
			select {
			case <-r.ed.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("Sleep Done timeout")
			}

			// Move HEAD while asleep so HEAD now matches a.go on disk.
			cmGitEmbed(t, root, "add", "a.go")
			cmGitEmbed(t, root, "commit", "-m", "commit A=2")

			// Wake by opening a new Editor on the same StateDir and Options.
			r2 := newRig(t, o)
			waitFor(t, "reopened a.go", func() bool { return r2.ed.State().Path == "a.go" })
			cmWaitMarks(r2)
			if got := cmMarksCount(r2); got != 0 {
				t.Fatalf("after Wake with HEAD moved to match disk: %d change marks, want 0", got)
			}

			// Now Sleep again, move HEAD back via update-ref without touching disk, and Wake.
			if err := r2.ed.Sleep(); err != nil {
				t.Fatalf("Sleep 2: %v", err)
			}
			<-r2.ed.Done()
			prev := cmGitEmbed(t, root, "rev-parse", "HEAD~1")
			cmGitEmbed(t, root, "update-ref", "HEAD", prev)

			r3 := newRig(t, o)
			waitFor(t, "reopened a.go again", func() bool { return r3.ed.State().Path == "a.go" })
			cmWaitMarks(r3)
			if got := cmMarksCount(r3); got != 1 {
				t.Fatalf("after Wake with HEAD moved back: %d change marks, want 1", got)
			}
		})
	}
}

func TestZZCMEmbedKeysAndRunChangeNavigation(t *testing.T) {
	root := t.TempDir()
	if _, err := ui.NewScratchWorkspace(root, map[string]string{
		"a.go": "package a\n\nvar A = 1\nvar B = 2\nvar C = 3\n",
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nvar A = 10\nvar B = 2\nvar C = 30\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, preset := range []Preset{PresetVSCode, PresetJetBrains} {
		ed, err := newEditor(Options{Root: root, Shortcuts: harnessShortcuts(), Keymap: Keymap{Preset: preset}}, (&fakeMaker{}).make)
		if err != nil {
			t.Fatal(err)
		}
		cs := ed.Commands()
		for _, id := range []string{ui.CmdChangeNext, ui.CmdChangePrevious} {
			if ks := keysOf(cs, id); len(ks) == 0 {
				t.Errorf("%v: %s has no keys", preset, id)
			}
			if slices.Contains(ed.Unbound(), id) {
				t.Errorf("%v: %s is unbound", preset, id)
			}
		}
		closeOK(t, ed)
		<-ed.Done()
	}

	r := newRig(t, Options{Root: root, Base: "HEAD", Shortcuts: harnessShortcuts()})
	r.open("a.go", Lines{1, 1})
	cmWaitMarks(r)
	if err := r.ed.Run(ui.CmdChangeNext); err != nil {
		t.Fatalf("Run(%q): %v", ui.CmdChangeNext, err)
	}
	r.state("jumped to line 3", func(s State) bool { return s.Selection.From == 3 })
	if err := r.ed.Run(ui.CmdChangePrevious); err != nil {
		t.Fatalf("Run(%q): %v", ui.CmdChangePrevious, err)
	}
	r.state("wrapped to line 5", func(s State) bool { return s.Selection.From == 5 })
}
