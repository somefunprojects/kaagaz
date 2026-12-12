package testrig

// Every Go module in the repo gates a landing (front, 2026-11-26): scripts/check
// fast runs the tests of each go.mod's module by the same rules (serial phase,
// quarantine, shards), runs go vet in each and gofmt over every Go file, and
// fails on conflict markers. Each case runs the script in the sandbox of
// zz_rigreview_check_test.go with a second (and third) module added.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// checkEnv is check with extra environment and an isolated TMPDIR so failing
// sandbox checks do not leave check-*.log in the caller's TMPDIR.
func (s *sandbox) checkEnv(env []string, args ...string) (status int, out string) {
	s.t.Helper()
	cmd := exec.Command("bash", append([]string{"scripts/check"}, args...)...)
	cmd.Dir = s.dir
	var base []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TMPDIR=") {
			base = append(base, e)
		}
	}
	base = append(checkSandboxEnv(base), "TMPDIR="+s.t.TempDir())
	cmd.Env = append(base, env...)
	b, err := cmd.CombinedOutput()
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			s.t.Fatalf("scripts/check: %v\n%s", err, b)
		}
		status = ee.ExitCode()
	}
	return status, string(b)
}

func (s *sandbox) checkClean(args ...string) (status int, out, section string) {
	s.t.Helper()
	status, out = s.checkEnv(nil, args...)
	return status, out, s.section(args[0])
}

// section is the "## NAME" section of the sandbox's notes/CHECK.md.
func (s *sandbox) section(name string) string {
	s.t.Helper()
	md, _ := os.ReadFile(filepath.Join(s.dir, "notes", "CHECK.md"))
	_, sec, _ := strings.Cut(string(md), "## "+name+"\n")
	sec, _, _ = strings.Cut(sec, "\n## ")
	return sec
}

const passingBad = "package badpkg\n\nimport \"testing\"\n\nfunc TestFixed(t *testing.T) {}\n"

func testFile(pkg string, tests ...string) string {
	var b strings.Builder
	b.WriteString("package " + pkg + "\n\nimport \"testing\"\n")
	for _, t := range tests {
		b.WriteString("\n" + t + "\n")
	}
	return b.String()
}

// A failing test in another module fails the tier and is named by its repo
// directory, whether the module's path is under the root module's ("sub",
// sandbox/sub) or not ("other", othermod); a module not yet committed counts
// too; a part run of another module's package runs it there.
func TestCheckFastGatesEveryModule(t *testing.T) {
	s := newSandbox(t)
	s.write("badpkg/bad_test.go", passingBad)
	s.write("sub/go.mod", "module sandbox/sub\n\ngo 1.21\n")
	s.write("sub/x/x_test.go", testFile("x", `func TestSubFails(t *testing.T) { t.Fatal("sub is broken") }`))
	s.write("other/go.mod", "module othermod\n\ngo 1.21\n")
	s.write("other/o_test.go", testFile("other", `func TestOtherFails(t *testing.T) { t.Fatal("other is broken") }`))
	s.commit()

	// every failing module is named in a full run (CHECK_FAILFAST=0); fail fast stops at the first
	st, out := s.checkEnv([]string{"CHECK_FAILFAST=0"}, "fast")
	sec := s.section("fast")
	if st == 0 || passRow.MatchString(sec) {
		t.Fatalf("two modules fail: status %d, CHECK.md:\n%s\noutput:\n%s", st, sec, out)
	}
	for _, w := range []string{"sub/x: TestSubFails", "other: TestOtherFails", "sub FAIL", "other FAIL", ". PASS"} {
		if !strings.Contains(sec, w) || !strings.Contains(out, w) {
			t.Errorf("CHECK.md or stdout does not say %q:\nCHECK.md:\n%s\noutput:\n%s", w, sec, out)
		}
	}
	if st, out, sec = s.checkClean("fast"); st == 0 || passRow.MatchString(sec) || !strings.Contains(out, "stopped after first failure") {
		t.Errorf("fail fast, two modules fail: status %d, CHECK.md:\n%s\noutput:\n%s", st, sec, out)
	}

	// a part run of one module's package runs there, and only there
	st, out = s.checkEnv(nil, "fast", "./sub/...")
	if part := s.section("part"); st == 0 || !strings.Contains(part, "sub/x: TestSubFails") || strings.Contains(part, "other") {
		t.Errorf("part ./sub/...: status %d, part section:\n%s\noutput:\n%s", st, part, out)
	}
	if st, out = s.checkEnv(nil, "fast", "./okpkg"); st != 0 {
		t.Errorf("part ./okpkg (passes): status %d\n%s", st, out)
	}

	s.write("sub/x/x_test.go", testFile("x", `func TestSubFails(t *testing.T) {}`))
	s.write("other/o_test.go", testFile("other", `func TestOtherFails(t *testing.T) {}`))
	s.commit()
	st, out, sec = s.checkClean("fast")
	if st != 0 || !passRow.MatchString(sec) || !strings.Contains(sec, "sub PASS (1)") || !strings.Contains(sec, "other PASS (1)") {
		t.Fatalf("every module passes: status %d, CHECK.md:\n%s\noutput:\n%s", st, sec, out)
	}

	// a new module, not committed yet, is picked up by being there
	s.write("late/go.mod", "module sandbox/late\n\ngo 1.21\n")
	s.write("late/l_test.go", testFile("late", `func TestLateFails(t *testing.T) { t.Fatal("late is broken") }`))
	if st, out, sec = s.checkClean("fast"); st == 0 || !strings.Contains(sec, "late: TestLateFails") {
		t.Errorf("an uncommitted module fails: status %d, CHECK.md:\n%s\noutput:\n%s", st, sec, out)
	}
}

// A check.serial test of another module is skipped in the first phase and
// runs once, alone, in the serial phase, and its failure fails the tier; a
// quarantined test of another module does not run at all.
func TestCheckFastSerialAndQuarantineInAnotherModule(t *testing.T) {
	s := newSandbox(t)
	rec := filepath.Join(t.TempDir(), "runs")
	s.write("badpkg/bad_test.go", passingBad)
	s.write("sub/go.mod", "module sandbox/sub\n\ngo 1.21\n")
	record := `func record(name string) {
	f, _ := os.OpenFile(` + "`" + rec + "`" + `, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	fmt.Fprintln(f, name, strings.Join(os.Args[1:], " "))
	f.Close()
}`
	s.write("sub/x/x_test.go", `package x

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

`+record+`

func TestSubTimed(t *testing.T)      { record("TestSubTimed") }
func TestSubTimedFails(t *testing.T) { record("TestSubTimedFails"); t.Fatal("over budget") }
func TestSubFlaky(t *testing.T)      { record("TestSubFlaky"); t.Fatal("flaky") }
func TestSubPlain(t *testing.T)      { record("TestSubPlain") }
`)
	s.write("scripts/check.serial", "# wall-clock\nsub/x TestSubTimed\nsub/x TestSubTimedFails\n")
	s.write("scripts/check.quarantine", "# flaky\nsub/x TestSubFlaky 2026-11-26 rig\n")
	s.commit()

	st, out, sec := s.checkClean("fast")
	if st == 0 || !strings.Contains(sec, "sub/x: TestSubTimedFails") || strings.Contains(sec, "TestSubFlaky") {
		t.Errorf("status %d, CHECK.md:\n%s\noutput:\n%s", st, sec, out)
	}
	b, _ := os.ReadFile(rec)
	runs := map[string][]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		name, args, _ := strings.Cut(l, " ")
		runs[name] = append(runs[name], args)
	}
	for _, n := range []string{"TestSubTimed", "TestSubTimedFails"} {
		if len(runs[n]) != 1 || !strings.Contains(runs[n][0], "-test.run=^(TestSubTimed|TestSubTimedFails)$") || !strings.Contains(runs[n][0], "-test.short") {
			t.Errorf("%s: want one run, in the serial phase (-test.run of the serial names, -short); got %q", n, runs[n])
		}
	}
	if len(runs["TestSubPlain"]) != 1 || strings.Contains(runs["TestSubPlain"][0], "-test.run=") {
		t.Errorf("TestSubPlain: want one run in the first phase; got %q", runs["TestSubPlain"])
	}
	if len(runs["TestSubFlaky"]) != 0 {
		t.Errorf("quarantined TestSubFlaky ran: %q", runs["TestSubFlaky"])
	}
}

// CHECK_SHARD_PKGS may name a package of another module: its tests are split
// over the shards, each runs once, and a failure in a shard fails the tier.
func TestCheckFastShardsAPackageOfAnotherModule(t *testing.T) {
	s := newSandbox(t)
	rec := filepath.Join(t.TempDir(), "runs")
	s.write("badpkg/bad_test.go", passingBad)
	s.write("sub/go.mod", "module sandbox/sub\n\ngo 1.21\n")
	var b strings.Builder
	b.WriteString("package big\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"testing\"\n)\n\nfunc record(name string) {\n\tf, _ := os.OpenFile(`" + rec + "`, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)\n\tfmt.Fprintln(f, name)\n\tf.Close()\n}\n")
	names := []string{"TestA", "TestB", "TestC", "TestD", "TestE"}
	for _, n := range names {
		body := `record("` + n + `")`
		if n == "TestD" {
			body += `; t.Fatal("D is broken")`
		}
		b.WriteString("\nfunc " + n + "(t *testing.T) { " + body + " }\n")
	}
	s.write("sub/big/big_test.go", b.String())
	s.commit()

	st, out := s.checkEnv([]string{"CHECK_SHARDS=3", "CHECK_SHARD_PKGS=sub/big"}, "fast")
	sec := s.section("fast")
	if st == 0 || !strings.Contains(sec, "sub/big: TestD") {
		t.Errorf("status %d, CHECK.md:\n%s\noutput:\n%s", st, sec, out)
	}
	got, _ := os.ReadFile(rec)
	count := map[string]int{}
	for _, l := range strings.Fields(string(got)) {
		count[l]++
	}
	for _, n := range names {
		if count[n] != 1 {
			t.Errorf("%s ran %d times, want 1 (runs: %v)", n, count[n], count)
		}
	}
}

// A file gofmt would change fails the tier, in any module; a file under
// testdata/ does not count.
func TestCheckFastFailsOnGofmt(t *testing.T) {
	s := newSandbox(t)
	s.write("badpkg/bad_test.go", passingBad)
	s.write("okpkg/testdata/messy.go", "package  messy\nfunc  F( ) {}\n")
	s.commit()
	if st, out, sec := s.checkClean("fast"); st != 0 || !passRow.MatchString(sec) {
		t.Fatalf("only a testdata file is unformatted: status %d, CHECK.md:\n%s\noutput:\n%s", st, sec, out)
	}
	s.write("sub/go.mod", "module sandbox/sub\n\ngo 1.21\n")
	s.write("sub/x/ugly.go", "package x\nfunc  Ugly( ) {}\n")
	s.commit()
	st, out, sec := s.checkClean("fast")
	if st == 0 || passRow.MatchString(sec) || !strings.Contains(sec, "sub/x: gofmt: sub/x/ugly.go") || strings.Contains(sec, "messy") {
		t.Errorf("sub/x/ugly.go is unformatted: status %d, CHECK.md:\n%s\noutput:\n%s", st, sec, out)
	}
}

// A go vet finding fails the tier, in the root module or another one. The
// finding (a self-assignment) is one of vet's checks that go test does not run.
func TestCheckFastFailsOnVet(t *testing.T) {
	s := newSandbox(t)
	s.write("badpkg/bad_test.go", passingBad)
	s.write("sub/go.mod", "module sandbox/sub\n\ngo 1.21\n")
	s.write("sub/x/v.go", "package x\n\nfunc V() {\n\tx := 1\n\tx = x\n\t_ = x\n}\n")
	s.commit()
	st, out, sec := s.checkClean("fast")
	if st == 0 || passRow.MatchString(sec) || !strings.Contains(sec, "sub/x: vet: sub/x/v.go:5:") || !strings.Contains(sec, "self-assignment") {
		t.Errorf("vet finding in sub: status %d, CHECK.md:\n%s\noutput:\n%s", st, sec, out)
	}
	s.write("sub/x/v.go", "package x\n")
	s.write("okpkg/v.go", "package okpkg\n\nfunc V() {\n\tx := 1\n\tx = x\n\t_ = x\n}\n")
	s.commit()
	st, out, sec = s.checkClean("fast")
	if st == 0 || passRow.MatchString(sec) || !strings.Contains(sec, "okpkg: vet: okpkg/v.go:5:") || strings.Contains(sec, "sub/x: vet") {
		t.Errorf("vet finding in the root module: status %d, CHECK.md:\n%s\noutput:\n%s", st, sec, out)
	}
}

// Merge-conflict markers in a tracked file fail the tier.
func TestCheckFastFailsOnConflictMarkers(t *testing.T) {
	s := newSandbox(t)
	s.write("badpkg/bad_test.go", passingBad)
	s.write("notes/plan.md", "# plan\n\n<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> other\n")
	s.commit()
	if st, out := s.checkEnv(nil, "fast"); st == 0 || !strings.Contains(out, "merge-conflict markers") || !strings.Contains(out, "notes/plan.md") {
		t.Errorf("conflict markers: status %d\n%s", st, out)
	}
	s.write("notes/plan.md", "# plan\n\nours and theirs\n")
	s.commit()
	if st, out := s.checkEnv(nil, "fast"); st != 0 {
		t.Errorf("markers removed: status %d\n%s", st, out)
	}
}
