package view

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// BIG: Document.SetFixed leaves TryReload (view/document.go:1426) and
// Editor.Exec/undoNow (view/command.go:168, view/commands.go:846) unguarded
// because they check only snap.ReadOnly(). Reloading an outside read-only file
// pushes a Human transaction, so cmd-Z (edit.undo) mutates the read-only buffer
// and marks the outside document Modified().
func TestZZODReloadThenUndoEditsFixedReadOnlyDocument(t *testing.T) {
	p := filepath.Join(t.TempDir(), "client.go")
	orig := "package http\n\nfunc Get() {}\n"
	writeFile(t, p, orig, 0o644)
	x := openFile(t, filestore.Local{Poll: time.Hour}, p)
	x.doc.SetFixed("read-only")

	updated := "package http\n\nfunc Get() { /* changed */ }\n"
	if err := os.WriteFile(p, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := x.ed.Exec(x.host, "file.reload", Args{})
	if err != nil {
		t.Fatal(err)
	}
	x.doc.WaitSave()
	x.ed.sync()
	if res == Done {
		// If reload ran a Human tx, undo must NOT be able to edit the Fixed doc.
		x.do("edit.undo")
		x.ed.sync()
		if x.doc.Modified() || x.text() != updated {
			t.Fatalf("read-only Fixed doc edited by reload+undo: modified=%v text=%q", x.doc.Modified(), x.text())
		}
	}
}

// BIG: Editor.AgentReplace / agent.simulateEdit (view/agent.go:28) applies
// directly to e.Doc.Buf without checking e.Doc.Fixed(), mutating an outside
// read-only document and marking it Modified().
func TestZZODAgentReplaceEditsFixedReadOnlyDocument(t *testing.T) {
	p := filepath.Join(t.TempDir(), "client.go")
	orig := "package http\n\nfunc Get() {}\n"
	writeFile(t, p, orig, 0o644)
	x := openFile(t, filestore.Local{Poll: time.Hour}, p)
	x.doc.SetFixed("read-only")

	_, _ = x.ed.Exec(x.host, "agent.simulateEdit", Args{})
	x.ed.sync()
	if x.text() != orig || x.doc.Modified() {
		t.Fatalf("read-only Fixed doc mutated by agent.simulateEdit: modified=%v text=%q", x.doc.Modified(), x.text())
	}
}

// SMALL: view/command.go:168 and :469 check only e.snap.ReadOnly(), not
// e.Doc.Fixed(): KeyContext reports readOnly=false and clipboard.cut overwrites
// the clipboard before commit refuses the edit.
func TestZZODFixedReadOnlyKeyContextAndCut(t *testing.T) {
	p := filepath.Join(t.TempDir(), "client.go")
	orig := "package http\n\nfunc Get() {}\n"
	writeFile(t, p, orig, 0o644)
	x := openFile(t, filestore.Local{Poll: time.Hour}, p)
	x.doc.SetFixed("read-only")

	if got := x.ed.KeyContext()["readOnly"]; got != "true" {
		t.Errorf("KeyContext readOnly = %q, want \"true\"", got)
	}
	x.host.clip = "keep-me"
	x.do("select.all")
	res, err := x.ed.Exec(x.host, "clipboard.cut", Args{})
	if err != nil {
		t.Fatal(err)
	}
	if res != Failed || x.host.clip != "keep-me" {
		t.Errorf("clipboard.cut on Fixed read-only: res=%v clip=%q (want Failed, clip unchanged)", res, x.host.clip)
	}
}
