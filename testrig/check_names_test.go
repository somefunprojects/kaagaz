package testrig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fullSection is the "## full" section of the sandbox's notes/CHECK.md.
func (s *sandbox) fullSection() string {
	s.t.Helper()
	md, _ := os.ReadFile(filepath.Join(s.dir, "notes", "CHECK.md"))
	_, sec, _ := strings.Cut(string(md), "## full\n")
	sec, _, _ = strings.Cut(sec, "\n## ")
	return sec
}

// A full run in which several packages fail names, on stdout and in
// notes/CHECK.md, every failed test and subtest of every failed package,
// the package that does not build and the test that panics, and does not
// take "--- FAIL" text inside a test's log for a test.
func TestCheckFullNamesEveryFailedTest(t *testing.T) {
	s := newSandbox(t)
	s.write("apkg/a_test.go", `package apkg

import "testing"

func TestAlpha(t *testing.T) {
	t.Run("one", func(t *testing.T) {
		t.Run("deep", func(t *testing.T) { t.Error("--- FAIL: TestNotATest (0.00s)") })
	})
	t.Run("fine", func(t *testing.T) {})
	t.Run("two", func(t *testing.T) { t.Fail() })
}

func TestBeta(t *testing.T) { t.Fatal("no") }
func TestGood(t *testing.T) {}
`)
	s.write("cpkg/c_test.go", `package cpkg

import "testing"

func TestGamma(t *testing.T) { t.Error("first") }
func TestDelta(t *testing.T) { t.Run("x", func(t *testing.T) { t.Fail() }) }
`)
	s.write("dpkg/d_test.go", "package dpkg\n\nfunc DoesNotBuild() { undefined() }\n")
	s.write("epkg/e_test.go", "package epkg\n\nimport \"testing\"\n\nfunc TestCrash(t *testing.T) { var m map[string]int; m[\"x\"] = 1 }\n")
	s.commit()

	st, out := s.checkEnv(nil, "full")
	sec := s.fullSection()
	if st == 0 {
		t.Fatalf("status 0\n%s", out)
	}
	want := []string{
		"badpkg: TestBroken",
		"apkg: TestAlpha, TestAlpha/one, TestAlpha/one/deep, TestAlpha/two, TestBeta",
		"cpkg: TestGamma, TestDelta, TestDelta/x",
		"dpkg: build failed",
		"epkg: TestCrash, panic: ",
	}
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("stdout does not name %q:\n%s", w, out)
		}
		if !strings.Contains(sec, w) {
			t.Errorf("CHECK.md does not name %q:\n%s", w, sec)
		}
	}
	for _, not := range []string{"TestGood", "TestAlpha/fine", "TestNotATest"} {
		if strings.Contains(listed(out), not) {
			t.Errorf("stdout lists %q, which did not fail:\n%s", not, out)
		}
	}
}

// listed is the "what failed" block of the check's stdout.
func listed(out string) string {
	_, b, _ := strings.Cut(out, "what failed")
	b, _, _ = strings.Cut(b, "first failure:")
	return b
}

// CHECK.md stays compact: at most 40 names, then "+N more"; stdout has all.
func TestCheckCapsNamesInCheckMD(t *testing.T) {
	s := newSandbox(t)
	var b strings.Builder
	b.WriteString("package manypkg\n\nimport (\n\t\"fmt\"\n\t\"testing\"\n)\n\nfunc TestMany(t *testing.T) {\n")
	b.WriteString("\tfor i := 0; i < 60; i++ {\n\t\tt.Run(fmt.Sprintf(\"case%02d\", i), func(t *testing.T) { t.Fail() })\n\t}\n}\n")
	s.write("manypkg/many_test.go", b.String())
	s.commit()

	_, out := s.checkEnv(nil, "full")
	sec := s.fullSection()
	// 62 items: TestBroken, TestMany and its 60 subtests
	if !strings.Contains(sec, "+22 more") {
		t.Errorf("CHECK.md does not cap at 40 with +22 more:\n%s", sec)
	}
	for i := 0; i < 60; i++ {
		if n := fmt.Sprintf("TestMany/case%02d", i); !strings.Contains(out, n) {
			t.Errorf("stdout does not name %s", n)
		}
	}
}
