package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG: replacePreview records only buffer.Rev (`openRevs`) for open tabs and
// never records the previewed *view.Document identity or checks `openDiskHashes`
// when a tab is open at apply time. If an open clean tab (`Rev() == 1`) is
// closed between preview and apply, modified on disk to different text, and
// re-opened (a fresh *view.Document whose `Buf.Snapshot().Rev()` is again 1),
// `replaceFilesApply` sees `snap.Rev() == prev.openRevs[p]` (`1 == 1`) and
// silently replaces the unpreviewed text.
func TestZZRev2MultieditReplaceClosedModifiedReopenedTabSameRevIsRefused(t *testing.T) {
	w, s, f := newSearchIn(t, map[string]string{
		"a.go": "other\n",
		"b.go": "needle one\n",
	})
	bPath := filepath.Join(w.cfg.Root, "b.go")
	aPath := filepath.Join(w.cfg.Root, "a.go")

	// Open b.go as a second tab, then return focus to a.go.
	w.Open(s.h, bPath, nil)
	s.settle()
	w.Open(s.h, aPath, nil)
	s.settle()
	if w.cur.path != "a.go" || w.tabs["b.go"] == nil {
		t.Fatalf("premise: cur=%q b.go=%v", w.cur.path, w.tabs["b.go"] != nil)
	}

	f.res["needle"] = hits(false, false, "b.go:1")
	s.replFiles()
	s.typ("needle")
	s.press(port.KeyTab, 0)
	s.typ("DONE")
	s.press(port.KeyEnter, 0)
	s.settle()
	if got := boxSays(w); !strings.Contains(got, "1 match in 1 file") {
		t.Fatalf("premise: preview = %q", got)
	}

	// Close b.go, rewrite it on disk with new matches, and re-open b.go in a
	// background tab (keeping w.cur on a.go and the replace input open).
	if err := w.CloseFile(s.h, "b.go"); err != nil {
		t.Fatalf("close b.go: %v", err)
	}
	s.frame()

	changed := "needle one\nneedle two\n"
	if err := os.WriteFile(bPath, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	loadErr := make(chan error, 1)
	go func() {
		loadErr <- w.Load(context.Background(), bPath)
	}()
	s.until("b.go reloaded", func() bool {
		s.frame()
		return w.tabs["b.go"] != nil
	})
	if err := <-loadErr; err != nil {
		t.Fatalf("reload b.go: %v", err)
	}
	if got := w.tabs["b.go"].doc.Buf.Snapshot().Text().String(); got != changed {
		t.Fatalf("premise: reloaded b.go = %q", got)
	}
	if w.inp == nil || !w.inp.repl {
		t.Fatalf("premise: replace input closed unexpectedly")
	}

	s.replAll()
	s.settle()

	got := w.tabs["b.go"].doc.Buf.Snapshot().Text().String()
	if got != changed {
		t.Fatalf("re-opened b.go with changed disk text was modified anyway:\n got %q\nwant %q\nsummary %q",
			got, changed, boxSays(w))
	}
	if summary := boxSays(w); !strings.Contains(summary, "b.go (changed since preview)") {
		t.Fatalf("expected b.go reported as changed since preview, got %q", summary)
	}
}
