package view

// R39: once the editor has asked about the file, cmd-S writes the buffer to
// the path and the doc is saved; a disk change arriving between the question
// and cmd-S may re-ask, but cmd-S is never silently dropped (it saves, or
// says plainly why not, and the next cmd-S saves). Never: a save during a
// ghost question (R106) writes without the person's answer.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func hydroHookOpen(t *testing.T, path string, st *rev2h13HookStore) *Document {
	t.Helper()
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

// BIG (ghost question / R106): Question A (deleted) is shown, Reload starts
// and reads new text "theirs\n", cmd-S is queued while Reload is in flight,
// Reload succeeds (clearing Question A and loading "theirs\n"), and then the
// file is deleted again before look(afterOther). startAskedLocked compares
// SameContent(d.disk) instead of question identity, so the pre-reload askedSave
// answers the new post-reload deletion and silently recreates the file.
func TestZZHydroR39QReloadLoadedTextThenDeletedAgain(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\ntwo\n")
	local := filestore.Local{Poll: time.Hour}
	var reads atomic.Int32
	reloadRead := make(chan struct{})
	releaseLook := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(releaseLook) })

	st := &rev2h13HookStore{base: local}
	d := hydroHookOpen(t, p, st)
	r39Type(t, d, "two", "mine ")

	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if !d.DiskConflict() {
		t.Fatal("premise: expected DiskConflict for deleted")
	}

	writeAside(t, p, "theirs\n")
	st.mu.Lock()
	st.onRead = func(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
		n := reads.Add(1)
		if n == 1 {
			b, id, err := local.Read(ctx, name)
			close(reloadRead)
			return b, id, err
		}
		if n == 2 {
			<-releaseLook
		}
		return local.Read(ctx, name)
	}
	st.mu.Unlock()

	if !d.Reload() {
		t.Fatal("premise: Reload did not start")
	}
	<-reloadRead
	if !d.Save(false) {
		t.Fatal("premise: Save did not queue")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	relOnce.Do(func() { close(releaseLook) })
	d.WaitSave()

	if _, err := os.Stat(p); err == nil {
		t.Fatalf("ghost question after Reload: recreated newly deleted file with %q", readFile(t, p))
	}
}

// SMALL: Question A (non-text) is answered by cmd-S, Replace refuses with
// ErrNeedsOverwrite (hard link), write sets d.state=SaveIdle while leaving
// d.diskRead=true, and look(afterOther) breaks early leaving SaveIdle. Then
// OverwriteInPlace uses shown=d.seen instead of d.disk and re-asks Question A.
func TestZZHydroR39QQuestionAAnsweredThenOverwriteOffered(t *testing.T) {
	oldCut := settleCut
	settleCut = 0
	defer func() { settleCut = oldCut }()

	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")
	writeAside(t, p, "one\ntwo\n")
	local := filestore.Local{Poll: time.Hour}
	d := hydroHookOpen(t, p, &rev2h13HookStore{base: local})
	r39Type(t, d, "two", "mine ")

	binA := "\x7fELF\x00\x01\x02\xff\xfe\x00rest\n"
	writeAside(t, p, binA)
	if err := os.Link(p, filepath.Join(dir, "hardlink.txt")); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: MergeDisk did not start")
	}
	d.WaitSave()
	if !d.DiskConflict() {
		t.Fatal("premise: expected DiskConflict")
	}

	if !d.Save(false) {
		t.Fatal("premise: Save did not start")
	}
	d.WaitSave()
	if !d.OverwriteOffered() {
		t.Fatalf("premise: expected OverwriteOffered, status=%q", d.SaveFailure())
	}

	if !d.OverwriteInPlace() {
		t.Fatal("premise: OverwriteInPlace did not start")
	}
	d.WaitSave()
	if got := readFile(t, p); got != "one\nmine two\n" {
		st2, why := d.Status()
		t.Fatalf("OverwriteInPlace after answering Question A did not save: disk=%q state=%d reason=%q failure=%q", got, st2, why, d.SaveFailure())
	}
}

// SMALL: Save in flight hits a deleted file; write calls d.ask(id, "deleted; not saved"),
// then look(afterOther) runs lookLanded which unconditionally overwrites d.reason to "deleted".
func TestZZHydroR39QSaveHitsDeletedKeepsNotSavedReason(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\ntwo\n")
	local := filestore.Local{Poll: time.Hour}
	entered := make(chan struct{})
	release := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(release) })

	st := &rev2h13HookStore{base: local}
	st.onReplace = func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
		close(entered)
		<-release
		return local.Replace(ctx, name, expect, h, content, o)
	}
	d := hydroHookOpen(t, p, st)
	r39Type(t, d, "two", "mine ")
	if !d.Save(false) {
		t.Fatal("premise: Save did not start")
	}
	<-entered
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	relOnce.Do(func() { close(release) })
	d.WaitSave()

	st2, why := d.Status()
	if !d.DiskConflict() || !strings.HasSuffix(why, "; not saved") {
		t.Fatalf("Status after save met deleted file: state=%d reason=%q (want ending '; not saved')", st2, why)
	}
}

// SMALL: Question A shown while Busy, cmd-S queued, identical binary bytes
// rewritten (new inode/mtime -> SameContent true, SameHints false) under default
// settleCut=2s: lookLanded requires SameHints to break, sets ext.pending=true,
// merge waits settleCut, and write refuses cmd-S instead of saving.
func TestZZHydroR39QSameContentNewHintsWithDefaultSettle(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\ntwo\n")
	local := filestore.Local{Poll: time.Hour}
	st := &rev2h13HookStore{base: local}
	d := hydroHookOpen(t, p, st)
	r39Type(t, d, "two", "mine ")

	oldCut := settleCut
	settleCut = 0
	binA := "\x7fELF\x00\x01\x02\xff\xfe\x00rest\n"
	writeAside(t, p, binA)
	d.CheckDisk()

	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce, relOnce sync.Once
	defer relOnce.Do(func() { close(release) })
	st.mu.Lock()
	st.onRead = func(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
		if d.DiskConflict() && d.Busy() {
			enterOnce.Do(func() {
				close(entered)
				<-release
			})
		}
		return local.Read(ctx, name)
	}
	st.mu.Unlock()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: MergeDisk did not start")
	}
	<-entered
	settleCut = oldCut
	st.mu.Lock()
	st.onRead = nil
	st.mu.Unlock()

	if !d.Save(false) {
		t.Fatal("premise: Save did not queue")
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(binA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
	relOnce.Do(func() { close(release) })
	d.WaitSave()

	if got := readFile(t, p); got != "one\nmine two\n" {
		st2, why := d.Status()
		t.Fatalf("identical content with new inode was not saved: disk=%q state=%d reason=%q failure=%q", got, st2, why, d.SaveFailure())
	}
}
