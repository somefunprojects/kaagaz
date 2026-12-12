package embed

import (
	"slices"
	"testing"
)

// mb.back, nav.back's old ID: a host's Bind gives nav.back its key, and Run
// takes it (keys-nav).
func TestMbBackIsNavBack(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t), Keymap: Keymap{Bind: map[string][]string{"mb.back": {"ctrl-alt-shift-B"}}}})
	cs := r.ed.Commands()
	i := slices.IndexFunc(cs, func(c Command) bool { return c.ID == CmdNavBack })
	if i < 0 || !slices.Equal(cs[i].Keys, []string{"ctrl-alt-shift-B"}) {
		t.Fatalf("nav.back after a Bind of mb.back: %+v", cs)
	}
	if err := r.ed.Run("mb.back"); err != nil {
		t.Fatal(err)
	}
	if err := r.ed.Run(CmdTabReopen); err != nil {
		t.Fatal(err)
	}
}
