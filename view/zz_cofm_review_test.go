package view

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Review of 6e8317716 (reopenDeletedText and noOverwriteText), Gemini Hydrogen.
// Failing tests only; no production code changed.

// BIG: when an Overwrite answer fails with ErrNeedsOverwrite (document.go:1050,
// e.g. hard link), its errAway sets noArm: true and offers only Reload and Save
// As ("cannot be replaced ... Reload: ... Save As: ..."). That text is not in
// noOverwriteText (saveidentity.go:853), so a refused cmd-S queued while the
// save is in flight enters startAskedLocked (document.go:754-758) and arms
// d.awayArmed = d.question. If the folder is then removed, the next cmd-S
// creates the file via answerAway without ever showing "Save again: create".
func TestZZCofmNeedsOverwriteArmedByQueuedSaveAndCreatesAfterFolderRemoval(t *testing.T) {
	d, st, top, dir, p := clashOpenTab(t, cofTheirs)
	reopenLook(t, d, true)
	if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
		t.Fatalf("premise: cmd-S #1 arms Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
	}
	other := filepath.Join(top, "link.go")
	if err := os.Link(p, other); err != nil {
		t.Skip("no hard links here:", err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	st.mu.Lock()
	st.onBeforeRep = func(context.Context, string) {
		once.Do(func() {
			close(entered)
			<-release
		})
	}
	st.mu.Unlock()

	d.Save(false) // press 1: Overwrite answer, hits ErrNeedsOverwrite
	<-entered
	d.Save(false) // press 2: queued while press 1 is in flight
	close(release)
	d.WaitSave()

	_, why := d.Status()
	if !strings.Contains(why, "cannot be replaced") {
		t.Fatalf("premise: expected ErrNeedsOverwrite question, got %q", why)
	}
	if strings.Contains(why, "Save again") || hasOverwriteLabel(why, p) {
		t.Fatalf("premise: question must offer neither Overwrite nor Save again: %q", why)
	}

	d.mu.Lock()
	armed := d.awayAnswerLocked()
	d.mu.Unlock()
	if armed {
		t.Errorf("startAskedLocked armed ErrNeedsOverwrite question %q (not in noOverwriteText)", why)
	}

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	<-zzLook(d)
	cofPress(d) // press 3: must ask folder-removed first, never create directly
	if _, err := os.Stat(p); err == nil {
		t.Fatalf("cmd-S after ErrNeedsOverwrite + folder removal created %s without ever asking Save again", p)
	}
}

// small: clashWithoutOverwrite (saveidentity.go:373) uses noOverwriteText, which
// misses the ErrNeedsOverwrite refusal text (document.go:1050). As a result,
// Editor.notesEach (editor.go:1572) falls into default and puts "overwrite" in
// the key strip for a file that cannot be replaced.
func TestZZCofmNeedsOverwriteStripOffersOverwrite(t *testing.T) {
	d, top, p, _ := reopenClash(t)
	other := filepath.Join(top, "link.go")
	if err := os.Link(p, other); err != nil {
		t.Skip("no hard links here:", err)
	}
	asked, why := reopenSave(d)
	if !asked || !strings.Contains(why, "cannot be replaced") {
		t.Fatalf("premise: expected ErrNeedsOverwrite refusal, got asked=%v why=%q", asked, why)
	}

	ed := NewEditor(d, port.FontSpec{})
	ed.KeyName = func(cmd string) string { return cmd }
	note, _ := ed.notes()
	if hasOverwriteLabel(note, p) {
		t.Fatalf("key strip offered overwrite on ErrNeedsOverwrite question %q: strip=%q", why, note)
	}
}
