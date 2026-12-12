package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// neonGateStore wraps memStore so a test can hold Read in flight.
type neonGateStore struct {
	*memStore
	mu     sync.Mutex
	onRead func(ctx context.Context, name string) ([]byte, filestore.Identity, error)
}

func (g *neonGateStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	g.mu.Lock()
	fn := g.onRead
	g.mu.Unlock()
	if fn != nil {
		return fn(ctx, name)
	}
	return g.memStore.Read(ctx, name)
}

// Finding 4: under JetBrains keymap (saveAll), pressing Cmd-S while a document
// is being discarded (its discard waiting behind an in-flight merge) queues a
// Save that writes the discarded text to disk as soon as the merge ends.
func TestZZNeonCloseSaveAllWritesDiscardedText(t *testing.T) {
	mergeRead := make(chan struct{}, 1)
	releaseMerge := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(releaseMerge) })

	blockA := false
	var mu sync.Mutex
	km := PresetKeymap(PresetJetBrains)
	w, base, s := newMemWorkspace(t, map[string]string{
		"a.go": "package a\n\nfunc A() {}\n\nfunc B() {}\n",
		"b.go": "package b\n\nfunc B() {}\n",
	}, "a.go", func(cfg *Config) {
		cfg.Keys = &km
		orig := cfg.Store.(*memStore)
		cfg.Store = &neonGateStore{
			memStore: orig,
			onRead: func(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
				mu.Lock()
				blk := blockA && strings.HasSuffix(name, "/a.go")
				mu.Unlock()
				if blk {
					select {
					case mergeRead <- struct{}{}:
					default:
					}
					<-releaseMerge
				}
				return orig.Read(ctx, name)
			},
		}
	})
	s.settle()

	// Edit a.go with text that will be discarded.
	s.driver().Type("// DISCARDED\n")
	s.frame()
	if !strings.Contains(w.DocumentOf("a.go").Buf.Snapshot().Text().String(), "// DISCARDED\n") {
		t.Fatal("premise: edit not in a.go")
	}

	s.load("b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.frame()

	// Start an in-flight merge on a.go (agent edits a different line on disk).
	base.set(memRoot+"/a.go", "package a\n\nfunc A() {}\n\nfunc B() { /* agent */ }\n")
	w.DocumentOf("a.go").CheckDisk()
	mu.Lock()
	blockA = true
	mu.Unlock()
	if !w.DocumentOf("a.go").MergeDisk(view.Agent) {
		t.Fatal("premise: MergeDisk did not start")
	}
	select {
	case <-mergeRead:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: merge never entered Store.Read")
	}

	// Discard a.go while the merge is in flight (as closing a tab held by a closed review does).
	w.tabs["a.go"].holds++
	if err := w.closeTabNow(s.h, w.tabs["a.go"], true); err != nil {
		t.Fatal(err)
	}
	if !w.discarding(w.DocumentOf("a.go")) {
		t.Fatal("premise: a.go is not in w.discards")
	}

	// Person presses Cmd-S (JetBrains saveAll) while a.go's discard is waiting on the merge.
	press(t, w, s.h, "cmd-S")

	// Release the merge: the queued Save runs immediately in Document.end() and writes // DISCARDED.
	mu.Lock()
	blockA = false
	mu.Unlock()
	relOnce.Do(func() { close(releaseMerge) })
	w.DocumentOf("a.go").WaitSave()
	s.settle()

	if got := base.get(memRoot + "/a.go"); strings.Contains(got, "// DISCARDED") {
		t.Fatalf("saveAll wrote discarded text to disk: %q", got)
	}
}
