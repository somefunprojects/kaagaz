package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Review of the late fixes to clash Overwrite (2a6aba308..2a42c5e67),
// Opus 5.5. Failing tests only; no production code changed.

// Fix (1): armed clash, the file deleted, a look sees it. cmd-S refuses
// unarmed and never creates (the ruling: a deleted file, no create). The
// question it shows must not offer an answer that never works: its text is
// awayText(Removed), which ends with createHint ("Save again: create P if
// nothing is there"), yet every later cmd-S takes the same unarmed branch
// (saveidentity.go:491) and creates nothing: the loop the late commit set
// out to end. It also says the folder "was removed or replaced", naming the
// folder that is there; only the file went.
func TestZZCoflDeletedQuestionOffersNoCreateThatNeverHappens(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	<-zzLook(d)
	d.WaitSave()
	var why string
	for i := range 3 {
		cofPress(d)
		_, why = d.Status()
		if _, err := os.Lstat(p); err == nil {
			t.Fatalf("premise (fix 1): cmd-S #%d created the deleted file", i+1)
		}
	}
	if strings.Contains(why, "Save again") {
		t.Fatalf("three presses created nothing (as ruled), yet the question offers Save again: create: %q", why)
	}
	if strings.Contains(why, "was removed or replaced") {
		t.Fatalf("the question says the folder was removed; it is there, only the file went: %q", why)
	}
}

// Q3: clashWithoutOverwrite's new branch (saveidentity.go:372) is true for
// any away question shown in a reopened tab, not only a clash. A reopened
// tab whose folder is removed again (another branch switch): cmd-S refuses
// with the folder-removed question, armed, whose text says "Save again:
// create P" and whose next cmd-S does create it (answerAway). The key strip
// (editor.go:1564) then shows only Reload and Save As, hiding the save key
// that works. On 2a6aba308 the strip offered it.
func TestZZCoflReopenedFolderRemovedAgainStripHidesTheWorkingSave(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	dir := filepath.Dir(p)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	<-zzLook(d)
	d.WaitSave()
	cofPress(d)
	_, why := d.Status()
	noSave := d.clashWithoutOverwrite()
	if !strings.Contains(why, "Save again") {
		t.Skipf("premise: the folder-removed question (with Save again) is not the one shown: %q", why)
	}
	cofPress(d)
	created := readFileOK(p) == r39Text(d)
	if noSave && created {
		t.Fatalf("the strip offered only Reload / Save As (clashWithoutOverwrite) while the question said %q, and the next cmd-S created %s", why, p)
	}
	if noSave {
		t.Fatalf("the strip offered only Reload / Save As (clashWithoutOverwrite) while the question says Save again: %q", why)
	}
}

func readFileOK(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return "\x00missing"
	}
	return string(b)
}
