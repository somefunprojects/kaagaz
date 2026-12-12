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

// Bound Control chords whose UCKeyTranslate characters are printable
// (JetBrains zoom keys ctrl-alt-= / ctrl-alt-0 on US, keys_chords_test.go,
// and ctrl-alt-C on German layout) still insert text through AppKit's
// interpretKeyEvents: because cmdchord_darwin.m only drops C0/DEL.
var ccBoundPrintableCases = []struct {
	name  string
	code  uint16
	chars string
	ign   string
	mods  uint64
}{
	{"ctrl-alt-= (US)", 24, "=", "=", nsControlFlag | nsOptionFlag},
	{"ctrl-alt-shift-= (US)", 24, "=", "+", nsControlFlag | nsOptionFlag | nsShiftFlag},
	{"ctrl-alt-0 (US)", 29, "0", "0", nsControlFlag | nsOptionFlag},
	{"ctrl-alt-shift-0 (US)", 29, "0", ")", nsControlFlag | nsOptionFlag | nsShiftFlag},
	{"ctrl-alt-C (German)", 8, "ç", "c", nsControlFlag | nsOptionFlag},
}

func init() {
	if os.Getenv("DTV_CC_PROBE") != "1" {
		return
	}
	runtime.LockOSThread()
	for _, k := range ccBoundPrintableCases {
		c, typed, ok := ctrlProbe(true, k.code, k.chars, k.ign, k.mods)
		fmt.Printf("cc\t%d\t%t\t%q\n", c, ok, typed)
	}
	os.Exit(0)
}

func TestCCBoundControlChordsTypeNothing(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "DTV_CC_PROBE=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("probe child: %v\n%s", err, out)
	}
	var rows [][]string
	for _, l := range strings.Split(string(out), "\n") {
		if f := strings.Split(l, "\t"); len(f) == 4 && f[0] == "cc" {
			rows = append(rows, f[1:])
		}
	}
	if len(rows) != len(ccBoundPrintableCases) {
		t.Fatalf("probe child gave %d rows, want %d:\n%s", len(rows), len(ccBoundPrintableCases), out)
	}
	for i, k := range ccBoundPrintableCases {
		if rows[i][1] != "true" {
			t.Fatalf("%s: fix did not install", k.name)
		}
		typed, _ := strconv.Unquote(rows[i][2])
		if typed != "" {
			t.Errorf("%s: typed %q (cmdchord_darwin.m let printable insertText: through)", k.name, typed)
		}
	}
}
