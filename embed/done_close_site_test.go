package embed

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDoneHasOneCloseSite: Done (e.done) is closed in one place, Close's
// waiter, after every step that decides Err (R111); e.released, which
// gates it, and Close's work's finished likewise have one close each. A
// second close site is how Done came to close before Err was decided.
func TestDoneHasOneCloseSite(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]*regexp.Regexp{
		"e.done":     regexp.MustCompile(`close\(\s*e\.done\s*\)`),
		"e.released": regexp.MustCompile(`close\(\s*e\.released\s*\)`),
		"finished":   regexp.MustCompile(`close\(\s*finished\s*\)`),
	}
	got := map[string][]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for name, re := range want {
			for range re.FindAllIndex(b, -1) {
				got[name] = append(got[name], f)
			}
		}
	}
	for name := range want {
		if len(got[name]) != 1 {
			t.Errorf("close(%s) at %d sites %v, want exactly 1 (Done closes in one place, after every completion step)", name, len(got[name]), got[name])
		}
	}
	// and Done's one close is in the waiter, which closes it only after
	// awaitDone (sealAndSay included) returned
	b, _ := os.ReadFile("embed.go")
	if !regexp.MustCompile(`defer close\(e\.done\)[\s\S]{0,200}e\.awaitDone\(finished\)`).Match(b) {
		t.Error("close(e.done) is not the waiter's, deferred around awaitDone")
	}
}
