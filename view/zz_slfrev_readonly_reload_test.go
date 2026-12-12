package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// small: awayTextMode (view/saveidentity.go:205-214) ends read-only away
// messages with "Reload: take what is there" and notesEach
// (view/editor.go:1545-1552) offers "<key> reload from disk", but TryReload
// (view/document.go:1595) unconditionally refuses every read-only document
// with "read-only: not reloaded". The prompt must not offer Reload unless
// reloading a read-only document actually works.
func TestZZSLFRevReadOnlyAwayPromptOffersReloadWhichRefuses(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "bad \xc3\x28 bytes\n")
	d, _ := slOpen(t, p)
	if d.ReadOnlyReason() == "" {
		t.Fatal("premise: opened read-only")
	}

	if err := os.Rename(dir, filepath.Join(top, "dir2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "OTHER\n")
	d.CheckDisk()
	d.WaitSave()

	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("premise: expected read-only away question, got (%v, %q)", sv, why)
	}
	ed := NewEditor(d, port.FontSpec{Family: "Mono", Size: 14})
	strip, _ := ed.StatusText()
	_, why := d.Status()
	if strings.Contains(why, "Reload") || strings.Contains(strip, "reload from disk") {
		if err := d.TryReload(); err != nil {
			t.Fatalf("small: read-only away prompt offers Reload (why=%q strip=%q), but TryReload refuses: %v", why, strip, err)
		}
	}
}
