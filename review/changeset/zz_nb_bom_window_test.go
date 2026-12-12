package changeset

import (
	"context"
	"strings"
	"testing"
)

// The base rule is "NUL in the first 8000 bytes (the change set's and git's
// rule)". git and the change set's own isBinary look at the first 8000 raw
// bytes; IsNonTextBase trims a UTF-8 BOM first, so its window is bytes
// 3..8003 of the file. A UTF-8 file with a BOM and a stray NUL at raw byte
// 8000..8002 is text to git and to contentOf (both sides), yet its base is
// made binary: its line diff is lost behind R81a's row, where editor diffed
// it as text. The same shift moves the 30% control-byte rule for a short
// BOM file.
func TestZZNBBOMShiftsTheBinaryWindow(t *testing.T) {
	bom := "\xef\xbb\xbf"
	body := strings.Repeat("x", 7997-len("line\n")) // raw bytes [3, 8000): text
	cases := []struct {
		name     string
		old, now string
	}{
		{"nul_at_raw_8000", bom + "line\n" + body + "\x00\x00tail\n", bom + "line changed\n" + body + "\x00\x00tail\n"},
		{"short_bom_ctl", bom + "\x01\n", bom + "\x01\nmore text here\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if i := strings.IndexByte(tc.old, 0); i >= 0 && i < 8000 {
				t.Fatalf("premise: first NUL at raw byte %d, want >= 8000", i)
			}
			if isBinary([]byte(tc.old)) || isBinary([]byte(tc.now)) {
				t.Fatalf("premise: the change set's own rule (isBinary on raw bytes) calls a side binary")
			}
			f := &FileChange{Status: Modified, OldPath: "a.txt", NewPath: "a.txt",
				Old: Entry{Mode: ModeFile, Data: []byte(tc.old)}, New: Entry{Mode: ModeFile, Data: []byte(tc.now)}}
			if err := fillChanges(context.Background(), f, 20<<20, 0); err != nil {
				t.Fatal(err)
			}
			for _, c := range f.Changes {
				if c.Kind == KindReplace && c.Content == Binary {
					t.Errorf("text on both sides by git's and contentOf's rule, made one whole-content binary change (BOM-trimmed window): %+v", c.Kind)
				}
			}
		})
	}
}
