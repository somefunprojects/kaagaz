package view

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Rule W, no base (R109 amendment, 2026-12-03): a document with no base
// writes only by an exclusive create; anything at the path asks. Each case
// opens dir/a.go before dir exists (no base), makes dir, types, and saves.

// nbStore holds the first Replace until released, and runs at() first.
type nbStore struct {
	filestore.Local
	mu      sync.Mutex
	at      func()
	held    chan struct{}
	release chan struct{}
	calls   int
}

func (s *nbStore) Replace(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	s.calls++
	at, held, rel := s.at, s.held, s.release
	s.at = nil
	s.mu.Unlock()
	if held != nil && at != nil {
		close(held)
		<-rel
		at()
	}
	return s.Local.Replace(ctx, name, expect, hash, data, opt)
}

func nbOpen(t *testing.T, st filestore.Store) (top, p string, d *Document) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p = filepath.Join(top, "dir", "a.go")
	d, err = OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	d.mu.Lock()
	ok := d.base.ok
	d.mu.Unlock()
	if ok {
		t.Fatal("premise: a document opened before its folder existed has a base")
	}
	if err := os.Mkdir(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	r39Type(t, d, "", "mine\n")
	return top, p, d
}

// nbTree is every entry under top: a file's bytes, a link's target.
func nbTree(t *testing.T, top string) map[string]string {
	t.Helper()
	m := map[string]string{}
	err := filepath.WalkDir(top, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		if e.Type()&fs.ModeSymlink != 0 {
			l, err := os.Readlink(p)
			m[p] = "-> " + l
			return err
		}
		b, err := os.ReadFile(p)
		m[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func nbBase(d *Document) wbase {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.base
}

func TestRuleWNoBaseNothingThereCreatesAndSetsBase(t *testing.T) {
	st := &nbStore{Local: filestore.Local{Poll: time.Hour}}
	_, p, d := nbOpen(t, st)
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "mine\n" || d.Modified() {
		sv, why := d.Status()
		t.Fatalf("not created: %q (%v %q)", got, sv, why)
	}
	if st.calls != 1 {
		t.Fatalf("%d writes, want one", st.calls)
	}
	b := nbBase(d)
	if !b.ok || b.entry.IsZero() || b.entry.Name != "a.go" {
		t.Fatalf("the landed create set no base: %+v", b)
	}
	// and the document is an ordinary one now: the next save writes it
	r39Type(t, d, "mine", "more ")
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "more mine\n" {
		t.Fatalf("the second save: %q", got)
	}
}

func TestRuleWNoBaseAsksWhatIsThere(t *testing.T) {
	for _, c := range []struct {
		what string
		mk   func(t *testing.T, p string)
	}{
		{"a file", func(t *testing.T, p string) { writeAside(t, p, "theirs\n") }},
		{"a link to a file", func(t *testing.T, p string) {
			writeAside(t, filepath.Join(filepath.Dir(p), "b.go"), "theirs\n")
			if err := os.Symlink("b.go", p); err != nil {
				t.Fatal(err)
			}
		}},
		{"a link to nothing", func(t *testing.T, p string) {
			if err := os.Symlink("b.go", p); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.what, func(t *testing.T) {
			st := &nbStore{Local: filestore.Local{Poll: time.Hour}}
			top, p, d := nbOpen(t, st)
			c.mk(t, p)
			before := nbTree(t, top)
			d.Save(false)
			d.WaitSave()
			if after := nbTree(t, top); len(after) != len(before) || after[filepath.Join(filepath.Dir(p), "b.go")] != before[filepath.Join(filepath.Dir(p), "b.go")] {
				t.Fatalf("written: %v -> %v", before, after)
			}
			if _, err := os.Lstat(filepath.Join(filepath.Dir(p), "b.go")); c.what == "a link to nothing" && err == nil {
				t.Fatal("the link was followed: its target was created")
			}
			if !zzAsking(d) || !d.DiskConflict() {
				sv, why := d.Status()
				t.Fatalf("not asked: %v %q", sv, why)
			}
			if nbBase(d).ok {
				t.Fatal("a refused create set a base")
			}
		})
	}
}

// A file appears at the path after the save's gate (placeForSave, under
// d.mu: no base, so an exclusive create) and before the store's create:
// the store refuses, nothing is written, the person is asked.
func TestRuleWNoBaseFileAppearsBetweenGateAndCreate(t *testing.T) {
	st := &nbStore{Local: filestore.Local{Poll: time.Hour}, held: make(chan struct{}), release: make(chan struct{})}
	_, p, d := nbOpen(t, st)
	st.mu.Lock()
	st.at = func() {}
	st.mu.Unlock()
	d.Save(false)
	s3fWait(t, st.held, "the save's store call")
	writeAside(t, p, "theirs\n")
	close(st.release)
	d.WaitSave()
	if got := readFile(t, p); got != "theirs\n" {
		t.Fatalf("the file that appeared was written: %q", got)
	}
	if !zzAsking(d) || !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("not asked: %v %q", sv, why)
	}
}

// The answer to that question (the next cmd-S, armed by the refusal)
// never writes over the file at the path (the cut, the front's ruling
// 2026-12-03): it asks again. Once nothing is there, it creates and sets
// the base.
func TestRuleWNoBaseAnswerAsksAgainThenCreatesWhenNothingIsThere(t *testing.T) {
	st := &nbStore{Local: filestore.Local{Poll: time.Hour}}
	_, p, d := nbOpen(t, st)
	writeAside(t, p, "theirs\n")
	d.Save(false)
	d.WaitSave()
	if !zzAsking(d) {
		t.Fatal("premise: asked")
	}
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "theirs\n" || !zzAsking(d) {
		sv, why := d.Status()
		t.Fatalf("the answer wrote over the file at the path, or did not ask again: %q (%v %q)", got, sv, why)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "mine\n" {
		sv, why := d.Status()
		t.Fatalf("the answer did not create: %q (%v %q)", got, sv, why)
	}
	if !nbBase(d).ok {
		t.Fatal("the answer's create set no base")
	}
}

// hideStore is a store that does not promise an exclusive create.
type hideStore struct{ inner filestore.Local }

func (h hideStore) Read(ctx context.Context, n string) ([]byte, filestore.Identity, error) {
	return h.inner.Read(ctx, n)
}
func (h hideStore) Stat(ctx context.Context, n string) (filestore.Identity, error) {
	return h.inner.Stat(ctx, n)
}
func (h hideStore) Replace(ctx context.Context, n string, e filestore.Expect, x filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	return h.inner.Replace(ctx, n, e, x, b, o)
}
func (h hideStore) RemoveLeftovers(ctx context.Context, n string) error {
	return h.inner.RemoveLeftovers(ctx, n)
}
func (h hideStore) Watch(n string, fn func(filestore.Identity)) (func(), error) {
	return h.inner.Watch(n, fn)
}

// A store that does not promise an exclusive create: with no base the
// save asks, and the store is never asked to write.
func TestRuleWNoBaseStoreWithoutExclusiveCreateAsks(t *testing.T) {
	st := hideStore{inner: filestore.Local{Poll: time.Hour}}
	_, p, d := nbOpen(t, st)
	d.Save(false)
	d.WaitSave()
	if _, err := os.Lstat(p); err == nil {
		t.Fatal("written by a store that cannot create exclusively")
	}
	if !zzAsking(d) || !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("not asked: %v %q", sv, why)
	}
	// the answer writes
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "mine\n" {
		sv, why := d.Status()
		t.Fatalf("the answer did not write: %q (%v %q)", got, sv, why)
	}
}
