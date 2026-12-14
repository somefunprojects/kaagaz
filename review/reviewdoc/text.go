package reviewdoc

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/display"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// LineKind says what a line of a row's text is.
type LineKind uint8

const (
	LineBanner LineKind = iota + 1
	LineNotice
	LineSection
	LineTitle
	LineReason
	LineNote
	LineLapsed
	// LineMeta states the facts of one excerpt (Line.Excerpt).
	LineMeta
	// LineHunk starts one part (Line.Excerpt, Line.Part).
	LineHunk
	// LineOld and LineNew show one line of a part's old or new bytes.
	LineOld
	LineNew
	// LineDigest is no longer made: a digest never stands for bytes the
	// document holds (every side is shown, as text or as a hex dump), and
	// content it does not hold has no part (Item.Unmarkable says so). The
	// kind stays so that the values of the kinds after it do not move.
	LineDigest
	LinePlaceholder
	// LineIgnored counts the ignored paths left out (IgnoredRow); it was
	// LineExcluded, at the same value.
	LineIgnored
	// LineBase names the base, its source and the claim (BaseRow).
	LineBase
	// LineWorkspace states a fact of the working tree (WorkspaceRow).
	LineWorkspace
)

// Line is one line of the text a row is shown as. Text is valid UTF-8
// without a line terminator, in the display encoding of escape.go.
type Line struct {
	Kind LineKind
	Text string
	// Excerpt and Part index Item.Excerpts and Excerpt.Parts for the
	// kinds that name them, and are -1 otherwise.
	Excerpt, Part int
	// Old is set on a LineDigest for the old side.
	Old bool
	// Hex is set on a LineOld or LineNew of a hex dump: a side of whole
	// content that is not valid UTF-8 (showAsText). Text[Prefix:] is then
	// display.HexLine(Off, the Len bytes at Off): offset, hex digits,
	// printable column. Never Exact.
	Hex bool
	// The rest is set for LineOld and LineNew. Off and Len are the source
	// line's bytes in the part's Old or New, terminator included. BaseOff
	// is the line's byte offset in the base file for a LineOld of a line
	// hunk, else -1. TargetOff is the line's byte offset in the target file
	// for a LineNew of a line hunk, else -1 (annotation, like Part.TargetOff).
	Off, Len  int
	BaseOff   int
	TargetOff int
	// Prefix is the number of bytes of Text before the content. Exact is
	// set when Text[Prefix:] is byte for byte the source line without its
	// "\n".
	Prefix int
	Exact  bool
	// Trail is set, on a line that is not Exact, when Text[Prefix:] is the
	// source line's content (its ending taken off) but for doubled
	// backslashes (\\: a backslash is the file's own visible byte), escaped
	// trailing spaces and tabs (\t, \x20) and its ending's mark (\r\n,
	// \ (no newline); never a lone \r): a drawer that draws those blanks
	// visibly (ShownBlanks), where no ending changes (Part.EndsKept), may
	// show the line as the file's own bytes (blanks.go).
	Trail bool
}

func plain(kind LineKind, text string) Line {
	return Line{Kind: kind, Text: text, Excerpt: -1, Part: -1, BaseOff: -1, TargetOff: -1}
}

func box(s State) string {
	switch s {
	case Reviewed:
		return "[x]"
	case Lapsed:
		return "[!]"
	case Unmarkable:
		return "[#]"
	}
	return "[ ]"
}

// showAsText reports whether a side of a part that is not a line hunk is
// shown as escaped lines: when it is valid UTF-8. Every other side is shown
// as a hex dump (appendHex). Both forms show every byte: no digest stands
// for bytes the document holds, whatever their size or kind (ruling R16,
// narrowed after "nothing is hidden" reopened twice). No encoding is
// guessed: UTF-16 is its bytes, a NUL or an ESC is an escape in its line.
func showAsText(b []byte) bool { return utf8.Valid(b) }

// Lines returns the text of the item: its title with the mark box, the
// reasons for its place, and every excerpt. Every fact and every byte that
// the ContentID covers is on some line: in the display encoding, or in a
// hex dump for a side of whole content that is not valid UTF-8. Content
// the change set does not hold is named, by size and SHA-256, on the
// "cannot be marked" line. Two items of one document with different
// ContentIDs have different text.
func (it *Item) Lines() []Line { return it.lines(binBytes) }

// LinesShortBinary is Lines with every binary side of a whole-content part
// (changeset.IsBinary: a NUL in the first 8000 raw bytes, git's rule) said in
// one line: its size and the first 12 hex digits of its SHA-256, in place of a
// hex dump or escaped lines of every byte. For the review read as text by
// an agent (kgz review text; ui "the review text off the frame"); the
// document's own text (Lines) still shows every byte (R16, R48).
func (it *Item) LinesShortBinary() []Line { return it.lines(binShort) }

// PaneLines is Lines without the lines of any binary side (Excerpt.BinarySide):
// what the review pane copies of a part, whose binary sides it states in
// one row (BinaryFacts). No byte of a binary side is read.
func (it *Item) PaneLines() []Line { return it.lines(binOmit) }

// How lines shows a binary side.
const (
	binBytes = iota // every byte (Lines)
	binShort        // one line, BinaryLine (LinesShortBinary)
	binOmit         // no line (PaneLines)
)

func (it *Item) lines(bin int) []Line {
	out := it.headLines()
	path := itemPath(it.OldPath, it.NewPath)
	for i := range it.Excerpts {
		e := &it.Excerpts[i]
		if m, ok := describe(e, path, len(it.Excerpts) == 1); ok {
			l := plain(LineMeta, "    "+m)
			l.Excerpt = i
			out = append(out, l)
		}
		ob, nb := e.BinarySide(true), e.BinarySide(false)
		for j, pt := range e.Parts {
			switch {
			case bin == binShort && !pt.Lines && (ob || nb || binarySide(pt.Old) || binarySide(pt.New)):
				out = appendBinaryPart(out, i, j, pt, ob || binarySide(pt.Old), nb || binarySide(pt.New))
			case bin == binOmit && !pt.Lines && (ob || nb):
				shown := pt
				if ob {
					shown.Old = nil
				}
				if nb {
					shown.New = nil
				}
				n := len(out)
				out = appendPart(out, i, j, shown)
				out[n].Text = fmt.Sprintf("    @@ whole content: -%d +%d bytes", len(pt.Old), len(pt.New)) // the head Lines has
			default:
				out = appendPart(out, i, j, pt)
			}
		}
	}
	return out
}

// NonPartLines returns the item's lines that are not part of any hunk body
// (title, tags, decls, reasons, notes, lapsed marks, and excerpt metadata).
// It does not format or escape hunk line bytes.
func (it *Item) NonPartLines() []Line {
	out := it.headLines()
	path := itemPath(it.OldPath, it.NewPath)
	for i := range it.Excerpts {
		e := &it.Excerpts[i]
		if m, ok := describe(e, path, len(it.Excerpts) == 1); ok {
			l := plain(LineMeta, "    "+m)
			l.Excerpt = i
			out = append(out, l)
		}
	}
	return out
}

func (it *Item) headLines() []Line {
	var out []Line
	t := box(it.State) + " " + it.Header.Title + "  " + it.Header.Status.String()
	if it.Header.Similarity > 0 {
		t += fmt.Sprintf(" %d%%", it.Header.Similarity)
	}
	if len(it.Header.Labels) > 0 {
		t += "  {" + escape(strings.Join(it.Header.Labels, ", ")) + "}"
	}
	out = append(out, plain(LineTitle, t))
	if it.ChangedNow {
		out = append(out, plain(LineLapsed, "    "+claim.ChangedShort))
	}
	if len(it.Tags) > 0 {
		out = append(out, plain(LineNote, "    tags: "+strings.Join(it.Tags, ", ")))
	}
	if len(it.Decls) > 0 {
		out = append(out, plain(LineNote, "    in: "+escape(strings.Join(it.Decls, ", "))))
	}
	for _, r := range it.Reasons {
		out = append(out, plain(LineReason, "    why: "+r.String()))
	}
	if it.Header.Note != "" {
		out = append(out, plain(LineNote, "    note: "+escape(it.Header.Note)))
	}
	if it.Unmarkable != "" {
		out = append(out, plain(LineNote, "    cannot be marked: "+it.Unmarkable))
	}
	for _, m := range it.Lapsed {
		how := ""
		if m.FromFold() {
			how = " " + lapsedFromFold
		}
		out = append(out, plain(LineLapsed, fmt.Sprintf("    %s %s%s (%s)",
			claim.ChangedSinceTick, m.At.UTC().Format("2006-01-02 15:04"), how, token(m.Title))))
	}
	return out
}

// describe states every fact of a change that is not in a part, as
// name=value words in a fixed order. It returns false for a plain hunk (one
// part) of the item's own path that is the item's only excerpt: it has no
// fact that the title and the part do not show.
// lapsedFromFold says why a mark recorded while its item was folded,
// before ruling R37, does not apply: the reader saw another item's text
// and this one's values, never this item's bytes (Mark.FromFold).
const lapsedFromFold = "while folded under another item's text, not from this item's bytes"

// BehindMore reports whether a view may keep line l of the item behind its
// More (R77): a reason's line (the head has the plain words), or a fact line
// that says no more than "hunk path=" and the item's own path, which the
// file's head and the part shown say. Any other fact
// (a mode, a name it came from, a detail) is never behind it.
func (it *Item) BehindMore(l Line) bool {
	return l.Kind == LineReason || l.Kind == LineMeta &&
		strings.TrimSpace(l.Text) == changeset.KindHunk.String()+" path="+token(itemPath(it.OldPath, it.NewPath))
}

func describe(e *Excerpt, itemPath string, alone bool) (string, bool) {
	if alone && e.Kind == changeset.KindHunk && len(e.Parts) == 1 && e.Path == itemPath && e.From == "" && e.OldMode == 0 && e.NewMode == 0 &&
		e.Content == 0 && e.Rule == "" && e.OldOID == "" && e.NewOID == "" && e.Detail == "" {
		return "", false
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s path=%s", e.Kind, token(e.Path))
	if e.From != "" {
		fmt.Fprintf(&b, " from=%s", token(e.From))
	}
	if e.OldMode != 0 || e.NewMode != 0 {
		fmt.Fprintf(&b, " mode=%o→%o", uint32(e.OldMode), uint32(e.NewMode))
	}
	if e.Content != 0 {
		fmt.Fprintf(&b, " content=%d(%v)", uint8(e.Content), e.Content)
	}
	if e.Rule != "" {
		fmt.Fprintf(&b, " rule=%s", token(e.Rule))
	}
	if e.OldOID != "" || e.NewOID != "" {
		fmt.Fprintf(&b, " oldblob=%s newblob=%s", token(e.OldOID), token(e.NewOID))
	}
	if e.Detail != "" {
		fmt.Fprintf(&b, " detail=%s", token(e.Detail))
	}
	return b.String(), true
}

// PartPlace is where a part is in plain words (R77), for a view that keeps
// its LineHunk ("@@ base line N (byte N): ...") behind More: "line N" of
// a line hunk (its base line, as the item's place counts), "whole file"
// for whole content.
func PartPlace(pt Part) string {
	if pt.Lines {
		return fmt.Sprintf("line %d", pt.BaseLine+1)
	}
	return "whole file"
}

func appendPart(out []Line, ei, pi int, pt Part) []Line {
	head := plain(LineHunk, "")
	head.Excerpt, head.Part = ei, pi
	if pt.Lines {
		oldN, newN := bytetext.New(pt.Old).Lines(), bytetext.New(pt.New).Lines()
		head.Text = fmt.Sprintf("    @@ base line %d (byte %d): -%d +%d lines", pt.BaseLine+1, pt.BaseOff, oldN, newN)
		out = append(out, head)
		out = appendSide(out, LineOld, ei, pi, pt.Old, pt.BaseOff)
		return appendSide(out, LineNew, ei, pi, pt.New, pt.TargetOff)
	}
	head.Text = fmt.Sprintf("    @@ whole content: -%d +%d bytes", len(pt.Old), len(pt.New))
	out = append(out, head)
	for _, side := range []struct {
		kind LineKind
		b    []byte
	}{{LineOld, pt.Old}, {LineNew, pt.New}} {
		switch {
		case len(side.b) == 0:
		case showAsText(side.b):
			out = appendSide(out, side.kind, ei, pi, side.b, -1)
		default:
			out = appendHex(out, side.kind, ei, pi, side.b)
		}
	}
	return out
}

// BytesNotShown ends the binary row (Item.BinaryFacts).
const BytesNotShown = "bytes not shown"

// BinaryFacts is the one row the review pane shows for excerpt e of the
// item in place of its fact line (describe's name=value words) and of the
// bytes of its binary sides, or false when the pane shows the excerpt as
// before:
//
//   - an excerpt with a binary side (Excerpt.BinarySide): "added · binary
//     · 12 B · mode 100644 · bytes not shown"; "removed" with its mode, or
//     "modified" with "old → new"
//     sizes (in bytes when they round alike); "text → binary" or
//     "binary → text" when one side is text, which the pane still shows as
//     text;
//   - a mode change of a file in the binary section: "mode 100644 →
//     100755" (the change set makes it an excerpt, and an item, of its
//     own).
//
// Sizes are the lengths of the bytes the item holds: nothing is read or
// hashed to say them.
func (it *Item) BinaryFacts(e int) (string, bool) {
	ex := &it.Excerpts[e]
	if ex.Kind == changeset.KindMode {
		if ex.OldMode == ex.NewMode || it.Section() != SectionBinary {
			return "", false
		}
		return ModeWords(ex.OldMode, ex.NewMode), true
	}
	ob, nb := ex.BinarySide(true), ex.BinarySide(false)
	for _, pt := range ex.Parts {
		if pt.Lines || !ob && !nb {
			continue
		}
		kind := "binary"
		switch {
		case len(pt.Old) > 0 && !ob:
			kind = "text → binary"
		case len(pt.New) > 0 && !nb:
			kind = "binary → text"
		}
		var w []string
		switch ex.Kind {
		case changeset.KindAdd:
			w = []string{"added", kind, SizeWords(len(pt.New)), fmt.Sprintf("mode %o", uint32(ex.NewMode))}
		case changeset.KindDelete:
			w = []string{"removed", kind, SizeWords(len(pt.Old)), fmt.Sprintf("mode %o", uint32(ex.OldMode))}
		default:
			o, n := SizeWords(len(pt.Old)), SizeWords(len(pt.New))
			if o == n && len(pt.Old) != len(pt.New) { // rounded alike: the bytes
				o, n = fmt.Sprintf("%d B", len(pt.Old)), fmt.Sprintf("%d B", len(pt.New))
			}
			if ex.OldKind == changeset.Huge { // over HugeBytes: its bytes are not held
				o = "not read"
			}
			if ex.NewKind == changeset.Huge {
				n = "not read"
			}
			w = []string{"modified", kind, o + " → " + n}
		}
		if ex.OldMode != 0 && ex.NewMode != 0 && ex.OldMode != ex.NewMode {
			w = append(w, ModeWords(ex.OldMode, ex.NewMode))
		}
		return strings.Join(append(w, BytesNotShown), " · "), true
	}
	return "", false
}

// ModeWords is a mode change in plain form: "mode 100644 → 100755".
func ModeWords(old, new changeset.Mode) string {
	return fmt.Sprintf("mode %o → %o", uint32(old), uint32(new))
}

// SizeWords is a size for a person: "512 B", "1.5 KB", "3.2 MB" (1024s).
func SizeWords(n int) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	case n < 1<<30:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
}

// binarySide reports whether a whole-content side is binary under the
// change set's rule (changeset.IsBinary: a NUL in the first 8000 raw bytes).
func binarySide(b []byte) bool { return changeset.IsBinary(b) }

// BinaryLine is the one line that stands for a binary side of a part in
// LinesShortBinary: "binary, N bytes, sha256 0123456789ab".
func BinaryLine(b []byte) string {
	sum := sha256.Sum256(b)
	return fmt.Sprintf("binary, %d bytes, sha256 %s", len(b), hex.EncodeToString(sum[:6]))
}

// appendBinaryPart appends a part with a binary side as its head (the same
// head as appendPart's) and each side judged alone: a binary side (ob, nb)
// is one line (BinaryLine), a text side keeps its lines as appendPart
// writes them.
func appendBinaryPart(out []Line, ei, pi int, pt Part, ob, nb bool) []Line {
	head := plain(LineHunk, "")
	head.Excerpt, head.Part = ei, pi
	if pt.Lines {
		oldN, newN := bytetext.New(pt.Old).Lines(), bytetext.New(pt.New).Lines()
		head.Text = fmt.Sprintf("    @@ base line %d (byte %d): -%d +%d lines", pt.BaseLine+1, pt.BaseOff, oldN, newN)
	} else {
		head.Text = fmt.Sprintf("    @@ whole content: -%d +%d bytes", len(pt.Old), len(pt.New))
	}
	out = append(out, head)
	for _, side := range []struct {
		kind LineKind
		sign string
		b    []byte
		off  int
		bin  bool
	}{{LineOld, "-", pt.Old, pt.BaseOff, ob}, {LineNew, "+", pt.New, pt.TargetOff, nb}} {
		switch {
		case len(side.b) == 0:
		case side.bin:
			out = append(out, Line{Kind: side.kind, Text: side.sign + BinaryLine(side.b), Excerpt: ei, Part: pi,
				Len: len(side.b), BaseOff: -1, TargetOff: -1, Prefix: 1})
		case pt.Lines:
			out = appendSide(out, side.kind, ei, pi, side.b, side.off)
		default:
			out = appendSide(out, side.kind, ei, pi, side.b, -1) // valid UTF-8: appendPart's text form
		}
	}
	return out
}

// appendSide appends one line per line of b, the old or new bytes of a
// part. fileOff is where b starts in its file (the base file for LineOld,
// the target file for LineNew), or -1 when b is not a line hunk's side.
func appendSide(out []Line, kind LineKind, ei, pi int, b []byte, fileOff int) []Line {
	sign := "-"
	if kind == LineNew {
		sign = "+"
	}
	t := bytetext.New(b)
	for i := range t.Lines() {
		line := t.Line(i)
		body := bytetext.TrimEOL(line)
		shown := encode(body, false)
		mark := ""
		switch bytetext.LineEOL(line) {
		case bytetext.CRLF:
			mark = markCRLF
		case bytetext.CR:
			mark = markCR
		case bytetext.NoEOL:
			mark = markNoEOL
		}
		l := Line{Kind: kind, Text: sign + shown + mark, Excerpt: ei, Part: pi,
			Off: t.LineStart(i), Len: len(line), BaseOff: -1, TargetOff: -1, Prefix: len(sign),
			Exact: shown == string(body) && mark == ""}
		if ts := TrailStart(body); !l.Exact && mark != markCR && ownBytes(body[:ts]) {
			l.Trail = true
		}
		switch {
		case fileOff < 0:
		case kind == LineOld:
			l.BaseOff = fileOff + l.Off
		default:
			l.TargetOff = fileOff + l.Off
		}
		out = append(out, l)
	}
	return out
}

// appendHex appends a side of whole content that is not text as a hex
// dump, display.HexWidth bytes a line, every byte of it.
func appendHex(out []Line, kind LineKind, ei, pi int, b []byte) []Line {
	sign := "-"
	if kind == LineNew {
		sign = "+"
	}
	for off := 0; off < len(b); off += display.HexWidth {
		n := min(display.HexWidth, len(b)-off)
		out = append(out, Line{Kind: kind, Text: sign + display.HexLine(off, b[off:off+n]), Excerpt: ei, Part: pi,
			Off: off, Len: n, BaseOff: -1, TargetOff: -1, Prefix: len(sign), Hex: true})
	}
	return out
}

// LapsedNow is rows with each Reviewed item of ids written as the review
// pane shows it while its open tab is not what the load read: "[!]",
// "changed since loaded" under its title, and out of its section's
// reviewed count. rows and their items are not changed. O(rows).
// It is written for the rows the ui lays out: a collapsed item's Placeholder
// is left as it is, only the header just above an item is counted down (a
// section split in two runs keeps the other header's count), and an item
// shown twice is counted out twice.
func LapsedNow(rows []Row, ids []ContentID) []Row {
	out, head := slices.Clone(rows), -1
	for i, r := range out {
		switch r := r.(type) {
		case *SectionHeader:
			head = i
		case *ItemRow:
			if r.Item.State != Reviewed || !slices.Contains(ids, r.Item.Content) {
				continue
			}
			it := *r.Item
			it.State, it.ChangedNow = Lapsed, true
			out[i] = &ItemRow{Item: &it}
			if head >= 0 && out[head].(*SectionHeader).Section == it.Section() {
				h := *out[head].(*SectionHeader)
				h.Reviewed--
				out[head] = &h
			}
		}
	}
	return out
}

// RowLines returns the text of any row.
func RowLines(r Row) []Line { return rowLines(r, false) }

// RowLinesShortBinary is RowLines with an item's binary sides in one line
// each (Item.LinesShortBinary).
func RowLinesShortBinary(r Row) []Line { return rowLines(r, true) }

func rowLines(r Row, short bool) []Line {
	switch r := r.(type) {
	case *BannerRow:
		out := []Line{plain(LineBanner, claim.NotCovered)}
		for _, p := range r.Problems {
			out = append(out, plain(LineBanner, "    ! "+escape(p)))
		}
		return out
	case *BaseRow:
		return baseLines(r)
	case *WorkspaceRow:
		var out []Line
		for _, s := range workspaceLines(r.Facts) {
			out = append(out, plain(LineWorkspace, s))
		}
		return out
	case *NoticeRow:
		var out []Line
		if r.Torn {
			out = append(out, plain(LineNotice, "the working tree changed while it was read: nothing here can count as covered"))
		}
		for _, w := range r.Warnings {
			out = append(out, plain(LineNotice, "warning: "+token(w)))
		}
		return out
	case *SectionHeader:
		return []Line{plain(LineSection, sectionLine(r))}
	case *ItemRow:
		if short {
			return r.Item.lines(binShort)
		}
		return r.Item.lines(binBytes)
	case *Placeholder:
		return []Line{plain(LinePlaceholder, fmt.Sprintf("    … %d items collapsed (%d atoms, %d reviewed, %d with a lapsed mark)", r.Count, r.Atoms, r.Reviewed, r.Lapsed))}
	case *IgnoredRow:
		return []Line{plain(LineIgnored, claim.IgnoredNotShown(r.Count, r.Groups, ignoredInLine, r.AsOf, r.RulesChanged, token))}
	case *LapsedRow:
		out := []Line{plain(LineLapsed, fmt.Sprintf("%d lapsed marks on no open item (what was marked is gone, or what replaced it is marked):", r.Count))}
		for _, m := range r.Marks {
			out = append(out, plain(LineLapsed, fmt.Sprintf("    [!] %s (%s %s)", token(m.Title), claim.ChangedSinceTick, m.At.UTC().Format("2006-01-02 15:04"))))
		}
		return out
	}
	return nil
}

// sectionLine is a SectionHeader's text: its counted items (rows not
// examined are outside the count, as in Progress), then "not done: N not
// examined" while any is shown (the pane's words); a section holding only
// such rows says that alone.
func sectionLine(r *SectionHeader) string {
	count := fmt.Sprintf("%d of %d items reviewed", r.Reviewed, r.Items)
	switch {
	case r.NotExamined > 0 && r.Items == 0:
		count = claim.NotExaminedCount(r.NotExamined)
	case r.NotExamined > 0:
		count += " · " + claim.NotExaminedCount(r.NotExamined)
	}
	return fmt.Sprintf("== %v: %s (%d atoms) ==", r.Section, count, r.Atoms)
}

// baseLines is the text of a BaseRow: the long form of review/claim (the
// one wording of the claim, shared with the editor), with
// every value written as a token.
func baseLines(r *BaseRow) []Line {
	var out []Line
	for _, l := range claim.LongForm(r.Claim(), token).Lines() {
		out = append(out, plain(LineBase, l))
	}
	// What the review promises, and what it only hints (rulings R36, R81).
	for _, l := range claim.Promises() {
		out = append(out, plain(LineBase, l))
	}
	return out
}

// workspaceLines is the text of a WorkspaceRow in the display encoding:
// WorkspaceLines with token for words and escape for prose.
func workspaceLines(f *wsfacts.Facts) []string { return WorkspaceLines(f, token, escape) }

// WorkspaceLines is the text of a WorkspaceRow: a line saying where the
// facts come from, then uncommitted work, then unpushed commits, then every
// problem, each "workspace: ..." (a known fact of work only this
// clone holds as "ONLY HERE:", a gap as "not known:"). Every string from the facts passes
// through the caller's escaping function exactly once (ruling R16): word
// for a path or a name, prose for a message. The document passes its own
// encoding (token, escape), so a path is spelled the same on its workspace
// line as on its other lines, and nothing already escaped is escaped again
// (like review/claim's forms).
func WorkspaceLines[T ~string](f *wsfacts.Facts, word, prose func(string) T) []T {
	if f == nil {
		return nil
	}
	out := []T{"workspace: facts read from the repository's index, refs and config, which the agent writes; they only add warnings"}
	if f.UncommittedKnown {
		if n := len(f.Uncommitted); n > 0 {
			more := ""
			if f.UncommittedMore {
				more = " or more"
			}
			var names T
			for i, p := range f.Uncommitted[:min(n, 10)] {
				if i > 0 {
					names += ", "
				}
				names += word(p)
			}
			if n > 10 {
				names += ", …"
			}
			out = append(out, T(fmt.Sprintf("workspace: UNCOMMITTED: %d%s paths hold work no commit has (a reset or a lost machine loses it): ", n, more))+names)
		} else {
			out = append(out, "workspace: no uncommitted work")
		}
	}
	branch := T("HEAD (detached)")
	if f.Branch != "" {
		branch = "branch " + word(f.Branch)
	}
	least := ""
	if f.AheadAtLeast {
		least = "at least "
	}
	switch {
	case f.NoUpstream:
		switch {
		case !f.UpstreamKnown:
			// Without a count none is stated: a Problem line below says
			// why, and "0 since the base" would be a guess; nor is anything
			// said not pushed that may be.
			out = append(out, "workspace: "+branch+T(" has no upstream: how many of its commits since the base no remote-tracking ref holds is not known"))
		case f.Ahead > 0:
			// Ahead counts what neither the base nor any remote-tracking
			// ref reaches (wsfacts): known to no remote this clone has
			// heard of.
			out = append(out, "workspace: NOT PUSHED: "+branch+T(fmt.Sprintf(" has no upstream: of its commits, %s%d since the base are on no remote-tracking ref", least, f.Ahead)))
		default:
			out = append(out, "workspace: "+branch+T(" has no upstream; no commit since the base is missing from the remote-tracking refs"))
		}
	case f.UpstreamKnown && f.Ahead > 0:
		out = append(out, "workspace: NOT PUSHED: "+branch+T(fmt.Sprintf(" is %s%d commits ahead of ", least, f.Ahead))+word(f.Upstream))
	case f.UpstreamKnown:
		out = append(out, "workspace: "+branch+" is not ahead of "+word(f.Upstream))
	}
	for _, p := range f.Problems {
		if slices.Contains(f.OnlyHere, p) {
			// Known, and a finding: work that only this clone holds.
			out = append(out, "workspace: ONLY HERE: "+prose(p))
			continue
		}
		out = append(out, "workspace: not known: "+prose(p))
	}
	return out
}

// Text joins lines with "\n", ending with one.
func Text(lines []Line) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

// ignoredInLine is how many groups the ignored paths' one line names.
const ignoredInLine = 4

// IgnoredGroupLines is what the IgnoredRow lists when opened (More): each
// group, one line each, at most max of them, in the display encoding.
// Nothing is read for them; they are the names the load already holds.
func IgnoredGroupLines(r *IgnoredRow, max int) []string {
	var out []string
	for i, g := range r.Groups {
		if i == max {
			out = append(out, "    "+claim.AndMore(len(r.Groups)-max, false))
			break
		}
		out = append(out, "    "+claim.IgnoredGroupText(g, token))
	}
	return out
}
