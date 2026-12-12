package view

// Style is a highlight class; the theme maps it to a colour.
type Style uint8

const (
	StyleText Style = iota
	StyleKeyword
	StyleString
	StyleComment
	StyleNumber
	StylePunct
	StyleMarkup // markdown markers, dimmed (R83)
	StyleCode
	StyleLink
	StyleStrike
	StyleType  // a type's name (Go: by the file's syntax)
	StyleFunc  // a function or method name, declared or called
	StyleField // a field or method selector, after "."
	numStyles
)

// Span is a styled byte range [From, To).
type Span struct {
	From, To int
	Style    Style
}

var keywords = map[string]bool{
	"break": true, "case": true, "chan": true, "const": true, "continue": true,
	"default": true, "defer": true, "else": true, "fallthrough": true, "for": true,
	"func": true, "go": true, "goto": true, "if": true, "import": true,
	"interface": true, "map": true, "package": true, "range": true, "return": true,
	"select": true, "struct": true, "switch": true, "type": true, "var": true,
	"nil": true, "true": true, "false": true, "fn": true, "let": true, "def": true,
	"class": true, "pub": true, "impl": true, "use": true, "mut": true,
}

// HighlightLine is a stateless per-line lexer standing in for tree-sitter
// highlight spans. It only exists so the paint path handles several colours
// per line. Spans cover the line contiguously. Names get the context rules
// that need no other line: a name after func, fn or def, or before "(", is
// a function; after type or class, a type; after "." (no blank), a field.
func HighlightLine(s string) []Span {
	var out []Span
	word := "" // the previous token, if it was a word
	emit := func(from, to int, st Style) {
		if from >= to {
			return
		}
		if n := len(out); n > 0 && out[n-1].Style == st && out[n-1].To == from {
			out[n-1].To = to
			return
		}
		out = append(out, Span{from, to, st})
	}
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == '/' && i+1 < len(s) && s[i+1] == '/', c == '#':
			emit(i, len(s), StyleComment)
			return out
		case c == '"' || c == '\'' || c == '`':
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' && c != '`' {
					j++
				}
				j++
			}
			j = min(j+1, len(s))
			emit(i, j, StyleString)
			i = j
		case c >= '0' && c <= '9':
			j := i
			for j < len(s) && (isIdent(s[j]) || s[j] == '.') {
				j++
			}
			emit(i, j, StyleNumber)
			i = j
		case isIdent(c):
			j := i
			for j < len(s) && isIdent(s[j]) {
				j++
			}
			st := StyleText
			switch w := s[i:j]; {
			case w == "_": // blank: plain
			case keywords[w]:
				st = StyleKeyword
			case word == "func" || word == "fn" || word == "def" || j < len(s) && s[j] == '(':
				st = StyleFunc
			case word == "type" || word == "class":
				st = StyleType
			case i >= 2 && s[i-1] == '.' && (isIdent(s[i-2]) || s[i-2] == ')' || s[i-2] == ']'):
				st = StyleField
			}
			emit(i, j, st)
			word, i = s[i:j], j
			continue
		case c < 0x80 && c != ' ' && c != '\t':
			emit(i, i+1, StylePunct)
			i++
		default:
			j := i + 1
			for j < len(s) && s[j] >= 0x80 { // keep multi-byte runes whole
				j++
			}
			emit(i, j, StyleText)
			i = j
		}
		if c != ' ' && c != '\t' {
			word = ""
		}
	}
	return out
}

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
