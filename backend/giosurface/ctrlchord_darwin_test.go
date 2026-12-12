//go:build darwin && !ios

package giosurface

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const (
	nsShiftFlag   = 1 << 17
	nsControlFlag = 1 << 18
	nsOptionFlag  = 1 << 19
	nsCmdFlag     = 1 << 20
)

// ctrlCases: the event's characters are what the U.S. layout gives
// (UCKeyTranslate): with Control held every letter is its Control
// character, so ctrl-alt-C is U+0003 and never "ç".
var ctrlCases = []struct {
	name    string
	install bool
	code    uint16
	chars   string
	ign     string
	mods    uint64
	marked  bool
	typed   string
	minCmds int
}{
	// Without the fix AppKit types the Control character: the rig is real.
	// The fix stays on the class once installed, so these come first.
	{"rig: ctrl-alt-K without the fix", false, 40, "\x0b", "k", nsControlFlag | nsOptionFlag, false, "\x0b", 0},
	{"rig: ctrl-alt-= without the fix types = (editor before)", false, 24, "=", "=", nsControlFlag | nsOptionFlag, false, "=", 0},
	{"ctrl-alt-C", true, 8, "\x03", "c", nsControlFlag | nsOptionFlag, false, "", 0},
	{"ctrl-alt-K", true, 40, "\x0b", "k", nsControlFlag | nsOptionFlag, false, "", 0},
	{"ctrl-alt-shift-K", true, 40, "\x0b", "K", nsControlFlag | nsOptionFlag | nsShiftFlag, false, "", 0},
	{"ctrl-alt-J", true, 38, "\n", "j", nsControlFlag | nsOptionFlag, false, "", 0},
	{"ctrl-alt-Y", true, 16, "\x19", "y", nsControlFlag | nsOptionFlag, false, "", 0},
	{"ctrl-alt-E", true, 14, "\x05", "e", nsControlFlag | nsOptionFlag, false, "", 0},
	{"ctrl-alt-L", true, 37, "\x0c", "l", nsControlFlag | nsOptionFlag, false, "", 0},
	{"ctrl-alt-M", true, 46, "\r", "m", nsControlFlag | nsOptionFlag, false, "", 0},
	{"ctrl-alt-shift-N", true, 45, "\x0e", "N", nsControlFlag | nsOptionFlag | nsShiftFlag, false, "", 0},
	{"ctrl-alt-shift-O", true, 31, "\x0f", "O", nsControlFlag | nsOptionFlag | nsShiftFlag, false, "", 0},
	{"ctrl-cmd-G: no character, still a command", true, 5, "\x07", "g", nsControlFlag | nsCmdFlag, false, "", 1},
	{"option-C alone types ç", true, 8, "ç", "c", nsOptionFlag, false, "ç", 0},
	{"plain c types c", true, 8, "c", "c", 0, false, "c", 0},
	{"ctrl-alt with a layout's own character types nothing", true, 8, "ç", "c", nsControlFlag | nsOptionFlag, false, "", 0},
	{"ctrl-5, unbound, types nothing", true, 23, "5", "5", nsControlFlag, false, "", 0},
	{"composing, ctrl-alt-K: no Control character", true, 40, "\x0b", "k", nsControlFlag | nsOptionFlag, true, "", 0},
}

// The child: AppKit's text input system wants the main thread, and init
// runs on it.
func init() {
	if os.Getenv("DTV_CTRL_PROBE") != "1" {
		return
	}
	runtime.LockOSThread()
	for _, k := range ctrlCases {
		c, typed, ok := ctrlProbeMarked(k.install, k.code, k.chars, k.ign, k.mods, k.marked)
		fmt.Printf("probe\t%d\t%t\t%q\n", c, ok, typed)
	}
	os.Exit(0)
}

// What AppKit's own text input system does with the ctrl-alt chords, and
// that with the fix (cmdchord_darwin.m) a Control chord types nothing,
// bound or not, while Option alone still types. A ctrl-alt-C that types "ç"
// reached AppKit without Control.
func TestCtrlChordTypesNothing(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "DTV_CTRL_PROBE=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("probe child: %v\n%s", err, out)
	}
	var rows [][]string
	for _, l := range strings.Split(string(out), "\n") {
		if f := strings.Split(l, "\t"); len(f) == 4 && f[0] == "probe" {
			rows = append(rows, f[1:])
		}
	}
	if len(rows) != len(ctrlCases) {
		t.Fatalf("probe child gave %d rows, want %d:\n%s", len(rows), len(ctrlCases), out)
	}
	for i, k := range ctrlCases {
		c, _ := strconv.Atoi(rows[i][0])
		typed, _ := strconv.Unquote(rows[i][2])
		if k.install && rows[i][1] != "true" {
			t.Fatalf("%s: the fix did not install on the probe class", k.name)
		}
		if typed != k.typed || c < k.minCmds {
			t.Errorf("%s: typed %q, %d commands; want %q, at least %d", k.name, typed, c, k.typed, k.minCmds)
		}
	}
}
