package testrig

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the expected frames of the scenarios from what they paint")

// TestScenarios plays every file in testdata/scenarios, in parallel.
// One: go test ./testrig -run 'TestScenarios/NAME'.
func TestScenarios(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "testdata", "scenarios", "*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no scenarios found")
	}
	// every file at the top is played, or is the README or the goldens'
	// directory: a scenario saved under another name would look like
	// coverage and never run (TestZZRigReviewEveryScenarioFileIsUsed checks
	// the goldens)
	entries, err := os.ReadDir(filepath.Join("..", "testdata", "scenarios"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch name := e.Name(); {
		case e.IsDir() && name == "frames", !e.IsDir() && (name == "README.md" || strings.HasSuffix(name, ".txt")):
		default:
			t.Errorf("testdata/scenarios/%s is not a scenario (NAME.txt), the README or frames/: nothing plays it", name)
		}
	}
	t.Logf("%d scenarios", len(files))
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".txt")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			Run(t, f, Options{Update: *update})
		})
	}
}

func TestParse(t *testing.T) {
	sc, err := ParseText("x.txt", "# comment\nkey cmd-k x2\ntype \"a\\tb\" plain\n-- f.go --\npackage f\n-- @v2 --\nx\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Lines) != 2 || sc.Lines[1].Words[1] != "a\tb" || sc.Lines[1].Words[2] != "plain" {
		t.Fatalf("lines: %+v", sc.Lines)
	}
	if sc.Sections["f.go"] != "package f\n" || sc.Sections["@v2"] != "x\n" {
		t.Fatalf("sections: %q", sc.Sections)
	}
}

func TestChords(t *testing.T) {
	for _, s := range []string{"cmd-k", "shift-down", "cmd-shift-z", "enter", "cmd-2", "alt-left", "f2"} {
		if _, err := parseChord(s); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, s := range []string{"hyper-k", "nosuchkey"} {
		if _, err := parseChord(s); err == nil {
			t.Errorf("%s parsed", s)
		}
	}
}
