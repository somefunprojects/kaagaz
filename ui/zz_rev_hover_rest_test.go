package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// revHoverStore wraps a filestore.Store so tests can block Replace (save in
// flight) or return ErrUnknownOutcome (InDoubt) and block Read (mid-reload/
// merge/discard).
type revHoverStore struct {
	filestore.Store
	mu          sync.Mutex
	readGate    map[string]chan struct{}
	readEntered chan string
	saveGate    chan struct{}
	saveEntered chan string
	unknownSave atomic.Bool
}

func newRevHoverStore(base filestore.Store) *revHoverStore {
	return &revHoverStore{
		Store:       base,
		readGate:    map[string]chan struct{}{},
		readEntered: make(chan string, 16),
		saveEntered: make(chan string, 16),
	}
}

func (s *revHoverStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	g := s.readGate[name]
	s.mu.Unlock()
	if g != nil {
		select {
		case s.readEntered <- name:
		default:
		}
		select {
		case <-g:
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		}
	}
	return s.Store.Read(ctx, name)
}

func (s *revHoverStore) Replace(ctx context.Context, name string, expect filestore.Expect, newHash filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	g := s.saveGate
	s.mu.Unlock()
	if g != nil {
		select {
		case s.saveEntered <- name:
		default:
		}
		select {
		case <-g:
		case <-ctx.Done():
			return filestore.Result{}, ctx.Err()
		}
	}
	if s.unknownSave.Load() {
		return filestore.Result{}, filestore.ErrUnknownOutcome
	}
	return s.Store.Replace(ctx, name, expect, newHash, content, opt)
}

func newRevHovRig(t *testing.T, files map[string]string, tweak func(*Config)) (*hovRig, *revHoverStore) {
	t.Helper()
	if files == nil {
		files = map[string]string{
			"a.go":      hovSrc,
			"b.go":      "package a\n\nfunc Helper() {}\n",
			"c.go":      "package a\n\nvar Other = 1\n",
			"notes.txt": "Helper in notes\n",
		}
	}
	root := t.TempDir()
	m := newMemStore(nil)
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
	rs := newRevHoverStore(m)
	g := newGateStore(rs)
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	cfg := Config{Root: root, Store: g, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true}
	if tweak != nil {
		tweak(&cfg)
	}
	w, err := New(cfg, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); book.Close() })
	s := newSurface(t, w)
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.frame()
	d := &defRig{surface: s, g: g, asked: make(chan *defAsked, 8)}
	r := &hovRig{defRig: d, ft: &hovTimer{}, ch: &hovHost{testHost: d.h}, asks: make(chan *hovAsk, 16)}
	w.hov.timer = r.ft
	w.SetHover(func(ctx context.Context, q DefRequest) (string, string, error) {
		a := &hovAsk{q: q, ctx: ctx, reply: make(chan hovReply, 1)}
		r.asks <- a
		if r.instant {
			return "x", "", nil
		}
		if r.deaf {
			rep := <-a.reply
			return rep.text, rep.why, rep.err
		}
		select {
		case rep := <-a.reply:
			return rep.text, rep.why, rep.err
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
	})
	r.tokens()
	return r, rs
}

// Finding 1 (Attack 1, BIG): hoverRest.stale relies on exact conservation of
// every posted hoverRested callback. If a single hoverRested post is dropped
// (e.g. an earlier job in the same w.jobs batch panics in w.drain under R100
// Strict:false), hp.armed stays true while the timer is stopped. The next
// hoverEnd() sees hp.armed && !timer.Stop() and increments hp.stale to 1; every
// subsequent real timer fire is then consumed by stale-- (never asking) and
// leaves hp.armed true with a stopped timer, so the following hoverEnd()
// increments stale right back to 1. Hover on rest is permanently dead for the
// rest of the workspace's life.
func TestZZRevHoverRestStalePoisonedAfterDrainPanic(t *testing.T) {
	var panics atomic.Int32
	r, _ := newRevHovRig(t, nil, func(c *Config) {
		c.Strict = false
		c.OnPanic = func(string, any, []byte) { panics.Add(1) }
	})
	r.instant = true

	pa, pb, pws := r.on("Helper()", 1), r.on("Other", 1), r.on(":= Other", 2)

	// Arm on Helper, let the timer expire, and queue a panicking job ahead of
	// hoverRested in w.jobs (same R100 drain-batch panic scenario as
	// TestZZDrainReviewEarlierJobPanicLeavesRelayingBusyStuck).
	r.move(pa)
	cb := r.ft.expire(r.w)
	if cb == nil {
		t.Fatal("premise: timer was not active")
	}
	r.w.post(func(port.Host) { panic("simulated panic in earlier w.jobs entry") })
	cb() // posts hoverRested behind the panicking job

	// Frame drains w.jobs; the earlier job panics (caught by w.guard) and
	// drops hoverRested.
	r.hframe()
	if panics.Load() == 0 {
		t.Fatal("premise: expected caught panic from earlier job in w.drain")
	}

	// From now on, moving to whitespace and resting on Other (and then Helper)
	// should recover and ask normally. Instead, stale oscillates 1 -> 0 -> 1
	// forever and no rest ever asks again.
	for i, pt := range []port.Point{pb, pa, pb} {
		r.move(pws)
		r.move(pt)
		r.fire()
		r.w.loaders.Wait()
		select {
		case <-r.asks:
			// recovered
			return
		default:
			if i == 2 {
				t.Fatalf("hover rest permanently dead after dropped hoverRested: 3 fresh rests asked 0 times (stale=%d armed=%v)",
					r.w.hov.due.Unix(), r.w.hov.armed)
			}
		}
	}
}

// Finding 2 (Attack 3 & Attack 2, BIG, older view.Editor.PastLineEnd):
// With soft wrap enabled, PastLineEnd only checks off == LineEnd(line), so on
// any non-final wrapped visual row it returns false even 100+ px into the empty
// blank space to the right of that row. OffsetAt returns the wrap boundary
// (the start of the next visual row), and nameAt resolves the identifier on the
// next visual row. Hover-on-rest therefore arms a timer off any name (breaks
// P1) and asks/shows hover for a token painted on a different row.
func TestZZRevHoverRestWrappedRowBlankSpaceArmsNextRowToken(t *testing.T) {
	const wrappedSrc = "package a\n\nfunc A() {\n\t_ = 1 + VeryLongIdentifierNameThatForcesSoftWrapOntoTheNextVisualRow\n}\n"
	r := newHovRig(t, map[string]string{
		"a.go": wrappedSrc,
	})
	r.size = port.Point{X: 900, Y: 400}
	r.w.cur.ed.Wrap = true
	r.hframe()

	// Verify the line actually wrapped into at least two visual rows:
	// row 0 holds "\t_ = 1 + " and row 1 holds "VeryLongIdentifier...".
	plusPos := r.on("+ VeryLong", 0)
	identPos := r.on("VeryLongIdentifier", 0)
	if identPos.Y <= plusPos.Y+4 {
		t.Fatalf("premise: expected VeryLongIdentifier to wrap onto a lower row (plusY=%v identY=%v)", plusPos.Y, identPos.Y)
	}

	// Pick a point on row 0's Y, well into the blank space to the right of "+".
	blankOnRow0 := port.Point{X: r.w.fileRect().Max.X - 24, Y: plusPos.Y}
	if blankOnRow0.X <= plusPos.X+100 {
		t.Fatalf("premise: insufficient blank margin on row 0 (plusX=%v blankX=%v)", plusPos.X, blankOnRow0.X)
	}

	r.move(blankOnRow0)
	if r.ft.resets != 0 || r.w.hov.armed || r.w.hov.key != (hoverKey{}) {
		r.fire()
		var askedName string
		select {
		case a := <-r.asks:
			askedName = a.q.Name
		default:
		}
		t.Fatalf("P1 & wrong-token violation: resting in blank space on wrapped row 0 (x=%v, plusX=%v) armed timer (resets=%d armed=%v) and asked %q (which is on row 1, y=%v vs row0 y=%v)",
			blankOnRow0.X, plusPos.X, r.ft.resets, r.w.hov.armed, askedName, identPos.Y, plusPos.Y)
	}
}

// Finding 3 (Attack 4, BIG): If HoverFunc panics inside w.loader("hover", ...),
// safego.Go catches the panic and skips w.post(hoverAnswered). Because there is
// no defer cancel(), the ask's context is never cancelled while the pointer
// stays on the token (context leak) and w.hov.cancel stays non-nil.
func TestZZRevHoverRestPanicInHoverFuncLeaksContext(t *testing.T) {
	var panics atomic.Int32
	r, _ := newRevHovRig(t, nil, func(c *Config) {
		c.Strict = false
		c.OnPanic = func(string, any, []byte) { panics.Add(1) }
	})

	ctxCh := make(chan context.Context, 1)
	r.w.SetHover(func(ctx context.Context, _ DefRequest) (string, string, error) {
		ctxCh <- ctx
		panic("simulated hover provider panic")
	})

	r.move(r.on("Helper()", 1))
	r.fire()
	var ctx context.Context
	select {
	case ctx = <-ctxCh:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: hover func was not called")
	}
	r.settled()

	if panics.Load() == 0 {
		t.Fatal("premise: expected panic to be caught by safego")
	}
	if ctx.Err() == nil {
		t.Fatalf("context leaked after HoverFunc panicked: ctx.Err() == nil and w.hov.cancel != nil (%v)", r.w.hov.cancel != nil)
	}
}

// Finding 4 (Attack 4, BIG): Swapping HoverFunc via SetHover(fn2) (or
// SetHover(nil) followed by SetHover(fn2) between frames) while fn1's ask is in
// flight or fn1's answer is shown keeps fn1's answer under fn2 because
// hoverKeyAt only checks hoverAsk() == nil and never the provider identity.
func TestZZRevHoverRestSetHoverSwapKeepsOldProviderAnswer(t *testing.T) {
	t.Run("during_ask", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.deaf = true
		p := r.on("Helper()", 1)
		r.move(p)
		r.fire()
		a := r.asked()

		// Swap to a new HoverFunc (as on service rebind: stop -> SetHover(nil)
		// -> bind -> SetHover(fn2) before the next frame).
		r.w.SetHover(nil)
		r.w.SetHover(func(context.Context, DefRequest) (string, string, error) {
			return "from fn2", "", nil
		})

		// Late answer from the replaced fn1 arrives.
		a.reply <- hovReply{text: "stale from fn1"}
		r.settled()
		if got := r.w.hoverShown(); got != "" {
			t.Fatalf("hoverShown() kept old provider's answer %q after SetHover swapped providers during ask", got)
		}
	})

	t.Run("while_shown", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.shown(r.on("Helper()", 1), "from fn1")

		// Swap to a new HoverFunc; hoverCheck / hoverShown must not keep fn1's
		// text as if it came from fn2.
		r.w.SetHover(func(context.Context, DefRequest) (string, string, error) {
			return "from fn2", "", nil
		})
		r.hframe()
		if got := r.w.hoverShown(); got != "" {
			t.Fatalf("hoverShown() kept old provider's text %q after SetHover swapped providers", got)
		}
	})
}

// Finding 5 (Attack 7, SMALL): goUnsaved() only checks docs[n].Modified(), so
// another open .go file whose save is InDoubt (outcome unknown, "not saved,
// whatever its text") and then undone back to its saved revision has
// Modified()==false while InDoubt()==true and CloseState().Unsaved()==true;
// hover on clean a.go still asks gopls even though b.go is unsaved/in-doubt.
func TestZZRevHoverRestOtherGoFileInDoubtAfterUndo(t *testing.T) {
	r, rs := newRevHovRig(t, nil, nil)
	r.showTab("b.go")
	bdoc := r.w.tabs["b.go"].doc

	// Edit b.go and save with ErrUnknownOutcome -> InDoubt=true.
	snap := bdoc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// edit\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bdoc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	rs.unknownSave.Store(true)
	if !bdoc.Save(false) {
		t.Fatal("premise: b.go Save did not start")
	}
	bdoc.WaitSave()
	if !bdoc.InDoubt() {
		t.Fatal("premise: expected b.go InDoubt=true")
	}

	// Undo b.go back to savedRev: !Modified() while InDoubt() and Unsaved() remain true.
	if _, err := bdoc.Hist.Undo(view.Human); err != nil {
		t.Fatal(err)
	}
	if bdoc.Modified() || !bdoc.InDoubt() || !bdoc.CloseState().Unsaved() {
		t.Fatalf("premise: expected b.go !Modified && InDoubt && Unsaved, got mod=%v inDoubt=%v unsaved=%v",
			bdoc.Modified(), bdoc.InDoubt(), bdoc.CloseState().Unsaved())
	}

	// Return to clean a.go and rest on Helper: must not ask gopls while b.go is in doubt.
	r.showTab("a.go")
	r.move(r.on("Helper()", 1))
	r.fire()
	r.noAsk("other open .go file (b.go) is InDoubt (unsaved)")
}

// Finding 6 (Attack 8, SMALL): hoverText's link-line filter
// (HasPrefix("[") && Contains("]: file://")) drops real Go documentation lines
// that discuss file:// URLs or contain "[...]: file://" in prose; and calling
// display.Safe before TrimSpace turns whitespace-only CRLF ("  \r\n  ") into
// non-empty "  \\x0d\n  ".
func TestZZRevHoverRestHoverTextEatsDocLine(t *testing.T) {
	t.Run("doc_prose_with_bracket_and_file_url", func(t *testing.T) {
		in := "func Validate(u string) error\n\n[note]: file:// URLs are rejected by Validate."
		got := hoverText(in)
		if !strings.Contains(got, "URLs are rejected by Validate.") {
			t.Fatalf("hoverText ate real documentation line:\n  in:  %q\n  got: %q", in, got)
		}
	})

	t.Run("doc_prose_with_inline_bracket_citation", func(t *testing.T) {
		in := "func Parse(s string)\n\n[RFC 8089] defines [uri]: file:// syntax for local files."
		got := hoverText(in)
		if !strings.Contains(got, "RFC 8089") {
			t.Fatalf("hoverText ate real documentation line:\n  in:  %q\n  got: %q", in, got)
		}
	})

	t.Run("whitespace_only_crlf", func(t *testing.T) {
		if got := hoverText("  \r\n  "); got != "" {
			t.Fatalf("hoverText(whitespace-only CRLF) = %q, want \"\"", got)
		}
	})
}
