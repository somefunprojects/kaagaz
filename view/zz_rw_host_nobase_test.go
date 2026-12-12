package view

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// rwMemStore is a host-supplied filestore.Store that does not wrap Local
// (so it cannot populate filestore.Bind and returns zero Entry), matching
// notes/to-host-2026-12-02.md.
type rwMemStore struct {
	mu    sync.Mutex
	files map[string][]byte
	excl  bool // whether CreatesExclusively returns true
}

func (s *rwMemStore) Read(_ context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.files[name]
	if !ok {
		return nil, filestore.Identity{}, nil
	}
	cp := append([]byte(nil), b...)
	return cp, filestore.Identity{Exists: true, Size: int64(len(cp)), Hash: sha256.Sum256(cp), Hashed: true, Kind: filestore.Regular}, nil
}

func (s *rwMemStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	_, id, err := s.Read(ctx, name)
	id.Hash, id.Hashed = filestore.Hash{}, false
	return id, err
}

func (s *rwMemStore) Replace(_ context.Context, name string, expect filestore.Expect, newHash filestore.Hash, content []byte, _ filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.files[name]
	if expect.Exclusive {
		if ok {
			return filestore.Result{}, &filestore.RefusedError{Name: name, Kind: filestore.ErrOtherFile, Why: "something is at the name"}
		}
	} else if expect.Absent {
		if ok {
			return filestore.Result{}, &filestore.ChangedError{Name: name}
		}
	} else {
		if !ok || sha256.Sum256(cur) != expect.Hash {
			return filestore.Result{}, &filestore.ChangedError{Name: name}
		}
	}
	cp := append([]byte(nil), content...)
	s.files[name] = cp
	how := filestore.Renamed
	if !ok {
		how = filestore.Created
	}
	return filestore.Result{
		Now:     filestore.Identity{Exists: true, Size: int64(len(cp)), Hash: newHash, Hashed: true, Kind: filestore.Regular},
		How:     how,
		Durable: true,
	}, nil
}

func (s *rwMemStore) RemoveLeftovers(context.Context, string) error { return nil }
func (s *rwMemStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, filestore.ErrNoWatch
}

type rwExclMemStore struct{ *rwMemStore }

func (s rwExclMemStore) CreatesExclusively() bool { return s.excl }

// BIG: A host Store without ExclusiveCreator (and without Local's unexported
// Binder, as every external host Store and remoteStore is) cannot create a
// new file even after the person answers the away prompt.
// notes/to-host-2026-12-02.md promises: "otherwise that first cmd-S is
// refused with the away question and the next cmd-S, the answer, writes."
// Instead answerAway calls d.rebind, which fails whenever no Local DirHandle
// is bound, refusing forever — and calls diskguard.MkdirAll on the local OS
// filesystem for the non-local store's path.
func TestZZRWNobaseHostStoreAnswerWritesNewFile(t *testing.T) {
	st := &rwMemStore{files: map[string][]byte{}}
	// Use a path inside t.TempDir whose parent does NOT exist on the local disk
	// so we also detect an unwarranted local MkdirAll.
	parent := filepath.Join(t.TempDir(), "virtual-parent")
	p := filepath.Join(parent, "new.go")

	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	r39Type(t, d, "", "hello\n")

	// First cmd-S: no base and store lacks ExclusiveCreator -> asks.
	d.Save(false)
	d.WaitSave()
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("premise: first cmd-S should ask, got (%v, %q)", sv, why)
	}

	// Second cmd-S: the person's answer MUST write the new file.
	d.Save(false)
	d.WaitSave()
	st.mu.Lock()
	got := string(st.files[p])
	st.mu.Unlock()
	if got != "hello\n" {
		sv, why := d.Status()
		t.Errorf("BIG: host Store's answer cmd-S did not write new file: got %q, Status=(%v, %q)", got, sv, why)
	}
	if _, err := os.Stat(parent); err == nil {
		t.Errorf("BIG: answerAway created local directory %s for a non-local Store", parent)
	}
}

// BIG: A host Store that DOES implement ExclusiveCreator (CreatesExclusively
// true) and gives no directory entries (notes/to-host-2026-12-02.md: "A
// Store that gives no directory entries is not checked by entry"):
// (1) baseOf returns no base even when opening an EXISTING file (because
//
//	!CreatesExclusively(s) is false and id.Entry.IsZero() is true), so the
//	first save sends Expect.Exclusive, gets refused, and answerAway fails
//	forever.
//
// (2) After creating a NEW file on the first save, write leaves d.base.ok
//
//	false (res.Now.Entry is zero and expect.Exclusive is true), so the
//	second save sends Expect.Exclusive again, gets refused, and answerAway
//	fails forever.
func TestZZRWHostExclusiveCreatorSavesExistingAndCreatedFile(t *testing.T) {
	t.Run("existing file", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "a.go")
		st := rwExclMemStore{&rwMemStore{files: map[string][]byte{p: []byte("base\n")}, excl: true}}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)

		r39Type(t, d, "base", "mine ")
		d.Save(false)
		d.WaitSave()
		st.mu.Lock()
		got := string(st.files[p])
		st.mu.Unlock()
		if got != "mine base\n" {
			sv, why := d.Status()
			t.Fatalf("BIG: existing file on ExclusiveCreator host Store refused save: got %q, Status=(%v, %q)", got, sv, why)
		}
	})

	t.Run("new file second save", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "new.go")
		st := rwExclMemStore{&rwMemStore{files: map[string][]byte{}, excl: true}}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)

		r39Type(t, d, "", "one\n")
		d.Save(false)
		d.WaitSave()
		st.mu.Lock()
		got1 := string(st.files[p])
		st.mu.Unlock()
		if got1 != "one\n" {
			sv, why := d.Status()
			t.Fatalf("premise: first exclusive create failed: got %q, Status=(%v, %q)", got1, sv, why)
		}

		r39Type(t, d, "one", "two ")
		d.Save(false)
		d.WaitSave()
		st.mu.Lock()
		got2 := string(st.files[p])
		st.mu.Unlock()
		if got2 != "two one\n" {
			sv, why := d.Status()
			t.Fatalf("BIG: second save after exclusive create on ExclusiveCreator host Store failed: got %q, Status=(%v, %q)", got2, sv, why)
		}
	})
}
