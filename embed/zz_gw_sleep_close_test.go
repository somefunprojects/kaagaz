package embed

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// Attack: Sleep and Close of an embedded Editor while a lookup waits (run under
// -race; no hang, no goroutine leak on the lookup context).
func TestZZGWSleepAndCloseWhileLookupWaits(t *testing.T) {
	loadbudget.Watch(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	for _, sleep := range []bool{true, false} {
		name := "Close"
		if sleep {
			name = "Sleep"
		}
		t.Run(name, func(t *testing.T) {
			root := localRoot(t)
			if out, err := testgit.CommandPath(git, root, "init", "-q").CombinedOutput(); err != nil {
				t.Fatalf("git init: %v %s", err, out)
			}
			if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/p\n\ngo 1.26\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			const src = "package p\n\nfunc Helper() {}\n\nvar u = Helper\n"
			if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}

			r := newRig(t, Options{Root: root, StateDir: t.TempDir()})
			if err := r.ed.Serve(context.Background(), inproc.Listen("gw-"+name), ServeOptions{Lookups: LookupGopls}); err != nil {
				t.Fatal(err)
			}
			r.open("a.go", Lines{})
			waitFor(t, "workspace ready", func() bool { return r.ed.cl.ws.Load() != nil && r.m.last() != nil })

			// Serve binds its lookups on its own goroutine (serve.Late, then
			// bindLookups: SetDef and the answer-first SetDefFast). Swapped in
			// before that, the test's lookup is replaced; swapped in after with
			// the answer-first one left, a definition never calls it. So wait
			// for the bind (attach comes after it), then swap, and turn
			// answer-first off: the click reaches the lookup below.
			waitFor(t, "lookups bound", func() bool {
				r.ed.lk.mu.Lock()
				defer r.ed.lk.mu.Unlock()
				return r.ed.lk.h != nil
			})
			ws := r.ed.cl.ws.Load()
			waitCtxCh := make(chan context.Context, 1)
			doneCh := make(chan struct{})
			ws.SetDef(func(ctx context.Context, _ ui.DefRequest) (wire.LookupResult, error) {
				waitCtxCh <- ctx
				<-ctx.Done()
				close(doneCh)
				return wire.LookupResult{}, ctx.Err()
			})
			ws.SetDefFast(nil)

			sf := r.m.last()
			sf.on(func(_ port.Client, h port.Host) {
				ws.Event(h, port.FocusEvent{Focused: true})
				off := strings.Index(src, "= Helper") + 3
				ws.FileEditor().SelectRange(h, off, off)
				ws.Run(h, ui.CmdDefinition)
			})

			var waitCtx context.Context
			select {
			case waitCtx = <-waitCtxCh:
			case <-time.After(loadbudget.Budget(5 * time.Second)):
				t.Fatal("lookup never started")
			}

			start := time.Now()
			if sleep {
				if err := r.ed.Sleep(); err != nil {
					t.Fatalf("Sleep: %v", err)
				}
			} else {
				if err := r.ed.Close(); err != nil {
					t.Fatalf("Close: %v", err)
				}
			}
			<-r.ed.Done()
			if d := time.Since(start); d > loadbudget.Budget(2*time.Second) {
				t.Fatalf("%s took %v while lookup waited", name, d)
			}
			select {
			case <-waitCtx.Done():
			case <-time.After(loadbudget.Budget(2 * time.Second)):
				t.Fatalf("%s did not cancel waiting lookup", name)
			}
			select {
			case <-doneCh:
			case <-time.After(loadbudget.Budget(2 * time.Second)):
				t.Fatalf("lookup goroutine did not exit after %s", name)
			}
		})
	}
}
