package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// The folded-items cache (foldfile.go computeChangedFolded) hashes a tab's
// text in tabLoaded from one snapshot (A), then save() records the tab's
// rev, OnDisk and Modified from a second snapshot (B). A disk change merged
// into a clean tab between the two (on the document's merge flight) is
// recorded as if it had been hashed: the next changedFolded is a cache hit
// for B and answers "unchanged" for text nobody hashed, and the mark key
// on the folded file's head ticks items whose text changed (a false tick).
//
// The window is pinned with no sleeps and no production seam: the test
// holds the mutex of another open tab's Document (Sample, a file with no
// items, so the first loop never touches it). save() blocks on its OnDisk
// after a/a.go's tabLoaded has hashed A; the disk change is merged into
// a/a.go meanwhile; then the lock is let go. save() walks w.tabs in map
// order, so an attempt hits the window only when Sample comes before
// a/a.go there; the test sees which from the order of cv.changed.tabs and
// tries again on a miss (a fair coin each time).
//
// The production seam that would make this a single run: a hook in
// tabLoaded right after `snap := t.doc.Buf.Snapshot()` (ui/foldfile.go:513),
// or between the first loop and save() in computeChangedFolded
// (ui/foldfile.go:463/468).
func TestZZFoldCacheNoFalseTickAfterMergeInWindow(t *testing.T) {
	l, s := fcSurface(t, 6)
	defer l.Close()
	w := l.W
	root := w.cfg.Root
	fcTabsCaughtUp(t, l, s, 6)
	s.until("a/a.go's excerpt live", func() bool { return w.CodeGoTo(s.h, "return 222") == nil })
	s.frame()
	w.Run(s.h, CmdFoldFile)
	s.frame()
	if !w.fileFoldedNow("a/a.go") {
		t.Fatal("premise: a/a.go not folded")
	}
	if _, ok := w.aimedFile(); !ok {
		t.Fatal("premise: the caret is not on the folded head")
	}
	at := w.tabs["a/a.go"]
	blk := w.tabs[Sample]
	if at == nil || at.doc == nil || blk == nil || blk.doc == nil {
		t.Fatalf("premise: tabs a/a.go=%v %s=%v", at != nil, Sample, blk != nil)
	}
	if at.doc.Modified() {
		t.Fatal("premise: a/a.go's tab is not clean")
	}
	if len(w.changedFolded()) != 0 {
		t.Fatalf("premise: a clean folded file counts changed: %v", w.changedFolded())
	}
	var aIDs []reviewdoc.ContentID
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "a/a.go" {
			aIDs = append(aIDs, it.Content)
			if it.State == reviewdoc.Reviewed {
				t.Fatal("premise: an a/a.go item is already ticked")
			}
		}
	}
	if len(aIDs) == 0 {
		t.Fatal("premise: no a/a.go items")
	}

	loadText := at.doc.Buf.Snapshot().Text().String()
	aPath := filepath.Join(root, "a", "a.go")
	disk, err := os.ReadFile(aPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(disk, []byte(loadText)) {
		t.Fatal("premise: a/a.go's tab is not the disk's text")
	}
	changed := strings.Replace(loadText, "return 222", "return 333", 1)

	mu := docMutex(t, blk.doc)
	// mergeTo writes text to a/a.go and waits (no frame: no pollTab, no
	// reload) until the clean tab took it in through the document's merge.
	mergeTo := func(text string) {
		t.Helper()
		if err := os.WriteFile(aPath, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(20 * time.Second); ; {
			if at.doc.Buf.Snapshot().Text().String() == text && !at.doc.Modified() {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("a/a.go's tab never took in the write (modified %v)", at.doc.Modified())
			}
			at.doc.CheckDisk()
			at.doc.MergeDisk(view.Agent)
			time.Sleep(5 * time.Millisecond) // waiting for a condition, not ordering
		}
	}

	hit := false
	for attempt := 0; attempt < 24 && !hit; attempt++ {
		if attempt > 0 {
			mergeTo(loadText) // back to the load's text for the next try
		}
		revA := at.doc.Buf.Snapshot().Rev()
		w.rv.code.changed.snap = nil // a fresh computation (as after any rev move)
		mu.Lock()
		done := make(chan struct{})
		go func() {
			defer close(done)
			w.changedFolded()
		}()
		waitBlockedInSave(t, done)
		mergeTo(changed) // the window: after tabLoaded hashed A, before save() records a/a.go
		mu.Unlock()
		<-done
		ai, bi := -1, -1
		for i, e := range w.rv.code.changed.tabs {
			switch e.name {
			case "a/a.go":
				ai = i
			case Sample:
				bi = i
			}
		}
		revB := at.doc.Buf.Snapshot().Rev()
		if bi >= 0 && ai > bi && revB != revA && w.rv.code.changed.tabs[ai].rev == revB {
			hit = true
		}
	}
	if !hit {
		t.Skip("premise: save() walked a/a.go before the blocker in every attempt")
	}
	if at.doc.Modified() || at.doc.Buf.Snapshot().Text().String() != changed {
		t.Fatal("premise: a/a.go is not the clean, merged change")
	}

	// The cache must not answer "unchanged" for text it did not hash.
	got := w.changedFolded()
	var missing []reviewdoc.ContentID
	for _, id := range aIDs {
		if !got[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		t.Errorf("changedFolded after a merge into folded a/a.go's clean tab (text now %q, not the load's) leaves %d of %d items unchanged: the cache recorded rev B but hashed A",
			"return 333", len(missing), len(aIDs))
	}

	// The tick path: the mark key on the folded file's head.
	w.Run(s.h, CmdMarkReviewed)
	var ticked int
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "a/a.go" && it.State == reviewdoc.Reviewed {
			ticked++
		}
	}
	if ticked > 0 {
		t.Errorf("FALSE TICK: the mark key on folded a/a.go's head ticked %d items whose text changed on disk (%q) and was never shown (%q)",
			ticked, "return 333", w.Message())
	}
}

// docMutex is d.mu, reached by reflection (the test holds it to pin the
// order; no exported way to hold it exists).
func docMutex(t *testing.T, d *view.Document) *sync.Mutex {
	t.Helper()
	f := reflect.ValueOf(d).Elem().FieldByName("mu")
	if !f.IsValid() || f.Type() != reflect.TypeOf(sync.Mutex{}) {
		t.Fatal("premise: view.Document has no mu sync.Mutex")
	}
	return (*sync.Mutex)(unsafe.Pointer(f.UnsafeAddr()))
}

// waitBlockedInSave waits until the goroutine running computeChangedFolded
// is parked on a Document's lock inside save() (OnDisk), past every
// tabLoaded of the first loop.
func waitBlockedInSave(t *testing.T, done chan struct{}) {
	t.Helper()
	buf := make([]byte, 1<<22)
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		select {
		case <-done:
			t.Fatal("premise: changedFolded finished without taking the blocker's lock")
		default:
		}
		n := runtime.Stack(buf, true)
		for _, g := range strings.Split(string(buf[:n]), "\n\n") {
			if strings.Contains(g, "computeChangedFolded") && (strings.Contains(g, "(*Document).OnDisk") || strings.Contains(g, "(*Document).Stamp")) &&
				strings.Contains(g, "sync.(*Mutex)") && !strings.Contains(g, "tabLoaded") {
				return
			}
		}
		runtime.Gosched()
	}
	t.Fatal("premise: changedFolded never blocked in save()")
}
