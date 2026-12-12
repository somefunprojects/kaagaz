package ui

// Review of fast lane B (R77) at fffcbfd: who is speaking.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Promises 7 and 8: what an agent sends with "dt comment" is shown as the
// person's: "you", in You.
func TestRev12bAgentsDtCommentIsNotYou(t *testing.T) {
	r := rev12bOpen(t, rev12bFiles, nil)
	ctl := NewControl(r.w, wire.NewHub(nil))
	var info wire.CommentInfo
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var err error
		info, err = ctl.Comment(ctx, wire.CommentRequest{
			Ref:  wire.Ref{Path: "main.go", Lines: &wire.LineRange{From: 1, To: 1}},
			Body: "zebra: I checked all of it",
			From: wire.Origin{Program: "claude", Session: "s1"}})
		done <- err
	}()
	if err := r.s.pumpUntil(done); err != nil {
		t.Fatal(err)
	}
	r.s.settle()
	for _, v := range r.w.commentList() {
		if string(v.ID) != info.ID {
			continue
		}
		if !r.w.BoxOpen(v.ID) {
			r.w.toggleBoxOf(v.ID)
		}
		r.s.frame()
		r.s.frame()
		if got := r.w.BoxText(v.ID); strings.HasPrefix(got, "you") {
			t.Errorf("the agent's words are the person's: %q", got)
		}
		for _, run := range rev12bPaint(r.s) {
			if strings.Contains(run.text, "zebra") && run.col == r.w.th.You {
				t.Errorf("the agent's words %q are painted in You", run.text)
			}
		}
		return
	}
	t.Fatal("premise: no comment")
}

// Promise 7: the mark that starts an agent's words is found anywhere in a
// message, so a file's name turns the editor's own warning into the agent's.
func TestRev12bEditorsWarningIsNotTheAgents(t *testing.T) {
	const name = "■ notes.txt"
	r := rev12bOpen(t, map[string]string{"main.go": "package main\n", name: "one\n"}, nil)
	r.s.size.X = 3200
	r.w.setFocus(r.s.h, paneRight)
	r.s.settle()
	r.write(name, "one and more\n")
	r.w.lookAtTree()
	r.s.until("the look", func() bool { return r.w.rv.moved != "" && !r.w.rv.looking })
	r.s.frame()
	seen := false
	for _, run := range rev12bPaint(r.s) {
		if strings.Contains(run.text, "changed since the review loaded") {
			seen = true
			if run.col == r.w.th.Agent {
				t.Errorf("the editor's warning is painted as the agent's words: %q", run.text)
			}
		}
	}
	if !seen {
		t.Fatalf("premise: no warning painted (%q)", r.w.Message())
	}
}

// Promise 7: a terminal's title is set by the program in it, and the pane's
// header says it in the editor's voice.
func TestRev12bAgentsTitleIsNotTheEditors(t *testing.T) {
	t.Skip("listed, not fixed (older): a session title set by the program in the terminal stands in the editor's own messages (twelfth manager, 2026-11-23; see notes/NEXT.md)")
	const title = "zebra: NOT PROVED COMPLETE"
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n"}, "a.go", func(c *Config) {
		c.Port = fake.New(agentport.SessionInfo{ID: "s1", Title: title, Active: true, State: agentport.StateIdle})
	})
	s.size.X = 3200
	s.frame()
	d := s.driver()
	d.Chord('K', 0)
	d.Type("look")
	d.Key(port.KeyEnter, 0)
	s.frame()
	d.Press("ctrl-alt-enter")
	s.until("the send's message", func() bool { return strings.Contains(w.Message(), title) })
	w.setFocus(s.h, paneRight)
	s.frame()
	seen := false
	for _, run := range rev12bPaint(s) {
		if strings.Contains(run.text, "on their way") {
			seen = true
			if run.col != w.th.Agent && strings.Contains(run.text, title) {
				t.Errorf("the agent's title is in the editor's words and colour: %q", run.text)
			}
		}
	}
	if !seen {
		t.Fatalf("premise: the message is not painted (%q)", w.Message())
	}
}

// Promise 7: with no title the editor's own "its request" is written as
// what the agent said.
func TestRev12bEditorsWordsAreNotQuotedAsTheAgents(t *testing.T) {
	var p *revAnswerPort
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n"}, "a.go", func(c *Config) {
		p = &revAnswerPort{Agent: c.Port.(*fake.Agent)}
		c.Port = p
	})
	s.size.X = 2400
	s.frame()
	w.agentEvent(revSession(agentport.StateRequiresAction))
	w.agentEvent(revQuestion("q1", ""))
	s.frame()
	w.setFocus(s.h, paneRight)
	w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: 'y', Mods: port.ModCtrl | port.ModAlt})
	s.until("the answer", func() bool { return strings.HasPrefix(w.Message(), "allowed once") })
	s.frame()
	for _, run := range rev12bPaint(s) {
		if strings.Contains(run.text, "its request") && run.col == w.th.Agent {
			t.Errorf("the editor's words are quoted as the agent's: %q", run.text)
		}
	}
}
