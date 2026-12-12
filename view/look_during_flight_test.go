package view

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// lateLookStore is a store whose watcher never fires (the test says when
// the file is looked at) and which runs after once, right after the Read
// of the look that ends a flight (a reload's or a merge's) has read the
// file: the moment between that look's read and the flight's end.
type lateLookStore struct {
	filestore.Local
	after func()
	fired atomic.Bool
}

func (s *lateLookStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return func() {}, nil
}

func (s *lateLookStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	data, id, err := s.Local.Read(ctx, name)
	if s.after != nil && inFlightsLook() && s.fired.CompareAndSwap(false, true) {
		s.after()
	}
	return data, id, err
}

// inFlightsLook reports whether the caller is the look a flight makes at
// its end (look called from inflight's run, not from CheckDisk).
func inFlightsLook() bool {
	pc := make([]uintptr, 32)
	frames := runtime.CallersFrames(pc[:runtime.Callers(2, pc)])
	look := false
	for {
		f, more := frames.Next()
		switch {
		case strings.HasSuffix(f.Function, "view.(*Document).look"):
			look = true
		case strings.Contains(f.Function, "view.(*Document).inflight"):
			return look
		case strings.Contains(f.Function, "view.(*Document).CheckDisk"):
			return false
		}
		if !more {
			return false
		}
	}
}

// The accepted gap (view/DECISIONS.md, 2026-11-28): a change on disk told
// while a flight is under way, after the flight's own look has read the
// file, is not looked at again until the next change or the next look
// (focus, open): the watcher tells each change once. The test states what
// would be promised if the gap were closed; skipped until a ruling closes it
// (an owed look across a flight's end failed independent review, 5 BIGs).
func TestGapLookDuringFlightEndIsNotSeenUntilNextLook(t *testing.T) {
	t.Skip("accepted gap: a disk change told during a flight's end is seen at the next change or look (view/DECISIONS.md, 2026-11-28)")
	p := filepath.Join(t.TempDir(), "f.txt")
	writeFile(t, p, "one\n", 0o644)
	s := &lateLookStore{}
	x := openFile(t, s, p)
	x.typ("mine ")
	writeFile(t, p, "two\n", 0o644)
	x.doc.CheckDisk() // the change is seen; the merge brings it in
	s.after = func() {
		if err := os.Remove(p); err != nil {
			t.Error(err)
		}
		x.doc.CheckDisk() // as the watcher would: a flight is under way
	}
	if !x.doc.MergeDisk(Agent) {
		t.Fatal("the merge did not start")
	}
	x.doc.WaitSave()
	x.frame()
	if !s.fired.Load() {
		t.Fatal("the flight's look never read the file")
	}
	if st := x.status(); !strings.Contains(st, "deleted") {
		t.Fatalf("status %q: the deletion told during the flight was not seen (the accepted gap)", st)
	}
}
