package embed

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZHydDoneSleepThenNewDifferentCaseStateDir tests Claim (3): on a
// case-insensitive filesystem (macOS APFS), Sleep followed immediately by
// New on the same StateDir spelled with different letter case must not lose
// or mix the first editor's state.
func TestZZHydDoneSleepThenNewDifferentCaseStateDir(t *testing.T) {
	parent := hydDoneTempDir(t, "hyd-done-case-")
	dir1 := filepath.Join(parent, "StateDir")
	dir2 := filepath.Join(parent, "statedir")
	if err := os.MkdirAll(dir1, 0o700); err != nil {
		t.Fatal(err)
	}
	fi1, err1 := os.Stat(dir1)
	fi2, err2 := os.Stat(dir2)
	if err1 != nil || err2 != nil || !os.SameFile(fi1, fi2) {
		t.Skip("filesystem is case-sensitive; different-case StateDir test is for case-insensitive volumes")
	}

	root := localRoot(t)
	r1 := newRig(t, Options{Root: root, StateDir: dir1})
	r1.open("a.go", Lines{From: 3, To: 5})
	r1.comment("a.go", Lines{3, 3}, "kept across sleep")
	r1.settle()
	m1 := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x71}, Title: "first"}
	if err := r1.ed.marks.Put(m1); err != nil {
		t.Fatal(err)
	}

	if err := r1.ed.Sleep(); err != nil {
		t.Fatalf("Sleep: %v", err)
	}
	// Immediately open the next Editor on the same StateDir with different case.
	r2 := newRig(t, Options{Root: root, StateDir: dir2})
	if r2.ed.state == nil {
		t.Fatalf("New with different-case StateDir right after Sleep dropped to memory-only (Note: %q)", r2.ed.State().Note)
	}
	after := r2.reopened()
	if !slices.Equal(tabPaths(after), []string{"a.go"}) {
		t.Fatalf("reopened tabs = %v, want [a.go]", tabPaths(after))
	}
	r2.state("draft kept", func(s State) bool { return s.Drafts == 1 })
	m2 := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x72}, Title: "second"}
	if err := r2.ed.marks.Put(m2); err != nil {
		t.Fatal(err)
	}
	closeOK(t, r2.ed)
	select {
	case <-r2.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("r2 Done never closed")
	}
	ms, err := reviewdoc.NewFileStore(filepath.Join(dir1, "marks.json")).Marks("s")
	if err != nil || len(ms) != 2 {
		t.Fatalf("marks after second close = %d (%v), want 2", len(ms), err)
	}
}

// TestZZHydDoneSleepThenNewSymlinkAndImmediateMark tests Claim (3) and the
// focus case: Sleep immediately followed by New (via a different symlink)
// and a mark, both on a fast disk and with a disk blocking each write 1 s.
func TestZZHydDoneSleepThenNewSymlinkAndImmediateMark(t *testing.T) {
	for _, blockWrite := range []bool{false, true} {
		name := "fast_disk"
		if blockWrite {
			name = "disk_blocks_1s"
		}
		t.Run(name, func(t *testing.T) {
			root := localRoot(t)
			realDir := hydDoneTempDir(t, "hyd-done-sym-real-")
			link1 := filepath.Join(hydDoneTempDir(t, "hyd-done-sym-1-"), "state")
			link2 := filepath.Join(hydDoneTempDir(t, "hyd-done-sym-2-"), "state")
			if err := os.Symlink(realDir, link1); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(realDir, link2); err != nil {
				t.Fatal(err)
			}
			canon, err := filepath.EvalSymlinks(realDir)
			if err != nil {
				t.Fatal(err)
			}
			marksPath := filepath.Join(canon, "marks.json")
			if blockWrite {
				h := func(p string) error {
					if filepath.Clean(p) == filepath.Clean(marksPath) {
						time.Sleep(1 * time.Second)
					}
					return nil
				}
				revStoreWriteHook.Store(&h)
				t.Cleanup(func() {
					revStoreWriteHook.Store(nil)
					reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
				})
			}

			r1 := newRig(t, Options{Root: root, StateDir: link1, CloseWait: 50 * time.Millisecond})
			r1.open("a.go", Lines{From: 2, To: 4})
			r1.comment("a.go", Lines{3, 3}, "comment 1")
			r1.settle()
			m1 := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x81}, Title: "m1"}
			if err := r1.ed.marks.Put(m1); err != nil {
				t.Fatal(err)
			}
			if err := r1.ed.Sleep(); err != nil {
				t.Fatalf("Sleep: %v", err)
			}

			r2 := newRig(t, Options{Root: root, StateDir: link2, CloseWait: 50 * time.Millisecond})
			// Wait for r2.ready before accessing r2.ed.marks directly (New may wait
			// off the host thread up to handWait when Sleep took > handNow).
			select {
			case <-r2.ed.ready:
			case <-time.After(15 * time.Second):
				t.Fatal("r2.ready never closed")
			}
			if r2.ed.state == nil {
				t.Fatalf("r2.state is nil (Note: %q)", r2.ed.State().Note)
			}
			m2 := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x82}, Title: "m2"}
			if err := r2.ed.marks.Put(m2); err != nil {
				t.Fatal(err)
			}
			after := r2.reopened()
			if !slices.Equal(tabPaths(after), []string{"a.go"}) {
				t.Fatalf("reopened tabs = %v, want [a.go]", tabPaths(after))
			}
			r2.state("draft kept", func(s State) bool { return s.Drafts == 1 })
			ms, err := r2.ed.marks.Marks("s")
			if err != nil || len(ms) != 2 {
				t.Fatalf("r2.marks = %d (%v), want 2", len(ms), err)
			}
			closeOK(t, r2.ed)
			select {
			case <-r2.ed.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("r2.Done never closed")
			}
			if err := reviewdoc.NewFileStore(marksPath).Flush(5 * time.Second); err != nil {
				t.Fatal(err)
			}
			diskMarks, err := reviewdoc.NewFileStore(marksPath).Marks("s")
			if err != nil || len(diskMarks) != 2 {
				t.Fatalf("marks on disk = %d (%v), want 2", len(diskMarks), err)
			}
		})
	}
}
