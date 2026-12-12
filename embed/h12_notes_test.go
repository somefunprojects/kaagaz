package embed

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// h12: README "A notes folder shared by sessions": a notes Editor (Root a
// folder with no git, its own StateDir) served: quick open lists the
// folder's files and search finds in them; go to definition says there is
// no lookup service.

func notesRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for p, s := range map[string]string{
		"a.md":           "one\ntwo\nthree\n",
		"plans/next.md":  "the needle plan\n",
		".obsidian/x.md": "needle hidden\n",
	} {
		os.MkdirAll(filepath.Join(root, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(root, p), []byte(s), 0o644)
	}
	return root
}

func TestH12NotesEditor(t *testing.T) {
	root := notesRoot(t)
	r := newRig(t, Options{Root: root, StateDir: t.TempDir()})
	if err := r.ed.Serve(context.Background(), inproc.Listen("h12"), ServeOptions{}); err != nil {
		t.Fatal(err)
	}
	r.open("a.md", Lines{})
	var rows []string
	waitFor(t, "quick open lists the folder", func() bool { // Serve's lookups are made just after the first Open
		r.sf.key(port.KeyEscape, 0)
		if err := r.ed.Run(CmdQuickOpen); err != nil {
			t.Fatal(err)
		}
		r.settle()
		r.typeOK("next")
		r.settle()
		r.sf.on(func(port.Client, port.Host) { rows, _ = r.ed.cl.ws.Load().QuickRows() })
		return len(rows) == 1 && rows[0] == "plans/next.md"
	})
	r.sf.key(port.KeyEscape, 0)
	if err := r.ed.Run(CmdSearch); err != nil {
		t.Fatal(err)
	}
	r.settle()
	r.typeOK("needle")
	r.settle()
	r.sf.key(port.KeyEnter, 0)
	r.state("search lands", func(s State) bool { return strings.HasPrefix(s.Note, "1 place with “needle”: plans/next.md") })
	r.open("a.md", Lines{From: 1, To: 1})
	if err := r.ed.Run(CmdDefinition); err != nil {
		t.Fatal(err)
	}
	r.state("no lookups by name", func(s State) bool { return strings.Contains(s.Note, "No lookup outside a git worktree") })
}

// README "A notes folder shared by sessions", the sentence on two live
// Editors of one folder (R39): the later save writes its text over the
// other's change, no prompt, no error, no State.Note; the only sign is a
// quiet line in the file's strip calling the other editor "the agent".
// merged: the saver's store brought the other's save in before it saved.
func h12TwoEditors(t *testing.T, merged bool) {
	root := notesRoot(t)
	r1 := newRig(t, Options{Root: root, StateDir: t.TempDir()})
	r2 := newRig(t, Options{Root: root, StateDir: t.TempDir()})
	r1.open("a.md", Lines{From: 1, To: 1})
	r2.open("a.md", Lines{From: 1, To: 1})
	// the open's own "opening a.md…" and its end are any Open's notes (the
	// first file's too, now that the workspace is there before it): the
	// saves', from here, are none
	r1.settle()
	r2.settle()
	o1, o2 := len(r1.h.seen(EvNote)), len(r2.h.seen(EvNote))
	r1.typeOK("ONE ")
	r1.state("r1 unsaved", func(s State) bool { return s.Dirty })
	r2.typeOK("TWO ")
	r2.state("r2 unsaved", func(s State) bool { return s.Dirty })
	if err := r2.ed.Run(CmdSave); err != nil {
		t.Fatal(err)
	}
	r2.state("r2 saved", func(s State) bool { return !s.Dirty })
	if merged {
		waitFor(t, "r1's strip", func() bool { return strip(r1) == "kept your edits over agent change at lines 1" })
	}
	if err := r1.ed.Run(CmdSave); err != nil {
		t.Fatal(err)
	}
	r1.state("r1 saved", func(s State) bool { return !s.Dirty })
	disk := func() string { b, _ := os.ReadFile(filepath.Join(root, "a.md")); return string(b) }
	if got := disk(); got != "ONE \ntwo\nthree\n" {
		t.Fatalf("disk %q: the later save's text is not there", got)
	}
	waitFor(t, "r2 reloaded, its strip", func() bool { return r2.text() == disk() && strip(r2) == "agent changed line 1" })
	if n1, n2 := r1.h.seen(EvNote)[o1:], r2.h.seen(EvNote)[o2:]; len(n1)+len(n2) != 0 || r1.ed.Err() != nil || r2.ed.Err() != nil {
		t.Fatalf("told more than the strip: %+v %+v %v %v", n1, n2, r1.ed.Err(), r2.ed.Err())
	}
}

func TestH12TwoEditorsMerged(t *testing.T)    { h12TwoEditors(t, true) }
func TestH12TwoEditorsSaveFirst(t *testing.T) { h12TwoEditors(t, false) }

// strip is the shown file's quiet merge line (view.Document.MergeNote).
func strip(r *rig) string {
	var s string
	r.sf.on(func(port.Client, port.Host) { s = r.ed.cl.ws.Load().Document().MergeNote() })
	return s
}
