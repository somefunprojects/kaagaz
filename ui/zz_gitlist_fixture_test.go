package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// TestZZGitListFixture measures, on a real working tree, the time from the
// first frame to git's list painted, the slowest frame while it shows
// (R102: nothing on the frame grows with it), and (KAAGAZ_GITLIST_SWAP=1)
// the time to the swap to the review. Skipped unless KAAGAZ_GITLIST_UI
// names the tree; it prints only its own numbers.
func TestZZGitListFixture(t *testing.T) {
	root := os.Getenv("KAAGAZ_GITLIST_UI")
	if root == "" {
		t.Skip("KAAGAZ_GITLIST_UI not set: real-repository measurement only")
	}
	out, err := testgit.Command(root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	first := cmpOrStr(os.Getenv("KAAGAZ_GITLIST_FIRST"), "README.md")
	l, err := OpenLoop(LoopOptions{Root: root, Base: strings.TrimSpace(string(out)), StateDir: filepath.Join(t.TempDir(), "state"), Open: first, Font: testFont(), ManualAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	w := l.W
	t0 := time.Now()
	s := newSurface(t, w)
	var worst, worstUp time.Duration
	n, upAt, firstUp := 0, 0, -1
	frame := func() {
		n++
		if firstUp < 0 && w.gitUp() {
			firstUp = n
		}
		f0 := time.Now()
		s.frame()
		d := time.Since(f0)
		worst = max(worst, d)
		if w.gitUp() && d > worstUp {
			worstUp, upAt = d, n
		}
		time.Sleep(2 * time.Millisecond)
	}
	for w.GitListShown() < 0 && w.rv.code.doc == nil && w.rv.git.err == "" && time.Since(t0) < 5*time.Minute {
		frame()
	}
	rows := time.Since(t0)
	t.Logf("%s: git_rows_ms=%d files=%d git_err=%q doc_first=%v worst_frame_ms=%d", root, rows.Milliseconds(), w.GitListShown(), w.rv.git.err, w.rv.code.doc != nil, worst.Milliseconds())
	if os.Getenv("KAAGAZ_GITLIST_SWAP") == "" {
		for i := 0; i < 50; i++ {
			frame()
		}
		t.Logf("%s: worst_frame_ms_while_list=%d at frame %d (list from frame %d; 50 frames)", root, worstUp.Milliseconds(), upAt, firstUp)
		return
	}
	for w.gitUp() && time.Since(t0) < 30*time.Minute {
		frame()
	}
	t.Logf("%s: swap_ms=%d worst_frame_ms_while_list=%d worst_frame_ms=%d", root, time.Since(t0).Milliseconds(), worstUp.Milliseconds(), worst.Milliseconds())
}
