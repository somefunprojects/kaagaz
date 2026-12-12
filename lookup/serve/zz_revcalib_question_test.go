package serve

// rev-calib, promise 2 with a byte order mark, against stock gopls: a saved
// file's question position is read by gopls in the disk's bytes, the mark
// counted, so it is three bytes left of the caret on line 1. Skips without
// ~/go/bin/gopls.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// BIG, older: the question's column is the buffer's and nothing adds the
// mark for a file gopls reads from the disk (ui/definition.go, definition).
func TestZZRevcalibQuestionAfterAByteOrderMark(t *testing.T) {
	home, _ := os.UserHomeDir()
	bin := filepath.Join(home, "go", "bin")
	if _, err := os.Stat(filepath.Join(bin, "gopls")); err != nil {
		t.Skip("gopls not installed at ~/go/bin/gopls")
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	const line = "package p; var N = 1; type S struct{ N int }; var u = S{N: N}\n\n// end\n"
	for _, c := range []struct{ name, src string }{
		{"control, no mark", line},
		{"a byte order mark", "\ufeff" + line},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := revmapWindow(t, "a.go", map[string]string{"go.mod": "module example.com/p\n\ngo 1.21\n", "a.go": c.src})
			ws, err := workspace.Open(context.Background(), r.top)
			if err != nil {
				t.Fatal(err)
			}
			fr := front.New(front.Options{})
			t.Cleanup(func() {
				ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
				defer stop()
				if err := fr.Shutdown(ctx); err != nil {
					t.Error(err)
				}
			})
			lk := lookupwire.New(lookup.New(ws, fr), nil)
			r.l.W.SetDef(func(ctx context.Context, q ui.DefRequest) (wire.LookupResult, error) {
				return lk.DefAt(ctx, q.Path, q.Line, q.Col, q.Name)
			})
			text := r.text()
			at := strings.LastIndex(text, "N}") // the value: the var, not the field
			r.l.W.FileEditor().SelectRange(r.sf, at, at)
			r.frame()
			r.key("F12")
			msg := r.land()
			if strings.Contains(msg, "not shown") {
				return
			}
			if got, want := r.l.W.FileEditor().Selections().Main().From(), strings.Index(text, "N = 1"); got != want {
				t.Fatalf("the definition of the value N shown at byte %d %q, it is var N at %d (%q)", got, text[got:got+6], want, msg)
			}
		})
	}
}
