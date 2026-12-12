package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// SMALL (pre-existing on editor, ui/changediff.go:123-127):
// When a file whose base name is decomposed (NFD: cafe\u0301.go) is edited and
// opened in a file tab under its disk composed name (NFC: caf\u00e9.go), the
// review pane shows "modified cafe\u0301.go", open-full-file reuses the tab,
// ticks and live comments agree, but readBaseGit looks up base+":"+full by
// byte-exact path ("caf\u00e9.go"), misses "cafe\u0301.go", and leaves the file
// tab with no gutter change marks at all.
func TestZZNFDBaseReviewFileTabMissingChangeMarks(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(root, "probe\u00e9")
	if err := os.WriteFile(probe, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	a, errA := os.Lstat(probe)
	b, errB := os.Lstat(filepath.Join(root, "probee\u0301"))
	_ = os.Remove(probe)
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Skip("the disk keeps the bytes of a name: both Unicode forms are two files here (macOS APFS rig)")
	}

	git := func(args ...string) string {
		t.Helper()
		cmd := testgit.Command(root, args...)
		cmd.Env = testgit.Env("GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	const (
		nfd = "cafe\u0301.go"
		nfc = "caf\u00e9.go"
	)
	baseText := "package a\n\nfunc F() int {\n\treturn 1\n}\n"
	editText := "package a\n\nfunc F() int {\n\treturn 2\n}\n"

	git("init", "-q", "-b", "main", ".")
	git("config", "user.name", "t")
	git("config", "user.email", "t@t")
	git("config", "commit.gpgSign", "false")
	git("config", "core.precomposeunicode", "false")
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, nfd), []byte(baseText), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "base")
	base := git("rev-parse", "HEAD")

	if err := os.Remove(filepath.Join(root, nfd)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, nfc), []byte(editText), 0o644); err != nil {
		t.Fatal(err)
	}
	git("config", "core.precomposeunicode", "true")

	l, err := OpenLoop(LoopOptions{
		Root:        root,
		Base:        base,
		StateDir:    filepath.Join(dir, "state"),
		Open:        nfc,
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if bk, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			bk.Flush(10 * time.Second)
		}
		l.Close()
	})
	s := newSurface(t, l.W)
	w := l.W
	s.size = port.Point{X: 1100, Y: 400}
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	s.until("review shown", func() bool { return w.CodeView() && len(w.ReviewItems()) == 1 && !w.Busy() && !w.gitUp() })

	if got := chgMarked(w); got != "L4-L4" {
		t.Fatalf("person sees file tab change marks %q for edited NFD-base file %q opened as %q (while review shows 1 modified item); should see \"L4-L4\"", got, nfd, nfc)
	}
}
