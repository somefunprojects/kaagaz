// Review of t3/rename-one-snapshot: the asked-entry check in renameRun
// against disk changes that keep the text but move the bytes (a BOM).

package ui

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// renameRevGopls is a fake gopls for a clean tab: it reads the file's raw
// bytes (BOM included, as RenameRequest's Col counts them) and renames the
// identifier at the position. before runs first, as a disk change landing
// before gopls reads.
func renameRevGopls(path string, asked *string, before func()) RenameFunc {
	return func(_ context.Context, r RenameRequest) (RenameResult, error) {
		if before != nil {
			before()
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return RenameResult{}, err
		}
		name, off := renameSnapIdentAt(string(data), r.Line, r.Col)
		*asked = name
		if off < 0 {
			return RenameResult{}, nil
		}
		return RenameResult{Files: []RenameFileEdit{{
			Path:     "a.go",
			DiskHash: sha256.Sum256(data),
			Edits:    []RenameTextEdit{{Start: off, End: off + len(name), NewText: r.NewName}},
		}}}, nil
	}
}

// renameRevMerge writes data to path and merges it into d off the UI
// goroutine until d has seen those bytes and is idle.
func renameRevMerge(t *testing.T, d *view.Document, path string, data []byte) bool {
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Error(err)
		return false
	}
	want := sha256.Sum256(data)
	done := make(chan bool)
	go func() {
		end := time.Now().Add(10 * time.Second)
		for time.Now().Before(end) {
			d.CheckDisk()
			d.MergeDisk(view.Agent)
			if h, _, ok := d.SeenAs(); ok && h == want && !d.Busy() {
				done <- true
				return
			}
			runtime.Gosched()
		}
		done <- false
	}()
	return <-done
}

// TestZZRenameRevBOMOnlyNoFalseRefusal: a clean tab's file gains a BOM on
// disk (same text) between the position's snapshot and the question. The
// text the position was computed on is unchanged: the rename is safe and
// must not be refused.
func TestZZRenameRevBOMOnlyNoFalseRefusal(t *testing.T) {
	w, dir, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA}, "a.go", nil)
	path := filepath.Join(dir, "a.go")
	var asked string
	w.SetRename(renameRevGopls(path, &asked, nil))

	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")

	merged := false
	renameBeforeAsked = func(tb *tab) {
		renameBeforeAsked = nil
		merged = renameRevMerge(t, tb.doc, path, []byte("\xef\xbb\xbf"+renameSampleA))
	}
	t.Cleanup(func() { renameBeforeAsked = nil })

	s.press(port.KeyEnter, 0)
	s.until("rename settled", func() bool { s.frame(); return !w.Busy() })
	if !merged {
		t.Fatalf("setup: the BOM-only change was not merged")
	}
	if asked != "Foo" {
		t.Fatalf("same text, BOM added: rename refused or misaimed (gopls saw %q); message %q", asked, w.Message())
	}
}

// renameRevLine1 has the symbol on line 1: a BOM shifts its disk column.
// "Bad" ends 3 bytes before "Foo" starts.
const renameRevLine1 = "package p; var Bad, Foo = 1, 2\n\nfunc g() int { return Foo + Bad }\n"

// TestZZRenameRevBOMAfterAskLine1: the question is sent with Foo's column
// on line 1 of a file without a BOM; before gopls reads, the file gains a
// BOM (same text) and the tab merges it. gopls reads the BOM'd bytes at
// that column. The result must not rename Bad.
func TestZZRenameRevBOMAfterAskLine1(t *testing.T) {
	w, dir, s := newRenameWorkspace(t, map[string]string{"a.go": renameRevLine1}, "a.go", nil)
	path := filepath.Join(dir, "a.go")
	d := w.cur.doc
	var asked string
	merged := false
	w.SetRename(renameRevGopls(path, &asked, func() {
		merged = renameRevMerge(t, d, path, []byte("\xef\xbb\xbf"+renameRevLine1))
	}))

	caretOn(t, w, s, "Foo = 1")
	press(t, w, s.h, "F2")
	s.typ("Baz")
	s.press(port.KeyEnter, 0)
	s.until("rename settled", func() bool { s.frame(); return !w.Busy() })
	if !merged {
		t.Fatalf("setup: the BOM-only change was not merged")
	}
	got := w.cur.ed.Text()
	if asked == "Bad" && got != renameRevLine1 {
		t.Fatalf("rename of Foo renamed Bad (gopls saw %q at the sent column); buffer:\n%s\nmessage %q", asked, got, w.Message())
	}
	if asked != "Foo" && asked != "Bad" {
		t.Logf("gopls saw %q; message %q", asked, w.Message())
	}
}
