package comments

// R84: what the open Book knew was lost is saved as lost, so a Book opened
// on the saved text never finds it again.

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestG84CheckpointKeepsLost(t *testing.T) {
	base := "one\ntwo\n\nfour\n"
	at := strings.Index(base, "\n\n") + 1
	for name, c := range map[string]struct {
		line       bool
		start, end int
		a, b       int
		text       string
	}{
		"empty line typed on":     {true, at, at, at, at, "x"},
		"empty line joined":       {true, at, at, at - 1, at, ""},
		"empty line deleted":      {true, at, at, at, at + 1, ""},
		"range emptied in pieces": {false, 0, 3, 0, 2, ""},
	} {
		t.Run(name, func(t *testing.T) {
			b, buf := g84Book(t), newBuf(base)
			if _, err := b.Attach("a", buf); err != nil {
				t.Fatal(err)
			}
			s := sel(buf, c.start, c.end)
			s.Line = c.line
			must(b.Add("a", s, "words", Human))(t)
			edit(t, buf, c.a, c.b, c.text)
			if name == "range emptied in pieces" {
				edit(t, buf, 0, 1, "")
			}
			if v := b.List("")[0]; v.Status != Orphaned {
				t.Fatalf("premise: %s", v.Status)
			}
			if err := b.Checkpoint("a", nil); err != nil {
				t.Fatal(err)
			}
			now := str(buf)
			if err := b.Detach("a"); err != nil {
				t.Fatal(err)
			}
			if v := b.List("")[0]; v.Status != Orphaned {
				t.Errorf("closed: %s on %v", v.Status, v.Now)
			}
			if _, err := b.Attach("a", newBuf(now)); err != nil {
				t.Fatal(err)
			}
			if v := b.List("")[0]; v.Status != Orphaned {
				t.Errorf("opened again: %s on %v", v.Status, v.Now)
			}
		})
	}
}

// A journal of before has no "line" field: its points stay points.
func TestG84OldJournalHasNoLine(t *testing.T) {
	j := &MemJournal{}
	b := must(OpenBook(j, testOptions()))(t)
	buf := newBuf("one\n\nthree\n")
	if _, err := b.Attach("a", buf); err != nil {
		t.Fatal(err)
	}
	must(b.Add("a", sel(buf, 4, 4), "words", Human))(t)
	recs, _, err := j.Load()
	if err != nil || strings.Contains(string(recs[0]), `"line"`) {
		t.Fatalf("premise: %s %v", recs[0], err)
	}
	var r map[string]any
	if json.Unmarshal(recs[0], &r) != nil {
		t.Fatal("not JSON")
	}
	again := must(OpenBook(j, testOptions()))(t)
	if _, err := again.Attach("a", newBuf("one\n\nthree\n")); err != nil {
		t.Fatal(err)
	}
	if v := again.List("")[0]; v.Status != Current || v.Anchor.Line {
		t.Errorf("%+v", v)
	}
}
