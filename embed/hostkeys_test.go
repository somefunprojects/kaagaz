package embed

import (
	"runtime"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A host that keeps Cmd-1 and Cmd-2 (the mini harness: terminal, editor)
// and says so in Options.Shortcuts gets a key strip that offers neither;
// keys the editor never binds are ignored. The host's primary modifier is
// physical Cmd on macOS and Ctrl elsewhere (both the port's ModCmd).
func TestShortcutsTheHostKeepsAreNotOffered(t *testing.T) {
	root := localRoot(t)
	primary := ModCmd
	if runtime.GOOS != "darwin" && runtime.GOOS != "ios" {
		primary = ModCtrl
	}
	r := newRig(t, Options{Root: root, Shortcuts: []Shortcut{
		{Mods: primary, Key: "1"}, {Mods: primary, Key: "2"}, {Mods: primary | ModShift, Key: "Return"},
		{Mods: primary, Key: "Space"}, {Mods: ModCtrl, Key: ""},
	}})
	r.open("a.go", Lines{From: 3, To: 3})
	hints := func() string {
		var s string
		r.sf.on(func(port.Client, port.Host) { s = strings.Join(r.ed.cl.ws.Load().Hints(), "|") })
		return s
	}
	h := hints()
	if strings.Contains(h, "cmd-2") || strings.Contains(h, "cmd-1") {
		t.Fatalf("the strip offers a key the host keeps: %s", h)
	}
	if !strings.Contains(h, "cmd-S save") {
		t.Fatalf("the strip lost a key the host does not keep: %s", h)
	}
	if got := hostKeys([]Shortcut{{Mods: primary | ModCapsLock | ModFn, Key: "k"}}); len(got) != 1 ||
		got[0] != (port.Stroke{Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd}) {
		t.Fatalf("hostKeys: %+v", got)
	}
}
