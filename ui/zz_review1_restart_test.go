// Promise broken (review 1 of ui): "close mid-send and reopen: drafts, sent batches and
// marks come back" (HOUR.md item 4; DECISIONS 9; R1 at-most-once with a visible uncertain).
// Repro: comment, cmd-enter, close the window before the agent answers, run dt again.
package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// commentAndClose adds one comment through the real keys and returns its id.
func zzComment(t *testing.T, s *surface, l *Loop, at, body string) comments.ID {
	t.Helper()
	d := s.driver()
	if err := d.GoTo(at); err != nil {
		t.Fatal(err)
	}
	d.Chord('K', 0)
	d.Type(body)
	d.Key(port.KeyEnter, 0)
	vs := l.W.commentsBy(body)
	if len(vs) != 1 {
		t.Fatalf("%d comments %q, want 1", len(vs), body)
	}
	return vs[0].ID
}

func zzReopen(t *testing.T, o LoopOptions) (*Loop, *surface) {
	t.Helper()
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	s.settle()
	return l, s
}

// Each delivery state survives a restart exactly once, and nothing is sent
// again without the user.
func TestZZReview1RestartInEveryDeliveryState(t *testing.T) {
	t.Run("draft", func(t *testing.T) {
		l, o := newLoop(t)
		s := newSurface(t, l.W)
		s.settle()
		id := zzComment(t, s, l, "func Dist", "say the unit")
		l.Close()
		l2, s2 := zzReopen(t, o)
		for range 20 {
			s2.frame()
		}
		if got := l2.W.DeliveryOf(id); got != "draft" {
			t.Fatalf("draft after restart reads %q", got)
		}
		if n := len(l2.Agent.Fake.Attempts()); n != 0 {
			t.Fatalf("a draft was sent %d times by a restart", n)
		}
		if sm := l2.W.Summary(); sm.Drafts != 1 || sm.Comments != 1 {
			t.Fatalf("summary after restart %+v", sm)
		}
	})

	t.Run("sealed-not-handed-over", func(t *testing.T) {
		// cmd-enter sealed the batch, the process died before the outbox took it.
		l, o := newLoop(t)
		s := newSurface(t, l.W)
		s.settle()
		id := zzComment(t, s, l, "func Dist", "say the unit")
		if _, err := l.Book.Seal(comments.SealOptions{}); err != nil {
			t.Fatal(err)
		}
		l.Close()
		l2, s2 := zzReopen(t, o)
		s2.until("the sealed batch to be sent", func() bool { return strings.HasPrefix(l2.W.DeliveryOf(id), "sent") })
		for range 40 {
			s2.frame()
		}
		if n := len(l2.Agent.Fake.Attempts()); n != 1 {
			t.Fatalf("sealed batch sent %d times after restart, want exactly 1", n)
		}
	})

	t.Run("sending-becomes-uncertain", func(t *testing.T) {
		// the process died inside Port.Send: the log says Sending.
		l, o := newLoop(t)
		s := newSurface(t, l.W)
		s.settle()
		id := zzComment(t, s, l, "func Dist", "say the unit")
		b, err := l.Book.Seal(comments.SealOptions{})
		if err != nil {
			t.Fatal(err)
		}
		l.Close()
		book, err := comments.OpenWorkspace(o.Root, comments.PerUser{Dir: filepath.Join(o.StateDir, "comments")}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range []comments.DeliveryState{comments.Held, comments.Sending} {
			if err := book.SetDelivery(b.ID, comments.DeliveryUpdate{State: st, Target: "demo"}); err != nil {
				t.Fatal(err)
			}
		}
		book.Close()
		l2, s2 := zzReopen(t, o)
		for range 40 {
			s2.frame()
		}
		if got := l2.W.DeliveryOf(id); !strings.HasPrefix(got, "UNCERTAIN") {
			t.Fatalf("a batch cut off mid-send reads %q after restart, want UNCERTAIN", got)
		}
		if n := len(l2.Agent.Fake.Attempts()); n != 0 {
			t.Fatalf("an uncertain batch was resent %d times without the user", n)
		}
		if !strings.Contains(strings.Join(l2.W.Hints(), "|"), "ctrl-alt-shift-enter") {
			t.Fatalf("the strip does not offer the retry: %v", l2.W.Hints())
		}
	})

	t.Run("acknowledged-agent-working", func(t *testing.T) {
		// the agent accepted the batch, the window closed before it answered.
		l, o := newLoop(t)
		s := newSurface(t, l.W)
		s.settle()
		id := zzComment(t, s, l, "func Dist", "say the unit")
		s.driver().Press("ctrl-alt-enter")
		s.until("the agent to accept", func() bool { return strings.HasPrefix(l.W.DeliveryOf(id), "sent") })
		l.Close()
		l2, s2 := zzReopen(t, o)
		for range 60 {
			s2.frame()
		}
		got := l2.W.DeliveryOf(id)
		t.Logf("acknowledged batch after restart reads %q", got)
		if strings.HasPrefix(got, "sent") {
			t.Fatalf("after restart the batch reads %q forever: the agent that had it is gone, "+
				"so it must read UNCERTAIN (R1) not 'agent working'", got)
		}
		if n := len(l2.Agent.Fake.Attempts()); n != 0 {
			t.Fatalf("resent %d times without the user", n)
		}
	})
}

// Promise broken: a typed comment is never discarded by accident (DECISIONS 7).
// Repro: cmd-K, type a long comment, close the window (or crash), reopen: it is gone.
func TestZZReview1CloseWhileComposingKeepsTypedComment(t *testing.T) {
	l, o := newLoop(t)
	s := newSurface(t, l.W)
	s.settle()
	d := s.driver()
	d.GoTo("func Dist")
	d.Chord('K', 0)
	d.Type("a long careful comment I typed for two minutes")
	if !l.W.Composing() {
		t.Fatal("comment box not open")
	}
	l.Close()
	l2, _ := zzReopen(t, o)
	if !l2.W.Composing() && len(l2.W.commentsBy("a long careful comment I typed for two minutes")) == 0 {
		t.Fatal("closing the window while the comment box was open threw the typed comment away")
	}
}

// Promise broken: DECISIONS shortcut table, "cmd-enter | anywhere | save, seal the draft
// comments, send". Repro: cmd-K, type, cmd-enter (not enter): nothing is sent.
func TestZZReview1CmdEnterInCommentBoxSends(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()
	d := s.driver()
	d.GoTo("func Dist")
	d.Chord('K', 0)
	d.Type("say the unit")
	d.Press("ctrl-alt-enter")
	s.settle()
	if n := len(l.Book.Batches()); n != 1 {
		t.Fatalf("cmd-enter in the comment box made %d batches, want 1 (it only added the comment)", n)
	}
}

// Comments placed before a restart are painted on the same text after it, and
// follow typing above them (anchor by revision + content, DECISIONS 2 and 6).
func TestZZReview1AnchorsAfterRestartFollowTyping(t *testing.T) {
	l, o := newLoop(t)
	s := newSurface(t, l.W)
	s.settle()
	d := s.driver()
	if err := d.Select("func Dist(p, q Point) float64"); err != nil {
		t.Fatal(err)
	}
	d.Chord('K', 0)
	d.Type("rename p to a")
	d.Key(port.KeyEnter, 0)
	l.Close()
	l2, s2 := zzReopen(t, o)
	d2 := s2.driver()
	d2.GoTo("package geometry")
	d2.Type("// unsaved line typed after the restart\n")
	s2.frame()
	text := l2.W.Text()
	rs := l2.W.CommentRanges()
	if len(rs) != 1 {
		t.Fatalf("%d ranges painted, want 1", len(rs))
	}
	if got := text[rs[0][0]:rs[0][1]]; got != "func Dist(p, q Point) float64" {
		t.Fatalf("after restart + typing the comment paints %q", got)
	}
}
