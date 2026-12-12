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

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func hyd2EditBuf(t *testing.T, buf *buffer.Buffer, start, end int, text string) {
	t.Helper()
	snap := buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: start, End: end, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

type hyd2HookReadStore struct {
	filestore.Store
	onRead func(ctx context.Context, path string)
}

func (s *hyd2HookReadStore) Read(ctx context.Context, path string) ([]byte, filestore.Identity, error) {
	if s.onRead != nil {
		s.onRead(ctx, path)
	}
	return s.Store.Read(ctx, path)
}

func hyd2SealHeldOne(t *testing.T, initial, target string, lineComment bool, at int) (*Loop, *surface, *g84Port, string, comments.Batch) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	fpath := filepath.Join(root, "f.txt")
	if err := os.WriteFile(fpath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &g84Port{root: root, busy: true}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "f.txt", Font: testFont(), Port: p, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	l.W.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()

	doc := l.W.DocumentOf("f.txt")
	snap := doc.Buf.Snapshot()
	var sel comments.Selection
	if lineComment {
		sel = comments.Selection{Rev: uint64(snap.Rev()), Start: at, End: at, Line: true}
	} else {
		i := strings.Index(initial, target)
		if i < 0 {
			t.Fatalf("%q not in %q", target, initial)
		}
		sel = comments.Selection{Rev: uint64(snap.Rev()), Start: i, End: i + len(target)}
	}
	if _, err := l.Book.Add("f.txt", sel, "the words", comments.Human); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Book.Seal(comments.SealOptions{}); err != nil {
		t.Fatal(err)
	}
	id := l.Book.Batches()[0].ID
	now, err := l.Book.BatchNow(id)
	if err != nil {
		t.Fatal(err)
	}
	return l, s, p, root, now
}

// Attack 1: an edit in the buffer after GetSnap but before the file read.
func TestZZHyd2SendraceBufferEditAfterGetSnapBeforeDiskRead(t *testing.T) {
	t.Run("unsaved_edit_after_getsnap_disk_untouched", func(t *testing.T) {
		l, _, _, _, now := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
		doc := l.W.DocumentOf("f.txt")
		var hooked atomic.Bool
		orig := l.W.cfg.Store
		l.W.cfg.Store = &hyd2HookReadStore{
			Store: orig,
			onRead: func(context.Context, string) {
				if hooked.CompareAndSwap(false, true) {
					i := strings.Index(g84LoopNew, "target new")
					hyd2EditBuf(t, doc.Buf, i, i+len("target new"), "buffer-only")
				}
			},
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.Current || got.Since != nil {
			t.Fatalf("disk untouched, got status=%q (since=%+v), want current", got.Status, got.Since)
		}
	})

	t.Run("edited_and_saved_on_comment_line_before_disk_read", func(t *testing.T) {
		l, _, _, root, now := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
		doc := l.W.DocumentOf("f.txt")
		var hooked atomic.Bool
		orig := l.W.cfg.Store
		l.W.cfg.Store = &hyd2HookReadStore{
			Store: orig,
			onRead: func(context.Context, string) {
				if hooked.CompareAndSwap(false, true) {
					i := strings.Index(g84LoopNew, "target new")
					hyd2EditBuf(t, doc.Buf, i, i+len("target new"), "edited")
					_ = os.WriteFile(filepath.Join(root, "f.txt"), []byte(strings.Replace(g84LoopNew, "target new", "edited", 1)), 0o644)
				}
			},
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.ChangedSince {
			t.Fatalf("real change on disk and buffer between GetSnap and read, got status=%q, want %q", got.Status, comments.ChangedSince)
		}
	})

	t.Run("unsaved_edit_before_getsnap_disk_untouched", func(t *testing.T) {
		l, _, _, _, now := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
		doc := l.W.DocumentOf("f.txt")
		i := strings.Index(g84LoopNew, "target new")
		hyd2EditBuf(t, doc.Buf, i, i+len("target new"), "unsaved-edit")
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status == comments.Current {
			t.Fatalf("unsaved buffer edit on commented line before GetSnap went as Current")
		}
		if got.Status != comments.ChangedSince {
			t.Fatalf("buffer != disk on commented line, got status=%q, want %q", got.Status, comments.ChangedSince)
		}
	})
}

// Attack 2: a disk write between GetSnap and the read.
func TestZZHyd2SendraceDiskWriteAfterGetSnap(t *testing.T) {
	t.Run("write_on_comment_line", func(t *testing.T) {
		l, _, _, root, now := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
		var hooked atomic.Bool
		orig := l.W.cfg.Store
		l.W.cfg.Store = &hyd2HookReadStore{
			Store: orig,
			onRead: func(context.Context, string) {
				if hooked.CompareAndSwap(false, true) {
					_ = os.WriteFile(filepath.Join(root, "f.txt"), []byte(strings.Replace(g84LoopNew, "target new", "changed on disk", 1)), 0o644)
				}
			},
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.ChangedSince {
			t.Fatalf("disk write on commented line after GetSnap delivered as %q, want %q", got.Status, comments.ChangedSince)
		}
	})

	t.Run("write_below_comment_line", func(t *testing.T) {
		l, _, _, root, now := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
		var hooked atomic.Bool
		orig := l.W.cfg.Store
		l.W.cfg.Store = &hyd2HookReadStore{
			Store: orig,
			onRead: func(context.Context, string) {
				if hooked.CompareAndSwap(false, true) {
					_ = os.WriteFile(filepath.Join(root, "f.txt"), []byte(strings.Replace(g84LoopNew, "five", "FIVE", 1)), 0o644)
				}
			},
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.Current || got.Since != nil {
			t.Fatalf("disk write below commented line delivered as %q (since=%+v), want current", got.Status, got.Since)
		}
	})
}

// Attack 3: detach (and doc close) right after GetSnap: snapshot outlives the attachment.
func TestZZHyd2SendraceDetachAndCloseAfterGetSnap(t *testing.T) {
	t.Run("detach_and_doc_close_untouched", func(t *testing.T) {
		l, _, _, _, now := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
		doc := l.W.DocumentOf("f.txt")
		var hooked atomic.Bool
		orig := l.W.cfg.Store
		l.W.cfg.Store = &hyd2HookReadStore{
			Store: orig,
			onRead: func(context.Context, string) {
				if hooked.CompareAndSwap(false, true) {
					_ = l.Book.Detach("f.txt")
					doc.Close()
				}
			},
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.Current || got.Since != nil {
			t.Fatalf("detach+close after GetSnap on untouched file delivered as %q (since=%+v), want current", got.Status, got.Since)
		}
	})

	t.Run("detach_and_disk_changed", func(t *testing.T) {
		l, _, _, root, now := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
		var hooked atomic.Bool
		orig := l.W.cfg.Store
		l.W.cfg.Store = &hyd2HookReadStore{
			Store: orig,
			onRead: func(context.Context, string) {
				if hooked.CompareAndSwap(false, true) {
					_ = l.Book.Detach("f.txt")
					_ = os.WriteFile(filepath.Join(root, "f.txt"), []byte(strings.Replace(g84LoopNew, "target new", "disk edit", 1)), 0o644)
				}
			},
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.ChangedSince {
			t.Fatalf("detach+disk edit after GetSnap delivered as %q, want %q", got.Status, comments.ChangedSince)
		}
	})
}

// Attack 4: a file closed and reopened mid-send.
func TestZZHyd2SendraceCloseAndReopenMidSend(t *testing.T) {
	t.Run("untouched_detach_after_batchnow_attach_before_atsend", func(t *testing.T) {
		l, _, _, _, now := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
		buf := l.W.DocumentOf("f.txt").Buf
		if err := l.Book.Detach("f.txt"); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Book.Attach("f.txt", buf); err != nil {
			t.Fatal(err)
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.Current || got.Since != nil {
			t.Fatalf("untouched close+reopen delivered as %q (since=%+v), want current", got.Status, got.Since)
		}
	})

	t.Run("untouched_detach_and_reattach_during_disk_read", func(t *testing.T) {
		l, _, _, _, now := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
		buf := l.W.DocumentOf("f.txt").Buf
		var hooked atomic.Bool
		orig := l.W.cfg.Store
		l.W.cfg.Store = &hyd2HookReadStore{
			Store: orig,
			onRead: func(context.Context, string) {
				if hooked.CompareAndSwap(false, true) {
					_ = l.Book.Detach("f.txt")
					_, _ = l.Book.Attach("f.txt", buf)
				}
			},
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.Current || got.Since != nil {
			t.Fatalf("close+reopen mid-AtSend delivered as %q (since=%+v), want current", got.Status, got.Since)
		}
	})

	t.Run("moved_while_closed_reopened_before_atsend", func(t *testing.T) {
		l, _, _, root, now := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
		if err := l.Book.Detach("f.txt"); err != nil {
			t.Fatal(err)
		}
		movedText := "zero\na\n" + g84LoopNew
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(movedText), 0o644); err != nil {
			t.Fatal(err)
		}
		l.W.checkDisk()
		// Wait for the open buffer to merge the outside lines, then reattach.
		var buf = l.W.DocumentOf("f.txt").Buf
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if buf.Snapshot().Text().String() == movedText {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if _, err := l.Book.Attach("f.txt", buf); err != nil {
			t.Fatal(err)
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.Moved || got.Now.First != 5 || got.Since == nil || got.Since.Status != comments.Current {
			t.Fatalf("reopened moved file got status=%q now=%+v since=%+v, want Moved@5 with Since=Current",
				got.Status, got.Now, got.Since)
		}
	})
}

// Attack 5: empty-line comment (QuoteLen == 0) both attached and not attached.
func TestZZHyd2SendraceEmptyLineComment(t *testing.T) {
	const text = "one\n\nthree\n"

	t.Run("attached_untouched", func(t *testing.T) {
		l, _, _, _, now := hyd2SealHeldOne(t, text, "", true, 4)
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.Current || got.Now.First != 2 || got.Since != nil {
			t.Fatalf("attached untouched empty-line got status=%q now=%+v since=%+v, want Current@2", got.Status, got.Now, got.Since)
		}
	})

	t.Run("attached_disk_edited_on_empty_line", func(t *testing.T) {
		l, _, _, root, now := hyd2SealHeldOne(t, text, "", true, 4)
		var hooked atomic.Bool
		orig := l.W.cfg.Store
		l.W.cfg.Store = &hyd2HookReadStore{
			Store: orig,
			onRead: func(context.Context, string) {
				if hooked.CompareAndSwap(false, true) {
					_ = os.WriteFile(filepath.Join(root, "f.txt"), []byte("one\nx\nthree\n"), 0o644)
				}
			},
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.ChangedSince {
			t.Fatalf("attached empty-line edited on disk got status=%q, want %q", got.Status, comments.ChangedSince)
		}
	})

	t.Run("attached_disk_edited_below", func(t *testing.T) {
		l, _, _, root, now := hyd2SealHeldOne(t, text, "", true, 4)
		var hooked atomic.Bool
		orig := l.W.cfg.Store
		l.W.cfg.Store = &hyd2HookReadStore{
			Store: orig,
			onRead: func(context.Context, string) {
				if hooked.CompareAndSwap(false, true) {
					_ = os.WriteFile(filepath.Join(root, "f.txt"), []byte("one\n\nTHREE\n"), 0o644)
				}
			},
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.Current || got.Now.First != 2 {
			t.Fatalf("attached empty-line disk edited below got status=%q now=%+v, want Current@2", got.Status, got.Now)
		}
	})

	// FAILING: when not attached, Saved.FileHash matches the whole disk file
	// byte-for-byte and !Saved.Orphaned, yet QuoteLen == 0 causes AtSend to
	// deliver an untouched file's empty-line comment as status="changed-since".
	t.Run("detached_untouched_saved_matches_disk", func(t *testing.T) {
		l, _, _, _, _ := hyd2SealHeldOne(t, text, "", true, 4)
		id := l.Book.Batches()[0].ID
		if err := l.Book.Detach("f.txt"); err != nil {
			t.Fatal(err)
		}
		now, err := l.Book.BatchNow(id)
		if err != nil {
			t.Fatal(err)
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.Current || got.Now.First != 2 || got.Since != nil {
			t.Fatalf("detached untouched empty-line with matching Saved delivered as status=%q now=%+v since=%+v, want Current@2",
				got.Status, got.Now, got.Since)
		}
	})

	// FAILING (real workspace flow): empty-line comment with no file tab open;
	// send while agent busy -> releaseSendFiles detaches f.txt while Held ->
	// ready() sends untouched file as changed-since.
	t.Run("no_tab_held_busy_then_ready", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		emptyText := "one\ntwo\ntarget new\n\nfive\n"
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(emptyText), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "other.txt"), []byte("other\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		p := &g84Port{root: root, busy: true}
		l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "f.txt", Font: testFont(), Port: p, Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		s := newSurface(t, l.W)
		l.W.Event(s.h, port.FocusEvent{Focused: true})
		s.settle()

		doc := l.W.DocumentOf("f.txt")
		snap := doc.Buf.Snapshot()
		at := strings.Index(emptyText, "\n\n") + 1
		if _, err := l.Book.Add("f.txt", comments.Selection{Rev: uint64(snap.Rev()), Start: at, End: at, Line: true}, "empty line", comments.Human); err != nil {
			t.Fatal(err)
		}
		if err := l.W.Open(s.h, "other.txt", nil); err != nil {
			t.Fatal(err)
		}
		s.until("other.txt open", func() bool { return l.W.DocumentOf("other.txt") != nil })
		l.W.closeTab(s.h, "f.txt")
		s.settle()
		if l.W.DocumentOf("f.txt") != nil {
			t.Fatalf("premise: f.txt still open")
		}

		l.W.Run(s.h, CmdSend)
		s.until("batch held and sendBufs released", func() bool {
			bs := l.Book.Batches()
			return len(bs) == 1 && bs[0].Delivery == comments.Held && len(l.W.sendHeld) == 0 && l.W.DocumentOf("f.txt") == nil
		})
		p.ready()
		s.until("delivered", func() bool { return len(p.prompts()) == 1 })
		it := p.prompts()[0].Items[0]
		if it.Status != comments.Current || it.Now.First != 4 {
			t.Fatalf("untouched empty-line comment without open tab delivered as %q (now=%+v), want Current@4",
				it.Status, it.Now)
		}
	})
}

// Attack 6 + Unchecked Since preservation:
// - Unchecked stale by whitespace/line endings
// - Unchecked moved+checkpointed then detached losing Item.Since
func TestZZHyd2SendraceUncheckedStaleWhitespaceAndSince(t *testing.T) {
	t.Run("stale_saved_whitespace_unattached", func(t *testing.T) {
		l, _, _, root, _ := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
		id := l.Book.Batches()[0].ID
		// External trailing space on line 5 after comment/seal; detach before AtSend.
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(strings.Replace(g84LoopNew, "five\n", "five \n", 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := l.Book.Detach("f.txt"); err != nil {
			t.Fatal(err)
		}
		now, err := l.Book.BatchNow(id)
		if err != nil {
			t.Fatal(err)
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		// By rule ("not attached, only the saved place is evidence"), stale Saved
		// cannot confirm disk and must go as ChangedSince rather than guessing.
		if got.Status != comments.ChangedSince {
			t.Fatalf("unattached with stale Saved hash went as %q, want %q", got.Status, comments.ChangedSince)
		}
	})

	t.Run("stale_saved_crlf_unattached", func(t *testing.T) {
		l, _, _, root, _ := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
		id := l.Book.Batches()[0].ID
		crlf := strings.ReplaceAll(g84LoopNew, "\n", "\r\n")
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(crlf), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := l.Book.Detach("f.txt"); err != nil {
			t.Fatal(err)
		}
		now, err := l.Book.BatchNow(id)
		if err != nil {
			t.Fatal(err)
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.ChangedSince {
			t.Fatalf("unattached with CRLF-stale Saved hash went as %q, want %q", got.Status, comments.ChangedSince)
		}
	})

	// FAILING: Unchecked branch sets it.Since = nil unconditionally, dropping
	// sealed_as / sealed_lines when a comment moved and was checkpointed before
	// detaching.
	t.Run("moved_and_checkpointed_then_detached_keeps_since", func(t *testing.T) {
		l, s, _, root, _ := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
		id := l.Book.Batches()[0].ID
		moved := "zero\n" + g84LoopNew
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(moved), 0o644); err != nil {
			t.Fatal(err)
		}
		l.W.checkDisk()
		s.until("merged", func() bool {
			return l.W.DocumentOf("f.txt").Buf.Snapshot().Text().String() == moved
		})
		s.settle()
		if err := l.Book.Checkpoint("f.txt", nil); err != nil {
			t.Fatal(err)
		}
		if err := l.Book.Detach("f.txt"); err != nil {
			t.Fatal(err)
		}
		now, err := l.Book.BatchNow(id)
		if err != nil {
			t.Fatal(err)
		}
		got := bookSink{l.W}.AtSend(context.Background(), now).Items[0]
		if got.Status != comments.Moved || got.Now.First != 4 {
			t.Fatalf("got status=%q now=%+v, want Moved@4", got.Status, got.Now)
		}
		if got.Since == nil || got.Since.Status != comments.Current || got.Since.Now.First != 3 {
			t.Fatalf("Unchecked path dropped Since: got Since=%+v, want Current@3", got.Since)
		}
	})
}

// Attack 7: multibuffer views holding a document, then closing before AtSend.
func TestZZHyd2SendraceMultibufferView(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "one\ntwo\ntarget line\nfour\n"
	if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "other.txt"), []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &g84Port{root: root, busy: true}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "other.txt", Font: testFont(), Port: p, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	l.W.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()

	if err := l.W.OpenMultibuffer(s.h, []string{"f.txt:1-4", "other.txt:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.until("f.txt attached via mbuf", func() bool { return l.W.DocumentOf("f.txt") != nil })

	doc := l.W.DocumentOf("f.txt")
	snap := doc.Buf.Snapshot()
	i := strings.Index(content, "target line")
	if _, err := l.Book.Add("f.txt", comments.Selection{Rev: uint64(snap.Rev()), Start: i, End: i + len("target line")}, "from mbuf", comments.Human); err != nil {
		t.Fatal(err)
	}
	l.W.Run(s.h, CmdSend)
	s.until("batch held", func() bool {
		bs := l.Book.Batches()
		return len(bs) == 1 && bs[0].Delivery == comments.Held
	})
	// Close the multibuffer results tab: f.txt detaches while batch is Held.
	l.W.closeResults(s.h, l.W.resultsTab(l.W.listResults()), false)
	s.until("f.txt detached", func() bool { return l.W.DocumentOf("f.txt") == nil })
	p.ready()
	s.until("delivered", func() bool { return len(p.prompts()) == 1 })
	it := p.prompts()[0].Items[0]
	if it.Status != comments.Current || it.Now.First != 3 || it.Since != nil {
		t.Fatalf("multibuffer untouched file delivered as %q (now=%+v, since=%+v), want Current@3", it.Status, it.Now, it.Since)
	}
}

// Attack 8 + R101/R102: remote workspace via agentport.Outbox and no Book lock held across disk read.
func TestZZHyd2SendraceRemoteAndAgentportOutbox(t *testing.T) {
	virtualRoot := "/remote/hyd2-ws"
	content := "alpha\nbeta\ngamma\n"
	m := newMemStore(map[string]string{
		virtualRoot + "/a.go": content,
	})
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()

	p := &g84Port{root: virtualRoot, busy: true}
	w, err := New(Config{
		Root:   virtualRoot,
		Remote: true,
		Store:  m,
		Font:   testFont(),
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   p,
		Strict: true,
	}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	var docReady bool
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var cv testCanvas
		w.Frame(nopHost{}, port.FrameInfo{Size: port.Point{X: 800, Y: 600}, Scale: 1}, &cv, testShaper{})
		if w.DocumentOf("a.go") != nil {
			docReady = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !docReady {
		t.Fatal("remote doc never opened")
	}

	doc := w.DocumentOf("a.go")
	snap := doc.Buf.Snapshot()
	i := strings.Index(content, "beta")
	if _, err := book.Add("a.go", comments.Selection{Rev: uint64(snap.Rev()), Start: i, End: i + 4}, "remote note", comments.Human); err != nil {
		t.Fatal(err)
	}
	b, err := book.Seal(comments.SealOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.outbox.Send(b, "g84"); err != nil {
		t.Fatal(err)
	}
	// Wait for session subscription and Held state, then detach a.go while Held.
	var heldReady bool
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var cv testCanvas
		w.Frame(nopHost{}, port.FrameInfo{Size: port.Point{X: 800, Y: 600}, Scale: 1}, &cv, testShaper{})
		p.mu.Lock()
		subscribed := p.fn != nil
		p.mu.Unlock()
		if bs := book.Batches(); subscribed && len(bs) == 1 && bs[0].Delivery == comments.Held {
			heldReady = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !heldReady {
		t.Fatal("remote outbox never subscribed and reached Held")
	}
	if err := book.Detach("a.go"); err != nil {
		t.Fatal(err)
	}
	p.ready()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(p.prompts()) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(p.prompts()) != 1 {
		t.Fatal("remote outbox never delivered")
	}
	it := p.prompts()[0].Items[0]
	if it.Status != comments.Current || it.Now.First != 2 || it.Since != nil {
		t.Fatalf("remote untouched file delivered as %q (now=%+v, since=%+v), want Current@2", it.Status, it.Now, it.Since)
	}
}

func TestZZHyd2SendraceNoLockAcrossDiskRead(t *testing.T) {
	l, _, _, _, now := hyd2SealHeldOne(t, g84LoopNew, "target new", false, 0)
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	orig := l.W.cfg.Store
	l.W.cfg.Store = &hyd2HookReadStore{
		Store: orig,
		onRead: func(context.Context, string) {
			once.Do(func() {
				close(entered)
				<-release
			})
		},
	}

	done := make(chan comments.Batch, 1)
	go func() {
		done <- bookSink{l.W}.AtSend(context.Background(), now)
	}()

	<-entered
	bookDone := make(chan struct{})
	go func() {
		defer close(bookDone)
		_, _, _ = l.Book.GetSnap(now.Items[0].Comment)
		_ = l.Book.Detach("f.txt")
	}()

	select {
	case <-bookDone:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("Book lock was held across Store.Read in AtSend (R101/R102)")
	}
	close(release)
	got := <-done
	if got.Items[0].Status != comments.Current {
		t.Fatalf("after unblocked read, got %q, want current", got.Items[0].Status)
	}
}
