package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// revCtxBlockStore blocks Replace of name until release or ctx.Done().
func revCtxBlockStore(t *testing.T, orig *memStore, name string) (*hydroReplaceStore, chan struct{}, func()) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	t.Cleanup(open)
	st := &hydroReplaceStore{memStore: orig, onReplace: func(ctx context.Context, n string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
		if strings.HasSuffix(n, "/"+name) {
			select {
			case entered <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-ctx.Done():
				return filestore.Result{}, ctx.Err()
			}
		}
		return orig.Replace(ctx, n, expect, hash, data, opt)
	}}
	return st, entered, open
}

func revStartHeldRename(t *testing.T, openName string, extra map[string]string, ctxAware bool) (*Workspace, *memStore, *surface, func()) {
	t.Helper()
	const a = "package p\n\nfunc Foo() int {\n\treturn 1\n}\n"
	files := map[string]string{openName: a, "b.go": renameSampleB}
	for k, v := range extra {
		files[k] = v
	}
	var entered chan struct{}
	var wrote func()
	w, m, s := newMemWorkspace(t, files, openName, func(c *Config) {
		if ctxAware {
			c.Store, entered, wrote = revCtxBlockStore(t, c.Store.(*memStore), "b.go")
		} else {
			c.Store, entered, wrote = blockStore(t, c.Store.(*memStore), "b.go", false)
		}
	})
	asked, release := make(chan struct{}, 1), make(chan struct{})
	close(release)
	w.SetRename(renameOnly(map[string]string{openName: a, "b.go": renameSampleB}, asked, release))
	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	for deadline := time.Now().Add(5 * time.Second); ; {
		select {
		case <-entered:
		default:
			if time.Now().After(deadline) {
				t.Fatal("premise: the rename never wrote b.go")
			}
			s.frame()
			time.Sleep(time.Millisecond)
			continue
		}
		break
	}
	if !w.DocumentOf(openName).Modified() || len(w.gate.Holding()) == 0 {
		t.Fatalf("premise: %s modified=%v holding=%q", openName, w.DocumentOf(openName).Modified(), w.gate.Holding())
	}
	return w, m, s, wrote
}

// BIG (attack 6): Workspace.Close() called while kgz save-all or discard-all
// waits in Workspace.InputEnded cancels w.life (aborting b.go's rename write
// and releasing w.gate.Hold) without calling w.gate.CloseForGood(), and
// InputEnded never checks w.closed. InputEnded therefore wakes up and returns
// nil instead of errClosed, so Control.Files runs SaveDocs/DiscardDocs on the
// closed workspace: save-all writes a.go (renamed to Bar()) to disk while b.go
// was cancelled and still has Foo(), returning a.go: saved instead of
// wire.CodeClosed.
func TestZZRevSaveAllWaitsCloseDuringWaitReturnsClosed(t *testing.T) {
	for _, do := range []string{"save-all", "discard-all"} {
		t.Run(do, func(t *testing.T) {
			w, m, _, _ := revStartHeldRename(t, "a.go", nil, true)
			ctl := NewControl(w, wire.NewHub(nil))

			type ans struct {
				res []wire.FileResult
				err error
			}
			done := make(chan ans, 1)
			go func() {
				res, err := ctl.Files(context.Background(), wire.FilesRequest{Do: do})
				done <- ans{res, err}
			}()
			select {
			case got := <-done:
				t.Fatalf("%s answered before w.Close() while rename held the gate: res=%+v err=%v", do, got.res, got.err)
			case <-time.After(50 * time.Millisecond):
			}

			w.Close()

			var got ans
			select {
			case got = <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s hung after w.Close()", do)
			}
			var we *wire.Error
			if !errors.As(got.err, &we) || we.Code != wire.CodeClosed {
				t.Errorf("%s after w.Close() during wait: res=%+v err=%v, want wire.CodeClosed", do, got.res, got.err)
			}
			if do == "save-all" && strings.Contains(m.get(memRoot+"/a.go"), "Bar()") {
				t.Errorf("save-all wrote half-applied rename to a.go after w.Close() while b.go on disk is %q", m.get(memRoot+"/b.go"))
			}
		})
	}
}
