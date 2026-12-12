//go:build darwin || cgo

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// dtWithStdin runs a client command against x with explicit stdin while frames
// draw, returning its exit code, stdout and stderr.
func (x *live) dtWithStdin(t *testing.T, env map[string]string, cwd, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	done := make(chan int, 1)
	ce := clientEnv{
		getenv: func(k string) string { return env[k] },
		cwd:    cwd,
		stdin:  strings.NewReader(stdin),
		stdout: &out,
		stderr: &errb,
		dir:    filepath.Dir(x.sock),
	}
	go func() { done <- runClient(args, ce) }()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		select {
		case code := <-done:
			x.off.Frame(time.Now())
			return code, out.String(), errb.String()
		default:
		}
		x.off.Frame(time.Now())
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("dtWithStdin did not return")
	return 0, "", ""
}

// TestKgzTourStopPathsRelativeToWorktreeRoot checks that a relative stop path
// in a kgz tour file resolves relative to the editor's workspace root whatever
// directory kgz runs from (root, subdirectory, outside the worktree), while
// command-line arguments stay cwd-relative, escapes and absolute paths are
// refused, and every refusal reason is printed.
func TestKgzTourStopPathsRelativeToWorktreeRoot(t *testing.T) {
	x := startLive(t)
	env := map[string]string{sock.EnvSocket: x.sock, sock.EnvSession: "term-1"}

	sub := filepath.Join(x.root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"b", "c"} {
		var b strings.Builder
		for i := 1; i <= 9; i++ {
			fmt.Fprintf(&b, "%s line %d\n", f, i)
		}
		if err := os.WriteFile(filepath.Join(sub, f+".go"), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Create a file one level above x.root so ../escape.go actually exists on disk.
	escapeFile := filepath.Join(filepath.Dir(x.root), "escape.go")
	if err := os.WriteFile(escapeFile, []byte("package escape\nvar Secret = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	tourPath := filepath.Join(outside, "tour.txt")
	goodTour := "# Worktree relative\n\nSummary.\n\nFirst stop.\nsub/b.go:2-3\n\nSecond stop.\nsub/c.go:5-6\n"
	if err := os.WriteFile(tourPath, []byte(goodTour), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Same tour file from root, subdirectory, and outside the worktree: same stops resolve.
	cwds := []struct {
		name string
		dir  string
	}{
		{"root", x.root},
		{"subdir", sub},
		{"outside", outside},
	}
	var wantOut string
	for i, c := range cwds {
		code, out, errs := x.dt(t, env, c.dir, "tour", tourPath)
		if code != exitOK || errs != "" {
			t.Fatalf("%s: exit %d, out %q, err %q", c.name, code, out, errs)
		}
		if !strings.Contains(out, "found        sub/b.go:2-3") || !strings.Contains(out, "found        sub/c.go:5-6") || !strings.Contains(out, "a tour of 2 stop(s) shown") {
			t.Fatalf("%s: unexpected stdout:\n%s", c.name, out)
		}
		if i == 0 {
			wantOut = out
		} else if out != wantOut {
			t.Fatalf("%s: stdout differed from root:\ngot:\n%s\nwant:\n%s", c.name, out, wantOut)
		}
	}

	// 2. Tour piped on stdin from a subdirectory resolves worktree-relative stops.
	code, out, errs := x.dtWithStdin(t, env, sub, goodTour, "tour", "-")
	if code != exitOK || errs != "" || out != wantOut {
		t.Fatalf("stdin from subdir: exit %d, out %q (want %q), err %q", code, out, wantOut, errs)
	}

	// 3. Same refused tour from root, subdirectory, and outside: identical refusal with every reason.
	badTour := "# Bad\n\nFirst ok.\nsub/b.go:1-2\n\nMissing file.\nsub/nope.go:1-2\n\nPast end.\nsub/c.go:8-15\n"
	badPath := filepath.Join(outside, "bad.txt")
	if err := os.WriteFile(badPath, []byte(badTour), 0o644); err != nil {
		t.Fatal(err)
	}
	var wantErr string
	for i, c := range cwds {
		code, out, errs := x.dt(t, env, c.dir, "tour", badPath)
		if code != exitEditor || out != "" {
			t.Fatalf("refused from %s: exit %d, out %q, err %q", c.name, code, out, errs)
		}
		for _, want := range []string{"2 of 3 stops cannot be shown; nothing was shown", "sub/nope.go:1-2", "sub/c.go:8-15: the file has 10 line(s)"} {
			if !strings.Contains(errs, want) {
				t.Fatalf("refused from %s missing %q in:\n%s", c.name, want, errs)
			}
		}
		if i == 0 {
			wantErr = errs
		} else if errs != wantErr {
			t.Fatalf("refused from %s differed from root:\ngot:\n%s\nwant:\n%s", c.name, errs, wantErr)
		}
	}

	// 4. Stop ../escape.go escaping the worktree root is refused from every cwd.
	escapeTour := "# Escape\n\nEscapes root.\n../escape.go:1-2\n\nAlso missing.\nmissing.go:1\n"
	for _, c := range cwds {
		code, out, errs := x.dtWithStdin(t, env, c.dir, escapeTour, "tour", "-")
		if code != exitEditor || out != "" {
			t.Fatalf("escape from %s: exit %d, out %q, err %q", c.name, code, out, errs)
		}
		if !strings.Contains(errs, "outside") || !strings.Contains(errs, "../escape.go:1-2") || !strings.Contains(errs, "missing.go:1") {
			t.Fatalf("escape from %s: expected outside and missing reasons, got:\n%s", c.name, errs)
		}
	}

	// 5. Absolute stop path is refused at parse time with "use a path relative to the worktree",
	// alongside any other parse-time problems.
	absStopTour := "# Abs\n\nAbs path.\n/abs/a.go:1-2\n\nToo long.\nsub/b.go:1-70\n"
	for _, c := range cwds {
		code, out, errs := x.dtWithStdin(t, env, c.dir, absStopTour, "tour", "-")
		if code != exitUsage || out != "" {
			t.Fatalf("abs from %s: exit %d, out %q, err %q", c.name, code, out, errs)
		}
		if !strings.Contains(errs, "use a path relative to the worktree") || !strings.Contains(errs, "names 70 lines (limit 60)") {
			t.Fatalf("abs from %s: expected both reasons, got:\n%s", c.name, errs)
		}
	}

	// 6. Command-line arguments (kgz open FILE, kgz show --refs REF) stay cwd-relative.
	code, out, errs = x.dt(t, env, sub, "open", "b.go:2-3")
	if code != exitOK || errs != "" || !strings.Contains(out, "sub/b.go:2-3") {
		t.Fatalf("kgz open from subdir: exit %d, out %q, err %q", code, out, errs)
	}
	// The tour FILE argument itself also stays cwd-relative.
	localTour := filepath.Join(sub, "local-tour.txt")
	if err := os.WriteFile(localTour, []byte(goodTour), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs = x.dt(t, env, sub, "tour", "local-tour.txt")
	if code != exitOK || errs != "" || out != wantOut {
		t.Fatalf("relative FILE arg from subdir: exit %d, out %q, err %q", code, out, errs)
	}
}

// TestKgzReviewOrderStopPathsRelativeToWorktreeRoot checks that kgz review
// order resolves stop paths relative to the worktree root from root, subdir,
// and outside the worktree, and refuses escaping and absolute paths.
func TestKgzReviewOrderStopPathsRelativeToWorktreeRoot(t *testing.T) {
	x := startLive(t)
	sub := filepath.Join(x.root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	subFile := filepath.Join(sub, "added.go")
	if err := os.WriteFile(subFile, []byte("package sub\n\nfunc Added() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	escapeFile := filepath.Join(filepath.Dir(x.root), "escape_order.go")
	if err := os.WriteFile(escapeFile, []byte("package escape\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if code, out, errs := x.dt(t, nil, x.root, "review"); code != exitOK || out != "review shown\n" {
		t.Fatalf("kgz review: %d %q %q", code, out, errs)
	}
	for end := time.Now().Add(20 * time.Second); len(x.l.W.ReviewItems()) == 0 || x.l.W.Busy(); {
		if time.Now().After(end) {
			t.Fatal("no review of the change")
		}
		x.off.Frame(time.Now())
		time.Sleep(2 * time.Millisecond)
	}

	outside := t.TempDir()
	orderFile := filepath.Join(outside, "order.txt")
	if err := os.WriteFile(orderFile, []byte("# flow\nAdded file.\nsub/added.go:1-3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cwds := []struct {
		name string
		dir  string
	}{
		{"root", x.root},
		{"subdir", sub},
		{"outside", outside},
	}
	for _, c := range cwds {
		code, out, errs := x.dt(t, nil, c.dir, "review", "order", orderFile)
		if code != exitOK || errs != "" || !strings.HasPrefix(out, "order set: 1 stops, 0 context\n") {
			t.Fatalf("order from %s: exit %d, out %q, err %q", c.name, code, out, errs)
		}
	}
	// Escaping path is refused.
	code, _, errs := x.dtWithStdin(t, nil, sub, "../escape_order.go:1\n", "review", "order", "-")
	if code != exitEditor || !strings.Contains(errs, "the order was not set") || !strings.Contains(errs, "../escape_order.go:1") {
		t.Fatalf("order escape: exit %d, err %q", code, errs)
	}
	// Absolute path is refused with "use a path relative to the worktree".
	code, _, errs = x.dtWithStdin(t, nil, sub, "/abs/added.go:1\n", "review", "order", "-")
	if code != exitUsage || !strings.Contains(errs, "use a path relative to the worktree") {
		t.Fatalf("order abs: exit %d, err %q", code, errs)
	}
}

// TestKgzTourRemoteServerRootRelative checks that kgz tour against a remote
// editor (remote/server ServeDTListener -> remote.Client -> remote ui.Control)
// sends worktree-relative stop paths that resolve against the remote root
// whatever local directory kgz runs from, and refuses escaping paths.
func TestKgzTourRemoteServerRootRelative(t *testing.T) {
	base, err := os.MkdirTemp("", "kgzrem")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })

	root := filepath.Join(base, "ws")
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "r.go"), []byte("package sub\n\nfunc R() int {\n\treturn 42\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "outside.go"), []byte("package outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{
		Root:         root,
		WorkspaceID:  "ws-rem",
		Machine:      "mach-rem",
		PollInterval: 50 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      srv.Root(),
		Workspace: wire.Workspace{ID: "ws-rem"},
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = srv.ServeStream(ctx, c2) }()
			return c1, nil
		},
		BackoffMin:   20 * time.Millisecond,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	if err := rc.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	ws, err := ui.NewEmpty(ui.Config{
		Root:   srv.Root(),
		Store:  rc.Store(),
		Remote: true,
		Font:   port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14},
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ctl := ui.NewControl(ws, wire.NewHub(nil))
	rc.SetEditor(ctl)

	off, err := giosurface.NewOffscreen(ws, giosurface.OffscreenOptions{Width: 900, Height: 600, Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer off.Release()

	sockPath := filepath.Join(base, "dt.sock")
	ln, err := sock.Listen(sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() { _ = srv.ServeDTListener(ctx, ln) }()

	runRemote := func(cwd, stdin string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		done := make(chan int, 1)
		env := map[string]string{sock.EnvSocket: sockPath, sock.EnvWorkspace: "ws-rem"}
		ce := clientEnv{
			getenv: func(k string) string { return env[k] },
			cwd:    cwd,
			stdin:  strings.NewReader(stdin),
			stdout: &out,
			stderr: &errb,
			dir:    base,
		}
		go func() { done <- runClient(args, ce) }()
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); {
			select {
			case code := <-done:
				off.Frame(time.Now())
				return code, out.String(), errb.String()
			default:
			}
			off.Frame(time.Now())
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatal("remote kgz did not return")
		return 0, "", ""
	}

	goodTour := "# Remote tour\n\nRemote stop.\nsub/r.go:3-5\n"
	outside := t.TempDir()
	for _, c := range []struct{ name, dir string }{
		{"root", root},
		{"subdir", sub},
		{"outside", outside},
	} {
		code, out, errs := runRemote(c.dir, goodTour, "tour", "-")
		if code != exitOK || errs != "" || !strings.Contains(out, "found        sub/r.go:3-5") || !strings.Contains(out, "a tour of 1 stop(s) shown") {
			t.Fatalf("remote from %s: exit %d, out %q, err %q", c.name, code, out, errs)
		}
	}

	// Escaping path is refused over remote/server too.
	code, out, errs := runRemote(sub, "# Escape\n\nBad.\n../outside.go:1\n", "tour", "-")
	if code != exitEditor || out != "" || !strings.Contains(errs, "outside") {
		t.Fatalf("remote escape: exit %d, out %q, err %q", code, out, errs)
	}
}
