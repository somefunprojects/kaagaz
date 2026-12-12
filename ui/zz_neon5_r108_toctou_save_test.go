// Promise A (R108): the editor never writes a file other than the entry as it
// resolved when the document was opened.
package ui

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type neon5HookStore struct {
	filestore.Store
	mu        sync.Mutex
	onReplace func(name string)
	onWatch   func(name string)
}

func (h *neon5HookStore) Replace(ctx context.Context, name string, expect filestore.Expect, newHash filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	h.mu.Lock()
	fn := h.onReplace
	h.mu.Unlock()
	if fn != nil {
		fn(name)
	}
	return h.Store.Replace(ctx, name, expect, newHash, content, opt)
}

func (h *neon5HookStore) Watch(name string, cb func(filestore.Identity)) (func(), error) {
	h.mu.Lock()
	fn := h.onWatch
	h.mu.Unlock()
	if fn != nil {
		fn(name)
	}
	return h.Store.Watch(name, cb)
}

func neon5HookedWorkspace(t *testing.T, files map[string]string) (*Workspace, *neon5HookStore, *surface) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range files {
		p := filepath.Join(root, filepath.FromSlash(k))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hs := &neon5HookStore{Store: filestore.Local{Poll: 0}}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	w, err := New(Config{Root: root, Store: hs, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true}, "zz.txt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); book.Close() })
	return w, hs, newSurface(t, w)
}

// TOCTOU between entryStore.Replace's Lands(name) check and the underlying
// Store.Replace(name): entryStore validates name by string path, then forwards
// the raw path to filestore.Local.Replace without binding the open directory fd
// or expected (Dev, Ino, Name). If a symlink swap happens in that window and
// the swapped target holds matching bytes, the write lands in the wrong file.
func TestZZNeon5R108TOCTOUBetweenResolveAndReplaceWritesOtherFile(t *testing.T) {
	w, hs, s := neon5HookedWorkspace(t, map[string]string{
		"zz.txt":     "zz\n",
		"dir/a.go":   "same content\n",
		"other/a.go": "same content\n",
	})
	top := w.cfg.Root
	s.open("dir/a.go")
	tab := w.tabs["dir/a.go"]
	if tab == nil {
		t.Fatal("dir/a.go not open")
	}

	// Swap dir -> symlink to other right after entryStore's Lands check passes
	// and right before filestore.Local.Replace resolves the path.
	var once sync.Once
	hs.mu.Lock()
	hs.onReplace = func(name string) {
		if filepath.Base(name) != "a.go" {
			return
		}
		once.Do(func() {
			_ = os.Rename(filepath.Join(top, "dir"), filepath.Join(top, "dir_orig"))
			_ = os.Symlink("other", filepath.Join(top, "dir"))
		})
	}
	hs.mu.Unlock()

	w.Event(s.h, port.PasteEvent{Text: "HIJACKED\n"})
	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()

	gotOther, err := os.ReadFile(filepath.Join(top, "other", "a.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(gotOther) != "same content\n" {
		t.Fatalf("TOCTOU between resolve-at-save and Replace overwrote other/a.go: got %q, want %q", gotOther, "same content\n")
	}
	if tab.doc.SaveFailure() == "" {
		t.Fatalf("save after TOCTOU swap succeeded instead of failing")
	}
	if !tab.doc.Modified() {
		t.Fatalf("buffer did not stay unsaved after TOCTOU swap")
	}
}

// TOCTOU at open between view.OpenDocument (Store.Read) and readFile's
// w.ids.EntryOf(read): if the parent directory is swapped for a symlink after
// OpenDocument reads the original file but before EntryOf records doc.Entry,
// the document's recorded Entry is bound to the swapped target (other/a.go),
// and a subsequent Save writes into other/a.go instead of refusing.
func TestZZNeon5R108TOCTOUAtOpenBindsWrongEntryAndWritesOtherFile(t *testing.T) {
	w, hs, s := neon5HookedWorkspace(t, map[string]string{
		"zz.txt":     "zz\n",
		"dir/a.go":   "from dir\n",
		"other/a.go": "from other\n",
	})
	top := w.cfg.Root

	// Swap dir -> other during OpenDocument's Watch setup (after Store.Read
	// already read dir/a.go, before readFile calls w.ids.EntryOf).
	var once sync.Once
	hs.mu.Lock()
	hs.onWatch = func(name string) {
		if filepath.Base(name) != "a.go" {
			return
		}
		once.Do(func() {
			_ = os.Rename(filepath.Join(top, "dir"), filepath.Join(top, "dir_orig"))
			_ = os.Symlink("other", filepath.Join(top, "dir"))
		})
	}
	hs.mu.Unlock()

	s.open("dir/a.go")
	tab := w.tabs["dir/a.go"]
	if tab == nil {
		t.Fatal("dir/a.go not open")
	}
	if got := tab.doc.Buf.Snapshot().Text().String(); got != "from dir\n" {
		t.Fatalf("opened text = %q, want %q", got, "from dir\n")
	}

	w.Event(s.h, port.PasteEvent{Text: "EDITED\n"})
	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()

	gotOther, err := os.ReadFile(filepath.Join(top, "other", "a.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(gotOther) != "from other\n" {
		t.Fatalf("save wrote to other/a.go after open-time swap: got %q, want %q", gotOther, "from other\n")
	}
	if tab.doc.SaveFailure() == "" {
		t.Fatalf("save succeeded on swapped entry instead of refusing")
	}
}
