package view

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// Front ruling 2026-11-26: every command a save's flight makes unavailable
// says so in one line, never waits and never retires the save. Of the
// document's commands only Reload is unavailable then (a second save,
// overwrite in place and the disk question's "keep mine" queue behind it;
// a tab's close waits for it and says "saving…"; Undiscard does nothing;
// Discard retires it). The person's key (file.reload) says
// "reload after the save ends"; the save goes on and lands.
func TestReloadKeyDuringASaveSaysWhy(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\n")
	st := &replaceHoldStore{reached: make(chan struct{}), release: make(chan struct{})}
	x := openFile(t, st, p)
	x.typ("x")
	x.do("file.save")
	select {
	case <-st.reached:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: the save never reached the store")
	}
	x.do("file.reload")
	if m := x.ed.Message(); m != "reload after the save ends" {
		t.Fatalf("file.reload during a save said %q", m)
	}
	if err := x.doc.TryReload(); !errors.Is(err, ErrSaveUnderWay) {
		t.Fatalf("TryReload during a save: %v", err)
	}
	close(st.release)
	x.doc.WaitSave()
	if st, why := x.doc.Status(); st != SaveSaved {
		t.Fatalf("the save after a refused reload: %v %q", st, why)
	}
	if err := x.doc.TryReload(); err != nil {
		t.Fatalf("a reload once the save ended: %v", err)
	}
}
