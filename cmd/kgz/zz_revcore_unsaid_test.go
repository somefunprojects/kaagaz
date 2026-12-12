//go:build darwin || cgo

package main

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// R73.1, "or its failure said". SaveFailure (view/document.go:198) says
// nothing when the text equals what was loaded, unless a look saw the file
// deleted. cmd-S was asked for, failed, and there is no file with that text.
func TestZZRevCoreAFailedSaveWithNoFileIsSaidAtClose(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write a read-only directory")
	}
	for _, c := range []struct {
		name string
		rig  func(t *testing.T, dir string)
		text string // "" = the file is not there when it is opened
	}{
		{"a new file in a directory that takes none", func(t *testing.T, dir string) {
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(dir, 0o700) })
		}, ""},
		{"the directory became a file: the buffer is the only copy", func(t *testing.T, dir string) {
			if err := os.Rename(dir, dir+".moved"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "the only copy\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "d")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "f.txt")
			if c.text != "" {
				if err := os.WriteFile(path, []byte(c.text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			d, err := view.OpenDocument(context.Background(), filestore.Local{}, path, buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			ed := view.NewEditor(d, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
			c.rig(t, dir)
			d.Save(false)
			d.WaitSave()
			if _, err := os.Stat(path); err == nil {
				t.Fatal("the rig's save did not fail")
			}
			var said bytes.Buffer
			old := log.Writer()
			log.SetOutput(&said)
			defer log.SetOutput(old)
			bareOptions(ed, d, "test", false).OnClose()
			if !strings.Contains(said.String(), "not saved") {
				t.Errorf("the asked save failed and there is no such file; the close said %q", said.String())
			}
		})
	}
}
