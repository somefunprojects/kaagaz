package agentport

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
)

// RenderOptions tunes Render.
type RenderOptions struct {
	// Root is the directory the agent resolves paths against, if known.
	Root string
}

var langs = map[string]string{
	".go": "go", ".py": "python", ".js": "js", ".jsx": "jsx", ".ts": "ts", ".tsx": "tsx",
	".rs": "rust", ".c": "c", ".h": "c", ".cc": "cpp", ".cpp": "cpp", ".hpp": "cpp",
	".java": "java", ".kt": "kotlin", ".swift": "swift", ".rb": "ruby", ".sh": "sh",
	".md": "markdown", ".json": "json", ".yaml": "yaml", ".yml": "yaml", ".toml": "toml",
	".html": "html", ".css": "css", ".sql": "sql", ".proto": "proto",
}

// Every value that Render puts into a prompt goes through attr (attribute
// values), esc (notes), token (ids), codeSpan (the root, in prose), ask (a
// comment's body) or block (text that must map back to its bytes), and
// through nothing else: no value is written raw. Each context has one
// escaping contract, the one a standard reader of that context applies
// (DECISIONS 15): HTML character references in attributes, CommonMark in
// prose and fences, Go string literals where it says so. No reader needs a
// rule private to this renderer, except "<\" before the prompt's own tag
// names, which the preamble explains whenever it is used.

// ownTags matches the start of anything that looks like one of the prompt's
// own tags, opening or closing, with any backslashes already after its "<".
// Escaping adds one backslash after the "<"; reading back removes one. That
// is a bijection, so quotes and comment bodies map back to their bytes even
// when they hold "<\/ask>" themselves. Nothing in the editor reads a prompt
// back; the reader is the agent (told so by the preamble) and the test
// parser promptread_test.go, which has its own unOwnTags.
var ownTags = regexp.MustCompile(`(?i)<(\\*/?)(ask|comment|review|thread|now|code_as_commented|my_edits_since_last_turn|how_to_answer)\b`)

var attrEntities = strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;")

// Markers: lines of the prompt that say how to read the value next to them.
// They are the renderer's words, never a value's, and each stands where no
// value can (see DECISIONS 13).
const (
	markNoEOL   = "[no line break at the end]"
	markCRLF    = "[line breaks in the file are CR LF; shown here as plain line breaks]"
	markGo      = "[written as Go string literals, one per line, to be joined: it holds characters not shown as is]"
	markCutForm = "[%d bytes not shown]"
	// markBase stands before the quote of a comment on removed lines
	// (comments.Item.Base): the attribute base names the base version.
	markBase = "[on lines the change removed: quote and lines are of the file as in the base named above]"
	// markBaseUnchecked is markBase's version of the unchecked note.
	markBaseUnchecked = "[the base was not open in the editor; position not checked]"
	// markBaseNow is markBase for a comment whose lines= are of another base
	// than the one commented on (comments.Item.NowBase): now_base_id.
	markBaseNow = "[on removed lines: quote and was_lines are of base_id; lines are of now_base_id]"
	// markBaseLost is the orphaned note of a comment on removed lines: it is
	// the base shown now that lacks the quote; the agent's files are not
	// where to look for removed code.
	markBaseLost = "[not found (%s) in the base the review shows now; quote and was_lines are of base_id]"
)

// markSince is the note of comments.ChangedSince, in both forms.
const markSince = "[changed since the comment was written, or unreadable: quote and lines are as they were then]"

// renderer is one Render call: the text and what its preamble must explain.
type renderer struct {
	w       strings.Builder
	escaped bool // some value had "<" before one of the prompt's own tag names
	goAttr  bool // some attribute has a name_go companion (attr)
}

// tags escapes the prompt's own tags in s (see ownTags).
func (r *renderer) tags(s string) string {
	out := ownTags.ReplaceAllString(s, `<\$1$2`)
	if out != s {
		r.escaped = true
	}
	return out
}

// esc makes s safe on one line of prose: runs of white space become one
// space, other unsafe runes are escaped for show (display.SafeLine), and
// the prompt's own tags get their backslash: notes are context, not bytes
// to map back. Text that is not valid UTF-8 has the bad bytes replaced by
// U+FFFD.
func (r *renderer) esc(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	return r.tags(display.SafeLine(strings.Join(strings.Fields(s), " ")))
}

// attrText writes s as a double-quoted attribute value that any HTML reader
// (Go's html.UnescapeString, a browser, Python's html.unescape) maps back to
// s: the markup characters become named references and every rune that is
// not safe to show (display.Unsafe: controls, line breaks and tabs
// included) a numeric one. HTML cannot carry some values: bytes that are not
// UTF-8, NUL (&#x0; reads as U+FFFD) and the C1 controls U+0080..U+009F
// (&#x80;..&#x9f; read as Windows-1252, &#x85; as "…"), which may not stand
// raw in a prompt (DECISIONS 13). Each of those is written as U+FFFD and
// exact is false: the caller then says the value's bytes another way (attr).
func attrText(s string) (text string, exact bool) {
	var b strings.Builder
	exact = true
	for i := 0; i < len(s); {
		c, n := utf8.DecodeRuneInString(s[i:])
		i += n
		switch {
		case c == utf8.RuneError && n == 1, c == 0, c >= 0x80 && c <= 0x9f:
			b.WriteRune(utf8.RuneError)
			exact = false
		case c == '&' || c == '"' || c == '<' || c == '>':
			b.WriteString(attrEntities.Replace(string(c)))
		case display.Unsafe(c):
			fmt.Fprintf(&b, "&#x%x;", c)
		default:
			b.WriteRune(c)
		}
	}
	return b.String(), exact
}

// attr writes the attribute name="v". When HTML cannot carry v exactly
// (attrText), a second attribute name_go="..." follows that holds v as the
// inside of a Go interpreted string literal (goLiteral without its quotes),
// itself written as an attribute value: strconv.Unquote of `"` + the HTML
// reading + `"` gives v's bytes. The preamble explains it when it is used.
func (r *renderer) attr(name, v string) string {
	text, exact := attrText(v)
	out := " " + name + `="` + text + `"`
	if !exact {
		r.goAttr = true
		lit := goLiteral(v)
		lit, _ = attrText(lit[1 : len(lit)-1])
		out += " " + name + `_go="` + lit + `"`
	}
	return out
}

// codeSpan writes s as a CommonMark code span, which every Markdown reader
// shows as its bytes: a backtick run longer than any inside, and a space
// inside each end when s starts or ends with a backtick or with spaces at
// both ends (a reader strips one space from each end then). s must hold no
// line break (a reader turns it into a space).
func codeSpan(s string) string {
	run, longest := 0, 0
	for _, c := range s {
		if c == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	tick := strings.Repeat("`", longest+1)
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") ||
		len(s) > 1 && s[0] == ' ' && s[len(s)-1] == ' ' && strings.Trim(s, " ") != "" {
		s = " " + s + " "
	}
	return tick + s + tick
}

// rootLine is the preamble's sentence that names the root, on a line of its
// own (a root may be longer than maxOwnLine; it is not cut). The root
// stands as a code span when every rune of it shows as itself and it holds
// nothing that reads as one of the prompt's own tags; otherwise as a Go
// string literal in a code span, and the sentence says so. Either way it is
// never written with entities: prose is read by Markdown's rules, not HTML's.
func rootLine(root string) string {
	shown := utf8.ValidString(root) && !ownTags.MatchString(root)
	for _, c := range root {
		shown = shown && !display.Unsafe(c)
	}
	if shown {
		return "Paths are relative to " + codeSpan(root) + ".\n"
	}
	return "Paths are relative to the directory written as this Go string literal: " + codeSpan(goLiteral(root)) + ".\n"
}

// token returns an id as it may be printed: itself if it has the form of an
// id (comments.ValidID), otherwise a stand-in made from its hash, so that an
// id from a foreign sidecar cannot carry text into the prompt.
func token(id string) string {
	if comments.ValidID(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "invalid-id-" + hex.EncodeToString(sum[:4])
}

// form is how a text that must map back to its bytes is written.
type form int

const (
	asIs     form = iota // every rune shows as itself (line breaks and tabs are kept)
	asLF                 // as is once its CR LF line breaks are written as LF
	asGoStrs             // Go string literals, one per line of the text
)

// formOf chooses the form that writes all of parts: as is when every rune
// is safe to show or a line break or a tab; as LF when, in addition, every
// CR is part of a CR LF and every LF part of one; otherwise Go literals.
// Nothing written as is or as LF holds a control character other than line
// break and tab, so the text route can hand it to a terminal (DECISIONS 13).
func formOf(parts ...string) form {
	cr, bareLF := false, false
	for _, s := range parts {
		if !utf8.ValidString(s) {
			return asGoStrs
		}
		for i, c := range s {
			switch {
			case c == '\r':
				if i+1 >= len(s) || s[i+1] != '\n' {
					return asGoStrs
				}
				cr = true
			case c == '\n':
				bareLF = bareLF || i == 0 || s[i-1] != '\r'
			case c == '\t':
			case display.Unsafe(c):
				return asGoStrs
			}
		}
	}
	switch {
	case cr && bareLF:
		return asGoStrs
	case cr:
		return asLF
	}
	return asIs
}

// goLiteral writes s as one Go interpreted string literal that strconv.Unquote
// reads back to s's bytes. It escapes more than strconv.Quote: every rune
// that is not safe to show, and "<", so that no literal holds a control
// character or one of the prompt's own tags.
func goLiteral(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); {
		c, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case c == utf8.RuneError && n == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteRune(c)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '<' || c < 0x80 && display.Unsafe(c):
			fmt.Fprintf(&b, `\x%02x`, c)
		case display.Unsafe(c) && c <= 0xffff:
			fmt.Fprintf(&b, `\u%04x`, c)
		case display.Unsafe(c):
			fmt.Fprintf(&b, `\U%08x`, c)
		default:
			b.WriteRune(c)
		}
		i += n
	}
	b.WriteByte('"')
	return b.String()
}

// goLines writes s as Go literals, one per line of s (each holding its line
// break), each on a line of its own.
func goLines(s string) string {
	var b strings.Builder
	for s != "" {
		i := strings.IndexByte(s, '\n') + 1
		if i == 0 {
			i = len(s)
		}
		b.WriteString(goLiteral(s[:i]) + "\n")
		s = s[i:]
	}
	return b.String()
}

// fenced writes text as a fenced code block whose fence is longer than any
// run of backticks inside it. A text that does not end with a line break is
// followed by markNoEOL; so an empty text is a block of one empty line and
// the marker.
func (r *renderer) fenced(lang, text string) {
	run, longest := 0, 0
	for _, c := range text {
		if c == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	r.w.WriteString(fence + lang + "\n" + text)
	eol := strings.HasSuffix(text, "\n")
	if !eol {
		r.w.WriteByte('\n')
	}
	r.w.WriteString(fence + "\n")
	if !eol {
		r.w.WriteString(markNoEOL + "\n")
	}
}

// block writes a text that must map back to its bytes: whole, or (when it
// was cut, total > len(head)) its head, a line saying how many bytes are
// missing, and its tail. The form is chosen over head and tail together
// and, unless as is, announced by a marker line first.
func (r *renderer) block(lang, head, tail string, total int) {
	cut := total > len(head)
	parts := []string{head}
	if cut {
		parts = append(parts, tail)
	}
	f := formOf(parts...)
	write := func(s string) {
		switch f {
		case asLF:
			r.fenced(lang, r.tags(strings.ReplaceAll(s, "\r\n", "\n")))
		case asGoStrs:
			r.fenced("", goLines(s))
		default:
			r.fenced(lang, r.tags(s))
		}
	}
	switch f {
	case asLF:
		r.w.WriteString(markCRLF + "\n")
	case asGoStrs:
		r.w.WriteString(markGo + "\n")
	}
	write(head)
	if cut {
		fmt.Fprintf(&r.w, markCutForm+"\n", total-len(head)-len(tail))
		write(tail)
	}
}

// opensBlock matches a line that a CommonMark reader takes as the start of a
// block that runs until its own end marker, not until a blank line: a code
// fence (backticks or tildes), or an HTML block of types 1 to 5 (raw text
// elements, a comment, a processing instruction, a declaration, CDATA).
// Written as is in <ask>, such a line in a comment's body would swallow the
// comments after it for any Markdown view of the prompt.
var opensBlock = regexp.MustCompile("(?im)^ {0,3}(?:`{3,}|~{3,}|<(?:!--|\\?|![A-Z]|!\\[CDATA\\[|(?:script|pre|style|textarea)(?:[\\s>]|$)))")

// ask writes a comment's body in <ask>, so that what stands between <ask>
// and </ask> maps back to its bytes (DECISIONS 13): as is on the <ask> line
// when it is plain text for a Markdown reader too; as a fenced block on the
// lines after a bare <ask> when a line of it would open a block that runs
// on (opensBlock, DECISIONS 15); as Go literals when it holds characters
// not shown as is.
func (r *renderer) ask(body string) {
	switch formOf(body) {
	case asIs:
		if opensBlock.MatchString(body) {
			r.w.WriteString("<ask>\n")
			r.fenced("", r.tags(body))
			r.w.WriteString("</ask>\n")
			return
		}
		r.w.WriteString("<ask>" + r.tags(body) + "</ask>\n")
	default:
		r.w.WriteString(markGo + "\n<ask>\n" + goLines(body) + "</ask>\n")
	}
}

// wrap writes words as lines of at most width bytes (a longer word gets a
// line of its own).
func wrap(w *strings.Builder, words []string, width int) {
	n := 0
	for _, word := range words {
		switch {
		case n == 0:
		case n+1+len(word) > width:
			w.WriteByte('\n')
			n = 0
		default:
			w.WriteByte(' ')
			n++
		}
		w.WriteString(word)
		n += len(word)
	}
	w.WriteByte('\n')
}

func lineRange(l comments.Lines) string {
	switch {
	case l.First == 0:
		return ""
	case l.First == l.Last:
		return fmt.Sprint(l.First)
	}
	return fmt.Sprintf("%d-%d", l.First, l.Last)
}

// known returns v if it is one of the values, else other: a status or a
// reason is printed only if it is one this package knows.
func known[T comparable](v, other T, values ...T) T {
	for _, x := range values {
		if v == x {
			return v
		}
	}
	return other
}

// Render turns a batch into the prompt for an agent: Text in the rich
// form, for every route but text, and Compact in the compact form, which
// the text route types by default (DECISIONS 16). The rich format is
// documented in DECISIONS.md (10, 13) and fixed by the golden files in
// testdata; readPrompt in promptread_test.go reads it back.
//
// Given a batch from comments.Book.BatchNow, items that changed since the
// batch was sealed (Item.Since) are marked changed_while_waiting, with how
// they stood when sealed.
func Render(b comments.Batch, o RenderOptions) Prompt {
	p := Prompt{Key: string(b.ID), Items: b.Items}
	r := &renderer{}
	w := &r.w
	fmt.Fprintf(w, "\n<review id=\"%s\" comments=\"%d\"", token(string(b.ID)), len(b.Items))
	if b.Note != "" {
		w.WriteString(r.attr("note", b.Note))
	}
	w.WriteString(">\n")
	seen := map[string]bool{}
	waited, removed, otherBase := false, false, false
	for _, it := range b.Items {
		p.Comments = append(p.Comments, it.Comment)
		lang := langs[strings.ToLower(path.Ext(it.Path))]
		was, now := lineRange(it.Anchor.Lines), lineRange(it.Now)
		line := it.Now.First
		if line == 0 {
			line = it.Anchor.Lines.First
		}
		// A comment on removed lines is about the base version of its
		// path, which the agent's files may not hold: no link to the file.
		if !seen[it.Path] && it.Base == nil {
			seen[it.Path] = true
			p.Files = append(p.Files, FileRef{Path: it.Path, Line: line})
		}
		status := known(it.Status, comments.Unchecked, comments.Current, comments.Moved, comments.Changed, comments.Orphaned, comments.ChangedSince)
		fmt.Fprintf(w, "\n<comment id=\"%s\"%s", token(string(it.Comment)), r.attr("file", it.Path))
		switch status {
		case comments.Current:
			fmt.Fprintf(w, " lines=\"%s\"", now)
		case comments.Moved, comments.Changed:
			fmt.Fprintf(w, " lines=\"%s\" was_lines=\"%s\"", now, was)
		default:
			fmt.Fprintf(w, " was_lines=\"%s\"", was)
		}
		w.WriteString(r.attr("status", string(status)))
		if s := it.Since; s != nil {
			waited = true
			sealed := known(s.Status, comments.Unchecked, comments.Current, comments.Moved, comments.Changed, comments.Orphaned)
			fmt.Fprintf(w, " changed_while_waiting=\"true\"%s sealed_lines=\"%s\"", r.attr("sealed_as", string(sealed)), lineRange(s.Now))
			if s.Path != it.Path {
				w.WriteString(r.attr("sealed_file", s.Path))
			}
			if it.Base != nil && s.NowBase != "" && s.NowBase != it.Base.Base {
				otherBase = true
				w.WriteString(r.attr("sealed_now_base_id", s.NowBase))
			}
			if s.Gone {
				w.WriteString(" discarded_since=\"true\"")
			}
		}
		if it.Author != comments.Human {
			w.WriteString(" author=\"agent\"")
		}
		// The lines of a comment on removed lines are of the base it was
		// checked against, which may not be the base it was made in: then
		// both are named, and the marker says which numbers are of which.
		nowOther := it.Base != nil && it.NowBase != "" && it.NowBase != it.Base.Base
		if it.Base != nil {
			fmt.Fprintf(w, " side=\"removed\"%s%s", r.attr("base", it.Base.Label), r.attr("base_id", it.Base.Base))
			if nowOther {
				otherBase = true
				w.WriteString(r.attr("now_base_id", it.NowBase))
			}
		}
		w.WriteString(">\n")
		if it.Base != nil {
			removed = true
			if nowOther {
				w.WriteString(markBaseNow + "\n")
			} else {
				w.WriteString(markBase + "\n")
			}
		}
		if it.Anchor.QuoteLen == 0 {
			w.WriteString("<code_as_commented point=\"true\"/>\n")
		} else {
			w.WriteString("<code_as_commented>\n")
			r.block(lang, it.Anchor.Quote, it.Anchor.QuoteTail, it.Anchor.QuoteLen)
			w.WriteString("</code_as_commented>\n")
		}
		switch status {
		case comments.Changed:
			fmt.Fprintf(w, "<now lines=\"%s\">\n", now)
			r.block(lang, it.NowText, it.NowTail, it.NowLen)
			w.WriteString("</now>\n")
		case comments.Orphaned:
			reason := known(it.Reason, "unknown", comments.ReasonTextDeleted, comments.ReasonQuoteNotFound, comments.ReasonQuoteAmbiguous)
			if it.Base != nil {
				fmt.Fprintf(w, markBaseLost+"\n", reason)
			} else {
				fmt.Fprintf(w, "[anchor lost (%s): find the code by the quote if it is still relevant]\n", reason)
			}
		case comments.ChangedSince:
			w.WriteString(markSince + "\n")
		case comments.Unchecked:
			if it.Since != nil && it.Since.Gone {
				w.WriteString("[the human discarded this comment in the editor after sending the review; position not checked]\n")
			} else if it.Base != nil {
				w.WriteString(markBaseUnchecked + "\n")
			} else {
				w.WriteString("[file was not open in the editor; position not checked]\n")
			}
		}
		if len(it.Notes) > 0 {
			w.WriteString("<thread>\n")
			for _, n := range it.Notes {
				who := "me"
				if n.Author == comments.Agent {
					who = "agent"
				}
				fmt.Fprintf(w, "%s: %s\n", who, r.esc(n.Text))
			}
			w.WriteString("</thread>\n")
		}
		r.ask(it.Body)
		w.WriteString("</comment>\n")
	}
	if b.EditDiff != "" {
		w.WriteString("\n<my_edits_since_last_turn>\n")
		r.block("diff", b.EditDiff, "", len(b.EditDiff))
		w.WriteString("</my_edits_since_last_turn>\n")
	}
	w.WriteString("\n<how_to_answer>\n" +
		"For each comment, make the change in the files, or if no change is right, reply.\n" +
		"A comment that asks a question gets an answer, not a change: reply, and edit nothing for it.\n" +
		"After the work, end with one line per comment, each in one of these forms, and nothing after them:\n" +
		"<comment id>: done | <short note>\n" +
		"<comment id>: reply | <answer>\n" +
		"<comment id>: declined | <why>\n")
	ids := []string{"The", "comment", "ids", "are:"}
	for i, it := range b.Items {
		sep := ","
		if i == len(b.Items)-1 {
			sep = "."
		}
		ids = append(ids, token(string(it.Comment))+sep)
	}
	wrap(w, ids, maxOwnLine)
	if b.EditDiff != "" {
		w.WriteString("The edits shown above were made by me; keep them and build on them.\n")
	}
	w.WriteString("</how_to_answer>\n</review>\n")

	// The preamble says what the body needs explained, so it is written last.
	var head strings.Builder
	head.WriteString("Review from the human, sent from the editor. Act on each comment; do not do unrelated work.\n")
	if o.Root != "" {
		head.WriteString(rootLine(o.Root))
	} else {
		head.WriteString("Paths are relative to the workspace root.\n")
	}
	head.WriteString("Line numbers are as of sending unless marked \"was\"; the quoted code is the truth,\n" +
		"lines are hints. Lines in [brackets] are the editor's notes on the text next to them.\n")
	if r.goAttr {
		head.WriteString("An attribute whose name ends in _go gives the exact bytes of the attribute before it,\n" +
			"which could not show them all, as a Go string literal without its quotes.\n")
	}
	if r.escaped {
		head.WriteString("In quoted code and comments, \"<\\\" stands for \"<\" where it would read as this\n" +
			"review's own markup; the backslash is not in the file.\n")
	}
	if removed {
		head.WriteString("A comment with side=\"removed\" is on lines the change removed, as they were in the base\n" +
			"version named by base= (base_id= is its full id).\n")
	}
	if otherBase {
		head.WriteString("now_base_id= (and sealed_now_base_id=) name the base the review showed when that base\n" +
			"is not the one commented on; lines= (and sealed_lines=) are of it.\n")
	}
	if waited {
		head.WriteString("This review waited before it could be sent. Comments marked changed_while_waiting are\n" +
			"shown as they stand now; sealed_as and sealed_lines say how they stood when the human sent it.\n")
	}
	p.Text = head.String() + w.String()
	p.Compact = RenderCompact(b, o)
	return p
}

// maxOwnLine bounds the lines made of the renderer's own words (DECISIONS 13).
// Lines that hold a value (a path, a quoted line, a comment) are as long as
// the value needs: cutting them would change the bytes.
const maxOwnLine = 100

var replyLine = regexp.MustCompile("^\\s*(?:[-*]\\s+)?`?([A-Za-z0-9_.-]+)`?\\s*:\\s*(done|reply|declined)\\s*(?:\\|\\s*(.*?))?\\s*$")

var fenceLine = regexp.MustCompile("^\\s*`{3,}\\s*$")

// ParseReplies reads the answer lines an agent was asked to end its message
// with ("c_01: done | note"). It takes only the unbroken run of such lines
// at the very end of text (blank lines and a closing code fence aside), only
// for ids in want, and leaves out any id that occurs more than once in that
// run. Replies are returned in the order of the text.
func ParseReplies(text string, want []comments.ID) []Reply {
	wanted := map[comments.ID]bool{}
	for _, id := range want {
		wanted[id] = true
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	end := len(lines)
	for end > 0 && (strings.TrimSpace(lines[end-1]) == "" || fenceLine.MatchString(lines[end-1])) {
		end--
	}
	var out []Reply
	count := map[comments.ID]int{}
	for i := end - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		m := replyLine.FindStringSubmatch(lines[i])
		if m == nil || !wanted[comments.ID(m[1])] {
			break
		}
		r := Reply{Comment: comments.ID(m[1]), Note: m[3]}
		switch m[2] {
		case "done":
			r.Outcome = comments.Edited
		case "reply":
			r.Outcome = comments.Replied
		case "declined":
			r.Outcome = comments.Declined
		}
		count[r.Comment]++
		out = append(out, r)
	}
	var kept []Reply
	for i := len(out) - 1; i >= 0; i-- {
		if count[out[i].Comment] == 1 {
			kept = append(kept, out[i])
		}
	}
	return kept
}
