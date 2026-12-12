package view_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// rev3f5NoNoLinkStore is a filestore.Store that follows symlinks (like a host
// store using os.ReadFile/os.Stat or remoteStore) and does NOT implement
// filestore.NoLinkReader.
type rev3f5NoNoLinkStore struct{}

func (rev3f5NoNoLinkStore) Read(_ context.Context, name string) ([]byte, filestore.Identity, error) {
	data, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, filestore.Identity{}, nil
	}
	if err != nil {
		return nil, filestore.Identity{}, err
	}
	st, err := os.Stat(name)
	if err != nil {
		return nil, filestore.Identity{}, err
	}
	return data, filestore.Identity{
		Exists: true,
		Kind:   filestore.Regular,
		Size:   st.Size(),
		Hash:   sha256.Sum256(data),
		Hashed: true,
	}, nil
}

func (rev3f5NoNoLinkStore) Stat(_ context.Context, name string) (filestore.Identity, error) {
	st, err := os.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return filestore.Identity{}, nil
	}
	if err != nil {
		return filestore.Identity{}, err
	}
	return filestore.Identity{
		Exists: true,
		Kind:   filestore.Regular,
		Size:   st.Size(),
	}, nil
}

func (rev3f5NoNoLinkStore) Replace(_ context.Context, _ string, _ filestore.Expect, _ filestore.Hash, _ []byte, _ filestore.Options) (filestore.Result, error) {
	return filestore.Result{}, errors.ErrUnsupported
}

func (rev3f5NoNoLinkStore) RemoveLeftovers(_ context.Context, _ string) error { return nil }

func (rev3f5NoNoLinkStore) Watch(_ string, _ func(filestore.Identity)) (func(), error) {
	return nil, errors.ErrUnsupported
}

// TestZZRev3F5GoneNonNoLinkStoreDanglingSymlink proves that view/document.go
// lookOnce calls d.Store.Read(filestore.NoLinks(...), d.Path) without checking
// filestore.ReadsWithoutLinks(d.Store). On a store that does not implement
// filestore.NoLinkReader (which ignores NoLinks), a dangling symlink reads as
// absent on both reads, so goneSure becomes true and Gone(rev) returns true
// permanently (does not self-correct on subsequent looks).
func TestZZRev3F5GoneNonNoLinkStoreDanglingSymlink(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "d.txt")
	if err := os.WriteFile(p, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var st filestore.Store = rev3f5NoNoLinkStore{}
	if filestore.ReadsWithoutLinks(st) {
		t.Fatal("premise: rev3f5NoNoLinkStore must not implement NoLinkReader")
	}
	d, err := view.OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing_target.txt", p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	d.CheckDisk() // second look: does not self-correct
	rev := d.Buf.Snapshot().Rev()
	if d.Gone(rev) {
		t.Errorf("Gone(rev)=true on a store without NoLinkReader when %s is a dangling symlink (does not self-correct on next look)", p)
	}
}

// TestZZRev3F5GoneAfterClose proves that closeLocked clears lookOwed without
// clearing goneSure and Gone(rev) does not check !d.closed, so a closed
// document keeps reporting Gone(rev)=true even after the file is recreated on
// disk and CheckDisk runs.
func TestZZRev3F5GoneAfterClose(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "d.txt")
	if err := os.WriteFile(p, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := view.OpenDocument(context.Background(), filestore.Local{Root: dir, Poll: time.Hour}, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	rev := d.Buf.Snapshot().Rev()
	if !d.Gone(rev) {
		t.Fatal("premise: expected Gone(rev)=true after delete")
	}
	d.Close()
	if err := os.WriteFile(p, []byte("recreated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if d.Gone(rev) {
		t.Errorf("Gone(rev)=true on a closed document even after %s was recreated and CheckDisk ran", p)
	}
}
