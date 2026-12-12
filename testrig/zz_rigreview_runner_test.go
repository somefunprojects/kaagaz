package testrig

// Rig review (2026-11-20): can a scenario be green while it proves nothing?
// Each test here plays a small scenario against a recording testing.TB and
// says what the runner did with it. Those marked HOLE fail today.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// recTB is a testing.TB that records a failure instead of failing.
type recTB struct {
	testing.TB
	mu     sync.Mutex
	failed bool
	msgs   []string
}

type recStop struct{}

func (r *recTB) note(s string) {
	r.mu.Lock()
	r.failed, r.msgs = true, append(r.msgs, s)
	r.mu.Unlock()
}
func (r *recTB) Helper()                   {}
func (r *recTB) Errorf(f string, a ...any) { r.note(fmt.Sprintf(f, a...)) }
func (r *recTB) Error(a ...any)            { r.note(fmt.Sprint(a...)) }
func (r *recTB) Fatalf(f string, a ...any) { r.note(fmt.Sprintf(f, a...)); panic(recStop{}) }
func (r *recTB) Fatal(a ...any)            { r.note(fmt.Sprint(a...)); panic(recStop{}) }
func (r *recTB) Logf(string, ...any)       {}

// play runs a scenario text as a file named name.txt in a directory of its
// own and reports whether the runner failed it, and with what.
func play(t *testing.T, name, text string, o Options) (failed bool, msg string, dir string) {
	t.Helper()
	dir = t.TempDir()
	path := filepath.Join(dir, name+".txt")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := &recTB{TB: t}
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(recStop); !ok {
					panic(r)
				}
			}
		}()
		Run(rec, path, o)
	}()
	return rec.failed, strings.Join(rec.msgs, "\n"), dir
}

const rigFile = "\n-- a.txt --\nfoo bar\nsecond\n"

// The recorder itself: a false expectation is a failure (so that the tests
// below mean something).
func TestZZRigReviewRecorderSeesAFailure(t *testing.T) {
	failed, msg, _ := play(t, "x", "editor a.txt\nexpect line 1 == nope\n"+rigFile, Options{})
	if !failed || !strings.Contains(msg, "want line 1") {
		t.Fatalf("a false expectation did not fail the scenario: %q", msg)
	}
	if failed, msg, _ := play(t, "x", "editor a.txt\nexpect line 1 == \"foo bar\"\n"+rigFile, Options{}); failed {
		t.Fatalf("a true expectation failed: %s", msg)
	}
}

// HOLE: a scenario without a single step is green. A file whose first line
// is a section header ("-- a.txt --" pasted above the script, or a script
// that was cut) parses into zero lines and passes.
func TestZZRigReviewScenarioWithoutStepsIsNotGreen(t *testing.T) {
	for name, text := range map[string]string{
		"empty file":                     "",
		"comments only":                  "# to be written\n",
		"the script fell into a section": "-- a.txt --\nfoo\neditor a.txt\nexpect line 1 == nope\n",
	} {
		if failed, _, _ := play(t, "x", text, Options{}); !failed {
			t.Errorf("%s: a scenario with no steps passed", name)
		}
	}
}

// HOLE: a scenario that opens, types and clicks but never expects, waits
// for or compares anything is green whatever the editor does.
func TestZZRigReviewScenarioWithoutAnyExpectationIsNotGreen(t *testing.T) {
	failed, _, _ := play(t, "x", "editor a.txt\ntype \"hello\"\nkey cmd-z\nclick 0:9\n"+rigFile, Options{})
	if !failed {
		t.Error("a scenario that asserts nothing passed")
	}
}

// HOLE: "frame-is NAME rows A-B" with rows (or columns) outside the grid
// compares an empty region: -update writes a golden file holding only the
// legend line, and from then on the step matches any frame at all.
func TestZZRigReviewFrameIsOfNothingIsRefused(t *testing.T) {
	for _, region := range []string{"rows 50-60", "rows 3-1", "cols 500-600"} {
		text := "size 40 6\neditor a.txt\nframe-is shot " + region + "\n" + rigFile
		failedU, _, dir := play(t, "x", text, Options{Update: true})
		golden, _ := os.ReadFile(filepath.Join(dir, "frames", "x", "shot.txt"))
		path := filepath.Join(dir, "x.txt")
		// the same scenario, with the editor's text changed entirely
		changed := strings.Replace(text, "foo bar\nsecond\n", "EVERYTHING IS DIFFERENT\n", 1)
		if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
			t.Fatal(err)
		}
		rec := &recTB{TB: t}
		func() {
			defer func() { recover() }()
			Run(rec, path, Options{})
		}()
		if !failedU && !rec.failed {
			t.Errorf("frame-is %s: -update wrote a golden of %d bytes (%q) and a frame of entirely different text matches it",
				region, len(golden), golden)
		}
	}
}

// HOLE: expectations that hold of anything are accepted: "~" with an empty
// value contains-matches every string.
func TestZZRigReviewExpectationThatAlwaysHoldsIsRefused(t *testing.T) {
	for _, step := range []string{
		`expect text ~ ""`,
		`expect row 0 ~ ""`,
		`wait status ~ ""`,
		`expect frame ~ @empty`,
	} {
		failed, _, _ := play(t, "x", "editor a.txt\n"+step+"\n"+rigFile+"-- @empty --\n", Options{})
		if !failed {
			t.Errorf("%s: passed; it holds of every editor", step)
		}
	}
}

// HOLE: numbers that do not parse are read as zero without a word:
// "frame many" builds no frame and "frame 1 2" one. Each must be an error,
// as a typo in a command is.
func TestZZRigReviewBadNumbersAreErrors(t *testing.T) {
	for _, step := range []string{"frame many", "frame 1 2", "expect line one == \"foo bar\""} {
		failed, _, _ := play(t, "x", "editor a.txt\n"+step+"\nexpect line 1 == \"foo bar\"\n"+rigFile, Options{})
		if !failed {
			t.Errorf("%q: accepted", step)
		}
	}
}

// HOLE (flake): gutter-marks fails about one run in ten alone and more
// under load, at "agent run 1" after "key cmd-enter / wait idle": "wait
// idle" returns before the sent batch has reached the stand-in agent
// (README: "wait idle waits for saves, review reloads and sends"). With
// Go's test cache on in scripts/check fast, one lucky pass is then shown
// as PASS until a file changes. Thirty runs must all pass.
func TestZZRigReviewGutterMarksIsNotFlaky(t *testing.T) {
	path := filepath.Join("..", "testdata", "scenarios", "gutter-marks.txt")
	var mu sync.Mutex
	var fails []string
	t.Run("runs", func(t *testing.T) {
		for i := 0; i < 30; i++ {
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()
				rec := &recTB{TB: t}
				func() {
					defer func() {
						if r := recover(); r != nil {
							if _, ok := r.(recStop); !ok {
								panic(r)
							}
						}
					}()
					Run(rec, path, Options{})
				}()
				if rec.failed {
					first, _, _ := strings.Cut(strings.Join(rec.msgs, "\n"), "\nframe:")
					mu.Lock()
					fails = append(fails, first)
					mu.Unlock()
				}
			})
		}
	})
	if len(fails) > 0 {
		t.Errorf("gutter-marks failed %d of 30 runs; first:\n%s", len(fails), fails[0])
	}
}

// Guard: every file under testdata/scenarios is either played by
// TestScenarios (NAME.txt at the top), the README, or a golden frame that
// some scenario's frame-is names. A scenario saved as NAME.scn or in a
// subdirectory, and a golden nobody compares with, would otherwise sit
// there looking like coverage.
func TestZZRigReviewEveryScenarioFileIsUsed(t *testing.T) {
	root := filepath.Join("..", "testdata", "scenarios")
	used := map[string]bool{filepath.Join(root, "README.md"): true}
	tops, _ := filepath.Glob(filepath.Join(root, "*.txt"))
	frameIs := regexp.MustCompile(`(?m)^\s*frame-is\s+(\S+)`)
	for _, f := range tops {
		used[f] = true
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		sc, err := ParseText(f, string(data))
		if err != nil {
			t.Errorf("%v", err)
			continue
		}
		asserts := 0
		for _, l := range sc.Lines {
			switch l.Words[0] {
			case "expect", "wait", "frame-is":
				asserts++
			}
		}
		if len(sc.Lines) == 0 || asserts == 0 {
			t.Errorf("%s: %d steps, %d expectations: it proves nothing", f, len(sc.Lines), asserts)
		}
		// a step that fell into a section is a file's text, not a step
		for name, body := range sc.Sections {
			if m := regexp.MustCompile(`(?m)^(expect|wait|frame-is) \S+.*$`).FindString(body); m != "" {
				t.Errorf("%s: section %q holds what looks like a step, which never runs: %q", f, name, m)
			}
		}
		for _, m := range frameIs.FindAllStringSubmatch(string(data), -1) {
			used[filepath.Join(root, "frames", sc.Name, m[1]+".txt")] = true
		}
	}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !used[p] {
			t.Errorf("%s: no test plays or compares this file", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
