package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The file pane's header shows the editor's notes (frame.go: w.cur.ed.Notes()).
// view/editor.go spells the conflict note "cmd-S writes your text, cmd-alt-R
// loads the file" and view/document.go the overwrite notice "cmd-alt-S
// (file.overwriteInPlace) ...", whatever the live preset. Under JetBrains
// cmd-alt-R does nothing (reload is cmd-alt-Y); under VS Code it does
// nothing either (reload is cmd-alt-shift-R) and cmd-alt-S does nothing
// (overwrite is ctrl-alt-S). The header then names a key that does nothing.

func conflictNotes(t *testing.T, km Keymap) string {
	t.Helper()
	w := keymapWorkspace(t, &km)
	s := newSurface(t, w)
	s.settle()
	s.driver().Type("mine ")
	const disk = "\x7fELF\x00\x01\x02\xff\xfe\x00rest\n" // not text: a conflict, not a merge
	if err := os.WriteFile(filepath.Join(w.cfg.Root, Sample), []byte(disk), 0o644); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); !w.cur.doc.DiskConflict(); {
		if time.Now().After(end) {
			t.Fatal("no conflict")
		}
		w.CheckDisk(Sample)
		s.frame()
		time.Sleep(10 * time.Millisecond)
	}
	s.frame()
	notes, _ := w.cur.ed.Notes()
	return notes
}

func TestZZRev2KeysTextConflictNoteNamesPresetReload(t *testing.T) {
	for _, c := range []struct {
		p      Preset
		reload string
	}{{PresetJetBrains, "cmd-alt-Y"}, {PresetVSCode, "cmd-alt-shift-R"}} {
		notes := conflictNotes(t, PresetKeymap(c.p))
		if strings.Contains(notes, "cmd-alt-R") {
			t.Errorf("preset %v: the file header says %q; cmd-alt-R does nothing there (reload is %s)", c.p, notes, c.reload)
		}
	}
}

// A file with another hard link cannot be replaced: the save is refused and
// the header offers the overwrite in place on cmd-alt-S. Under VS Code that
// key does nothing (VS Code's Save All); the overwrite is ctrl-alt-S.
func TestZZRev2KeysTextOverwriteNoticeNamesPresetKey(t *testing.T) {
	km := PresetKeymap(PresetVSCode)
	w := keymapWorkspace(t, &km)
	s := newSurface(t, w)
	s.settle()
	if err := os.Link(filepath.Join(w.cfg.Root, Sample), filepath.Join(w.cfg.Root, "other-link.go")); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("mine ")
	press(t, w, s.h, "cmd-S")
	var notes string
	for end := time.Now().Add(10 * time.Second); ; {
		s.frame()
		notes, _ = w.cur.ed.Notes()
		if strings.Contains(notes, "NOT crash-safe") || strings.Contains(notes, "crash-safe") {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("no overwrite notice: %q", notes)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if strings.Contains(notes, "cmd-alt-S") {
		t.Errorf("vscode: the file header says %q; cmd-alt-S does nothing there (overwrite in place is ctrl-alt-S)", notes)
	}
}
