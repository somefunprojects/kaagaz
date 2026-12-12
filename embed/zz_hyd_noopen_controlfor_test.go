package embed

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// Invalid or failing Comment / Show requests before any file is open must not
// create a workspace and open a file, and must match post-file answers/codes.
func TestZZHydNoOpenCommentAndShowInvalidDoNotOpenWorkspace(t *testing.T) {
	t.Run("comment_missing_lines", func(t *testing.T) {
		r, l := serveNoFile(t, Options{Root: localRoot(t)})
		c, err := dial(t, l, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
		defer cancel()
		_, err = c.Comment(ctx, wire.CommentRequest{
			ID:   "c1",
			Ref:  wire.Ref{Path: "a.go"},
			Body: "hello",
		})
		if !errors.Is(err, wire.ErrBadRequest) {
			t.Errorf("comment without lines err = %v, want ErrBadRequest", err)
		}
		if r.ed.cl.ws.Load() != nil {
			t.Errorf("failing comment without lines created a workspace and opened %q", r.ed.State().Path)
		}
	})

	t.Run("comment_out_of_range", func(t *testing.T) {
		r, l := serveNoFile(t, Options{Root: localRoot(t)})
		c, err := dial(t, l, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
		defer cancel()
		_, err = c.Comment(ctx, wire.CommentRequest{
			ID:   "c1",
			Ref:  wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 9999, To: 9999}},
			Body: "hello",
		})
		if err == nil {
			t.Fatal("expected error for out-of-range comment")
		}
		if r.ed.cl.ws.Load() != nil {
			t.Errorf("failing out-of-range comment created a workspace and opened %q", r.ed.State().Path)
		}
	})

	t.Run("show_out_of_range", func(t *testing.T) {
		r, l := serveNoFile(t, Options{Root: localRoot(t)})
		c, err := dial(t, l, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
		defer cancel()
		_, err = c.Show(ctx, wire.ShowRequest{
			Kind: wire.ShowFile,
			Ref:  wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 9999, To: 9999}},
		})
		if err == nil {
			t.Fatal("expected error for out-of-range show")
		}
		if r.ed.cl.ws.Load() != nil {
			t.Errorf("failing out-of-range show created a workspace and opened %q", r.ed.State().Path)
		}
	})

	t.Run("show_refs_mixed_with_missing", func(t *testing.T) {
		r, l := serveNoFile(t, Options{Root: localRoot(t)})
		c, err := dial(t, l, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
		defer cancel()
		_, err = c.Show(ctx, wire.ShowRequest{
			Kind: wire.ShowRefs,
			Refs: []wire.Ref{
				{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}},
				{Path: "missing.go", Lines: &wire.LineRange{From: 1, To: 1}},
			},
		})
		if err == nil {
			t.Fatal("expected error for show --refs with missing file")
		}
		if r.ed.cl.ws.Load() != nil {
			t.Errorf("failing show --refs created a workspace and opened %q", r.ed.State().Path)
		}
	})

	t.Run("show_refs_no_refs", func(t *testing.T) {
		r, l := serveNoFile(t, Options{Root: localRoot(t)})
		c, err := dial(t, l, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
		defer cancel()
		early, earlyErr := c.Show(ctx, wire.ShowRequest{
			Kind: wire.ShowRefs,
			Text: "plain prose without refs",
		})
		r.open("a.go", Lines{})
		late, lateErr := c.Show(ctx, wire.ShowRequest{
			Kind: wire.ShowRefs,
			Text: "plain prose without refs",
		})
		if (earlyErr == nil) != (lateErr == nil) || early.Note != late.Note {
			t.Errorf("show --refs with no refs: before = (%+v, %v), after = (%+v, %v)", early, earlyErr, late, lateErr)
		}
	})

	t.Run("comment_unreadable_file", func(t *testing.T) {
		root := localRoot(t)
		unreadable := filepath.Join(root, "secret.go")
		if err := os.WriteFile(unreadable, []byte("package a\n"), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(unreadable, 0o644) })
		if f, err := os.Open(unreadable); err == nil {
			f.Close()
			t.Skip("running as root or chmod 000 still readable")
		}
		r, l := serveNoFile(t, Options{Root: root})
		c, err := dial(t, l, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
		defer cancel()
		_, earlyErr := c.Comment(ctx, wire.CommentRequest{
			ID:   "c1",
			Ref:  wire.Ref{Path: "secret.go", Lines: &wire.LineRange{From: 1, To: 1}},
			Body: "hi",
		})
		r.open("a.go", Lines{})
		_, lateErr := c.Comment(ctx, wire.CommentRequest{
			ID:   "c1",
			Ref:  wire.Ref{Path: "secret.go", Lines: &wire.LineRange{From: 1, To: 1}},
			Body: "hi",
		})
		var ew, lw *wire.Error
		if !errors.As(earlyErr, &ew) || !errors.As(lateErr, &lw) || ew.Code != lw.Code {
			t.Errorf("comment on unreadable file: before = %v, after = %v (want matching wire error code)", earlyErr, lateErr)
		}
	})
}
