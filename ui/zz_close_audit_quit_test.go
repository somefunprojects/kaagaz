package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Close audit (R95, 2026-11-26): failing tests only.

// The person types, presses cmd-S and, while that save is still being
// written, quits (cmd-Q, the window's close button: MayClose). MayClose
// says true at once ("a save under way is waited for", R73.1) and the
// window closes (OnClose: Loop.Close, Workspace.Close). The save then
// fails (permission denied, disk full). Nothing asked the person: the
// program exits and the typed text is gone, though no one chose Discard
// (R95: no path through quit drops unsaved text without the person
// choosing Discard; the editor never closes over text no save wrote).
func TestZZCloseAuditQuitDuringSaveThatFailsLosesText(t *testing.T) {
	inReplace := make(chan struct{}, 1)
	release := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(release) })
	var orig *memStore
	quits := 0
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n"}, "a.go", func(cfg *Config) {
		orig = cfg.Store.(*memStore)
		cfg.Quit = func() { quits++ }
		cfg.Store = &hydroReplaceStore{memStore: orig, onReplace: func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
			if strings.HasSuffix(name, "/a.go") {
				select {
				case inReplace <- struct{}{}:
				default:
				}
				<-release
				return filestore.Result{}, errors.New("permission denied")
			}
			return orig.Replace(ctx, name, expect, hash, data, opt)
		}}
	})
	s.settle()
	s.driver().Type("// typed and never written\n")
	s.frame()
	doc := w.DocumentOf("a.go")
	if !doc.Modified() {
		t.Fatal("premise: a.go should be modified")
	}
	if !doc.Save(false) { // cmd-S
		t.Fatal("premise: the save did not start")
	}
	select {
	case <-inReplace:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: the save never reached the store")
	}
	if !w.MayClose() { // cmd-Q while the save is being written
		return // the close modal asks: nothing is lost
	}
	// The window closes: OnClose is Loop.Close, which closes the
	// workspace (waiting for the save). The save fails meanwhile.
	go func() {
		time.Sleep(20 * time.Millisecond)
		relOnce.Do(func() { close(release) })
	}()
	w.Close()
	disk, _, err := orig.Read(context.Background(), doc.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(disk), "typed and never written") {
		t.Fatalf("quit went ahead while a save was in flight; the save failed (%q) and the program closed: the typed text is lost without the person choosing Discard (disk holds %q)", doc.SaveFailure(), disk)
	}
}
