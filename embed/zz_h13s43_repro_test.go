package embed

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Seed 43 of TestH13CloseStateModel: the full tier on editor 8fa8b92b4
// failed (A) at step 410, "type b.go": the word typed was in no buffer and
// on no disk, yet nothing was Unsaved. The editor had refused it, said
// ("Review is read-only"): the keys were on the review pane, put there by
// an Open of the model's own that landed late (show returned while it was
// under way). The model counted the word anyway. These hold the model to
// the fix: show waits for its own Opens, and a typed word is counted where
// the editor says it went (T).

// TestZZH13Seed43Replay replays seed 43's first 411 steps (the full run
// covers it again without -short).
func TestZZH13Seed43Replay(t *testing.T) {
	if !testing.Short() {
		t.Skip("the full run covers seed 43 (TestH13CloseStateModel)")
	}
	ops := h13Ops(43, 411)
	if at, err := h13Play(t, ops); err != nil {
		t.Fatalf("seed 43, step %d (%v): %v", at, ops[at], err)
	}
}

// h13s43Store is the model's store with chosen Opens held: the first Stat
// of a file asked by an Editor.Open (its check that the file exists)
// during a step waits until that step's channel is closed.
type h13s43Store struct {
	*h13Store
	mu    sync.Mutex
	step  int
	holds map[string]chan struct{} // "step:file"
	held  map[string]bool
}

func (j *h13s43Store) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	j.mu.Lock()
	key := fmt.Sprintf("%d:%s", j.step, name[strings.LastIndex(name, "/")+1:])
	ch := j.holds[key]
	gate := ch != nil && !j.held[key] && h13s43FromOpen()
	if gate {
		j.held[key] = true
	}
	j.mu.Unlock()
	if gate {
		<-ch
	}
	return j.h13Store.Stat(ctx, name)
}

// h13s43FromOpen reports whether the caller is an Editor.Open's check that
// its file exists (embed's open), not a document's look.
func h13s43FromOpen() bool {
	pc := make([]uintptr, 32)
	frames := runtime.CallersFrames(pc[:runtime.Callers(2, pc)])
	for {
		f, more := frames.Next()
		if strings.HasSuffix(f.Function, "embed.(*Editor).open") {
			return true
		}
		if !more {
			return false
		}
	}
}

// TestZZH13S43TypedIntoReview is seed 43's failure in seven steps, the one
// timing it needs forced, as a step of the model's own (keysAt "review"). Step 2 is the old model's show of a file already
// on screen, which returned with its Open under way: here that Open is held
// at its Stat until a.go, the last tab, has closed (step 5). It then shows
// b.go, and the keys stay on the review pane. Step 6 types as the old model
// did after such a show: the review refuses the word, said. The old model
// counted it as b.go's and (A) failed ("Unsaved [] Dirty false"); the model
// now records nothing and passes, the refusal asserted.
func TestZZH13S43TypedIntoReview(t *testing.T) {
	files := map[string]string{}
	for _, f := range h13Files {
		files["/mem/ws/"+f] = "package x\n\nvar " + strings.TrimSuffix(f, ".go") + " = 0\n"
	}
	m := &h13Run{t: t, st: &h13Store{memStore: newMemStore(files), next: map[string]string{}, hold: make(chan struct{})},
		dir: t.TempDir(), words: map[string][]string{}, discarded: map[string]bool{}, discardedAt: map[string]uint64{}, landed: map[string]string{},
		unsavedSince: map[string]bool{}, ghostTook: map[string]map[string]bool{}, ghostAsked: map[string]map[string]bool{}}
	open2 := make(chan struct{})
	st := &h13s43Store{h13Store: m.st, holds: map[string]chan struct{}{"2:b.go": open2}, held: map[string]bool{}}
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
		m.show(f)
	}
	var n2 int // the held Open's number among b.go's
	keys := func() (focus, note string) {
		m.onWS(func(ws *ui.Workspace, _ port.Host) { focus, note = ws.Focus(), ws.Message() })
		return focus, note
	}
	steps := []struct {
		name string
		run  func() error
	}{
		{"discard c.go", func() error { return m.step(h13Op{"discard", "c.go"}) }}, // c.go clean: its tab closes
		{"reopen b.go", func() error { return m.step(h13Op{"reopen", "b.go"}) }},   // b.go on screen
		{"cmd-W b.go, its Open under way", func() error {
			// the old show of b.go, on screen: Open asked, not waited for (held)
			n2 = m.opens.ask("b.go")
			if err := m.ed.Open("b.go", Lines{}); err != nil {
				return err
			}
			m.ed.Run(CmdTabClose) // b.go clean: it closes; a.go is shown
			m.sf.runFrame()
			m.settle()
			return m.check()
		}},
		{"type a.go", func() error { return m.step(h13Op{"type", "a.go"}) }},       // a word in a.go, the last tab
		{"discard a.go", func() error { return m.step(h13Op{"discard", "a.go"}) }}, // Discard: no tab left, keys on the review
		{"discardall, the Open lands", func() error {
			if err := m.step(h13Op{"discardall", "a.go"}); err != nil {
				return err
			}
			close(open2) // the held Open goes on: b.go shown, a tab only; the keys stay on the review
			released = true
			for end := time.Now().Add(5 * time.Second); !m.opens.endedAll("b.go", n2) || m.ed.State().Path != "b.go"; {
				if time.Now().After(end) {
					return fmt.Errorf("the held Open of b.go did not show it (path %q)", m.ed.State().Path)
				}
				m.sf.runFrame()
				time.Sleep(time.Millisecond)
			}
			if focus, _ := keys(); focus != "review" {
				return fmt.Errorf("the keys are on %q, not the review: the failure's state is not reached", focus)
			}
			m.keysAt = "review" // this step of the model's put them there (the late Open, a tab only)
			return nil
		}},
		{"type b.go, keys on the review", func() error {
			// as the old model's type step after its show returned at once
			before := len(m.words["b.go"])
			if err := m.typeWord("b.go"); err != nil {
				return err
			}
			if _, note := keys(); note != h13ReviewRefusal {
				return fmt.Errorf("no refusal said: note %q", note)
			}
			if len(m.words["b.go"]) != before {
				return fmt.Errorf("a word the review refused was counted as b.go's: %v", m.words["b.go"])
			}
			m.settle()
			return m.check()
		}},
	}
	for i, s := range steps {
		st.mu.Lock()
		st.step = i
		st.mu.Unlock()
		m.rng = rand.New(rand.NewSource(int64(i + 1)))
		err := s.run()
		focus, note := keys()
		t.Logf("%d %s: path %q keys %q note %q off %v; %s", i, s.name, m.ed.State().Path, focus, note, m.offAll(), m.states())
		if err != nil {
			t.Fatalf("step %d (%s): %v", i, s.name, err)
		}
		if err := m.timeoutErr(); err != nil {
			t.Fatalf("step %d (%s): %v", i, s.name, err)
		}
	}
	if os.Getenv("H13S43_DUMP") != "" {
		t.Fatal("dump")
	}
}

// h13TraceTB keeps h13Play's trace lines (H13_TRACE) to print at a failure.
type h13TraceTB struct {
	testing.TB
	mu    sync.Mutex
	lines []string
}

func (c *h13TraceTB) Logf(format string, args ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lines = append(c.lines, fmt.Sprintf(format, args...))
}

// TestZZH13Seed117Replay replays seed 117's first 589 steps (the full run
// on 01de993be failed (A) at step 588, "close a.go": a.go's [// t182] not
// on disk, all three files Kept:0, nothing Unsaved; not alone).
func TestZZH13Seed117Replay(t *testing.T) {
	if !testing.Short() {
		t.Skip("the full run covers seed 117 (TestH13CloseStateModel)")
	}
	t.Setenv("H13_TRACE", "1")
	ops := h13Ops(117, 589)
	tb := &h13TraceTB{TB: t}
	at, err := h13Play(tb, ops)
	if err != nil || os.Getenv("H13S117_DUMP") != "" {
		t.Fatalf("seed 117, step %d: %v\n%s", at, err, strings.Join(tb.lines[max(0, len(tb.lines)-8):], "\n"))
	}
}

// h13SlowStore is the model's store with one file's reads slowed: while
// armed, that file's read number slowRead waits delay (a loaded machine's).
type h13SlowStore struct {
	*h13Store
	file     string
	slowRead int32
	delay    time.Duration
	armed    atomic.Bool
	reads    atomic.Int32
}

func (s *h13SlowStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if s.armed.Load() && strings.HasSuffix(name, "/"+s.file) && s.reads.Add(1) == s.slowRead {
		time.Sleep(s.delay)
	}
	return s.h13Store.Read(ctx, name)
}

// h13PlayStore is h13Play over slow, with hook run before each step i (its
// result after it); it returns the failing step, its error and a trace.
func h13PlayStore(t testing.TB, ops []h13Op, slow *h13SlowStore, hook func(m *h13Run, i int) func()) (int, error, []string) {
	files := map[string]string{}
	for _, f := range h13Files {
		files["/mem/ws/"+f] = "package x\n\nvar " + strings.TrimSuffix(f, ".go") + " = 0\n"
	}
	dir, err := os.MkdirTemp("", "h13-")
	if err != nil {
		return 0, err, nil
	}
	defer os.RemoveAll(dir)
	m := &h13Run{t: t, st: &h13Store{memStore: newMemStore(files), next: map[string]string{}, hold: make(chan struct{})},
		dir: dir, words: map[string][]string{}, discarded: map[string]bool{}, discardedAt: map[string]uint64{}, landed: map[string]string{},
		unsavedSince: map[string]bool{}, ghostTook: map[string]map[string]bool{}, ghostAsked: map[string]map[string]bool{}}
	slow.h13Store = m.st
	m.store = slow
	if err := m.open(); err != nil {
		return 0, err, nil
	}
	defer func() {
		m.ed.CloseDiscard()
		<-m.ed.Done()
		m.st.release()
	}()
	for _, f := range h13Files {
		m.show(f)
	}
	var trace []string
	for i, o := range ops {
		m.rng = rand.New(rand.NewSource(h13Hash(ops[:i+1])))
		undo := hook(m, i)
		err := m.step(o)
		undo()
		if err == nil {
			err = m.timeoutErr()
		}
		trace = append(trace, fmt.Sprintf("%d %s: off %v; %s", i, o, m.offAll(), m.states()))
		if err != nil {
			return i, err, trace
		}
	}
	return -1, nil, trace
}

// h13s117Forced is seed 117's step 588 forced: the close answered Discard
// all over a.go's hung save is refused while it waits on a.go's own
// discard reload. The order:
//
//  1. ui chooseClose: discardOverSaves drops a.go at once over its save
//     and the modal ends OutcomeDiscarded; a.go's discard reload starts
//     (Kept discarded, Flight discard: DiscardedOverSave).
//  2. The reload loads the disk text and clears the discard
//     (view/document.go, "a discard is done"), then makes the flight's own
//     look (d.look(afterOther): a Read) before the flight ends. Meanwhile
//     a.go is Kept clean, Flight discard: not Clean, not
//     DiscardedOverSave, not Unsaved.
//  3. embed decideAs(forced) looks in that window: a.go is a file being
//     brought in, so it waits; the look outlasts inputWait (2s) and the
//     decision gives up: ErrInputStuck "reading a.go from disk", told as
//     CloseRefused.
//
// Forced: the look's Read (a.go's second read at 588) takes 2.5s, and the
// decision's first look sees a delivery (a focus event, sent once the
// reload has loaded) so its next look falls in the window. after runs at
// the end of step 588. It returns the outcomes told at 588 and the play's.
func h13s117Forced(t testing.TB, after func(m *h13Run)) (told []CloseOutcome, at int, err error, trace []string) {
	return h13ForcedDiscardLook(t, h13Ops(117, 589), 588, "a.go", after)
}

// h13ForcedDiscardLook is h13s117Forced's order for ops at step (a close
// answered Discard all) on file's discard reload.
func h13ForcedDiscardLook(t testing.TB, ops []h13Op, step int, file string, after func(m *h13Run)) (told []CloseOutcome, at int, err error, trace []string) {
	slow := &h13SlowStore{file: file, slowRead: 2, delay: 2500 * time.Millisecond}
	var mu sync.Mutex
	var looks atomic.Int32
	at, err, trace = h13PlayStore(t, ops, slow, func(m *h13Run, i int) func() {
		if i != step {
			return func() {}
		}
		slow.armed.Store(true)
		was := m.ed.opts.OnCloseOutcome
		m.ed.opts.OnCloseOutcome = func(o CloseOutcome) {
			mu.Lock()
			told = append(told, o)
			mu.Unlock()
			was(o)
		}
		shutHook = func() {
			if looks.Add(1) != 1 {
				return
			}
			for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
				loaded := false
				for _, f := range m.ed.cl.ws.Load().CloseStates() {
					loaded = loaded || f.Path == file && f.State.Kept != view.KeptDiscarded
				}
				if loaded {
					break
				}
			}
			m.sf.event(port.FocusEvent{Focused: true}) // a delivery during the look
		}
		return func() {
			shutHook = nil
			slow.armed.Store(false)
			m.ed.opts.OnCloseOutcome = was
			if after != nil {
				after(m)
			}
		}
	})
	mu.Lock()
	defer mu.Unlock()
	return slices.Clone(told), at, err, trace
}

// TestZZH13Seed117DiscardLookSlow: a close answered Discard all goes
// through, even when the disk is slow to give the discarded file back
// (h13s117Forced). It fails: the close is refused while it waits on its own
// discard's reload (known bug, not accepted, notes/KNOWN-LIMITS.md; skipped
// by name in zz_skips_test.go). The model must hold either way (the
// front's ruling of 2026-12-08: the words were dropped by choice).
func TestZZH13Seed117DiscardLookSlow(t *testing.T) {
	if !testing.Short() {
		t.Skip("a forced order of seed 117's; the full run plays seeds unforced")
	}
	told, at, err, trace := h13s117Forced(t, nil)
	if err != nil {
		t.Fatalf("seed 117 forced, step %d: %v\ntold at 588: %+v\n%s", at, err, told, strings.Join(trace[max(0, len(trace)-2):], "\n"))
	}
	for _, o := range told {
		if o.Kind == CloseRefused {
			t.Fatalf("the close answered Discard all was refused at 588: %+v", o)
		}
	}
}
