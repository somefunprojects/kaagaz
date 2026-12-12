package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// MINOR (breaks A1 promise "Loads started by a dirty review, CheckDisk or a
// save keep the count"): on a local repository (ReviewLoad == nil), torn loads
// leave w.rv.lastCS at the last clean load. When the user saves an open file
// while w.rv.torn > 0 (mid torn retry chain or at the cap of 5), loadReview
// runs a save's fast refresh (changeset.Refresh over lastCS, res.fast == true)
// that only re-reads the saved/open files and schedules the owed full-tree load
// (w.rv.againNext = true). Because poll checks `else if !res.torn && res.err == nil`
// without `!res.fast`, the fast refresh resets w.rv.torn to 0 before the owed
// full load runs, so the owed full load starts at tornTries=0 instead of
// keeping the request's count.
func TestZZXfamA1SaveFastRefreshResetsTornAtCap(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	base, err := NewScratchWorkspace(root, map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"other.go": "package main\n\nvar X = 1\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "other.go"), []byte("package main\n\nvar X = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, s := openTestLoop(t, root, base, filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	s.until("initial load settled", func() bool {
		return !w.rv.loading && !w.rv.again && !w.Busy() && w.rv.lastCS != nil
	})

	// Cap reached on the current request while lastCS stays at the last clean
	// load (poll skips updating lastCS when res.torn is true).
	w.rv.torn = 5
	fasts := w.rv.fasts

	// User edits and saves main.go: pollTab queues a fast refresh over lastCS.
	at := len("package main\n\nfunc main() {")
	w.FileEditor().ReplaceText(at, at, " println(\"saved\") ")
	w.Document().Save(false)
	w.Document().WaitSave()

	var tornAfterFast int
	var againNextAfterFast bool
	s.until("save's fast refresh landed", func() bool {
		if w.rv.fasts > fasts {
			tornAfterFast = w.rv.torn
			againNextAfterFast = w.rv.againNext
			return true
		}
		return false
	})
	if !againNextAfterFast {
		t.Fatal("premise: expected againNext=true (owed full load pending after save's fast refresh)")
	}
	if tornAfterFast != 5 {
		t.Errorf("save's fast refresh wiped w.rv.torn from 5 to %d before the owed full load ran (againNext=%v)",
			tornAfterFast, againNextAfterFast)
	}

	// Once the owed full load actually scans the quiet tree cleanly, w.rv.torn resets to 0.
	s.until("owed full load settled cleanly", func() bool {
		return !w.rv.againNext && !w.rv.loading && !w.rv.again && !w.Busy()
	})
	if w.rv.torn != 0 {
		t.Errorf("after clean owed full load, w.rv.torn = %d, want 0", w.rv.torn)
	}
}

// Same bug mid torn retry chain, driven through poll's torn result intake:
// a torn load (tornTries=2) lands while a save is queued, poll increments
// w.rv.torn to 3 and starts the save's fast refresh (spec.tornTries=3), and
// the fast refresh wipes w.rv.torn back to 0 before the owed full load runs.
func TestZZXfamA1SaveMidTornRetryChainResetsTornCount(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	base, err := NewScratchWorkspace(root, map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"other.go": "package main\n\nvar X = 1\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "other.go"), []byte("package main\n\nvar X = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, s := openTestLoop(t, root, base, filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	s.until("initial load settled", func() bool {
		return !w.rv.loading && !w.rv.again && !w.Busy() && w.rv.lastCS != nil
	})

	// Hold a torn load (retry #3: tornTries=2) in flight while the user saves main.go.
	w.rv.loading = true
	w.rv.torn = 2
	fasts := w.rv.fasts

	at := len("package main\n\nfunc main() {")
	w.FileEditor().ReplaceText(at, at, " println(\"mid-torn\") ")
	w.Document().Save(false)
	w.Document().WaitSave()
	s.until("save recorded while torn load in flight", func() bool {
		return len(w.rv.saved) > 0
	})

	// Deliver torn result -> poll increments w.rv.torn to 3 and launches the save's fast refresh.
	w.mu.Lock()
	w.rvRes = &rvResult{
		sess:      w.rv.sess,
		torn:      true,
		tornTries: 2,
		tornReq:   w.rv.tornReq,
	}
	w.mu.Unlock()

	var tornAfterFast int
	var againNextAfterFast bool
	s.until("save's fast refresh landed", func() bool {
		if w.rv.fasts > fasts {
			tornAfterFast = w.rv.torn
			againNextAfterFast = w.rv.againNext
			return true
		}
		return false
	})
	if !againNextAfterFast {
		t.Fatal("premise: expected againNext=true (owed full load pending)")
	}
	if tornAfterFast != 3 {
		t.Errorf("save's fast refresh mid torn chain wiped w.rv.torn from 3 to %d before the owed full load ran",
			tornAfterFast)
	}

	s.until("owed full load settled cleanly", func() bool {
		return !w.rv.againNext && !w.rv.loading && !w.rv.again && !w.Busy()
	})
	if w.rv.torn != 0 {
		t.Errorf("after clean owed full load, w.rv.torn = %d, want 0", w.rv.torn)
	}
}
