package marker

import (
	"fmt"
	"sync"
)

// Layer ranges. Layers keep kinds of markers apart (see Layer); so that two
// packages never pick the same number by hand, they are split three ways:
//
//   - 0 to 63 are this engine's named layers, below (0, the zero value, is
//     a general-purpose default);
//   - 64 to 191 are handed out by NewLayer, by name, once per process;
//   - 192 to 255 are for a package that must fix its number at compile
//     time (view uses 200 for its scroll anchor); prefer NewLayer.
const (
	LayerDefault    Layer = 0
	LayerComment    Layer = 1 // review comments (OnDelete: Collapse)
	LayerDiagnostic Layer = 2 // LSP diagnostics
	LayerDiffHunk   Layer = 3 // diff hunks against a base
	LayerSearch     Layer = 4 // search matches
	LayerSelection  Layer = 5 // other views' selections
	LayerPresence   Layer = 6 // agents' carets

	firstNamed Layer = 64
	lastNamed  Layer = 191
	// LayerFixed is the first layer a package may fix at compile time.
	LayerFixed Layer = 192
)

var registry struct {
	sync.Mutex
	byName map[string]Layer
	next   Layer
}

// NewLayer returns the layer registered under name, registering it on first
// use: the same name always gets the same layer in a process, and two names
// never share one. It reports an error when the 128 registrable layers are
// used up.
func NewLayer(name string) (Layer, error) {
	registry.Lock()
	defer registry.Unlock()
	if l, ok := registry.byName[name]; ok {
		return l, nil
	}
	if registry.byName == nil {
		registry.byName, registry.next = map[string]Layer{}, firstNamed
	}
	if registry.next > lastNamed {
		return 0, fmt.Errorf("marker: no layer left for %q", name)
	}
	l := registry.next
	registry.next++
	registry.byName[name] = l
	return l, nil
}
