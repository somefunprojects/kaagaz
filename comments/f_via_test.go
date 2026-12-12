package comments

// Job F: Comment.Via, the program a draft came through, written once and
// kept in the journal; older journals load with it empty.

import (
	"bytes"
	"strings"
	"testing"
)

func TestFViaKeptAcrossEditCompactReplay(t *testing.T) {
	b, j, _ := open1(t, src)
	buf := newBuf(src)
	must(b.Attach("main.go", buf))(t)
	v := must(b.AddVia("main.go", sel(buf, 0, 7), "from a script", "dt"))(t)
	if v.Via != "dt" || v.Author != Human || v.State != Open {
		t.Fatalf("added %+v", v.Comment)
	}
	mine := must(b.Add("main.go", sel(buf, 8, 12), "mine", Human))(t)
	ok(t, b.EditBody(v.ID, "edited"))
	checkReplay(t, b)
	ok(t, b.Compact())
	checkReplay(t, b)
	b2 := must(OpenBook(copyJournal(t, j), testOptions()))(t)
	if got, _ := b2.Get(v.ID); got.Via != "dt" || got.Body != "edited" || got.Author != Human {
		t.Fatalf("after a restart: %+v", got.Comment)
	}
	if got, _ := b2.Get(mine.ID); got.Via != "" {
		t.Fatalf("the person's own comment has via %q", got.Via)
	}
	must(b2.Attach("main.go", newBuf(src)))(t)
	bt := must(b2.Seal(SealOptions{}))(t)
	if len(bt.Items) != 2 || bt.Items[0].Author != Human || bt.Items[0].Body != "edited" {
		t.Fatalf("sealed %+v", bt.Items)
	}
	ok(t, b2.Resolve(v.ID))
}

func TestFViaRefusedOutOfBounds(t *testing.T) {
	b, _, _ := open1(t, src)
	buf := newBuf(src)
	must(b.Attach("main.go", buf))(t)
	for _, via := range []string{"", strings.Repeat("x", MaxVia+1)} {
		if _, err := b.AddVia("main.go", sel(buf, 0, 7), "x", via); err == nil {
			t.Errorf("via %d bytes accepted", len(via))
		}
	}
	if n := len(b.List("main.go")); n != 0 {
		t.Fatalf("%d comments added", n)
	}
}

// An older journal (no "via" anywhere) loads, its comments the person's; a
// record with an over-long via is not taken in.
func TestFViaOldAndForgedJournals(t *testing.T) {
	b, j, _ := open1(t, src)
	buf := newBuf(src)
	must(b.Attach("main.go", buf))(t)
	must(b.Add("main.go", sel(buf, 0, 7), "old", Human))(t)
	recs, _, err := j.Load()
	ok(t, err)
	for _, r := range recs {
		if bytes.Contains(r, []byte(`"via"`)) {
			t.Fatalf("a comment without via writes it: %s", r)
		}
	}
	old := must(OpenBook(copyJournal(t, j), testOptions()))(t)
	if l := old.List("main.go"); len(l) != 1 || l[0].Via != "" || l[0].Author != Human {
		t.Fatalf("old journal: %+v", l)
	}

	b, j, _ = open1(t, src)
	buf = newBuf(src)
	must(b.Attach("main.go", buf))(t)
	must(b.AddVia("main.go", sel(buf, 0, 7), "x", "dt"))(t)
	recs, _, err = j.Load()
	ok(t, err)
	forged := &MemJournal{}
	for _, r := range recs {
		forged.recs = append(forged.recs, bytes.Replace(r, []byte(`"via":"dt"`), []byte(`"via":"`+strings.Repeat("y", MaxVia+1)+`"`), 1))
	}
	if fb, err := OpenBook(forged, testOptions()); err == nil {
		for _, v := range fb.List("main.go") {
			if len(v.Via) > MaxVia {
				t.Fatalf("over-long via loaded: %d bytes", len(v.Via))
			}
		}
	}
}
