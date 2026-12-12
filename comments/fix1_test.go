package comments

// Tests added in the fix round after review 1. Each guards a class of
// defect, not the one case the reviewer showed.

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// --- finding 1: a comment is made against the revision the human saw ---

func TestAddIsAsIfMadeAtTheRevisionSeen(t *testing.T) {
	const text = "alpha\nbeta\ngamma\n"
	tests := []struct {
		name       string
		es, ee     int
		with       string
		status     AnchorStatus
		wantText   string
		wantLines  Lines // as commented: always those of the revision seen
		wantStatus AnchorStatus
	}{
		{"nothing happened", 0, 0, "", Current, "beta", Lines{2, 2}, Current},
		{"lines added above", 0, 0, "x\ny\n", Moved, "beta", Lines{2, 2}, Moved},
		{"edited inside", 7, 9, "ET", Changed, "bETa", Lines{2, 2}, Changed},
		{"deleted", 6, 10, "", Orphaned, "", Lines{2, 2}, Orphaned},
		{"replaced", 6, 10, "BETA!", Orphaned, "", Lines{2, 2}, Orphaned},
		{"deleted with its surroundings", 3, 12, "", Orphaned, "", Lines{2, 2}, Orphaned},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := must(OpenBook(&MemJournal{}, testOptions()))(t)
			buf := newBuf(text)
			must(b.Attach("a.go", buf))(t)
			seen := sel(buf, 6, 10)
			if tc.es != tc.ee || tc.with != "" {
				edit(t, buf, tc.es, tc.ee, tc.with)
			}
			edit(t, buf, len(str(buf)), len(str(buf)), "tail\n") // and something unrelated
			v := must(b.Add("a.go", seen, "why beta?", Human))(t)
			if v.Anchor.Quote != "beta" || v.Anchor.Lines != tc.wantLines || v.Anchor.Prefix != "alpha\n" || v.Anchor.Suffix != "\ngamma\n" {
				t.Fatalf("anchor is not of the text the human saw: %+v", v.Anchor)
			}
			if v.Status != tc.status {
				t.Fatalf("status %s (%s), want %s", v.Status, v.Reason, tc.status)
			}
			if tc.status == Orphaned {
				if v.Reason != ReasonTextDeleted || buf.Snapshot().Markers().Len() != 0 {
					t.Fatalf("orphan: reason %s, %d markers", v.Reason, buf.Snapshot().Markers().Len())
				}
				// It stays orphaned after a save and a restart.
				ok(t, b.Checkpoint("a.go", nil))
				b2 := must(OpenBook(copyJournal(t, b.j), testOptions()))(t)
				must(b2.Attach("a.go", newBuf(str(buf))))(t)
				if got, _ := b2.Get(v.ID); got.Status != Orphaned || got.Anchor.Quote != "beta" {
					t.Fatalf("after restart: %s %q", got.Status, got.Anchor.Quote)
				}
			} else if got := str(buf)[v.Start:v.End]; got != tc.wantText {
				t.Fatalf("range holds %q, want %q", got, tc.wantText)
			}
			checkReplay(t, b)
		})
	}
}

func TestAddChecksTheQuoteTheCallerShowed(t *testing.T) {
	b := must(OpenBook(&MemJournal{}, testOptions()))(t)
	buf := newBuf("alpha\nbeta\n")
	must(b.Attach("a.go", buf))(t)
	s := sel(buf, 6, 10)
	s.Quote = "beat"
	if _, err := b.Add("a.go", s, "x", Human); !errors.Is(err, ErrQuote) {
		t.Fatalf("wrong quote: %v", err)
	}
	s.Quote = "beta"
	edit(t, buf, 0, 0, "zzz")
	if v := must(b.Add("a.go", s, "x", Human))(t); v.Status != Current || v.Start != 9 {
		t.Fatalf("right quote: %+v", v)
	}
	for _, bad := range []Selection{{Rev: 99, Start: 0, End: 1}, {Rev: 0, Start: 5, End: 2}, {Rev: 0, Start: 0, End: 99}, {Rev: 0, Start: -1, End: 2}} {
		if _, err := b.Add("a.go", bad, "x", Human); !errors.Is(err, ErrRange) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	// Reattach to text that is gone is refused, and changes nothing.
	v := must(b.Add("a.go", sel(buf, 0, 3), "x", Human))(t)
	gone := sel(buf, 9, 13)
	edit(t, buf, 9, 13, "")
	before := dump(b)
	if _, err := b.Reattach(v.ID, gone); !errors.Is(err, ErrRange) {
		t.Fatalf("reattach to deleted text: %v", err)
	}
	if dump(b) != before {
		t.Fatal("refused Reattach changed the book")
	}
}

// TestModelAddAtOldRevision: for random edits made after the human looked, a
// comment added now equals a comment added then and carried by its marker.
func TestModelAddAtOldRevision(t *testing.T) {
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 9))
		text := randText(r, 80)
		then, late := must(OpenBook(&MemJournal{}, testOptions()))(t), must(OpenBook(&MemJournal{}, testOptions()))(t)
		buf := newBuf(text)
		must(then.Attach("f", buf))(t)
		must(late.Attach("f", buf))(t)
		a, e := randRange(r, text, 15)
		seen := sel(buf, a, e)
		first := must(then.Add("f", seen, "c", Human))(t)
		for range 1 + r.IntN(6) {
			cur := str(buf)
			es, ee := randRange(r, cur, 8)
			if v, _ := then.Get(first.ID); r.IntN(3) == 0 && v.Status != Orphaned {
				es, ee = v.Start, v.End
			}
			edit(t, buf, es, ee, randText(r, r.IntN(4)))
		}
		want, _ := then.Get(first.ID)
		got := must(late.Add("f", seen, "c", Human))(t)
		if !reflect.DeepEqual(got.Anchor, want.Anchor) || got.Status != want.Status || got.Reason != want.Reason ||
			got.Start != want.Start || got.End != want.End {
			t.Fatalf("seed %d: added late: %s %s [%d,%d) %+v\nadded then: %s %s [%d,%d) %+v", seed,
				got.Status, got.Reason, got.Start, got.End, got.Anchor, want.Status, want.Reason, want.Start, want.End, want.Anchor)
		}
	}
}

// --- finding 4: one rule for every string that enters the journal ---

// hostile strings: not UTF-8, control bytes, things JSON escapes specially.
var hostile = []string{"caf\xe9", "\xff\xfe", "a\x00b", " line ", "\xed\xa0\x80", "<&>\"'\\", "\x1b[31m", "ok", "tab\tnl\ncr\r", "\xf0\x9f"}

// everyStringEntry calls every method of the Book that takes a string from
// outside, with s in every such argument. Each call must either refuse or
// leave a Book that equals its replay and holds only valid UTF-8.
func everyStringEntry(t testing.TB, s string) {
	t.Helper()
	b := must(OpenBook(&MemJournal{}, testOptions()))(t)
	buf := newBuf("alpha\nbeta\ngamma\n")
	must(b.Attach("a.go", buf))(t)
	v1 := must(b.Add("a.go", sel(buf, 0, 5), "one", Human))(t)
	v2 := must(b.Add("a.go", sel(buf, 6, 10), "two", Human))(t)
	bt := must(b.Seal(SealOptions{}))(t)
	ok(t, b.SetDelivery(bt.ID, DeliveryUpdate{State: Held}))
	calls := map[string]func() error{
		"Add body":   func() error { _, err := b.Add("a.go", sel(buf, 11, 16), s, Human); return err },
		"Add path":   func() error { _, err := b.Add(s, sel(buf, 11, 16), "x", Human); return err },
		"Add author": func() error { _, err := b.Add("a.go", sel(buf, 11, 16), "x", Author(s)); return err },
		"Add quote": func() error {
			_, err := b.Add("a.go", Selection{Start: 11, End: 16, Quote: s, Rev: uint64(buf.Snapshot().Rev())}, "x", Human)
			return err
		},
		"Attach path":     func() error { _, err := b.Attach(s, newBuf("x")); return err },
		"EditBody":        func() error { ok(t, b.Reopen(v2.ID)); return b.EditBody(v2.ID, s) },
		"FollowUp":        func() error { return b.FollowUp(v1.ID, s) },
		"Rename to":       func() error { return b.Rename("a.go", s) },
		"Rename from":     func() error { return b.Rename(s, "b.go") },
		"Seal note":       func() error { ok(t, b.Reopen(v1.ID)); _, err := b.Seal(SealOptions{Note: s}); return err },
		"Seal diff":       func() error { ok(t, b.Reopen(v1.ID)); _, err := b.Seal(SealOptions{EditDiff: s}); return err },
		"Delivery target": func() error { return b.SetDelivery(bt.ID, DeliveryUpdate{State: Held, Target: s}) },
		"Delivery detail": func() error { return b.SetDelivery(bt.ID, DeliveryUpdate{State: Held, Detail: s}) },
		"Delivery state":  func() error { return b.SetDelivery(bt.ID, DeliveryUpdate{State: DeliveryState(s)}) },
		"Outcome note": func() error {
			ok(t, b.SetDelivery(bt.ID, DeliveryUpdate{State: Sending}))
			ok(t, b.SetDelivery(bt.ID, DeliveryUpdate{State: Uncertain}))
			return b.ReportOutcome(bt.ID, v1.ID, Replied, s)
		},
		"Outcome value": func() error { return b.ReportOutcome(bt.ID, v2.ID, Outcome(s), "") },
		"Settle evidence": func() error {
			b.SetDelivery(bt.ID, DeliveryUpdate{State: Sending})
			b.SetDelivery(bt.ID, DeliveryUpdate{State: Uncertain})
			return b.SettleDelivery(bt.ID, Delivered, s)
		},
		"ids": func() error {
			b.Resolve(ID(s))
			b.Delete(ID(s))
			b.RetryDelivery(BatchID(s))
			_, err := b.BatchNow(BatchID(s))
			return err
		},
	}
	names := make([]string, 0, len(calls))
	for name := range calls {
		names = append(names, name)
	}
	// A fixed order, so that a failure can be reproduced.
	for i := range names {
		for j := i + 1; j < len(names); j++ {
			if names[j] < names[i] {
				names[i], names[j] = names[j], names[i]
			}
		}
	}
	for _, name := range names {
		before := dump(b)
		err := calls[name]()
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("%s(%+q): %v", name, s, p)
				}
			}()
			if err != nil && dump(b) != before && !strings.HasPrefix(name, "EditBody") && !strings.HasPrefix(name, "Seal") && !strings.HasPrefix(name, "Outcome") && !strings.HasPrefix(name, "Settle") {
				t.Fatalf("%s(%+q) returned %v and changed the book", name, s, err)
			}
			r := must(OpenBook(copyJournal(t, b.j), testOptions()))(t)
			if got, want := dump(r), dump(b); got != want {
				t.Fatalf("%s(%+q): replay differs from memory\nreplay:\n%s\nlive:\n%s", name, s, got, want)
			}
			if rep := r.Report(); len(rep.Skipped) > 0 {
				t.Fatalf("%s(%+q): the book wrote a record it cannot replay: %+v", name, s, rep.Skipped)
			}
		}()
	}
	// What a caller is handed back is what is stored: valid UTF-8 too.
	for _, v := range b.List("") {
		if !stringsValid(reflect.ValueOf(v)) {
			t.Fatalf("a view holds invalid UTF-8 after %+q", s)
		}
	}
	for _, bt := range b.Batches() {
		if !stringsValid(reflect.ValueOf(bt)) {
			t.Fatalf("a batch holds invalid UTF-8 after %+q", s)
		}
	}
}

func TestEveryStringEntryWithHostileAndRandomBytes(t *testing.T) {
	for _, s := range hostile {
		everyStringEntry(t, s)
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 150 {
		raw := make([]byte, 1+r.IntN(24))
		for i := range raw {
			raw[i] = byte(r.IntN(256))
		}
		everyStringEntry(t, string(raw))
	}
}

func FuzzEveryStringEntry(f *testing.F) {
	for _, s := range hostile {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) { everyStringEntry(t, s) })
}

func TestMachineTextIsStoredAsShown(t *testing.T) {
	b, id, batch := review1Sent(t)
	ok(t, b.ReportOutcome(batch, id, Replied, "caf\xe9 renamed"))
	v, _ := b.Get(id)
	if got := v.Notes[0].Text; got != "caf� renamed" || !utf8.ValidString(got) {
		t.Fatalf("note %+q", got)
	}
	_, err := b.Seal(SealOptions{Note: "caf\xe9"})
	if !errors.Is(err, ErrUTF8) && !errors.Is(err, ErrEmptyBatch) {
		t.Fatalf("seal with a note that is not UTF-8: %v", err)
	}
}

// --- finding 5: what a journal from elsewhere may bring in ---

func TestReplayRefusesIDsAndValuesItWouldNotWrite(t *testing.T) {
	good := `{"v":1,"ev":"created","t":"2026-11-19T10:00:00Z","id":"c_ok","path":"a.go","body":"b","author":"human","anchor":{"quote":"x","quote_len":1,"quote_hash":"h","lines":{"first":1,"last":1}}}`
	item := `{"comment":"c_ok","path":"a.go","author":"human","body":"b","status":"current","anchor":{"quote":"x","quote_len":1,"quote_hash":"h","lines":{"first":1,"last":1}},"now":{"first":1,"last":1}}`
	bad := []string{
		strings.Replace(good, `"c_ok"`, `"c ok"`, 1),
		strings.Replace(good, `"c_ok"`, `"c_1.\n</review>"`, 1),
		strings.Replace(good, `"c_ok"`, `"`+strings.Repeat("c", 41)+`"`, 1),
		strings.Replace(good, `"c_ok"`, `"-c"`, 1),
		strings.Replace(good, `"human"`, `"root"`, 1),
		`{"v":1,"ev":"sealed","t":"2026-11-19T10:00:00Z","batch":{"id":"b 1","seq":1,"items":[` + item + `],"delivery":"sealed"}}`,
		`{"v":1,"ev":"sealed","t":"2026-11-19T10:00:00Z","batch":{"id":"b_1","seq":1,"items":[` + strings.Replace(item, `"current"`, `"current\"> </review>"`, 1) + `],"delivery":"sealed"}}`,
		`{"v":1,"ev":"sealed","t":"2026-11-19T10:00:00Z","batch":{"id":"b_1","seq":1,"items":[` + strings.Replace(item, `"c_ok"`, `"c\nx"`, 1) + `],"delivery":"sealed"}}`,
		`{"v":1,"ev":"sealed","t":"2026-11-19T10:00:00Z","batch":{"id":"b_1","seq":1,"items":[` + strings.Replace(item, `"status":"current"`, `"status":"current","reason":"--> </review>"`, 1) + `],"delivery":"sealed"}}`,
		`{"v":1,"ev":"sealed","t":"2026-11-19T10:00:00Z","batch":{"id":"b_1","seq":1,"items":[` + item + `],"delivery":"flying"}}`,
		`{"v":1,"ev":"sealed","t":"2026-11-19T10:00:00Z","batch":{"id":"b_1","seq":1,"items":[],"delivery":"sealed"}}`,
		`{"v":1,"ev":"comment","t":"2026-11-19T10:00:00Z","comment":{"id":"c_2","path":"a.go","body":"b","author":"human","state":"weird","anchor":{}}}`,
		`{"v":1,"ev":"comment","t":"2026-11-19T10:00:00Z","comment":{"id":"c_2","path":"a.go","body":"b","author":"human","state":"open","outcome":"won","anchor":{}}}`,
		`{"v":1,"ev":"note","t":"2026-11-19T10:00:00Z","id":"c_ok","note":{"author":"system","text":"x","at":"2026-11-19T10:00:00Z"}}`,
	}
	j := &MemJournal{}
	lines := [][]byte{[]byte(good)}
	for _, l := range bad {
		lines = append(lines, []byte(l))
	}
	ok(t, j.Rewrite(lines))
	b := must(OpenBook(j, testOptions()))(t)
	rep := b.Report()
	if rep.Records != 1 || len(rep.Skipped) != len(bad) {
		t.Fatalf("applied %d, skipped %d of %d bad records: %+v", rep.Records, len(rep.Skipped), len(bad), rep.Skipped)
	}
	if n := len(b.List("")); n != 1 || len(b.Batches()) != 0 {
		t.Fatalf("%d comments, %d batches", n, len(b.Batches()))
	}
}

func TestGeneratedIDsMustHaveTheForm(t *testing.T) {
	opts := testOptions()
	n := 0
	opts.NewID = func(p string) string {
		n++
		if n < 4 {
			return p + "bad id\n"
		}
		return fmt.Sprintf("%sok%d", p, n)
	}
	b := must(OpenBook(&MemJournal{}, opts))(t)
	buf := newBuf("alpha")
	must(b.Attach("a", buf))(t)
	if v := must(b.Add("a", sel(buf, 0, 1), "x", Human))(t); v.ID != "c_ok4" {
		t.Fatalf("id %q", v.ID)
	}
	opts.NewID = func(p string) string { return "always bad!" }
	b = must(OpenBook(&MemJournal{}, opts))(t)
	must(b.Attach("a", buf))(t)
	if _, err := b.Add("a", sel(buf, 0, 1), "x", Human); err == nil {
		t.Fatal("a generator of bad ids was accepted")
	}
	if n := buf.Snapshot().Markers().Len(); n != 1 {
		t.Fatalf("%d markers, want the first book's one", n)
	}
}

// --- finding 9: nothing handed out is shared with the Book ---

// scribble overwrites everything reachable from v through slices, maps and
// pointers.
func scribble(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			scribble(v.Elem())
		}
	case reflect.Struct:
		if v.Type() == timeType {
			return
		}
		for i := range v.NumField() {
			scribble(v.Field(i))
		}
	case reflect.Slice:
		for i := range v.Len() {
			scribble(v.Index(i))
		}
	case reflect.String:
		if v.CanSet() {
			v.SetString("scribbled")
		}
	case reflect.Int, reflect.Int64:
		if v.CanSet() {
			v.SetInt(-7)
		}
	case reflect.Bool:
		if v.CanSet() {
			v.SetBool(!v.Bool())
		}
	}
}

func TestNothingReturnedIsSharedWithTheBook(t *testing.T) {
	j := &MemJournal{}
	b := must(OpenBook(j, testOptions()))(t)
	buf := newBuf(src)
	must(b.Attach("main.go", buf))(t)
	v := must(b.Add("main.go", sel(buf, 0, 7), "x", Human))(t)
	v2 := must(b.Add("main.go", sel(buf, 8, 12), "y", Human))(t)
	ok(t, b.FollowUp(v.ID, "and one more thing"))
	edit(t, buf, 1, 3, "AC")
	ok(t, b.Checkpoint("main.go", nil)) // gives v a Saved.Cur
	opts := SealOptions{Note: "note", EditDiff: "diff"}
	bt := must(b.Seal(opts))(t)
	ok(t, b.SetDelivery(bt.ID, DeliveryUpdate{State: Held, Target: "s"}))
	ok(t, b.Reopen(v2.ID))
	before := dump(b)
	recs, _, _ := j.Load()

	got1, _ := b.Get(v.ID)
	got2, _ := b.Batch(bt.ID)
	got3, _ := b.BatchNow(bt.ID)
	rep := b.Report()
	cands, _ := b.Candidates(v2.ID)
	all := []any{&v, &bt, &got1, &got2, &got3, &rep, b.List(""), b.Draft(), b.Batches(), cands, recs}
	for _, x := range all {
		scribble(reflect.ValueOf(x))
	}
	for _, r := range recs {
		for i := range r {
			r[i] = 'x'
		}
	}
	if dump(b) != before {
		t.Fatal("writing to something the Book returned changed the Book")
	}
	checkReplay(t, b)
}

// --- finding 10: one directory, one sidecar ---

func TestCanonical(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "Work Space")
	ok(t, os.MkdirAll(filepath.Join(root, "sub"), 0o700))
	link := filepath.Join(tmp, "link")
	ok(t, os.Symlink(root, link))
	want := must(Canonical(root))(t)
	spellings := []string{link, root + string(filepath.Separator), filepath.Join(root, "sub", ".."), filepath.Join(link, ".")}
	// On a volume that ignores case the other case is the same directory.
	if _, err := os.Stat(filepath.Join(tmp, "WORK SPACE")); err == nil {
		spellings = append(spellings, filepath.Join(tmp, "WORK SPACE"), filepath.Join(strings.ToUpper(tmp), "work space"))
	}
	for _, s := range spellings {
		if got := must(Canonical(s))(t); got != want {
			t.Errorf("Canonical(%q) = %q, want %q", s, got, want)
		}
		p1, _ := PerUser{Dir: tmp}.Sidecar(root)
		p2, _ := PerUser{Dir: tmp}.Sidecar(s)
		if p1 != p2 {
			t.Errorf("sidecar for %q is %q, for the root %q", s, p2, p1)
		}
	}
	if got := must(Canonical(filepath.Join(tmp, "nope", "x")))(t); !strings.HasSuffix(got, filepath.Join("nope", "x")) {
		t.Errorf("missing path: %q", got)
	}
	if a, b := must(Canonical(root))(t), must(Canonical(filepath.Join(root, "sub")))(t); a == b {
		t.Error("different directories, same identity")
	}
}

// --- findings 2, 3, 7: what the Book keeps for delivery ---

func TestBatchIsBoundToItsFirstTarget(t *testing.T) {
	b, j, _ := three(t)
	bt := must(b.Seal(SealOptions{}))(t)
	ok(t, b.SetDelivery(bt.ID, DeliveryUpdate{State: Held, Target: "s1"}))
	if err := b.SetDelivery(bt.ID, DeliveryUpdate{State: Held, Target: "s2"}); !errors.Is(err, ErrBound) {
		t.Fatalf("second target: %v", err)
	}
	ok(t, b.SetDelivery(bt.ID, DeliveryUpdate{State: Sending, Target: "s1"}))
	if err := b.SetDelivery(bt.ID, DeliveryUpdate{State: Delivered, Target: "s2"}); !errors.Is(err, ErrBound) {
		t.Fatalf("second target later: %v", err)
	}
	// A journal that says otherwise does not rebind either.
	recs, _, _ := j.Load()
	recs = append(recs, []byte(`{"v":1,"ev":"delivery","t":"2026-11-19T10:00:00Z","batch_id":"`+string(bt.ID)+`","state":"sending","target":"s2"}`))
	j2 := &MemJournal{}
	ok(t, j2.Rewrite(recs))
	if got, _ := must(OpenBook(j2, testOptions()))(t).Batch(bt.ID); got.Target != "s1" {
		t.Fatalf("target after replay %q", got.Target)
	}
}

func TestOrderOfHandingOverIsKept(t *testing.T) {
	b, _, ids := three(t)
	ok(t, b.SetExcluded(ids[1], true))
	ok(t, b.SetExcluded(ids[2], true))
	b1 := must(b.Seal(SealOptions{}))(t)
	ok(t, b.SetExcluded(ids[1], false))
	b2 := must(b.Seal(SealOptions{}))(t)
	ok(t, b.SetExcluded(ids[2], false))
	b3 := must(b.Seal(SealOptions{}))(t)
	// Handed over in another order than sealed.
	for _, id := range []BatchID{b3.ID, b1.ID, b2.ID} {
		ok(t, b.SetDelivery(id, DeliveryUpdate{State: Held, Target: "s"}))
	}
	ok(t, b.SetDelivery(b3.ID, DeliveryUpdate{State: Held, Detail: "again"}))
	order := func(b *Book) string {
		var s []string
		for _, bt := range b.Batches() {
			s = append(s, fmt.Sprint(bt.Order))
		}
		return strings.Join(s, " ")
	}
	if got := order(b); got != "2 3 1" {
		t.Fatalf("order %s", got)
	}
	ok(t, b.Compact())
	checkReplay(t, b)
}

func TestSettleDelivery(t *testing.T) {
	for _, to := range []DeliveryState{Held, Queued, Delivered, Done, Sealed, Uncertain} {
		b, _, _ := three(t)
		bt := must(b.Seal(SealOptions{}))(t)
		if err := b.SettleDelivery(bt.ID, Held, "x"); !errors.Is(err, ErrTransition) {
			t.Fatalf("settle of a sealed batch: %v", err)
		}
		deliver(t, b, bt.ID, Held, Sending, Uncertain)
		err := b.SettleDelivery(bt.ID, to, "the agent says so")
		want := to == Held || to == Queued || to == Delivered
		if (err == nil) != want {
			t.Fatalf("settle to %s: %v", to, err)
		}
		if got, _ := b.Batch(bt.ID); want && (got.Delivery != to || got.Detail != "the agent says so") {
			t.Fatalf("after settling: %+v", got)
		}
		checkReplay(t, b)
	}
}

func TestBatchNow(t *testing.T) {
	b, _, _ := open1(t, src)
	buf := newBuf(src)
	must(b.Attach("main.go", buf))(t)
	at := strings.Index(src, "\"hello\"")
	c1 := must(b.Add("main.go", sel(buf, at, at+7), "one", Human))(t)
	c2 := must(b.Add("main.go", sel(buf, 0, 7), "two", Human))(t)
	c3 := must(b.Add("main.go", sel(buf, 8, 12), "three", Human))(t)
	c4 := must(b.Add("main.go", sel(buf, 14, 18), "four", Human))(t)
	bt := must(b.Seal(SealOptions{}))(t)
	now := must(b.BatchNow(bt.ID))(t)
	for _, it := range now.Items {
		if it.Since != nil {
			t.Fatalf("nothing happened, yet %s is marked: %+v", it.Comment, it.Since)
		}
	}
	edit(t, buf, at+1, at+6, "HELLO") // c1 changes
	edit(t, buf, 8, 12, "")           // c3 is deleted from the text
	ok(t, b.Delete(c4.ID))            // c4 is discarded
	edit(t, buf, 0, 0, "// top\n")    // everything moves a line
	sealed, _ := b.Batch(bt.ID)
	now = must(b.BatchNow(bt.ID))(t)
	want := []struct {
		id     ID
		status AnchorStatus
		line   int
		text   string
		gone   bool
	}{{c1.ID, Changed, 5, "\"HELLO\"", false}, {c2.ID, Moved, 2, "", false}, {c3.ID, Orphaned, 0, "", false}, {c4.ID, Unchecked, 0, "", true}}
	for i, w := range want {
		it := now.Items[i]
		if it.Comment != w.id || it.Status != w.status || it.Now.First != w.line || it.NowText != w.text {
			t.Errorf("%s now: %s line %d text %q", it.Comment, it.Status, it.Now.First, it.NowText)
		}
		if it.Since == nil || it.Since.Status != Current || it.Since.Now != sealed.Items[i].Now || it.Since.Gone != w.gone {
			t.Errorf("%s: what was sealed is not kept: %+v", it.Comment, it.Since)
		}
		if it.Body != sealed.Items[i].Body || it.Anchor != sealed.Items[i].Anchor {
			t.Errorf("%s: body or quote changed", it.Comment)
		}
	}
	if again, _ := b.Batch(bt.ID); !reflect.DeepEqual(again, sealed) {
		t.Fatal("BatchNow changed the sealed batch")
	}
	checkReplay(t, b)
}
