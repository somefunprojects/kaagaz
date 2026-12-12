package view

// The states of the save path that the user sees (note 10, section 5),
// each against a scripted store: what a save can answer, what can be found
// at open, what the disk can do while the file is open. And the rule that
// runs through all of them: nothing from the disk enters the buffer unless
// the user asks.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// scriptStore is a file in memory behind the Store interface. Replace is
// the conditional write unless a test scripts it.
type scriptStore struct {
	mu      sync.Mutex
	data    []byte
	absent  bool
	notFile bool
	gen     int // moves the hints whenever the content is set
	watch   func(filestore.Identity)
	// replace, if set, answers a Replace instead of the default.
	replace  func(s *scriptStore, expect filestore.Expect, new filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error)
	replaces int
}

func (s *scriptStore) id() filestore.Identity {
	if s.absent {
		return filestore.Identity{}
	}
	return filestore.Identity{Exists: true, Kind: filestore.Regular, Size: int64(len(s.data)), Hash: sha256.Sum256(s.data), Hashed: true, Ino: uint64(s.gen)}
}

// set is another program writing the file.
func (s *scriptStore) set(content string) {
	s.mu.Lock()
	s.data, s.absent = []byte(content), false
	s.gen++
	s.mu.Unlock()
}

func (s *scriptStore) Read(context.Context, string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.notFile {
		return nil, filestore.Identity{}, &filestore.RefusedError{Kind: filestore.ErrNotRegular, Why: "it is a directory"}
	}
	return append([]byte(nil), s.data...), s.id(), nil
}

func (s *scriptStore) Stat(context.Context, string) (filestore.Identity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.id()
	id.Hash, id.Hashed = filestore.Hash{}, false
	return id, nil
}

// put is the conditional write itself.
func (s *scriptStore) put(expect filestore.Expect, data []byte) (filestore.Result, error) {
	cur := s.id()
	if cur.Exists == expect.Absent || (cur.Exists && cur.Hash != expect.Hash) {
		return filestore.Result{}, &filestore.ChangedError{Name: "f", Now: cur}
	}
	s.data, s.absent = append([]byte(nil), data...), false
	s.gen++
	return filestore.Result{Now: s.id(), How: filestore.Renamed, Durable: true}, nil
}

func (s *scriptStore) Replace(_ context.Context, _ string, expect filestore.Expect, new filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replaces++
	if s.replace != nil {
		return s.replace(s, expect, new, data, opt)
	}
	return s.put(expect, data)
}

func (s *scriptStore) RemoveLeftovers(context.Context, string) error { return nil }

func (s *scriptStore) Watch(_ string, fn func(filestore.Identity)) (func(), error) {
	s.mu.Lock()
	s.watch = fn
	s.mu.Unlock()
	return func() {}, nil
}

func openScript(t *testing.T, content string) (*harness, *scriptStore) {
	s := &scriptStore{data: []byte(content)}
	return openFile(t, s, "f"), s
}

func (x *harness) wait(cmd string) {
	x.do(cmd)
	x.doc.WaitSave()
	x.frame()
}

// A save whose outcome the store cannot tell (ruling R13). The hash is
// remembered; the next read decides: it landed, it did not, or the file
// holds something else, and then the user is asked. Never a merge.
func TestSaveOfUnknownOutcome(t *testing.T) {
	lost := fmt.Errorf("connection lost: %w", filestore.ErrUnknownOutcome)
	// it landed
	x, s := openScript(t, "text\n")
	x.typ("a")
	s.replace = func(s *scriptStore, e filestore.Expect, _ filestore.Hash, data []byte, _ filestore.Options) (filestore.Result, error) {
		s.put(e, data)
		return filestore.Result{}, lost
	}
	if st, why := x.save(false); st != SaveSaved || x.doc.Modified() {
		t.Errorf("landed: state %d %q, modified %v, status %q", st, why, x.doc.Modified(), x.status())
	}
	s.replace = nil
	x.typ("b")
	if st, why := x.save(false); st != SaveSaved || string(s.data) != "abtext\n" {
		t.Errorf("the save after it: %d %q, file %q", st, why, s.data)
	}

	// it did not land: failed, said so, modified; the next save works
	x, s = openScript(t, "text\n")
	x.typ("a")
	s.replace = func(*scriptStore, filestore.Expect, filestore.Hash, []byte, filestore.Options) (filestore.Result, error) {
		return filestore.Result{}, lost
	}
	if st, why := x.save(false); st != SaveFailed || !strings.Contains(why, "unknown") || !x.doc.Modified() {
		t.Errorf("did not land: state %d %q, modified %v", st, why, x.doc.Modified())
	}
	// ... and when it lands late, that is recognised as ours, not as a change by another program
	s.set("atext\n")
	x.doc.CheckDisk()
	if st, _ := x.doc.Status(); st != SaveSaved || x.doc.Modified() {
		t.Errorf("landed late: state %d, modified %v, status %q", st, x.doc.Modified(), x.status())
	}

	// it did not land and another program wrote: ask
	x, s = openScript(t, "text\n")
	x.typ("a")
	s.replace = func(s *scriptStore, _ filestore.Expect, _ filestore.Hash, _ []byte, _ filestore.Options) (filestore.Result, error) {
		s.data = []byte("theirs\n")
		s.gen++
		return filestore.Result{}, lost
	}
	st, why := x.save(false)
	if st != SaveDiskChanged || !strings.Contains(why, "unknown") || !strings.Contains(x.status(), "CHANGED ON DISK") {
		t.Errorf("something else on disk: state %d %q, status %q", st, why, x.status())
	}
	x.wantText("atext\n")
	if string(s.data) != "theirs\n" || !x.doc.Modified() {
		t.Errorf("file %q, modified %v", s.data, x.doc.Modified())
	}
}

// Ruling R15: small open files are hashed on every poll. A rewrite to the
// same size with the times put back, which no stat can see, is shown
// without waiting for a save. (Real store, real file.)
func TestSameSizeSameTimeChangeIsSeenWhileOpen(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeFile(t, p, "AAAA\n", 0o644)
	fi, _ := os.Stat(p)
	x := openFile(t, filestore.Local{Poll: 5 * time.Millisecond}, p)
	f, err := os.OpenFile(p, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteAt([]byte("BBBB\n"), 0)
	f.Close()
	os.Chtimes(p, fi.ModTime(), fi.ModTime())
	for dl := time.Now().Add(5 * time.Second); time.Now().Before(dl); time.Sleep(5 * time.Millisecond) {
		if st, _ := x.doc.Status(); st == SaveDiskChanged {
			return
		}
	}
	t.Errorf("status %q: the change was not shown", x.status())
}
