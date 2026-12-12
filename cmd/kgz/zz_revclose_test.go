//go:build darwin || cgo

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

// Review of be-close (R85) at 2232f8e6. A second entry point: `dt -bare
// FILE` is a window of the program over one editable file (cmd-S saves).
// Its options have no MayClose, so its close button and cmd-Q close at the
// first try and its unsaved text is gone (the builder's own Doubt in
// ui/DECISIONS.md: "no strip to say the line in"). BIG by the letter of
// promise 1 if -bare counts as a window the person closes; for the
// manager's ruling.
func TestZZRevCloseBareAsksFirst(t *testing.T) {
	path := t.TempDir() + "/bare.txt"
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := view.OpenDocument(context.Background(), filestore.Local{}, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ed := view.NewEditor(d, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	ed.TextInput().ReplaceText(0, 0, "typed ")
	opts := bareOptions(ed, d, "test", false)
	defer opts.OnClose()
	if opts.MayClose == nil || opts.MayClose() {
		t.Fatal("-bare's close button or cmd-Q with unsaved text: closes at the first try, the text is gone")
	}
}
