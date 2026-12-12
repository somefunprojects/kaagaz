package embed

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Sides (job A) with the session: what h2's promises say of them.

func putRawSession(t *testing.T, dir, body string) {
	t.Helper()
	os.MkdirAll(dir, 0o700)
	if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Sleep (or Close) before the reopen is over keeps the side with the keys
// as read, as it keeps the tabs not put back yet.
func TestSidesSleepWhileReopeningKeepsTheKeysSide(t *testing.T) {
	root, dir := stateRoot(t)
	for range 3 {
		putRawSession(t, dir, `{"version":1,"sides":[{"tabs":[{"path":"a.go","line":3},{"path":"c.go","line":100,"top":90}],"active":1}],"focus":1,"review":true}`)
		ed, err := newEditor(Options{Root: root, StateDir: dir}, (&fakeMaker{}).make)
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the workspace", func() bool { return ed.cl.ws.Load() != nil })
		if err := ed.Sleep(); err != nil { // no view: the other tabs never land
			t.Fatal(err)
		}
		<-ed.Done()
		if m := rawSession(t, dir); m["focus"] != float64(1) {
			t.Fatalf("after a quick sleep: %v", m)
		}
		if s := sessionOf(t, dir); !slices.Equal(tabPaths(s), []string{"a.go", "c.go"}) || s.Active != 1 {
			t.Fatalf("tabs %+v", s)
		}
	}
}

// The keys in the review side, a gone file and one outside Root on the
// file side: one line, the rest back, the keys where they were.
func TestSidesReviewFocusedGoneAndOutside(t *testing.T) {
	root, dir := stateRoot(t)
	outside := t.TempDir()
	writeFile(t, outside, "x.go", "package x\n")
	os.Symlink(filepath.Join(outside, "x.go"), filepath.Join(root, "x.go"))
	putRawSession(t, dir, `{"version":1,"sides":[{"tabs":[{"path":"gone.go"},{"path":"a.go","line":3,"text":"\treturn 1"},{"path":"x.go"},{"path":"c.go","line":100,"top":90,"text":"var c101 = 0"}],"active":3}],"focus":1,"review":true}`)
	r := newRig(t, Options{Root: root, StateDir: dir})
	after := r.reopened()
	if !slices.Equal(tabPaths(after), []string{"a.go", "c.go"}) || after.Tabs[after.Active].Path != "c.go" || r.tab("c.go").Line != 100 || r.tab("a.go").Line != 3 {
		t.Fatalf("tabs %+v", after)
	}
	waitFor(t, "the keys in the review side", func() bool { return r.keysSide() == 1 })
	n := r.state("the line", func(s State) bool { return s.Note != "" }).Note
	if !strings.Contains(n, "2 not reopened") || !strings.Contains(n, "gone.go (gone)") || !strings.Contains(n, "x.go (outside the workspace)") || strings.Contains(n, "\n") {
		t.Fatalf("note %q", n)
	}
}

// Closing the last file closes cleanly, focuses the open review, and persists
// the empty tab list so reopening does not resurrect the closed file.
func TestSidesLastFileStays(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	if err := r.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	r.state("last file closed", func(s State) bool { return s.Path == "" && s.Selection == (Lines{}) })
	waitFor(t, "the keys in the review side", func() bool { return r.keysSide() == 1 })
	r.closeNow()
	if s := sessionOf(t, dir); len(tabPaths(s)) != 0 {
		t.Fatalf("saved %+v", s)
	}
	if m := rawSession(t, dir); m["focus"] != float64(1) {
		t.Fatalf("saved %v", m)
	}
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	r2.reopened()
	waitFor(t, "the keys back in the review side", func() bool { return r2.keysSide() == 1 })
}
