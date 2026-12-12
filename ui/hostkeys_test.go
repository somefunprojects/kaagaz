package ui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/demoagent"
)

// hostKeysWorkspace is a workspace in a host that keeps hostKeys.
func hostKeysWorkspace(t *testing.T, hostKeys ...string) *Workspace {
	t.Helper()
	return keymapWorkspace(t, nil, hostKeys...)
}

// keymapWorkspace is a workspace in a host that keeps hostKeys, with the
// commands' keys km (nil: the standalone keymap).
func keymapWorkspace(t *testing.T, km *Keymap, hostKeys ...string) *Workspace {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, ScratchFiles("")); err != nil {
		t.Fatal(err)
	}
	root, _ = comments.Canonical(root)
	base, _ := changeset.Head(context.Background(), root)
	book, err := comments.OpenWorkspace(root, comments.PerUser{Dir: filepath.Join(dir, "c")}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	agent := demoagent.New(root)
	agent.Batch = book.Batch
	var keys []port.Stroke
	for _, k := range hostKeys {
		s, ok := ParseKey(k)
		if !ok {
			t.Fatalf("ParseKey(%q) failed", k)
		}
		keys = append(keys, s)
	}
	w, err := New(Config{Root: root, Base: base, Font: testFont(), Book: book,
		Marks: reviewdoc.NewFileStore(filepath.Join(dir, "marks.json")), Port: agent.Port(),
		Strict: true, Layout: LayoutFile, HostKeys: keys, Keys: km}, Sample)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	return w
}

// stripKeys is the keys the strip offers now.
func stripKeys(w *Workspace) []string {
	var out []string
	for _, h := range w.hints() {
		out = append(out, h.key)
	}
	return out
}

func offers(keys []string, k string) bool {
	for _, x := range keys {
		if x == k {
			return true
		}
	}
	return false
}

// The key strip offers only keys that reach the workspace: in a host that
// keeps cmd-1 and cmd-2 (the mini harness: terminal, editor) neither is
// offered; the review's way back to the file is then offered by esc.
func TestHintsLeaveOutKeysTheHostKeeps(t *testing.T) {
	plain := hostKeysWorkspace(t)
	s := newSurface(t, plain)
	s.settle()
	if k := stripKeys(plain); !offers(k, "cmd-alt-R") || !offers(k, "cmd-S") {
		t.Fatalf("with no host keys the file pane offers %v, want cmd-alt-R and cmd-S", k)
	}
	plain.setFocus(nopHost{}, paneRight)
	if k := stripKeys(plain); !offers(k, "cmd-alt-\\") {
		t.Fatalf("with no host keys the review offers %v, want cmd-alt-\\", k)
	}

	w := hostKeysWorkspace(t, "cmd-alt-\\", "cmd-alt-R", "cmd-shift-K")
	s = newSurface(t, w)
	s.settle()
	k := stripKeys(w)
	for _, taken := range []string{"cmd-alt-\\", "cmd-alt-R", "cmd-shift-K"} {
		if offers(k, taken) {
			t.Errorf("file pane: the strip offers %s, which the host keeps: %v", taken, w.Hints())
		}
	}
	if !offers(k, "cmd-S") || !offers(k, "cmd-K") {
		t.Errorf("file pane: keys the host does not keep went missing: %v", w.Hints())
	}
	w.setFocus(nopHost{}, paneRight)
	k = stripKeys(w)
	if offers(k, "cmd-alt-\\") || !strings.Contains(strings.Join(w.Hints(), "|"), "esc file") {
		t.Errorf("review: want esc instead of cmd-alt-\\ for the file, got %v", w.Hints())
	}
	// esc does go back to the file, as offered
	s.driver().Key(port.KeyEscape, 0)
	if w.keysRole() != paneLeft {
		t.Errorf("esc in the review left the keys in pane %d", w.keysRole())
	}
}

func TestParseKeyAndSameKey(t *testing.T) {
	for spec, want := range map[string]port.Stroke{
		"cmd-2":           {Key: port.KeyRune, Rune: '2', Mods: port.ModCmd},
		"cmd-shift-K":     {Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd | port.ModShift},
		"cmd-alt-R":       {Key: port.KeyRune, Rune: 'R', Mods: port.ModCmd | port.ModAlt},
		"cmd-shift-enter": {Key: port.KeyEnter, Mods: port.ModCmd | port.ModShift},
		"esc":             {Key: port.KeyEscape},
		"F2":              {Key: port.KeyF2},
		"n":               {Key: port.KeyRune, Rune: 'N'},
	} {
		got, ok := ParseKey(spec)
		if !ok || !SameKey(got, want) {
			t.Errorf("ParseKey(%q) = %+v %v, want %+v", spec, got, ok, want)
		}
	}
	for _, bad := range []string{"", "hyper-K", "cmd-", "cmd-enterr"} {
		if _, ok := ParseKey(bad); ok {
			t.Errorf("ParseKey(%q) succeeded", bad)
		}
	}
	a, _ := ParseKey("cmd-k")
	b, _ := ParseKey("cmd-K")
	c, _ := ParseKey("cmd-shift-K")
	if !SameKey(a, b) || SameKey(b, c) {
		t.Error("SameKey: case must not count, Shift must")
	}
}
