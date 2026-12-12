package embed

import (
	"slices"
	"testing"
)

// A host keymap written for an older editor binds review.showUnread, which
// R115 removed: New still succeeds, the binding does nothing, and Retired
// lists it once. An id that was never a command still fails New.
func TestRetiredCommandInBindStillLoads(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t), Keymap: Keymap{Bind: map[string][]string{
		"review.showUnread": {"cmd-alt-E"},
		CmdTabReopen:        {"ctrl-alt-shift-T"},
	}}})
	if got := r.ed.Retired(); !slices.Equal(got, []string{"review.showUnread"}) {
		t.Fatalf("Retired: %v", got)
	}
	cs := r.ed.Commands()
	if slices.ContainsFunc(cs, func(c Command) bool { return c.ID == "review.showUnread" }) {
		t.Fatal("a retired command is listed among the commands")
	}
	i := slices.IndexFunc(cs, func(c Command) bool { return c.ID == CmdTabReopen })
	if i < 0 || !slices.Equal(cs[i].Keys, []string{"ctrl-alt-shift-T"}) {
		t.Fatalf("the other binding was not kept: %+v", cs[i])
	}
}

func TestNeverOursCommandInBindStillFails(t *testing.T) {
	_, err := New(Options{Root: localRoot(t), Keymap: Keymap{Bind: map[string][]string{"review.noSuchThing": {"cmd-alt-E"}}}})
	if err == nil {
		t.Fatal("New took a command that was never ours")
	}
}

func TestNoRetiredBindingsIsNil(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	if got := r.ed.Retired(); got != nil {
		t.Fatalf("Retired with no retired bindings: %v", got)
	}
}

// The retired constant still compiles and Run takes it as doing nothing.
func TestRetiredConstantRunsAsNothing(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	if err := r.ed.Run(CmdShowUnread); err != nil {
		t.Fatalf("Run of a retired command: %v", err)
	}
}
