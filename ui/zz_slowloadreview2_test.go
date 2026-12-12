package ui

// Adversarial review 2 of the slow-load change (5a54dfe: one order of
// opens). Each test fails only because of a defect; see the comment on each.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// statGateStore is a gateStore whose Stat of one file waits for a gate.
type statGateStore struct {
	*gateStore
	name    string
	sgate   chan struct{}
	entered chan struct{}
}

func (s *statGateStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	if name == s.name {
		select {
		case s.entered <- struct{}{}:
		default:
		}
		<-s.sgate
	}
	return s.gateStore.Stat(ctx, name)
}

// statGatedWorkspace is gatedWorkspace with the store's Stat of stat
// (a workspace name) gated.
func statGatedWorkspace(t *testing.T, files map[string]string, stat string) (*Workspace, *statGateStore, *surface) {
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
	st := &statGateStore{gateStore: newGateStore(m), name: filepath.Join(root, stat), sgate: make(chan struct{}), entered: make(chan struct{}, 1)}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	w, err := New(Config{Root: root, Store: st, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); book.Close() })
	return w, st, newSurface(t, w)
}

// HIGH. follow (alt-enter on PATH:LINE) takes no place in the order of
// opens when the key is pressed: it only remembers the newest place so far
// and, when the store's Stat answers, opens only if nothing took a place
// since. So an OLDER request whose read lands first wins over it: the
// person opens b.go (slow read), then alt-enters on "c.go:1" (slow Stat);
// b.go lands and is shown (it is still the newest place, the follow took
// none), its show takes a place, and when the Stat answers the follow sees
// a newer place and silently opens nothing. The person's last request is
// lost, without a word in the strip. The follow must take its place when
// the key is pressed, so b.go is the one superseded.
func TestZZSlowLoadReview2FollowLosesToAnOlderOpen(t *testing.T) {
	w, st, s := statGatedWorkspace(t, map[string]string{
		"a.go": "see c.go:1 here\n",
		"b.go": "bbb\n",
		"c.go": "ccc\n",
	}, "c.go")
	gb := st.gate(w.cfg.Root + "/b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil { // the person's open, read slowly
		t.Fatal(err)
	}
	st.waitEntered(t, w.cfg.Root+"/b.go")
	w.FileEditor().SelectRange(s.h, 6, 6)                            // in c.go:1
	w.Event(s.h, port.Stroke{Key: port.KeyEnter, Mods: port.ModAlt}) // the newer request: follow c.go:1
	<-st.entered                                                     // its Stat is under way
	close(gb)                                                        // b.go's (older) read lands first
	s.until("b.go's read to land", func() bool { r, e := st.count(w.cfg.Root + "/b.go"); return r == 1 && e == 1 })
	s.frame()
	close(st.sgate) // the follow's Stat answers
	s.until("the follow to end", func() bool { return !w.Loading() })
	s.frame()
	s.frame()
	if f := w.Summary().File; f != "c.go" {
		t.Fatalf("the older open of b.go won over the newer follow of c.go:1: shown %q, message %q", f, w.Message())
	}
}

// LOW (contract). A control Show superseded by a newer open answers
// CodeBusy. On this protocol "busy" means a transient overload that a
// caller retries ("too many requests at once on this connection", "the
// connection is not draining": wire/server.go, wire/conn.go,
// wire/DECISIONS.md). A superseded Show is a final outcome; an agent that
// retries on busy (as it should for the other two) re-opens its file over
// the person's newer one and the two fight. It needs its own code (or
// CodeNotFound-like final failure), not one errors.Is(ErrBusy) matches.
func TestZZSlowLoadReview2SupersededShowIsNotBusy(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n", "c.go": "ccc\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	gate := g.gate(w.cfg.Root + "/b.go")
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "b.go"}})
		sh <- err
	}()
	g.waitEntered(t, w.cfg.Root+"/b.go")
	if err := w.Open(s.h, "c.go", nil); err != nil {
		t.Fatal(err)
	}
	s.landed2("c.go")
	close(gate)
	// R96 changes the outcome: an overtaken Show is no failure at all; it
	// ends ok as a tab only (never "superseded", never busy)
	err := s.pumpUntil(sh)
	if err != nil {
		t.Fatalf("overtaken Show answered %v, want ok (in the background)", err)
	}
	if errors.Is(err, wire.ErrBusy) {
		t.Fatalf("superseded Show answers %v, which a caller cannot tell from the retry-later busy of an overloaded connection", err)
	}
}
