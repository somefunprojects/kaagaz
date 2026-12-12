package ui

import (
	"context"
	"errors"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// A Comment retried with its ID (its answer was lost) adds nothing and
// answers what the first added; the ID reused for another comment is an
// error, not a silent second draft.
func TestControlCommentRetryWithIDAddsOnce(t *testing.T) {
	x := newControlled(t)
	req := wire.CommentRequest{ID: "retry-1", Ref: ref(t, Sample+":5-6"), Body: "why?"}
	var first, again wire.CommentInfo
	if err := x.pump(t, func() (err error) {
		first, err = x.c.Comment(context.Background(), req)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := x.pump(t, func() (err error) {
		again, err = x.c.Comment(context.Background(), req)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if again.ID != first.ID || again.Drafts != 1 || x.l.W.Summary().Drafts != 1 {
		t.Fatalf("a retry added a second draft: first %+v, again %+v, drafts %d", first, again, x.l.W.Summary().Drafts)
	}
	other := req
	other.Body = "something else"
	if err := x.pump(t, func() error {
		_, err := x.c.Comment(context.Background(), other)
		return err
	}); !errors.Is(err, wire.ErrBadRequest) {
		t.Fatalf("an ID reused for another comment: %v", err)
	}
	if x.l.W.Summary().Drafts != 1 {
		t.Fatal("the reused ID added a draft")
	}
}

// The editor states its workspace (the worktree's identity) in the
// handshake; two worktrees are told apart.
func TestControlStatesItsWorkspace(t *testing.T) {
	x := newControlled(t)
	ws := x.c.Workspace()
	if ws.Worktree == "" {
		t.Fatalf("the editor states no worktree identity: %+v", ws)
	}
	other := newControlled(t)
	if other.c.Workspace().Worktree == ws.Worktree {
		t.Fatal("two worktrees state the same identity")
	}
}
