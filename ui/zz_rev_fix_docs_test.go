package ui

import (
	"os"
	"strings"
	"testing"
)

// Promise 6: `dt -help` (cmd/dt/window.go, -keys), StandaloneKeymap's doc
// and embed's SetCapture doc say dt's own keys have cmd-1 / cmd-2 switch
// the panes; the ruling took them out (tabs-a: "B without cmd-1/cmd-2") and
// standalone binds neither, so a person told so presses cmd-1 and nothing
// happens. Either the words go or the keys come back.
func TestZZRevFixStandaloneDocsNameLiveKeys(t *testing.T) {
	sa := StandaloneKeymap()
	bound := sa.Command(key(t, "cmd-1")) != "" && sa.Command(key(t, "cmd-2")) != ""
	if bound {
		return
	}
	for _, f := range []string{"../cmd/kgz/window.go", "../embed/keymap.go", "keymap.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, claim := range []string{"cmd-1 / cmd-2 the panes", "Cmd-1 and Cmd-2 switching panes", "cmd-1 and cmd-2 the panes"} {
			if strings.Contains(s, claim) {
				t.Errorf("%s says %q; standalone binds neither key", f, claim)
			}
		}
	}
}
