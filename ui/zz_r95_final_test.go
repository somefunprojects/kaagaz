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

// Final adversarial R95 review (e72cc4e6): failing tests only.

// BIG 2 (Never #2 — Wrong bytes saved / false FileSaved):
// When SaveDocs attempts to save a dirty file and Store.Replace fails (e.g.
// disk full), if a Discard (e.g. dt discard-all / DiscardAll) runs before the
// save ends, Document.end chains FlightDiscard which reloads the OLD disk text
// as a newer revision (loaded > rev), advancing Document.savedRev past rev and
// clearing d.saveFailed. saveDoc then checks d.SavedRev() >= rev and returns
// FileSaved even though the save failed and the on-disk bytes are still the
// old pre-edit bytes.
func TestZZR95FinalSaveDocsNeverReportsFileSavedWhenSaveFailsAndDiscards(t *testing.T) {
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
	if !doc.Modified() {
		t.Fatal("premise: a.go should be modified")
	}

	var res []FileResult
	done := make(chan struct{})
	go func() {
		res = w.SaveDocs(context.Background(), []*view.Document{doc})
		close(done)
	}()

	select {
	case <-inReplace:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: SaveDocs never entered Store.Replace")
	}

	// Concurrent discard (e.g. dt discard-all or DiscardAll) while save is failing.
	doc.Discard()
	relOnce.Do(func() { close(releaseReplace) })

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("SaveDocs did not return")
	}

	disk, _, err := orig.Read(context.Background(), doc.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(disk), "// unsaved edit\n") {
		t.Fatalf("premise: failed save unexpectedly wrote to disk: %q", string(disk))
	}
	if len(res) == 1 && res[0].Outcome == FileSaved {
		t.Fatalf("SaveDocs reported FileSaved (%+v) even though Store.Replace failed and on-disk bytes are still %q", res[0], string(disk))
	}
}
