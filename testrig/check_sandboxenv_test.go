package testrig

// The sandbox of scripts/check (newSandbox, check, checkEnv) runs the script with the caller's
// environment. A caller's CHECK_FAILFAST, CHECK_JOBS or CHECK_NOCACHE (a land, a builder who
// exported them) changed what those tests saw: two false reds on 2026-12-11. Every inherited
// CHECK_* is dropped; what a test needs it sets itself, after the drop.

import (
	"strings"
	"testing"
)

// A caller's CHECK_* never reaches the sandbox's check: CHECK_JOBS=leaked would make it exit 2
// ("CHECK_JOBS must be a whole number"), CHECK_SHARDS=leaked likewise, in both env builders.
func TestCheckSandboxDropsCallersCheckVars(t *testing.T) {
	t.Setenv("CHECK_JOBS", "leaked")
	t.Setenv("CHECK_FAILFAST", "0")
	t.Setenv("CHECK_LOCKED", "1")
	s := newSandbox(t)
	_, out, _ := s.check("fast")
	if strings.Contains(out, "leaked") {
		t.Errorf("check: a caller's CHECK_JOBS reached the sandbox:\n%s", out)
	}
	if !strings.Contains(out, "stopped after first failure") && !strings.Contains(out, "FAIL") {
		t.Errorf("check: sandbox fast run printed no verdict:\n%s", out)
	}
	_, out = s.checkEnv(nil, "fast")
	if strings.Contains(out, "leaked") {
		t.Errorf("checkEnv: a caller's CHECK_JOBS reached the sandbox:\n%s", out)
	}
	// A test's own CHECK_* comes after the drop and is kept.
	st, out := s.checkEnv([]string{"CHECK_JOBS=own"}, "fast")
	if st != 2 || !strings.Contains(out, "'own'") {
		t.Errorf("checkEnv: a test's own CHECK_JOBS=own was not seen (status %d):\n%s", st, out)
	}
}

// The env builder itself: no inherited CHECK_* (set, empty, or odd-cased value), the rest kept,
// and the sandbox's own settings present once, last.
func TestCheckSandboxEnvList(t *testing.T) {
	in := []string{"PATH=/bin", "CHECK_FAILFAST=0", "CHECK_JOBS=4", "CHECK_NOCACHE=", "CHECK_P=1", "XCHECK_JOBS=9", "TMPDIR=/x"}
	got := checkSandboxEnv(in)
	have := map[string]int{}
	for _, e := range got {
		k, _, _ := strings.Cut(e, "=")
		have[k]++
		if strings.HasPrefix(e, "CHECK_") && e != "CHECK_NOCACHE=1" && e != "CHECK_NOLOCK=1" {
			t.Errorf("inherited %s kept", e)
		}
	}
	for _, k := range []string{"PATH", "XCHECK_JOBS", "TMPDIR"} {
		if have[k] != 1 {
			t.Errorf("%s: %d copies, want 1 (only CHECK_* is dropped)", k, have[k])
		}
	}
	for _, k := range []string{"CHECK_NOCACHE", "CHECK_NOLOCK", "GOWORK", "GOFLAGS"} {
		if have[k] != 1 {
			t.Errorf("sandbox's own %s: %d copies, want 1", k, have[k])
		}
	}
}

// checkSandboxEnv is environ without any CHECK_* variable, then the sandbox's own settings: its
// own Go setup (GOWORK=off, GOFLAGS empty: scripts/check adds -trimpath and -parallel=6 itself),
// CHECK_NOCACHE=1 and CHECK_NOLOCK=1 (never the machine's check lock: a real check holding it
// would hold these tests, h6). A test's own CHECK_* goes after it.
func checkSandboxEnv(environ []string) []string {
	var env []string
	for _, e := range environ {
		if !strings.HasPrefix(e, "CHECK_") {
			env = append(env, e)
		}
	}
	return append(env, "GOWORK=off", "GOFLAGS=", "CHECK_NOCACHE=1", "CHECK_NOLOCK=1")
}
