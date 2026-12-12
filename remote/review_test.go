package remote_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = testgit.Env("GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func makeRichGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")

	// Commit base files:
	// - mod.go: will be modified with >100 KiB diff to exercise bulk KindData
	// - del.txt: will be deleted
	// - mode.sh: will have mode changed (+x)
	// - bin.dat: binary file modified
	// - .gitignore + ignored_same.log: ignored, tracked, equal to base (no change)
	writeFile := func(rel string, data []byte, perm os.FileMode) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, perm); err != nil {
			t.Fatal(err)
		}
	}

	var baseGo bytes.Buffer
	baseGo.WriteString("package sample\n\nfunc Hello() string {\n\treturn \"old\"\n}\n")
	writeFile("mod.go", baseGo.Bytes(), 0o644)
	writeFile("del.txt", []byte("to be deleted\nline 2\n"), 0o644)
	writeFile("mode.sh", []byte("#!/bin/sh\necho hi\n"), 0o644)
	writeFile("bin.dat", []byte{0x00, 0x01, 0x02, 0x03, 0xff}, 0o644)
	writeFile(".gitignore", []byte("*.log\n"), 0o644)
	writeFile("ignored_same.log", []byte("same log\n"), 0o644)

	runGit(t, dir, "add", "-f", "mod.go", "del.txt", "mode.sh", "bin.dat", ".gitignore", "ignored_same.log")
	runGit(t, dir, "commit", "-m", "base")

	// Now create working-tree changes:
	// 1. Large (>100 KiB) Go modification so serialized ChangeSet exceeds 64 KiB BulkThreshold.
	var bigGo bytes.Buffer
	bigGo.WriteString("package sample\n\nfunc Hello() string {\n\treturn \"new\"\n}\n\n")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&bigGo, "func GeneratedFunc%04d() int { return %d + 123456789 }\n", i, i)
	}
	if bigGo.Len() < 100<<10 {
		t.Fatalf("expected >100 KiB Go file, got %d", bigGo.Len())
	}
	writeFile("mod.go", bigGo.Bytes(), 0o644)

	// 2. Delete del.txt
	if err := os.Remove(filepath.Join(dir, "del.txt")); err != nil {
		t.Fatal(err)
	}

	// 3. Mode change on mode.sh
	if err := os.Chmod(filepath.Join(dir, "mode.sh"), 0o755); err != nil {
		t.Fatal(err)
	}

	// 4. Binary file change
	writeFile("bin.dat", []byte{0x00, 0x09, 0x08, 0x07, 0xfe, 0x00}, 0o644)

	// 5. Added tracked file
	writeFile("added_tracked.go", []byte("package sample\n\nfunc AddedTracked() {}\n"), 0o644)
	runGit(t, dir, "add", "added_tracked.go")

	// 6. Untracked file
	writeFile("untracked.go", []byte("package sample\n\nfunc Untracked() {}\n"), 0o644)

	// 7. Ignored file added
	writeFile("added_ignored.log", []byte("ignored new\n"), 0o644)

	return dir
}

func TestRemoteReviewRoundTripAndBulk(t *testing.T) {
	repoDir := makeRichGitRepo(t)
	virtualRoot := "/remote/virtual/repo"

	// Load locally as the ground-truth oracle.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	localCS, err := changeset.Load(ctx, repoDir, "HEAD", "", changeset.Options{Git: gitsource.Git}) // the server's source (R117 B 3b)
	if err != nil {
		t.Fatalf("local changeset.Load: %v", err)
	}
	localFacts := wsfacts.Gather(ctx, localCS)

	// Serve remotely over a single wire.Peer stream.
	srv, err := server.New(server.Options{
		Root:         repoDir,
		WorkspaceID:  "ws-rev-bulk",
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: virtualRoot,
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	remoteCS, remoteFacts, err := client.LoadReview(ctx, "", changeset.Options{})
	if err != nil {
		t.Fatalf("remote LoadReview: %v", err)
	}

	// Verify cs.Dir is rewritten to client's root, and Base.ReadByHost is true.
	if remoteCS.Dir != virtualRoot {
		t.Fatalf("remoteCS.Dir = %q, want %q", remoteCS.Dir, virtualRoot)
	}
	if !remoteCS.Base.ReadByHost {
		t.Fatalf("expected remoteCS.Base.ReadByHost == true")
	}
	if remoteCS.Base.ID != localCS.Base.ID || remoteCS.Base.Tree != localCS.Base.Tree || remoteCS.Base.Source != localCS.Base.Source || remoteCS.Base.Manifest != localCS.Base.Manifest {
		t.Fatalf("Base mismatch: remote=%+v local=%+v", remoteCS.Base, localCS.Base)
	}
	if remoteCS.Torn != localCS.Torn {
		t.Fatalf("Torn mismatch: remote=%v local=%v", remoteCS.Torn, localCS.Torn)
	}
	// R104: ignored paths are named, not changes (they replaced Excluded);
	// the names cross the wire.
	if len(remoteCS.Ignored) != len(localCS.Ignored) || len(localCS.Ignored) == 0 {
		t.Fatalf("Ignored len mismatch: remote=%d local=%d", len(remoteCS.Ignored), len(localCS.Ignored))
	}
	for i := range localCS.Ignored {
		if remoteCS.Ignored[i] != localCS.Ignored[i] {
			t.Fatalf("Ignored[%d] mismatch: remote=%+v local=%+v", i, remoteCS.Ignored[i], localCS.Ignored[i])
		}
	}

	// Verify every FileChange and its bytes survived without loss.
	if len(remoteCS.Files) != len(localCS.Files) {
		t.Fatalf("Files len mismatch: remote=%d local=%d", len(remoteCS.Files), len(localCS.Files))
	}
	for i, lf := range localCS.Files {
		rf := remoteCS.Files[i]
		if rf.Status != lf.Status || rf.OldPath != lf.OldPath || rf.NewPath != lf.NewPath || rf.Content != lf.Content || rf.Precision != lf.Precision {
			t.Fatalf("file[%d] header mismatch: remote=%+v local=%+v", i, rf, lf)
		}
		if rf.Old.Mode != lf.Old.Mode || rf.New.Mode != lf.New.Mode || rf.Old.Size != lf.Old.Size || rf.New.Size != lf.New.Size || rf.Old.Sum != lf.Old.Sum || rf.New.Sum != lf.New.Sum {
			t.Fatalf("file[%d] (%s) entry meta mismatch", i, lf.Path())
		}
		if !bytes.Equal(rf.Old.Data, lf.Old.Data) || !bytes.Equal(rf.New.Data, lf.New.Data) {
			t.Fatalf("file[%d] (%s) entry bytes mismatch", i, lf.Path())
		}
		if len(rf.Changes) != len(lf.Changes) {
			t.Fatalf("file[%d] (%s) changes len mismatch: %d vs %d", i, lf.Path(), len(rf.Changes), len(lf.Changes))
		}
	}

	// Verify wsfacts.Tracked round-tripped cleanly via SetTracked.
	if remoteFacts == nil || !remoteFacts.IndexKnown {
		t.Fatalf("expected remoteFacts.IndexKnown == true, got %+v", remoteFacts)
	}
	for _, p := range []string{"mod.go", "added_tracked.go", "untracked.go"} {
		lt, lk := localFacts.Tracked(p)
		rt, rk := remoteFacts.Tracked(p)
		if lt != rt || lk != rk {
			t.Fatalf("Facts.Tracked(%q): remote=(%v,%v) local=(%v,%v)", p, rt, rk, lt, lk)
		}
	}

	// Build ledger and reviewdoc on both local and remote and compare!
	localLedger, err := ledger.Build(gounits.Split(localCS))
	if err != nil {
		t.Fatalf("local ledger.Build: %v", err)
	}
	remoteLedger, err := ledger.Build(gounits.Split(remoteCS))
	if err != nil {
		t.Fatalf("remote ledger.Build: %v", err)
	}
	if len(remoteLedger.Atoms) != len(localLedger.Atoms) {
		t.Fatalf("Atoms len mismatch: remote=%d local=%d", len(remoteLedger.Atoms), len(localLedger.Atoms))
	}
	for i := range localLedger.Atoms {
		if remoteLedger.Atoms[i].ID != localLedger.Atoms[i].ID {
			t.Fatalf("Atom[%d] ID mismatch: remote=%v local=%v", i, remoteLedger.Atoms[i].ID, localLedger.Atoms[i].ID)
		}
	}
	if len(remoteLedger.Units) != len(localLedger.Units) {
		t.Fatalf("Units len mismatch: remote=%d local=%d", len(remoteLedger.Units), len(localLedger.Units))
	}
	for i := range localLedger.Units {
		if remoteLedger.Units[i].ID != localLedger.Units[i].ID {
			t.Fatalf("Unit[%d] ID mismatch: remote=%v local=%v", i, remoteLedger.Units[i].ID, localLedger.Units[i].ID)
		}
	}

	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), remoteLedger, reviewdoc.Options{Facts: remoteFacts})
	if err != nil {
		t.Fatalf("reviewdoc.Open: %v", err)
	}
	doc := sess.Doc()
	if err := doc.Covered(); err != nil {
		t.Fatalf("R81 coverage check failed on remote review: %v", err)
	}
	var tb strings.Builder
	for _, r := range doc.Rows {
		for _, ln := range reviewdoc.RowLines(r) {
			tb.WriteString(ln.Text)
			tb.WriteByte('\n')
		}
	}
	txt := tb.String()
	if strings.Contains(txt, claim.NotCovered) {
		t.Fatalf("unexpected NotCovered banner in remote review text")
	}
	if !strings.Contains(txt, "base read by host") {
		t.Fatalf("expected \"base read by host\" in reviewdoc text, got:\n%s", txt[:min(len(txt), 600)])
	}
	c := claim.Of(remoteCS)
	if short := claim.Short(c, func(s string) string { return s }); !strings.Contains(short, "read by host") { // editor speak (2026-12-01)
		t.Fatalf("expected \"read by host\" in claim.Short, got %q", short)
	}
	if since := claim.Since(c, func(s string) string { return s }); !strings.Contains(since, "base read by host") {
		t.Fatalf("expected \"base read by host\" in claim.Since, got %q", since)
	}
}

func TestRemoteReviewMovedAndServerRestart(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\nfunc A() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "a.go")
	runGit(t, dir, "commit", "-m", "init")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\nfunc A() { _ = 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var srvMu sync.Mutex
	srv, err := server.New(server.Options{Root: dir, WorkspaceID: "ws-moved", PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	var srvConn net.Conn

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/virtual/repo",
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			srvMu.Lock()
			cur := srv
			srvConn = c2
			srvMu.Unlock()
			go func() { _ = cur.ServeStream(ctx, c2) }()
			return c1, nil
		},
		BackoffMin:   20 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	cs, _, err := client.LoadReview(ctx, "HEAD", changeset.Options{})
	if err != nil {
		t.Fatalf("LoadReview: %v", err)
	}

	// 1. Unchanged working tree -> ReviewMoved returns "".
	moved, err := client.ReviewMoved(ctx, cs)
	if err != nil {
		t.Fatalf("ReviewMoved (unchanged): %v", err)
	}
	if moved != "" {
		t.Fatalf("expected empty moved when unchanged, got %q", moved)
	}

	// 2. Modify a file on the server -> ReviewMoved returns the changed path.
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\nfunc A() { _ = 2; _ = 3 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	moved, err = client.ReviewMoved(ctx, cs)
	if err != nil {
		t.Fatalf("ReviewMoved (changed): %v", err)
	}
	if moved != "a.go" {
		t.Fatalf("expected moved == \"a.go\", got %q", moved)
	}

	// 3. Restart the server (clearing its review cache) and reconnect ->
	// ReviewMoved MUST return an error (never falsely say unchanged!).
	srv2, err := server.New(server.Options{Root: dir, WorkspaceID: "ws-moved", PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer srv2.Close()

	srvMu.Lock()
	oldSrv := srv
	oldConn := srvConn
	srv = srv2
	srvMu.Unlock()
	_ = oldSrv.Close()
	_ = oldConn.Close()

	// Wait for reconnect to srv2.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, err := client.LoadReview(ctx, "HEAD", changeset.Options{}); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	moved, err = client.ReviewMoved(ctx, cs)
	if err == nil {
		t.Fatalf("expected error from ReviewMoved after server restart, got moved=%q err=nil", moved)
	}
	if !errors.Is(err, wire.ErrNotFound) {
		t.Fatalf("expected wire.ErrNotFound after server restart, got %v", err)
	}
}

func TestRemoteReviewDisconnectAndNonGit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. Non-git remote directory fails fast with a clear error.
	nonGitDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonGitDir, "plain.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Options{Root: nonGitDir, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	var connMu sync.Mutex
	var srvConn net.Conn
	allowNext := make(chan struct{})
	first := true

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/virtual/nongit",
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			connMu.Lock()
			isFirst := first
			first = false
			connMu.Unlock()
			if !isFirst {
				select {
				case <-allowNext:
				case <-dctx.Done():
					return nil, dctx.Err()
				}
			}
			c1, c2 := net.Pipe()
			connMu.Lock()
			srvConn = c2
			connMu.Unlock()
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		BackoffMin:   20 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	if _, _, err := client.LoadReview(ctx, "", changeset.Options{}); err == nil {
		t.Fatalf("expected error loading review in non-git directory")
	} else if !strings.Contains(err.Error(), "git") {
		t.Fatalf("expected clear git error for non-git dir, got %v", err)
	}

	// 2. Disconnected client fails fast with ErrDisconnected.
	connMu.Lock()
	_ = srvConn.Close()
	connMu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if client.Status().State == remote.StateReconnecting {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, _, err := client.LoadReview(ctx, "", changeset.Options{}); !errors.Is(err, remote.ErrDisconnected) {
		t.Fatalf("expected ErrDisconnected when disconnected, got %v", err)
	}

	// 3. Gone client fails fast with ErrGone.
	goneClient, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/virtual/gone",
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			return nil, remote.ErrGone
		},
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer goneClient.Close()
	if _, _, err := goneClient.LoadReview(ctx, "", changeset.Options{}); !errors.Is(err, remote.ErrGone) {
		t.Fatalf("expected ErrGone, got %v", err)
	}
}
