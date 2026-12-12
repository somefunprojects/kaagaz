//go:build darwin || cgo

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

const e2eLib = "package lib\n\n// Widget is a thing.\ntype Widget int\n\nfunc Use() Widget { return 0 }\n"
const e2eTest = "package lib\n\nimport \"testing\"\n\nfunc TestW(t *testing.T) { var _ Widget }\n"

// isolateLookupConfigDir redirects HOME and XDG_CONFIG_HOME to a temp dir so
// openReal's os.UserConfigDir() state never lands in the user's real config dir
// (on macOS, $HOME/Library/Application Support ignores XDG_CONFIG_HOME). When
// keepGoEnv is true, GOPATH, GOMODCACHE, the shared GOCACHE, and ~/go/bin/gopls
// are captured before changing HOME so real gopls still finds them.
func isolateLookupConfigDir(t *testing.T, keepGoEnv bool) {
	t.Helper()
	if keepGoEnv {
		if _, err := exec.LookPath("gopls"); err != nil {
			if origHome, err := os.UserHomeDir(); err == nil && origHome != "" {
				goBin := filepath.Join(origHome, "go", "bin")
				if _, err := os.Stat(filepath.Join(goBin, "gopls")); err == nil {
					t.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+goBin)
				}
			}
		}
		keys := []string{"GOPATH", "GOMODCACHE", "GOCACHE"}
		if out, err := exec.Command("go", append([]string{"env"}, keys...)...).Output(); err == nil {
			lines := strings.Split(strings.TrimRight(string(out), "\r\n"), "\n")
			for i, key := range keys {
				if os.Getenv(key) != "" || i >= len(lines) {
					continue
				}
				if v := strings.TrimSpace(lines[i]); v != "" {
					t.Setenv(key, v)
				}
			}
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
}

// TestLookupEndToEnd: dt search|refs|def against the editor's control
// socket, served as runLoop serves it (the index, and the gopls front that
// starts gopls on the first Go query). Without gopls every Go answer is the
// index's with the fallback said; with it (not in -short), a later ask is
// answered by gopls.
func TestLookupEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	if testing.Short() { // no real gopls in -short: the index answers, its fallback said
		var kept []string
		for _, d := range filepath.SplitList(os.Getenv("PATH")) {
			if _, err := os.Stat(filepath.Join(d, "gopls")); err != nil {
				kept = append(kept, d)
			}
		}
		t.Setenv("PATH", strings.Join(kept, string(os.PathListSeparator)))
		t.Setenv("GOPATH", t.TempDir())
		isolateLookupConfigDir(t, false)
	} else {
		isolateLookupConfigDir(t, true)
	}
	dir, err := os.MkdirTemp("", "dte") // short: socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	real, err := filepath.EvalSymlinks(dir) // openReal wants the realpath (/var is /private/var)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(real, "r")
	for name, c := range map[string]string{"go.mod": "module example.com/lib\n\ngo 1.21\n", "lib.go": e2eLib, "lib_test.go": e2eTest, "README.md": "Widget docs\n"} {
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, name), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	o := ui.LoopOptions{Font: port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}, ManualAgent: true}
	l, err := openReal(repo, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	addr, stop, err := serveControl(l, wire.NewHub(nil), filepath.Join(dir, "dt.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(); l.Close() })
	env := map[string]string{sock.EnvSocket: addr}

	code, out, errOut := runDt(env, repo, "search", "Widget")
	t.Logf("dt search Widget:\n%s", out)
	if code != 0 || !strings.Contains(out, "lib.go:4:6: type Widget int") || !strings.Contains(out, "README.md:1:1: Widget docs") || !strings.Contains(out, "answered by index") {
		t.Fatalf("search: %d %q %q", code, out, errOut)
	}
	code, out, errOut = runDt(env, repo, "refs", "Widget")
	t.Logf("dt refs Widget (first ask):\n%s", out)
	// gopls's alone (2026-12-01): its answer, or one line saying why none
	if code != 0 || !(strings.Contains(out, "lib_test.go:5:34") && strings.Contains(out, "answered by gopls") || out == "gopls off for this repo\n") {
		t.Fatalf("refs: %d %q %q", code, out, errOut)
	}
	if testing.Short() {
		return
	}
	if _, err := exec.LookPath("gopls"); err != nil {
		if home, _ := os.UserHomeDir(); home != "" {
			if _, err := os.Stat(filepath.Join(home, "go", "bin", "gopls")); err != nil {
				t.Skip("no gopls")
			}
		}
	}
	// gopls loads in the background; ask again until it answers (bounded).
	for end := time.Now().Add(60 * time.Second); ; {
		code, out, errOut = runDt(env, repo, "def", "Widget")
		if strings.Contains(out, "answered by gopls") || time.Now().After(end) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Logf("dt def Widget:\n%s", out)
	if code != 0 || !strings.Contains(out, "lib.go:4:6: type Widget int") || !strings.Contains(out, "answered by gopls") || strings.Contains(out, "stale") {
		t.Fatalf("def by gopls: %d %q %q", code, out, errOut)
	}
	code, out, _ = runDt(env, repo, "refs", "Widget")
	t.Logf("dt refs Widget:\n%s", out)
	if code != 0 || !strings.Contains(out, "lib_test.go:5:34") || !strings.Contains(out, "answered by gopls") {
		t.Fatalf("refs by name via gopls: %q", out)
	}
	code, out, _ = runDt(env, repo, "def", "Widget", "--json")
	if code != 0 || !strings.Contains(out, `"layer": "gopls"`) && !strings.Contains(out, `"layer":"gopls"`) {
		t.Fatalf("def --json: %q", out)
	}
}

// TestLookupFeedsUnsaved: the standalone window's unsaved buffers reach
// its lookups (the buffer feed): typed into lib.go, a dt search says so.
func TestLookupFeedsUnsaved(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	isolateLookupConfigDir(t, false)
	dir, err := os.MkdirTemp("", "dtf") // short: socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(real, "r")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]string{"go.mod": "module example.com/lib\n\ngo 1.21\n", "lib.go": e2eLib} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	o := ui.LoopOptions{Font: port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}, ManualAgent: true}
	l, err := openReal(filepath.Join(repo, "lib.go"), o, nil)
	if err != nil {
		t.Fatal(err)
	}
	addr, stop, err := serveControl(l, wire.NewHub(nil), filepath.Join(dir, "dt.sock"))
	if err != nil {
		t.Fatal(err)
	}
	off, err := giosurface.NewOffscreen(l.W, giosurface.OffscreenOptions{Width: 900, Height: 600, Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(); off.Release(); l.Close() })
	x := &live{l: l, off: off, sock: addr, root: repo}
	env := map[string]string{sock.EnvSocket: addr}
	const note = "1 unsaved files not searched"
	if _, out, _ := x.dt(t, env, repo, "search", "Widget"); strings.Contains(out, note) {
		t.Fatalf("before typing: %q", out)
	}
	off.Type("// typed\n")
	for end := time.Now().Add(10 * time.Second); !l.W.Document().Modified(); {
		if time.Now().After(end) {
			t.Fatalf("typing did not land: %q", l.W.Message())
		}
		off.Frame(time.Now())
		time.Sleep(2 * time.Millisecond)
	}
	code, out, errOut := x.dt(t, env, repo, "search", "Widget")
	t.Logf("dt search Widget after typing:\n%s", out)
	if code != 0 || !strings.Contains(out, note) {
		t.Fatalf("after typing: %d %q %q", code, out, errOut)
	}
}

// TestDefKeyRealGopls: cmd-B in the standalone window asks its lookups
// in-process (ui/definition.go) and, once gopls answers, selects the
// definition; cmd-alt-left goes back. Not in -short: real gopls.
func TestDefKeyRealGopls(t *testing.T) {
	if testing.Short() {
		t.Skip("real gopls: not in -short")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	if _, err := exec.LookPath("gopls"); err != nil {
		home, _ := os.UserHomeDir()
		if _, err := os.Stat(filepath.Join(home, "go", "bin", "gopls")); home == "" || err != nil {
			t.Skip("no gopls")
		}
	}
	isolateLookupConfigDir(t, true)
	dir, err := os.MkdirTemp("", "dtd") // short: socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(real, "r")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]string{"go.mod": "module example.com/lib\n\ngo 1.21\n", "lib.go": e2eLib} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	o := ui.LoopOptions{Font: port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}, ManualAgent: true}
	l, err := openReal(filepath.Join(repo, "lib.go"), o, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, stop, err := serveControl(l, wire.NewHub(nil), filepath.Join(dir, "dt.sock"))
	if err != nil {
		t.Fatal(err)
	}
	off, err := giosurface.NewOffscreen(l.W, giosurface.OffscreenOptions{Width: 900, Height: 600, Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(); off.Release(); l.Close() })
	cmdB, _ := ui.ParseKey("F12")                                // the definition (dt's keys are VS Code's)
	back, _ := ui.ParseKey("ctrl-minus")                         // back
	use := strings.Index(e2eLib, "Use() Widget") + len("Use() ") // the Widget in Use's result
	for end := time.Now().Add(60 * time.Second); ; {
		l.W.FileEditor().SelectRange(nopHost{}, use, use)
		off.Send(cmdB)
		for strings.HasPrefix(l.W.Message(), "finding the definition") && time.Now().Before(end) {
			off.Frame(time.Now())
			time.Sleep(2 * time.Millisecond)
		}
		m := l.W.Message()
		t.Logf("cmd-B: %s", m)
		if strings.HasPrefix(m, "definition of Widget: lib.go:4") && !strings.Contains(m, "gopls") {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("no answer from gopls: %q", m)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if got := l.W.SelectedText(); got != "Widget" {
		t.Fatalf("selected %q, want the definition's name", got)
	}
	if a, _ := l.W.TextInput().Selection(); a != strings.Index(e2eLib, "Widget int") {
		t.Fatalf("selection at %d, want type Widget's", a)
	}
	off.Send(back)
	off.Frame(time.Now())
	if a, b := l.W.TextInput().Selection(); a != use || b != use {
		t.Fatalf("back: selection %d-%d, want the caret at %d", a, b, use)
	}
	// unsaved, a line added on top: asked at buffer positions, the answer
	// is the buffer's line 5
	l.W.FileEditor().SelectRange(nopHost{}, 0, 0)
	off.Type("// typed\n")
	at := use + len("// typed\n")
	for end := time.Now().Add(30 * time.Second); ; {
		l.W.FileEditor().SelectRange(nopHost{}, at, at)
		off.Send(cmdB)
		for strings.HasPrefix(l.W.Message(), "finding the definition") && time.Now().Before(end) {
			off.Frame(time.Now())
			time.Sleep(2 * time.Millisecond)
		}
		m := l.W.Message()
		t.Logf("cmd-B, unsaved: %s", m)
		if strings.HasPrefix(m, "definition of Widget: lib.go:5") {
			break
		}
		if time.Now().After(end) || strings.Contains(m, "unsaved") {
			t.Fatalf("unsaved buffer: %q", m)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if got := l.W.SelectedText(); got != "Widget" {
		t.Fatalf("unsaved: selected %q", got)
	}
}
