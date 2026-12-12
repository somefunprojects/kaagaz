package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type hydroReplaceStore struct {
	*memStore
	mu        sync.Mutex
	onReplace func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error)
}

func (s *hydroReplaceStore) Replace(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	fn := s.onReplace
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, name, expect, hash, data, opt)
	}
	return s.memStore.Replace(ctx, name, expect, hash, data, opt)
}

// Promise 3 & 5: DiscardDocs on any non-clean document drops it so Close
// succeeds. When a clean document has a Save in flight that subsequently fails,
// DiscardDocs skipped d.Discard() (checking only Unsaved() || DiskConflict) and
// returned FileDiscarded while leaving the document KeptUnsaved.
func TestZZRevH13HydroDiscardDocsCleanInFlightSaveFails(t *testing.T) {
	inReplace := make(chan struct{}, 1)
	releaseReplace := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(releaseReplace) })

	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package a\n",
	}, "a.go", func(cfg *Config) {
		orig := cfg.Store.(*memStore)
		cfg.Store = &hydroReplaceStore{
			memStore: orig,
			onReplace: func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
				if strings.HasSuffix(name, "/a.go") {
					select {
					case inReplace <- struct{}{}:
					default:
					}
					<-releaseReplace
					return filestore.Result{}, errors.New("disk full")
				}
				return orig.Replace(ctx, name, expect, hash, data, opt)
			},
		}
	})
	s.settle()

	doc := w.DocumentOf("a.go")
	if cs := doc.CloseState(); cs.Unsaved() || cs.DiskConflict {
		t.Fatalf("premise: clean doc has %+v", cs)
	}
	if !doc.Save(false) {
		t.Fatal("premise: Save(false) on clean doc did not start")
	}
	select {
	case <-inReplace:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: Save never entered Store.Replace")
	}

	var res []FileResult
	done := make(chan struct{})
	go func() {
		res = w.DiscardDocs(context.Background(), []*view.Document{doc})
		close(done)
	}()

	// Give DiscardDocs a moment to issue its discard loop before releasing Replace.
	time.Sleep(20 * time.Millisecond)
	relOnce.Do(func() { close(releaseReplace) })

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("DiscardDocs did not return")
	}

	if len(res) != 1 || res[0].Outcome != FileDiscarded {
		t.Fatalf("DiscardDocs = %+v, want FileDiscarded", res)
	}
	for _, fs := range w.CloseStates() {
		if fs.Path == "a.go" && !fs.Clean() {
			t.Fatalf("after DiscardDocs returned FileDiscarded, a.go is not Clean: %+v", fs.State)
		}
	}
}

// Promise 4: Joining an open close modal while SaveAll is in flight must not
// drop newly dirty documents by closing the modal with OutcomeSaved.
func TestZZRevH13HydroOpenCloseModalJoinWhileBusyDropsNewDoc(t *testing.T) {
	inReplace := make(chan struct{}, 1)
	releaseReplace := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(releaseReplace) })

	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package a\n",
		"b.go": "package b\n",
	}, "a.go", func(cfg *Config) {
		orig := cfg.Store.(*memStore)
		cfg.Store = &hydroReplaceStore{
			memStore: orig,
			onReplace: func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
				if strings.HasSuffix(name, "/a.go") {
					select {
					case inReplace <- struct{}{}:
					default:
					}
					<-releaseReplace
				}
				return orig.Replace(ctx, name, expect, hash, data, opt)
			},
		}
	})
	s.settle()

	s.driver().Type("// dirty a\n")
	s.frame()

	var out1, out2 []Outcome
	w.OpenCloseModal(s.h, CloseHostClose, nil, func(o Outcome) { out1 = append(out1, o) })
	w.TestAnswerCloseModal(ChooseSaveAll)

	select {
	case <-inReplace:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: SaveDocs never entered Store.Replace for a.go")
	}

	// While SaveAll is running on a.go, b.go becomes dirty and a second request joins.
	s.load("b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.frame()
	w.tabs["b.go"].ed.ReplaceText(0, 0, "// dirty b\n")
	s.frame()
	w.OpenCloseModal(s.h, CloseHostClose, nil, func(o Outcome) { out2 = append(out2, o) })

	relOnce.Do(func() { close(releaseReplace) })
	wait := time.Now().Add(5 * time.Second)
	for len(out1) == 0 && time.Now().Before(wait) {
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if len(out1) == 0 || len(out2) == 0 {
		t.Fatalf("outcomes not delivered: out1=%+v out2=%+v", out1, out2)
	}
	if !w.CloseModalOpen() && out2[0].Kind == OutcomeSaved && len(out2[0].Left) == 0 {
		t.Fatalf("modal closed with OutcomeSaved (Left empty) while joined b.go is still dirty: %+v", w.DocumentOf("b.go").CloseState())
	}
}

// Promise 4 & 5: Typing into a document while the close modal's SaveAll is in
// flight must not close the modal with OutcomeSaved and leave the new edits unsaved.
func TestZZRevH13HydroCloseModalTypingDuringSaveAllClosesModalWithDirtyFile(t *testing.T) {
	inReplace := make(chan struct{}, 1)
	releaseReplace := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(releaseReplace) })

	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package a\n",
	}, "a.go", func(cfg *Config) {
		orig := cfg.Store.(*memStore)
		cfg.Store = &hydroReplaceStore{
			memStore: orig,
			onReplace: func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
				if strings.HasSuffix(name, "/a.go") {
					select {
					case inReplace <- struct{}{}:
					default:
					}
					<-releaseReplace
				}
				return orig.Replace(ctx, name, expect, hash, data, opt)
			},
		}
	})
	s.settle()

	s.driver().Type("// first\n")
	s.frame()

	var outs []Outcome
	w.OpenCloseModal(s.h, CloseHostClose, nil, func(o Outcome) { outs = append(outs, o) })
	w.TestAnswerCloseModal(ChooseSaveAll)

	select {
	case <-inReplace:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: SaveDocs never entered Store.Replace")
	}

	// Type more edits while the save is in flight.
	w.tabs["a.go"].ed.ReplaceText(0, 0, "// second\n")
	s.frame()

	relOnce.Do(func() { close(releaseReplace) })
	wait := time.Now().Add(5 * time.Second)
	for len(outs) == 0 && time.Now().Before(wait) {
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if len(outs) == 0 {
		t.Fatal("modal outcome never delivered")
	}
	if !w.CloseModalOpen() && outs[0].Kind == OutcomeSaved && len(outs[0].Left) == 0 {
		t.Fatalf("modal closed with OutcomeSaved while a.go still has unsaved edits (%+v)", w.DocumentOf("a.go").CloseState())
	}
}
