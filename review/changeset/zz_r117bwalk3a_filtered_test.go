package changeset_test

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// R117 B 3a review (fresh reviewer, Opus 5.5). The table's filter row has
// two halves: a file git calls clean has no row (3a's named changes), and
// a changed one is a row whose change is git's cleaned side against the
// blob. 3a tests only the first half. Here a CRLF checkout under
// core.autocrlf with one line edited: one modified row, and its change is
// that one line, not the line ends of every line.
func TestZZR117bWalk3aAutoCRLFEditedIsTheEditOnly(t *testing.T) {
	f := newWalkFix(t)
	f.git("config", "core.autocrlf", "true")
	f.write("a.txt", "one\ntwo\nthree\n")
	f.commit()
	f.write("a.txt", "one\r\nTWO\r\nthree\r\n")
	cs := f.load()
	wantRows(t, cs, "modified a.txt")
	var old, new []string
	for _, c := range cs.Files[0].Changes {
		if c.Kind != changeset.KindHunk {
			t.Errorf("a.txt has a %v change (%q): want only the edited line", c.Kind, c.Detail)
			continue
		}
		for _, h := range c.Hunks {
			old, new = append(old, string(h.Old)), append(new, string(h.New))
		}
	}
	if got := strings.Join(old, "|") + " -> " + strings.Join(new, "|"); got != "two\n -> TWO\n" {
		t.Errorf("a.txt changes %q, want the cleaned side's one line \"two\\n -> TWO\\n\"", got)
	}
}
