//go:build darwin || cgo

package main

import (
	"bytes"
	"fmt"
	"github.com/somefunprojects/kaagaz/internal/display"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// live is a dt window's loop, offscreen, listening on a control socket the
// way runLoop sets it up.
type live struct {
	l    *ui.Loop
	off  *giosurface.Offscreen
	sock string
	root string
}

func startLive(t *testing.T) *live {
	t.Helper()
	dir, err := os.MkdirTemp("", "dtc") // short: socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	o := ui.LoopOptions{Font: port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}, ManualAgent: true, Open: ui.Sample}
	l, err := openScratch(filepath.Join(dir, "loop"), true, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "dt.sock")
	addr, stop, err := serveControl(l, wire.NewHub(nil), path)
	if err != nil {
		t.Fatal(err)
	}
	off, err := giosurface.NewOffscreen(l.W, giosurface.OffscreenOptions{Width: 900, Height: 600, Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(); off.Release(); l.Close() })
	root, _ := filepath.EvalSymlinks(filepath.Join(dir, "loop", "ws"))
	return &live{l: l, off: off, sock: addr, root: root}
}

// reviewBuilt draws frames until the window has built its review document
// and has no background work, so a question about the review is answered
// from the document, not "being built".
func (x *live) reviewBuilt(t *testing.T) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		x.off.Frame(time.Now())
		if x.l.W.ReviewComposite().Doc != nil && !x.l.W.Busy() {
			return
		}
		time.Sleep(2 * time.Millisecond) // between frames, as dt does
	}
	t.Fatal("the review document was not built")
}

// dt runs a client command against the instance while the window draws
// frames, and returns its exit code and output.
func (x *live) dt(t *testing.T, env map[string]string, cwd string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	done := make(chan int, 1)
	ce := clientEnv{getenv: func(k string) string { return env[k] }, cwd: cwd, stdin: strings.NewReader(""), stdout: &out, stderr: &errb, dir: filepath.Dir(x.sock)}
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
	t.Fatal("dt did not return")
	return 0, "", ""
}

func TestDtOpenAgainstALiveInstance(t *testing.T) {
	x := startLive(t)
	env := map[string]string{sock.EnvSocket: x.sock, sock.EnvSession: "term-7"}
	code, out, errs := x.dt(t, env, x.root, "open", ui.Sample+":5-6")
	if code != exitOK || !strings.Contains(out, "shown: "+ui.Sample+":5-6") {
		t.Fatalf("exit %d, out %q, err %q", code, out, errs)
	}
	if x.l.W.Summary().File != ui.Sample || x.l.W.SelectedText() == "" {
		t.Fatalf("the window shows %s, selection %q", x.l.W.Summary().File, x.l.W.SelectedText())
	}
	if !strings.Contains(x.l.W.Message(), "session term-7") {
		t.Errorf("the window does not say which terminal asked: %q", x.l.W.Message())
	}
	// A relative path is the terminal's: from a subdirectory it does not
	// name the same file.
	sub := filepath.Join(x.root, "sub")
	os.Mkdir(sub, 0o755)
	if code, _, errs := x.dt(t, env, sub, "open", ui.Sample); code != exitEditor || !strings.Contains(errs, "no such file") {
		t.Fatalf("exit %d, %q", code, errs)
	}
	if code, _, errs := x.dt(t, env, x.root, "open", "/etc/hosts"); code != exitEditor || !strings.Contains(errs, "not inside the workspace") {
		t.Fatalf("outside: exit %d, %q", code, errs)
	}
}

// Without DT_SOCKET the one running editor is found.
func TestDtFindsTheOneInstance(t *testing.T) {
	x := startLive(t)
	code, out, errs := x.dt(t, nil, x.root, "review")
	if code != exitOK || out != "review shown\n" || x.l.W.Focus() != "review" {
		t.Fatalf("exit %d, %q %q, focus %s", code, out, errs, x.l.W.Focus())
	}
}

// dt review text prints the review whole (the form the NOT PROVED banner
// names), and shows nothing.
func TestDtReviewText(t *testing.T) {
	x := startLive(t)
	x.reviewBuilt(t)
	code, out, errs := x.dt(t, nil, x.root, "review", "text")
	if code != exitOK || out == "" || out != display.Safe(x.l.W.ReviewText()) || x.l.W.Focus() == "review" {
		t.Fatalf("exit %d, %q %q, focus %s", code, out, errs, x.l.W.Focus())
	}
}

func TestDtCommentShowRefsResolve(t *testing.T) {
	x := startLive(t)
	env := map[string]string{sock.EnvSocket: x.sock}
	code, out, errs := x.dt(t, env, x.root, "comment", ui.Sample+":3", "why", "this?")
	if code != exitOK || !strings.Contains(out, "1 draft") || x.l.W.Summary().Drafts != 1 {
		t.Fatalf("exit %d, %q %q", code, out, errs)
	}
	refs := filepath.Join(x.root, "msg.txt")
	os.WriteFile(refs, []byte("I changed geometry.go:4-5 and nope.go:1.\n"), 0o644)
	code, out, errs = x.dt(t, env, x.root, "show", "--refs", "msg.txt")
	if code != exitEditor || !strings.Contains(errs, "1 of 2 references cannot be shown; nothing was shown") || !strings.Contains(errs, "missing      nope.go:1: no such file") {
		t.Fatalf("exit %d, %q %q", code, out, errs)
	}
	os.WriteFile(refs, []byte("I changed geometry.go:4-5.\n"), 0o644)
	code, out, errs = x.dt(t, env, x.root, "show", "--refs", "msg.txt")
	if code != exitOK || !strings.Contains(out, "found        geometry.go:4-5") || !strings.Contains(out, "shown: geometry.go:4-5") || x.l.W.Multibuffer() != nil {
		t.Fatalf("exit %d, %q %q", code, out, errs)
	}
	code, out, _ = x.dt(t, env, x.root, "resolve", "geometry.go:1-99999")
	if code != exitOK || !strings.Contains(out, "range was cut") {
		t.Fatalf("exit %d, %q", code, out)
	}
}

func TestDtErrorsWithoutAnInstance(t *testing.T) {
	dir := t.TempDir()
	run := func(env map[string]string, args ...string) (int, string) {
		var out, errb bytes.Buffer
		code := runClient(args, clientEnv{getenv: func(k string) string { return env[k] }, cwd: dir, stdout: &out, stderr: &errb, dir: dir})
		return code, errb.String()
	}
	if code, msg := run(nil, "open", "a.go:3"); code != exitNoInstance || !strings.Contains(msg, "no kgz editor is running") || !strings.Contains(msg, "KGZ_SOCKET") {
		t.Fatalf("%d %q", code, msg)
	}
	if code, msg := run(map[string]string{sock.EnvSocket: filepath.Join(dir, "x.sock")}, "review"); code != exitNoInstance || !strings.Contains(msg, "closed") {
		t.Fatalf("%d %q", code, msg)
	}
	for _, args := range [][]string{{"open"}, {"open", "a.go:0"}, {"comment", "a.go", "x"}, {"show", "a.go"}, {"review", "x"}} {
		if code, msg := run(nil, args...); code != exitUsage {
			t.Errorf("%v: %d %q", args, code, msg)
		}
	}
}

// R62: several references given to dt show --refs are one multibuffer, in
// the order given; a bad one fails the whole command and shows nothing.
func TestDtShowRefsOpensAMultibuffer(t *testing.T) {
	x := startLive(t)
	env := map[string]string{sock.EnvSocket: x.sock, sock.EnvSession: "term-3"}
	for _, f := range []string{"b", "c"} {
		var b strings.Builder
		for i := 1; i <= 9; i++ {
			fmt.Fprintf(&b, "%s line %d\n", f, i)
		}
		os.MkdirAll(filepath.Join(x.root, "sub"), 0o755)
		os.WriteFile(filepath.Join(x.root, "sub", f+".go"), []byte(b.String()), 0o644)
	}
	sub := filepath.Join(x.root, "sub")
	code, out, errs := x.dt(t, env, sub, "show", "--refs", "c.go:6-7", "b.go:2", "../"+ui.Sample+":1-2")
	if code != exitOK || !strings.Contains(out, "3 references shown in a multibuffer") || !strings.Contains(out, "found        c.go:6-7") {
		t.Fatalf("exit %d, %q %q", code, out, errs)
	}
	var d string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		x.off.Frame(time.Now())
		if d = x.l.W.MultibufferDump(); strings.Contains(d, "c line 7") && strings.Contains(d, "b line 2") && strings.Contains(d, "Package geometry") {
			break
		}
	}
	if i, j, k := strings.Index(d, "c line 6"), strings.Index(d, "b line 2"), strings.Index(d, "Package geometry"); i < 0 || j < i || k < j || x.l.W.Focus() != "results" {
		t.Fatalf("focus %s, multibuffer:\n%s", x.l.W.Focus(), d)
	}

	// bad: nothing changes, the error names each bad reference
	code, out, errs = x.dt(t, env, sub, "show", "--refs", "b.go:1", "nope.go:3", "c.go:99", "b.go:1", "/etc/hosts:1")
	if code != exitEditor || out != "" {
		t.Fatalf("exit %d, %q %q", code, out, errs)
	}
	for _, w := range []string{"4 of 5 references cannot be shown; nothing was shown", "missing      sub/nope.go:3: no such file", "out-of-range sub/c.go:99: the file has 10 line(s)", "overlap      sub/b.go:1: repeats reference 1 (sub/b.go:1)", "outside      /etc/hosts:1: not inside the workspace"} {
		if !strings.Contains(errs, w) {
			t.Errorf("%q does not say %q", errs, w)
		}
	}
	if x.l.W.MultibufferDump() != d {
		t.Fatalf("a refused request changed the multibuffer:\n%s", x.l.W.MultibufferDump())
	}
	// a backwards range is the terminal's usage error, before the editor
	if code, _, errs := x.dt(t, env, sub, "show", "--refs", "b.go:5-2", "c.go:1"); code != exitUsage || !strings.Contains(errs, "must not run backwards") {
		t.Fatalf("exit %d, %q", code, errs)
	}
	// one reference typed alone (with its lines) is a reference: its file
	if code, _, errs := x.dt(t, env, sub, "show", "--refs", "b.go:5"); code != exitOK || x.l.W.Summary().File != "sub/b.go" {
		t.Fatalf("exit %d, %q, file %s", code, errs, x.l.W.Summary().File)
	}
}
