// Package display makes text that came from outside the editor (an agent,
// a port, an error) safe to show: nothing in it can move or repaint a
// terminal, or reorder or hide the text around it on screen. New code that
// shows untrusted prose uses Safe; a line written to the terminal uses Logf.
//
// # What is unsafe to show (one rule, kept here)
//
// Unsafe (and UnsafeAfter, for the one case that needs the rune before) is
// the only definition in the repository of a character that must not reach
// a reader as itself. It is derived from Unicode properties, not from a
// list of code points someone remembered:
//
//   - every control (Cc), format character (Cf: bidirectional controls,
//     zero-width characters, tags, the soft hyphen, invisible operators),
//     private-use (Co), surrogate (Cs) and unassigned (Cn) code point, and
//     the line and paragraph separators (Zl, Zp);
//   - every default-ignorable code point that is not already Cf (the
//     Other_Default_Ignorable_Code_Point property: Hangul fillers, the
//     combining grapheme joiner, Khmer inherent vowels, the unassigned rest
//     of the tag block) and every variation selector;
//   - the look-alikes of the path separators "/" and "\" (solidusLike:
//     symbols that Unicode's confusables map to them, and the combining
//     solidus overlays), and (UnsafeAfter) any combining mark directly
//     after a "/" or "\", which changes the separator the reader sees.
//
// Newline and tab are controls too: whether to keep them is each escaper's
// own decision (Safe keeps both, SafeLine keeps tab). Every escaper below,
// and every line written to the terminal through Logf, decides "shown as
// itself or escaped" by this rule and adds only what its own reason for
// existing needs (reviewdoc also escapes spaces other than U+0020 and
// letters in words of mixed scripts). TestUnsafeIsTheRule checks the rule
// against the properties over every code point, and each escaper's package
// checks over every code point that it leaves no Unsafe rune raw.
//
// # The escaping family (one list, kept here)
//
// The repository has five functions that turn untrusted strings into
// something shown. They were compared in the consolidation round; none has
// the semantics of another, so none was merged, and each one's output is
// pinned by its own tests. They share the rule above, not their formats.
// Pick by what the reader must be able to do:
//
//   - display.Safe (here): prose for a person (agent messages, Delivery
//     detail, notes). Idempotent, so every boundary may apply it; not
//     injective (a backslash is kept as is); keeps newline and tab. Used
//     by agentport, comments, ui. display.SafeLine is the same with the
//     newline escaped too, for text that must stay on one line (a claim
//     line in the review pane, an argument of a log line: Logf).
//   - cmd/dtdiff printer.escape (archived at archive/cmd-dtdiff-2026-11-27
//     and removed): diff line content. Did not double the backslash, wrote
//     \u{%x} unpadded (C1 controls included).
//   - review/reviewdoc encode/escape/token (escape.go): review text, which
//     must map back to bytes (marks are on bytes): injective, and Check
//     decodes it with its own decoder. Escapes more than the rule (spaces
//     other than U+0020, the blank braille pattern, look-alikes in
//     mixed-script words, and every tab). It cannot be replaced by any of
//     the others.
//   - review/changeset quote: Go's %q, only for error messages, and only
//     when a path holds an Unsafe rune, a quote or a backslash.
//   - agentport esc/token (render.go): not display escaping; it keeps an
//     agent's prompt markup intact (entities in attributes, a backslash in
//     look-alike tags, ids by hash). The prompt goes to a program, and
//     whatever of it is shown to a person passes Safe on the way.
//
// Beside them, HexLine (hex.go) is the one hex dump: bytes that are not
// text, shown as offset, hex digits and a printable column, all printable
// ASCII. review/reviewdoc shows such bytes with it, never by a digest.
//
// review/claim builds the claim's words over any of them: each caller
// passes its own (reviewdoc token, ui SafeLine).
package display

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Unsafe reports whether r must not reach a reader as itself: see "What is
// unsafe to show" above. Newline and tab are controls, so Unsafe; an
// escaper that keeps them says so itself.
func Unsafe(r rune) bool {
	switch {
	case r < 0x20 || r == 0x7f:
		return true
	case r < 0x7f:
		return false
	case r > unicode.MaxRune:
		return true
	}
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs, unicode.Zl, unicode.Zp,
		unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) ||
		unassigned(r) || solidusLike(r)
}

// UnsafeAfter is Unsafe for r when prev is the rune shown just before it:
// a combining mark on a path separator is unsafe too, as it changes the
// separator a reader sees ("/" with U+0338 reads as another character).
// prev is 0 at the start of a text.
func UnsafeAfter(prev, r rune) bool {
	return Unsafe(r) || (prev == '/' || prev == '\\') && unicode.Is(unicode.M, r)
}

// unassigned: no general category at all (Cn), as far as this Go's Unicode
// tables know; a character newer than them is treated as unassigned.
func unassigned(r rune) bool {
	return !unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z,
		unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs)
}

// solidusLike reports the look-alikes of "/" and "\": the symbols that
// Unicode's confusables (UTS #39) map to either, their fullwidth and small
// forms, and the combining solidus overlays, which turn any character into
// one. Letters and ideographs that the confusables also list (katakana NO,
// CJK U+4E3F) are left out: they are ordinary writing, and escaping them
// would make Japanese and Chinese prose unreadable.
func solidusLike(r rune) bool {
	switch r {
	case 0x1735, 0x2041, 0x2044, 0x2215, 0x2571, 0x27cb, 0x29f8, 0x2f03, 0x3033, 0x31d3, 0xff0f, 0x1d23a, // "/"
		0x2216, 0x2572, 0x27cd, 0x29f5, 0x29f9, 0x31d4, 0xfe68, 0xff3c, 0x1d20f, 0x1d23b, // "\"
		0x0337, 0x0338, 0x20e5, 0x20eb: // overlays
		return true
	}
	return false
}

// Safe returns s with every rune that is not safe to show replaced by a
// visible escape: invalid UTF-8 bytes and control characters other than
// newline and tab as \xHH, and every other Unsafe rune (format, invisible,
// direction-changing, unassigned, a path-separator look-alike: see above)
// as \u{H..}. Everything else, newlines and tabs included, is kept.
//
// Safe is idempotent (Safe(Safe(s)) == Safe(s)), so every boundary may apply
// it without knowing whether an earlier one did. The price is that it is not
// injective: a backslash is not doubled, so an agent that writes the six
// characters `\x1b` looks the same as one that sent ESC. That is the right
// trade for prose shown to a person; text that must map back to bytes needs
// an injective encoding instead.
func Safe(s string) string { return safe(s, true) }

// SafeLine is Safe for text that must stay on one line: a newline is
// escaped too (\x0a), so nothing in s can start a line of its own (a claim
// line, a log line). Tab is kept. Also idempotent.
func SafeLine(s string) string { return safe(s, false) }

func safe(s string, lines bool) string {
	if clean(s, lines) {
		return s
	}
	const hex = "0123456789abcdef"
	var b strings.Builder
	b.Grow(len(s) + 16)
	prev := rune(0)
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n <= 1:
			b.WriteString(`\x`)
			b.WriteByte(hex[s[i]>>4])
			b.WriteByte(hex[s[i]&15])
		case r == '\t' || lines && r == '\n':
			b.WriteRune(r)
		case r < 0xa0 && Unsafe(r):
			b.WriteString(`\x`)
			b.WriteByte(hex[r>>4])
			b.WriteByte(hex[r&15])
		case UnsafeAfter(prev, r):
			b.WriteString(`\u{`)
			start := b.Len()
			for shift := 20; shift >= 0; shift -= 4 {
				d := (r >> shift) & 15
				if d != 0 || b.Len() > start || shift < 16 {
					b.WriteByte(hex[d])
				}
			}
			b.WriteByte('}')
		default:
			b.WriteString(s[i : i+n])
		}
		prev = r
		i += n
	}
	return b.String()
}

// clean reports whether safe would return s unchanged.
func clean(s string, lines bool) bool {
	prev := rune(0)
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n <= 1 || r != '\t' && !(lines && r == '\n') && UnsafeAfter(prev, r) {
			return false
		}
		prev = r
		i += n
	}
	return true
}

// Lines marks an argument of Logf that may span lines (a stack, a body
// someone typed): it passes through Safe, which keeps newlines, instead of
// SafeLine.
type Lines string

// Logf writes a line to the standard logger, like log.Printf, with every
// argument made safe after formatting: through SafeLine, or through Safe for
// a Lines. So a value from outside (a panic's value, an error naming a
// file, an agent's text) cannot move or repaint the terminal, hide or
// reorder text there, or (unless it is Lines) forge a line of the log.
// format is the caller's own constant. Every log line the editor writes
// goes through it (TestLogLinesGoThroughLogf).
func Logf(format string, args ...any) {
	logLine(sprintf(format, args))
}

// Fatalf is Logf followed by os.Exit(1).
func Fatalf(format string, args ...any) {
	logLine(sprintf(format, args))
	os.Exit(1)
}

func sprintf(format string, args []any) string {
	safe := make([]any, len(args))
	for i, a := range args {
		safe[i] = safeArg{a}
	}
	return fmt.Sprintf(format, safe...)
}

// safeArg formats its value as the verb asks, then escapes the result.
type safeArg struct{ v any }

func (a safeArg) Format(f fmt.State, verb rune) {
	if l, ok := a.v.(Lines); ok {
		io.WriteString(f, Safe(fmt.Sprintf(fmt.FormatString(f, verb), string(l))))
		return
	}
	io.WriteString(f, SafeLine(fmt.Sprintf(fmt.FormatString(f, verb), a.v)))
}
