package view

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// revsaveGoneStore is a file whose writes are refused and whose directory,
// once gone is set, can no longer be read (no permission, a share that
// answers with an I/O error).
type revsaveGoneStore struct {
	filestore.Local
	gone, noRead bool
}

var errRevsaveIO = errors.New("input/output error")

func (s *revsaveGoneStore) Replace(ctx context.Context, name string, e filestore.Expect, h filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	if s.gone {
		return filestore.Result{}, errRevsaveIO
	}
	return s.Local.Replace(ctx, name, e, h, b, o)
}

func (s *revsaveGoneStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if s.gone || s.noRead {
		return nil, filestore.Identity{}, errRevsaveIO
	}
	return s.Local.Read(ctx, name)
}

func (s *revsaveGoneStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, filestore.ErrNoWatch
}

func revsaveOpen(t *testing.T) (*Document, *Editor, *revsaveGoneStore) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("the only copy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := &revsaveGoneStore{}
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	e := NewEditor(d, port.FontSpec{Family: "Mono", Size: 14})
	t.Cleanup(func() { e.Close(); d.Close() })
	return d, e, st
}

// "or its failure said". The file was deleted under the editor, the person
// was asked, and cmd-S is the answer "mine": the buffer is the only copy.
// The save fails and the look after it cannot read. write has set the state
// to SaveIdle and the text equals what was last loaded, so Status is not
// SaveFailed, SaveFailure is "" and both close paths (bare, Loop.Close) say
// nothing: the text is gone with the process.
func TestZZRevSaveAFailedSaveOfADeletedFileIsSaid(t *testing.T) {
	d, _, st := revsaveOpen(t)
	if err := os.Remove(d.Path); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if s, _ := d.Status(); s != SaveDiskChanged {
		t.Fatalf("the rig's deletion was not seen: %v", s)
	}
	st.gone = true
	if !d.Save(false) {
		t.Fatal("the save did not start")
	}
	d.WaitSave()
	if why := d.SaveFailure(); why == "" {
		t.Error("the asked save failed, the file does not exist, and the close path has nothing to say")
	}
}

// The other way about: SaveFailure reads d.failed, which a failed reload
// sets too. Nothing was asked to be saved, and the close says "not saved".
func TestZZRevSaveAFailedReloadIsNotCalledAFailedSave(t *testing.T) {
	d, e, st := revsaveOpen(t)
	e.TextInput().ReplaceText(0, 0, "x")
	st.noRead = true
	if !d.Reload() {
		t.Fatal("the reload did not start")
	}
	d.WaitSave()
	if why := d.SaveFailure(); why != "" {
		t.Errorf("no save was asked for, and the close will say it was not saved: %q", why)
	}
}
