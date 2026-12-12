package view

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type watchPanicStore struct {
	filestore.Local
}

func (s watchPanicStore) Watch(string, func(filestore.Identity)) (func(), error) {
	panic("slfrev: store.Watch panicked")
}

// small: OpenDocument (view/document.go:224-254) marks taken=true at line 234
// before calling store.RemoveLeftovers (line 250) and store.Watch (line 251).
// If either panics, OpenDocument never returns d (so the caller cannot Close
// it) and the bound folder handle leaks in filestore.HeldDirs().
func TestZZSLFRevOpenDocumentWatchPanicLeaksBoundDir(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "base\n")

	before := filestore.HeldDirs()
	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		_, _ = OpenDocument(context.Background(), watchPanicStore{Local: filestore.Local{Poll: time.Hour}}, p, buffer.Options{})
	}()
	if !panicked {
		t.Fatal("premise: Watch did not panic")
	}
	if n := filestore.HeldDirs(); n != before {
		t.Fatalf("small: OpenDocument leaked bound folder when Watch panicked: held dirs = %d, want %d", n, before)
	}
}
