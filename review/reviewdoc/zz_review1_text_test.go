package reviewdoc

import (
	"fmt"
	"strings"
	"testing"
	"unicode"
)

// Review 1, the text of an item. A mark binds to the bytes; the reader
// judges the text. Line promises "bytes that are not printable text are
// escaped", Item.Lines that "every fact and byte that the ContentID covers
// is on some line", DECISIONS 12 that "anything not printable is escaped".

// Characters that draw nothing, or draw as an ordinary space, are passed
// through unescaped. The first group is not printable even by Go's own
// unicode.IsPrint (space separators other than U+0020). The second group
// has no glyph: variation selectors can carry arbitrary hidden payloads
// (256 of them, one per byte value), and the Hangul fillers are letters, so
// they are legal in identifiers.
func TestReview1_InvisibleCharactersAreNotEscaped(t *testing.T) {
	cases := []struct {
		r    rune
		name string
	}{
		{0x00A0, "NO-BREAK SPACE"},
		{0x2003, "EM SPACE"},
		{0x3000, "IDEOGRAPHIC SPACE"},
		{0x3164, "HANGUL FILLER (a letter with no glyph)"},
		{0x115F, "HANGUL CHOSEONG FILLER"},
		{0xFE01, "VARIATION SELECTOR-2"},
		{0xE0101, "VARIATION SELECTOR-18 (hidden-payload carrier)"},
		{0x034F, "COMBINING GRAPHEME JOINER"},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("U+%04X", c.r), func(t *testing.T) {
			base := tree{"a.go": []byte("package a\n\nvar limit = 10\n")}
			target := tree{"a.go": []byte("package a\n\nvar limit" + string(c.r) + " = 10\n")}
			d, err := Build(build(t, synth(t, "base1", base, target)), nil, Options{})
			if err != nil || !d.Complete() {
				t.Fatal(err, d.Complete())
			}
			var oldLine, newLine Line
			for _, l := range d.Items[0].Lines() {
				switch l.Kind {
				case LineOld:
					oldLine = l
				case LineNew:
					newLine = l
				}
			}
			if strings.ContainsRune(newLine.Text, c.r) {
				t.Errorf("%s (unicode.IsPrint: %v) is shown raw. The reader sees %q and %q: the same line twice",
					c.name, unicode.IsPrint(c.r), oldLine.Text, newLine.Text)
			}
		})
	}
}

// The text is not injective: different bytes give the same lines, because
// the marks the text adds (escapes, end-of-line symbols, the "no newline"
// note) can also be literal content. Two changes with different content
// ids then read exactly alike, so the reader cannot know which of the two
// they marked.
func TestReview1_DifferentBytesGiveTheSameText(t *testing.T) {
	for _, c := range []struct{ name, a, b string }{
		{"CRLF and a literal ␍␊", "x := 1\r\n", "x := 1␍␊\n"},
		{"zero-width space and its literal escape", "x​ := 1\n", "x\\u{200B} := 1\n"},
		{"right-to-left override and its literal escape", "x‮ := 1\n", "x\\u{202E} := 1\n"},
		{"invalid byte and its literal escape", "x\xff := 1\n", "x\\xFF := 1\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			item := func(new string) *Item {
				base := tree{"a.go": []byte("package a\n\ny := 2\n")}
				target := tree{"a.go": []byte("package a\n\n" + new)}
				d, err := Build(build(t, synth(t, "base1", base, target)), nil, Options{})
				if err != nil || !d.Complete() || len(d.Items) != 1 {
					t.Fatal(err, d.Complete(), len(d.Items))
				}
				return d.Items[0]
			}
			a, b := item(c.a), item(c.b)
			if a.Content == b.Content {
				t.Fatal("test premise: the two changes have one content id")
			}
			if ta, tb := Text(a.Lines()), Text(b.Lines()); ta == tb {
				t.Errorf("new bytes %q and %q have different content ids but identical text:\n%s", c.a, c.b, ta)
			}
		})
	}
}
