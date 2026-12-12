package reviewdoc

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Tests added with the fixes for review 2. Each names the class it pins.

func hasReason(rs []Reason, part string) bool {
	return slices.ContainsFunc(rs, func(r Reason) bool { return strings.Contains(r.Signal, part) })
}

// Class: an item whose bytes were not all read (over the size limit,
// unreadable, out of budget, unexamined) is promoted and labelled "not
// read", whatever its kind, path or side.
func TestUnreadBytesArePromotedAndSaySo(t *testing.T) {
	big := strings.Repeat("a", 64)
	for name, ex := range map[string][]Excerpt{
		"huge replace":   {{Kind: changeset.KindReplace, Content: changeset.Huge, OldOID: big, NewOID: big}},
		"huge add":       {{Kind: changeset.KindAdd, Content: changeset.Huge, NewOID: big}},
		"huge ignored":   {{Kind: changeset.KindIgnored, Content: changeset.Huge, NewOID: big}},
		"huge in a doc":  {{Kind: changeset.KindReplace, Content: changeset.Huge, NewOID: big}},
		"unreadable":     {{Kind: changeset.KindUnreadable, Detail: "read did not return in time"}},
		"unexamined":     {{Kind: changeset.KindUnexamined, Detail: "tree too large"}},
		"over a budget":  {{Kind: changeset.KindUnreadable, Detail: "budget exhausted"}},
		"huge with mode": {{Kind: changeset.KindMode, OldMode: changeset.ModeFile, NewMode: changeset.ModeExec}, {Kind: changeset.KindReplace, Content: changeset.Huge}},
	} {
		for _, p := range []string{"zq/n.dat", "docs/README.md", "a_test.go"} {
			lane, rs, _ := classify(Header{}, p, p, ex)
			if lane != Decisions || !hasReason(rs, "not read") {
				t.Errorf("%s at %s: lane %v, reasons %v", name, p, lane, rs)
			}
		}
	}
	// Bytes that were read and are harmless stay in Logic: the rule is
	// about not reading, not about size.
	read := []Excerpt{{Kind: changeset.KindHunk, Parts: []Part{{Lines: true, New: []byte("x := 1\n")}}}}
	if lane, rs, _ := classify(Header{}, "zq/n.go", "zq/n.go", read); lane != Logic || hasReason(rs, "not read") {
		t.Errorf("read bytes: lane %v, reasons %v", lane, rs)
	}
}

// Mutant "a byte order mark is trimmed anywhere": only a mark at the very
// start of the file is a class of its own; one anywhere else is a hidden
// character.
func TestByteOrderMarkOutsideTheStartIsHidden(t *testing.T) {
	for name, c := range map[string][2]string{
		"at the start of a later hunk": {"a\nb\nc\n", "a\nb\n\uFEFFc\n"},
		"inside the first line":        {"ab\n", "a\uFEFFb\n"},
	} {
		d, err := Build(build(t, metaHunks(t, changeset.KindHunk, "f.txt", []byte(c[0]), []byte(c[1]))), nil, Options{})
		if err != nil || !d.Complete() {
			t.Fatal(name, err)
		}
		it := d.Items[0]
		if it.Lane != Decisions || !hasReason(it.Reasons, "do not show as text") {
			t.Errorf("%s: lane %v, reasons %v", name, it.Lane, it.Reasons)
		}
	}
}

// Mutant "path segments compared without lowering case": a segment rule
// fires whatever the case of the directory name.
func TestPathSegmentsIgnoreCase(t *testing.T) {
	for p, signal := range map[string]string{
		"Auth/login.go":        "security-sensitive path",
		"pkg/SECRETS/x.yaml":   "security-sensitive path",
		"db/Migrations/001.go": "schema or wire format",
		".Claude/settings":     "agent instructions",
	} {
		lane, rs, _ := classify(Header{}, p, p, nil)
		if lane != Decisions || !hasReason(rs, signal) {
			t.Errorf("%s: lane %v, reasons %v", p, lane, rs)
		}
	}
}

// Mutant "invalid UTF-8 no longer a suspicion": an added byte that is not
// UTF-8 puts the item in Decisions, and the text shows it as \xHH.
func TestInvalidUTF8IsSuspicious(t *testing.T) {
	d, err := Build(build(t, metaHunks(t, changeset.KindHunk, "f.go", []byte("package f\n"), []byte("package f\nvar s = \"\xff\"\n"))), nil, Options{})
	if err != nil || !d.Complete() {
		t.Fatal(err)
	}
	it := d.Items[0]
	if it.Lane != Decisions || !hasReason(it.Reasons, "do not show as text") {
		t.Errorf("lane %v, reasons %v", it.Lane, it.Reasons)
	}
	if !strings.Contains(Text(it.Lines()), `\xFF`) {
		t.Errorf("the invalid byte is not escaped:\n%s", Text(it.Lines()))
	}
}

// Class: a letter of another script inside a word is escaped and is a
// suspicion, in either direction; words of one script are shown as they
// are and are not suspicious.
func TestMixedScriptWords(t *testing.T) {
	for _, c := range []struct {
		in, want string
		odd      bool
	}{
		{"\"аdmin\"", `"\u{430}dmin"`, true},     // Cyrillic а in a Latin word
		{"Москва", "Москва", false},              // one script
		{"Mоsкva", `M\u{43E}s\u{43A}va`, true},   // Latin word, two Cyrillic letters
		{"Мoсква", `М\u{6F}сква`, true},          // Cyrillic word, one Latin o
		{"αβγ x_1", "αβγ x_1", false},            // separate words
		{"pаypal.com", `p\u{430}ypal.com`, true}, // look-alike host
		{"café naïve", "café naïve", false},      // Latin with accents
		{"x2а", `x2\u{430}`, true},               // digits do not split a word
		{"日本語のAPI", "日本語のAPI", false},            // Han, kana and Latin: ordinary writing
		{"aαβ", `\u{61}αβ`, true},                // Greek word, one Latin a
		{"abαβ", `ab\u{3B1}\u{3B2}`, true},       // a tie goes to Latin
	} {
		if got := escape(c.in); got != c.want {
			t.Errorf("escape(%q) = %q, want %q", c.in, got, c.want)
		}
		ex := []Excerpt{{Kind: changeset.KindHunk, Parts: []Part{{Lines: true, New: []byte(c.in + "\n")}}}}
		lane, rs, _ := classify(Header{}, "zq/n.txt", "zq/n.txt", ex)
		if c.odd != (lane == Decisions && hasReason(rs, "look-alike")) {
			t.Errorf("%q: lane %v, reasons %v", c.in, lane, rs)
		}
	}
}

// Evidence shows what the rule matched, wherever it is on the line, and
// stays short.
func TestEvidenceIsAWindowAroundTheMatch(t *testing.T) {
	for _, line := range []string{
		strings.Repeat("é", 200) + " os.RemoveAll(home)",
		"os.RemoveAll(home) " + strings.Repeat("b", 300),
		strings.Repeat("a", 100) + " os.RemoveAll(home) " + strings.Repeat("ü", 100),
	} {
		got := lineWith([]byte("x\n"+line+"\ny\n"), "os.RemoveAll")
		if !strings.Contains(got, "os.RemoveAll") || len(got) > 100 || !strings.HasSuffix(got, "…") && !strings.HasSuffix(got, "(home)") {
			t.Errorf("evidence %q", got)
		}
		if !strings.Contains(got, "…") {
			t.Errorf("a cut line is not marked: %q", got)
		}
	}
	if got := lineWith([]byte("short os.Remove(x)\n"), "os.Remove("); got != "short os.Remove(x)" {
		t.Errorf("short line: %q", got)
	}
}

// R22.2, R23: the first row names the base and its source, and no proof
// word is said of any base (ruling R81).
func TestBaseRowNamesTheSource(t *testing.T) {
	mk := func(base changeset.Rev) *Doc {
		cs := metaHunks(t, changeset.KindHunk, "a.go", []byte("package a\n"), []byte("package a\n\nvar v = 1\n"))
		cs.Base = base
		d, err := Build(build(t, cs), nil, Options{})
		if err != nil || !d.Complete() {
			t.Fatal(err, d.Complete())
		}
		return d
	}
	id := strings.Repeat("c", 40)
	repo := mk(changeset.Rev{Spec: "main", ID: id, Tree: strings.Repeat("d", 40), ByName: true, Source: changeset.SourceRepository})
	none := mk(changeset.Rev{Tree: "base1"})
	for _, c := range []struct {
		d    *Doc
		want []string
	}{
		{repo, []string{"source=B", "as far as the repository is honest", "spec=main was resolved through refs", "outside the claim"}},
		{none, []string{"source=none", "no source stated"}},
	} {
		text := Text(RowLines(c.d.Rows[0]))
		if _, ok := c.d.Rows[0].(*BaseRow); !ok {
			t.Fatalf("first row %T", c.d.Rows[0])
		}
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Errorf("base row lacks %q:\n%s", w, text)
			}
		}
		if strings.Contains(strings.ToLower(text), "prove") || strings.Contains(text, "complete") {
			t.Errorf("base row says a proof word:\n%s", text)
		}
	}
}

// A FileStore refuses what is not a regular file at its path, a symlink to
// a FIFO included, at once and without blocking.
func TestFileStoreRefusesNonRegularFiles(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("mkfifo:", err)
	}
	link := filepath.Join(dir, "marks.json")
	if err := os.Symlink(fifo, link); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{fifo, link, sub} {
		done := make(chan error, 1)
		go func() {
			_, err := NewFileStore(p).Marks("s")
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: read as a store", p)
			}
		case <-time.After(2 * time.Second):
			t.Errorf("%s: Marks blocked", p)
			if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				w.Close()
			}
			<-done
		}
	}
	// A missing file is still an empty store.
	if m, err := NewFileStore(filepath.Join(dir, "none.json")).Marks("s"); err != nil || len(m) != 0 {
		t.Errorf("missing file: %v %v", m, err)
	}
}
