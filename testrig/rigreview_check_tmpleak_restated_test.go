package testrig

import (
	"os"
	"strings"
	"testing"
)

// Restated from TestZZRigReviewCheckSeesFailures (zz_rigreview_check_test.go):
// keeps every assertion and uses checkClean so failing sandbox checks isolate
// TMPDIR and leave no check-*.log in the caller's $TMPDIR.
func TestRigReviewCheckSeesFailuresRestated(t *testing.T) {
	s := newSandbox(t)
	if st, out, sec := s.checkClean("fast"); st == 0 || passRow.MatchString(sec) || !strings.Contains(sec, "badpkg") {
		t.Errorf("a failing package: status %d, CHECK.md:\n%s\noutput:\n%s", st, sec, out)
	}
	s.write("badpkg/bad_test.go", "package badpkg\n\nfunc DoesNotBuild() { undefined() }\n")
	if st, out, sec := s.checkClean("fast"); st == 0 || passRow.MatchString(sec) || !strings.Contains(sec, "badpkg") {
		t.Errorf("a package that does not build: status %d, CHECK.md:\n%s\noutput:\n%s", st, sec, out)
	}
	s.write("badpkg/bad_test.go", "package badpkg\n\nimport \"testing\"\n\nfunc TestCrash(t *testing.T) { var m map[string]int; m[\"x\"] = 1 }\n")
	if st, out, sec := s.checkClean("fast"); st == 0 || passRow.MatchString(sec) || !strings.Contains(sec, "panic") {
		t.Errorf("a test that panics: status %d, CHECK.md:\n%s\noutput:\n%s", st, sec, out)
	}
}

// Restated from TestZZRigReviewCheckThatRanNoTestIsNotAPass
// (zz_rigreview_check_test.go): keeps every assertion and uses checkClean so
// failing sandbox checks leave no check-*.log in the caller's $TMPDIR.
func TestRigReviewCheckThatRanNoTestIsNotAPassRestated(t *testing.T) {
	s := newSandbox(t)
	st, out, sec := s.checkClean("fast", "-run", "TestNoSuchTestAnywhere", "./...")
	if st == 0 || passRow.MatchString(sec) {
		t.Errorf("no test ran (status %d) and CHECK.md says:\n%s\noutput:\n%s", st, sec, out)
	}
}

// Restated from TestZZTmpleakRigReviewCheckLeavesNoLog
// (zz_tmpleak_rigreview_test.go): verifies via checkClean that a failing
// sandbox check leaves no check-*.log in the caller's $TMPDIR.
func TestTmpleakRigReviewCheckLeavesNoLogRestated(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	s := newSandbox(t)
	if st, _, _ := s.checkClean("fast"); st == 0 {
		t.Fatal("the sandbox's failing package passed")
	}
	ents, _ := os.ReadDir(tmp)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "check-") {
			t.Errorf("a failing sandbox check left %s in the caller's TMPDIR", e.Name())
		}
	}
}
