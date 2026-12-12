package reviewdoc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Cross-family round-5 review of R117 nested fallback (2a4e1a6b2).
// Promise: "not examined" means not done; it is never hidden on any surface
// that shows done-ness, and nothing may show a review or section as done,
// complete, all reviewed, or full while NotExamined > 0.

// TestZZXfamR5ReviewTextSectionHeaderNotDoneWithNotExamined (BIG):
// RowLines and RowLinesShortBinary (used by docview.Flat, Workspace.ReviewText,
// and `kgz review text`) format *SectionHeader with r.Reviewed and r.Items
// alone, ignoring r.NotExamined: a section whose only countable item is
// reviewed alongside an untracked nested repo prints "== Code: 1 of 1 items
// reviewed (2 atoms) ==", and a section holding only a nested repo prints
// "== Tests: 0 of 0 items reviewed (1 atoms) ==".
func TestZZXfamR5ReviewTextSectionHeaderNotDoneWithNotExamined(t *testing.T) {
	t.Run("mixed_section", func(t *testing.T) {
		dir := t.TempDir()
		xfamR3InitRepo(t, dir, map[string]string{"f1.txt": "one\n"})
		base := strings.TrimSpace(zzHidGit(t, dir, "rev-parse", "HEAD"))

		zzHidWrite(t, dir, "f1.txt", "two\n")
		sub := filepath.Join(dir, "sub")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		zzHidGit(t, sub, "init", "-q")
		zzHidWrite(t, sub, "s.txt", "s\n")

		d0 := xfamR3LoadDoc(t, dir, base)
		sess, err := Open(NewMemStore(), d0.Ledger, Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range sess.Doc().Items {
			if it.Unmarkable == "" {
				if err := sess.Mark(it.Content); err != nil {
					t.Fatalf("mark %s: %v", it.Header.Title, err)
				}
			}
		}
		d := sess.Doc()
		p := d.Progress()
		if p.NotExamined != 1 || p.Reviewed != 1 || p.Total != 1 || p.Done() {
			t.Fatalf("premise: expected Reviewed=1 Total=1 NotExamined=1 Done=false, got %+v Done=%v", p, p.Done())
		}

		var head *SectionHeader
		for _, r := range d.Rows {
			if sh, ok := r.(*SectionHeader); ok && sh.Section == SectionCode {
				head = sh
				break
			}
		}
		if head == nil {
			t.Fatal("premise: Code SectionHeader not found")
		}
		for _, tc := range []struct {
			name string
			fn   func(Row) []Line
		}{
			{"RowLines", RowLines},
			{"RowLinesShortBinary", RowLinesShortBinary},
		} {
			lines := tc.fn(head)
			if len(lines) == 0 {
				t.Fatalf("%s returned no lines for SectionHeader", tc.name)
			}
			got := lines[0].Text
			if strings.Contains(got, "1 of 1") && !strings.Contains(got, "not examined") {
				t.Errorf("%s(Code SectionHeader) = %q, showing 1 of 1 reviewed (all reviewed) while Code holds 1 not-examined nested repo", tc.name, got)
			}
		}
	})

	t.Run("not_examined_only_section", func(t *testing.T) {
		dir := t.TempDir()
		xfamR3InitRepo(t, dir, map[string]string{"f1.txt": "one\n"})
		base := strings.TrimSpace(zzHidGit(t, dir, "rev-parse", "HEAD"))

		zzHidWrite(t, dir, "f1.txt", "two\n")
		nested := filepath.Join(dir, "tests", "nested")
		if err := os.MkdirAll(nested, 0o755); err != nil {
			t.Fatal(err)
		}
		zzHidGit(t, nested, "init", "-q")
		zzHidWrite(t, nested, "n.txt", "n\n")

		d := xfamR3LoadDoc(t, dir, base)
		p := d.Progress()
		if p.NotExamined != 1 || p.Done() {
			t.Fatalf("premise: expected NotExamined=1 Done=false, got %+v Done=%v", p, p.Done())
		}

		var head *SectionHeader
		for _, r := range d.Rows {
			if sh, ok := r.(*SectionHeader); ok && sh.Section == SectionTests {
				head = sh
				break
			}
		}
		if head == nil {
			t.Fatal("premise: Tests SectionHeader not found")
		}
		for _, tc := range []struct {
			name string
			fn   func(Row) []Line
		}{
			{"RowLines", RowLines},
			{"RowLinesShortBinary", RowLinesShortBinary},
		} {
			lines := tc.fn(head)
			if len(lines) == 0 {
				t.Fatalf("%s returned no lines for SectionHeader", tc.name)
			}
			got := lines[0].Text
			if strings.Contains(got, "0 of 0") && !strings.Contains(got, "not examined") {
				t.Errorf("%s(Tests SectionHeader) = %q, showing 0 of 0 reviewed with no mention of not examined while Tests holds 1 not-examined nested repo", tc.name, got)
			}
		}
	})
}
