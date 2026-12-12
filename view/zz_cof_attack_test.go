package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Review of the clash Overwrite (option B, 2026-12-04), Fable 5.2. The
// promise attacked: "Overwrite replaces only the bytes that were at the
// path when you were asked; anything else there asks again."

const (
	cofTheirs = "ONE\ntwo\n"
	cofMine   = "MINE one\ntwo\n"
)

// cofPress is one cmd-S, waited for.
func cofPress(d *Document) {
	d.Save(false)
	d.WaitSave()
}

// Armed on v1; the file is rewritten (v2) and a look sees it (pending, no
// merge yet): the answer writes nothing.
func TestZZCofLookSawNewBytesNoMergeYetAnswerWritesNothing(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	const v2 = "ONE\ntwo\nthree\n"
	writeAside(t, p, v2)
	<-zzLook(d)
	for i := range 2 {
		cofPress(d)
		if got := readFile(t, p); got != v2 || !d.Modified() {
			t.Fatalf("cmd-S #%d wrote over bytes never asked about: file %q modified %v", i+1, got, d.Modified())
		}
	}
}

// A-B-A. Armed on v1; v2 is read and clashes (restated, record v2); the
// file goes back to v1 with no look. The record is v2's: no press may
// write over v1 until a look reads it again.
func TestZZCofABARecordOfV2NeverWritesOverV1(t *testing.T) {
	d, _, p, rec1 := reopenClash(t)
	const v2 = "ONE\ntwo\nthree\n"
	writeAside(t, p, v2)
	reopenLook(t, d, false)
	if _, _, rec2 := reopenBase(d); rec2.q == rec1.q || rec2.id.Hash == rec1.id.Hash {
		t.Fatalf("premise: the second clash is a new record: %+v then %+v", rec1, rec2)
	}
	if d.ClashOverwriteOffered() {
		t.Fatal("Overwrite still offered (armed) after the question was restated on new bytes")
	}
	writeAside(t, p, cofTheirs)
	for i := range 3 {
		cofPress(d)
		if got := readFile(t, p); got != cofTheirs {
			t.Fatalf("cmd-S #%d wrote over v1 on v2's record: file %q", i+1, got)
		}
	}
}

// Armed; the folder is removed and made again (a second branch switch)
// with a file of the very same bytes: another folder, never read. Nothing
// is written there, whatever is pressed.
func TestZZCofFolderSwappedAgainSameBytesWritesNothing(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	dir := filepath.Dir(p)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, cofTheirs)
	for i := range 3 {
		cofPress(d)
		if got := readFile(t, p); got != cofTheirs {
			t.Fatalf("cmd-S #%d wrote into a folder nothing read: file %q", i+1, got)
		}
		if d.ClashOverwriteOffered() {
			t.Fatalf("cmd-S #%d: Overwrite offered for a folder nothing read", i+1)
		}
	}
}

// Armed; Save all (and the close modal's save) is not the person's answer.
func TestZZCofSaveAllIsNotTheAnswer(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	d.save(false, filestore.Options{}, true)
	d.WaitSave()
	if got := readFile(t, p); got != cofTheirs {
		t.Fatalf("Save all answered Overwrite: file %q", got)
	}
	// the same with a change seen and not yet merged
	const v2 = "ONE\ntwo\nthree\n"
	writeAside(t, p, v2)
	<-zzLook(d)
	d.save(false, filestore.Options{}, true)
	d.WaitSave()
	if got := readFile(t, p); got != v2 {
		t.Fatalf("Save all over a pending change wrote: file %q", got)
	}
}

// Two presses at once on the unarmed clash question (the person has seen
// only "Reload / Save As"): the second, queued behind the first, is not an
// answer to the Overwrite question the first one raises.
func TestZZCofDoublePressNeverAnswersAQuestionNotYetShown(t *testing.T) {
	d, _, _, p, _ := reopenTab(t, cofTheirs)
	reopenLook(t, d, true)
	if _, why := d.Status(); strings.Contains(why, "Overwrite") {
		t.Fatalf("premise: before any cmd-S the question has no Overwrite: %q", why)
	}
	d.Save(false)
	d.Save(false)
	d.WaitSave()
	d.WaitSave()
	if got := readFile(t, p); got != cofTheirs {
		t.Fatalf("a double press overwrote before Overwrite was shown: file %q", got)
	}
}

// Armed; the file gets another hard link. Local.Replace refuses; nothing
// is written through either name, and the refusal's own offer (overwrite
// in place) is not a way round the question.
func TestZZCofHardLinkedFileRefusedBothNamesKept(t *testing.T) {
	d, top, p, _ := reopenClash(t)
	other := filepath.Join(top, "other-name.go")
	if err := os.Link(p, other); err != nil {
		t.Skip("no hard links here:", err)
	}
	cofPress(d)
	if readFile(t, p) != cofTheirs || readFile(t, other) != cofTheirs {
		t.Fatalf("Overwrite of a hard-linked file wrote: %q / %q", readFile(t, p), readFile(t, other))
	}
	if !d.Modified() {
		t.Fatal("the tab reads clean after a refused Overwrite")
	}
	st, why := d.Status()
	t.Logf("after the refusal: state %v why %q failure %q in-place offered %v clash offered %v", st, why, d.SaveFailure(), d.OverwriteOffered(), d.ClashOverwriteOffered())
	// the refusal's own offer, taken
	started := d.OverwriteInPlace()
	d.WaitSave()
	a, b := readFile(t, p), readFile(t, other)
	st, why = d.Status()
	t.Logf("overwrite in place: started %v, files %q / %q, state %v why %q modified %v", started, a, b, st, why, d.Modified())
	if a != b {
		t.Fatalf("the hard link was broken: %q / %q", a, b)
	}
	if (a == r39Text(d)) == d.Modified() {
		t.Fatalf("file %q, buffer %q, modified %v", a, r39Text(d), d.Modified())
	}
}

// Armed; the file is deleted and a look sees that. No press creates it.
func TestZZCofDeletedThenLookedNoCreate(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	<-zzLook(d)
	d.WaitSave()
	for i := range 2 {
		cofPress(d)
		if _, err := os.Lstat(p); err == nil {
			t.Fatalf("cmd-S #%d created the deleted file: %q", i+1, readFile(t, p))
		}
	}
	_, why := d.Status()
	t.Logf("question over a deleted file: %q", why)
}

// The person types after being asked: Overwrite writes the text as it is
// when pressed, and the tab is clean (no text lost, none left unsaved).
func TestZZCofTypingAfterTheQuestionIsWritten(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	r39Type(t, d, "two", "ALSO ")
	cofPress(d)
	if got := readFile(t, p); got != "MINE one\nALSO two\n" || d.Modified() || r39Text(d) != got {
		t.Fatalf("Overwrite after typing: file %q buffer %q modified %v", got, r39Text(d), d.Modified())
	}
	// and the tab is an ordinary one again: the next edit saves plainly
	r39Type(t, d, "ALSO", "x")
	cofPress(d)
	if got := readFile(t, p); got != r39Text(d) || d.Modified() || zzAsking(d) {
		t.Fatalf("the save after an Overwrite: file %q buffer %q asking %v", got, r39Text(d), zzAsking(d))
	}
}

// After an Overwrite the tab keeps no trace of the reopen: an outside
// change beside unsaved text merges as in any tab (not "came back in a new
// folder"), and its save needs no question.
func TestZZCofAfterOverwriteTheTabIsOrdinary(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	cofPress(d)
	if got := readFile(t, p); got != cofMine {
		t.Fatalf("premise: Overwrite wrote: %q", got)
	}
	if b, re, rec := reopenBase(d); re || rec.q != 0 || !b.ok {
		t.Fatalf("after Overwrite: reopened %v record %+v base %+v", re, rec, b)
	}
	r39Type(t, d, "MINE", "my ")
	writeAside(t, p, "MINE one\ntwo\nthree\n")
	reopenLook(t, d, false)
	r39Until(t, d, "the outside line merged", func() bool { return r39Text(d) == "my MINE one\ntwo\nthree\n" })
	if _, why := d.Status(); clashAsked(why) {
		t.Fatalf("an ordinary change after Overwrite asked the reopen question: %q", why)
	}
	cofPress(d)
	if got := readFile(t, p); got != "my MINE one\ntwo\nthree\n" || zzAsking(d) {
		t.Fatalf("the save after the merge: file %q asking %v", got, zzAsking(d))
	}
}

// SMALL. Armed; the file is deleted and a look sees that. The question
// still says the file "came back ... with lines that clash" and offers
// "Reload: take that file": there is no file.
func TestZZCofDeletedFileQuestionDoesNotClaimAClash(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	<-zzLook(d)
	d.WaitSave()
	cofPress(d)
	if _, why := d.Status(); strings.Contains(why, "lines that clash") || strings.Contains(why, "take that file") {
		t.Fatalf("the question over a deleted file names a file and a clash: %q", why)
	}
}

// SMALL. Armed; the file has another hard link, so the Overwrite is
// refused and "overwrite in place" is offered. Taking that offer must
// either write (both names, the tab clean) or not be offered: it does
// neither, it asks the Overwrite question again, whose answer is refused
// again.
func TestZZCofHardLinkRefusalOfferLeadsSomewhere(t *testing.T) {
	d, top, p, _ := reopenClash(t)
	other := filepath.Join(top, "other-name.go")
	if err := os.Link(p, other); err != nil {
		t.Skip("no hard links here:", err)
	}
	cofPress(d)
	if !d.OverwriteOffered() {
		return // not offered: nothing to lead anywhere
	}
	d.OverwriteInPlace()
	d.WaitSave()
	if a, b := readFile(t, p), readFile(t, other); a != r39Text(d) || b != a || d.Modified() {
		_, why := d.Status()
		t.Fatalf("the offered overwrite in place wrote nothing: files %q / %q, modified %v, asked %q", a, b, d.Modified(), why)
	}
}

// SMALL (probe). A tab with no base (a new file, never saved) whose folder
// comes back with a clashing file: is the clash loop ended for it too?
func TestZZCofNoBaseTabStillLoops(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "new.go")
	d, _ := slOpen(t, p)
	r3type(d, 0, "MINE\n")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "THEIRS\n")
	reopenLook(t, d, false)
	var whys []string
	for range 3 {
		cofPress(d)
		_, why := d.Status()
		whys = append(whys, why)
		if got := readFile(t, p); got != "THEIRS\n" && got != r39Text(d) {
			t.Fatalf("file %q is neither theirs nor the buffer %q", got, r39Text(d))
		}
	}
	if readFile(t, p) == "THEIRS\n" && d.Modified() && strings.Contains(whys[2], "Save again") {
		t.Fatalf("three presses, nothing written, and the question still says Save again (a create that can never happen): %q; buffer %q", whys[2], r39Text(d))
	}
}
