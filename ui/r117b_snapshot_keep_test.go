package ui

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Keep test for R117 B deletion 1 (the snapshot store): runs today's review on
// a git base (MergeBase) for added, modified, deleted, rename, binary, and
// untracked files, pinning the exact items, statuses, and bytes that a
// snapshot-based run of the same tree shows today. Must pass before and after
// the snapshot store is deleted.
func TestR117BSnapshotDeleteKeepGitBaseReview(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	const (
		modOld = "package p\n\nfunc Mod() int { return 1 }\n"
		modNew = "package p\n\nfunc Mod() int { return 42 }\n"
		delOld = "package p\n\nfunc Del() int { return 2 }\n"
		renOld = "package p\n\n// Ren keeps shared lines for rename detection.\nfunc Ren(x int) int {\n\ta := x + 1\n\tb := a * 2\n\tc := b - 3\n\treturn c\n}\n"
		renNew = "package p\n\n// Ren keeps shared lines for rename detection.\nfunc Ren(x int) int {\n\ta := x + 1\n\tb := a * 2\n\tc := b - 3\n\treturn c + 1\n}\n"
		addNew = "package p\n\nfunc Add() int { return 3 }\n"
		untNew = "package p\n\nfunc Untracked() int { return 9 }\n"
		binOld = "\x89PNG\r\n\x1a\n\x00\x00\x00oldbin"
		binNew = "\x89PNG\r\n\x1a\n\x00\x00\x00newbin"
	)

	uiMBGit(t, repo, "init", "-q", "-b", "main")
	uiMBWrite(t, repo, "mod.go", modOld)
	uiMBWrite(t, repo, "del.go", delOld)
	uiMBWrite(t, repo, "ren_old.go", renOld)
	uiMBWrite(t, repo, "pic.bin", binOld)
	uiMBGit(t, repo, "add", ".")
	uiMBGit(t, repo, "commit", "-q", "-m", "base")

	// Apply the six change cases on top of the committed base:
	// 1. added (staged), 2. modified, 3. deleted, 4. rename, 5. binary, 6. untracked.
	uiMBWrite(t, repo, "add.go", addNew)
	uiMBGit(t, repo, "add", "add.go")
	uiMBWrite(t, repo, "mod.go", modNew)
	if err := os.Remove(filepath.Join(repo, "del.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo, "ren_old.go")); err != nil {
		t.Fatal(err)
	}
	uiMBWrite(t, repo, "ren_new.go", renNew)
	uiMBWrite(t, repo, "pic.bin", binNew)
	uiMBWrite(t, repo, "untracked.go", untNew)

	l, err := OpenLoop(LoopOptions{
		Root:        repo,
		MergeBase:   true,
		StateDir:    filepath.Join(dir, "state"),
		Open:        "mod.go",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	s := newSurface(t, l.W)
	s.settle()
	doc := l.W.rv.shown
	if doc == nil {
		t.Fatal("review doc did not load")
	}

	type wantFile struct {
		itemCount int
		kinds     []changeset.Kind
		oldPath   string
		newPath   string
		binary    bool
		oldWant   string
		newWant   string
		paneSub   string
	}
	wants := map[string]wantFile{
		"add.go":       {itemCount: 3, kinds: []changeset.Kind{changeset.KindAdd, changeset.KindHunk}, newPath: "add.go", newWant: addNew, paneSub: "func Add() int { return 3 }"},
		"mod.go":       {itemCount: 1, kinds: []changeset.Kind{changeset.KindHunk}, oldPath: "mod.go", newPath: "mod.go", oldWant: modOld, newWant: modNew, paneSub: "return 42"},
		"del.go":       {itemCount: 1, kinds: []changeset.Kind{changeset.KindDelete}, oldPath: "del.go", oldWant: delOld, paneSub: "func Del() int { return 2 }"},
		"ren_new.go":   {itemCount: 2, kinds: []changeset.Kind{changeset.KindRename, changeset.KindHunk}, oldPath: "ren_old.go", newPath: "ren_new.go", oldWant: renOld, newWant: renNew, paneSub: "return c + 1"},
		"pic.bin":      {itemCount: 1, kinds: []changeset.Kind{changeset.KindReplace}, oldPath: "pic.bin", newPath: "pic.bin", binary: true, oldWant: binOld, newWant: binNew},
		"untracked.go": {itemCount: 3, kinds: []changeset.Kind{changeset.KindAdd, changeset.KindHunk}, newPath: "untracked.go", newWant: untNew, paneSub: "func Untracked() int { return 9 }"},
	}

	byPath := make(map[string][]*reviewdoc.Item)
	for _, it := range doc.Items {
		p := it.NewPath
		if p == "" {
			p = it.OldPath
		}
		byPath[p] = append(byPath[p], it)
	}
	gotPaths := make([]string, 0, len(byPath))
	for p := range byPath {
		gotPaths = append(gotPaths, p)
	}
	slices.Sort(gotPaths)
	wantPaths := []string{"add.go", "del.go", "mod.go", "pic.bin", "ren_new.go", "untracked.go"}
	if !slices.Equal(gotPaths, wantPaths) {
		t.Fatalf("review file paths = %v, want %v", gotPaths, wantPaths)
	}

	for path, w := range wants {
		its := byPath[path]
		if len(its) != w.itemCount {
			t.Errorf("%s: item count = %d, want %d", path, len(its), w.itemCount)
		}
		seenKinds := map[changeset.Kind]bool{}
		var paneAll strings.Builder
		for _, it := range its {
			if it.OldPath != w.oldPath || it.NewPath != w.newPath {
				t.Errorf("%s: paths = (%q -> %q), want (%q -> %q)", path, it.OldPath, it.NewPath, w.oldPath, w.newPath)
			}
			for _, ex := range it.Excerpts {
				seenKinds[ex.Kind] = true
			}
			fc := it.FileChange()
			if fc == nil {
				t.Errorf("%s: nil FileChange", path)
				continue
			}
			if w.oldWant != "" && !bytes.Equal(fc.Old.Data, []byte(w.oldWant)) {
				t.Errorf("%s: Old.Data = %q, want %q", path, string(fc.Old.Data), w.oldWant)
			}
			if w.newWant != "" && !bytes.Equal(fc.New.Data, []byte(w.newWant)) {
				t.Errorf("%s: New.Data = %q, want %q", path, string(fc.New.Data), w.newWant)
			}
			if w.binary {
				ex := it.Excerpts[0]
				if !ex.BinarySide(true) || !ex.BinarySide(false) {
					t.Errorf("%s: BinarySide(old=%v, new=%v), want both true", path, ex.BinarySide(true), ex.BinarySide(false))
				}
				if len(ex.Parts) != 1 || !bytes.Equal(ex.Parts[0].Old, []byte(w.oldWant)) || !bytes.Equal(ex.Parts[0].New, []byte(w.newWant)) {
					t.Errorf("%s: binary part bytes mismatch (parts=%d)", path, len(ex.Parts))
				}
			}
			paneAll.WriteString(reviewdoc.Text(it.PaneLines()))
			paneAll.WriteByte('\n')
		}
		for _, k := range w.kinds {
			if !seenKinds[k] {
				t.Errorf("%s: missing excerpt kind %v (got %v)", path, k, seenKinds)
			}
		}
		if w.paneSub != "" && !strings.Contains(paneAll.String(), w.paneSub) {
			t.Errorf("%s: PaneLines missing %q:\n%s", path, w.paneSub, paneAll.String())
		}
	}
}

// Scratch workspace (OpenLoop with Base == "", git AutoBase): while a tree look
// runs, Coverage shows claim.Unconfirmed ("checking for changes…"); once the
// look ends, rv.looking clears (even on error or cancel) and never sticks.
// Under R61 a failed or cancelled look on the current load sets rv.unsure so
// claim.Unconfirmed stays until a subsequent look or reload succeeds; a failed
// or cancelled look from a superseded load never poisons the newer load.
func TestR117BScratchUnconfirmedClearsAfterLook(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{"a.go": "package a\n\nconst A = 1\n"}); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{
		Root:        root,
		StateDir:    filepath.Join(dir, "state"),
		Open:        "a.go",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()
	w := l.W
	origMoved := reviewMoved
	t.Cleanup(func() { reviewMoved = origMoved })

	// 1. Clean look: shows Unconfirmed while running, clears when it returns.
	started := make(chan struct{})
	release := make(chan struct{})
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		close(started)
		<-release
		return "", nil
	}
	w.lookAtTree()
	<-started
	if cov, _ := w.Coverage(); !strings.Contains(cov, claim.Unconfirmed) {
		close(release)
		t.Fatalf("clean look in flight: coverage %q does not contain %q", cov, claim.Unconfirmed)
	}
	close(release)
	s.settle()
	if w.rv.looking || w.rv.unsure || w.Busy() {
		t.Fatalf("after clean look: looking=%v unsure=%v busy=%v", w.rv.looking, w.rv.unsure, w.Busy())
	}
	if cov, _ := w.Coverage(); strings.Contains(cov, claim.Unconfirmed) {
		t.Fatalf("after clean look: coverage still says %q: %q", claim.Unconfirmed, cov)
	}

	// 2. Failed look & cancelled look: rv.looking and Busy clear (never stick
	// running); under R61 rv.unsure holds Unconfirmed until a subsequent clean
	// look or reload confirms the tree.
	for _, tc := range []struct {
		name      string
		err       error
		viaReload bool
	}{
		{"failed_then_clean_look", errors.New("boom"), false},
		{"cancelled_then_reload", context.Canceled, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
				return "", tc.err
			}
			w.lookAtTree()
			s.settle()
			if w.rv.looking || w.Busy() {
				t.Fatalf("after %v look: looking=%v busy=%v, want false", tc.err, w.rv.looking, w.Busy())
			}
			if !w.rv.unsure {
				t.Fatalf("after %v look: unsure=false, want true (R61)", tc.err)
			}
			reviewMoved = origMoved
			if tc.viaReload {
				w.Run(s.h, CmdReviewReload)
			} else {
				w.lookAtTree()
			}
			s.settle()
			if w.rv.looking || w.rv.unsure || w.Busy() {
				t.Fatalf("after recovery: looking=%v unsure=%v busy=%v", w.rv.looking, w.rv.unsure, w.Busy())
			}
			if cov, _ := w.Coverage(); strings.Contains(cov, claim.Unconfirmed) {
				t.Fatalf("after recovery: coverage still says %q: %q", claim.Unconfirmed, cov)
			}
		})
	}

	// 3. Superseded cancelled look: old load's look returns context.Canceled
	// after a newer load has already landed -> must not stick Unconfirmed on
	// the newer load.
	t.Run("superseded_cancelled_look", func(t *testing.T) {
		oldCS := w.rv.load.ChangeSet
		oldStarted := make(chan struct{})
		oldRelease := make(chan struct{})
		reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
			if cs == oldCS {
				close(oldStarted)
				<-oldRelease
				return "", context.Canceled
			}
			return "", nil
		}
		w.lookAtTree()
		<-oldStarted
		// Trigger a reload that lands a new ledger while oldCS's look is still running.
		uiMBWrite(t, root, "a.go", "package a\n\nconst A = 2\n")
		w.Run(s.h, CmdReviewReload)
		s.until("new load landed", func() bool {
			return !w.rv.loading && w.rv.load != nil && w.rv.load.ChangeSet != oldCS
		})
		close(oldRelease)
		s.settle()
		if w.rv.looking || w.rv.unsure || w.Busy() {
			t.Fatalf("after superseded cancelled look: looking=%v unsure=%v busy=%v", w.rv.looking, w.rv.unsure, w.Busy())
		}
		if cov, _ := w.Coverage(); strings.Contains(cov, claim.Unconfirmed) {
			t.Fatalf("after superseded cancelled look: coverage still says %q: %q", claim.Unconfirmed, cov)
		}
	})
}
