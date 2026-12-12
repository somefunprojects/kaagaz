package main

import (
	"context"
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// R85a in -bare: it has no input slot for the prompt, so a close with
// unsaved text closes nothing and says why, every time; never discards.
func TestR85BareRefusesEveryTime(t *testing.T) {
	path := t.TempDir() + "/bare.txt"
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := view.OpenDocument(context.Background(), filestore.Local{}, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ed := view.NewEditor(d, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	opts := bareOptions(ed, d, "test", false)
	defer opts.OnClose()
	if !opts.MayClose() {
		t.Fatal("nothing unsaved, yet refused")
	}
	ed.TextInput().ReplaceText(0, 0, "typed ")
	for i := range 5 {
		if opts.MayClose() || ed.Message() != "Cannot close: bare.txt has unsaved changes — save (cmd-S) or undo first" {
			t.Fatalf("close %d: said %q", i+1, ed.Message())
		}
	}
}
