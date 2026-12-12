package embed

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
)

// h11: one live Editor per Options.Book (front's ruling). A second New over
// a Book a live Editor holds is refused (ErrBookInUse); one made while the
// holder closes or sleeps waits for it to let go and then has the Book.
// Within one Editor, a send that must wait says why in State.Last and goes
// when the reason clears; meanwhile the Editor paints and takes keys (every
// step waits on frames). The watchdog turns a spin under a lock into a
// failure, not a hang.

func h11Repo(t *testing.T) (root, head string) {
	t.Helper()
	return ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
}

func h11MemBook(t *testing.T) *comments.Book {
	t.Helper()
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	return book
}

// h11DiskBook is a host's Book as comments.OpenWorkspace gives it: kept on
// disk, so an Editor over it may sleep with comments in it.
func h11DiskBook(t *testing.T, root string) *comments.Book {
	t.Helper()
	canon, err := comments.Canonical(root)
	if err != nil {
		t.Fatal(err)
	}
	book, err := comments.OpenWorkspace(canon, comments.PerUser{Dir: t.TempDir()}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	return book
}

func h11Refused(t *testing.T, root string, book *comments.Book) {
	t.Helper()
	ed, err := New(Options{Root: root, Book: book})
	if ed != nil || !errors.Is(err, ErrBookInUse) {
		t.Fatalf("New over a Book a live Editor holds: %v, %v; want ErrBookInUse", ed, err)
	}
	for _, want := range []string{"own Book", "Close or Sleep"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal %q does not say %q", err, want)
		}
	}
}

// alive: the Editor paints and takes keys while its batch is held.
func h11Alive(p *ev12) {
	p.t.Helper()
	before := p.ed.State().Drafts
	p.comment12(ev12File, 10, "still working")
	p.state("a new draft", func(st State) bool { return st.Drafts > before })
}

// One Editor: its second batch waits behind its first, State.Last says why
// (a first batch still Sending is agentport's case: the rig's keys need an
// editor at rest, which one with a Deliver in flight is not)
// (the outbox's reason, not the Book's "waiting to send"), and it goes when
// the reason clears, the line then its own.
func TestH11OneEditorHeldSaysWhyAndGoes(t *testing.T) {
	for _, c := range []struct {
		name  string
		first func(release <-chan struct{}) (Reach, error)
		state comments.DeliveryState
		why   string
		clear func(p *ev12, release chan struct{})
	}{
		{"untaken", func(<-chan struct{}) (Reach, error) { return HandedOverWait, nil }, comments.HandedOver, "taken",
			func(p *ev12, _ chan struct{}) { p.ed.Ready() }},
		{"uncertain", func(<-chan struct{}) (Reach, error) { return 0, errors.New("the link dropped mid-send") }, comments.Uncertain, "uncertain",
			func(p *ev12, _ chan struct{}) {
				if err := p.ed.Run(CmdAbandon); err != nil {
					p.t.Fatal(err)
				}
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			deadbWatchdog(t, 60*time.Second, "one editor's second batch behind its first")
			root, head := h11Repo(t)
			book := h11MemBook(t)
			p := ev12New(t, root, head, "", ev12With(func(o *Options) { o.Book = book }))
			release := make(chan struct{})
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})
			p.answers(func(n int, _ Batch) (Reach, error) {
				if n == 1 {
					return c.first(release)
				}
				return HandedOver, nil
			})
			p.comment12(ev12File, 10, "first")
			p.sendKey()
			p.state("the first batch", func(st State) bool { return st.Last.Delivery == c.state })
			p.comment12(ev12File, 10, "second")
			p.sendKey()
			p.state("the second held, saying why", func(st State) bool {
				return st.Last.Delivery == comments.Held && strings.Contains(st.Last.Detail, c.why)
			})
			if n := len(p.deliveries()); n != 1 {
				t.Fatalf("%d deliveries while the second batch should wait", n)
			}
			h11Alive(p)
			c.clear(p, release)
			st := p.state("the second batch went", func(st State) bool { return st.Last.Delivery == comments.HandedOver })
			if !strings.HasPrefix(st.Last.Detail, "handed to the host") {
				t.Fatalf("the line is not the hand-over's: %q", st.Last.Detail)
			}
			if n := len(p.deliveries()); n != 2 {
				t.Fatalf("%d deliveries for two batches", n)
			}
		})
	}
}

// New twice over one Book a live Editor holds: refused both times, the
// holder untouched; the default Book (none given) is never shared.
func TestH11NewRefusesABookInUse(t *testing.T) {
	root, head := h11Repo(t)
	for _, kind := range []string{"memory", "workspace"} {
		t.Run(kind, func(t *testing.T) {
			book := h11MemBook(t)
			if kind == "workspace" {
				book = h11DiskBook(t, root)
			}
			a := ev12New(t, root, head, "", ev12With(func(o *Options) { o.Book = book }))
			h11Refused(t, root, book)
			h11Refused(t, root, book)
			h11Alive(a)
			a.send()
			a.state("a's batch handed over", func(st State) bool { return st.Last.Delivery == comments.HandedOver })
		})
	}
	t.Run("default", func(t *testing.T) {
		a := ev12New(t, root, head, "")
		b := ev12New(t, root, head, "")
		h11Alive(a)
		h11Alive(b)
	})
}

// New made right after (or while) the holder closes or sleeps waits for it
// to let go and has the Book: its comments, and its batches go.
func TestH11NewAfterCloseOrSleep(t *testing.T) {
	for _, how := range []string{"close", "sleep"} {
		t.Run(how, func(t *testing.T) {
			deadbWatchdog(t, 60*time.Second, "New after "+how)
			root, head := h11Repo(t)
			book := h11DiskBook(t, root)
			keep := ev12With(func(o *Options) { o.Book = book })
			a := ev12New(t, root, head, "", keep)
			a.comment12(ev12File, 10, "sent from a")
			a.send()
			a.state("a's batch handed over", func(st State) bool { return st.Last.Delivery == comments.HandedOver })
			a.comment12(ev12File, 10, "a draft a leaves")
			switch how {
			case "close":
				a.ed.Close()
			case "sleep":
				if err := a.ed.Sleep(); err != nil {
					t.Fatal(err)
				}
			}
			b := ev12New(t, root, head, "", keep) // no wait for Done: New waits for the release
			st := b.state("b has a's Book", func(st State) bool { return st.Drafts == 1 && st.Batches == 1 })
			if st.Last.Delivery != comments.HandedOver {
				t.Fatalf("b's view of a's batch: %s", st.Last.Delivery)
			}
			b.send()
			b.state("b's batch handed over", func(st State) bool { return st.Batches == 2 && st.Last.Delivery == comments.HandedOver })
			h11Refused(t, root, book)
		})
	}
}

// TestH11NewWaitsForASlowClose (rewritten by the front's ruling (A) on
// R105): the promise is that two editors never write one Book at once and
// nothing of the old editor's is lost, not that New waits for the host's
// slow Deliver. a closes while its Deliver is still running (it ignores
// ctx). a lets go of the Book without waiting for that Deliver; the batch
// stays in the Book on disk as delivery uncertain (never dropped, never
// marked delivered); b, made right after, takes the Book while a's Deliver
// still runs and sees the batch so; and when a's Deliver finally answers
// (HandedOver) the answer touches neither the Book nor b.
func TestH11NewWaitsForASlowClose(t *testing.T) {
	loadbudget.Watch(t)
	deadbWatchdog(t, 90*time.Second, "New behind a slow Close")
	root, head := h11Repo(t)
	canon, err := comments.Canonical(root)
	if err != nil {
		t.Fatal(err)
	}
	sidecar := t.TempDir()
	book, err := comments.OpenWorkspace(canon, comments.PerUser{Dir: sidecar}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	a := ev12New(t, root, head, "", ev12With(func(o *Options) { o.Book = book }))
	release, answered := make(chan struct{}), make(chan struct{})
	a.answers(func(int, Batch) (Reach, error) {
		<-release
		defer close(answered)
		return HandedOver, nil // the late answer: it must change nothing
	})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	a.comment12(ev12File, 10, "in flight")
	a.sendKey()
	a.state("a sending", func(st State) bool { return st.Last.Delivery == comments.Sending })
	waitFor(t, "a's Deliver entered", func() bool { return len(a.deliveries()) == 1 })

	a.ed.Close()
	start := time.Now()
	b, err := New(Options{Root: root, Book: book})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close(); <-b.Done() })
	if d := time.Since(start); d > loadbudget.Budget(time.Second) {
		t.Fatalf("New took %v behind a's Close: it waited for something of a's", d)
	}
	// a lets go without waiting for its Deliver: Done comes, the Book is
	// b's, a's Deliver still running.
	select {
	case <-a.ed.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("a's Done waited for its host's Deliver")
	}
	waitFor(t, "b has the Book with a's batch", func() bool {
		st := b.State()
		return st.Batches == 1 && st.Last.Delivery == comments.Uncertain
	})
	select {
	case <-answered:
		t.Fatal("a's Deliver answered before b took the Book: the test did not hold it")
	default:
	}
	bs := book.Batches()
	if len(bs) != 1 || bs[0].Delivery != comments.Uncertain {
		t.Fatalf("the Book after the handover, a's Deliver still running: %d batches, %+v; want the batch kept, delivery uncertain", len(bs), bs)
	}

	// a's Deliver answers late: neither the Book nor b moves.
	close(release)
	<-answered
	time.Sleep(300 * time.Millisecond)
	if bs := book.Batches(); len(bs) != 1 || bs[0].Delivery != comments.Uncertain {
		t.Fatalf("a's late answer changed the Book: %+v; want it as b found it (uncertain)", bs)
	}
	if st := b.State(); st.Batches != 1 || st.Last.Delivery != comments.Uncertain {
		t.Fatalf("a's late answer reached b: %+v", st.Last)
	}
	h11Refused(t, root, book)

	// On disk, as b and the late answer leave it: the batch kept, uncertain.
	b.Close()
	<-b.Done()
	book.Close()
	again, err := comments.OpenWorkspace(canon, comments.PerUser{Dir: sidecar}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if bs := again.Batches(); len(bs) != 1 || bs[0].Delivery != comments.Uncertain || len(bs[0].Items) != 1 {
		t.Fatalf("the Book reopened from disk: %+v; want a's one batch, delivery uncertain", bs)
	}
}

// h10 and h11 together: Close gives up on a save that does not come back
// (Done closes late, the save goes on unwaited) while the Editor holds a
// host's Book. The closing Editor still holds the Book until its work ends
// (the outbox writes to the Book until the workspace has closed), so a New
// made after that Done waits for it, refuses no one meanwhile, and has the
// Book once the late save has come back.
func TestH11NewAfterCloseGaveUpOnHeldSave(t *testing.T) {
	deadbWatchdog(t, 90*time.Second, "New after a Close that gave up on a held save")
	book := h11MemBook(t)
	st := &gateStore{memStore: newMemStore(map[string]string{"/mem/ws/a.go": "package a\n\nvar A = 1\n"}),
		name: "a.go", entered: make(chan struct{}), release: make(chan struct{})}
	released := false
	release := func() {
		if !released {
			released = true
			close(st.release)
		}
	}
	t.Cleanup(release)
	r := newRig(t, Options{Root: "/mem/ws", Store: st, Book: book, CloseWait: 300 * time.Millisecond})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// one\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.sf.chord('S', 0)
	<-st.entered
	r.ed.CloseDiscard() // R95: Close refuses while a save is in flight; CloseDiscard closes while the save is still held
	<-r.ed.Done()       // late: the save is still held
	b, err := New(Options{Root: "/mem/ws", Store: st, Book: book})
	if err != nil {
		t.Fatalf("New while the closing Editor still holds the Book: %v (want a wait, not a refusal)", err)
	}
	t.Cleanup(func() { b.Close(); <-b.Done() })
	holds := func(e *Editor) bool {
		bookHolders.Lock()
		defer bookHolders.Unlock()
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.bookHold != nil && bookHolders.m[book] == e.bookHold
	}
	// Front ruling R105/R106 (a): release never waits on the host's
	// Store. The Book is the new Editor's while a.go's retired save is
	// still held there; that save lands later as a ghost, which touches
	// neither StateDir nor the Book.
	waitFor(t, "the new Editor holds the Book, the old save still held", func() bool { return holds(b) && !holds(r.ed) })
	release()
	time.Sleep(300 * time.Millisecond) // the landing, had it moved the Book, would show by now
	if !holds(b) || holds(r.ed) {
		t.Fatal("the Book left the new Editor when the old Editor's retired save landed")
	}
	if ed, err := New(Options{Root: "/mem/ws", Store: st, Book: book}); ed != nil || !errors.Is(err, ErrBookInUse) {
		t.Fatalf("a third New: %v, %v; want ErrBookInUse", ed, err)
	}
}

// The Editor closing before this one is slow to let go of the host's Book
// (its save is held by the store): the new Editor opens files, shows them
// and takes keys at once all the same. Only comments wait: a draft typed
// meanwhile is kept in memory, the person is told in one line, sending
// waits and says why; once the old Editor lets go the draft is in the Book,
// once, and sending goes.
func TestH11NewEditorWorksWhileTheBookIsHeld(t *testing.T) {
	loadbudget.Watch(t)
	deadbWatchdog(t, 90*time.Second, "a new editor while the old one holds the Book")
	book := h11MemBook(t)
	st := &gateStore{memStore: newMemStore(map[string]string{"/mem/ws/a.go": "package a\n\nvar A = 1\n"}),
		name: "a.go", entered: make(chan struct{}), release: make(chan struct{})}
	released := false
	release := func() {
		if !released {
			released = true
			close(st.release)
		}
	}
	t.Cleanup(release)
	old := newRig(t, Options{Root: "/mem/ws", Store: st, Book: book, CloseWait: 20 * time.Second})
	old.open("a.go", Lines{From: 1, To: 1})
	old.sf.key(port.KeyUp, port.ModCmd)
	old.typeOK("// first words\n")
	old.state("dirty", func(s State) bool { return s.Dirty })
	old.sf.chord('S', 0) // R95: Close never saves; cmd-S starts the save that holds the Book
	<-st.entered
	old.ed.CloseDiscard() // closes while the save of a.go is held by the store, and so is the Book

	start := time.Now()
	nu := newRig(t, Options{Root: "/mem/ws", Store: st, Book: book})
	nu.open("a.go", Lines{From: 3, To: 3})
	nu.typeOK("x")
	nu.state("typed", func(s State) bool { return s.Dirty })
	if d := time.Since(start); d > loadbudget.Budget(time.Second) {
		t.Fatalf("New, Open and a key took %v while the old editor held the Book", d)
	}
	// Front ruling R105/R106 (a): the old editor's release never waits on
	// the host's Store. The Book changes hands while a.go's retired save
	// is still held there; the draft goes into the Book and sending goes,
	// all before that save comes back; when it lands (a ghost) the Book is
	// untouched.
	waitFor(t, "the new editor holds the Book, the old save still held", func() bool {
		bookHolders.Lock()
		defer bookHolders.Unlock()
		nu.ed.mu.Lock()
		defer nu.ed.mu.Unlock()
		return nu.ed.bookHold != nil && bookHolders.m[book] == nu.ed.bookHold
	})
	nu.comment("a.go", Lines{From: 3, To: 3}, "typed while waiting")
	waitFor(t, "the draft in the Book", func() bool { return len(book.Draft()) == 1 })
	if d := book.Draft(); len(d) != 1 || d[0].Body != "typed while waiting" {
		t.Fatalf("the Book's drafts: %+v", d)
	}
	nu.sf.spec("ctrl-alt-enter")
	nu.state("the draft sent from the Book", func(s State) bool { return s.Batches == 1 && s.Drafts == 0 })

	release()
	<-old.ed.Done()
	time.Sleep(300 * time.Millisecond) // the landing, had it touched the Book, would show by now
	if bs := book.Batches(); len(bs) != 1 || len(bs[0].Items) != 1 || len(book.Draft()) != 0 {
		t.Fatalf("the Book after the old save landed: batches %+v, drafts %+v", bs, book.Draft())
	}
}
