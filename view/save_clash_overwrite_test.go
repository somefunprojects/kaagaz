package view

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Attack rows for clash Overwrite (option B, front ruling 2026-12-04):
// "Overwrite replaces only the bytes that were at the path when you were
// asked; anything else there asks again."

type clashStore struct {
	filestore.Local
	mu          sync.Mutex
	readErr     error
	onBeforeRep func(ctx context.Context, name string)
	onAfterRep  func(res filestore.Result, err error) (filestore.Result, error)
}

func (s *clashStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	rerr := s.readErr
	s.mu.Unlock()
	if rerr != nil {
		return nil, filestore.Identity{}, rerr
	}
	return s.Local.Read(ctx, name)
}

func (s *clashStore) Replace(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	bef, aft := s.onBeforeRep, s.onAfterRep
	s.mu.Unlock()
	if bef != nil {
		bef(ctx, name)
	}
	res, err := s.Local.Replace(ctx, name, expect, hash, data, opt)
	if aft != nil {
		return aft(res, err)
	}
	return res, err
}

func clashOpenTab(t *testing.T, theirs string) (d *Document, st *clashStore, top, dir, p string) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p = filepath.Join(dir, "a.go")
	writeAside(t, p, "one\ntwo\n")
	st = &clashStore{Local: filestore.Local{Poll: time.Hour}}
	d, err = OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	r39Type(t, d, "one", "MINE ")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, theirs)
	return d, st, top, dir, p
}

// hasOverwriteLabel reports whether s mentions Overwrite outside the file path.
func hasOverwriteLabel(s, path string) bool {
	s = strings.ReplaceAll(s, path, "<path>")
	s = strings.ReplaceAll(s, filepath.Dir(path), "<dir>")
	return strings.Contains(strings.ToLower(s), "overwrite")
}

// Row 1: Merge aborted (read failed, read cancelled, or typing aborted commit):
// no Overwrite offered; cmd-S asks clashText as today; nothing written.
func TestClashOverwriteAbortedMergeOffersNoOverwrite(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"read failed", errors.New("simulated read error")},
		{"read cancelled", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, st, _, _, p := clashOpenTab(t, "ONE\ntwo\n")
			<-zzLook(d)
			d.WaitSave()
			st.mu.Lock()
			st.readErr = tc.err
			st.mu.Unlock()
			if !d.MergeDisk(Agent) {
				t.Fatal("premise: merge starts after reopen look")
			}
			d.WaitSave()
			st.mu.Lock()
			st.readErr = nil
			st.mu.Unlock()

			for i := range 2 {
				asked, why := reopenSave(d)
				if !asked || !clashAsked(why) || hasOverwriteLabel(why, p) || strings.Contains(why, "Save again") {
					t.Fatalf("cmd-S #%d after %s: asked=%v why=%q", i+1, tc.name, asked, why)
				}
				if d.ClashOverwriteOffered() {
					t.Fatalf("cmd-S #%d: ClashOverwriteOffered true after %s", i+1, tc.name)
				}
				if got := readFile(t, p); got != "ONE\ntwo\n" {
					t.Fatalf("cmd-S #%d wrote %q over file after %s", i+1, got, tc.name)
				}
			}
			ed := NewEditor(d, port.FontSpec{})
			ed.KeyName = func(cmd string) string { return cmd }
			note, _ := ed.notes()
			if hasOverwriteLabel(note, p) {
				t.Fatalf("editor notes offered overwrite after %s: %q", tc.name, note)
			}
		})
	}

	t.Run("typing aborted commit", func(t *testing.T) {
		d, _, _, p, _ := reopenTab(t, "one\nTWO\n")
		var typing atomic.Bool
		typing.Store(true)
		mergeBeforeCommit = func(hd *Document) {
			if hd == d && typing.Load() {
				r3type(d, 0, "x")
			}
		}
		t.Cleanup(func() { mergeBeforeCommit = nil })
		defer typing.Store(false)
		reopenLook(t, d, true)

		for i := range 2 {
			asked, why := reopenSave(d)
			if !asked || !clashAsked(why) || hasOverwriteLabel(why, p) || strings.Contains(why, "Save again") {
				t.Fatalf("cmd-S #%d after typing-aborted merge: asked=%v why=%q", i+1, asked, why)
			}
			if d.ClashOverwriteOffered() {
				t.Fatalf("cmd-S #%d: ClashOverwriteOffered true after typing-aborted merge", i+1)
			}
			if got := readFile(t, p); got != "one\nTWO\n" {
				t.Fatalf("cmd-S #%d wrote %q over file whose merge was aborted by typing", i+1, got)
			}
		}
	})
}

// Row 2: A path nothing read: no Overwrite offered; nothing written.
func TestClashOverwriteUnreadPathOffersNoOverwrite(t *testing.T) {
	t.Run("no look ran", func(t *testing.T) {
		const theirs = "unread file contents\n"
		d, _, _, p, _ := reopenTab(t, theirs)
		for i := range 2 {
			asked, why := reopenSave(d)
			if !asked || hasOverwriteLabel(why, p) || d.ClashOverwriteOffered() {
				t.Fatalf("cmd-S #%d on unread path: asked=%v offered=%v why=%q", i+1, asked, d.ClashOverwriteOffered(), why)
			}
			if got := readFile(t, p); got != theirs {
				t.Fatalf("cmd-S #%d wrote %q over unread file", i+1, got)
			}
		}
	})

	t.Run("reopened look without merge", func(t *testing.T) {
		const theirs = "ONE\ntwo\n"
		d, _, _, p, _ := reopenTab(t, theirs)
		<-zzLook(d)
		d.WaitSave()
		// MergeDisk not called: no merge read the file for clash.
		for i := range 2 {
			asked, why := reopenSave(d)
			if !asked || !clashAsked(why) || hasOverwriteLabel(why, p) || d.ClashOverwriteOffered() {
				t.Fatalf("cmd-S #%d before merge: asked=%v offered=%v why=%q", i+1, asked, d.ClashOverwriteOffered(), why)
			}
			if got := readFile(t, p); got != theirs {
				t.Fatalf("cmd-S #%d wrote %q before merge ran", i+1, got)
			}
		}
	})
}

// Row 3 (option B accepted case): same-bytes file renamed into place:
// Overwrite writes the buffer and keeps the swapped-in file's mode.
func TestClashOverwriteSameBytesSwapWritesAndKeepsMode(t *testing.T) {
	d, top, p, _ := reopenClash(t)
	fi0, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	ino0 := fi0.Sys().(*syscall.Stat_t).Ino

	tmp := filepath.Join(top, "swap.tmp")
	writeAside(t, tmp, "ONE\ntwo\n")
	if err := os.Chmod(tmp, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
	fi1, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi1.Sys().(*syscall.Stat_t).Ino == ino0 {
		t.Fatal("premise: rename replaced the inode")
	}

	if asked, why := reopenSave(d); asked || readFile(t, p) != "MINE one\ntwo\n" || d.Modified() {
		t.Fatalf("Overwrite over same-bytes swap: asked=%v why=%q file=%q modified=%v", asked, why, readFile(t, p), d.Modified())
	}
	fi2, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi2.Mode().Perm() != 0o640 {
		t.Fatalf("swapped-in file mode = %04o, want 0640", fi2.Mode().Perm())
	}
}

// Row 3b: a different-bytes file swapped in writes nothing and asks again.
func TestClashOverwriteDifferentBytesSwapRefusesAndAsksAgain(t *testing.T) {
	d, top, p, _ := reopenClash(t)
	const other = "OTHER FILE\n"
	tmp := filepath.Join(top, "other.tmp")
	writeAside(t, tmp, other)
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}

	asked, why := reopenSave(d)
	if !asked || readFile(t, p) != other {
		t.Fatalf("Overwrite over different-bytes swap: asked=%v why=%q file=%q", asked, why, readFile(t, p))
	}
	if d.ClashOverwriteOffered() || strings.Contains(why, "Save again") {
		t.Fatalf("refusal should disarm Overwrite and not say Save again: offered=%v why=%q", d.ClashOverwriteOffered(), why)
	}
}

// Row 4: same inode, other bytes (rewrite in place): writes nothing and asks again.
func TestClashOverwriteSameInodeOtherBytesRefusesAndAsksAgain(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	fi0, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	ino0 := fi0.Sys().(*syscall.Stat_t).Ino

	const updated = "ONE\ntwo\nthree\n"
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(updated); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	fi1, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi1.Sys().(*syscall.Stat_t).Ino != ino0 {
		t.Fatal("premise: in-place rewrite preserved inode")
	}

	asked, why := reopenSave(d)
	if !asked || readFile(t, p) != updated {
		t.Fatalf("Overwrite over in-place rewrite: asked=%v why=%q file=%q", asked, why, readFile(t, p))
	}
	if d.ClashOverwriteOffered() || strings.Contains(why, "Save again") {
		t.Fatalf("refusal should disarm Overwrite and not say Save again: offered=%v why=%q", d.ClashOverwriteOffered(), why)
	}
}

// Row 5: Happy path (clash question with exact label "Overwrite" beside
// "Reload" and "Save As", never "Save again"; Overwrite writes buffer, moves
// base & identity, clears question record, and next save is normal).
func TestClashOverwriteHappyPathAndExactLabel(t *testing.T) {
	d, _, p, rec := reopenClash(t)
	if !d.ClashOverwriteOffered() {
		t.Fatal("ClashOverwriteOffered false when clash Overwrite is armed")
	}
	if rec.q == 0 || !rec.id.Exists || !rec.id.Hashed || rec.id.Hash != sha256.Sum256([]byte("ONE\ntwo\n")) {
		t.Fatalf("recorded question identity = %+v", rec)
	}
	_, why := d.Status()
	if !strings.Contains(why, "Overwrite") || !strings.Contains(why, "Reload") || !strings.Contains(why, "Save As") || strings.Contains(why, "Save again") {
		t.Fatalf("question text violates condition (b): %q", why)
	}
	ed := NewEditor(d, port.FontSpec{})
	ed.KeyName = func(cmd string) string {
		switch cmd {
		case "file.save":
			return "cmd-S"
		case "file.reload":
			return "cmd-alt-R"
		}
		return ""
	}
	note, _ := ed.notes()
	if !strings.Contains(note, "cmd-S Overwrite") || !strings.Contains(note, "cmd-alt-R Reload") || !strings.Contains(note, "Save As") || strings.Contains(note, "Save again") {
		t.Fatalf("editor notes violate condition (b): %q", note)
	}

	// Answer Overwrite.
	if asked, why := reopenSave(d); asked || readFile(t, p) != "MINE one\ntwo\n" {
		t.Fatalf("Overwrite answer failed: asked=%v why=%q file=%q", asked, why, readFile(t, p))
	}
	b, re, qrec := reopenBase(d)
	if !b.ok || !b.entry.Same(rec.id.Entry) || re || qrec.q != 0 {
		t.Fatalf("post-Overwrite state: base=%+v reopened=%v overQ=%+v", b, re, qrec)
	}
	if d.Modified() || d.DiskConflict() || d.ClashOverwriteOffered() {
		t.Fatalf("post-Overwrite flags: modified=%v conflict=%v offered=%v", d.Modified(), d.DiskConflict(), d.ClashOverwriteOffered())
	}

	// Next save is a normal save (no prompt).
	r39Type(t, d, "MINE ", "NEXT ")
	if asked, why := reopenSave(d); asked || readFile(t, p) != "NEXT MINE one\ntwo\n" || d.Modified() {
		t.Fatalf("next save after Overwrite: asked=%v why=%q file=%q modified=%v", asked, why, readFile(t, p), d.Modified())
	}
}

// Row 6: File deleted between question and answer: nothing written (no create),
// asked again.
func TestClashOverwriteDeletedBetweenQuestionAndAnswerNoCreate(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		asked, why := reopenSave(d)
		if !asked {
			t.Fatalf("cmd-S #%d after delete: not asked (%q)", i+1, why)
		}
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cmd-S #%d created deleted file (err=%v)", i+1, err)
		}
		if d.ClashOverwriteOffered() || strings.Contains(why, "Save again") {
			t.Fatalf("cmd-S #%d after delete: offered=%v why=%q", i+1, d.ClashOverwriteOffered(), why)
		}
	}
}

// Row 7: A stale look (rule S) between question and answer does not clear or
// replace the recorded identity behind the person's back; if the question is
// restated after a real change, the identity is the newly read one.
func TestClashOverwriteStaleLookKeepsIdentityAndRestatedUsesNew(t *testing.T) {
	d, _, _, p, _ := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)

	// Start a look and hold it right after its Read, before cmd-S #1 arms Overwrite.
	st := d.Store.(*srStore)
	hook, held, release := srHoldOnce()
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) { hook() }
	st.mu.Unlock()
	staleLook := zzLook(d)
	s3fWait(t, held, "stale look read")

	// cmd-S #1 arms Overwrite (bumps lookSeq).
	asked, why := reopenSave(d)
	if !asked || !d.ClashOverwriteOffered() {
		t.Fatalf("premise: cmd-S #1 arms Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
	}
	_, _, rec1 := reopenBase(d)

	// Release the stale look: rule S must refuse it and leave rec1 intact.
	st.mu.Lock()
	st.onAfterRd = nil
	st.mu.Unlock()
	close(release)
	<-staleLook

	_, _, recAfterStale := reopenBase(d)
	if !d.ClashOverwriteOffered() || recAfterStale.q != rec1.q || recAfterStale.id.Hash != rec1.id.Hash {
		t.Fatalf("stale look altered Overwrite record: before=%+v after=%+v offered=%v", rec1, recAfterStale, d.ClashOverwriteOffered())
	}

	// Now rewrite the file on disk and let a fresh look + merge restate the clash.
	const v2 = "ONE\ntwo\nthree\n"
	writeAside(t, p, v2)
	reopenLook(t, d, false)

	// Old Overwrite arm must be disarmed; cmd-S asks with newly read v2 identity.
	if asked, why := reopenSave(d); !asked || readFile(t, p) != v2 || !d.ClashOverwriteOffered() {
		t.Fatalf("cmd-S after restate: asked=%v offered=%v why=%q file=%q", asked, d.ClashOverwriteOffered(), why, readFile(t, p))
	}
	_, _, rec2 := reopenBase(d)
	wantHash := sha256.Sum256([]byte(v2))
	if rec2.id.Hash != wantHash || rec2.q == rec1.q {
		t.Fatalf("restated identity = %+v, want hash %x and new q (old %d)", rec2, wantHash[:4], rec1.q)
	}
	// Answering Overwrite now replaces v2 with the buffer.
	if asked, why := reopenSave(d); asked || readFile(t, p) != "MINE one\ntwo\n" {
		t.Fatalf("Overwrite after restate: asked=%v why=%q file=%q", asked, why, readFile(t, p))
	}
}

// Row 8: Close, Discard and Reload while Overwrite is armed: nothing written
// afterwards.
func TestClashOverwriteCloseDiscardReloadDisarm(t *testing.T) {
	t.Run("Close", func(t *testing.T) {
		d, _, p, _ := reopenClash(t)
		d.Close()
		if _, _, rec := reopenBase(d); rec.q != 0 {
			t.Fatalf("Close left awayFile set: %+v", rec)
		}
		d.Save(false)
		d.WaitSave()
		if got := readFile(t, p); got != "ONE\ntwo\n" {
			t.Fatalf("Save after Close overwrote %s with %q", p, got)
		}
	})

	t.Run("Discard", func(t *testing.T) {
		d, _, p, _ := reopenClash(t)
		d.Discard()
		d.WaitSave()
		if _, _, rec := reopenBase(d); rec.q != 0 {
			t.Fatalf("Discard left awayFile set: %+v", rec)
		}
		if got := readFile(t, p); got != "ONE\ntwo\n" {
			t.Fatalf("Discard changed disk to %q", got)
		}
		d.Save(false)
		d.WaitSave()
		if got := readFile(t, p); got != "ONE\ntwo\n" {
			t.Fatalf("Save after Discard overwrote %s with %q", p, got)
		}
	})

	t.Run("Discard then Undiscard before reload", func(t *testing.T) {
		d, st, _, _, p := clashOpenTab(t, "ONE\ntwo\n")
		reopenLook(t, d, true)
		if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
			t.Fatalf("premise: cmd-S #1 arms Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
		}
		st.mu.Lock()
		st.readErr = errors.New("reload blocked")
		st.mu.Unlock()
		d.Discard()
		d.Undiscard()
		d.WaitSave()
		st.mu.Lock()
		st.readErr = nil
		st.mu.Unlock()
		if d.ClashOverwriteOffered() {
			t.Fatal("Discard+Undiscard kept ClashOverwriteOffered armed")
		}
		if asked, why := reopenSave(d); !asked || readFile(t, p) != "ONE\ntwo\n" {
			t.Fatalf("Save after Discard+Undiscard overwrote: asked=%v why=%q file=%q", asked, why, readFile(t, p))
		}
	})

	t.Run("Reload", func(t *testing.T) {
		d, _, p, _ := reopenClash(t)
		if !d.Reload() {
			t.Fatal("premise: Reload starts")
		}
		d.WaitSave()
		if _, _, rec := reopenBase(d); rec.q != 0 || d.ClashOverwriteOffered() {
			t.Fatalf("Reload left Overwrite armed: rec=%+v offered=%v", rec, d.ClashOverwriteOffered())
		}
		if r39Text(d) != "ONE\ntwo\n" || readFile(t, p) != "ONE\ntwo\n" {
			t.Fatalf("after Reload: buf=%q disk=%q", r39Text(d), readFile(t, p))
		}
	})

	t.Run("Reload fails", func(t *testing.T) {
		d, st, _, _, p := clashOpenTab(t, "ONE\ntwo\n")
		reopenLook(t, d, true)
		if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
			t.Fatalf("premise: cmd-S #1 arms Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
		}
		st.mu.Lock()
		st.readErr = errors.New("reload read error")
		st.mu.Unlock()
		if !d.Reload() {
			t.Fatal("premise: Reload starts")
		}
		d.WaitSave()
		st.mu.Lock()
		st.readErr = nil
		st.mu.Unlock()
		if d.ClashOverwriteOffered() {
			t.Fatal("failed Reload kept Overwrite armed")
		}
		if asked, why := reopenSave(d); !asked || readFile(t, p) != "ONE\ntwo\n" {
			t.Fatalf("Save after failed Reload overwrote: asked=%v why=%q file=%q", asked, why, readFile(t, p))
		}
	})
}

// Extra attack: ghost records (R106).
func TestClashOverwriteGhostRecords(t *testing.T) {
	t.Run("discarded overwrite landing leaves ghost", func(t *testing.T) {
		d, st, _, _, p := clashOpenTab(t, "ONE\ntwo\n")
		reopenLook(t, d, true)
		if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
			t.Fatalf("premise: cmd-S #1 arms Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
		}
		inRep := make(chan struct{})
		relRep := make(chan struct{})
		var once atomic.Bool
		st.mu.Lock()
		st.onBeforeRep = func(context.Context, string) {
			if once.CompareAndSwap(false, true) {
				close(inRep)
				<-relRep
			}
		}
		st.mu.Unlock()

		// Start Overwrite; once inside Store.Replace, Discard retires it.
		d.Save(false)
		s3fWait(t, inRep, "Overwrite inside Store.Replace")
		d.Discard()
		// (edited, flake pair) the discard's reload ends before the write is
		// let go: read after the landing (a late goroutine, under load), the
		// discarding document says the ghost itself, its one saying
		d.WaitSave()
		close(relRep)
		r39Until(t, d, "detached overwrite landed", func() bool {
			return readFile(t, p) == "MINE one\ntwo\n"
		})
		// Opening the file fresh on the same store must report GhostNote (R106 path 4).
		d2, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d2.Close)
		if n := d2.GhostNote(); n == "" {
			t.Fatal("reopening file written by discarded Overwrite gave no GhostNote")
		}
	})

	t.Run("ghost bytes in reopened folder offer no Overwrite", func(t *testing.T) {
		d, _, _, p, _ := reopenTab(t, "ONE\ntwo\n")
		<-zzLook(d)
		d.WaitSave()
		_, id, err := filestore.Local{}.Read(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		rec := &saveRec{entry: id.Entry, hash: id.Hash, left: true, outcome: SaveRetired}
		ghostAdd(d.Store, p, rec, true)
		t.Cleanup(func() { ghostForgive(d.Store, p, id.Entry, id.Hash) })

		if !d.MergeDisk(Agent) {
			t.Fatal("premise: merge starts")
		}
		d.WaitSave()
		_, why := d.Status()
		if why != ghostWhy {
			t.Fatalf("premise: ghost asked, got %q", why)
		}
		for i := range 2 {
			asked, why := reopenSave(d)
			if !asked || hasOverwriteLabel(why, p) || d.ClashOverwriteOffered() {
				t.Fatalf("cmd-S #%d over ghost in reopened folder: asked=%v offered=%v why=%q", i+1, asked, d.ClashOverwriteOffered(), why)
			}
			if got := readFile(t, p); got != "ONE\ntwo\n" {
				t.Fatalf("cmd-S #%d wrote %q over ghost in reopened folder", i+1, got)
			}
		}
	})
}

// noExclNoLinkStore wraps filestore.Local, forwarding NoLinkReader (so reopen
// works) while intentionally NOT implementing ExclusiveCreator (like a host
// store that cannot create exclusively).
type noExclNoLinkStore struct{ l filestore.Local }

func (s noExclNoLinkStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	return s.l.Read(ctx, name)
}
func (s noExclNoLinkStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	return s.l.Stat(ctx, name)
}
func (s noExclNoLinkStore) Replace(ctx context.Context, name string, expect filestore.Expect, newHash filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	return s.l.Replace(ctx, name, expect, newHash, content, opt)
}
func (s noExclNoLinkStore) RemoveLeftovers(ctx context.Context, name string) error {
	return s.l.RemoveLeftovers(ctx, name)
}
func (s noExclNoLinkStore) Watch(name string, fn func(filestore.Identity)) (func(), error) {
	return s.l.Watch(name, fn)
}
func (s noExclNoLinkStore) ReadsWithoutLinks() bool { return true }

// Extra attack: host-store path (a store that cannot create exclusively).
func TestClashOverwriteHostStore(t *testing.T) {
	t.Run("pure host store without NoLinks or ExclusiveCreator", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "a.go")
		st := &rwMemStore{files: map[string][]byte{}}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		r39Type(t, d, "", "mine\n")
		st.mu.Lock()
		st.files[p] = []byte("theirs\n")
		st.mu.Unlock()
		for i := range 2 {
			asked, why := reopenSave(d)
			if !asked || hasOverwriteLabel(why, p) || d.ClashOverwriteOffered() {
				t.Fatalf("cmd-S #%d on host store: asked=%v offered=%v why=%q", i+1, asked, d.ClashOverwriteOffered(), why)
			}
			st.mu.Lock()
			got := string(st.files[p])
			st.mu.Unlock()
			if got != "theirs\n" {
				t.Fatalf("cmd-S #%d overwrote host store file with %q", i+1, got)
			}
		}
	})

	t.Run("store without ExclusiveCreator runs Overwrite via Entry+Hash and refuses when deleted", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(top, "dir")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "a.go")
		writeAside(t, p, "one\ntwo\n")
		st := noExclNoLinkStore{l: filestore.Local{Poll: time.Hour}}
		if filestore.CreatesExclusively(st) {
			t.Fatal("premise: store does not create exclusively")
		}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		r39Type(t, d, "one", "MINE ")
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeAside(t, p, "ONE\ntwo\n")
		reopenLook(t, d, true)
		if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
			t.Fatalf("cmd-S #1: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
		}
		if asked, why := reopenSave(d); asked || readFile(t, p) != "MINE one\ntwo\n" {
			t.Fatalf("cmd-S #2 (Overwrite): asked=%v why=%q file=%q", asked, why, readFile(t, p))
		}
	})
}

// Extra attack: a link at the name (or replacing the folder) never writes through the link.
func TestClashOverwriteLinkAtNameAndFolder(t *testing.T) {
	t.Run("link at name when folder returns", func(t *testing.T) {
		d, top, _, p, _ := reopenTab(t, "ONE\ntwo\n")
		other := filepath.Join(top, "victim.go")
		writeAside(t, other, "ONE\ntwo\n")
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, p); err != nil {
			t.Fatal(err)
		}
		reopenLook(t, d, false)
		for i := range 2 {
			asked, why := reopenSave(d)
			if !asked || hasOverwriteLabel(why, p) || d.ClashOverwriteOffered() {
				t.Fatalf("cmd-S #%d with symlink at name: asked=%v offered=%v why=%q", i+1, asked, d.ClashOverwriteOffered(), why)
			}
			if got := readFile(t, other); got != "ONE\ntwo\n" {
				t.Fatalf("cmd-S #%d wrote %q through symlink to %s", i+1, got, other)
			}
		}
	})

	t.Run("link at name put in after clash armed (same bytes at target)", func(t *testing.T) {
		d, top, p, _ := reopenClash(t)
		other := filepath.Join(top, "victim.go")
		writeAside(t, other, "ONE\ntwo\n")
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, p); err != nil {
			t.Fatal(err)
		}

		asked, why := reopenSave(d)
		if !asked || readFile(t, other) != "ONE\ntwo\n" {
			t.Fatalf("Overwrite wrote through symlink put in after question: asked=%v why=%q victim=%q", asked, why, readFile(t, other))
		}
		if fi, err := os.Lstat(p); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("symlink at %s was replaced: %v %v", p, fi, err)
		}
	})

	t.Run("folder replaced by symlink to moved folder after clash armed", func(t *testing.T) {
		d, top, p, _ := reopenClash(t)
		dir := filepath.Dir(p)
		moved := filepath.Join(top, "dir_moved")
		if err := os.Rename(dir, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, dir); err != nil {
			t.Fatal(err)
		}

		asked, why := reopenSave(d)
		if !asked || readFile(t, filepath.Join(moved, "a.go")) != "ONE\ntwo\n" {
			t.Fatalf("Overwrite wrote through folder symlink put in after question: asked=%v why=%q moved=%q", asked, why, readFile(t, filepath.Join(moved, "a.go")))
		}
	})
}

// Review fix #2: when Overwrite is refused with ErrNeedsOverwrite (hard link),
// it says plainly the file cannot be replaced (Reload / Save As), never offers
// overwrite-in-place, and a second press writes nothing.
func TestClashOverwriteHardLinkRefusalSecondPressWritesNothing(t *testing.T) {
	d, top, p, _ := reopenClash(t)
	other := filepath.Join(top, "link.go")
	if err := os.Link(p, other); err != nil {
		t.Skip("no hard links here:", err)
	}
	asked, why := reopenSave(d)
	if !asked || d.OverwriteOffered() || d.ClashOverwriteOffered() {
		t.Fatalf("hard-link refusal: asked=%v inPlace=%v clashOver=%v why=%q", asked, d.OverwriteOffered(), d.ClashOverwriteOffered(), why)
	}
	if !strings.Contains(why, "cannot be replaced") || !strings.Contains(why, "Reload") || !strings.Contains(why, "Save As") || hasOverwriteLabel(why, p) {
		t.Fatalf("hard-link refusal text: %q", why)
	}
	if readFile(t, p) != "ONE\ntwo\n" || readFile(t, other) != "ONE\ntwo\n" {
		t.Fatalf("hard-link refusal wrote: %q / %q", readFile(t, p), readFile(t, other))
	}
	// A second press writes nothing and keeps edits.
	asked2, why2 := reopenSave(d)
	if !asked2 || d.OverwriteOffered() || readFile(t, p) != "ONE\ntwo\n" || readFile(t, other) != "ONE\ntwo\n" || r39Text(d) != "MINE one\ntwo\n" {
		t.Fatalf("second press after hard-link refusal: asked=%v inPlace=%v why=%q files=%q/%q buf=%q", asked2, d.OverwriteOffered(), why2, readFile(t, p), readFile(t, other), r39Text(d))
	}
}

// Review fix #3: when an Overwrite's outcome is unknown (ErrUnknownOutcome)
// and a later look finds it landed, reopened, away, awayArmed and awayFile are
// cleared as on an ordinary landing, so a later clashing edit merges normally
// and is not asked as "came back in a new folder".
func TestClashOverwriteUnknownOutcomeLandedClearsReopen(t *testing.T) {
	d, st, _, _, p := clashOpenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)
	if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
		t.Fatalf("premise: cmd-S #1 arms Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
	}
	// Let Replace write the bytes, then report ErrUnknownOutcome so the
	// post-write look lands it via lookLanded's d.landed(id.Hash) branch.
	var once atomic.Bool
	st.mu.Lock()
	st.onAfterRep = func(res filestore.Result, err error) (filestore.Result, error) {
		if err == nil && once.CompareAndSwap(false, true) {
			return filestore.Result{}, filestore.ErrUnknownOutcome
		}
		return res, err
	}
	st.mu.Unlock()

	if asked, why := reopenSave(d); asked || readFile(t, p) != "MINE one\ntwo\n" || d.Modified() {
		t.Fatalf("Overwrite with unknown outcome then look: asked=%v why=%q file=%q modified=%v", asked, why, readFile(t, p), d.Modified())
	}
	d.mu.Lock()
	re, away, armed, qrec, base := d.reopened, d.away, d.awayArmed, d.awayFile, d.base
	d.mu.Unlock()
	if re || away != filestore.Same || armed != 0 || qrec.q != 0 || !base.ok {
		t.Fatalf("after unknown-outcome Overwrite landed: reopened=%v away=%v armed=%d overQ=%+v base=%+v", re, away, armed, qrec, base)
	}

	// Now make a clashing edit on line 1 (both buffer and disk): must merge
	// as an ordinary tab (not "came back in a new folder") and save plainly.
	r39Type(t, d, "MINE", "LOCAL ")
	writeAside(t, p, "AGENT one\ntwo\n")
	reopenLook(t, d, false)
	if _, why := d.Status(); clashAsked(why) {
		t.Fatalf("clashing edit after unknown-outcome Overwrite asked reopen clash: %q", why)
	}
	if asked, why := reopenSave(d); asked || readFile(t, p) != "LOCAL MINE one\ntwo\n" || d.Modified() {
		t.Fatalf("save after ordinary clashing edit: asked=%v why=%q file=%q modified=%v", asked, why, readFile(t, p), d.Modified())
	}
}
