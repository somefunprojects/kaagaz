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

// bgEditor answers every Show the way a late Show that did not take the
// pane is answered (wire/DECISIONS.md, "a late Show does not take the
// pane"): ok, Background.
type bgEditor struct{ wire.Editor }

func (bgEditor) Show(_ context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	return wire.ViewInfo{Kind: wire.ShowFile, Path: r.Ref.Path, Background: true}, nil
}

// dt open must not tell the terminal the file was shown when the editor
// says it is open in the background, not shown (review 6 of slow-load).
func TestZZRev6DtOpenBackgroundIsNotShown(t *testing.T) {
	dir, err := os.MkdirTemp("", "dtb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := sock.Listen(filepath.Join(dir, "dt.sock"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); wire.ServeListener(ctx, ln, bgEditor{}, wire.Options{Peer: "fake"}) }()
	t.Cleanup(func() { cancel(); <-done })
	var out, errb bytes.Buffer
	env := map[string]string{sock.EnvSocket: ln.Addr()}
	ce := clientEnv{getenv: func(k string) string { return env[k] }, cwd: dir, stdin: strings.NewReader(""), stdout: &out, stderr: &errb, dir: dir}
	code := runClient([]string{"open", filepath.Join(dir, "c.go")}, ce)
	if code != exitOK {
		t.Fatalf("exit %d, %q", code, errb.String())
	}
	if strings.Contains(out.String(), "shown:") {
		t.Fatalf("dt open says %q for a file the editor opened in the background, not shown", out.String())
	}
}
