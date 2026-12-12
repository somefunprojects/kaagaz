package view

// Review 1: load and save.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Every byte the user did not touch comes back from a save: line endings of
// each kind in one file, a missing final newline, a byte order mark, lone
// CR, NUL, UTF-16.
func TestReview1SaveKeepsEveryOtherByte(t *testing.T) {
	utf16le := []byte{0xff, 0xfe, 'a', 0, '\r', 0, '\n', 0, 0x3d, 0xd8, 0x4d, 0xdc, '\n', 0, 'z', 0}
	cases := map[string][]byte{
		"lf":        []byte("a\nb\n"),
		"crlf":      []byte("a\r\nb\r\n"),
		"mixed":     []byte("a\r\nb\nc\rd\r\n\n\r\ne"),
		"nofinal":   []byte("a\nb"),
		"empty":     {},
		"only-crlf": []byte("\r\n"),
		"bom":       []byte("\xef\xbb\xbfa\r\nb"),
		"nul":       []byte("a\x00b\n\x00"),
		"lone-cr":   []byte("\r\r\n\r"),
		"clusters":  []byte("é\n🇳🇱🇳\n‍\n"),
		"utf16le":   utf16le,
	}
	for name, data := range cases {
		p := filepath.Join(t.TempDir(), name)
		os.WriteFile(p, data, 0o644)
		x := openFile(t, filestore.Local{}, p)
		if ro := x.doc.ReadOnlyReason(); ro != "" {
			t.Errorf("%s: opens read-only: %s", name, ro)
			continue
		}
		// saving the untouched text writes the same bytes
		if st, why := x.save(true); st != SaveSaved {
			t.Errorf("%s: save: %d %s", name, st, why)
		}
		if got, _ := os.ReadFile(p); !bytes.Equal(got, data) {
			t.Errorf("%s: an untouched save changed the file:\n got  %q\n want %q", name, got, data)
		}
		// type at the end, save, delete it again, save: the same bytes
		x.do("cursor.docEnd")
		x.typ("Q")
		if st, why := x.save(false); st != SaveSaved {
			t.Errorf("%s: save: %d %s", name, st, why)
		}
		got, _ := os.ReadFile(p)
		if name != "utf16le" && !bytes.Equal(got, append(append([]byte{}, data...), 'Q')) {
			t.Errorf("%s: after typing Q at the end the file is %q", name, got)
		}
		if name == "utf16le" && !bytes.Equal(got, append(append([]byte{}, data...), 'Q', 0)) {
			t.Errorf("%s: after typing Q at the end the file is %q", name, got)
		}
		x.do("delete.charLeft")
		x.save(false)
		if got, _ := os.ReadFile(p); !bytes.Equal(got, data) {
			t.Errorf("%s: after deleting the Q again the file differs:\n got  %q\n want %q", name, got, data)
		}
		if x.doc.Modified() {
			t.Errorf("%s: modified after a save", name)
		}
	}
}

// Bytes that are not valid text are never written back changed, whatever
// the user tries.
func TestReview1InvalidUTF8IsNeverTouched(t *testing.T) {
	for name, data := range map[string][]byte{
		"bad-utf8":  []byte("ok\n\xff\xfe bad \xc3\n"),
		"truncated": []byte("caf\xc3"),
		"overlong":  []byte("a\xc0\xafb\n"),
		"surrogate": []byte("a\xed\xa0\x80b\n"),
		"odd-utf16": {0xff, 0xfe, 'a', 0, 'b'},
		"lone-surr": {0xff, 0xfe, 0x3d, 0xd8, 'a', 0},
	} {
		p := filepath.Join(t.TempDir(), name)
		os.WriteFile(p, data, 0o644)
		x := openFile(t, filestore.Local{}, p)
		for _, cmd := range Commands() {
			a := Args{}
			if c, _ := LookupCommand(cmd); c.declares("text") {
				a.Text = "x"
			}
			x.doArgs(cmd, a)
			x.doc.WaitSave()
		}
		x.typ("typed")
		x.ed.ReplaceText(0, 1, "ime")
		x.ed.Event(x.host, pasteEvent("pasted"))
		x.save(true)
		if got, _ := os.ReadFile(p); !bytes.Equal(got, data) {
			t.Errorf("%s: the file changed:\n got  %q\n want %q", name, got, data)
		}
		if x.doc.ReadOnlyReason() == "" {
			t.Errorf("%s: not read-only", name)
		}
	}
}

// A save that fails leaves the file, the text and "modified" as they were,
// says why, and the next save works once the cause is gone.
//
// This is the reviewer's test with the reviewer's cause again: the
// directory is made read-only. An earlier fix round had swapped the cause
// for a read-only file, because that round wrote such a file in place by
// itself; ruling R15 took the automatic in-place write away, so the
// original cause fails the save again and the test stands as it was meant
// (the second review, TestReview2OriginalCauseReadOnlyDirectory, records
// the history). The read-only file is kept as the test after this one.
func TestReview1FailedSaveThenRecovery(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root")
	}
	dir := filepath.Join(t.TempDir(), "d")
	os.Mkdir(dir, 0o755)
	p := filepath.Join(dir, "f.txt")
	writeFile(t, p, "text\n", 0o644)
	x := openFile(t, filestore.Local{}, p) // Changed (R43): no journal directory
	x.typ("a")
	os.Chmod(dir, 0o555)
	st, why := x.save(false)
	if st != SaveFailed || why == "" {
		t.Errorf("state %d %q", st, why)
	}
	if !strings.Contains(x.status(), "SAVE FAILED") {
		t.Errorf("status %q", x.status())
	}
	if st, _ := x.save(true); st != SaveFailed { // overwriting is about what is on disk, not about permissions
		t.Errorf("save-overwrite in a read-only directory: state %d", st)
	}
	if got := readFile(t, p); got != "text\n" {
		t.Errorf("file %q", got)
	}
	if !x.doc.Modified() {
		t.Error("not modified after a failed save")
	}
	os.Chmod(dir, 0o755)
	if st, why := x.save(false); st != SaveSaved {
		t.Errorf("second save: %d %q", st, why)
	}
	if got := readFile(t, p); got != "atext\n" {
		t.Errorf("file %q", got)
	}
	if x.doc.Modified() {
		t.Error("modified after the save that worked")
	}
	if m, _ := filepath.Glob(filepath.Join(dir, ".*")); len(m) > 0 {
		t.Errorf("left behind: %v", m)
	}
}

// The same with a file the user may not write as the cause (the variant
// an earlier fix round had put in the place of the test above).
func TestFailedSaveOfReadOnlyFileThenRecovery(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root")
	}
	dir := filepath.Join(t.TempDir(), "d")
	os.Mkdir(dir, 0o755)
	p := filepath.Join(dir, "f.txt")
	writeFile(t, p, "text\n", 0o644)
	x := openFile(t, filestore.Local{}, p)
	x.typ("a")
	os.Chmod(p, 0o444)
	st, why := x.save(false)
	if st != SaveFailed || !strings.Contains(why, "read-only") {
		t.Errorf("state %d %q", st, why)
	}
	if st, _ := x.save(true); st != SaveFailed { // forcing is about what is on disk, not about permissions
		t.Errorf("forced save of a read-only file: state %d", st)
	}
	os.Chmod(p, 0o644)
	if got := readFile(t, p); got != "text\n" {
		t.Errorf("file %q", got)
	}
	if !x.doc.Modified() {
		t.Error("not modified after a failed save")
	}
	if st, why := x.save(false); st != SaveSaved {
		t.Errorf("second save: %d %q", st, why)
	}
	if got := readFile(t, p); got != "atext\n" {
		t.Errorf("file %q", got)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, ".*")); len(m) > 0 {
		t.Errorf("left behind: %v", m)
	}
}

// The directory cannot be written but the file can. Ruling R15: the save
// is refused with the reason (no automatic write in place), the overwrite
// in place is offered, and that saves the file. (Before R15 this test
// expected the first save to go through in place.)
func TestSaveInReadOnlyDirectory(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root")
	}
	dir := filepath.Join(t.TempDir(), "d")
	os.Mkdir(dir, 0o755)
	p := filepath.Join(dir, "f.txt")
	writeFile(t, p, "text\n", 0o644)
	x := openFile(t, filestore.Local{}, p)
	x.typ("a")
	os.Chmod(dir, 0o555)
	defer os.Chmod(dir, 0o755)
	if st, why := x.save(false); st != SaveFailed || !strings.Contains(why, "directory cannot be written") {
		t.Errorf("state %d %q", st, why)
	}
	if got := readFile(t, p); got != "text\n" {
		t.Errorf("refused, yet the file is %q", got)
	}
	if !strings.Contains(x.status(), "file.overwriteInPlace") || !strings.Contains(x.status(), "not crash-safe") {
		t.Errorf("status %q does not offer the overwrite in place, or not with its label", x.status())
	}
	x.do("file.overwriteInPlace")
	x.doc.WaitSave()
	if st, why := x.doc.Status(); st != SaveSaved {
		t.Errorf("overwrite in place: state %d %q", st, why)
	}
	if got := readFile(t, p); got != "atext\n" {
		t.Errorf("file %q", got)
	}
	if !strings.Contains(x.status(), "saved (in place, not crash-safe)") || x.doc.Modified() {
		t.Errorf("status %q", x.status())
	}
	// not on offer without a refusal
	x.typ("b")
	if x.doc.OverwriteInPlace() {
		t.Error("the overwrite in place ran without having been offered")
	}
}

// Save racing an agent's edit and the human's typing: the file holds
// exactly the text of the moment cmd-S was pressed, and "modified" is right
// at each point, including after undoing back to what was saved.
func TestReview1SaveRacesEdits(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeFile(t, p, "one\ntwo\n", 0o644)
	g := &gateStore{gate: make(chan struct{})}
	x := openFile(t, g, p)
	x.typ("H")
	x.pause(time.Second)
	x.do("file.save")
	x.ed.AgentReplace(5, 5, "AGENT ")
	x.typ("i")
	close(g.gate)
	x.doc.WaitSave()
	if got := readFile(t, p); got != "Hone\ntwo\n" {
		t.Errorf("file %q, want the text as it was when save was asked", got)
	}
	if !x.doc.Modified() {
		t.Error("not modified although the agent and the human edited during the save")
	}
	x.pause(time.Second)
	x.do("edit.undo") // the "i"
	if !x.doc.Modified() {
		t.Error("clean after undoing the human's edit, but the agent's edit is not saved")
	}
	x.do("agent.undoTurn")
	if x.text() != "Hone\ntwo\n" {
		t.Fatalf("text %q", x.text())
	}
	if x.doc.Modified() {
		t.Errorf("modified although the text equals the saved file again (status %q)", x.status())
	}
	// further undo goes below the saved text
	x.do("edit.undo")
	if x.text() != "one\ntwo\n" || !x.doc.Modified() {
		t.Errorf("text %q modified=%v", x.text(), x.doc.Modified())
	}
	x.do("edit.redo")
	if x.doc.Modified() {
		t.Errorf("modified after redo back to the saved text")
	}
}

func pasteEvent(s string) port.PasteEvent { return port.PasteEvent{Text: s} }
