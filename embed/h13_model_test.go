package embed

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// h13 model test: random sequences of the person's typing, saves (that
// land, fail, hang, or answer "unknown"), changes on disk and their merge,
// discards, reopens, Sleep and wake, Close and New, checked after every
// step against a plain reference model of the words: what each file must
// hold on disk and what the host must be told. Words are token lines
// ("// tN"), so the model needs no merge of its own.
//
//   (A) a file whose words are not all on disk is Dirty and in Unsaved;
//   (B) discarded words never reach the disk, by any path;
//   (C) after Close, a file whose words are not all on disk is named in
//       Unsaved and Err is set;
//   (D) Sleep succeeds only when every word is on disk;
//   (E) no word is lost: each is in its open document or on disk (or its
//       file was named at Close);
//   (T) a typed word is in the buffer of the file whose editor has the
//       keys, or the editor said where it went (a refusal in the strip, or
//       the close modal taking the keys); never dropped with no sign.
//
// Seeds are reproducible; a failure prints its seed and its shortest
// failing step list. -short runs a few seeds; the full run 300 x 600.
// What the seed does not decide is kept out of the words: each step waits
// for its own Opens to end (show), so none lands at a later step and the
// keys are where the step put them (seed 43, step 410: an Open of b.go
// still under way from step 406 landed after its tab closed and showed it
// with the keys on the review, which refused the word typed next). The
// timing of saves, merges and frames still varies; the words do not.

type h13Op struct {
	kind string // type save fail hang unknown disk discard reopen sleep close ... reload undiscard
	file string
}

func (o h13Op) String() string { return o.kind + " " + o.file }

var h13Files = []string{"a.go", "b.go", "c.go"}

func h13Ops(seed int64, n int) []h13Op {
	rng := rand.New(rand.NewSource(seed))
	kinds := []string{"type", "type", "type", "save", "save", "fail", "hang", "unknown", "disk", "discard", "discard", "reopen", "sleep",
		"close", "close", "saveall", "discardall", "dtsave", "dtdiscard", "land", "reload", "undiscard"}
	ops := make([]h13Op, n)
	for i := range ops {
		ops[i] = h13Op{kinds[rng.Intn(len(kinds))], h13Files[rng.Intn(len(h13Files))]}
	}
	return ops
}

// h13Store is the model's disk: each file's next write lands, fails,
// hangs (until the editor that made it has closed) or answers unknown.
type h13Store struct {
	*memStore
	mu     sync.Mutex
	next   map[string]string
	hold   chan struct{}
	now    atomic.Int32 // writes hung now
	inside atomic.Int32 // hung writes not returned yet (released ones landing)
	// The disk's writes, tracked (R106): entries counts the calls of
	// Replace as each enters the store, and log keeps every write that
	// landed, with the entry it made and what the file held just before.
	entries uint64
	log     []h13Write
}

// h13Write is one write that landed on the model's disk.
type h13Write struct {
	name, content, before string
	entry                 uint64 // the Replace call's place among the entries
}

// entered is how many Replace calls have entered the store so far: those
// the store already holds at a discard.
func (s *h13Store) entered() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entries
}

// writes is the writes landed since the first n.
func (s *h13Store) writes(n int) []h13Write {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.log[n:])
}

func (s *h13Store) Replace(ctx context.Context, name string, e filestore.Expect, h filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	mode := s.next[name]
	delete(s.next, name)
	hold := s.hold
	s.entries++
	entry := s.entries
	if mode == "hang" {
		s.inside.Add(1)
	}
	s.mu.Unlock()
	switch mode {
	case "fail":
		return filestore.Result{}, errors.New("model: the disk refuses it")
	case "unknown":
		return filestore.Result{}, filestore.ErrUnknownOutcome
	case "hang":
		defer s.inside.Add(-1)
		s.now.Add(1)
		<-hold
		s.now.Add(-1)
	}
	s.mu.Lock() // the write and its record, one step: the log is the disk's history
	defer s.mu.Unlock()
	before := s.memStore.get(name)
	res, err := s.memStore.Replace(ctx, name, e, h, b, o)
	if err == nil {
		s.log = append(s.log, h13Write{name: name, content: string(b), before: before, entry: entry})
	}
	return res, err
}

// release lets the hung writes go and waits for them (an editor closed).
func (s *h13Store) release() {
	s.mu.Lock()
	close(s.hold)
	s.hold = make(chan struct{})
	s.mu.Unlock()
	for end := time.Now().Add(2 * time.Second); s.inside.Load() > 0 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
}

type h13Run struct {
	t         testing.TB
	st        *h13Store
	dir       string
	ed        *Editor
	sf        *fakeSurface
	n         int
	words     map[string][]string // the person's words of each file, not discarded
	discarded map[string]bool
	// discardedAt: each discarded word's discard, as the store's entry
	// count then (writes it already held may still land the word)
	discardedAt map[string]uint64
	logSeen     int               // the store's writes checked so far
	landed      map[string]string // word -> file: owed words seen on disk, which no write may take off it again
	// unsavedSince: a file discarded with no save of it asked since: no
	// save of it is live, so it never shows "saved" (a retired save never
	// does, R106)
	unsavedSince map[string]bool
	// ghostTook: file -> discarded words its buffer took in whole from the
	// disk (an open, a reload, a discard's reload) while the editor said
	// the ghost note for it (R106: reopen/reload with a retired save's
	// bytes is said, not refused). (H) exempts them (manager ruling
	// 2026-11-26, option (a), seed 182) while the buffer keeps them.
	ghostTook map[string]map[string]bool
	// ghostAsked: file -> disk bytes whose ghost landing the editor already
	// asked about (the conflict question with the ghost reason). The book
	// lets that record go once asked (R106), so a later reload of the same
	// bytes says no note; (H) exempts what it takes in (manager ruling
	// 2026-11-27, option (a'), seed 182; the front holds the residual).
	ghostAsked     map[string]map[string]bool
	outcomes       chan CloseOutcome // RequestClose's
	ln             *inproc.Listener  // the control socket (dt save-all, dt discard-all)
	dt             *wire.Client
	rng            *rand.Rand // a close's answer, a race's timing: from the seed
	showTimeouts   int
	settleTimeouts int
	store          filestore.Store // the editor's store; nil: st (a test may wrap it)
	// opens: the Opens this run asked of the current editor, by file, and
	// the outcomes it reported (EvOpened, EvOpenFailed): every Open that
	// returns nil ends with exactly one (Editor.Open)
	opens *h13Opens
	// Where the model has put the keys, by its own steps (typeWord holds
	// the editor to it): "" is the editor of the file its last show brought
	// to the front; keysAt "review" only after a step of the model's that
	// put them there; modalUp while a close modal the model opened is not
	// answered (closeR95).
	keysAt  string
	modalUp bool
	// showBad: shows whose Open ended failed or as a tab only (the model
	// never asks for either): each fails the run (timeoutErr)
	showBad []string
}

// h13Opens counts one editor's Opens and their outcomes, by file, and the
// notes it said (EvNote's State.Note, in order).
type h13Opens struct {
	mu           sync.Mutex
	asked, ended map[string]int
	last         map[string]Event // each file's newest outcome
	notes        []string
}

// notesSince is the notes said from the n-th on.
func (o *h13Opens) notesSince(n int) []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.notes[min(n, len(o.notes)):])
}

func (o *h13Opens) noteCount() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.notes)
}

func (o *h13Opens) ask(f string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.asked[f]++
	return o.asked[f]
}

func (o *h13Opens) endedAll(f string, n int) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.ended[f] >= n
}

func (m *h13Run) full(f string) string { return "/mem/ws/" + f }

func (m *h13Run) open() error {
	mk := &fakeMaker{}
	m.outcomes = make(chan CloseOutcome, 8)
	out := m.outcomes
	opens := &h13Opens{asked: map[string]int{}, ended: map[string]int{}, last: map[string]Event{}}
	m.opens = opens
	var store filestore.Store = m.st
	if m.store != nil {
		store = m.store
	}
	ed, err := newEditor(Options{Root: "/mem/ws", Store: store, StateDir: m.dir, CloseWait: 300 * time.Millisecond,
		OnCloseOutcome: func(o CloseOutcome) { out <- o },
		OnEvent: func(ev Event) {
			opens.mu.Lock()
			defer opens.mu.Unlock()
			switch ev.Kind {
			case EvOpened, EvOpenFailed:
				opens.ended[ev.Path]++
				opens.last[ev.Path] = ev
			case EvNote:
				opens.notes = append(opens.notes, ev.State.Note)
			}
		}}, mk.make)
	if err != nil {
		return err
	}
	// The host's order: Serve before Attach (Attach may reopen the
	// session from StateDir, an Open; with the release no longer waiting,
	// StateDir is free at once).
	m.n++
	m.ln, m.dt = inproc.Listen(fmt.Sprintf("h13-%p-%d", m, m.n)), nil
	if err := ed.Serve(context.Background(), m.ln, ServeOptions{Workspace: "h13"}); err != nil {
		return err
	}
	if err := ed.Attach(1); err != nil {
		return err
	}
	m.ed, m.sf = ed, mk.last()
	m.sf.runFrame()
	return nil
}

// client is dt's connection (made once a file is open: Serve answers then).
func (m *h13Run) client() *wire.Client {
	if m.dt != nil {
		return m.dt
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rw, err := m.ln.Dial(ctx)
	if err != nil {
		return nil
	}
	c, err := wire.NewClient(ctx, rw, wire.Options{Peer: "h13 dt", Workspace: wire.Workspace{ID: "h13"}})
	if err != nil {
		rw.Close()
		return nil
	}
	m.dt = c
	return c
}

// offAll is every word not on disk, by file.
func (m *h13Run) offAll() map[string][]string {
	out := map[string][]string{}
	for _, f := range h13Files {
		if off := m.offDisk(f); len(off) > 0 {
			out[f] = off
		}
	}
	return out
}

// saved checks a save's results against the words each file had when it
// began: a file said saved holds every one of them on disk.
func (m *h13Run) saved(before map[string][]string, path string, outcome string) error {
	if outcome != "saved" {
		return nil
	}
	d := m.disk(path)
	for _, w := range before[path] {
		if !strings.Contains(d, w+"\n") {
			return fmt.Errorf("(F) %s said saved, yet its word %q is not on disk", path, w)
		}
	}
	return nil
}

// h13Sample is the disk and the store's entry count taken just BEFORE a
// discard (review round 2: sampled after it, a write that began between the two
// was taken for one the store already held).
type h13Sample struct {
	at   uint64
	disk map[string]string
}

func (m *h13Run) sample() h13Sample {
	b := h13Sample{at: m.st.entered(), disk: map[string]string{}}
	for _, f := range h13Files {
		b.disk[f] = m.disk(f)
	}
	return b
}

// discardedBehind is a discard of path's words in before that are not on
// disk (R95/R97/R106, the one rule for every discard: the modal's, a
// host's DiscardAll, dt discard-all, a close's Discard all): each is
// discarded, and no write that begins after it may put it on the disk.
// The only forgiveness: a write the store already held when the discard
// came (a Replace call already entered, R106's residual) may still land
// it (check, the log). Words typed after a discard are new text, owed as
// any other: nothing forgives them.
func (m *h13Run) discardedBehind(path string, before map[string][]string, b h13Sample) {
	d, at := b.disk[path], b.at
	gone := map[string]bool{}
	for _, w := range before[path] {
		if strings.Contains(d, w+"\n") {
			continue
		}
		gone[w] = true
		m.discarded[w], m.discardedAt[w] = true, at
	}
	m.unsavedSince[path] = true
	m.words[path] = slices.DeleteFunc(m.words[path], func(w string) bool { return gone[w] })
}

func (m *h13Run) onWS(fn func(ws *ui.Workspace, h port.Host)) {
	m.sf.on(func(_ port.Client, h port.Host) {
		if ws := m.ed.cl.ws.Load(); ws != nil {
			defer ws.EnterUI()()
			fn(ws, h)
		}
	})
}

// settle waits until nothing runs on any file but hung writes, and a few
// frames have run.
func (m *h13Run) settle() {
	settled := false
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		busy := false
		m.onWS(func(ws *ui.Workspace, _ port.Host) {
			for _, f := range h13Files {
				if d := ws.DocumentOf(f); d != nil && d.Busy() && !(d.CloseState().Flight == view.FlightSave && m.st.now.Load() > 0) { // a hung save stays
					busy = true
				}
			}
		})
		if !busy {
			settled = true
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !settled {
		m.settleTimeouts++
	}
	for range 4 {
		m.sf.on(func(port.Client, port.Host) {})
		time.Sleep(2 * time.Millisecond)
	}
}

// show opens f and waits until its Open has ended (shown, a tab only, or
// failed) and f is on screen. Waiting for the path alone returned at once
// when f was on screen already, its Open still under way: one that landed
// at a later step (after a cmd-W, a type) moved the screen and the keys
// behind the model's back (seed 43). An Open waited for is also over before
// the step's Esc (discard), so no Esc of the model's cancels one.
func (m *h13Run) show(f string) bool {
	n := m.opens.ask(f)
	if err := m.ed.Open(f, Lines{}); err != nil { // no selection: typing never replaces a word
		m.opens.mu.Lock()
		m.opens.asked[f]-- // no outcome comes for an Open that returned an error
		m.opens.mu.Unlock()
		return false
	}
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		m.sf.runFrame()
		if m.opens.endedAll(f, n) {
			// its outcome: shown in front (EvOpened, not Background) is the
			// only success; failed or a tab only is a show that did not show
			m.opens.mu.Lock()
			ev := m.opens.last[f]
			m.opens.mu.Unlock()
			if ev.Kind != EvOpened || ev.Background {
				m.showBad = append(m.showBad, fmt.Sprintf("%s: %v background %v err %v", f, ev.Kind, ev.Background, ev.Err))
				return false
			}
			if m.ed.State().Path == f {
				m.keysAt = "" // shown in front: the keys are its editor's
				return true
			}
		}
		time.Sleep(time.Millisecond)
	}
	m.showTimeouts++
	return false
}

// h13ReviewRefusal is what the editor says of a key typed with the keys on
// the review pane (ui's textRouter.ReplaceText): read-only, said.
const h13ReviewRefusal = "Review is read-only"

// h13KeysAt is where the editor has the keys for typing into f now: "file"
// (the file pane with f's document shown), "review", "modal", "empty
// pane", or another pane's name. UI goroutine.
func h13KeysAt(ws *ui.Workspace, f string) string {
	d := ws.DocumentOf(f)
	switch {
	case ws.CloseModalOpen():
		return "modal"
	case ws.DropsText():
		return "empty pane"
	case ws.Focus() == "review":
		return "review"
	case ws.Focus() == "file" && d != nil && ws.Document() == d:
		return "file"
	case ws.Focus() == "file":
		return "another file" // never "file": that is f's editor only
	}
	return ws.Focus()
}

// typeWord types a new word at the top of f (T). Where the keys are is the
// model's to know (keysAt, modalUp), from its own steps; the editor must
// agree before the word is typed, else the step fails naming both. Then:
//   - f's editor (after a show that brought f to the front, no modal of the
//     model's up): the buffer takes the word (its text has it; a merge of a
//     change on disk may move the revision too, so the text is what is
//     held to); the word is the person's, owed to the disk;
//   - the review, put there by a step of the model's: the editor says
//     h13ReviewRefusal for this word (the notes said after the model's own
//     line, or the strip now) and the buffer does not take it; no one's;
//   - the close modal the model opened and has not answered: it takes all
//     input (R95), the buffer does not take the word, the modal stays up.
//
// A word neither taken nor refused fails: a keystroke dropped with no sign.
// The editor's other places for keys the model never reaches, so they are
// no case here (each fails as a disagreement if seen): a read-only file
// (every file is the model's text, always writable), the R84 hold (keys on
// no pane, Focus says "file"; it says "Input ignored"), a review that edits
// in excerpts (the model opens no multibuffer), a box or the Keys tab.
func (m *h13Run) typeWord(f string) error {
	m.n++
	w := fmt.Sprintf("// t%d", m.n)
	mark := fmt.Sprintf("h13: typing t%d", m.n)
	want := "file"
	switch {
	case m.modalUp:
		want = "modal"
	case m.keysAt != "":
		want = m.keysAt
	}
	var got string
	notes0 := m.opens.noteCount()
	m.onWS(func(ws *ui.Workspace, _ port.Host) {
		got = h13KeysAt(ws, f)
		ws.Say(mark)
	})
	if got != want {
		return fmt.Errorf("(T) %q into %s: the model has the keys on %s, the editor on %s; now %s", w, f, want, got, m.states())
	}
	m.sf.key(port.KeyUp, port.ModCmd)
	m.sf.typeText(w + "\n")
	held := func() (took, modal bool, note string) {
		m.onWS(func(ws *ui.Workspace, _ port.Host) {
			if d := ws.DocumentOf(f); d != nil {
				took = strings.Contains(d.Buf.Snapshot().Text().String(), w+"\n")
			}
			modal, note = ws.CloseModalOpen(), ws.Message()
		})
		return took, modal, note
	}
	took, modal, note := held()
	switch want {
	case "file":
		if took {
			m.words[f] = append(m.words[f], w)
			return nil
		}
	case "review":
		// the refusal, said after the model's own line: by the notes the
		// host was told (a later note may have replaced it in the strip),
		// or in the strip now; a frame or two for the notes to be told
		refused := func() bool {
			if note == h13ReviewRefusal {
				return true
			}
			ns := m.opens.notesSince(notes0)
			at := slices.Index(ns, mark)
			return at >= 0 && slices.Contains(ns[at+1:], h13ReviewRefusal)
		}
		for end := time.Now().Add(time.Second); !took && !refused() && time.Now().Before(end); {
			m.sf.runFrame()
			time.Sleep(time.Millisecond)
			took, modal, note = held()
		}
		if !took && refused() {
			return nil
		}
	case "modal":
		if !took && modal {
			return nil
		}
	}
	return fmt.Errorf("(T) %q typed into %s with the keys on %s: in its buffer %v, modal %v, note %q, notes %q; now %s",
		w, f, want, took, modal, note, m.opens.notesSince(notes0), m.states())
}

func (m *h13Run) timeoutErr() error {
	if m.showTimeouts > 0 || m.settleTimeouts > 0 {
		return fmt.Errorf("model timeout (show=%d, settle=%d)", m.showTimeouts, m.settleTimeouts)
	}
	if len(m.showBad) > 0 {
		return fmt.Errorf("(T) an Open of the model's did not show its file in front: %v", m.showBad)
	}
	return nil
}

func (m *h13Run) disk(f string) string { return m.st.get(m.full(f)) }

func (m *h13Run) text(f string) (string, bool) {
	var s string
	var ok bool
	m.onWS(func(ws *ui.Workspace, _ port.Host) {
		if d := ws.DocumentOf(f); d != nil {
			s, ok = d.Buf.Snapshot().Text().String(), true
		}
	})
	return s, ok
}

func (m *h13Run) offDisk(f string) []string {
	var out []string
	d := m.disk(f)
	for _, w := range m.words[f] {
		if !strings.Contains(d, w+"\n") {
			out = append(out, w)
		}
	}
	return out
}

// states is each open file's close state and status now, for a failure.
func (m *h13Run) states() string {
	var out []string
	m.onWS(func(ws *ui.Workspace, _ port.Host) {
		for _, f := range h13Files {
			if d := ws.DocumentOf(f); d != nil {
				_, why := d.Status()
				out = append(out, fmt.Sprintf("%s %+v modified %v %q", f, d.CloseState(), d.Modified(), why))
			}
		}
	})
	return fmt.Sprintf("%v Unsaved %v", out, m.ed.Unsaved())
}

// h13GhostQuestion is the conflict question's reason for a ghost landing
// (view's ghostWhy).
const h13GhostQuestion = "holds the text of a save that was discarded or superseded"

// h13NoteGhost records, for one open file, the discarded words its buffer
// took in from the disk while the ghost was said (said: the editor shows
// the ghost note, manager ruling 2026-11-26 (a); or these disk bytes'
// ghost landing was already asked about, ruling 2026-11-27 (a'), seed 182).
// A word the buffer no longer holds loses its exemption: if it comes back
// unsaid, (H) fails again.
func h13NoteGhost(text, disk string, said bool, discarded, took map[string]bool) {
	for w := range took {
		if !strings.Contains(text, w+"\n") {
			delete(took, w)
		}
	}
	if !said {
		return
	}
	for w := range discarded {
		if strings.Contains(text, w+"\n") && strings.Contains(disk, w+"\n") {
			took[w] = true
		}
	}
}

// h13RuleH is (H)'s buffer half for one open file: a discarded word is in
// no buffer unless the disk holds it (a write the store already held,
// R106's residual, taken in whole) or the buffer took it in from a ghost
// that was said (took, h13NoteGhost; manager rulings (a) and (a')).
func h13RuleH(f, text, disk string, discarded, took map[string]bool) error {
	for w := range discarded {
		if strings.Contains(text, w+"\n") && !strings.Contains(disk, w+"\n") && !took[w] {
			return fmt.Errorf("(H) %s's buffer holds %q, discarded and on no disk", f, w)
		}
	}
	return nil
}

// check is (A), (B) and (E) after a step.
func (m *h13Run) check() error {
	unsaved, dirty := m.ed.Unsaved(), m.ed.State().Dirty
	// (B) by the disk's history: no write that began after a word's discard
	// put it on the disk (one the store already held may: R106's residual)
	ws := m.st.writes(m.logSeen)
	m.logSeen += len(ws)
	for _, x := range ws {
		for w := range m.discarded {
			if x.entry > m.discardedAt[w] && strings.Contains(x.content, w+"\n") && !strings.Contains(x.before, w+"\n") {
				return fmt.Errorf("(B) %s: a write that began after %q was discarded put it on the disk", x.name, w)
			}
		}
	}
	// (H) a discarded word is in no buffer unless the disk holds it (a write
	// the store already held, R106's residual, taken in whole); a file
	// discarded with no save asked since never shows "saved"
	for _, f := range h13Files {
		text, open := m.text(f)
		if !open {
			continue
		}
		var note, why string
		m.onWS(func(ws *ui.Workspace, _ port.Host) {
			if d := ws.DocumentOf(f); d != nil {
				note = d.GhostNote()
				_, why = d.Status()
			}
		})
		if m.ghostTook[f] == nil {
			m.ghostTook[f], m.ghostAsked[f] = map[string]bool{}, map[string]bool{}
		}
		if strings.Contains(why, h13GhostQuestion) {
			m.ghostAsked[f][m.disk(f)] = true
		}
		h13NoteGhost(text, m.disk(f), note != "" || m.ghostAsked[f][m.disk(f)], m.discarded, m.ghostTook[f])
		if err := h13RuleH(f, text, m.disk(f), m.discarded, m.ghostTook[f]); err != nil {
			return fmt.Errorf("%w; now %s", err, m.states())
		}
		if m.unsavedSince[f] {
			var st view.SaveState
			m.onWS(func(ws *ui.Workspace, _ port.Host) {
				if d := ws.DocumentOf(f); d != nil {
					st, _ = d.Status()
				}
			})
			if st == view.SaveSaved {
				return fmt.Errorf("(H) %s shows saved, discarded with no save asked since (a retired save); now %s", f, m.states())
			}
		}
	}
	for _, f := range h13Files {
		d := m.disk(f)
		for _, w := range m.words[f] {
			if strings.Contains(d, w+"\n") {
				m.landed[w] = f
			} else if m.landed[w] == f {
				return fmt.Errorf("(B) %s: %q reached the disk and a later write took it off (a stale save over a newer file)", f, w)
			}
		}
		off := m.offDisk(f)
		if len(off) == 0 {
			continue
		}
		if !slices.Contains(unsaved, f) || !dirty {
			return fmt.Errorf("(A) %s's words %v are not on disk, yet Unsaved %v Dirty %v; now %s", f, off, unsaved, dirty, m.states())
		}
		text, open := m.text(f)
		for _, w := range off {
			if !open || !strings.Contains(text, w+"\n") {
				var all []string
				for _, g := range h13Files {
					tx, _ := m.text(g)
					all = append(all, fmt.Sprintf("%s buffer %q disk %q", g, tx, m.disk(g)))
				}
				return fmt.Errorf("(E) %q of %s is neither on disk nor in its document (open %v)\n%s", w, f, open, strings.Join(all, "\n"))
			}
		}
	}
	return nil
}

// closed is after a close: Done, the hung writes land, and every word
// still not on disk is a loss nobody chose: (C).
func (m *h13Run) closed() error {
	<-m.ed.Done()
	if m.dt != nil {
		m.dt.Close()
	}
	m.st.release()
	for _, f := range h13Files {
		if off := m.offDisk(f); len(off) > 0 {
			return fmt.Errorf("(C) the editor closed and %s's words %v are on no disk and in no editor, discarded by no one", f, off)
		}
	}
	return nil
}

// waitModal drives UI frames until ws.CloseModalOpen() matches want or 2s elapses.
func (m *h13Run) waitModal(want bool) bool {
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		m.sf.runFrame()
		var open bool
		m.onWS(func(ws *ui.Workspace, _ port.Host) { open = ws.CloseModalOpen() })
		if open == want {
			return true
		}
		time.Sleep(time.Millisecond)
	}
	return false
}

// closeR95 is a close as R95 has it: a plain Close refuses while words are
// off disk; RequestClose asks (the stand-in modal, answered by the seed),
// and its outcome is checked against the model.
func (m *h13Run) closeR95() (bool, error) {
	m.settle()
	before := m.offAll()
	err := m.ed.Close()
	if err == nil {
		if len(before) > 0 {
			return true, fmt.Errorf("(C) Close closed with words not on disk: %v", before)
		}
		return true, m.closed()
	}
	if !errors.Is(err, ErrUnsaved) {
		return false, fmt.Errorf("(G) Close refused with %v, not ErrUnsaved, after settling", err)
	}
	m.ed.RequestClose()
	if !m.waitModal(true) {
		return false, fmt.Errorf("(G) RequestClose with files not clean opened no close modal")
	}
	m.modalUp = true // the model's own, until it answers (each way out of here answers it)
	defer func() { m.modalUp = false }()
	choice := []ui.CloseChoice{ui.ChooseSaveAll, ui.ChooseSaveAll, ui.ChooseDiscardAll, ui.ChooseCancel}[m.rng.Intn(4)]
	if choice == ui.ChooseSaveAll {
		for _, f := range h13Files {
			m.unsavedSince[f] = false
		}
	}
	promptBack := false // Discard all's check failed: the prompt asks again, nothing dropped
	// look is each file's revision, whether the prompt names it (not clean),
	// and whether it is unsaved
	type look struct {
		rev            buffer.Rev
		named, unsaved bool
	}
	looks := func() map[string]look {
		out := map[string]look{}
		m.onWS(func(ws *ui.Workspace, _ port.Host) {
			for _, f := range ws.CloseStates() {
				out[f.Path] = look{f.Doc.Buf.Snapshot().Rev(), !f.Clean(), f.Unsaved()}
			}
		})
		return out
	}
	answer := func(c ui.CloseChoice) (CloseOutcome, error) {
		atAnswer := looks()
		m.onWS(func(ws *ui.Workspace, _ port.Host) { ws.TestAnswerCloseModal(c) })
		if c != ui.ChooseDiscardAll {
			select {
			case o := <-m.outcomes:
				return o, nil
			case <-time.After(10 * time.Second):
				return CloseOutcome{}, fmt.Errorf("(G) no outcome after answering %d", c)
			}
		}
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
			select {
			case o := <-m.outcomes:
				return o, nil
			case <-time.After(5 * time.Millisecond):
			}
			m.sf.runFrame()
			var open bool
			m.onWS(func(ws *ui.Workspace, _ port.Host) { open = ws.CloseModalOpen() })
			if open {
				// a prompt that comes back needs a cause: a file the prompt
				// named changed since the answer, a file turned unsaved since,
				// or an apply holding the gate; the model makes none of them
				// between its answer and the close's check
				cause := len(m.ed.cl.gate.g.Holding()) > 0
				for f, now := range looks() {
					was, ok := atAnswer[f]
					cause = cause || ok && was.named && now.rev != was.rev || now.unsaved && !(ok && was.unsaved)
				}
				if !cause {
					m.onWS(func(ws *ui.Workspace, _ port.Host) { ws.TestAnswerCloseModal(ui.ChooseCancel) })
					return CloseOutcome{}, fmt.Errorf("(G) Discard all's prompt came back with no cause (no file changed since the answer, no apply holding the gate)")
				}
				promptBack = true
				m.onWS(func(ws *ui.Workspace, _ port.Host) { ws.TestAnswerCloseModal(ui.ChooseCancel) })
				select {
				case o := <-m.outcomes:
					return o, nil
				case <-time.After(10 * time.Second):
					return CloseOutcome{}, fmt.Errorf("(G) no outcome after the prompt came back and was cancelled")
				}
			}
		}
		return CloseOutcome{}, fmt.Errorf("(G) no outcome after answering %d", c)
	}
	disks := map[string]string{}
	for _, f := range h13Files {
		disks[f] = m.disk(f)
	}
	b := m.sample() // before the answer: a Discard all is the discard
	o, err := answer(choice)
	if err != nil {
		return false, err
	}
	if choice == ui.ChooseCancel || promptBack {
		for _, f := range h13Files {
			if d := m.disk(f); d != disks[f] {
				return false, fmt.Errorf("(G) Cancel wrote %s: %q, was %q", f, d, disks[f])
			}
		}
	}
	if o.Kind == CloseSaveFailed && choice == ui.ChooseDiscardAll {
		// Discard all ends the prompt in its own delivery (the close model,
		// 2026-12-10): it never says a file is left
		return false, fmt.Errorf("(G) Discard all said CloseSaveFailed, left %+v", o.Left)
	}
	if o.Kind == CloseSaveFailed { // the modal stays: give up on what is left
		var text string
		m.onWS(func(ws *ui.Workspace, _ port.Host) { text = ws.ModalText() })
		left := map[string]bool{}
		for _, r := range o.Left {
			left[r.Path] = true
			if !strings.Contains(text, r.Path+" not ") || r.Why != "" && !strings.Contains(text, r.Why) {
				return false, fmt.Errorf("(G) the modal does not name %s with why (%q) after %v: %q", r.Path, r.Why, choice, text)
			}
		}
		for _, f := range h13Files {
			if !left[f] {
				if err := m.saved(before, f, "saved"); err != nil {
					return false, err
				}
			}
		}
		if o, err = answer(ui.ChooseCancel); err != nil {
			return false, err
		}
		return false, nil
	}
	switch o.Kind {
	case CloseCancelled, CloseRefused:
		return false, nil
	case ClosedSaved:
		for f := range before {
			if err := m.saved(before, f, "saved"); err != nil {
				return true, err
			}
		}
	case ClosedDiscarded:
		for f := range before {
			m.discardedBehind(f, before, b)
		}
	}
	return true, m.closed()
}

func (m *h13Run) step(o h13Op) error {
	full := m.full(o.file)
	switch o.kind {
	case "type":
		if !m.show(o.file) {
			return fmt.Errorf("(T) type %s: its show did not bring it to the front (%v); now %s", o.file, m.showBad, m.states())
		}
		if err := m.typeWord(o.file); err != nil {
			return err
		}
	case "save":
		if m.show(o.file) {
			m.sf.spec("cmd-S")
			m.unsavedSince[o.file] = false
		}
	case "fail", "hang", "unknown":
		m.st.mu.Lock()
		m.st.next[full] = o.kind
		m.st.mu.Unlock()
		return nil
	case "disk":
		m.n++
		m.st.set(full, m.disk(o.file)+fmt.Sprintf("// agent %d\n", m.n))
		m.ed.FileChanged(o.file)
	case "discard":
		if !m.show(o.file) {
			return nil
		}
		m.ed.Run(CmdTabClose)
		var at port.Point
		var ok bool
		for range 50 {
			var modalUp bool
			m.sf.runFrame()
			m.onWS(func(ws *ui.Workspace, _ port.Host) {
				at, ok = ws.ModalButton(1) // the close modal's Discard all (R95)
				modalUp = ws.CloseModalOpen()
			})
			// CmdTabClose opens the modal synchronously in the same frame (handled
			// inside the runFrame above), so if !modalUp the close was clean or
			// refused and no modal will arrive on later ticks.
			if ok || !modalUp {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if !ok {
			// no Open of the model's is under way here (show waited for its
			// own), so this Esc cancels none: it is the model's, not a race
			m.sf.key(port.KeyEscape, 0)
			if off := m.offDisk(o.file); len(off) > 0 {
				// no modal: only a refused close (the last open file) may
				// leave words off disk, and then its document keeps them
				text, open := m.text(o.file)
				for _, w := range off {
					if !open || !strings.Contains(text, w+"\n") {
						return fmt.Errorf("(G) cmd-W on %s with words off disk %v opened no close modal and kept nothing (open %v)", o.file, off, open)
					}
				}
			}
			break
		}
		gone := m.offDisk(o.file)
		b := m.sample() // before the click: the discard
		m.sf.event(port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: at, Clicks: 1})
		m.sf.event(port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: at})
		// forgiven only once the modal is seen closed: a click that did not
		// end it discarded nothing (review round 3)
		if !m.waitModal(false) {
			m.onWS(func(ws *ui.Workspace, _ port.Host) { ws.TestAnswerCloseModal(ui.ChooseCancel) })
			break
		}
		m.discardedBehind(o.file, map[string][]string{o.file: gone}, b) // the one rule of every discard
	case "reopen":
		m.show(o.file)
	case "sleep":
		m.settle()
		var off []string
		for _, f := range h13Files {
			off = append(off, m.offDisk(f)...)
		}
		err := m.ed.Sleep()
		if err == nil && len(off) > 0 {
			return fmt.Errorf("(D) Sleep succeeded with words not on disk: %v", off)
		}
		if err != nil {
			break
		}
		if err := m.closed(); err != nil {
			return err
		}
		return m.open()
	case "close":
		done, err := m.closeR95()
		if err != nil || !done {
			if err == nil {
				m.settle()
				err = m.check()
			}
			return err
		}
		if err := m.open(); err != nil {
			return err
		}
		for _, f := range h13Files {
			m.show(f)
		}
		return nil
	case "land":
		m.st.release()
	case "reload":
		// the person reloads from disk: the words it drops are theirs to
		// drop (a discard), only those it did drop (it is refused while a
		// save runs, then nothing is dropped)
		if !m.show(o.file) {
			return nil
		}
		m.settle()
		before := m.offDisk(o.file)
		b := m.sample()
		m.onWS(func(ws *ui.Workspace, _ port.Host) {
			if d := ws.DocumentOf(o.file); d != nil {
				d.Reload()
			}
		})
		m.settle()
		text, _ := m.text(o.file)
		var gone []string
		for _, w := range before {
			if !strings.Contains(text, w+"\n") {
				gone = append(gone, w)
			}
		}
		if len(gone) > 0 {
			m.discardedBehind(o.file, map[string][]string{o.file: gone}, b)
		}
	case "undiscard":
		// a multibuffer taking the open document (a search, a review) ends
		// a discard standing, and touches nothing else (review N1, N2)
		m.onWS(func(ws *ui.Workspace, _ port.Host) {
			if d := ws.DocumentOf(o.file); d != nil {
				d.Undiscard()
			}
		})
	case "saveall", "dtsave":
		before := m.offAll()
		for _, f := range h13Files {
			m.unsavedSince[f] = false
		}
		type res struct{ path, outcome string }
		var got []res
		done := make(chan struct{})
		go func() { // racing the typing below
			defer close(done)
			if o.kind == "saveall" {
				rs, _ := m.ed.SaveAll(context.Background())
				for _, r := range rs {
					got = append(got, res{r.Path, r.Outcome.String()})
				}
				return
			}
			if c := m.client(); c != nil {
				rs, _ := c.Files(context.Background(), wire.FilesRequest{Do: "save-all"})
				for _, r := range rs {
					got = append(got, res{r.Path, r.Outcome})
				}
			}
		}()
		var typeErr error
		if m.rng.Intn(2) == 0 { // a word typed while it saves: newer, not promised
			if m.show(o.file) {
				typeErr = m.typeWord(o.file)
			} else {
				typeErr = fmt.Errorf("(T) %s %s: its show did not bring it to the front (%v)", o.kind, o.file, m.showBad)
			}
		}
		<-done
		if typeErr != nil {
			return typeErr
		}
		for _, r := range got {
			if err := m.saved(before, r.path, r.outcome); err != nil {
				return err
			}
		}
	case "discardall", "dtdiscard":
		m.settle()
		before := m.offAll()
		b := m.sample() // before the discard
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if o.kind == "discardall" {
			rs, _ := m.ed.DiscardAll(ctx)
			for _, r := range rs {
				if r.Outcome == FileDiscarded { // a timed-out discard is forgiven nothing (review round 3)
					m.discardedBehind(r.Path, before, b)
				}
			}
		} else if c := m.client(); c != nil {
			rs, _ := c.Files(ctx, wire.FilesRequest{Do: "discard-all"})
			for _, r := range rs {
				if r.Outcome == "discarded" {
					m.discardedBehind(r.Path, before, b)
				}
			}
		}
		cancel()
	}
	m.settle()
	return m.check()
}

// h13Play runs ops on a fresh disk; it returns the step that failed and why.
func h13Play(t testing.TB, ops []h13Op) (int, error) {
	files := map[string]string{}
	for _, f := range h13Files {
		files["/mem/ws/"+f] = "package x\n\nvar " + strings.TrimSuffix(f, ".go") + " = 0\n"
	}
	dir, err := os.MkdirTemp("", "h13-")
	if err != nil {
		return 0, err
	}
	m := &h13Run{t: t, st: &h13Store{memStore: newMemStore(files), next: map[string]string{}, hold: make(chan struct{})},
		dir: dir, words: map[string][]string{}, discarded: map[string]bool{}, discardedAt: map[string]uint64{}, landed: map[string]string{},
		unsavedSince: map[string]bool{}, ghostTook: map[string]map[string]bool{}, ghostAsked: map[string]map[string]bool{}}
	if err := m.open(); err != nil {
		os.RemoveAll(dir)
		return 0, err
	}
	defer func() {
		m.ed.CloseDiscard()
		<-m.ed.Done()
		m.st.release()
		os.RemoveAll(dir)
	}()
	for _, f := range h13Files {
		m.show(f)
	}
	if err := m.timeoutErr(); err != nil {
		return 0, err
	}
	trace := os.Getenv("H13_TRACE") != "" // each step and the close states after it
	for i, o := range ops {
		m.rng = rand.New(rand.NewSource(h13Hash(ops[:i+1]))) // a step's choices from the steps up to it: a prefix replays alike
		err := m.step(o)
		if trace {
			t.Logf("%d %s: off %v; %s", i, o, m.offAll(), m.states())
		}
		if err != nil {
			return i, err
		}
		if err := m.timeoutErr(); err != nil {
			return i, err
		}
	}
	return -1, nil
}

// h13Shrink cuts a failing list to a shorter one that still fails (each
// op dropped in turn while it keeps failing), within a budget of plays.
func h13Shrink(t testing.TB, ops []h13Op, budget int) []h13Op {
	for i := len(ops) - 1; i >= 0 && budget > 0; i-- {
		try := slices.Delete(slices.Clone(ops), i, i+1)
		budget--
		if at, err := h13Play(t, try); err != nil && at >= 0 {
			ops = try[:at+1]
			if i > len(ops) {
				i = len(ops)
			}
		}
	}
	return ops
}

func TestH13CloseStateModel(t *testing.T) {
	seeds, steps := 300, 600
	if testing.Short() {
		seeds, steps = 4, 60
	}
	if v, err := strconv.Atoi(os.Getenv("H13_SEEDS")); err == nil { // a run of its own: H13_SEEDS, H13_STEPS
		seeds = v
	}
	if v, err := strconv.Atoi(os.Getenv("H13_STEPS")); err == nil {
		steps = v
	}
	first := int64(1) // H13_FIRST: a shard of the seeds, from this one
	if v, err := strconv.Atoi(os.Getenv("H13_FIRST")); err == nil {
		first = int64(v)
	}
	type h13Fail struct {
		seed int64
		at   int
		err  error
		ops  []h13Op
	}
	workers := min(max(runtime.GOMAXPROCS(0), 1), max(seeds, 1))
	var next atomic.Int64
	var stop atomic.Bool
	var mu sync.Mutex
	var best *h13Fail
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				idx := next.Add(1) - 1
				if idx >= int64(seeds) {
					return
				}
				seed := first + idx
				ops := h13Ops(seed, steps)
				at, err := h13Play(t, ops)
				if err == nil {
					continue
				}
				stop.Store(true)
				mu.Lock()
				if best == nil || seed < best.seed {
					best = &h13Fail{seed: seed, at: at, err: err, ops: ops}
				}
				mu.Unlock()
				return
			}
		}()
	}
	wg.Wait()
	if best != nil {
		// Replay the lowest failing seed alone before shrinking so parallel-load
		// flakes are distinguished from deterministic failures.
		reproAt, reproErr := h13Play(t, best.ops)
		repro := "did not reproduce alone"
		shrinkSrc := best.ops[:best.at+1]
		if reproErr != nil {
			repro = fmt.Sprintf("reproduced alone at step %d: %v", reproAt, reproErr)
			shrinkSrc = best.ops[:reproAt+1]
		}
		t.Logf("seed %d alone before shrink: %s", best.seed, repro)
		short := h13Shrink(t, shrinkSrc, 120)
		var lines []string
		for _, o := range short {
			lines = append(lines, o.String())
		}
		_, why := h13Play(t, short)
		t.Fatalf("seed %d, step %d: %v (%s)\nshortest failing steps (%d): %s\nits failure: %v", best.seed, best.at, best.err, repro, len(short), strings.Join(lines, "; "), why)
	}
}

// TestH13CloseStateModelFixedSeeds is the check-fast slice of the model
// (front, 2026-11-26): fixed seeds and lengths, a few seconds under -short,
// reaching the steps where seed 1 (step 91: a word typed after a Discard
// behind a hung save was lost) and seed 2 failed. The full run is
// TestH13CloseStateModel without -short.
func TestH13CloseStateModelFixedSeeds(t *testing.T) {
	if !testing.Short() {
		t.Skip("the full run covers these seeds (TestH13CloseStateModel)")
	}
	for _, c := range []struct {
		seed  int64
		steps int
	}{{1, 95}, {2, 40}} {
		ops := h13Ops(c.seed, c.steps)
		if at, err := h13Play(t, ops); err != nil {
			var lines []string
			for _, o := range ops[max(0, at-8) : at+1] {
				lines = append(lines, o.String())
			}
			t.Fatalf("seed %d, step %d: %v\nsteps up to it: %s", c.seed, at, err, strings.Join(lines, "; "))
		}
	}
}

// h13Hash seeds a run's own choices from its steps: a list replays alike.
func h13Hash(ops []h13Op) int64 {
	h := int64(17)
	for _, o := range ops {
		for _, c := range o.String() {
			h = h*31 + int64(c)
		}
	}
	return h
}
