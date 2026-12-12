package embed

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/remote/server"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// Restated from TestHyd2RemoteReviewTextBinaryEdgeCases under the front's
// 2026-12-05 git-rule ruling: the remote path renders mixed text/binary sides,
// empty binary transitions, and mode-only binary changes with ±binary on NUL
// sides only, while a NUL past byte 8000 stays text and shows its escaped line
// (+after\u{0}nul) instead of +binary.
func TestBinaryGitRuleRemoteReviewTextEdgeCases(t *testing.T) {
	repo := t.TempDir()
	runGitEmbed(t, repo, "init", "-b", "main")

	prefix := strings.Repeat("keep\n", 1800)
	baseFiles := map[string]string{
		"main.go":          "package main\n\nfunc main() {}\n",
		"t2b.txt":          "old_plain_remote\n",
		"b2t.go":           "\x00\x01\x02\x03",
		"empty_to_bin.dat": "",
		"bin_to_empty.dat": "\x00\x01\x02\x04",
		"mode_bin.dat":     "\x00\xff\xfe\x01",
		"nul_late.txt":     prefix + "before_nul\n",
	}
	for rel, content := range baseFiles {
		p := filepath.Join(repo, rel)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGitEmbed(t, repo, "add", ".")
	runGitEmbed(t, repo, "commit", "-m", "initial")

	t2bNew := "\x00\x01\x02\xff"
	b2tNew := "package main\n\nfunc RemoteRecovered() {}\n"
	emptyToBinNew := "\x00\x01\x02"
	nulLateNew := prefix + "after\x00nul\n"
	wkFiles := map[string]string{
		"t2b.txt":          t2bNew,
		"b2t.go":           b2tNew,
		"empty_to_bin.dat": emptyToBinNew,
		"bin_to_empty.dat": "",
		"nul_late.txt":     nulLateNew,
	}
	for rel, content := range wkFiles {
		if err := os.WriteFile(filepath.Join(repo, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(repo, "mode_bin.dat"), 0o755); err != nil {
		t.Fatal(err)
	}

	srv, err := server.New(server.Options{Root: repo, WorkspaceID: "ws-bgit-rem", Machine: "remote-box", PollInterval: 30 * time.Millisecond, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	dtL := inproc.Listen(fmt.Sprintf("embed-dt-bgit-%p", t))
	t.Cleanup(func() { dtL.Close() })
	go func() { _ = srv.ServeDTListener(ctx, dtL) }()

	client, err := remote.NewClient(ctx, remote.ClientOptions{
		Root: "/remote/host/bgit",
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
	t.Cleanup(func() { client.Close() })
	if err := client.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	fm := &fakeMaker{}
	ed, err := newEditor(Options{Root: "/remote/host/bgit", Remote: client, StateDir: t.TempDir()}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ed.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
		waitDone(t, ed) // StateDir is let go at Done, not when Close returns; its TempDir is removed next
	})
	if err := ed.Attach(0); err != nil {
		t.Fatal(err)
	}

	rw, err := dtL.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dt, err := wire.NewClient(ctx, rw, wire.Options{Peer: "dt-bgit", Workspace: wire.Workspace{ID: "ws-bgit-rem"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dt.Close() })

	r := rtRemote{dt: dt}
	text, _, err := r.all(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`(?m)^[-+][0-9a-f]{8}  `).MatchString(text) {
		t.Fatalf("remote review text has hex dump:\n%s", text)
	}

	section := func(path string) string {
		loc := regexp.MustCompile(`(?m)^\[.\] .*` + regexp.QuoteMeta(path)).FindStringIndex(text)
		if loc == nil {
			t.Fatalf("missing %s in remote text:\n%s", path, text)
		}
		rest := text[loc[0]:]
		if j := strings.Index(rest[1:], "\n["); j > 0 {
			rest = rest[:j+1]
		}
		return rest
	}

	if s := section("t2b.txt"); !strings.Contains(s, "+binary, 4 bytes, sha256 "+hyd2RemoteHash12([]byte(t2bNew))) ||
		strings.Contains(s, "-binary,") || !strings.Contains(s, "-old_plain_remote") {
		t.Errorf("remote t2b.txt hid text side as binary:\n%s", s)
	}
	if s := section("b2t.go"); !strings.Contains(s, "-binary, 4 bytes, sha256 "+hyd2RemoteHash12([]byte("\x00\x01\x02\x03"))) ||
		strings.Contains(s, "+binary,") || !strings.Contains(s, "+func RemoteRecovered() {}") {
		t.Errorf("remote b2t.go hid text side as binary:\n%s", s)
	}
	if s := section("empty_to_bin.dat"); !strings.Contains(s, "+binary, 3 bytes, sha256 "+hyd2RemoteHash12([]byte(emptyToBinNew))) || strings.Contains(s, "-binary,") {
		t.Errorf("remote empty_to_bin.dat unexpected:\n%s", s)
	}
	if s := section("bin_to_empty.dat"); !strings.Contains(s, "-binary, 4 bytes, sha256 "+hyd2RemoteHash12([]byte("\x00\x01\x02\x04"))) || strings.Contains(s, "+binary,") {
		t.Errorf("remote bin_to_empty.dat unexpected:\n%s", s)
	}
	if s := section("mode_bin.dat"); !strings.Contains(s, "100644→100755") || strings.Contains(s, "binary,") {
		t.Errorf("remote mode_bin.dat unexpected:\n%s", s)
	}
	if s := section("nul_late.txt"); strings.Contains(s, "binary,") ||
		!strings.Contains(s, "-before_nul") || !strings.Contains(s, `+after\u{0}nul`) {
		t.Errorf("remote nul_late.txt (NUL past byte 8000) should stay escaped text:\n%s", s)
	}
}
