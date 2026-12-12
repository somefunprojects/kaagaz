package ui

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestZZLoneCRR2BlameBelowLoneCRBeforeCRLF: git blame counts lines by '\n'
// only (a "\r\r\n" line is one line in git blame, matching rope.Rope), while
// chgDiffSnap diffs LoneCRLines (where "\r\r\n" is two lines) and places
// spans at shifted buffer lines.
//
// Below "\r\r\n", this regresses editor:
//   - an edited line is attributed to its old commit instead of "Uncommitted";
//   - an untouched line below it is falsely marked "Uncommitted";
//   - an edited last line is attributed to its old commit instead of "Uncommitted";
//   - after a deletion, the surviving line below gets the deleted line's commit.
func TestZZLoneCRR2BlameBelowLoneCRBeforeCRLF(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	makeBlame := func(summaries ...string) *gitlist.Blame {
		commits := make([]gitlist.BlameCommit, len(summaries)+1)
		lines := make([]uint32, len(summaries))
		for i, sum := range summaries {
			commits[i+1] = gitlist.BlameCommit{
				Author:     "Dev",
				AuthorTime: now.Add(-time.Hour).Unix(),
				Summary:    sum,
			}
			lines[i] = uint32(i + 1)
		}
		return &gitlist.Blame{Commits: commits, Lines: lines}
	}
	openSnap := func(t *testing.T, s string) *buffer.Snapshot {
		t.Helper()
		b, err := buffer.Open(bytes.NewReader([]byte(s)), buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		return b.Snapshot()
	}

	t.Run("edit_middle_line_below_r_rn", func(t *testing.T) {
		headRaw := "a\r\r\nb\nc\nd\n"
		nowRaw := "a\r\r\nB\nc\nd\n"
		bl := makeBlame("commit-A", "commit-B", "commit-C", "commit-D")
		base, none := chgText([]byte(headRaw))
		if none {
			t.Fatal("premise: head is text")
		}
		snap := openSnap(t, nowRaw)
		spans, baseLines, ok := chgDiffSnap(context.Background(), base, snap)
		if !ok {
			t.Fatal("premise: diff ok")
		}
		text := snap.Text()
		// Line 1 ("B\n") was edited: must be "Uncommitted".
		if got := formatLineBlame(bl, text, spans, baseLines, 1, now); got != "Uncommitted" {
			t.Errorf("edited line 1 (\"B\\n\") blame = %q, want \"Uncommitted\"", got)
		}
		// Line 2 ("c\n") is untouched: must show commit-C, not "Uncommitted".
		if got := formatLineBlame(bl, text, spans, baseLines, 2, now); !strings.Contains(got, "commit-C") {
			t.Errorf("untouched line 2 (\"c\\n\") blame = %q, want commit-C", got)
		}
	})

	t.Run("edit_last_line_below_r_rn", func(t *testing.T) {
		headRaw := "a\r\r\nb\nc\n"
		nowRaw := "a\r\r\nb\nC\n"
		bl := makeBlame("commit-A", "commit-B", "commit-C")
		base, none := chgText([]byte(headRaw))
		if none {
			t.Fatal("premise: head is text")
		}
		snap := openSnap(t, nowRaw)
		spans, baseLines, ok := chgDiffSnap(context.Background(), base, snap)
		if !ok {
			t.Fatal("premise: diff ok")
		}
		text := snap.Text()
		// Line 2 ("C\n") was edited: must be "Uncommitted".
		if got := formatLineBlame(bl, text, spans, baseLines, 2, now); got != "Uncommitted" {
			t.Errorf("edited last line 2 (\"C\\n\") blame = %q, want \"Uncommitted\"", got)
		}
	})

	t.Run("delete_middle_line_below_r_rn", func(t *testing.T) {
		headRaw := "a\r\r\nb\nc\nd\n"
		nowRaw := "a\r\r\nc\nd\n"
		bl := makeBlame("commit-A", "commit-B", "commit-C", "commit-D")
		base, none := chgText([]byte(headRaw))
		if none {
			t.Fatal("premise: head is text")
		}
		snap := openSnap(t, nowRaw)
		spans, baseLines, ok := chgDiffSnap(context.Background(), base, snap)
		if !ok {
			t.Fatal("premise: diff ok")
		}
		text := snap.Text()
		// Line 1 ("c\n") survived deletion of "b\n": must show commit-C, not deleted commit-B.
		if got := formatLineBlame(bl, text, spans, baseLines, 1, now); !strings.Contains(got, "commit-C") {
			t.Errorf("surviving line 1 (\"c\\n\") blame = %q, want commit-C", got)
		}
	})
}
