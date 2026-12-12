package view

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// The cut of rule W (the front's ruling 2026-12-03): no answer writes over
// anything that exists at the path; it asks again. Restated from tests
// whose last step asserted that write:
//
//	TestR109QueuedSaveBeforeAwayPromptIsNotItsAnswer
//	TestR109ArmDoesNotAnswerANewerAwayQuestion
//	TestZZRWF3OwedLookUnarmsTheQuestionTheSaveJustRaised
//
// The same scenarios and every other assertion; their last cmd-S, the
// answer, now asks again and writes nothing.

func rwCutAsksAgain(t *testing.T, d *Document, p, theirs string) {
	t.Helper()
	d.Save(false) // the answer
	d.WaitSave()
	if got, _ := os.ReadFile(p); string(got) != theirs {
		t.Fatalf("the answer wrote over the file at the path: %q", got)
	}
	if !d.DiskConflict() || !d.Modified() {
		sv, why := d.Status()
		t.Fatalf("the answer did not ask again keeping the text: (%v, %q) modified=%v", sv, why, d.Modified())
	}
}

func TestRuleWCutQueuedSaveBeforeAwayPromptIsNotItsAnswer(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	if err := os.WriteFile(p, []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &rev2h13HookStore{base: filestore.Local{}}
	d := hydroHookOpen(t, p, st)
	r39Type(t, d, "", "MINE ")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("THEIRS\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	st.mu.Lock()
	st.onRead = func(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
		first := false
		once.Do(func() { first = true })
		if first {
			close(entered)
			<-release
		}
		return st.base.Read(ctx, name)
	}
	st.mu.Unlock()
	d.Save(false)
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("premise: the save never read the path (not a removed folder?)")
	}
	if d.DiskConflict() {
		t.Fatal("premise: the person is not asked yet")
	}
	d.Save(false) // queued, pressed before any prompt
	close(release)
	d.WaitSave()
	if got, _ := os.ReadFile(p); string(got) != "THEIRS\n" {
		t.Fatalf("a cmd-S pressed before the away prompt answered it: disk %q", got)
	}
	if !d.DiskConflict() || d.SaveFailure() == "" {
		t.Fatalf("want the prompt and a failure, got DiskConflict=%v SaveFailure=%q", d.DiskConflict(), d.SaveFailure())
	}
	rwCutAsksAgain(t, d, p, "THEIRS\n")
}

func TestRuleWCutArmDoesNotAnswerANewerAwayQuestion(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	if err := os.WriteFile(p, []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := hydroHookOpen(t, p, &rev2h13HookStore{base: filestore.Local{}})
	r39Type(t, d, "", "MINE ")
	moved := filepath.Join(top, "dir.old")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("THEIRS\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Save(false)
	d.WaitSave()
	if first := d.SaveFailure(); !d.DiskConflict() || first == "" {
		t.Fatalf("premise: refused save, got DiskConflict=%v SaveFailure=%q", d.DiskConflict(), first)
	}
	if err := os.RemoveAll(moved); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	d.WaitSave()
	if !d.DiskConflict() {
		t.Fatal("premise: still asked")
	}
	d.Save(false)
	d.WaitSave()
	if got, _ := os.ReadFile(p); string(got) != "THEIRS\n" {
		t.Fatalf("the arm given to an older question answered a newer one: disk %q", got)
	}
	rwCutAsksAgain(t, d, p, "THEIRS\n")
}

func TestRuleWCutOwedLookAfterALandedSaveAsksAgain(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "base\n")
	d, st := slOpen(t, p)
	r39Type(t, d, "base", "mine ")
	var once atomic.Bool
	st.mu.Lock()
	st.onReplace = func(context.Context, string, filestore.Expect, filestore.Hash, []byte, filestore.Options) (filestore.Result, error, bool) {
		if once.CompareAndSwap(false, true) {
			if err := os.Rename(dir, filepath.Join(top, "dirOld")); err != nil {
				t.Error(err)
			}
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Error(err)
			}
			writeAside(t, p, "base\n")
			d.CheckDisk() // the rename's event: gives way to the save, owed
		}
		return filestore.Result{}, nil, false
	}
	st.mu.Unlock()
	d.Save(false)
	d.WaitSave()
	_, why := d.Status()
	if !d.DiskConflict() || readFile(t, p) != "base\n" || readFile(t, filepath.Join(top, "dirOld", "a.go")) != "mine base\n" {
		t.Fatalf("premise: the save landed in the folder held and the person is asked: %q", why)
	}
	rwCutAsksAgain(t, d, p, "base\n")
}
