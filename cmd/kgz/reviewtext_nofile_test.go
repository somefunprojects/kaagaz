package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/embed"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

func initNoFileGitRepo(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))

	root := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := testgit.Command("", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package main\n\nfunc A() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "a.go")
	git("commit", "-q", "-m", "init")
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package main\n\nfunc A() int { return 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// TestKgzReviewTextBeforeAttachAndHidden checks the end-to-end embed + wire +
// kgz pipeline BEFORE Attach and while hidden with no file open.
func TestKgzReviewTextBeforeAttachAndHidden(t *testing.T) {
	root := initNoFileGitRepo(t)
	state := filepath.Join(t.TempDir(), "state")

	ed, err := embed.New(embed.Options{Root: root, StateDir: state})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := ed.Close(); err != nil {
			t.Errorf("close editor: %v", err)
		}
		<-ed.Done()
	}()

	l := inproc.Listen("kgz-nofile-preattach")
	defer l.Close()
	if err := ed.Serve(context.Background(), l, embed.ServeOptions{Workspace: "ws-1"}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := l.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cl, err := wire.NewClient(ctx, conn, wire.Options{Workspace: wire.Workspace{ID: "ws-1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	// 1. Before Attach: kgz review text answers with the review diff.
	out, errs, err := runReviewText(t, cl, "--all")
	if err != nil {
		t.Fatalf("before Attach: %v (stderr=%q)", err, errs)
	}
	if !strings.Contains(out, "a.go") || !strings.Contains(out, "func A() int") {
		t.Fatalf("expected a.go diff before Attach, got:\n%s", out)
	}
	conn2, err := l.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cl2, err := wire.NewClient(ctx, conn2, wire.Options{Workspace: wire.Workspace{ID: "ws-1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer cl2.Close()
	if wsInfo := cl2.Workspace(); wsInfo.Base == "" {
		t.Fatalf("expected Workspace.Base on follow-up connect after ask, got %+v", wsInfo)
	}

	// 2. Non-text ShowReview with no file open still refuses cleanly.
	if _, err := cl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview}); err == nil {
		t.Fatal("expected ShowReview (non-AsText) with no file open to refuse")
	}

	// 3. SetHidden(true) with a fresh disk edit still answers cleanly.
	ed.SetHidden(true)
	if err := os.WriteFile(filepath.Join(root, "hidden_note.txt"), []byte("created while hidden\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out2, errs2, err := runReviewText(t, cl, "--all")
	if err != nil {
		t.Fatalf("while hidden: %v (stderr=%q)", err, errs2)
	}
	if !strings.Contains(out2, "hidden_note.txt") {
		t.Fatalf("expected hidden_note.txt in hidden ask output, got:\n%s", out2)
	}
}
