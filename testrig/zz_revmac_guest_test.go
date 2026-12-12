package testrig

// Reviewer (rev-mac, 2026-11-21): can the macos-guest section of
// "scripts/check full" (1e19c3d, b056af7) say PASS while the guest's
// display suite did not run? The macos_guest function is cut out of
// scripts/check and run in bash against a stand-in scripts/macvm that
// prints what the guest would print; no guest, no display.

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
)

// revmacGuest runs macos_guest with the selftest and display-suite outputs
// given; it returns macos_guest's status, its output and what it recorded.
func revmacGuest(t *testing.T, selftest, display string) (int, string, string) {
	t.Helper()
	script, err := os.ReadFile(filepath.Join("..", "scripts", "check"))
	if err != nil {
		t.Fatal(err)
	}
	fn := regexp.MustCompile(`(?s)\nmacos_guest\(\) \{\n.*?\n\}\n`).Find(script)
	if fn == nil {
		t.Fatal("no macos_guest() in scripts/check")
	}
	dir := t.TempDir()
	write := func(name, text string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("selftest.out", selftest)
	write("display.out", display)
	write("bin/tart", "#!/bin/sh\nexit 0\n")
	write("root/scripts/macvm", `#!/bin/bash
case $1 in
status) echo "doctalk-macvm: running" ;;
run) case $2 in *selftest*) cat "`+dir+`/selftest.out" ;; *) cat "`+dir+`/display.out" ;; esac ;;
esac
exit 0
`)
	driver := `root=` + dir + `/root; commit=abc1234; dirty=; when=now
uname() { echo Darwin; }
record() { printf '%s\n' "$2" >"` + dir + `/record.txt"; }
` + string(fn) + `
macos_guest
`
	write("driver.sh", driver)
	cmd := exec.Command("bash", filepath.Join(dir, "driver.sh"))
	cmd.Env = append(os.Environ(), "HOME="+dir, "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	st := 0
	if ee, ok := err.(*exec.ExitError); ok {
		st = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	rec, _ := os.ReadFile(filepath.Join(dir, "record.txt"))
	return st, string(out), string(rec)
}

const revmacSelftestOK = "PASS editor typed\nSELFTEST 0 failure(s)\n"

// Guard (holds): a FAIL in the display suite is a FAIL.
func TestZZRevmacGuestFailIsFail(t *testing.T) {
	st, out, _ := revmacGuest(t, revmacSelftestOK,
		"--- FAIL: TestViewDisplay (3.00s)\nFAIL\nFAIL\tgithub.com/x/backend/giosurface\t3.1s\n")
	if st == 0 {
		t.Errorf("a failing display suite gave status 0:\n%s", out)
	}
}

// HOLE: the display suite skips itself whenever the guest's session has no
// usable display (dthDisplayOK false, CGSSessionScreenIsLocked, or no
// window-server session: view_display_test.go:210, zz_review6_display_test.go:23).
// "--- SKIP" is not counted, the package says "ok", and the row says
// macos-guest PASS with "display 0 PASS / 0 FAIL": the 48 AppKit checks
// did not run and nothing says so.
func TestZZRevmacGuestSkippedDisplaySuiteIsNotAPass(t *testing.T) {
	st, out, rec := revmacGuest(t, revmacSelftestOK,
		"=== RUN   TestViewDisplay\n    view_display_test.go:210: no usable display (asleep or locked): the display self-test was NOT run\n--- SKIP: TestViewDisplay (0.00s)\nPASS\nok  \tgithub.com/x/backend/giosurface\t0.4s\n")
	if st == 0 && passRow.MatchString(rec) {
		t.Errorf("the display suite skipped (did not run) and the guest section says PASS (status 0):\n%s\nrecorded:\n%s", out, rec)
	}
}

// HOLE: a -run pattern that matches nothing (the suite renamed, the build
// tag dropped) runs no test: "ok ... [no tests to run]" and macos-guest PASS.
func TestZZRevmacGuestNoDisplayTestRanIsNotAPass(t *testing.T) {
	st, out, rec := revmacGuest(t, revmacSelftestOK,
		"testing: warning: no tests to run\nPASS\nok  \tgithub.com/x/backend/giosurface\t0.3s [no tests to run]\n")
	if st == 0 && passRow.MatchString(rec) {
		t.Errorf("no display test ran and the guest section says PASS (status 0):\n%s\nrecorded:\n%s", out, rec)
	}
}
