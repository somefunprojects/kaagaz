package sumtree

// Mutable is a tree under construction. Its Splice edits nodes in place
// when it can prove nobody else sees them, which saves a path copy per edit
// in a batch: k edits that touch the same leaf copy the root-to-leaf path
// once instead of k times. The zero value is an empty tree, ready to use.
//
// Safety argument. Every node records the owner token it was created
// under (nil for nodes made by persistent operations), and is edited in
// place only by a Mutable holding that token. A token is issued fresh, so
// while it is live every node carrying it was created by this Mutable and
// is reachable only from its root: edits make a node writable (copying it
// unless owned) before linking a new child into it, so an owned node never
// hangs below a node the Mutable does not own. Freeze marks the token
// frozen, and a frozen token is never used again, by this Mutable or by any
// copy of it. Hence a Tree returned by Freeze, or the Tree the Mutable came
// from, never observes an in-place edit.
//
// Do not copy a Mutable; go vet reports copies. Frozen trees survive even
// a copy (the frozen mark lives in the token, which copies share), but two
// copies that keep editing without freezing share nodes and corrupt each
// other. A Mutable is not safe for concurrent use. Cursors obtained from
// Seek are invalidated by the next Splice.
type Mutable[T Item[S], S Summary[S]] struct {
	_    noCopy
	root sub[T, S]
	own  *owner // nil until the first edit after creation or Freeze
}

// owner is the identity token of a Mutable's editing session. It must not
// be a zero-size type (the runtime may give every zero-size allocation the
// same address), and must not point back at the Mutable: nodes keep their
// token alive, and through it they would keep whole old trees alive.
type owner struct{ frozen bool }

// noCopy makes go vet's copylocks check report copies of a Mutable.
type noCopy struct{}

func (*noCopy) Lock()   {}
func (*noCopy) Unlock() {}

func (m *Mutable[T, S]) top() sub[T, S] { return m.root }

// Len returns the number of items.
func (m *Mutable[T, S]) Len() int { return m.root.count }

// Summary returns the fold of all item summaries.
func (m *Mutable[T, S]) Summary() S { return m.root.sum }

// Seek is Tree.Seek on the current contents. The cursor is valid until the
// next Splice.
func (m *Mutable[T, S]) Seek(pred func(S) bool) Cursor[T, S] { return seek(m.root, pred) }

// Splice replaces items [from, to) with ins, like Tree.Splice.
func (m *Mutable[T, S]) Splice(from, to int, ins ...T) {
	checkRange(from, to, m.Len())
	if m.own == nil || m.own.frozen {
		m.own = new(owner)
	}
	m.root = splice(m.root, from, to, ins, m.own)
}

// Freeze returns the current contents as an immutable Tree. m stays usable;
// later edits to m do not affect the returned tree.
func (m *Mutable[T, S]) Freeze() Tree[T, S] {
	if m.own != nil {
		m.own.frozen = true
		m.own = nil
	}
	return treeOf(m.root)
}
