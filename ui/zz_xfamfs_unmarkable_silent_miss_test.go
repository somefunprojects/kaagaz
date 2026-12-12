package ui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

func xfamDiffFC(t *testing.T, rel, oldText, newText string) *changeset.FileChange {
	t.Helper()
	oldBytes, newBytes := []byte(oldText), []byte(newText)
	res, err := diffcore.Diff(context.Background(), bytetext.New(oldBytes), bytetext.New(newBytes), diffcore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return &changeset.FileChange{
		Status:  changeset.Modified,
		OldPath: rel,
		NewPath: rel,
		Content: changeset.Text,
		Old:     changeset.Entry{Mode: changeset.ModeFile, Data: oldBytes, Size: int64(len(oldBytes)), Sum: sha256.Sum256(oldBytes)},
		New:     changeset.Entry{Mode: changeset.ModeFile, Data: newBytes, Size: int64(len(newBytes)), Sum: sha256.Sum256(newBytes)},
		Changes: []changeset.Change{{
			Kind:    changeset.KindHunk,
			Path:    rel,
			Content: changeset.Text,
			Hunks:   res.Hunks,
		}},
	}
}

// reviewParts only counts it.Unmarkable == claim.NotExamined in its doc.Items
// loop (ui/reviewfind.go:75). Other unmarkable items whose content is unknown
// or not held — an unexamined untracked tree (KindUnexamined, non-nested), an
// unreadable file (KindUnreadable), or an over-size-bound file whose bytes are
// not held (notHeld) — have an item head in ms, no TextWindow, and a different
// non-empty it.Unmarkable string. They are neither searched nor counted in
// "N files not searched" — a silent miss of unsearched files.
func TestZZXfamFSUnmarkableFilesNotCountedSilentMiss(t *testing.T) {
	cases := []struct {
		name string
		file func() *changeset.FileChange
	}{
		{
			name: "unexamined_untracked_tree",
			file: func() *changeset.FileChange {
				return &changeset.FileChange{
					NewPath: "bigdir/",
					Status:  changeset.WorktreeOnly,
					Changes: []changeset.Change{{
						Kind:   changeset.KindUnexamined,
						Path:   "bigdir/",
						Detail: "untracked folder (500 files, over cap)",
					}},
				}
			},
		},
		{
			name: "unreadable_file",
			file: func() *changeset.FileChange {
				return &changeset.FileChange{
					NewPath: "secret.txt",
					Status:  changeset.Unreadable,
					Changes: []changeset.Change{{
						Kind:   changeset.KindUnreadable,
						Path:   "secret.txt",
						Detail: "permission denied",
					}},
				}
			},
		},
		{
			name: "content_not_held_over_size_bound",
			file: func() *changeset.FileChange {
				sum := sha256.Sum256([]byte("over-size-payload"))
				oid := hex.EncodeToString(sum[:])
				return &changeset.FileChange{
					NewPath: "huge.txt",
					Status:  changeset.Added,
					Content: changeset.Huge,
					New:     changeset.Entry{Mode: changeset.ModeFile, Size: 10 << 20, Sum: sum},
					Changes: []changeset.Change{{
						Kind:    changeset.KindAdd,
						Path:    "huge.txt",
						NewMode: changeset.ModeFile,
						Content: changeset.Huge,
						NewOID:  oid,
					}},
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(rfA1), 0o644); err != nil {
				t.Fatal(err)
			}
			cs := &changeset.ChangeSet{
				Dir:   dir,
				Base:  changeset.Rev{Spec: "HEAD", ID: "0000000000000000000000000000000000000001", Tree: "0000000000000000000000000000000000000001", Source: changeset.SourceRepository},
				Files: []*changeset.FileChange{xfamDiffFC(t, "a.go", rfA0, rfA1), tc.file()},
			}

			book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = book.Close() })
			w, err := New(Config{
				Root: dir, Base: "HEAD", Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(),
				Port: fake.New(), Strict: true,
				ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
					return cs, nil, nil
				},
			}, "main.go")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(w.Close)
			w.SetWake(func() {})
			h, c, sh := &testHost{}, &testCanvas{}, testShaper{W: 8}
			now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
			frame := func() {
				now = now.Add(16 * time.Millisecond)
				w.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 1200, Y: 900}, Scale: 1}, c, sh)
			}
			deadline := time.Now().Add(10 * time.Second)
			for w.rv.shown == nil || w.Busy() || w.rv.loading || w.codeBuilding() {
				frame()
				if time.Now().After(deadline) {
					t.Fatal("review did not build")
				}
				time.Sleep(time.Millisecond)
			}
			w.Event(h, port.FocusEvent{Focused: true})
			w.setFocus(h, paneRight)
			for range 5 {
				frame()
			}
			if len(w.rv.shown.Items) < 2 {
				t.Fatalf("premise: expected >=2 review items, got %d", len(w.rv.shown.Items))
			}

			w.Run(h, CmdFind)
			frame()
			(&Driver{W: w, H: h}).Type("nonexistent_xyz")
			frame()

			got := w.FindCount()
			if !strings.Contains(got, "1 file not searched") {
				t.Fatalf("%s: unsearched/unmarkable file was silently omitted from count: FindCount() = %q, want \"1 file not searched\"", tc.name, got)
			}
		})
	}
}
