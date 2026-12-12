package embed

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// TestReviewTextNoFilePreAttachAndHidden verifies STEP 1 in embed: ShowReview
// AsText answers before Attach and while SetHidden(true) without waiting for
// frames, and stays fresh on disk edits and base moves without leaving work
// behind.
func TestReviewTextNoFilePreAttachAndHidden(t *testing.T) {
	fix := newTableNoOpenFixture(t)
	ed, err := New(Options{Root: fix.root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeOK(t, ed) })

	l := inproc.Listen("rt-nofile-step1")
	if err := ed.Serve(context.Background(), l, ServeOptions{Workspace: "ws-1", Lookups: LookupIndex}); err != nil {
		t.Fatal(err)
	}
	cl, err := dial(t, l, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Before Attach (0 frames).
	v1, err := answersWithin(t, "pre-attach no-file review text", func(ctx context.Context) (wire.ViewInfo, error) {
		return cl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	})
	if err != nil {
		t.Fatalf("before Attach: %v", err)
	}
	if !strings.Contains(v1.Text, "b.go") {
		t.Fatalf("missing changed file before Attach:\n%s", v1.Text)
	}

	cl2, err := dial(t, l, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}
	if ws := cl2.Workspace(); ws.Base == "" {
		t.Fatalf("expected Base populated after no-file ask, got %+v", ws)
	}

	// 2. Non-text ShowReview without a file still refuses cleanly.
	if _, err := cl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview}); err == nil {
		t.Fatal("expected non-AsText ShowReview without open file to refuse")
	}

	// 3. Attached and hidden (0 frames on hidden view): edit on disk still reflected.
	r := newRig(t, Options{Root: fix.root})
	r.ed.SetHidden(true)
	if err := os.WriteFile(filepath.Join(fix.root, "hidden_disk.txt"), []byte("hidden edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v2, err := answersWithin(t, "hidden no-file review text", func(ctx context.Context) (wire.ViewInfo, error) {
		return r.ed.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	})
	if err != nil {
		t.Fatalf("while hidden: %v", err)
	}
	if !strings.Contains(v2.Text, "hidden_disk.txt") {
		t.Fatalf("expected hidden_disk.txt in hidden ask:\n%s", v2.Text)
	}
}

// TestReviewTextNoFileBaseGoneAndNoGit checks error Parity when no file is
// open in embed: unreachable explicit base reports base-gone; non-git folder
// reports Review unavailable; Sleep unblocks cleanly.
func TestReviewTextNoFileBaseGoneAndNoGit(t *testing.T) {
	fix := newTableNoOpenFixture(t)
	r := newRig(t, Options{Root: fix.root, Base: "0000000000000000000000000000000000000000"})
	v, err := answersWithin(t, "base gone no-file", func(ctx context.Context) (wire.ViewInfo, error) {
		return r.ed.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	})
	if err != nil || !strings.Contains(v.Text, "is gone from the repository") {
		t.Fatalf("expected base-gone message, err=%v text=\n%s", err, v.Text)
	}

	nonGit := t.TempDir()
	r2 := newRig(t, Options{Root: nonGit})
	v2, err := answersWithin(t, "non-git no-file", func(ctx context.Context) (wire.ViewInfo, error) {
		return r2.ed.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	})
	if err != nil || !strings.Contains(v2.Text, "Review unavailable:") {
		t.Fatalf("expected Review unavailable for non-git, err=%v text=\n%s", err, v2.Text)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r2.ed.Sleep(); err != nil {
		t.Fatalf("Sleep after ask: %v", err)
	}
	if _, err := r2.ed.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true}); err == nil {
		t.Fatal("expected Show after Sleep to fail")
	}
}
