package front

// Review round 3 (other-unsaved), part: rename (and the churn counter).
//
// The open question: is the rename refusal given "never when no other
// editor has anything unsaved"? No. dropOverlays begins a change
// (f.changing) before it looks at anything, so an editor that holds no
// overlay at all, released (its window closed) or set to index mode while
// another editor's rename is in gopls, moves churn; renameNow then puts the
// asker's own file in Others and lookup/serve refuses the rename as
// "Rename refused: a.go saved state differs from gopls". Nothing unsaved
// anywhere, nothing in gopls changed. The same no-op bump comes from
// Handle.Open refused as ErrNotFed (changing begins before the feeds
// check) and from Close of an overlay the closer no longer owns.
//
// The rename is held in a forced order: the test binary, run as a proxy
// in front of the fake gopls (r3ProxyEnv), holds the textDocument/rename
// frame while DIR/holdrename exists and says "proxy:rename" on the watch
// channel once it has it, i.e. after renameNow read c0 and wrote the call.

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const r3ProxyEnv = "FRONT_R3PROXY"

func init() {
	if dir := os.Getenv(r3ProxyEnv); dir != "" {
		r3Proxy(dir)
		os.Exit(0)
	}
}

// r3Proxy runs the fake gopls (this binary under fakeEnv) as a child and
// copies stdin to it frame by frame, holding a rename while DIR/holdrename
// exists.
func r3Proxy(dir string) {
	exe, err := os.Executable()
	if err != nil {
		os.Exit(2)
	}
	cmd := exec.Command(exe)
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, r3ProxyEnv+"=") {
			env = append(env, e)
		}
	}
	cmd.Env = append(env, fakeEnv+"="+dir)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		os.Exit(2)
	}
	if err := cmd.Start(); err != nil {
		os.Exit(2)
	}
	say := func(what string) {
		b, err := os.ReadFile(filepath.Join(dir, "notify"))
		if err != nil {
			return
		}
		if c, err := net.Dial("tcp", strings.TrimSpace(string(b))); err == nil {
			_, _ = fmt.Fprintln(c, what)
			_ = c.Close()
		}
	}
	r := bufio.NewReader(os.Stdin)
	for {
		var head strings.Builder
		n := -1
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				_ = in.Close()
				_ = cmd.Wait()
				return
			}
			head.WriteString(line)
			t := strings.TrimSpace(line)
			if t == "" {
				break
			}
			if v, ok := strings.CutPrefix(t, "Content-Length:"); ok {
				n, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(r, body); err != nil {
			_ = in.Close()
			_ = cmd.Wait()
			return
		}
		if strings.Contains(string(body), `"method":"textDocument/rename"`) {
			say("proxy:rename")
			for {
				if _, err := os.Stat(filepath.Join(dir, "holdrename")); err != nil {
					break
				}
				time.Sleep(2 * time.Millisecond)
			}
		}
		if _, err := io.WriteString(in, head.String()); err != nil {
			return
		}
		if _, err := in.Write(body); err != nil {
			return
		}
	}
}

// r3ProxyOptions are fk's options with the proxy in front of the fake.
func r3ProxyOptions(fk *fake) Options {
	o := fk.options()
	for i, e := range o.Env {
		if strings.HasPrefix(e, fakeEnv+"=") {
			o.Env[i] = r3ProxyEnv + "=" + fk.dir
		}
	}
	return o
}

// TestZZOthUnsavedR3RenameRefusedByCleanEditorsRelease: two editors on one
// worktree, neither with anything unsaved. B asked once (it uses the
// folder), then is released while R's rename is held in gopls. R's rename
// must not be refused: no other editor's text was or is in gopls.
func TestZZOthUnsavedR3RenameRefusedByCleanEditorsRelease(t *testing.T) {
	for _, how := range []string{"release", "index mode"} {
		t.Run(how, func(t *testing.T) {
			fk := newFake(t)
			reqCh := fk.watchRequests()
			fr := newHooked(t, r3ProxyOptions(fk))
			root := newRepo(t)
			at := atCall(root)
			snap := snapOf(t, at.Path)

			hR := fr.Handle(root, ModeGopls, nil)
			defer hR.Release()
			hB := fr.Handle(root, ModeGopls, nil)
			defer hB.Release()
			if _, err := hB.Definition(context.Background(), at, snap); err != nil { // B uses the folder; nothing unsaved
				t.Fatal(err)
			}
			waitMethod(t, reqCh, "textDocument/definition")
			var f *folder
			withLock(&fr.mu, func() { f = fr.folders[root] })
			if f == nil {
				t.Fatal("setup: no folder")
			}

			fk.set("holdrename", "")
			type out struct {
				res RenameResult
				err error
			}
			done := make(chan out, 1)
			go func() {
				res, err := hR.Rename(context.Background(), at, snap, "Renamed")
				done <- out{res, err}
			}()
			waitMethod(t, reqCh, "proxy:rename") // R read c0 and wrote the rename: it is held now

			c := f.churn.Load()
			switch how {
			case "release":
				hB.Release()
			default:
				hB.SetMode(ModeIndex)
			}
			// dropOverlays runs in the background: wait for it to end (churn even again, moved)
			for end := time.Now().Add(10 * time.Second); f.churn.Load() == c || f.churn.Load()%2 == 1; {
				if time.Now().After(end) {
					break // no change began: the rename below must pass
				}
				time.Sleep(time.Millisecond)
			}
			fk.unset("holdrename")

			select {
			case got := <-done:
				if got.err != nil {
					t.Fatalf("rename: %v", got.err)
				}
				if len(got.res.Others) > 0 {
					t.Fatalf("rename refused (Others=%v) though no editor had anything unsaved: B (clean) was %s while it ran; churn %d -> %d",
						got.res.Others, how, c, f.churn.Load())
				}
			case <-time.After(20 * time.Second):
				t.Fatal("rename never returned")
			}
		})
	}
}
