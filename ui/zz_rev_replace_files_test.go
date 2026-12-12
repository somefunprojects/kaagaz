package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// SMALL: When a symlink inside the workspace is dangling and points outside the
// workspace (e.g. ws/dangling.go -> /outside/missing.go), confineReplacePath's
// os.IsNotExist branch falls back to fileid.Real(p), which stops at the
// workspace directory and treats the escaping symlink as inside the workspace
// instead of errOutsideWorkspace. Replace across files then passes it to
// Store.Read (following the symlink outside) and reports "(missing)" instead
// of "(outside workspace)".
func TestZZRevReplaceFilesDanglingSymlinkOutsideWorkspace(t *testing.T) {
	w, s, f := newSearchIn(t, map[string]string{
		"a.go": "beta open\n",
		"b.go": "beta disk\n",
	})
	outsideDir := t.TempDir()
	danglingTarget := filepath.Join(outsideDir, "missing.go")
	if err := os.Symlink(danglingTarget, filepath.Join(w.cfg.Root, "dangling.go")); err != nil {
		t.Fatal(err)
	}

	f.res["beta"] = hits(false, false, "b.go:1", "dangling.go:1")
	s.replFiles()
	s.typ("beta")
	s.press(port.KeyTab, 0)
	s.typ("NEW")
	s.press(port.KeyEnter, 0)
	s.settle()
	s.replAll()
	s.settle()

	gotSummary := boxSays(w)
	if !strings.Contains(gotSummary, "dangling.go (outside workspace)") {
		t.Fatalf("dangling symlink outside workspace not reported as outside workspace: %q", gotSummary)
	}
}
