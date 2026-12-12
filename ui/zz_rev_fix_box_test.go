package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/demoagent"
)

// Promise 2 and 6: on a PATH:LINE the definition key follows it, and the
// strip says so once: not also "definition" on the same key.
func TestZZRevFixStripOneMeaningOnDefinitionKey(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		km        *Keymap
	}{{"jetbrains", "cmd-B", ptr(PresetKeymap(PresetJetBrains))}, {"vscode", "F12", ptr(PresetKeymap(PresetVSCode))}} {
		t.Run(tc.name, func(t *testing.T) {
			w := keymapWorkspace(t, tc.km)
			s := newSurface(t, w)
			s.settle()
			defCalls(w)
			d := s.driver()
			d.Key(port.KeyEnd, port.ModCmd)
			d.Type("\n\n" + demoagent.Notes + ":1")
			d.Keys(port.KeyLeft, 0, 4) // the caret in the path's name
			s.settle()
			if _, ok := w.refUnderCaret(); !ok {
				t.Fatalf("premise: no PATH:LINE under the caret: %q", w.cur.ed.Text()[:200])
			}
			var on []string
			for _, h := range w.Hints() {
				if strings.HasPrefix(h, tc.key+" ") {
					on = append(on, h)
				}
			}
			if len(on) != 1 {
				t.Errorf("the strip gives %s %d meanings: %q (hints %q)", tc.key, len(on), on, w.Hints())
			}
		})
	}
}
