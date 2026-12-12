package front

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

// Promise 7 with stock gopls (not in -short): the parent dies (kill -9)
// and gopls sees only stdin EOF, in every state: before initialize, with
// initialize unanswered, and loading a large module (this repo). It must
// exit by itself, soon. Only the pids this test starts are signalled.
func TestRevH4RealGoplsExitsOnStdinEOF(t *testing.T) {
	bin := realGopls(t)
	wd, _ := os.Getwd()
	repo, _ := filepath.Abs(filepath.Join(wd, "..", ".."))
	uri, _ := goplsclient.PathToURI(repo)
	msg := func(w io.Writer, v map[string]any) {
		v["jsonrpc"] = "2.0"
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "Content-Length: %d\r\n\r\n%s", len(b), b)
	}
	initialize := map[string]any{"id": 1, "method": "initialize", "params": map[string]any{
		"processId": os.Getpid(), "rootUri": uri,
		"workspaceFolders": []any{map[string]any{"uri": uri, "name": "r"}},
		"capabilities":     map[string]any{"window": map[string]any{"workDoneProgress": true}},
	}}
	for _, c := range []struct {
		name string
		feed func(w io.Writer)
	}{
		{"at spawn", func(io.Writer) {}},
		{"initialize unanswered", func(w io.Writer) { msg(w, initialize) }},
		{"loading", func(w io.Writer) {
			msg(w, initialize)
			time.Sleep(300 * time.Millisecond)
			msg(w, map[string]any{"method": "initialized", "params": map[string]any{}})
			time.Sleep(1500 * time.Millisecond)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			cmd := exec.Command(bin)
			cmd.Dir = repo
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			in, _ := cmd.StdinPipe()
			cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			pid := cmd.Process.Pid
			done := make(chan struct{})
			go func() { _ = cmd.Wait(); close(done) }()
			t.Cleanup(func() { // this test's pid only
				select {
				case <-done:
				default:
					_ = syscall.Kill(pid, syscall.SIGKILL)
					<-done
				}
			})
			c.feed(in)
			start := time.Now()
			in.Close() // what the parent's death does
			select {
			case <-done:
				t.Logf("gopls %d exited %v after stdin EOF", pid, time.Since(start))
			case <-time.After(10 * time.Second):
				t.Errorf("gopls %d still alive 10 s after stdin EOF (%s): an orphan", pid, c.name)
			}
		})
	}
}
