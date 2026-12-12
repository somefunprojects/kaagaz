package goplsclient

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// querySnapshot holds the open buffers' text as sent to gopls when a request was written.
type querySnapshot struct {
	openBuffers map[string]string
}

type diskText struct {
	text string
	ok   bool
}

// byteOffsetToUTF16 converts a UTF-8 byte offset within line into a UTF-16 code unit offset.
// Out-of-range offsets clamp to [0, len(line)], and mid-rune offsets stop at the rune start.
func byteOffsetToUTF16(line string, byteOffset int) int {
	if byteOffset <= 0 {
		return 0
	}
	if byteOffset > len(line) {
		byteOffset = len(line)
	}
	u16 := 0
	for i := 0; i < len(line); {
		r, size := utf8.DecodeRuneInString(line[i:])
		if i+size > byteOffset {
			break
		}
		if r > 0xFFFF {
			u16 += 2
		} else {
			u16++
		}
		i += size
	}
	return u16
}

// utf16ToByteOffset converts a UTF-16 code unit offset within line into a UTF-8 byte offset.
// Out-of-range or mid-surrogate offsets clamp to valid rune boundaries within [0, len(line)].
func utf16ToByteOffset(line string, utf16Col int) int {
	if utf16Col <= 0 {
		return 0
	}
	i := 0
	u16 := 0
	for i < len(line) && u16 < utf16Col {
		r, size := utf8.DecodeRuneInString(line[i:])
		w := 1
		if r > 0xFFFF {
			w = 2
		}
		if u16+w > utf16Col {
			break
		}
		u16 += w
		i += size
	}
	return i
}

// lineAt returns the zero-based line from text with any trailing '\r' stripped.
func lineAt(text string, line int) (string, bool) {
	if line < 0 {
		return "", false
	}
	start := 0
	for cur := 0; ; cur++ {
		idx := strings.IndexByte(text[start:], '\n')
		if cur == line {
			end := len(text)
			if idx >= 0 {
				end = start + idx
			}
			return strings.TrimSuffix(text[start:end], "\r"), true
		}
		if idx < 0 {
			return "", false
		}
		start += idx + 1
	}
}

// convertLocation turns a gopls location into byte columns, against the open buffer's text in
// the request's snapshot or else the file's bytes on disk now. Every result is trusted only if
// the converted range is exactly the identifier name, whole (R64a): this also rejects answers
// about another identifier when the query position was converted against text gopls did not
// hold. Otherwise, or with no range, the UTF-16 columns come back with ColumnsUnconverted.
// ok is false when the URI is not a local file path.
func convertLocation(snap *querySnapshot, cache map[string]diskText, loc lspLocation, name string) (Location, bool) {
	absPath, err := URIToPath(loc.URI)
	if err != nil {
		return Location{}, false
	}
	out := Location{
		Path:               absPath,
		Line:               loc.Range.Start.Line,
		Col:                loc.Range.Start.Character,
		EndLine:            loc.Range.End.Line,
		EndCol:             loc.Range.End.Character,
		ColumnsUnconverted: true,
	}
	if loc.NoRange || name == "" {
		return out, true
	}
	txt, open := snap.openBuffers[absPath]
	if !open {
		entry, cached := cache[absPath]
		if !cached {
			raw, err := diskguard.ReadFile(absPath)
			entry = diskText{text: string(raw), ok: err == nil}
			cache[absPath] = entry
		}
		if !entry.ok {
			return out, true
		}
		txt = entry.text
	}
	startLine, okStart := lineAt(txt, out.Line)
	endLine, okEnd := lineAt(txt, out.EndLine)
	if !okStart || !okEnd {
		return out, true
	}
	col, endCol := utf16ToByteOffset(startLine, out.Col), utf16ToByteOffset(endLine, out.EndCol)
	if name == anyIdent {
		if name = identAt(startLine, col); name == "" {
			return out, true
		}
	}
	if out.Line != out.EndLine || !isWholeIdent(startLine, col, endCol, name) {
		return out, true
	}
	out.Col, out.EndCol, out.ColumnsUnconverted = col, endCol, false
	return out, true
}

// identAt returns the Go identifier in line that covers byte col or ends at it, or "".
func identAt(line string, col int) string {
	col = min(max(col, 0), len(line))
	start, end := col, col
	for start > 0 {
		r, size := utf8.DecodeLastRuneInString(line[:start])
		if !isIdentRune(r) {
			break
		}
		start -= size
	}
	for end < len(line) {
		r, size := utf8.DecodeRuneInString(line[end:])
		if !isIdentRune(r) {
			break
		}
		end += size
	}
	return line[start:end]
}

// isWholeIdent reports whether line[col:end] is name and no identifier rune touches it.
// anyIdent, as a location's expected name: whatever one identifier its
// range holds (Implementation).
const anyIdent = "\x00any"

func isWholeIdent(line string, col, end int, name string) bool {
	if end < col || line[col:end] != name {
		return false
	}
	before, _ := utf8.DecodeLastRuneInString(line[:col])
	after, _ := utf8.DecodeRuneInString(line[end:])
	return !isIdentRune(before) && !isIdentRune(after)
}

func isIdentRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
