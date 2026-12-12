package agentport_test

import (
	"html"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
)

func zzPromptBatch(path, body string) comments.Batch {
	return comments.Batch{ID: "b_01", Items: []comments.Item{
		{Comment: "c_01", Path: path, Author: comments.Human, Status: comments.Current, Body: body,
			Anchor: anchor("x := 1\n", 3, 3), Now: comments.Lines{First: 3, Last: 3}},
		{Comment: "c_02", Path: "b.go", Author: comments.Human, Status: comments.Current, Body: "second comment",
			Anchor: anchor("y := 2\n", 7, 7), Now: comments.Lines{First: 7, Last: 7}},
	}}
}

var zzFileAttr = regexp.MustCompile(`<comment id="c_01" file="([^"]*)"`)

// Class: the fidelity parser shares a private rule with the renderer.
// render.go says an attribute value "maps back to its bytes by HTML
// unescaping", and promptread_test.go's unattr reads &#x85; as U+0085,
// "not as HTML reads some of them". Every HTML reader (Go's html package,
// browsers, Python's html.unescape) reads &#x80;..&#x9f; as Windows-1252
// (&#x85; is "…"), so a reader that does what the code comment says gets
// another path than the file's. The round-trip holds only for the
// renderer's own reader.
func TestZZReviewPromptAttrReadByHTMLReader(t *testing.T) {
	path := "dir/a\u0085b.go"
	text := agentport.Render(zzPromptBatch(path, "fix"), agentport.RenderOptions{}).Text
	m := zzFileAttr.FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no file attribute in\n%s", text)
	}
	// Amended per manager ruling: U+0085 cannot go through an attribute
	// exactly without a raw C1 control (DECISIONS 13), so the attribute may
	// differ if the prompt also carries the exact name as a Go literal in a
	// file_go attribute, or a note that it differs.
	got := html.UnescapeString(m[1])
	if got == path || strings.Contains(text, "not valid UTF-8") {
		return
	}
	if g := zzFileGoAttr.FindStringSubmatch(text); g != nil {
		if exact, err := strconv.Unquote(`"` + html.UnescapeString(g[1]) + `"`); err == nil && exact == path {
			return
		}
		t.Errorf("file_go %q does not read back as %q", g[1], path)
		return
	}
	t.Errorf("file attribute %q reads by HTML unescaping as %q, want %q, and no file_go or note carries the exact name", m[1], got, path)
}

var zzFileGoAttr = regexp.MustCompile(`<comment id="c_01" file="[^"]*" file_go="([^"]*)"`)

// Class: lossy value with no editor note. A path that is not valid UTF-8
// (legal on Linux, and in a sidecar from another machine) has its bad
// bytes replaced by U+FFFD in the attribute, with nothing saying so: the
// agent is pointed at a file name that does not exist, and quotes and
// bodies, which get a Go-literal form for exactly this, are exact while the
// path next to them is not. (TestPromptFidelityHostile skips the path for
// such values.)
func TestZZReviewPromptNonUTF8PathNotSilentlyChanged(t *testing.T) {
	path := "dir/caf\xe9.go" // Latin-1 é
	text := agentport.Render(zzPromptBatch(path, "fix"), agentport.RenderOptions{}).Text
	m := zzFileAttr.FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no file attribute in\n%s", text)
	}
	got := html.UnescapeString(m[1])
	if got != path && !strings.Contains(text, "not valid UTF-8") && !strings.Contains(text, `\xe9`) {
		t.Errorf("path %q is shown as %q with no note that it differs from the file's name", path, got)
	}
}

// Class: renderer escaping leaks into prose. The root goes into the
// preamble's free text ("Paths are relative to ...") through the attribute
// escaper, so "&", "<", '"' come out as entities in a sentence that no
// reader is told to unescape. A terminal agent reads "/home/me/R&amp;D" as
// the directory name. Only the test parser, which applies unattr there,
// gets it back.
func TestZZReviewPromptRootInProseNotEntityEscaped(t *testing.T) {
	root := "/home/me/R&D \"v2\""
	text := agentport.Render(zzPromptBatch("a.go", "fix"), agentport.RenderOptions{Root: root}).Text
	pre, _, _ := strings.Cut(text, "\n\n<review")
	if strings.Contains(pre, "relative to") && !strings.Contains(strings.Join(strings.Fields(pre), " "), root) &&
		!strings.Contains(pre, `="`+html.EscapeString(root)+`"`) {
		t.Errorf("root %q is not in the preamble as written, nor in an attribute:\n%s", root, pre)
	}
}

// commonMarkCode reports, for each line, whether a CommonMark reader puts
// it inside a fenced code block or an HTML comment block. It is an
// independent reader: it knows CommonMark's rules (backtick or tilde
// fences of 3 or more, indented up to 3 spaces, closed by a fence of the
// same character at least as long; an HTML block of type 2 from a line
// starting "<!--" to a line holding "-->"), not the renderer's.
func commonMarkCode(text string) []bool {
	open := regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
	lines := strings.Split(text, "\n")
	in := make([]bool, len(lines))
	fence, comment := "", false
	for i, l := range lines {
		switch {
		case comment:
			in[i] = true
			comment = !strings.Contains(l, "-->")
		case fence != "":
			in[i] = true
			t := strings.TrimLeft(l, " ")
			if len(l)-len(t) <= 3 && strings.HasPrefix(t, fence) &&
				strings.Trim(strings.TrimRight(t, " \t"), fence[:1]) == "" {
				fence = ""
			}
		case open.MatchString(l):
			m := open.FindStringSubmatch(l)
			if m[1][0] == '`' && strings.Contains(l[strings.Index(l, m[1])+len(m[1]):], "`") {
				continue // backtick info strings cannot hold backticks: not a fence
			}
			fence, in[i] = m[1], true
		case strings.HasPrefix(strings.TrimLeft(l, " "), "<!--") && len(l)-len(strings.TrimLeft(l, " ")) <= 3:
			in[i] = true
			comment = !strings.Contains(l[strings.Index(l, "<!--")+4:], "-->")
		}
	}
	return in
}

// Class: a comment body forges structure for a Markdown reader. Quotes are
// fenced with a fence longer than any run inside, but the <ask> body is
// written as is outside any fence. A human's comment that holds an
// unclosed fence or "<!--" (pasting part of a snippet, commenting on HTML
// or Markdown) opens a code block or HTML comment that, for any CommonMark
// view of the prompt, swallows the next comment's header and ask; the
// renderer already treats "a Markdown view hides it" as a defect
// (DECISIONS 13 e).
func TestZZReviewPromptBodyCannotSwallowNextComment(t *testing.T) {
	for _, body := range []string{
		"use this instead:\n```go\nx := 2",
		"drop the marker below\n<!-- todo",
		"note:\n~~~\nplain tildes",
	} {
		text := agentport.Render(zzPromptBatch("a.go", body), agentport.RenderOptions{}).Text
		in := commonMarkCode(text)
		for i, l := range strings.Split(text, "\n") {
			if strings.HasPrefix(l, `<comment id="c_02"`) || l == "<ask>second comment</ask>" || l == "<how_to_answer>" {
				if in[i] {
					t.Errorf("body %q: a CommonMark reader puts line %d %q inside a code block or HTML comment", body, i+1, l)
				}
			}
		}
	}
}

// The CommonMark reader above finds nothing to object to in a prompt whose
// bodies hold no fence or comment opener (it is not what fails).
func TestZZReviewPromptCommonMarkReaderControl(t *testing.T) {
	text := agentport.Render(zzPromptBatch("a.go", "fix\nthis ``` inline"), agentport.RenderOptions{}).Text
	in := commonMarkCode(text)
	for i, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "<comment ") || strings.HasPrefix(l, "<ask>") || l == "<how_to_answer>" {
			if in[i] {
				t.Fatalf("control: line %d %q read as code", i+1, l)
			}
		}
	}
}
