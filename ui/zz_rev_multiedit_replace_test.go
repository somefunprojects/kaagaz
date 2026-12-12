package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// BIG: an unopened file that changed on disk between the preview and the
// apply is edited anyway. The preview records no hash per file
// (replacePreview holds only paths and counts); replaceFilesApply re-reads
// the file (replace_files.go Store.Read in the apply loop) and uses that
// fresh read's hash as the Expect for Store.Replace, so the write is built
// on bytes the person never previewed. Preview said "1 match in 1 file";
// an agent then rewrote c.go with three matches and other text; apply
// replaces all three in the agent's new bytes. R39(2): a write built on a
// stale revision is refused, never merged silently.
func TestZZRevMultieditReplaceDiskChangedSincePreviewIsRefused(t *testing.T) {
	w, s, f := newSearchIn(t, map[string]string{
		"a.go": "package a\n",
		"c.go": "needle\n",
	})
	cPath := filepath.Join(w.cfg.Root, "c.go")
	f.res["needle"] = hits(false, false, "c.go:1")

	s.replFiles()
	s.typ("needle")
	s.press(port.KeyTab, 0)
	s.typ("DONE")
	s.press(port.KeyEnter, 0)
	s.settle()
	if got := boxSays(w); !strings.Contains(got, "1 match in 1 file") {
		t.Fatalf("premise: preview = %q", got)
	}

	// Another process rewrites c.go after the person saw the preview.
	agent := "needle needle\nagent text\nneedle\n"
	if err := os.WriteFile(cPath, []byte(agent), 0o644); err != nil {
		t.Fatal(err)
	}

	s.replAll()
	s.settle()

	got, _ := os.ReadFile(cPath)
	if string(got) != agent {
		t.Fatalf("c.go changed on disk after the preview was edited anyway:\n got %q\nwant %q (refused: changed since preview)\nsummary %q",
			got, agent, boxSays(w))
	}
}

// BIG (escape, needs a racing writer): confineReplacePath checks the path
// once, then the apply loop hands the joined path to Store.Read and
// Store.Replace, and filestore.Local follows every symlink in it (local.go
// resolve). A directory swapped for a link to outside the workspace after
// the check and before the read is followed: the file outside is read and
// replaced. Here the swap happens at the moment of the apply's Read.
// Rename's disk apply (rename.go Store.Read/Replace on dw.abs) has the same
// shape.
func TestZZRevMultieditReplaceDirSwappedToOutsideDuringApply(t *testing.T) {
	w, s, f := newSearchIn(t, map[string]string{
		"a.go":     "package a\n",
		"sub/x.go": "needle inside\n",
	})
	outside := t.TempDir()
	outFile := filepath.Join(outside, "x.go")
	if err := os.WriteFile(outFile, []byte("needle outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.res["needle"] = hits(false, false, "sub/x.go:1")

	s.replFiles()
	s.typ("needle")
	s.press(port.KeyTab, 0)
	s.typ("DONE")
	s.press(port.KeyEnter, 0)
	s.settle()
	if got := boxSays(w); !strings.Contains(got, "1 match in 1 file") {
		t.Fatalf("premise: preview = %q", got)
	}

	hs := &hookStore{Store: w.cfg.Store}
	w.cfg.Store = hs
	sub := filepath.Join(w.cfg.Root, "sub")
	target := filepath.Join(sub, "x.go")
	var swapped atomic.Bool
	hs.onRead = func(ctx context.Context, name string) {
		if name != target || !swapped.CompareAndSwap(false, true) {
			return
		}
		if err := os.Rename(sub, sub+".old"); err != nil {
			t.Errorf("swap: %v", err)
			return
		}
		if err := os.Symlink(outside, sub); err != nil {
			t.Errorf("swap: %v", err)
		}
	}

	s.replAll()
	s.settle()
	if !swapped.Load() {
		t.Fatalf("premise: the apply never read %s; summary %q", target, boxSays(w))
	}
	if got, _ := os.ReadFile(outFile); string(got) != "needle outside\n" {
		t.Fatalf("a file outside the workspace was replaced through a swapped directory: %q (summary %q)", got, boxSays(w))
	}
}

// BIG: Esc while the disk part of an apply is running leaves a partial apply
// without a word. closeInput cancels the apply's context; the loop stops at
// the next file (replace_files.go ctx.Err check), and replaceFilesApplyLanded
// returns early when the box is gone (`if !live { return }`) without saying
// anything, although the open file was already replaced in memory and a disk
// file may have been written.
func TestZZRevMultieditReplaceEscDuringApplySaysWhatWasDone(t *testing.T) {
	w, s, f := newSearchIn(t, map[string]string{
		"a.go": "needle open\n",
		"b.go": "needle b\n",
		"c.go": "needle c\n",
	})
	f.res["needle"] = hits(false, false, "a.go:1", "b.go:1", "c.go:1")

	s.replFiles()
	s.typ("needle")
	s.press(port.KeyTab, 0)
	s.typ("DONE")
	s.press(port.KeyEnter, 0)
	s.settle()
	if got := boxSays(w); !strings.Contains(got, "3 matches in 3 files") {
		t.Fatalf("premise: preview = %q", got)
	}

	hs := &hookStore{Store: w.cfg.Store}
	w.cfg.Store = hs
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	hs.onReplace = func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, content []byte, opt filestore.Options) (bool, filestore.Result, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return false, filestore.Result{}, nil
	}

	s.replAll()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("premise: the disk apply never reached Replace")
	}
	if w.Text() != "DONE open\n" {
		close(release)
		t.Fatalf("premise: open a.go not replaced in memory: %q", w.Text())
	}
	s.press(port.KeyEscape, 0)
	close(release)
	s.settle()

	if msg := w.Message(); !strings.Contains(msg, "replaced") {
		t.Fatalf("a partial replace (a.go edited, b.go/c.go maybe not) ended without a word: message %q, a.go %q", msg, w.Text())
	}
}
