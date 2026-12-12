package testrig

// Rig review (2026-11-20): can scripts/check say PASS, or leave PASS in
// notes/CHECK.md, when it should not? The script is copied into a small
// module of its own (a passing package, a failing one) and run there.
// Tests marked HOLE fail today.

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

type sandbox struct {
	t   *testing.T
	dir string
}

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	for _, tool := range []string{"bash", "git", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("the check of scripts/check needs %s: %v", tool, err)
		}
	}
	script, err := os.ReadFile(filepath.Join("..", "scripts", "check"))
	if err != nil {
		t.Fatal(err)
	}
	gitenv, err := os.ReadFile(filepath.Join("..", "scripts", "internal", "gitenv.sh"))
	if err != nil {
		t.Fatal(err)
	}
	s := &sandbox{t: t, dir: t.TempDir()}
	s.write("go.mod", "module sandbox\n\ngo 1.21\n")
	s.write("scripts/check", string(script))
	s.write("scripts/internal/gitenv.sh", string(gitenv))
	s.write("notes/.keep", "")
	s.write("okpkg/ok_test.go", "package okpkg\n\nimport \"testing\"\n\nfunc TestOK(t *testing.T) {}\n")
	s.write("badpkg/bad_test.go", "package badpkg\n\nimport \"testing\"\n\nfunc TestBroken(t *testing.T) { t.Fatal(\"the product is broken\") }\n")
	s.git("init", "-q")
	s.commit()
	return s
}

func (s *sandbox) write(name, text string) {
	s.t.Helper()
	p := filepath.Join(s.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o755); err != nil {
		s.t.Fatal(err)
	}
}

func (s *sandbox) git(args ...string) {
	s.t.Helper()
	cmd := testgit.Command(s.dir, append([]string{"-c", "user.name=rig", "-c", "user.email=rig@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		s.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (s *sandbox) commit() {
	s.git("add", "-A")
	s.git("commit", "-q", "--allow-empty", "-m", "state")
}

// check runs scripts/check with args; it returns the exit status, the
// output and the "## fast" section of notes/CHECK.md.
func (s *sandbox) check(args ...string) (status int, out, section string) {
	s.t.Helper()
	cmd := exec.Command("bash", append([]string{"scripts/check"}, args...)...)
	cmd.Dir = s.dir
	cmd.Env = checkSandboxEnv(os.Environ()) // no caller CHECK_*; never the machine's check lock (h6)
	b, err := cmd.CombinedOutput()
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			s.t.Fatalf("scripts/check: %v\n%s", err, b)
		}
		status = ee.ExitCode()
	}
	md, _ := os.ReadFile(filepath.Join(s.dir, "notes", "CHECK.md"))
	_, section, _ = strings.Cut(string(md), "## fast\n")
	section, _, _ = strings.Cut(section, "\n## ")
	return status, string(b), section
}

var passRow = regexp.MustCompile(`\|\s*PASS\s*\|`)

// HOLE: "scripts/check fast ./okpkg" (the documented way to run one
// package or one scenario) writes the tier's row in notes/CHECK.md as
// PASS, with nothing saying that one package ran: the file then shows
// "fast PASS" for a tree whose other package fails.
func TestZZRigReviewCheckOfAPartDoesNotWriteTheTiersPass(t *testing.T) {
	s := newSandbox(t)
	st, out, sec := s.check("fast", "./okpkg")
	if st != 0 {
		t.Fatalf("status %d\n%s", st, out)
	}
	if passRow.MatchString(sec) && !strings.Contains(sec, "okpkg") {
		t.Errorf("badpkg fails, only ./okpkg ran, and CHECK.md says the fast tier passed without naming what ran:\n%s", sec)
	}
}

// HOLE: notes/CHECK.md is tracked and rewritten by every run, so from the
// second run on the row says "+dirty" on a tree where nothing but the
// script's own output changed: "+dirty" no longer tells a reader whether
// the result belongs to the commit named.
func TestZZRigReviewCheckOwnOutputDoesNotMakeTheTreeDirty(t *testing.T) {
	s := newSandbox(t)
	s.check("fast", "./okpkg")
	s.git("add", "-A")
	s.git("commit", "-q", "-m", "the check file, as the repository tracks it")
	s.check("fast", "./okpkg") // rewrites the tracked file
	_, _, sec := s.check("fast", "./okpkg")
	if strings.Contains(sec, "+dirty") {
		t.Errorf("no source file changed since the commit, and the row says dirty:\n%s", sec)
	}
}
