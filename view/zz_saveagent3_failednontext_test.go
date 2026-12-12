package view

import (
	"os"
	"strings"
	"testing"
)

// Review rv/saveagent-r3. The gap the builder named, on its strips: a
// dirty answer to "replaced with non-text content" fails, the person undoes
// back to clean, the store recovers. The tab holds nothing of the person's
// under the non-text question, so (promise 3) the strip may not offer cmd-S,
// and (promise 2) cmd-S refuses with the clean refusal line that names the
// way out, writing nothing. SMALL: nothing is written and nothing is
// offered; the line said is the re-asked question ("...; not saved"), not
// notTextNotSaved (d.reason no longer starts with nonTextWhy after the
// failure, so writesBackLocked misses it).
func TestZZSaveagent3FailedNonTextAnswerUndoneStillOffersSave(t *testing.T) {
	old := settleCut
	settleCut = 0
	t.Cleanup(func() { settleCut = old })

	d, e, st := revsaveOpen(t)
	bin := "\x00\x01\x02\xff\xfe"
	if err := os.WriteFile(d.Path, []byte(bin), 0o600); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	d.MergeDisk(Agent)
	d.WaitSave()
	if !d.DiskConflict() {
		s, why := d.Status()
		t.Fatalf("premise: not asked about non-text: %v %q", s, why)
	}

	// The person's answer: an edit, then cmd-S, which fails.
	e.TextInput().ReplaceText(0, 0, "x")
	st.gone = true
	if !d.Save(false) {
		t.Fatal("premise: the dirty answer did not start")
	}
	d.WaitSave()
	if d.SaveFailure() == "" {
		t.Fatal("premise: the dirty answer did not fail")
	}
	st.gone = false
	if _, err := e.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.Modified() {
		t.Fatal("premise: undo did not return the tab to clean")
	}

	e.KeyName = func(cmd string) string { return "<" + cmd + ">" }
	if note, _ := e.notes(); strings.Contains(note, "<file.save>") {
		t.Errorf("clean tab under non-text after a failed answer: the strip offers cmd-S: %q", note)
	}
	if _, err := e.Exec(&nopHost{}, "file.save", Args{}); err != nil {
		t.Fatal(err)
	}
	d.WaitSave()
	if got, _ := os.ReadFile(d.Path); string(got) != bin {
		t.Fatalf("cmd-S on a clean tab wrote over the agent's non-text bytes: %q", got)
	}
	if note, _ := e.notes(); !strings.Contains(note, "edit, then save") {
		t.Errorf("cmd-S on a clean tab under non-text: the strip does not say the clean refusal: %q", note)
	}
}
