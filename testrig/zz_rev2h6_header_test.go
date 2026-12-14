package testrig

import (
	"os"
	"strings"
	"testing"
	"time"
)

// Reviewer 2 (h6), goldens mb-enter/entered and comment-button/drag: the
// ruling lets a changed frame show the note and the room it needs,
// nothing else. In both, the file header's counters ("Ln 12, Col 3" and
// "agent: idle"; "agent: idle") became "+1", and the note is not in the
// header (it is in the key strip): the header gave up counters for a note
// it does not paint. SMALL (the layout is older than h6; the rig never
// painted a note before): the header should either show the note or keep
// what it showed.
func TestZZRev2H6HeaderKeepsCountersForAnUnshownNote(t *testing.T) {
	for _, c := range []struct {
		file, frame, note string
		keep              []string
	}{
		{"mb-enter.txt", "frame-is entered", "d.go in its tab", []string{"Ln 12", "agent"}},
		{"comment-button.txt", "frame-is drag", "comment removed", []string{"agent"}},
	} {
		t.Run(c.file, func(t *testing.T) {
			b, err := os.ReadFile("../testdata/scenarios/" + c.file)
			if err != nil {
				t.Fatal(err)
			}
			head, files, ok := strings.Cut(string(b), "\n-- ")
			if !ok {
				t.Fatal("no files")
			}
			head, _, ok = strings.Cut(head, c.frame)
			if !ok {
				t.Fatalf("no %q", c.frame)
			}
			var lines []string
			for _, l := range strings.Split(head, "\n") {
				if !strings.HasPrefix(l, "frame-is") {
					lines = append(lines, l)
				}
			}
			sc, err := ParseText("rev2h6-"+c.file, strings.Join(lines, "\n")+"\n-- "+files)
			if err != nil {
				t.Fatal(err)
			}
			r := &run{t: t, sc: sc, o: Options{WaitFor: 5 * time.Second}, dir: t.TempDir(), cols: 100, rows: 30, clock: time.Now(), gate: newReadGate()}
			defer r.close()
			for _, l := range sc.Lines {
				if err := r.do(l); err != nil {
					t.Fatalf("line %d: %v", l.N, err)
				}
			}
			g := r.sf.Grid()
			row := g.RowText(0) // the header's row: 0 since the header is 32 px (2026-12-13), positions only
			kept := true
			for _, k := range c.keep {
				kept = kept && strings.Contains(row, k)
			}
			if !strings.Contains(row, c.note) && !kept {
				t.Fatalf("the header dropped %q for a note it does not show:\n%q\n(key strip: %q)", c.keep, row, g.RowText(g.Rows-1))
			}
		})
	}
}
