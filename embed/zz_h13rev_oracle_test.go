package embed

import (
	"context"
	"errors"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func newH13RevRun(t *testing.T) *h13Run {
	t.Helper()
	files := map[string]string{}
	for _, f := range h13Files {
		files["/mem/ws/"+f] = "package x\n\nvar " + strings.TrimSuffix(f, ".go") + " = 0\n"
	}
	return &h13Run{
		t:            t,
		st:           &h13Store{memStore: newMemStore(files), next: map[string]string{}, hold: make(chan struct{})},
		dir:          t.TempDir(),
		words:        map[string][]string{},
		discarded:    map[string]bool{},
		discardedAt:  map[string]uint64{},
		landed:       map[string]string{},
		unsavedSince: map[string]bool{},
		ghostTook:    map[string]map[string]bool{},
		ghostAsked:   map[string]map[string]bool{},
		rng:          rand.New(rand.NewSource(1)),
	}
}

// TestZZH13RevOracleMissesStuckModal shows that after 600d4261f the model
// silently passes a "type" step when a stuck close modal swallows the word:
//
//  1. show("b.go") calls Open("b.go"), which ends in background (EvOpened with
//     Background=true) because the close modal is up; show counts it as ended,
//     sees State().Path == "b.go", and returns true.
//  2. typeWord("b.go") sees where=="modal", types into the modal, records no
//     word, and returns nil.
//
// Before 600d4261f, step("type", "b.go") recorded the word and check() failed
// (A)/(E). Any bug leaving the close modal open now passes step("type") green.
func TestZZH13RevOracleMissesStuckModal(t *testing.T) {
	m := newH13RevRun(t)
	if err := m.open(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		m.ed.CloseDiscard()
		<-m.ed.Done()
		m.st.release()
	}()
	for _, f := range h13Files {
		if !m.show(f) {
			t.Fatalf("initial show(%s) failed", f)
		}
	}
	if err := m.step(h13Op{"type", "b.go"}); err != nil {
		t.Fatalf("setup type b.go: %v", err)
	}
	// Leave the close modal up while State().Path == "b.go" (as a stuck modal
	// after Cancel/Discard would).
	m.ed.RequestClose()
	if !m.waitModal(true) {
		t.Fatal("setup: close modal did not open")
	}
	wordsBefore := len(m.words["b.go"])
	err := m.step(h13Op{"type", "b.go"})
	tErr := m.timeoutErr()
	if err == nil && tErr == nil {
		t.Fatalf("h13 oracle missed stuck close modal on step(type b.go): step err=nil, timeoutErr=nil, words=%d (was %d)",
			len(m.words["b.go"]), wordsBefore)
	}
}

type h13revStore struct {
	*h13s43Store
	failMu   sync.Mutex
	failNext map[string]error
}

func (s *h13revStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	base := name[strings.LastIndex(name, "/")+1:]
	s.failMu.Lock()
	err := s.failNext[base]
	if err != nil && h13s43FromOpen() {
		delete(s.failNext, base)
		s.failMu.Unlock()
		return filestore.Identity{}, err
	}
	s.failMu.Unlock()
	return s.h13s43Store.Stat(ctx, name)
}

// TestZZH13RevOracleMissesKeysOnReview shows that after 600d4261f the model
// silently passes a "type" step when keys stay on the review pane while
// State().Path == "b.go" and Open("b.go") fails (EvOpenFailed) — or, by the
// same where=="review" branch in typeWord, if an editor bug leaves keys on the
// review pane after Open("b.go"):
//
//  1. show("b.go") counts EvOpenFailed identically to EvOpened, sees
//     State().Path == "b.go", and returns true.
//  2. typeWord("b.go") sees where=="review", gets "Review is read-only",
//     records nothing, and returns nil.
//
// Before 600d4261f, step("type", "b.go") recorded the word and check() failed
// (A)/(E).
func TestZZH13RevOracleMissesKeysOnReview(t *testing.T) {
	m := newH13RevRun(t)
	open2 := make(chan struct{})
	s43 := &h13s43Store{h13Store: m.st, holds: map[string]chan struct{}{"2:b.go": open2}, held: map[string]bool{}}
	st := &h13revStore{h13s43Store: s43, failNext: map[string]error{}}
	m.store = st
	if err := m.open(); err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			close(open2)
		}
		m.ed.CloseDiscard()
		<-m.ed.Done()
		m.st.release()
	}()
	for _, f := range h13Files {
		if !m.show(f) {
			t.Fatalf("initial show(%s) failed", f)
		}
	}

	// Reach State().Path == "b.go" with keys on "review" (same setup as
	// TestZZH13S43TypedIntoReview steps 0..5).
	setStep := func(i int) {
		s43.mu.Lock()
		s43.step = i
		s43.mu.Unlock()
	}
	setStep(0)
	if err := m.step(h13Op{"discard", "c.go"}); err != nil {
		t.Fatalf("step 0: %v", err)
	}
	setStep(1)
	if err := m.step(h13Op{"reopen", "b.go"}); err != nil {
		t.Fatalf("step 1: %v", err)
	}
	setStep(2)
	n2 := m.opens.ask("b.go")
	if err := m.ed.Open("b.go", Lines{}); err != nil {
		t.Fatalf("step 2 Open: %v", err)
	}
	m.ed.Run(CmdTabClose)
	m.sf.runFrame()
	m.settle()
	setStep(3)
	if err := m.step(h13Op{"type", "a.go"}); err != nil {
		t.Fatalf("step 3: %v", err)
	}
	setStep(4)
	if err := m.step(h13Op{"discard", "a.go"}); err != nil {
		t.Fatalf("step 4: %v", err)
	}
	setStep(5)
	if err := m.step(h13Op{"discardall", "a.go"}); err != nil {
		t.Fatalf("step 5: %v", err)
	}
	close(open2)
	released = true
	for end := time.Now().Add(5 * time.Second); !m.opens.endedAll("b.go", n2) || m.ed.State().Path != "b.go"; {
		if time.Now().After(end) {
			t.Fatalf("held Open of b.go did not land (path %q)", m.ed.State().Path)
		}
		m.sf.runFrame()
		time.Sleep(time.Millisecond)
	}
	var focus string
	m.onWS(func(ws *ui.Workspace, _ port.Host) { focus = ws.Focus() })
	if focus != "review" {
		t.Fatalf("setup: expected focus on review, got %q", focus)
	}

	// Step 6: Open("b.go") fails (EvOpenFailed), leaving State().Path == "b.go"
	// and keys on "review". step("type", "b.go") must not pass silently.
	setStep(6)
	st.failMu.Lock()
	st.failNext["b.go"] = errors.New("rev: open failed")
	st.failMu.Unlock()
	wordsBefore := len(m.words["b.go"])
	err := m.step(h13Op{"type", "b.go"})
	tErr := m.timeoutErr()
	if err == nil && tErr == nil {
		t.Fatalf("h13 oracle missed EvOpenFailed + keys stuck on review on step(type b.go): step err=nil, timeoutErr=nil, words=%d (was %d)",
			len(m.words["b.go"]), wordsBefore)
	}
}
