package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// p12bStatStore is a gateStore whose Stat of a gated name waits until the
// gate opens or the stat's context ends (a remote store whose stat hangs
// but honours cancellation).
type p12bStatStore struct {
	*gateStore
	smu     sync.Mutex
	sgates  map[string]chan struct{}
	stating chan string
}

func (s *p12bStatStore) gateStat(name string) chan struct{} {
	s.smu.Lock()
	defer s.smu.Unlock()
	c := make(chan struct{})
	s.sgates[name] = c
	return c
}

func (s *p12bStatStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	s.smu.Lock()
	g := s.sgates[name]
	s.smu.Unlock()
	if g != nil {
		select {
		case s.stating <- name:
		default:
		}
		select {
		case <-g:
		case <-ctx.Done():
			return filestore.Identity{}, ctx.Err()
		}
	}
	return s.gateStore.Stat(ctx, name)
}

func newP12bStatRig(t *testing.T, files map[string]string) (*defRig, *p12bStatStore) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newMemStore(map[string]string{})
	m.noWatch = true
	for k, v := range files {
		p := filepath.Join(root, filepath.FromSlash(k))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
		m.set(p, v)
	}
	st := &p12bStatStore{gateStore: newGateStore(m), sgates: map[string]chan struct{}{}, stating: make(chan string, 16)}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	w, err := New(Config{Root: root, Store: st, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	s := newSurface(t, w)
	r := &defRig{surface: s, g: st.gateStore, asked: make(chan *defAsked, 8)}
	t.Cleanup(func() { w.Close(); book.Close() })
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.frame()
	return r, st
}

// Attack (1), a stat that hangs: a path click whose Store.Stat does not
// come back leaves the click pending with no note in the strip, so esc (the
// one way to cancel a request to show a file, cancelPending) cannot find it:
// the window stays Busy for as long as the store hangs, and the person is
// never told anything is under way. A read that hangs says "opening x…
// (esc cancels)" and esc ends it; the check before it must too.
func TestZZP12bHungStatPathClickEscCancels(t *testing.T) {
	r, st := newP12bStatRig(t, map[string]string{
		"a.go": "package a\n\nfunc One() {}\n",
		"b.go": "package b\n\nfunc One() {}\n",
	})
	r.showHits(refLine("a.go", 3), refLine("b.go", 3))
	w := r.w
	list := w.listResults().list
	w.setFocus(r.h, paneRight)
	if v, ok := w.focusedKind(); !ok || v != kindResults {
		t.Fatal("premise: the keys are not in the results (esc would not reach cancelPending)")
	}

	bid := mbID(t, r, "file|b.go")
	list.ScrollToItem(bid)
	r.frame()
	r.frame()

	gate := st.gateStat(filepath.Join(w.cfg.Root, "b.go"))
	defer close(gate)
	r.press(pathCenter(t, list, w.reviewRect(), bid, 0), 0)
	select {
	case <-st.stating:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: the path click asked no Store.Stat of b.go")
	}
	r.frame()
	if !w.Busy() {
		t.Fatal("premise: not Busy while the path check is in flight")
	}
	if !strings.Contains(w.Message(), "b.go") {
		t.Errorf("while the path check hangs the strip says %q: nothing names the file being opened or that esc cancels it", w.Message())
	}

	w.Event(r.h, port.Stroke{Key: port.KeyEscape})
	deadline := time.Now().Add(2 * time.Second)
	for w.Busy() && time.Now().Before(deadline) {
		r.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if w.Busy() {
		t.Fatalf("esc did not cancel the hung path check: still Busy, strip %q", w.Message())
	}
	if w.curPath() == "b.go" && w.Focus() == "file" {
		t.Fatal("cancelled path click still opened b.go")
	}
}
