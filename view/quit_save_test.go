package view

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// quickStore writes without syncing, when it is let.
type quickStore struct {
	filestore.Local
	gate chan struct{}
}

func (s *quickStore) Replace(_ context.Context, name string, _ filestore.Expect, _ filestore.Hash, b []byte, _ filestore.Options) (filestore.Result, error) {
	<-s.gate
	return filestore.Result{Durable: true}, os.WriteFile(name, b, 0o600)
}

func (s *quickStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, filestore.ErrNoWatch
}

// R73.1, a save already started with a second one asked for behind it: at
// no moment before the second has ended is the document idle. A close path
// that looks at such a moment (WaitSave) returns, and the process exits
// with the second save unwritten.
func TestASaveAskedBehindAnotherLeavesNoIdleMoment(t *testing.T) {
	dir := t.TempDir()
	for i := range 300 {
		path := filepath.Join(dir, "f")
		if err := os.WriteFile(path, []byte("0"), 0o600); err != nil {
			t.Fatal(err)
		}
		st := &quickStore{gate: make(chan struct{})}
		d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		e := NewEditor(d, port.FontSpec{Family: "Mono", Size: 14})
		e.TextInput().ReplaceText(0, 1, "1")
		if !d.Save(false) {
			t.Fatal("the first save did not start")
		}
		e.TextInput().ReplaceText(0, 1, "2")
		if !d.Save(false) {
			t.Fatal("the second save was not queued")
		}
		atIdle := make(chan bool, 1)
		ready := make(chan struct{})
		go func() {
			close(ready)
			for d.Busy() {
				runtime.Gosched()
			}
			atIdle <- d.Modified()
		}()
		<-ready
		close(st.gate)
		unsaved := <-atIdle
		d.WaitSave()
		e.Close()
		d.Close()
		if unsaved {
			t.Fatalf("round %d: the document was idle before the save asked behind the first had run", i)
		}
	}
}
