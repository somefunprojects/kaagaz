package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The text view's key layers of the workspace's editors: every one is a
// liveKeys, which compiles nothing itself and reads the live keymap's text
// table (Keymap.Text) at each key. When the live table changes (SetCapture
// switches between the host's keymap and the standalone one) the workspace
// counts a generation; each layer notices it at its next use and takes the
// new table, keeping a key sequence half typed (view.KeymapLayer.
// TakePending). Nothing walks the editors, so none is missed: the file's
// tabs, the excerpts of a multibuffer or the code view (made when they come
// into view), the comment box, the input slot.

// keysKind is which cut of the table an editor has.
type keysKind uint8

const (
	keysFile    keysKind = iota // a file's editor (tab or excerpt): the table and the wrap toggle
	keysComment                 // the comment box
	keysInput                   // the input slot: find, quick open, search, go to line
)

// keysLayer is the compiled layer of kind for the live table, compiled once
// per generation (the editors take clones).
func (w *Workspace) keysLayer(kind keysKind) *view.KeymapLayer {
	cap := w.captured()
	if w.layerGen != w.keysGen || w.layers == nil {
		w.layers, w.layerGen = map[keysKind]*view.KeymapLayer{}, w.keysGen
	}
	if l := w.layers[kind]; l != nil {
		return l
	}
	src := w.keymapFor(cap).Text()
	var l *view.KeymapLayer
	var err error
	switch kind {
	case keysFile:
		if _, taken := textBound(src, fileExtrasKey); w.demoKeys() && !taken { // the demo's keys, where the stand-in agent is (the wrap toggle), unless the table binds its key: that acts as bound
			l, err = view.NewKeymapLayer(fileExtras, src)
		} else {
			l, err = view.NewKeymapLayer(src)
		}
	case keysComment:
		l, err = view.NewKeymapLayer(commentSource(src))
	default:
		l, err = view.NewKeymapLayer(inputSource(src))
	}
	if err != nil {
		panic(err) // the tables are checked by tests, a host's Bind by HostKeymap
	}
	w.layers[kind] = l
	return l
}

// commentSource is the comment box's cut of src: no file commands (save is
// the workspace's there: saveKey), no enter, tab or shift-tab (the box's
// own: enter adds the comment); and shift-enter a new line in every
// preset, the box's own key (the strip says so), as a line of the
// comment's text is all JetBrains' insert-line-below could mean in it.
// cmd-enter and the send key add and send (Workspace.key); the box binds
// no other modified enter (cmd-shift-enter does nothing in it).
// It is essential in every table (textKeyIn), so no Bind takes it; a host
// that keeps it has it in Lost, and the strip, which shows no kept key,
// does not offer it.
func commentSource(src view.Source) view.Source {
	out := sub("comment", src, func(b view.Binding) bool {
		// no enter of any modifiers: the box's own (keys-box), never the
		// table's insert line below / above (keys-lines)
		return !strings.HasPrefix(b.Command, "file.") && !strings.HasSuffix(b.Keys, "enter") && b.Keys != "tab" && b.Keys != "shift-tab"
	})
	out.Bindings = append(out.Bindings, view.Binding{Keys: "shift-enter", Command: "edit.newline"})
	return out
}

// inputSource is the input slot's cut of src: one line, no file commands,
// no tab, no line commands (one line has none to move, copy or open).
func inputSource(src view.Source) view.Source {
	return sub("input", src, func(b view.Binding) bool {
		return !strings.HasPrefix(b.Command, "file.") && b.Command != "edit.newline" && b.Keys != "tab" && b.Keys != "shift-tab" &&
			!slices.Contains(view.LineCommands, b.Command)
	})
}

func sub(name string, src view.Source, keep func(b view.Binding) bool) view.Source {
	out := view.Source{Name: name}
	for _, b := range src.Bindings {
		if keep(b) {
			out.Bindings = append(out.Bindings, b)
		}
	}
	return out
}

// liveKeys is an editor's key layer: the live table's, its own pending
// sequence.
type liveKeys struct {
	w    *Workspace
	kind keysKind
	gen  int
	in   *view.KeymapLayer
}

// keys is a new editor's key layer of kind.
func (w *Workspace) keyLayer(kind keysKind) view.InputLayer { return &liveKeys{w: w, kind: kind} }

// fileKeys is a file's editor's key layer (view.List.Keys).
func (w *Workspace) fileKeys() view.InputLayer { return w.keyLayer(keysFile) }

func (k *liveKeys) cur() *view.KeymapLayer {
	_ = k.w.captured() // notice a SetCapture from another goroutine outside a pinned Frame/Event
	if k.in == nil || k.gen != k.w.keysGen {
		n := k.w.keysLayer(k.kind).Clone()
		if k.in != nil {
			n.TakePending(k.in)
		}
		k.in, k.gen = n, k.w.keysGen
	}
	return k.in
}

func (k *liveKeys) Claims(s view.Stroke, cx view.Context) view.Claim { return k.cur().Claims(s, cx) }
func (k *liveKeys) Key(s view.Stroke, h view.LayerHost)              { k.cur().Key(s, h) }
func (k *liveKeys) Text(text string, h view.LayerHost)               { k.cur().Text(text, h) }
func (k *liveKeys) Pending() view.PendingInfo                        { return k.cur().Pending() }
func (k *liveKeys) Context(set func(key, value string))              { k.cur().Context(set) }
func (k *liveKeys) Reset()                                           { k.cur().Reset() }

// saveKey reports whether s is the live text view's save key (its
// file.save, which follows the save command's keys), which the comment
// box's own keymap leaves out.
func (w *Workspace) saveKey(s port.Stroke) bool {
	what, ok := textBound(w.keymap().Text(), s)
	return ok && what == "file.save"
}

// textKeyName is the live text view's first single key for command id
// ("cmd-alt-R" for file.reload standalone), "" for none.
func (w *Workspace) textKeyName(id string) string {
	for _, b := range w.keymap().Text().Bindings {
		if f := strings.Fields(b.Keys); len(f) == 1 && b.Command == id {
			if s, ok := ParseKey(viewToKey(f[0])); ok && w.keymap().Command(s) == "" { // a command's key runs the command (cmd-alt-R: the review, R86)
				return KeyString(s)
			}
		}
	}
	return ""
}

// Zoom is what k's size key s makes of size cur (view.ZoomKey on k's
// keys: larger, smaller, start); ok is false for any other key, and for
// every key of a keymap without size keys (a host's).
func (k Keymap) Zoom(s port.Stroke, cur, start float32) (float32, bool) {
	z, ok := k.zoomStep(s)
	if !ok {
		return cur, false
	}
	return view.ZoomKey(z, cur, start)
}

// List is every key of k, as a keys list shows them (the header's "?"):
// one line per command, "KEYS  what", keys joined by " | ": the
// workspace's commands (Commands' order, by title), the text view's
// commands (its table's order, by id; a sequence spelt "cmd-K cmd-S"),
// then the size keys. A command without a key is left out.
func (k Keymap) List() []string {
	var out []string
	for _, c := range commandTable {
		var ks []string
		for _, s := range k.keys[c.id] {
			ks = append(ks, KeyString(s))
		}
		if len(ks) > 0 {
			out = append(out, strings.Join(ks, " | ")+"  "+c.title)
		}
	}
	var order []string
	keys := map[string][]string{}
	for _, b := range k.Text().Bindings {
		var seq []string
		for _, f := range strings.Fields(b.Keys) {
			s, ok := ParseKey(viewToKey(f))
			if !ok {
				panic("ui: cannot read the text view's key " + b.Keys)
			}
			seq = append(seq, KeyString(s))
		}
		if len(seq) == 1 {
			if s, _ := ParseKey(seq[0]); k.Command(s) != "" {
				continue // a command's key runs the command: the text view never sees it (cmd-alt-R, R86)
			}
		}
		name := b.Command
		if b.When != "" {
			name += " (" + b.When + ")"
		}
		if _, ok := keys[name]; !ok {
			order = append(order, name)
		}
		keys[name] = append(keys[name], strings.Join(seq, " "))
	}
	for _, name := range order {
		out = append(out, strings.Join(keys[name], " | ")+"  "+name)
	}
	if len(k.zoom) == 3 {
		out = append(out, KeyString(k.zoom[0])+" | "+KeyString(k.zoom[1])+" | "+KeyString(k.zoom[2])+"  Text size: increase, decrease, reset")
	}
	return out
}

// KeyList is the live keys (List of the live keymap; the size keys only
// in a window of its own).
func (w *Workspace) KeyList() []string {
	k := w.keymap()
	if w.cfg.Keys != nil {
		k.zoom = nil
	}
	return k.List()
}

// textHolds reports whether the live text table binds s (a single key):
// the workspace swallows only keys no live binding holds.
func (w *Workspace) textHolds(s port.Stroke) bool {
	_, ok := textBound(w.keymap().Text(), s)
	return ok
}

// KeyFor implements view.KeyNamer for the editor's notes: a workspace
// command's live key (the strip's), else the live text table's.
func (k *liveKeys) KeyFor(command string) string {
	if knownCommand(command) {
		return k.w.keyHint(command)
	}
	if name := k.cur().KeyFor(command); name != "" {
		if s, ok := ParseKey(viewToKey(name)); !ok || k.w.keymap().Command(s) == "" {
			return name
		}
	}
	return "" // a workspace command takes that key: the text view never sees it
}

// keySaid is format with the live key of command id ("" when it has none,
// or the host keeps it): no message names a key literally.
func (w *Workspace) keySaid(id, format string) string {
	k := w.keyHint(id)
	if k == "" || w.reservedKey(key0(w.keymap().Keys(id))) {
		return ""
	}
	return fmt.Sprintf(format, k)
}

func key0(ks []port.Stroke) port.Stroke {
	if len(ks) == 0 {
		return port.Stroke{}
	}
	return ks[0]
}
