//go:build unix

package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	terminal "github.com/fyne-io/terminal"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/host"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) add(p []byte) { l.mu.Lock(); l.b.Write(p); l.mu.Unlock() }
func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type seenReader struct {
	r   io.Reader
	out *lockedBuf
}

func (s seenReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.out.add(p[:n])
	return n, err
}

// The terminal widget (headless: Fyne's test driver) runs the person's
// login shell through shellRunner: keys typed into the widget as soon as it
// is connected, before the profile has finished, run after it, with its
// PATH; and the widget's size reaches the pty.
func TestShellRunnerInTheWidget(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	os.Mkdir(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "mhprobe"), []byte("#!/bin/sh\nprintf '%s-%s\\n' PROBE OK\nprintf 'KGZ=%s|%s\\n' \"$KGZ_SOCKET\" \"$KGZ_WORKSPACE\"\nstty size\n"), 0o755)
	profile := "sleep 1\nPATH=\"$HOME/bin:$PATH\"; export PATH\n"
	for _, f := range []string{".zprofile", ".bash_profile", ".profile"} {
		os.WriteFile(filepath.Join(home, f), []byte(profile), 0o644)
	}
	for _, f := range []string{".zshrc", ".bashrc"} {
		os.WriteFile(filepath.Join(home, f), nil, 0o644)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	t.Setenv("KGZ_SOCKET", "/stale/launcher.sock") // a harness started from a kgz terminal
	for _, k := range []string{"ZDOTDIR", "BASH_ENV", "ENV", "HISTFILE"} {
		if v, ok := os.LookupEnv(k); ok {
			os.Unsetenv(k)
			t.Cleanup(func() { os.Setenv(k, v) })
		}
	}

	a := test.NewApp()
	defer a.Quit()
	term := terminal.New()
	out := &lockedBuf{}
	connected := make(chan struct{})
	term.SetReadWriter(terminal.ReadWriterConfiguratorFunc(func(r io.Reader, w io.WriteCloser) (io.Reader, io.WriteCloser) {
		close(connected)
		return seenReader{r, out}, w
	}))
	run := shellRunner(term, home, host.Control{Socket: "/run/mh.sock", Session: "s", Workspace: "ws-1"})
	w := test.NewWindow(term)
	defer w.Close()
	w.Resize(fyne.NewSize(800, 400))
	ended := make(chan error, 1)
	go func() { ended <- run() }()
	select {
	case <-connected:
	case <-time.After(10 * time.Second):
		t.Fatal("the shell did not start")
	}
	// Type once the shell has written (its prompt): the terminal sets its
	// input (t.in) in a fyne.DoAndWait after the configurator above, and
	// only then reads the shell's output into out. A key sent sooner reads
	// t.in unset; Fyne's real driver runs both on its main thread in turn,
	// but its test driver runs DoAndWait on the caller's goroutine, so
	// under -race the two goroutines race inside fyne-io/terminal
	// (RunWithConnection vs TypedRune), not in our code. Output seen (the
	// buffer's lock) orders the typing after that write.
	if !waitFor(10*time.Second, func() bool { return out.String() != "" }) {
		t.Fatal("the shell wrote nothing (no prompt)")
	}
	for _, r := range "mhprobe" {
		fyne.DoAndWait(func() { term.TypedRune(r) })
	}
	fyne.DoAndWait(func() { term.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn}) })
	for _, r := range "exit" {
		fyne.DoAndWait(func() { term.TypedRune(r) })
	}
	fyne.DoAndWait(func() { term.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn}) })
	select {
	case <-ended:
	case <-time.After(30 * time.Second):
		t.Fatalf("the shell did not exit:\n%q", out.String())
	}
	o := out.String()
	if !strings.Contains(o, "PROBE-OK") || strings.Contains(o, "not found") {
		t.Fatalf("the first line typed did not find the profile's command:\n%q", o)
	}
	if !strings.Contains(o, "KGZ=/run/mh.sock|ws-1") {
		t.Fatalf("the shell's kgz does not name this harness's editor:\n%q", o)
	}
	// stty size: rows cols, as the widget laid itself out (not 0 0).
	i := strings.Index(o, "KGZ=/run/mh.sock|ws-1")
	f := strings.Fields(o[i+len("KGZ=/run/mh.sock|ws-1"):])
	if len(f) < 2 || f[0] == "0" || f[1] == "0" {
		t.Fatalf("the pty has no size from the widget:\n%q", o[i:])
	}
	t.Logf("pty size %s x %s", f[0], f[1])
}
