package comments

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

func testOptions() Options {
	n := 0
	t0 := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	return Options{
		Now:   func() time.Time { t0 = t0.Add(time.Second); return t0 },
		NewID: func(prefix string) string { n++; return fmt.Sprintf("%s%02d", prefix, n) },
	}
}

func newBuf(text string) *buffer.Buffer {
	return buffer.New(rope.FromString(text), buffer.Options{})
}

// edit replaces [start, end) of buf with text and returns the replacements
// actually applied, in the coordinates of the text before.
func edit(t testing.TB, buf *buffer.Buffer, start, end int, text string) []change.Replace {
	t.Helper()
	snap := buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: start, End: end, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	res, err := buf.Apply(buffer.Tx{Actor: 1, Base: snap.Rev(), Changes: cs})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) > 0 {
		t.Fatalf("conflicts: %v", res.Conflicts)
	}
	return res.Applied.Edits()
}

func str(buf *buffer.Buffer) string { return buf.Snapshot().Text().String() }

func sel(buf *buffer.Buffer, start, end int) Selection {
	return Selection{Rev: uint64(buf.Snapshot().Rev()), Start: start, End: end}
}

func must[T any](v T, err error) func(testing.TB) T {
	return func(t testing.TB) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func ok(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// dump is everything a Book stores, for comparing a Book with a replay.
//
// It goes through JSON, which would hide a string that is not valid UTF-8
// (Marshal replaces the bad bytes), so it first insists that there is none:
// a Book holding one is already wrong, whatever a replay says.
func dump(b *Book) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.comments {
		if !stringsValid(reflect.ValueOf(c)) {
			panic(fmt.Sprintf("comment %s holds a string that is not valid UTF-8: %+q", c.ID, fmt.Sprint(*c)))
		}
	}
	for _, bt := range b.batches {
		if !stringsValid(reflect.ValueOf(bt)) {
			panic(fmt.Sprintf("batch %s holds a string that is not valid UTF-8: %+q", bt.ID, fmt.Sprint(*bt)))
		}
	}
	var cs []*Comment
	for _, id := range b.order {
		cs = append(cs, b.comments[id])
	}
	var bs []*Batch
	for _, id := range b.border {
		bs = append(bs, b.batches[id])
	}
	out, err := json.MarshalIndent(struct {
		C []*Comment
		B []*Batch
	}{cs, bs}, "", " ")
	if err != nil {
		panic(err)
	}
	return string(out)
}

// copyJournal returns a MemJournal holding j's records.
func copyJournal(t testing.TB, j Journal) *MemJournal {
	t.Helper()
	recs, _, err := j.Load()
	ok(t, err)
	m := &MemJournal{}
	ok(t, m.Rewrite(recs))
	return m
}

// checkReplay fails if a replay of b's journal differs from b.
func checkReplay(t testing.TB, b *Book) {
	t.Helper()
	r := must(OpenBook(copyJournal(t, b.j), testOptions()))(t)
	if got, want := dump(r), dump(b); got != want {
		t.Fatalf("replay differs from the live book\nreplay:\n%s\nlive:\n%s", got, want)
	}
	if rep := r.Report(); len(rep.Skipped) > 0 {
		t.Fatalf("replay skipped records: %+v", rep.Skipped)
	}
}
