package embed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// The owner's steps in the miniharness (2026-11-29), through the embed's
// path: the host opens README.md at start, kgz tour comes over Serve, the
// person puts the caret on a stop in notes/design/ARCHITECTURE.md, presses
// cmd-alt-shift-enter (mb.enter) and then ctrl-minus (nav.back): back is
// the tour at the stop, not README.md. The embed's defaults, as the
// miniharness sets them: LayoutFile, the VS Code preset.
func TestEmbedTourEnterThenBack(t *testing.T) {
	for _, c := range []struct {
		name  string
		focus bool // the pane has the keyboard when the tour comes (else the terminal has it)
	}{
		{"focused", true},
		{"terminal", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			var arch strings.Builder
			arch.WriteString("# Architecture\n\n")
			for i := 1; i <= 60; i++ {
				fmt.Fprintf(&arch, "arch line %d\n\n", i)
			}
			for p, s := range map[string]string{
				"README.md":                    "# Readme\n\nhello\n",
				"notes/design/ARCHITECTURE.md": arch.String(),
				"a.go":                         "package a\n\nvar A = 1\n\nvar B = 2\n",
			} {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, p), []byte(s), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			r := newRig(t, Options{Root: root})
			l := inproc.Listen("tour-back-" + c.name)
			if err := r.ed.Serve(context.Background(), l, ServeOptions{Workspace: "ws-1"}); err != nil {
				t.Fatal(err)
			}
			r.open("README.md", Lines{})
			r.settle()
			if !c.focus {
				r.sf.Blur()
			}
			cl, err := dial(t, l, "ws-1", answerWait)
			if err != nil {
				t.Fatal(err)
			}
			stop := func(text, path string, from, to int) wire.TourPart {
				return wire.TourPart{Text: text, Stop: &wire.Ref{Path: path, Lines: &wire.LineRange{From: from, To: to}}}
			}
			req := wire.ShowRequest{Kind: wire.ShowTour, Title: "T", Tour: []wire.TourPart{
				{Lines: []string{"Words."}},
				stop("Here.", "a.go", 1, 3),
				stop("There.", "notes/design/ARCHITECTURE.md", 20, 24),
			}}
			info, err := answersWithin(t, "tour", func(ctx context.Context) (wire.ViewInfo, error) { return cl.Show(ctx, req) })
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("tour shown, background %v", info.Background)
			r.settle()
			if !c.focus {
				r.sf.Focus()
			}
			var gotoErr error
			waitFor(t, "the stop's text", func() bool {
				r.onWS(func(ws *ui.Workspace, h port.Host) {
					gotoErr = ws.MultibufferGoTo(h, "arch line 11")
				})
				return gotoErr == nil
			})
			r.settle()
			var before string
			r.onWS(func(ws *ui.Workspace, _ port.Host) { before = ws.Focus() + " " + ws.Summary().File })
			t.Logf("before enter: %s", before)
			r.sf.spec("cmd-alt-shift-enter")
			r.state("entered", func(s State) bool { return s.Path == "notes/design/ARCHITECTURE.md" })
			r.settle()
			r.sf.spec("ctrl-minus")
			r.settle()
			var focus, file, msg string
			r.onWS(func(ws *ui.Workspace, _ port.Host) { focus, file, msg = ws.Focus(), ws.Summary().File, ws.Message() })
			if focus != "results" {
				t.Fatalf("back did not return to the tour: focus %q, file %q, %q", focus, file, msg)
			}
		})
	}
}
