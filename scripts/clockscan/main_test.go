package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	all := map[string]string{
		"go.mod":                            "module example.com/x\n\ngo 1.22\n",
		"internal/loadbudget/loadbudget.go": "package loadbudget\n\nimport \"time\"\n\nfunc Budget(d time.Duration) time.Duration { return d }\n",
	}
	for k, v := range files {
		all[k] = v
	}
	for rel, text := range all {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func scan(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	var out bytes.Buffer
	rc := run(append([]string{"-root", dir}, args...), &out)
	return out.String(), rc
}

const planted = `package w

import (
	"testing"
	"time"

	"example.com/x/internal/loadbudget"
)

func TestSinceCompared(t *testing.T) {
	start := time.Now()
	work()
	if d := time.Since(start); d > time.Second {
		t.Fatal(d)
	}
}

func TestSubOfNow(t *testing.T) {
	start := time.Now()
	work()
	took := time.Now().Sub(start)
	if took >= 50*time.Millisecond {
		t.Fatal(took)
	}
}

func TestNanoSubtraction(t *testing.T) {
	a := time.Now().UnixNano()
	work()
	if time.Now().UnixNano()-a > 5e6 {
		t.Fatal("slow")
	}
}

func TestLoadBudget(t *testing.T) {
	_ = loadbudget.Budget(time.Millisecond)
}

func TestThroughHelper(t *testing.T) {
	mustBeFast(t, work)
}

func mustBeFast(t *testing.T, f func()) {
	s := time.Now()
	f()
	if time.Since(s) > time.Second {
		t.Fatal("slow")
	}
}

// not assertions
func TestLogsOnly(t *testing.T) {
	s := time.Now()
	work()
	t.Logf("took %v", time.Since(s))
}

func TestPlainCompare(t *testing.T) {
	n := 3
	if n > 2 {
		t.Log("fine")
	}
}

func TestStructFieldNamedLikeAnElapsed(t *testing.T) {
	d := time.Since(time.Now())
	_ = d
	var o struct{ d int }
	if o.d > 0 {
		t.Log("a field called d is not the elapsed time")
	}
}

func work() {}
`

// Every wall-clock shape is found and a new one fails; the quiet tests are not named.
func TestPlantedWallClockAssertionsFail(t *testing.T) {
	dir := tree(t, map[string]string{
		"w/w_test.go":          planted,
		"scripts/check.serial": "# nothing serial\n",
	})
	out, rc := scan(t, dir)
	if rc != 1 {
		t.Fatalf("exit %d, want 1\n%s", rc, out)
	}
	for _, name := range []string{"TestSinceCompared", "TestSubOfNow", "TestNanoSubtraction", "TestLoadBudget", "TestThroughHelper"} {
		if !strings.Contains(out, name+" in w asserts on wall-clock time") {
			t.Errorf("%s not reported:\n%s", name, out)
		}
	}
	for _, name := range []string{"TestLogsOnly", "TestPlainCompare", "TestStructFieldNamedLikeAnElapsed", "mustBeFast in w"} {
		if strings.Contains(out, name+" in w asserts") || strings.Contains(out, name+" asserts") {
			t.Errorf("%s reported but asserts nothing about time:\n%s", name, out)
		}
	}
	if !strings.Contains(out, "5 new") {
		t.Errorf("summary wrong:\n%s", out)
	}
}

// Listing the tests in check.serial passes them; a baseline line tolerates one; a stale
// baseline line is said to be removable.
func TestSerialAndBaselinePassTheScan(t *testing.T) {
	dir := tree(t, map[string]string{
		"w/w_test.go":                 planted,
		"scripts/check.serial":        "w TestSinceCompared\nw TestSubOfNow\nw TestNanoSubtraction\nw TestLoadBudget\n",
		"scripts/check.clockbaseline": "w TestThroughHelper\nw TestGone\n",
	})
	out, rc := scan(t, dir)
	if rc != 0 {
		t.Fatalf("exit %d, want 0\n%s", rc, out)
	}
	if !strings.Contains(out, "4 in check.serial, 1 in the baseline, 0 new") || !strings.Contains(out, "w TestGone") {
		t.Errorf("summary wrong:\n%s", out)
	}
}

// One more test than the baseline names fails, and only that one is named.
func TestOneNewTestBeyondTheBaselineFails(t *testing.T) {
	dir := tree(t, map[string]string{
		"w/w_test.go":                 planted,
		"scripts/check.serial":        "w TestSinceCompared\nw TestSubOfNow\nw TestNanoSubtraction\nw TestLoadBudget\n",
		"scripts/check.clockbaseline": "",
	})
	out, rc := scan(t, dir)
	if rc != 1 || strings.Count(out, "asserts on wall-clock time") != 1 || !strings.Contains(out, "TestThroughHelper in w") {
		t.Fatalf("exit %d; want 1 naming only TestThroughHelper\n%s", rc, out)
	}
}

// The repository itself: every test that asserts on time is serial or in the baseline.
func TestRepoHasNoNewWallClockTests(t *testing.T) {
	if testing.Short() {
		t.Skip("scripts/check fast runs the scan itself")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if out, rc := scan(t, root); rc != 0 {
		t.Fatalf("exit %d\n%s", rc, out)
	}
}

// -add appends the line of each new test to check.serial and passes; a second scan finds
// nothing new and adds nothing (scripts/land runs it before the check).
func TestAddPutsNewTestsInTheSerialList(t *testing.T) {
	dir := tree(t, map[string]string{
		"w/w_test.go":                 planted,
		"scripts/check.serial":        "# serial\nw TestSinceCompared", // no final newline
		"scripts/check.clockbaseline": "w TestThroughHelper\n",
	})
	out, rc := scan(t, dir, "-add")
	if rc != 0 {
		t.Fatalf("exit %d, want 0\n%s", rc, out)
	}
	b, err := os.ReadFile(filepath.Join(dir, "scripts", "check.serial"))
	if err != nil {
		t.Fatal(err)
	}
	want := "# serial\nw TestSinceCompared\nw TestLoadBudget\nw TestNanoSubtraction\nw TestSubOfNow\n"
	if string(b) != want {
		t.Fatalf("check.serial after -add:\n%q\nwant\n%q\n%s", b, want, out)
	}
	if !strings.Contains(out, "3 line(s) added") {
		t.Errorf("no count of added lines:\n%s", out)
	}
	out, rc = scan(t, dir)
	if rc != 0 || !strings.Contains(out, "0 new") {
		t.Fatalf("after -add a plain scan: exit %d, want 0 and 0 new\n%s", rc, out)
	}
	if _, rc = scan(t, dir, "-add"); rc != 0 {
		t.Fatalf("second -add: exit %d", rc)
	}
	if b2, _ := os.ReadFile(filepath.Join(dir, "scripts", "check.serial")); string(b2) != want {
		t.Fatalf("second -add changed check.serial:\n%q", b2)
	}
}
