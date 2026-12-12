package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire/sock"
)

func TestKgzHandshakeTimeoutExitCodeDistinctFromNoInstance(t *testing.T) {
	dir, err := os.MkdirTemp("", "kgzt")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ln, err := sock.Listen(filepath.Join(dir, "e.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	old := handshakeWait
	handshakeWait = 150 * time.Millisecond
	defer func() { handshakeWait = old }()

	code, out, errs := runDt(map[string]string{sock.EnvSocket: ln.Addr()}, dir, "open", "a.go")
	wantMsg := fmt.Sprintf("kgz open: Editor at %s timed out after %s (not ready or unresponsive)\n", ln.Addr(), handshakeWait)
	if code != exitTimeout || code == exitNoInstance {
		t.Fatalf("handshake timeout exit = %d, want %d (distinct from exitNoInstance=%d)\nstderr: %q", code, exitTimeout, exitNoInstance, errs)
	}
	if out != "" || errs != wantMsg {
		t.Fatalf("handshake timeout output:\nstdout = %q\nstderr = %q\nwant   = %q", out, errs, wantMsg)
	}

	// No-editor still exits 3 (exitNoInstance).
	emptyDir := t.TempDir()
	var out2, err2 bytes.Buffer
	code2 := runClient([]string{"open", "a.go"}, clientEnv{
		getenv: func(string) string { return "" },
		cwd:    emptyDir,
		stdout: &out2,
		stderr: &err2,
		dir:    emptyDir,
	})
	if code2 != exitNoInstance {
		t.Fatalf("no-editor exit = %d, want %d (%q)", code2, exitNoInstance, err2.String())
	}

	// Help text names the new exit code.
	var helpOut, helpErr bytes.Buffer
	code3 := runClient([]string{"open", "--help"}, clientEnv{
		getenv: func(string) string { return "" },
		cwd:    dir,
		stdout: &helpOut,
		stderr: &helpErr,
		dir:    dir,
	})
	if code3 != exitOK || !strings.Contains(helpOut.String(), "3 no editor") || !strings.Contains(helpOut.String(), "4 handshake timed out") {
		t.Fatalf("help exit=%d out=%q", code3, helpOut.String())
	}
}
