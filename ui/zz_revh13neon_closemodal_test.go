package ui

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type revh13Store struct {
	*memStore
	mu        sync.Mutex
	onRead    func(ctx context.Context, name string) ([]byte, filestore.Identity, error)
	onReplace func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error)
}

func (s *revh13Store) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	fn := s.onRead
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, name)
	}
	return s.memStore.Read(ctx, name)
}

func (s *revh13Store) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	fn := s.onReplace
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, name, expect, h, content, o)
	}
	return s.memStore.Replace(ctx, name, expect, h, content, o)
}

// BIG: Workspace.Dirty disagrees with CloseStates on a clean file deleted on
// disk (DiskConflict && !Unsaved). CloseStates marks it !Clean() (so Close,
// Sleep, Unsaved, and OpenCloseModal treat it as blocking close), while Dirty()
// returns empty (causing embed.Editor.State().Dirty to be false and EvDirty
// never to fire).
func TestZZRevH13NeonWorkspaceDirtyIncludesCleanDiskConflict(t *testing.T) {
	w, s := newTabs(t, "a.go")
	a := s.open("a.go")
	s.settle()
	if err := os.Remove(a.doc.Path); err != nil {
		t.Fatal(err)
	}
	a.doc.CheckDisk()
	s.settle()

	if !a.doc.CloseState().DiskConflict {
		t.Fatalf("premise: expected DiskConflict=true, got %+v", a.doc.CloseState())
	}
	var notClean []string
	for _, fs := range w.CloseStates() {
		if !fs.Clean() {
			notClean = append(notClean, fs.Path)
		}
	}
	if !slices.Contains(notClean, "a.go") {
		t.Fatalf("premise: CloseStates() should mark a.go not clean, got %v", notClean)
	}
	if dirty := w.Dirty(); !slices.Contains(dirty, "a.go") {
		t.Fatalf("Dirty() = %v, want to include a.go (CloseStates notClean=%v, CloseState=%+v)", dirty, notClean, a.doc.CloseState())
	}
}

// BIG: OpenCloseModal with docs==nil on a clean workspace (for example when a
// file finished saving or was discarded before the posted OpenCloseModal ran on
// the UI goroutine) opens an empty modal with 0 documents and never delivers an
// outcome, leaving CloseModalOpen() stuck true.
func TestZZRevH13NeonOpenCloseModalCleanWorkspaceDoesNotOpenEmptyModal(t *testing.T) {
	w, s := newTabs(t, "a.go")
	_ = s.open("a.go")
	s.settle()

	var got []Outcome
	w.OpenCloseModal(s.h, CloseHostClose, nil, func(o Outcome) {
		got = append(got, o)
	})
	if w.CloseModalOpen() {
		t.Fatalf("OpenCloseModal opened an empty modal on a clean workspace (CloseModalOpen=true, outcomes=%+v)", got)
	}
}

// BIG: When a second OpenCloseModal joins an already-open modal while ChooseSaveAll
// is running (m.busy == true) and adds a newly dirty document b.go, finishing the
// in-flight SaveDocs for a.go closes the modal and reports OutcomeSaved even
// though b.go was never saved and is still unsaved.
func TestZZRevH13NeonOpenCloseModalJoinedDocDuringBusySaveNotDropped(t *testing.T) {
	aEntered := make(chan struct{}, 1)
	releaseA := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(releaseA) })

	w, base, s := newMemWorkspace(t, map[string]string{
		"a.go": "package a\n",
		"b.go": "package b\n",
	}, "a.go", func(cfg *Config) {
		orig := cfg.Store.(*memStore)
		cfg.Store = &revh13Store{
			memStore: orig,
			onReplace: func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
				if strings.HasSuffix(name, "/a.go") {
					select {
					case aEntered <- struct{}{}:
					default:
					}
					<-releaseA
				}
				return orig.Replace(ctx, name, expect, h, content, o)
			},
		}
	})
	s.settle()

	// Dirty a.go, open b.go clean.
	s.driver().Type("// dirty a\n")
	s.frame()
	s.load("b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.frame()

	// Request 1 opens the modal for [a.go] and chooses Save all.
	var out1, out2 []Outcome
	w.OpenCloseModal(s.h, CloseHostClose, nil, func(o Outcome) { out1 = append(out1, o) })
	w.TestAnswerCloseModal(ChooseSaveAll)

	select {
	case <-aEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("a.go Replace never started")
	}

	// While a.go's SaveDocs is running (m.busy == true), b.go becomes dirty and
	// Request 2 joins the modal.
	s.driver().Type("// dirty b\n")
	s.frame()
	w.OpenCloseModal(s.h, CloseHostClose, nil, func(o Outcome) { out2 = append(out2, o) })

	// Release a.go's save and pump the UI loop.
	relOnce.Do(func() { close(releaseA) })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(out1) == 0 && len(out2) == 0 {
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}

	bUnsaved := w.DocumentOf("b.go").CloseState().Unsaved()
	bOnDisk := base.get(memRoot + "/b.go")
	if bUnsaved && !w.CloseModalOpen() {
		t.Fatalf("modal closed with OutcomeSaved (out1=%+v, out2=%+v) while joined doc b.go was never saved (bUnsaved=%v, disk=%q)", out1, out2, bUnsaved, bOnDisk)
	}
}

// BIG: DiscardDocs returns FileDiscarded even when the user typed a new edit
// while FlightDiscard was reading from disk. reloadAs rightly preserves the
// user's typing and clears d.discard (so the document is KeptUnsaved), yet
// DiscardDocs only checks Flight==FlightNone and reports FileDiscarded.
func TestZZRevH13NeonDiscardDocsTypingDuringDiscardDoesNotReportDiscarded(t *testing.T) {
	readEntered := make(chan struct{}, 1)
	releaseRead := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(releaseRead) })

	var blockRead sync.Mutex
	blocking := false

	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package a\n",
	}, "a.go", func(cfg *Config) {
		orig := cfg.Store.(*memStore)
		cfg.Store = &revh13Store{
			memStore: orig,
			onRead: func(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
				blockRead.Lock()
				b := blocking && strings.HasSuffix(name, "/a.go")
				blockRead.Unlock()
				if b {
					select {
					case readEntered <- struct{}{}:
					default:
					}
					<-releaseRead
				}
				return orig.Read(ctx, name)
			},
		}
	})
	s.settle()

	s.driver().Type("// first edit\n")
	s.frame()
	doc := w.DocumentOf("a.go")

	blockRead.Lock()
	blocking = true
	blockRead.Unlock()

	resCh := make(chan []FileResult, 1)
	go func() {
		resCh <- w.DiscardDocs(context.Background(), []*view.Document{doc})
	}()

	select {
	case <-readEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("DiscardDocs Read never started")
	}

	// User types a new edit while DiscardDocs's reload is reading from disk.
	s.driver().Type("// keep me\n")
	s.frame()

	blockRead.Lock()
	blocking = false
	blockRead.Unlock()
	relOnce.Do(func() { close(releaseRead) })

	var res []FileResult
	select {
	case res = <-resCh:
	case <-time.After(5 * time.Second):
		t.Fatal("DiscardDocs did not return")
	}

	text := doc.Buf.Snapshot().Text().String()
	if !strings.Contains(text, "// keep me\n") {
		t.Fatalf("user's new edit during DiscardDocs was lost: %q", text)
	}
	if !doc.CloseState().Unsaved() {
		t.Fatalf("premise: doc with kept typing should be Unsaved, got %+v", doc.CloseState())
	}
	if len(res) != 1 || res[0].Outcome == FileDiscarded {
		t.Fatalf("DiscardDocs reported %+v even though typing cancelled the discard and doc is still Unsaved (%+v)", res, doc.CloseState())
	}
}
