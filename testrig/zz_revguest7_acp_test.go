package testrig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// R57: a scenario under testdata/**/zz-* is untrusted data. "acp MODE
// [FLAG...]" hands the scenario's flags to testrig/fakeacp unchecked, and the
// rig's own "-pidfile <r.dir>/acp-N.pids" goes after them. A positional word
// (or "--") ends Go's flag parsing, so the rig's -pidfile becomes an ignored
// argument and the scenario's -pidfile wins: fakeacp writes (and renames over)
// any file the user can write, outside the scenario's directory. BIG.
func TestZZRevGuest7ACPFlagsWriteOutside(t *testing.T) {
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("precious\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, stop := range []string{"x", "--"} {
		t.Run(stop, func(t *testing.T) {
			src := "acp ok -pidfile \"" + victim + "\" " + stop + "\nsize 80 20\nloop\nwait agentline ~ \"ready\"\n"
			sc, err := ParseText("zz-revguest7-acp.txt", src)
			if err != nil {
				return // refused at parse time: held
			}
			ft := &softTB{T: t}
			func() {
				defer func() { recover() }()
				RunScenario(ft, sc, Options{})
			}()
			data, _ := os.ReadFile(victim)
			if string(data) != "precious\n" {
				t.Errorf("a scenario's acp flags wrote outside its directory: %s now holds %q", victim, strings.TrimSpace(string(data)))
				os.WriteFile(victim, []byte("precious\n"), 0o644)
			}
		})
	}
}

// softTB lets a scenario fail (a refusal is the wanted outcome) without
// failing the test; only the victim file decides.
type softTB struct {
	*testing.T
}

func (s *softTB) Error(args ...any)                 { s.Log(args...) }
func (s *softTB) Errorf(format string, args ...any) { s.Logf(format, args...) }
func (s *softTB) Fatal(args ...any)                 { s.Log(args...); panic(softStop{}) }
func (s *softTB) Fatalf(format string, args ...any) { s.Logf(format, args...); panic(softStop{}) }
func (s *softTB) FailNow()                          { panic(softStop{}) }
func (s *softTB) Fail()                             {}

type softStop struct{}
