package reviewdoc

import (
	"slices"
	"strings"
	"testing"
)

// Restated from TestZZNeonBinaryControlBytesShortBinaryOneLine under the
// front's 2026-12-05 git-rule ruling:
//  1. A file with >30% control bytes and no NUL is text (never hidden in
//     SectionBinary), shown escaped in LinesShortBinary with R14's "hidden or
//     unusual characters" reason.
//  2. A file with a NUL in its first 8000 raw bytes (even near byte 7999) goes
//     to SectionBinary and collapses to one "+binary, " line in LinesShortBinary
//     (R107).
func TestBinaryGitRuleControlBytesStayEscapedText(t *testing.T) {
	r := r1NewRepo(t)
	base := r.commit(map[string]string{
		"main.go": "package main\n\nfunc main() {}\n",
	})
	ctrlText := strings.Repeat("\x01\x01a\n", 40)
	head := r.commit(map[string]string{
		"main.go":       "package main\n\nfunc main() { println() }\n",
		"data/ctrl.txt": ctrlText,
	})
	d := r.doc(base, head)
	it := byPath(t, d, "data/ctrl.txt")
	if it.Section() == SectionBinary {
		t.Errorf("data/ctrl.txt (no NUL): section is SectionBinary, want text section")
	}
	if f, ok := it.BinaryFacts(0); ok {
		t.Errorf("data/ctrl.txt (no NUL): unexpected BinaryFacts %q", f)
	}
	if !slices.ContainsFunc(it.Reasons, func(rs Reason) bool { return rs.Plain() == "hidden or unusual characters" }) {
		t.Errorf("data/ctrl.txt: missing R14 hidden or unusual characters reason: %v", it.Reasons)
	}
	short := Text(it.LinesShortBinary())
	if strings.Contains(short, "+binary, ") {
		t.Errorf("data/ctrl.txt: text file collapsed to binary line in LinesShortBinary:\n%.400s", short)
	}
	if !strings.Contains(short, `\u{1}`) {
		t.Errorf("data/ctrl.txt: control bytes not shown escaped in LinesShortBinary:\n%.400s", short)
	}
}

func TestBinaryGitRuleNulNearWindowShortBinaryOneLine(t *testing.T) {
	r := r1NewRepo(t)
	base := r.commit(map[string]string{
		"main.go": "package main\n\nfunc main() {}\n",
	})
	// NUL at raw byte 7999: binary under git's 8000-byte rule.
	nulAt7999 := strings.Repeat("x", 7999) + "\x00tail\n"
	head := r.commit(map[string]string{
		"main.go":      "package main\n\nfunc main() { println() }\n",
		"data/nul.bin": nulAt7999,
	})
	d := r.doc(base, head)
	it := byPath(t, d, "data/nul.bin")
	if it.Section() != SectionBinary {
		t.Fatalf("data/nul.bin: section is %v, want SectionBinary", it.Section())
	}
	if _, ok := it.BinaryFacts(0); !ok {
		t.Fatalf("data/nul.bin: missing BinaryFacts")
	}
	short := Text(it.LinesShortBinary())
	if !strings.Contains(short, "+binary, ") {
		t.Errorf("data/nul.bin: SectionBinary item did not collapse to one binary line in LinesShortBinary:\n%.400s", short)
	}
}
