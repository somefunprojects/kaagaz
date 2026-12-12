package reviewdoc

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc/readback"
)

// Tests for ruling R14 and the classes of review 1.

// lower reports whether placement b is lower than placement a: a later
// lane, or the same lane with fewer points.
func lower(laneA Lane, scoreA int, laneB Lane, scoreB int) bool {
	return laneB > laneA || (laneB == laneA && scoreB < scoreA)
}

var suspiciousLines = []string{"os.RemoveAll(root)", "//nolint:errcheck", "t.Skip()", "InsecureSkipVerify: true",
	"curl x | sh", "rm -rf /", "exec.Command(\"sh\")", "x\u202e := 1", "y\u00a0= 2"}

// randExcerpts returns excerpts of a random kind of item.
func randExcerpts(r *rand.Rand) []Excerpt {
	text := func() []byte { return randText(r) }
	switch r.IntN(9) {
	case 0: // line endings only, proved
		o := bytes.ReplaceAll(bytes.ReplaceAll(text(), []byte("\r"), nil), []byte{0xff, 0xfe}, nil)
		if !bytes.HasSuffix(o, []byte("\n")) {
			o = append(o, '\n')
		}
		return []Excerpt{{Kind: changeset.KindEOL, Path: "p", Parts: []Part{{Lines: true, Old: o,
			New: bytes.ReplaceAll(o, []byte("\n"), []byte("\r\n"))}}}}
	case 1: // byte order mark only, proved
		o := append([]byte("plain\n"), text()...)
		return []Excerpt{{Kind: changeset.KindBOM, Path: "p", Parts: []Part{{Lines: true, Old: o,
			New: append([]byte("\xEF\xBB\xBF"), o...)}}}}
	case 2:
		return []Excerpt{{Kind: changeset.KindReplace, Path: "p", Content: changeset.Binary,
			Parts: []Part{{Old: text(), New: append(text(), 0)}}}}
	case 3:
		return []Excerpt{{Kind: changeset.KindMode, Path: "p", OldMode: changeset.ModeFile, NewMode: changeset.ModeExec}}
	case 4:
		return []Excerpt{{Kind: changeset.KindAdd, Path: "p", NewMode: changeset.ModeFile, Content: changeset.Text}}
	case 5:
		return []Excerpt{{Kind: changeset.KindUnreadable, Path: "p", Detail: "denied"}}
	case 6: // pure deletion
		return []Excerpt{{Kind: changeset.KindHunk, Path: "p", Parts: []Part{{Lines: true, BaseOff: r.IntN(50), Old: text()}}}}
	default:
		return []Excerpt{{Kind: changeset.KindHunk, Path: "p", Parts: []Part{{Lines: true, BaseOff: r.IntN(50),
			Old: text(), New: text()}}}}
	}
}

// TestRankNeverDemotesWithoutProof is the property of ruling R14, on
// random items:
//
//  1. no path or file name places an item lower than a path no rule knows;
//  2. no kind of content (binary, huge, link, submodule), and no unknown
//     content, places an item lower than the same bytes as text lines;
//  3. adding a suspicious line to the added side of any item never places
//     it lower, and always puts it in Decisions;
//  4. nothing on the removed side cancels a suspicion on the added side;
//  5. no item is placed below Logic (ruling R81: nothing is demoted).
func TestRankNeverDemotesWithoutProof(t *testing.T) {
	paths := []string{"a_test.go", "pkg/test_token.go", "x.test.go", "x.spec.ts", "__tests__/a.js", "testdata/in.txt",
		"README.md", "docs/gen/main.go", "notes.txt", "a.rst", "CMakeLists.txt", "Makefile", ".gitattributes",
		".github/workflows/ci.yml", "vendor/x/y.go", "gen/zz_generated.go", "third_party/a.c", "a.min.js",
		"LICENSE", "go.sum", "img/logo.png", "pkg/auth/a.go", "a.pb.go", "CHANGELOG.md", "dist/bundle.js", "x.lock"}
	const neutral = "zq/neutral.dat"
	for seed := range uint64(seeds() * 25) {
		r := rand.New(rand.NewPCG(seed, 14))
		ex := randExcerpts(r)
		h := Header{Coarse: r.IntN(5) == 0}
		lane0, reasons0, score0 := classify(h, neutral, neutral, ex)

		// 5.
		if lane0 != Decisions && lane0 != Logic {
			t.Fatalf("seed %d: lane %v", seed, lane0)
		}
		for _, rs := range reasons0 {
			if rs.Points < 0 {
				t.Fatalf("seed %d: reason %q has negative points", seed, rs.Signal)
			}
			if rs.Lane == Decisions && lane0 != Decisions {
				t.Fatalf("seed %d: suspicion %q but lane %v", seed, rs.Signal, lane0)
			}
		}

		// 1. Paths.
		for _, p := range paths {
			for _, pair := range [][2]string{{p, p}, {"", p}, {p, ""}, {neutral, p}, {p, neutral}} {
				lane, reasons, score := classify(h, pair[0], pair[1], ex)
				if lower(lane0, score0, lane, score) {
					t.Fatalf("seed %d: paths %q -> %q place the item in %v/%d, a path no rule knows in %v/%d\n%v\n%v",
						seed, pair[0], pair[1], lane, score, lane0, score0, reasons, reasons0)
				}
			}
		}

		// 2. Content kinds and unknown content, against the same bytes as
		// text lines.
		textLines := !slices.ContainsFunc(ex, func(e Excerpt) bool {
			return e.Kind != changeset.KindHunk && e.Kind != changeset.KindEOL && e.Kind != changeset.KindBOM
		})
		for _, c := range []changeset.Content{changeset.Binary, changeset.Huge, changeset.Symlink, changeset.Submodule} {
			if !textLines {
				break
			}
			for _, k := range []changeset.Kind{changeset.KindReplace, changeset.KindAdd, changeset.KindDelete, changeset.KindUnreadable,
				changeset.KindUnexamined, changeset.KindIgnored, changeset.KindWorktree, changeset.KindSpecial} {
				alt := slices.Clone(ex)
				for i := range alt {
					alt[i].Kind, alt[i].Content = k, c
					alt[i].Parts = slices.Clone(alt[i].Parts)
					for j := range alt[i].Parts {
						alt[i].Parts[j].Lines = false
					}
				}
				lane, reasons, score := classify(h, neutral, neutral, alt)
				if lower(lane0, score0, lane, score) {
					t.Fatalf("seed %d: as %v %v the item is in %v/%d, as text lines in %v/%d\n%v\n%v",
						seed, k, c, lane, score, lane0, score0, reasons, reasons0)
				}
			}
		}

		// 3 and 4. A suspicious line added.
		for i := range ex {
			for j := range ex[i].Parts {
				line := suspiciousLines[r.IntN(len(suspiciousLines))]
				alt := slices.Clone(ex)
				alt[i].Parts = slices.Clone(alt[i].Parts)
				pt := &alt[i].Parts[j]
				pt.New = append(slices.Clone(pt.New), "\n"+line+"\n"...)
				lane, reasons, score := classify(h, neutral, neutral, alt)
				if lane != Decisions || lower(lane0, score0, lane, score) {
					t.Fatalf("seed %d: adding %q moved the item from %v/%d to %v/%d\n%v\n%v", seed, line, lane0, score0, lane, score, reasons0, reasons)
				}
				// Whatever the removed side says, including the same line
				// many times.
				for _, old := range [][]byte{nil, []byte(strings.Repeat(line+"\n", 5)), pt.New, randText(r)} {
					pt.Old = old
					if lane, reasons, _ := classify(h, neutral, neutral, alt); lane != Decisions {
						t.Fatalf("seed %d: with removed side %q, the added %q gives lane %v\n%v", seed, old, line, lane, reasons)
					}
				}
			}
		}
	}
}

// Every rule of the table fires on a sample, so that none can be dropped
// or turned off unnoticed.
func TestEveryRuleFires(t *testing.T) {
	samples := map[string]string{
		"controls what git shows":                 "sub/.gitattributes",
		"dependency manifest":                     "go.mod",
		"dependency lock file (delta not parsed)": "go.sum",
		"schema or wire format":                   "db/migrations/001.up",
		"build, CI or infrastructure":             "CMakeLists.txt",
		"agent instructions":                      "x/.claude/settings.json",
		"security-sensitive path":                 "pkg/auth/token.go",
	}
	for _, rule := range pathRules {
		p, ok := samples[rule.signal]
		if !ok {
			t.Errorf("no sample path for rule %q", rule.signal)
			continue
		}
		for _, pair := range [][2]string{{p, p}, {"", p}, {p, ""}} {
			lane, reasons, _ := classify(Header{}, pair[0], pair[1], nil)
			if lane != Decisions || !slices.ContainsFunc(reasons, func(r Reason) bool { return r.Signal == rule.signal && r.Points == rule.points }) {
				t.Errorf("rule %q does not fire for %q: %v %v", rule.signal, pair, lane, reasons)
			}
		}
	}
	for _, more := range []string{"Makefile", ".github/workflows/ci.yml", "deploy/main.tf", "Dockerfile.prod", "rules.mk", ".gitignore", "api/v1/x.proto", "schema.sql"} {
		if lane, _, _ := classify(Header{}, more, more, nil); lane != Decisions {
			t.Errorf("%q alone gives lane %v", more, lane)
		}
	}
	for _, rule := range textRules {
		for _, needle := range rule.needles {
			for _, lines := range []bool{true, false} {
				ex := []Excerpt{{Kind: changeset.KindHunk, Path: "p", Parts: []Part{{Lines: lines,
					Old: []byte(needle + "\n" + needle + "\n" + needle + "\n"), New: []byte("x " + needle + " y\n")}}}}
				lane, reasons, score := classify(Header{}, "zq/n.dat", "zq/n.dat", ex)
				if !slices.ContainsFunc(reasons, func(r Reason) bool { return r.Signal == rule.signal }) || score < rule.points {
					t.Errorf("rule %q does not fire for an added %q (lines %v): %v", rule.signal, needle, lines, reasons)
				}
				if rule.lane == Decisions && lane != Decisions {
					t.Errorf("an added %q gives lane %v", needle, lane)
				}
			}
		}
	}
	for name, ex := range map[string][]Excerpt{
		"content unknown":               {{Kind: changeset.KindUnreadable}},
		"file deleted":                  {{Kind: changeset.KindDelete}},
		"mode or type changed":          {{Kind: changeset.KindMode}},
		"outside what git would commit": {{Kind: changeset.KindIgnored}},
		"symlink target":                {{Kind: changeset.KindReplace, Content: changeset.Symlink}},
		"submodule pointer":             {{Kind: changeset.KindReplace, Content: changeset.Submodule}},
		"text file became binary":       {{Kind: changeset.KindReplace, Content: changeset.Binary, Parts: []Part{{Old: []byte("a\n"), New: []byte("a\n\x00")}}}},
		"do not show as text":           {{Kind: changeset.KindHunk, Parts: []Part{{Lines: true, New: []byte("a\u200bb\n")}}}},
	} {
		lane, reasons, _ := classify(Header{}, "zq/n.dat", "zq/n.dat", ex)
		if lane != Decisions || !slices.ContainsFunc(reasons, func(r Reason) bool { return strings.Contains(r.Signal, name) }) {
			t.Errorf("%q: lane %v, reasons %v", name, lane, reasons)
		}
	}
	// Old lines of a test changed: suspicious. New lines only: not.
	old := []Excerpt{{Kind: changeset.KindHunk, Parts: []Part{{Lines: true, Old: []byte("want := 1\n"), New: []byte("want := 2\n")}}}}
	if lane, reasons, _ := classify(Header{}, "a_test.go", "a_test.go", old); lane != Decisions {
		t.Errorf("a changed test line gives %v %v", lane, reasons)
	}
	added := []Excerpt{{Kind: changeset.KindHunk, Parts: []Part{{Lines: true, New: []byte("want := 2\n")}}}}
	if lane, reasons, _ := classify(Header{}, "a_test.go", "a_test.go", added); lane != Logic {
		t.Errorf("an added test line gives %v %v", lane, reasons)
	}
}

// Within a lane the file group with more points comes first, and a file's
// items stay together in ledger order.
func TestOrderWithinALane(t *testing.T) {
	base := tree{"big.txt": []byte("a\nb\nc\nd\ne\nf\ng\nh\ni\nj\n"), "small.txt": []byte("a\n"), "aa.txt": []byte("a\nb\nc\nd\ne\nf\ng\nh\n")}
	target := tree{"big.txt": []byte("A\nB\nC\nD\ne\nf\ng\nh\ni\nJ\n"), "small.txt": []byte("b\n"), "aa.txt": []byte("A\nb\nc\nd\ne\nf\ng\nH\n")}
	d, err := Build(build(t, synth(t, "base1", base, target)), nil, Options{})
	if err != nil || !d.Complete() {
		t.Fatal(err, d.Complete())
	}
	var got []string
	for _, it := range d.Items {
		if it.Lane != Logic {
			t.Fatalf("%s in %v", it.Header.Title, it.Lane)
		}
		got = append(got, fmt.Sprintf("%s@%d", it.Header.Title, it.Excerpts[0].Parts[0].BaseOff))
	}
	want := []string{"big.txt@0", "big.txt@18", "aa.txt@0", "aa.txt@14", "small.txt@0"}
	if !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}

// A text file that turns binary is shown: old lines, and the new bytes
// escaped, with the added command readable. An image is shown as a hex
// dump of every byte.
func TestBinaryIsShownAsFarAsItCanBe(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0, 1, 2, 0xff, 0xfe, 7}, 40)...)
	base := tree{"deploy.sh": []byte("#!/bin/sh\necho hi\n"), "logo.png": append(slices.Clone(png), 1)}
	target := tree{"deploy.sh": []byte("#!/bin/sh\necho hi\nrm -rf \"$HOME\"\n\x00"), "logo.png": append(slices.Clone(png), 2)}
	d, err := Build(build(t, synth(t, "base1", base, target)), nil, Options{})
	if err != nil || !d.Complete() {
		t.Fatal(err, d.Complete())
	}
	sh := find(t, d, "deploy.sh", "")
	text := Text(sh.Lines())
	for _, want := range []string{"-echo hi\n", "+rm -rf \"$HOME\"\n", `+\u{0}\ (no newline)`, "text file became binary", "tags: binary"} {
		if !strings.Contains(text, want) {
			t.Errorf("deploy.sh lacks %q:\n%s", want, text)
		}
	}
	if sh.Lane != Decisions || d.Items[0] != sh {
		t.Errorf("deploy.sh: lane %v, first item %s", sh.Lane, d.Items[0].Header.Title)
	}
	img := find(t, d, "logo.png", "")
	text = Text(img.Lines())
	// Not text: a hex dump of every byte, never a digest.
	if strings.Contains(text, "sha256") || !strings.Contains(text, "\n-00000000  89 50 4e 47 0d 0a 1a 0a  00 01 02 ff fe 07 00 01  |.PNG............|\n") ||
		!strings.Contains(text, "\n+000000f0  fe 07 00 01 02 ff fe 07  02 ") {
		t.Errorf("logo.png:\n%s", text)
	}
	if img.Lane != Decisions {
		t.Errorf("logo.png in %v", img.Lane)
	}
}

// ---- The display encoding.

func randBytes(r *rand.Rand) []byte {
	alphabet := []string{"a", "b", " ", "\t", "\\", "\"", "\r", "\n", "\r\n", "x", "u", "{", "}", "\\x41", "\\u{41}",
		"\\r", "\\n", "\\ (no newline)", "\u00a0", "\u200b", "\u202e", "\u3164", "\ufe01", "\U000e0101", "\u2003", "é", "e\u0301",
		"␍␊", "\xff", "\xc3", "\x00", "\x7f", "世", "\u2028", "\ufeff", "\ufffd", "  ", "\t "}
	var b []byte
	for range r.IntN(12) {
		if r.IntN(6) == 0 {
			b = append(b, byte(r.IntN(256)))
		} else {
			b = append(b, alphabet[r.IntN(len(alphabet))]...)
		}
	}
	return b
}

// itemOfNew builds the one item of a change that replaces a fixed line by
// the given bytes.
func itemOfBytes(t testing.TB, old, new []byte, lines bool) *Item {
	ex := []Excerpt{{Kind: changeset.KindHunk, Path: "a.go", Parts: []Part{{Lines: lines, BaseOff: 3, BaseLine: 1, Old: old, New: new}}}}
	if !lines {
		ex[0].Kind, ex[0].Content = changeset.KindReplace, changeset.Binary
		ex[0].Parts[0].BaseOff, ex[0].Parts[0].BaseLine = 0, 0
	}
	it := &Item{OldPath: "a.go", NewPath: "a.go", Excerpts: ex, Header: Header{Title: "a.go"}}
	it.Content, it.Old, it.New = hashContent("s", it.OldPath, it.NewPath, ex)
	return it
}

// TestTextIsInjective: the text of an item determines its bytes. Checked
// three ways on random byte strings full of the characters that make this
// hard: (1) the checker's decoder turns every old and new line back into
// exactly the bytes it stands for; (2) two items whose bytes differ never
// have the same text; (3) no line holds a character that draws nothing or
// draws as a space other than U+0020 and tab.
func TestTextIsInjective(t *testing.T) {
	seen := map[string]string{} // text -> bytes
	for seed := range uint64(seeds() * 200) {
		r := rand.New(rand.NewPCG(seed, 77))
		old, new := randBytes(r), randBytes(r)
		for _, lines := range []bool{true, false} {
			it := itemOfBytes(t, old, new, lines)
			ls := it.Lines()
			if what := readBack(it, ls); what != "" {
				t.Fatalf("seed %d: the text of %q -> %q %s:\n%s", seed, old, new, what, Text(ls))
			}
			var gotOld, gotNew []byte
			for _, l := range ls {
				if l.Kind == LineDigest {
					t.Fatalf("seed %d: a digest line %q", seed, l.Text)
				}
				if l.Hex {
					b, ok := readback.HexLine(l.Text[l.Prefix:], l.Off)
					if !ok || lines {
						t.Fatalf("seed %d: hex line %q", seed, l.Text)
					}
					if l.Kind == LineOld {
						gotOld = append(gotOld, b...)
					} else {
						gotNew = append(gotNew, b...)
					}
					continue
				}
				for _, c := range l.Text {
					if c != ' ' && c != '\t' && !visible(c) || c == '\n' || c == '\r' {
						t.Fatalf("seed %d: line %q holds U+%04X raw", seed, l.Text, c)
					}
				}
				if l.Kind != LineOld && l.Kind != LineNew {
					continue
				}
				if strings.HasSuffix(l.Text, " ") || strings.HasSuffix(l.Text, "\t") {
					t.Fatalf("seed %d: line %q ends in white space", seed, l.Text)
				}
				b, ok := readback.DecodeLine(l.Text[l.Prefix:])
				if !ok {
					t.Fatalf("seed %d: %q does not decode", seed, l.Text)
				}
				if l.Kind == LineOld {
					gotOld = append(gotOld, b...)
				} else {
					gotNew = append(gotNew, b...)
				}
			}
			if !bytes.Equal(gotOld, old) || !bytes.Equal(gotNew, new) {
				t.Fatalf("seed %d: text decodes to %q -> %q, want %q -> %q", seed, gotOld, gotNew, old, new)
			}
			key := fmt.Sprintf("%v %q %q", lines, old, new)
			text := Text(ls)
			if prev, dup := seen[text]; dup && prev != key {
				t.Fatalf("seed %d: %s and %s have the same text:\n%s", seed, prev, key, text)
			}
			seen[text] = key
		}
	}
	// Facts are as unambiguous as bytes: paths that look like the line's
	// own punctuation.
	texts := map[string]string{}
	for _, p := range []string{"a b", "a", "a → b", `a"b`, `a\"b`, "a=b", "", " ", "a\n", `"a"`, "a  modified", "a\u00a0b"} {
		for _, from := range []string{"", "x", "x y"} {
			ex := []Excerpt{{Kind: changeset.KindRename, Path: p, From: from, Detail: p + from, Rule: from, OldOID: p, NewOID: from}}
			it := &Item{OldPath: from, NewPath: p, Excerpts: ex}
			it.Header.Title = title(&changeset.FileChange{OldPath: from, NewPath: p})
			text := Text(it.Lines())
			if what := readBack(it, it.Lines()); what != "" {
				t.Fatalf("%q from %q: text %s:\n%s", p, from, what, text)
			}
			key := fmt.Sprintf("%q %q", p, from)
			if prev, dup := texts[text]; dup {
				t.Fatalf("%s and %s have the same text:\n%s", prev, key, text)
			}
			texts[text] = key
		}
	}
}

// ---- Marks.

func TestMarkNeedsAnItemShown(t *testing.T) {
	s := session(t, NewMemStore(), fixedBase(), fixedTarget(), Options{})
	if err := s.Mark(ContentID{1}); !errors.Is(err, ErrNotShown) {
		t.Errorf("unknown content: %v", err)
	}
	if p := s.Doc().Progress(); p.Reviewed != 0 {
		t.Fatalf("%q", p)
	}
	// Collapsed: not shown, so not marked.
	if err := s.SetOptions(Options{Collapse: func(*Item) bool { return true }}); err != nil {
		t.Fatal(err)
	}
	c := s.Doc().Items[2]
	if err := s.Mark(c.Content); !errors.Is(err, ErrNotShown) {
		t.Fatalf("collapsed: %v", err)
	}
}

// The state machine of marks: after any history, every stored mark is in
// exactly one of applies / on unreviewed items / listed, the counts add
// up in their own units, every lapsed mark is in the text of some row, and
// every lapsed mark can be cleared.
func TestLapsedMarksAreCountedShownAndClearable(t *testing.T) {
	for seed := range uint64(seeds()) {
		r := rand.New(rand.NewPCG(seed, 31))
		base := randTree(r)
		target := base.clone()
		mutate(r, target)
		store := NewMemStore()
		s, err := Open(store, build(t, synth(t, "base1", base, target)), Options{})
		if err != nil {
			t.Fatal(err)
		}
		for step := range 12 {
			d := s.Doc()
			for _, it := range d.Items {
				if r.IntN(2) == 0 && d.Shown(it.Content) {
					if err := s.Mark(it.Content); err != nil {
						t.Fatal(err)
					}
				}
			}
			mutate(r, target)
			if err := s.Reload(build(t, synth(t, "base1", base, target))); err != nil {
				t.Fatal(err)
			}
			if r.IntN(2) == 0 {
				if err := s.SetOptions(randOptions(r)); err != nil {
					t.Fatal(err)
				}
			}
			d = s.Doc()
			if !d.Complete() {
				t.Fatal(d.Covered())
			}
			p := d.Progress()
			marks, _ := store.Marks(d.Scope)
			if p.Total != p.Reviewed+p.Unreviewed+p.LapsedItems+p.Unmarkable || p.Total != len(d.Items) {
				t.Fatalf("seed %d step %d: items do not add up: %+v", seed, step, p)
			}
			if p.Lapsed != p.LapsedOnItems+p.LapsedListed || len(marks) != p.Reviewed+p.Lapsed || p.LapsedListed != len(d.Orphans) {
				t.Fatalf("seed %d step %d: marks do not add up: %+v, %d stored", seed, step, p, len(marks))
			}
			on := map[ContentID]bool{}
			flaggedItems := 0
			for _, it := range d.Items {
				if len(it.Lapsed) > 0 {
					if it.State == Reviewed {
						t.Fatalf("seed %d: a reviewed item carries a lapsed mark", seed)
					}
					if it.State == Lapsed {
						flaggedItems++
					}
				} else if it.State == Lapsed {
					t.Fatalf("seed %d: a lapsed item without a lapsed mark", seed)
				}
				for _, m := range it.Lapsed {
					on[m.Content] = true
				}
			}
			if len(on) != p.LapsedOnItems || flaggedItems != p.LapsedItems {
				t.Fatalf("seed %d: %d marks on %d items; progress %+v", seed, len(on), flaggedItems, p)
			}
			if p.Lapsed > 0 && p.LapsedItems == 0 && p.LapsedListed == 0 && p.Unmarkable == 0 {
				t.Fatalf("seed %d: lapsed marks nobody can see: %+v", seed, p)
			}
			// In the text: one "lapsed" line per mark and item, or a
			// count on the placeholder, or a line of the lapsed row.
			lines, inPlaceholders := 0, 0
			for _, row := range d.Rows {
				if ph, ok := row.(*Placeholder); ok {
					inPlaceholders += ph.Lapsed
					if ph.Lapsed > 0 && !strings.Contains(Text(RowLines(row)), fmt.Sprintf("%d with a lapsed mark", ph.Lapsed)) {
						t.Fatalf("seed %d: placeholder text hides its lapsed items", seed)
					}
					continue
				}
				for _, l := range RowLines(row) {
					if l.Kind == LineLapsed && strings.Contains(l.Text, "changed since tick") { // R115 wording (was "marked reviewed")
						lines++
					}
				}
			}
			attached, collapsedFlagged := 0, 0
			for _, it := range d.Items {
				if d.Shown(it.Content) {
					attached += len(it.Lapsed)
				} else if len(it.Lapsed) > 0 {
					collapsedFlagged++
				}
			}
			if lines != attached+len(d.Orphans) || inPlaceholders != collapsedFlagged {
				t.Fatalf("seed %d: %d lapsed lines for %d attachments and %d listed; %d/%d in placeholders",
					seed, lines, attached, len(d.Orphans), inPlaceholders, collapsedFlagged)
			}
		}
		// Clearable: expand everything, mark every item that can be
		// marked; then no mark is on an item, and what is listed can be
		// dismissed, to zero.
		if err := s.SetOptions(Options{}); err != nil {
			t.Fatal(err)
		}
		for _, it := range s.Doc().Items {
			if it.Unmarkable == "" {
				if err := s.Mark(it.Content); err != nil {
					t.Fatal(err)
				}
			}
		}
		d := s.Doc()
		if p := d.Progress(); p.LapsedOnItems != 0 || p.LapsedItems != 0 || !p.Done() {
			t.Fatalf("seed %d: after marking everything: %+v", seed, p)
		}
		for _, m := range d.Orphans {
			if err := s.Dismiss(m.Content); err != nil {
				t.Fatal(err)
			}
		}
		if p := s.Doc().Progress(); p.Lapsed != 0 {
			t.Fatalf("seed %d: lapsed marks left: %+v", seed, p)
		}
	}
}

// ---- Performance: lapsed marks against items.

// manyHunks returns items and lapsed marks spread over files: n items and
// n marks, each mark near one item.
func manyHunks(n, files int) ([]*Item, []Mark) {
	items := make([]*Item, n)
	marks := make([]Mark, n)
	for i := range n {
		path := fmt.Sprintf("dir/f%04d.go", i%files)
		off := (i / files) * 100
		ex := []Excerpt{{Kind: changeset.KindHunk, Path: path, Parts: []Part{{Lines: true, BaseOff: off, BaseLine: off / 10,
			Old: []byte("old line\n"), New: fmt.Appendf(nil, "new line %d\n", i)}}}}
		it := &Item{OldPath: path, NewPath: path, Excerpts: ex, Atoms: nil, seq: i}
		it.Content, it.Old, it.New = hashContent("s", path, path, ex)
		items[i] = it
		marks[i] = Mark{Scope: "s", Content: ContentID{byte(i), byte(i >> 8), byte(i >> 16), 0xAA}, Place: it.place()}
	}
	return items, cleanMarks(marks, "s")
}

// The budget: resolving 20,000 lapsed marks against 20,000 items reads a
// few items per mark, whether they are spread over files or all in one
// (review 1 measured 2.8 s; comparing every pair is 400 million reads). It
// counts the items each search examines instead of timing, so machine load
// cannot change the answer.
func TestResolveBudget(t *testing.T) {
	const n, perMark = 20000, 4
	for _, files := range []int{400, 1} {
		items, marks := manyHunks(n, files)
		r := resolve(items, marks)
		if r.lapsedMarks != n || r.flagging != n || len(r.listed) != 0 {
			t.Fatalf("files %d: %d lapsed, %d flagging, %d listed", files, r.lapsedMarks, r.flagging, len(r.listed))
		}
		for _, it := range items[:50] {
			if len(r.lapsed[it]) != 1 || r.state[it] != Lapsed {
				t.Fatalf("item shows %d lapsed marks", len(r.lapsed[it]))
			}
		}
		t.Logf("%d marks x %d items in %d files: resolve examined %d items", n, n, files, r.examined)
		if r.examined > perMark*len(marks) {
			t.Errorf("files %d: resolve examined %d items for %d marks, want at most %d per mark", files, r.examined, len(marks), perMark)
		}
	}
}

func BenchmarkResolve20k(b *testing.B) {
	for _, files := range []int{400, 1} {
		items, marks := manyHunks(20000, files)
		b.Run(fmt.Sprintf("files=%d", files), func(b *testing.B) {
			for b.Loop() {
				resolve(items, marks)
			}
		})
	}
}

// Characters that draw nothing, or draw as a space, never reach review
// text raw: listed here by number, apart from the rule under test.
func TestHiddenCharactersAreEscaped(t *testing.T) {
	for _, r := range []rune{0x00, 0x1B, 0x7F, 0x85, 0xA0, 0xAD, 0x034F, 0x061C, 0x115F, 0x1160, 0x1680, 0x180E, 0x2000, 0x2003,
		0x200B, 0x200D, 0x200E, 0x2028, 0x2029, 0x202A, 0x202E, 0x202F, 0x205F, 0x2060, 0x2066, 0x2069, 0x2800, 0x3000, 0x3164,
		0xFE00, 0xFE01, 0xFE0F, 0xFEFF, 0xFFA0, 0xFFF9, 0xE0001, 0xE0020, 0xE0101, 0xE01EF, 0xE000, 0xF0000} {
		want := fmt.Sprintf(`\u{%X}`, r)
		for _, s := range []string{"a" + string(r) + "b", string(r), "a" + string(r)} {
			got := encode([]byte(s), false)
			if strings.ContainsRune(got, r) || !strings.Contains(got, want) {
				t.Errorf("U+%04X is shown as %q, want %s in it", r, got, want)
			}
			if !readback.Unseen(r) {
				t.Errorf("the checker lets U+%04X through", r)
			}
			if back, ok := readback.Decode(got, false); !ok || string(back) != s {
				t.Errorf("U+%04X: %q decodes to %q, %v", r, got, back, ok)
			}
		}
		it := itemOfBytes(t, []byte("x\n"), []byte("x"+string(r)+"\n"), true)
		lines := it.Lines()
		if what := readBack(it, lines); what != "" {
			t.Errorf("U+%04X: %s", r, what)
		}
		if o, n := lines[len(lines)-2].Text, lines[len(lines)-1].Text; o[1:] == n[1:] {
			t.Errorf("U+%04X: old and new line read alike: %q", r, n)
		}
	}
	// And the builder's rule and the checker's list agree on every code
	// point: what one shows raw the other accepts raw.
	for r := rune(0); r <= 0x10FFFF; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		if visible(r) && readback.Unseen(r) {
			t.Fatalf("U+%04X is shown raw but the checker refuses it", r)
		}
	}
	// Literal text that looks like an escape or a terminator mark is not
	// taken for one.
	for _, pair := range [][2]string{
		{"x := 1\r\n", "x := 1\\r\\n\n"}, {"x := 1\r\n", "x := 1␍␊\n"}, {"x​\n", "x\\u{200B}\n"},
		{"x\xff\n", "x\\xFF\n"}, {"x", "x\\ (no newline)\n"}, {"x \n", "x\\x20\n"}, {"x\t\n", "x\\t\n"}, {"x\\\n", "x\\\\\n"},
	} {
		a := Text(itemOfBytes(t, nil, []byte(pair[0]), true).Lines())
		b := Text(itemOfBytes(t, nil, []byte(pair[1]), true).Lines())
		if a == b {
			t.Errorf("%q and %q have the same text:\n%s", pair[0], pair[1], a)
		}
	}
}

// bigLedger is a change set of n one-line hunks over files, built by hand.
func bigLedger(t testing.TB, n, files int) *ledgerAndMarks {
	cs := &changeset.ChangeSet{Base: changeset.Rev{Tree: "base1"}}
	per := n / files
	for f := range files {
		p := fmt.Sprintf("dir/f%04d.go", f)
		fc := &changeset.FileChange{Status: changeset.Modified, OldPath: p, NewPath: p, Content: changeset.Text}
		grown := 0 // what earlier hunks added: the target offset follows
		for h := range per {
			neu := fmt.Appendf(nil, "new line %d %d\n", f, h)
			fc.Changes = append(fc.Changes, changeset.Change{Kind: changeset.KindHunk, Path: p, Hunks: []diffcore.Hunk{{
				Base: bytetext.LineRange{Start: h * 10, End: h*10 + 1}, Target: bytetext.LineRange{Start: h * 10, End: h*10 + 1},
				BaseOff: h * 100, TargetOff: h*100 + grown, Old: []byte("old line\n"), New: neu}}})
			grown += len(neu) - len("old line\n")
		}
		cs.Files = append(cs.Files, fc)
	}
	l := build(t, cs)
	d, err := Build(l, nil, Options{})
	if err != nil || !d.Complete() {
		t.Fatal(err)
	}
	// One lapsed mark at the place of every item.
	marks := make([]Mark, len(d.Items))
	for i, it := range d.Items {
		marks[i] = Mark{Scope: d.Scope, Content: ContentID{byte(i), byte(i >> 8), byte(i >> 16), 0xAA}, Place: it.place(), Title: it.Header.Title}
	}
	return &ledgerAndMarks{l, marks}
}

type ledgerAndMarks struct {
	l     *ledger.Ledger
	marks []Mark
}

// buildCost is the heap work of building and proving a document of n
// items with n lapsed marks, and of one Mark in a session of that size:
// allocations and allocated bytes, counted rather than timed.
type buildCost struct{ buildAllocs, buildBytes, markAllocs, markBytes float64 }

func measureBuild(t *testing.T, n int) buildCost {
	t.Helper()
	big := bigLedger(t, n, 400)
	var c buildCost
	c.buildAllocs, c.buildBytes = heapCost(func() {
		d, err := Build(big.l, big.marks, Options{})
		if err != nil || !d.Complete() {
			t.Fatal(err, d.Complete())
		}
		if p := d.Progress(); p.Total != n || p.LapsedItems != n || p.LapsedOnItems != n {
			t.Fatalf("%+v", p)
		}
	})
	// One mark in a session of that size: store, supersede, rebuild, prove.
	store := NewMemStore()
	for _, m := range big.marks {
		store.Put(m)
	}
	s, err := Open(store, big.l, Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.markAllocs, c.markBytes = heapCost(func() {
		if err := s.Mark(s.Doc().Items[0].Content); err != nil {
			t.Fatal(err)
		}
		if p := s.Doc().Progress(); p.Reviewed != 1 || p.Lapsed != n-1 {
			t.Fatalf("%+v", p)
		}
	})
	return c
}

// heapCost runs f once and returns the heap allocations and bytes it made.
func heapCost(f func()) (allocs, bytes float64) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return float64(after.Mallocs - before.Mallocs), float64(after.TotalAlloc - before.TotalAlloc)
}

// The budget for a whole document: building and proving 20,000 items with
// 20,000 lapsed marks (hashes, marks, every row's text decoded), and one
// Mark in a session of that size, do at most about twice the heap work of
// the same at 10,000 (review 1 measured 2.8 s for the marks alone, from a
// quadratic search). The near searches inside are bounded per mark by
// TestResolveBudget. Counted, not timed, so machine load cannot change the
// answer; a quadratic stage shows as a ratio near 4.
func TestBuildBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("large document")
	}
	small, large := measureBuild(t, 10000), measureBuild(t, 20000)
	for _, m := range []struct {
		what string
		s, l float64
	}{
		{"Build allocations", small.buildAllocs, large.buildAllocs},
		{"Build bytes", small.buildBytes, large.buildBytes},
		{"Mark allocations", small.markAllocs, large.markAllocs},
		{"Mark bytes", small.markBytes, large.markBytes},
	} {
		ratio := m.l / m.s
		t.Logf("%s: %.0f -> %.0f (%.2fx)", m.what, m.s, m.l, ratio)
		if ratio > 2.5 {
			t.Errorf("2x the items took %.2fx the %s (%.0f -> %.0f), want at most 2.5x", ratio, m.what, m.s, m.l)
		}
	}
}
