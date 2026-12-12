package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The keys table (notes/experiments/keys-table-2026-11-24.md, "Text view
// keys") gives VS Code file.reload on cmd-alt-shift-R and overwrite in
// place on ctrl-alt-S: VS Code's cmd-alt-R is Reveal in Finder and its
// cmd-alt-S is Save All. The VS Code preset keeps MacKeymap's cmd-alt-R
// and cmd-alt-S (R86: a known key does what it does there or nothing).
// Note: the builder's brief said "VS Code = MacKeymap minus cmd-K cmd-S",
// so the brief and the table disagree; the front rules.
func TestZZRevKeysTextVSCodeReloadAndOverwriteKeys(t *testing.T) {
	vs := PresetKeymap(PresetVSCode).Text()
	for spec, want := range map[string]string{
		"cmd-alt-R":       "",
		"cmd-alt-S":       "",
		"cmd-alt-shift-R": "file.reload",
		"ctrl-alt-S":      "file.overwriteInPlace",
	} {
		if got, _ := textBound(vs, key(t, spec)); got != want {
			t.Errorf("vscode %s: %q, want %q", spec, got, want)
		}
	}
}

// What a VS Code user sees: with unsaved text, cmd-alt-R (Reveal in
// Finder in VS Code) replaces the text by the file on disk.
func TestZZRevKeysTextVSCodeCmdAltRReplacesText(t *testing.T) {
	km := PresetKeymap(PresetVSCode)
	w := keymapWorkspace(t, &km)
	s := newSurface(t, w)
	s.settle()
	s.driver().Type("mine ")
	if err := os.WriteFile(filepath.Join(w.cfg.Root, Sample), []byte("from disk\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	press(t, w, s.h, "cmd-alt-R")
	s.settle()
	for i := 0; i < 20; i++ {
		s.frame()
	}
	if !strings.HasPrefix(w.Text(), "mine ") {
		t.Errorf("vscode cmd-alt-R replaced the unsaved text by the disk's: %q", w.Text())
	}
}
