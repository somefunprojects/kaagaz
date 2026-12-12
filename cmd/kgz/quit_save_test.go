//go:build darwin || cgo

package main

import (
	"bytes"
	"context"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// R97 (2026-11-26; supersedes this test's R73.1 form, where the window
// closed and the failure was only a log line "closing: ... not saved"): a
// save in flight is unsaved until its outcome is known. A close that meets
// it waits (the editor stays up and says it is saving); a failure cancels
// the close and names the file and why where the person looks: the close
// modal (the loop's window) or the status line (-bare). A log line is
// never enough.
func TestAFailedSaveIsSaidAtClose(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write a read-only file")
	}
	font := port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}
	t.Run("loop", func(t *testing.T) {
		l, err := openScratch(t.TempDir(), true, ui.LoopOptions{Font: font, ManualAgent: true, Open: ui.Sample}, nil)
		if err != nil {
			t.Fatal(err)
		}
		d := l.W.Document()
		if err := os.Chmod(d.Path, 0o444); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(d.Path, 0o644)
		dr := &ui.Driver{W: l.W, H: nopHost{}}
		dr.Type("x")
		dr.Chord('S', 0)
		opts := windowOptions(l, "test", false)
		defer silentClose(opts.OnClose)
		if opts.MayClose() {
			t.Fatal("the close went ahead while the save the person asked for had no outcome yet")
		}
		d.WaitSave()
		if d.SaveFailure() == "" {
			t.Fatal("premise: the save of a read-only file did not fail")
		}
		if opts.MayClose() {
			t.Fatal("the save failed and the close went ahead: the typed text is lost")
		}
		if m := l.W.ModalText(); !strings.Contains(m, ui.Sample+": unsaved") || !strings.Contains(m, ui.Sample+" not saved: ") {
			t.Errorf("the failed save is not named in the close modal with its reason: %q", m)
		}
	})
	t.Run("bare", func(t *testing.T) {
		path := t.TempDir() + "/bare.txt"
		if err := os.WriteFile(path, []byte("old\n"), 0o444); err != nil {
			t.Fatal(err)
		}
		d, err := view.OpenDocument(context.Background(), filestore.Local{}, path, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		ed := view.NewEditor(d, font)
		ed.TextInput().ReplaceText(0, 0, "x")
		d.Save(false)
		opts := bareOptions(ed, d, "test", false)
		defer silentClose(opts.OnClose)
		if opts.MayClose() {
			t.Fatal("the close went ahead while the save the person asked for had no outcome yet")
		}
		d.WaitSave()
		if opts.MayClose() {
			t.Fatal("the save failed and the close went ahead: the typed text is lost")
		}
		if m := ed.Message(); !strings.Contains(m, "bare.txt not saved: ") {
			t.Errorf("the failed save is not said in the window: %q", m)
		}
	})
}

// silentClose runs a window's OnClose with the log kept out of the test's
// output.
func silentClose(onClose func()) {
	var said bytes.Buffer
	old := log.Writer()
	log.SetOutput(&said)
	defer log.SetOutput(old)
	onClose()
}
