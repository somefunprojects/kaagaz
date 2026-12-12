package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

type revh13FilesEditor struct {
	lookupEditor
	res []wire.FileResult
}

func (e *revh13FilesEditor) Files(context.Context, wire.FilesRequest) ([]wire.FileResult, error) {
	return e.res, nil
}

// SMALL: dt save-all and dt discard-all print r.Path and r.Why directly to
// stdout without escaping through internal/display, allowing untrusted file
// names or store error strings containing terminal escape sequences to reach
// the terminal raw (unlike every other dt subcommand).
func TestZZRevH13NeonSaveAllEscapesUntrustedOutput(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "dt-r13-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sockPath := filepath.Join(dir, "dt.sock")
	l, err := sock.Listen(sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	ed := &revh13FilesEditor{
		res: []wire.FileResult{{
			Path:    "a\x1b]0;pwn\x07.go",
			Outcome: "refused",
			Why:     "err \x1b[31mred\x1b[0m",
		}},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go wire.ServeListener(ctx, l, ed, wire.Options{})

	var stdout, stderr bytes.Buffer
	env := clientEnv{
		cwd:    dir,
		stdout: &stdout,
		stderr: &stderr,
		getenv: func(k string) string {
			if k == sock.EnvSocket {
				return sockPath
			}
			return ""
		},
	}
	code := runClient([]string{"save-all"}, env)
	if code != exitOK {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if strings.ContainsRune(stdout.String(), '\x1b') {
		t.Fatalf("dt save-all emitted raw ANSI ESC in stdout: %q", stdout.String())
	}
}
