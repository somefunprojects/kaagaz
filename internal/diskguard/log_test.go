package diskguard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLogEnvKeepsTheWholeReport: with LogEnv set, a first hit and Report
// are written to that file too, stack and all, whatever becomes of the
// run's own output.
func TestLogEnvKeepsTheWholeReport(t *testing.T) {
	p := filepath.Join(t.TempDir(), "hits.log")
	t.Setenv(LogEnv, p)
	mu.Lock()
	logTo = nil
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		if f, ok := logTo.(*os.File); ok {
			f.Close()
		}
		logTo = nil
		mu.Unlock()
		Arm(nil)
	})
	Arm(nil)
	Take()
	mu.Lock()
	said = map[string]bool{} // an earlier run's first hit of this path was said already
	mu.Unlock()
	done := UI("Frame")
	Touch("lstat", "/logged")
	done()
	if n := Report(nil); n != 1 {
		t.Fatalf("Report counted %d hits, want 1", n)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Count(s, "DISK ON THE UI THREAD (R102): lstat /logged inside Frame") != 2 || !strings.Contains(s, "TestLogEnvKeepsTheWholeReport") {
		t.Fatalf("the log has:\n%s", s)
	}
}
