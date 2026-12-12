package ui

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func TestReplaceFilesOpenTabChangedSincePreviewIsSkipped(t *testing.T) {
	w, s, f := newSearchIn(t, map[string]string{
		"a.go": "needle one\n",
		"b.go": "needle two\n",
	})
	f.res["needle"] = hits(false, false, "a.go:1", "b.go:1")

	s.replFiles()
	s.typ("needle")
	s.press(port.KeyTab, 0)
	s.typ("DONE")
	s.press(port.KeyEnter, 0)
	s.settle()
	if got := boxSays(w); !strings.Contains(got, "2 matches in 2 files") {
		t.Fatalf("premise: preview = %q", got)
	}

	// Open tab a.go changes between preview and apply.
	w.cur.ed.ReplaceText(0, len(w.Text()), "needle extra needle\n")
	s.frame()

	s.replAll()
	s.settle()

	if w.Text() != "needle extra needle\n" {
		t.Fatalf("open tab a.go changed since preview was modified anyway: %q", w.Text())
	}
	if got, _ := os.ReadFile(filepath.Join(w.cfg.Root, "b.go")); string(got) != "DONE two\n" {
		t.Fatalf("unchanged disk file b.go was not replaced: %q", string(got))
	}
	if got := boxSays(w); !strings.Contains(got, "a.go (changed since preview)") {
		t.Fatalf("summary missing skipped open tab: %q", got)
	}
}

func TestRenameDirSwappedToOutsideWithIdenticalContentIsRefused(t *testing.T) {
	const subSrc = "package p\n\nfunc Other() int {\n\treturn Foo()\n}\n"
	w, _, s := newRenameWorkspace(t, map[string]string{
		"a.go":     renameSampleA,
		"sub/b.go": subSrc,
	}, "a.go", nil)

	outside := t.TempDir()
	outFile := filepath.Join(outside, "b.go")
	// Identical bytes outside workspace so a hash check alone would not catch the escape.
	if err := os.WriteFile(outFile, []byte(subSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	hashA := sha256.Sum256([]byte(renameSampleA))
	hashB := sha256.Sum256([]byte(subSrc))
	a1 := strings.Index(renameSampleA, "Foo() int")
	a2 := strings.Index(renameSampleA, "Foo() + 1")
	b1 := strings.Index(subSrc, "Foo()")

	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		return RenameResult{Files: []RenameFileEdit{
			{Path: "a.go", DiskHash: hashA, Edits: []RenameTextEdit{
				{Start: a1, End: a1 + 3, NewText: r.NewName},
				{Start: a2, End: a2 + 3, NewText: r.NewName},
			}},
			{Path: "sub/b.go", DiskHash: hashB, Edits: []RenameTextEdit{{Start: b1, End: b1 + 3, NewText: r.NewName}}},
		}}, nil
	})

	hs := &hookStore{Store: w.cfg.Store}
	w.cfg.Store = hs
	sub := filepath.Join(w.cfg.Root, "sub")
	target := filepath.Join(sub, "b.go")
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

	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	s.until("idle", func() bool { s.frame(); return !w.Busy() })

	if !swapped.Load() {
		t.Fatalf("premise: rename never read %s (msg %q)", target, w.Message())
	}
	if got, _ := os.ReadFile(outFile); string(got) != subSrc {
		t.Fatalf("outside file was modified through swapped directory: %q", string(got))
	}
	if !strings.Contains(w.Message(), "outside workspace") {
		t.Fatalf("expected outside workspace refusal, got %q", w.Message())
	}
}

func TestSymbolWorkspaceRefusesCommentOrSubstringMatchWithoutLeakingTab(t *testing.T) {
	files := map[string]string{
		"a.go": "package a\nfunc Alpha() {}\n",
		"b.go": "package b\n// Beta\nfunc BetaMax() {}\n",
	}
	for _, tc := range []struct {
		name string
		line int
		col  int
	}{
		{"comment", 2, 4},
		{"substring", 3, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, s := newFind(t, files)
			w.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
				return WorkspaceSymbols{
					Symbols: []WorkspaceSymbol{{Name: "Beta", Kind: "func", Path: "b.go", Line: tc.line, Col: tc.col}},
					Total:   1,
				}, nil
			})
			w.Run(s.h, CmdSymbolWorkspace)
			s.until("ws symbols loaded", func() bool {
				s.frame()
				rs, _ := w.SymbolWorkspaceRows()
				return len(rs) == 1
			})
			s.press(port.KeyEnter, 0)
			s.until("refusal", func() bool {
				s.frame()
				return strings.Contains(w.Message(), "Beta")
			})
			if w.Summary().File != "a.go" {
				t.Fatalf("jumped to %q on stale symbol, want to stay on a.go", w.Summary().File)
			}
			if _, leaked := w.tabs["b.go"]; leaked {
				t.Fatalf("stale symbol jump leaked background tab b.go")
			}
		})
	}
}
