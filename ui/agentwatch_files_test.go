package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
)

// The strip names the files a request is about (Question.Files): relative
// to the workspace when inside it, as sent otherwise, escaped, at most
// questionFiles of them and then a count.
func TestQuestionFilesName(t *testing.T) {
	root := t.TempDir()
	w := &Workspace{cfg: Config{Root: root}}
	cases := []struct {
		files []agentport.Location
		want  string
	}{
		{nil, ""},
		{[]agentport.Location{{Path: filepath.Join(root, "a.go"), Line: 21}}, "a.go:21"},
		{[]agentport.Location{{Path: "rel/b.go"}}, "rel/b.go"},
		{[]agentport.Location{{Path: filepath.Join(root, "..x", "c.go")}}, "..x/c.go"}, // inside: a name that starts with two dots
		{[]agentport.Location{{Path: filepath.Join(root, "..", "out.go"), Line: 1}}, filepath.Join(root, "..", "out.go") + ":1"},
		{[]agentport.Location{{Path: "a\nb.go"}}, `a\x0ab.go`},
		{[]agentport.Location{{Path: "1.go"}, {Path: "2.go", Line: 2}, {Path: "3.go"}, {Path: "4.go"}}, "1.go, 2.go:2, +2 more"},
	}
	for _, c := range cases {
		got := w.filesName(c.files)
		if got != c.want {
			t.Errorf("filesName(%v) = %q, want %q", c.files, got, c.want)
		}
		if strings.Contains(got, "\n") {
			t.Errorf("a newline reached the strip: %q", got)
		}
	}
}
