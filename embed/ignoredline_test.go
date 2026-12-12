package embed

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// R104, in the embed with base HEAD: a 10,000-file ignored folder and
// loose ignored files give no item and one line at the end of the
// review's text; a file git tracks under an ignore rule is still a change.
func TestIgnoredOneLineEmbedHead(t *testing.T) {
	root := baseRepo(t)
	baseWrite(t, root, ".gitignore", "zzbuild/\n*.zzlog\n")
	baseWrite(t, root, "kept.zzlog", "v1\n")
	baseGit(t, root, "add", "-A")
	baseGit(t, root, "add", "-f", "kept.zzlog")
	baseGit(t, root, "commit", "-q", "-m", "ignore rules")
	for i := range 10000 {
		baseWrite(t, root, fmt.Sprintf("zzbuild/d%02d/o%05d.o", i%50, i), "obj\n")
	}
	baseWrite(t, root, "a.zzlog", "log\n")
	baseWrite(t, root, "kept.zzlog", "v2\n")
	baseWrite(t, root, "a.go", strings.Replace(sample, "return 1", "return 11", 1))
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	s := r.reviewText()
	if strings.Contains(s, "zzbuild/d") || strings.Contains(s, "a.zzlog") {
		t.Errorf("the review text lists ignored files:\n%.2000s", s)
	}
	if !strings.Contains(s, "kept.zzlog") || !strings.Contains(s, "a.go") {
		t.Errorf("a real change is missing (kept.zzlog is tracked):\n%.3000s", s)
	}
	re := regexp.MustCompile(`(?m)^.*ignored paths? (is|are) not shown.*$`)
	lines := re.FindAllString(s, -1)
	if len(lines) != 1 || !strings.Contains(lines[0], "2 ignored paths are not shown") || !strings.Contains(lines[0], "zzbuild/ (folder)") || !strings.Contains(lines[0], "1 other file") {
		t.Fatalf("want one ignored line; got %q in:\n%.3000s", lines, s)
	}
	if last := strings.TrimRight(s, "\n"); !strings.HasSuffix(last, strings.TrimSpace(lines[0])) {
		t.Errorf("the ignored line is not the last line:\n%s", s[max(0, len(s)-500):])
	}
}
