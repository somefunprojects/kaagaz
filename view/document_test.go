package view

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func openFile(t *testing.T, store filestore.Store, path string) *harness {
	t.Helper()
	return newHarnessDoc(t, func(o buffer.Options) *Document {
		d, err := OpenDocument(context.Background(), store, path, o)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	})
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (x *harness) save(force bool) (SaveState, string) {
	if force {
		x.do("file.saveOverwrite")
	} else {
		x.do("file.save")
	}
	x.doc.WaitSave()
	return x.doc.Status()
}

func (x *harness) status() string {
	s, _ := x.ed.StatusText()
	return s
}

func TestSavePreservesBytesModeAndLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")
	writeFile(t, p, "a\r\nb", 0o600) // CRLF, no final newline
	x := openFile(t, filestore.Local{}, p)
	x.typ("X")
	if !x.doc.Modified() {
		t.Error("not modified after typing")
	}
	if st, why := x.save(false); st != SaveSaved {
		t.Fatalf("state %d %q", st, why)
	}
	if got := readFile(t, p); got != "Xa\r\nb" {
		t.Errorf("file %q", got)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Errorf("%d files in the directory after saving", len(es))
	}
	if x.doc.Modified() || !strings.Contains(x.status(), "saved") || strings.Contains(x.status(), "modified") {
		t.Errorf("status %q", x.status())
	}
	// a second save of a further edit: our own write is not "changed on disk"
	x.typ("Y")
	if st, why := x.save(false); st != SaveSaved {
		t.Fatalf("second save: state %d %q", st, why)
	}
	if got := readFile(t, p); got != "XYa\r\nb" {
		t.Errorf("file %q", got)
	}
}

func TestUndoBackToSavedTextClearsModified(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeFile(t, p, "abc\n", 0o644)
	x := openFile(t, filestore.Local{}, p)
	x.typ("X")
	x.do("edit.undo")
	if x.doc.Modified() {
		t.Error("modified after undoing the only edit")
	}
	x.do("edit.redo")
	if !x.doc.Modified() {
		t.Error("not modified after redo")
	}
}

func TestNewFileIsCreatedBySave(t *testing.T) {
	p := filepath.Join(t.TempDir(), "new.go")
	x := openFile(t, filestore.Local{}, p)
	x.typ("package x")
	if st, why := x.save(false); st != SaveSaved {
		t.Fatalf("state %d %q", st, why)
	}
	if got := readFile(t, p); got != "package x" { // no final newline was typed, none is added
		t.Errorf("file %q", got)
	}
}

func TestSaveThroughSymlinkKeepsTheLink(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "real.txt"), filepath.Join(dir, "link.txt")
	writeFile(t, real, "x\n", 0o644)
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	x := openFile(t, filestore.Local{}, link)
	x.typ("y")
	if st, why := x.save(false); st != SaveSaved {
		t.Fatalf("state %d %q", st, why)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the symbolic link was replaced by a file")
	}
	if got := readFile(t, real); got != "yx\n" {
		t.Errorf("target %q", got)
	}
}

func TestInvalidUTF8OpensReadOnly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bin.txt")
	raw := "ok\xff\xfe line\nnext\n"
	writeFile(t, p, raw, 0o644)
	x := openFile(t, filestore.Local{}, p)
	before := x.text()
	if !strings.Contains(before, "�") {
		t.Errorf("text %q does not show the bad bytes", before)
	}
	x.typ("X")
	x.do("delete.charLeft")
	x.do("edit.newline")
	x.host.clip = "paste"
	x.do("clipboard.paste")
	x.do("agent.simulateEdit")
	x.wantText(before)
	if s, warn := x.ed.StatusText(); !warn || !strings.Contains(s, "read-only: not valid UTF-8") {
		t.Errorf("status %q warn %v", s, warn)
	}
	if st, _ := x.save(false); st != SaveFailed {
		t.Errorf("save state %d", st)
	}
	if got := readFile(t, p); got != raw {
		t.Errorf("file changed: %q", got)
	}
	x.do("cursor.lineDown") // moving and selecting still work
	x.doN("select.charRight", 2)
	x.wantSel("14>16")
	x.frame()
}

// gateStore is a store on a slow medium: Replace blocks until released.
type gateStore struct {
	filestore.Local
	mu      sync.Mutex
	gate    chan struct{}
	fail    error
	watchFn func(filestore.Identity)
}

func (g *gateStore) Replace(ctx context.Context, name string, expect filestore.Expect, new filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	<-g.gate
	if g.fail != nil {
		return filestore.Result{}, g.fail
	}
	return g.Local.Replace(ctx, name, expect, new, data, opt)
}

func (g *gateStore) Watch(name string, fn func(filestore.Identity)) (func(), error) {
	g.mu.Lock()
	g.watchFn = fn
	g.mu.Unlock()
	return func() {}, nil
}

func TestSaveNeverBlocksTyping(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeFile(t, p, "text\n", 0o644)
	g := &gateStore{gate: make(chan struct{})}
	x := openFile(t, g, p)
	woke := make(chan struct{}, 4)
	x.ed.SetWake(func() { woke <- struct{}{} })
	x.typ("a")
	x.do("file.save") // returns at once; the write is stuck on the medium
	if !strings.Contains(x.status(), "saving…") {
		t.Errorf("status %q", x.status())
	}
	x.typ("b") // typing goes on
	// Changed (save-fix11): a cmd-S during a save's write is queued and
	// started when that save ends (it was refused before), so the second
	// save writes "abtext".
	x.do("file.save")
	x.frame()
	x.wantText("abtext\n")
	if got := readFile(t, p); got != "text\n" {
		t.Errorf("file written early: %q", got)
	}
	close(g.gate)
	x.doc.WaitSave()
	select {
	case <-woke:
	case <-time.After(5 * time.Second):
		t.Fatal("the view was not woken when the save finished")
	}
	if got := readFile(t, p); got != "abtext\n" { // the queued save, with the text of its own moment
		t.Errorf("file %q", got)
	}
	if s := x.status(); strings.Contains(s, "● modified") || !strings.Contains(s, "saved") {
		t.Errorf("status %q: the queued save did not save the edit made during the first", s)
	}
}

func TestSaveFailureIsShown(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeFile(t, p, "text\n", 0o644)
	g := &gateStore{gate: make(chan struct{}), fail: errors.New("disk full")}
	close(g.gate)
	x := openFile(t, g, p)
	x.typ("a")
	if st, why := x.save(false); st != SaveFailed || why != "disk full" {
		t.Errorf("state %d %q", st, why)
	}
	if s, warn := x.ed.StatusText(); !warn || !strings.Contains(s, "SAVE FAILED: disk full") || !strings.Contains(s, "modified") {
		t.Errorf("status %q", s)
	}
}

func TestScratchDocumentCannotSave(t *testing.T) {
	x := newHarness(t, "x")
	if st, why := x.save(false); st != SaveFailed || why != "no file name" {
		t.Errorf("state %d %q", st, why)
	}
}
