//go:build darwin || cgo

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// kgz tour FILE (notes/design/22-tours.md, landing 1): the file is read
// and parsed here, then shown as one tab; a bad tour shows nothing and
// every reason is printed.
func TestKgzTour(t *testing.T) {
	x := startLive(t)
	env := map[string]string{sock.EnvSocket: x.sock, sock.EnvSession: "term-3"}
	sub := filepath.Join(x.root, "sub")
	os.MkdirAll(sub, 0o755)
	for _, f := range []string{"b", "c"} {
		var b strings.Builder
		for i := 1; i <= 9; i++ {
			fmt.Fprintf(&b, "%s line %d\n", f, i)
		}
		os.WriteFile(filepath.Join(sub, f+".go"), []byte(b.String()), 0o644)
	}
	dir := t.TempDir() // outside the worktree, as an agent writes it
	tour := filepath.Join(dir, "tour.txt")
	os.WriteFile(tour, []byte("# How b meets c\r\n\r\nThe answer, in one line.\r\n\r\nb begins here.\r\nsub/b.go:2-3\r\n\r\nc answers.\r\nsub/c.go:5-6\r\n"), 0o644)
	code, out, errs := x.dt(t, env, sub, "tour", tour)
	if code != exitOK || !strings.Contains(out, "found        sub/b.go:2-3") || !strings.Contains(out, "found        sub/c.go:5-6") || !strings.Contains(out, "a tour of 2 stop(s) shown") {
		t.Fatalf("exit %d, %q %q", code, out, errs)
	}
	var d string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		x.off.Frame(time.Now())
		if d = x.l.W.MultibufferDump(); strings.Contains(d, "b line 3") && strings.Contains(d, "c line 6") {
			break
		}
	}
	if i, j, k := strings.Index(d, "item: 1 of 2 b begins here."), strings.Index(d, "b line 2"), strings.Index(d, "item: 2 of 2 c answers."); i < 0 || j < i || k < j || x.l.W.Focus() != "results" {
		t.Fatalf("focus %s:\n%s", x.l.W.Focus(), d)
	}

	// bad: refused at the terminal, every reason with its numbers; nothing changes
	os.WriteFile(tour, []byte("# T\n\nwhy\nsub/b.go:1-70\n\n"+strings.Repeat("w ", 70)+"\n"), 0o644)
	code, out, errs = x.dt(t, env, sub, "tour", tour)
	if code != exitUsage || out != "" || !strings.Contains(errs, "names 70 lines (limit 60)") || !strings.Contains(errs, "has 70 words (limit 60)") {
		t.Fatalf("exit %d, %q %q", code, out, errs)
	}
	// a stop the editor refuses: no file, past the end
	os.WriteFile(tour, []byte("# T\n\nwhy\nsub/b.go:1-2\n\nno such\nsub/nope.go:1\n\nlate\nsub/c.go:8-11\n"), 0o644)
	code, out, errs = x.dt(t, env, sub, "tour", tour)
	if code != exitEditor || out != "" || !strings.Contains(errs, "2 of 3 stops cannot be shown; nothing was shown") || !strings.Contains(errs, "sub/nope.go:1") || !strings.Contains(errs, "sub/c.go:8-11: the file has 10 line(s)") {
		t.Fatalf("exit %d, %q %q", code, out, errs)
	}
	if x.l.W.MultibufferDump() != d {
		t.Fatalf("a refused tour changed the tab:\n%s", x.l.W.MultibufferDump())
	}
}

func TestKgzTourBeforeTheEditor(t *testing.T) {
	dir := t.TempDir()
	run := func(stdin string, args ...string) (int, string) {
		var out, errb bytes.Buffer
		code := runClient(args, clientEnv{getenv: func(string) string { return "" }, cwd: dir, stdin: strings.NewReader(stdin), stdout: &out, stderr: &errb, dir: dir})
		return code, errb.String()
	}
	if code, msg := run("", "tour"); code != exitUsage || !strings.Contains(msg, "expects one FILE") {
		t.Fatalf("%d %q", code, msg)
	}
	if code, msg := run("# T\n", "tour", "-"); code != exitUsage || !strings.Contains(msg, "no stops") {
		t.Fatalf("%d %q", code, msg)
	}
	if code, msg := run("why\na.go:1\n", "tour", "-"); code != exitUsage || !strings.Contains(msg, "no title") {
		t.Fatalf("%d %q", code, msg)
	}
	big := "# T\n\nwhy\na.go:1\n" + strings.Repeat("x\n", wire.TourMaxFile/2)
	if code, msg := run(big, "tour", "-"); code != exitUsage || !strings.Contains(msg, "larger than") {
		t.Fatalf("%d %q", code, msg)
	}
	// well formed: it gets as far as looking for the editor
	if code, msg := run("# T\n\nwhy\na.go:1\n", "tour", "-"); code != exitNoInstance {
		t.Fatalf("%d %q", code, msg)
	}
}
