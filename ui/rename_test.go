package ui

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

const renameSampleA = "package p\n\n// Foo comment\nconst s = \"Foo\"\n\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"
const renameSampleB = "package p\n\nfunc Caller() int {\n\treturn Foo()\n}\n"

func newRenameWorkspace(t *testing.T, files map[string]string, open string, km *Keymap) (*Workspace, string, *surface) {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bk, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bk.Close() })
	w, err := New(Config{
		Root:   dir,
		Store:  filestore.Local{},
		Book:   bk,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
		Keys:   km,
		Strict: true,
	}, open)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	s := newSurface(t, w)
	s.settle()
	return w, dir, s
}

func caretOn(t *testing.T, w *Workspace, s *surface, needle string) {
	t.Helper()
	txt := w.cur.ed.Text()
	idx := strings.Index(txt, needle)
	if idx < 0 {
		t.Fatalf("needle %q not found in %q", needle, txt)
	}
	w.cur.ed.SelectRange(s.h, idx, idx)
	s.frame()
}

func TestRenameKeysAndSeed(t *testing.T) {
	for _, tc := range []struct {
		name string
		km   *Keymap
		key  string
	}{
		{"standalone", nil, "F2"},
		{"vscode", ptr(PresetKeymap(PresetVSCode)), "F2"},
		{"jetbrains", ptr(PresetKeymap(PresetJetBrains)), "shift-F6"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA}, "a.go", tc.km)
			caretOn(t, w, s, "Foo() int")
			press(t, w, s.h, tc.key)
			s.frame()
			if w.inp == nil || w.inp.kind != inputRename {
				t.Fatalf("%s did not open inputRename (inp=%v, msg=%q)", tc.key, w.inp, w.Message())
			}
			if got := w.inp.ed.Text(); got != "Foo" {
				t.Fatalf("seed = %q, want Foo", got)
			}
			sel := w.inp.ed.Selections().Main()
			if sel.From() != 0 || sel.To() != len("Foo") {
				t.Fatalf("seed not all selected: [%d,%d)", sel.From(), sel.To())
			}
			// Esc closes cleanly
			s.press(port.KeyEscape, 0)
			s.frame()
			if w.inp != nil {
				t.Fatal("Esc did not close inputRename")
			}
		})
	}
}

func TestRenameOpenRefusals(t *testing.T) {
	// 1. Non-Go file
	w, _, s := newRenameWorkspace(t, map[string]string{"readme.md": "hello world\n"}, "readme.md", nil)
	caretOn(t, w, s, "hello")
	press(t, w, s.h, "F2")
	if w.inp != nil || !strings.Contains(w.Message(), "Go files only") {
		t.Fatalf("non-Go file: inp=%v msg=%q", w.inp, w.Message())
	}

	// 2. Comment, string, whitespace, keyword
	w2, _, s2 := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA}, "a.go", nil)

	caretOn(t, w2, s2, "Foo comment")
	press(t, w2, s2.h, "F2")
	if w2.inp != nil || !strings.Contains(w2.Message(), "comment or string") {
		t.Fatalf("comment: inp=%v msg=%q", w2.inp, w2.Message())
	}

	caretOn(t, w2, s2, "\"Foo\"")
	// move inside string to F
	idx := strings.Index(w2.cur.ed.Text(), "\"Foo\"") + 1
	w2.cur.ed.SelectRange(s2.h, idx, idx)
	s2.frame()
	press(t, w2, s2.h, "F2")
	if w2.inp != nil || !strings.Contains(w2.Message(), "comment or string") {
		t.Fatalf("string: inp=%v msg=%q", w2.inp, w2.Message())
	}

	caretOn(t, w2, s2, "\n\n//")
	w2.cur.ed.SelectRange(s2.h, strings.Index(w2.cur.ed.Text(), "\n\n//")+1, strings.Index(w2.cur.ed.Text(), "\n\n//")+1)
	s2.frame()
	press(t, w2, s2.h, "F2")
	if w2.inp != nil || !strings.Contains(w2.Message(), "No Go identifier") {
		t.Fatalf("blank line: inp=%v msg=%q", w2.inp, w2.Message())
	}

	caretOn(t, w2, s2, "func Foo")
	press(t, w2, s2.h, "F2")
	if w2.inp != nil || !strings.Contains(w2.Message(), "keyword") {
		t.Fatalf("keyword: inp=%v msg=%q", w2.inp, w2.Message())
	}

	// 3. Keys tab and results pane refuse
	press(t, w2, s2.h, "cmd-shift-/")
	s2.frame()
	press(t, w2, s2.h, "F2")
	if w2.inp != nil {
		t.Fatalf("Keys tab opened inputRename")
	}
}

func TestRenameValidationWithoutCallingGopls(t *testing.T) {
	w, _, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA}, "a.go", nil)
	var calls atomic.Int32
	w.SetRename(func(context.Context, RenameRequest) (RenameResult, error) {
		calls.Add(1)
		return RenameResult{}, nil
	})

	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.frame()

	for _, bad := range []string{"", "Foo", "func", "type", "return", "123abc", "foo-bar", "foo bar"} {
		w.inp.ed.SelectRange(s.h, 0, len(w.inp.ed.Text()))
		if bad == "" {
			s.press(port.KeyBackspace, 0)
		} else {
			s.typ(bad)
		}
		s.press(port.KeyEnter, 0)
		s.frame()
		if w.inp == nil {
			t.Fatalf("bad %q closed inputRename", bad)
		}
		if w.FindCount() == "" {
			t.Fatalf("bad %q gave no refusal message in box", bad)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("gopls was called %d times for invalid names", calls.Load())
	}
}

func TestRenameNilServiceRefuses(t *testing.T) {
	w, _, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA}, "a.go", nil)
	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	s.frame()
	if !strings.Contains(w.FindCount(), "no lookup service") {
		t.Fatalf("box says %q, want no lookup service", w.FindCount())
	}
}

func TestRenameOpenInMemoryUndoAndDiskAtomic(t *testing.T) {
	w, dir, s := newRenameWorkspace(t, map[string]string{
		"a.go": renameSampleA,
		"b.go": renameSampleB,
	}, "a.go", nil)

	hashA := sha256.Sum256([]byte(renameSampleA))
	hashB := sha256.Sum256([]byte(renameSampleB))
	a1 := strings.Index(renameSampleA, "Foo() int")
	a2 := strings.Index(renameSampleA, "Foo() + 1")
	b1 := strings.Index(renameSampleB, "Foo()")

	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		return RenameResult{
			Files: []RenameFileEdit{
				{
					Path:     "a.go",
					FromOpen: false,
					DiskHash: hashA,
					Edits: []RenameTextEdit{
						{Start: a1, End: a1 + 3, NewText: r.NewName},
						{Start: a2, End: a2 + 3, NewText: r.NewName},
					},
				},
				{
					Path:     "b.go",
					FromOpen: false,
					DiskHash: hashB,
					Edits: []RenameTextEdit{
						{Start: b1, End: b1 + 3, NewText: r.NewName},
					},
				},
			},
		}, nil
	})

	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	s.until("rename finished", func() bool { s.frame(); return !w.Busy() && w.inp == nil })

	// 1. Open file edited in-memory, R95 Modified()==true, disk untouched.
	if !w.cur.doc.Modified() {
		t.Fatal("open file should be Modified after rename")
	}
	wantA := strings.Replace(renameSampleA, "func Foo() int {\n\treturn Foo() + 1", "func Bar() int {\n\treturn Bar() + 1", 1)
	if got := w.cur.ed.Text(); got != wantA {
		t.Fatalf("open file text =\n%s\nwant:\n%s", got, wantA)
	}
	diskA, _ := os.ReadFile(filepath.Join(dir, "a.go"))
	if string(diskA) != renameSampleA {
		t.Fatal("open file on disk should not be modified by rename")
	}

	// 2. One undo group: single Cmd-Z reverts BOTH edits in a.go!
	s.chord('z', 0)
	s.frame()
	if got := w.cur.ed.Text(); got != renameSampleA {
		t.Fatalf("after single Cmd-Z, a.go =\n%s\nwant original:\n%s", got, renameSampleA)
	}

	// 3. Unopened file b.go updated on disk!
	diskB, _ := os.ReadFile(filepath.Join(dir, "b.go"))
	wantB := strings.Replace(renameSampleB, "Foo()", "Bar()", 1)
	if string(diskB) != wantB {
		t.Fatalf("disk b.go =\n%s\nwant:\n%s", string(diskB), wantB)
	}

	// 4. Summary reported accurately.
	if !strings.Contains(w.Message(), "renamed Foo to Bar (3 edits in 2 files)") {
		t.Fatalf("summary = %q", w.Message())
	}
}

func TestRenameRefusesBufferEditedMidFlight(t *testing.T) {
	w, _, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA}, "a.go", nil)
	started := make(chan struct{})
	release := make(chan struct{})
	hashA := sha256.Sum256([]byte(renameSampleA))
	a1 := strings.Index(renameSampleA, "Foo() int")

	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		close(started)
		<-release
		return RenameResult{
			Files: []RenameFileEdit{{
				Path:     "a.go",
				FromOpen: false,
				DiskHash: hashA,
				Edits:    []RenameTextEdit{{Start: a1, End: a1 + 3, NewText: r.NewName}},
			}},
		}, nil
	})

	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	<-started

	// Mutate the open buffer while rename is in flight!
	w.cur.ed.Replace(s.h, w.cur.doc.Buf.Snapshot().Rev(), []change.Replace{{Start: 0, End: 0, Text: "// edit\n"}}, view.ReplaceOpts{})
	before := w.cur.ed.Text()
	close(release)
	s.until("rename settled", func() bool { s.frame(); return !w.Busy() })

	if got := w.cur.ed.Text(); got != before {
		t.Fatalf("buffer was modified despite mid-flight edit:\n%s", got)
	}
	if !strings.Contains(w.Message(), "changed during rename") {
		t.Fatalf("expected refusal message, got %q", w.Message())
	}
}

func TestRenameRefusesUnopenedDiskChangedConcurrently(t *testing.T) {
	w, dir, s := newRenameWorkspace(t, map[string]string{
		"a.go": renameSampleA,
		"b.go": renameSampleB,
	}, "a.go", nil)

	staleHashB := sha256.Sum256([]byte(renameSampleB))
	b1 := strings.Index(renameSampleB, "Foo()")

	// Mutate b.go on disk before apply runs!
	concurrentB := "package p\n// external writer\nfunc Caller() int {\n\treturn Foo()\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte(concurrentB), 0o644); err != nil {
		t.Fatal(err)
	}

	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		return RenameResult{
			Files: []RenameFileEdit{{
				Path:     "b.go",
				FromOpen: false,
				DiskHash: staleHashB,
				Edits:    []RenameTextEdit{{Start: b1, End: b1 + 3, NewText: r.NewName}},
			}},
		}, nil
	})

	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	s.until("rename settled", func() bool { s.frame(); return !w.Busy() && w.inp == nil })

	// b.go must NOT be clobbered!
	gotB, _ := os.ReadFile(filepath.Join(dir, "b.go"))
	if string(gotB) != concurrentB {
		t.Fatalf("concurrent disk edit was clobbered:\n%s", string(gotB))
	}
	if !strings.Contains(w.Message(), "changed on disk") {
		t.Fatalf("expected honest changed-on-disk report, got %q", w.Message())
	}
}

func TestRenameRefusesOutsideWorkspaceAndSymlinkEscape(t *testing.T) {
	w, dir, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA}, "a.go", nil)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "evil.go")
	if err := os.WriteFile(outsideFile, []byte("package p\nfunc Foo() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "escape.go")
	if err := os.Symlink(outsideFile, linkPath); err != nil {
		t.Fatal(err)
	}

	for _, badPath := range []string{"../evil.go", outsideFile, "escape.go"} {
		t.Run(badPath, func(t *testing.T) {
			w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
				return RenameResult{
					Files: []RenameFileEdit{{
						Path:     badPath,
						FromOpen: false,
						DiskHash: sha256.Sum256([]byte("package p\nfunc Foo() {}\n")),
						Edits:    []RenameTextEdit{{Start: 15, End: 18, NewText: r.NewName}},
					}},
				}, nil
			})
			caretOn(t, w, s, "Foo() int")
			press(t, w, s.h, "F2")
			s.typ("Bar")
			s.press(port.KeyEnter, 0)
			s.until("settled", func() bool { s.frame(); return !w.Busy() })
			if !strings.Contains(w.Message(), "outside the workspace") {
				t.Fatalf("badPath=%q: msg = %q, want outside the workspace", badPath, w.Message())
			}
			got, _ := os.ReadFile(outsideFile)
			if string(got) != "package p\nfunc Foo() {}\n" {
				t.Fatalf("outside file was modified!")
			}
			if w.inp != nil {
				s.press(port.KeyEscape, 0)
				s.frame()
			}
		})
	}
}

func TestRenameEscCancelsDoubleEnterNoDoubleApplyAndHeldEnterSafe(t *testing.T) {
	w, _, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA}, "a.go", nil)
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	hashA := sha256.Sum256([]byte(renameSampleA))
	a1 := strings.Index(renameSampleA, "Foo() int")

	w.SetRename(func(ctx context.Context, r RenameRequest) (RenameResult, error) {
		calls.Add(1)
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-release:
		case <-ctx.Done():
			return RenameResult{}, ctx.Err()
		}
		return RenameResult{
			Files: []RenameFileEdit{{
				Path:     "a.go",
				FromOpen: false,
				DiskHash: hashA,
				Edits:    []RenameTextEdit{{Start: a1, End: a1 + 3, NewText: r.NewName}},
			}},
		}, nil
	})

	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	<-started

	// Double Enter during in-flight rename does NOT start a second request.
	s.press(port.KeyEnter, 0)
	s.frame()
	if calls.Load() != 1 {
		t.Fatalf("double Enter triggered %d calls, want 1", calls.Load())
	}

	// Esc cancels in-flight rename; stale response ignored; Busy() balanced.
	s.press(port.KeyEscape, 0)
	s.frame()
	close(release)
	s.until("idle", func() bool { s.frame(); return !w.Busy() })
	if w.cur.ed.Text() != renameSampleA {
		t.Fatal("cancelled rename modified buffer")
	}

	// Held Enter after rename closes box does NOT insert a newline into file.
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		return RenameResult{
			Files: []RenameFileEdit{{
				Path:     "a.go",
				FromOpen: false,
				DiskHash: hashA,
				Edits:    []RenameTextEdit{{Start: a1, End: a1 + 3, NewText: r.NewName}},
			}},
		}, nil
	})
	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Baz")
	// Key-down Enter without key-up, then repeat Enter after box closes.
	w.Event(s.h, port.KeyEvent{Key: port.KeyEnter})
	s.until("done", func() bool { s.frame(); return !w.Busy() && w.inp == nil })
	afterRename := w.cur.ed.Text()
	// Simulated held Enter repeat (no KeyUp yet):
	w.Event(s.h, port.KeyEvent{Key: port.KeyEnter})
	s.frame()
	if w.cur.ed.Text() != afterRename {
		t.Fatalf("held Enter typed into file:\ngot:\n%s\nwant:\n%s", w.cur.ed.Text(), afterRename)
	}
	// Verify error passthrough from RenameFunc too.
	w.SetRename(func(context.Context, RenameRequest) (RenameResult, error) {
		return RenameResult{}, errors.New("rename needs gopls: turn gopls on")
	})
	caretOn(t, w, s, "Baz() int")
	press(t, w, s.h, "F2")
	s.typ("Qux")
	s.press(port.KeyEnter, 0)
	s.until("err landed", func() bool { s.frame(); return !w.Busy() })
	if !strings.Contains(w.FindCount(), "turn gopls on") {
		t.Fatalf("box error = %q, want turn gopls on", w.FindCount())
	}
}
