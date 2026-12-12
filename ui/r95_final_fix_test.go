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

// Attack: SaveDocs called while an earlier Save is ALREADY in flight on a dirty
// doc; that earlier Save fails and Discard runs before SaveDocs's initial
// saveEnded returns. SaveDocs must NOT report FileSaved.
func TestR95FinalFixSaveDocsWaitingOnFailingInFlightSaveThenDiscardNeverReportsFileSaved(t *testing.T) {
	inReplace := make(chan struct{}, 1)
	releaseReplace := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(releaseReplace) })

	var orig *memStore
	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package a\n",
	}, "a.go", func(cfg *Config) {
		orig = cfg.Store.(*memStore)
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

	s.driver().Type("// unsaved edit\n")
	s.frame()
	doc := w.DocumentOf("a.go")
	if !doc.Save(false) {
		t.Fatal("premise: initial Save did not start")
	}
	<-inReplace

	// Start SaveDocs while the earlier Save is in flight.
	var res []FileResult
	done := make(chan struct{})
	go func() {
		res = w.SaveDocs(context.Background(), []*view.Document{doc})
		close(done)
	}()
	// Give SaveDocs a moment to enter saveEnded.
	time.Sleep(10 * time.Millisecond)

	// Discard while the earlier save fails.
	doc.Discard()
	relOnce.Do(func() { close(releaseReplace) })

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("SaveDocs did not return")
	}

	if len(res) != 1 || res[0].Outcome == FileSaved {
		t.Fatalf("SaveDocs reported %+v after in-flight save failed and doc was discarded", res)
	}
}
