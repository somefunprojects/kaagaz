package textsink_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/textsink"
)

// slowTypist types into one terminal "t1". Each Type call is recorded on
// entry and then waits for release (if set). fail, if set, is returned
// after the text was (partly) typed.
type slowTypist struct {
	mu      sync.Mutex
	entered chan string
	release chan struct{}
	typed   []string
	fail    error
}

func (s *slowTypist) Terminals(context.Context) ([]agentport.SessionInfo, error) {
	return []agentport.SessionInfo{{ID: "t1", Title: "claude in tmux", Root: "/w"}}, nil
}

func (s *slowTypist) Type(_ context.Context, id agentport.SessionID, text string) error {
	s.mu.Lock()
	s.typed = append(s.typed, string(id)+"|"+text)
	fail := s.fail
	s.mu.Unlock()
	if s.entered != nil {
		s.entered <- text
	}
	if s.release != nil {
		<-s.release
	}
	return fail
}

// Class: at-most-one-at-a-time per text session (promise 3). Two Outboxes
// (two windows) over one text sink send different batches to the same
// terminal at the same moment. The "waiting" check and the mark are not one
// step, so both pass the check and both are typed into the terminal, the
// second over the first.
func TestZZReviewRoutesTwoSendersOneTerminal(t *testing.T) {
	ty := &slowTypist{entered: make(chan string, 2), release: make(chan struct{})}
	p := textsink.New(ty, nil, "")
	ctx := context.Background()
	errs := make(chan error, 2)
	go func() { _, err := p.Send(ctx, "t1", agentport.Prompt{Text: "batch one"}); errs <- err }()
	<-ty.entered // the first is being typed
	go func() { _, err := p.Send(ctx, "t1", agentport.Prompt{Text: "batch two"}); errs <- err }()
	select {
	case txt := <-ty.entered:
		close(ty.release)
		<-errs
		<-errs
		t.Fatalf("%q was typed into the terminal while the previous batch was still being typed", txt)
	case err := <-errs:
		close(ty.release)
		<-errs
		if !errors.Is(err, agentport.ErrBusy) {
			t.Fatalf("second send: %v, want ErrBusy", err)
		}
	case <-time.After(2 * time.Second):
		close(ty.release)
		t.Fatal("second send neither refused nor typed")
	}
}

// Class: honest state after a partial hand-over (promises 3 and 4). A
// Typist that typed half the text and then failed leaves that half in the
// terminal. The batch is Uncertain, but the session reports Idle, so the
// next batch (after the human abandons the first, or from another window)
// is typed straight onto the half-typed line and submitted with it. The
// session must not be idle until a human says the terminal is clear.
func TestZZReviewRoutesHalfTypedLeavesSessionIdle(t *testing.T) {
	ty := &slowTypist{fail: errors.New("pty closed after 512 bytes")}
	p := textsink.New(ty, nil, "")
	ctx := context.Background()
	if _, err := p.Send(ctx, "t1", agentport.Prompt{Text: "batch one"}); !errors.Is(err, agentport.ErrUncertain) {
		t.Fatalf("partial type: %v, want ErrUncertain", err)
	}
	list, err := p.Sessions(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("sessions %v %v", list, err)
	}
	if list[0].State == agentport.StateIdle {
		t.Error("after a half-typed batch the terminal session reports idle: the next batch would be typed onto the leftover text")
	}
	ty.mu.Lock()
	ty.fail = nil
	ty.mu.Unlock()
	if _, err := p.Send(ctx, "t1", agentport.Prompt{Text: "batch two"}); err == nil {
		t.Errorf("batch two typed onto a half-typed batch one: %q", ty.typed)
	}
}

// Class: no hand-over to a session the route does not have (empty ids,
// route prefix parsing). "text:" (an empty session id), the clipboard's
// name when there is no clipboard, and an unknown terminal are not
// sessions this route lists, yet Send hands the text to Typist.Type for
// them, leaving it to the Typist to guess which terminal "" means.
func TestZZReviewRoutesUnlistedIDNeverTyped(t *testing.T) {
	ty := &slowTypist{}
	sink := textsink.New(ty, nil, "")
	ctx := context.Background()
	for _, id := range []agentport.SessionID{
		"",
		textsink.ClipboardSession,
		"t2",
	} {
		_, err := sink.Send(ctx, id, agentport.Prompt{Text: "x"})
		if !errors.Is(err, agentport.ErrNoSession) {
			t.Errorf("%q: %v, want ErrNoSession", id, err)
		}
	}
	if len(ty.typed) != 0 {
		t.Fatalf("typed into sessions the route does not list: %q", ty.typed)
	}
}
