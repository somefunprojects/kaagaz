package gitobj

import "sync"

// Memo remembers, across loads, facts derived from objects by their id:
// a blob's size and SHA-256, a commit's tree, parents and time, and what a
// ref's object peels to. An id names its content (SHA-1 with collision
// detection, or SHA-256), so a fact derived from a verified read of id is
// true of id in any store and at any time: the memo is keyed by content,
// as R16 allows, never by stat data. It holds only facts from reads that
// succeeded; a missing or damaged object is asked again every time.
//
// Owner and lifetime: one per editor workspace (ui.Workspace), created
// with it and dropped with it; never shared between workspaces. Each map
// is bounded by MemoMax entries and emptied when full. Safe for concurrent
// use. A nil *Memo remembers nothing.
type Memo struct {
	mu      sync.Mutex
	blobs   map[string]BlobFact
	commits map[string]*Commit
	peeled  map[string]Peeled
	trees   map[string][]TreeEntry
	treeN   int // entries held in trees
}

// MemoMax bounds each of a Memo's maps (about 150 bytes an entry; a commit
// with three parents about 400). MemoTreeEntries bounds the tree entries
// held in all (about 120 bytes each).
const (
	MemoMax         = 1 << 17
	MemoTreeEntries = 1 << 19
)

// BlobFact is what a load needs of a blob: its size and SHA-256.
type BlobFact struct {
	Size int64
	Sum  [32]byte
}

// Peeled is what Store.Peel returns for an id: the commit (or tree) id it
// peels to, the type, and the commit (nil for a tree).
type Peeled struct {
	ID, Type string
	Commit   *Commit
}

// NewMemo returns an empty memo.
func NewMemo() *Memo {
	return &Memo{blobs: map[string]BlobFact{}, commits: map[string]*Commit{}, peeled: map[string]Peeled{}, trees: map[string][]TreeEntry{}}
}

func memoPut[V any](m *Memo, in *map[string]V, id string, v V) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(*in) >= MemoMax {
		*in = map[string]V{}
	}
	(*in)[id] = v
}

// Blob returns the fact remembered for the blob id.
func (m *Memo) Blob(id string) (BlobFact, bool) {
	if m == nil {
		return BlobFact{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.blobs[id]
	return f, ok
}

// PutBlob remembers the fact of the blob id, read and verified.
func (m *Memo) PutBlob(id string, f BlobFact) {
	if m != nil {
		memoPut(m, &m.blobs, id, f)
	}
}

// Commit returns the commit id remembered, without its message. The
// caller must not modify it.
func (m *Memo) Commit(id string) (*Commit, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.commits[id]
	return c, ok
}

// PutCommit remembers the commit id, read and verified; its message is
// not kept.
func (m *Memo) PutCommit(id string, c *Commit) {
	if m != nil && c != nil {
		memoPut(m, &m.commits, id, &Commit{Tree: c.Tree, Parents: c.Parents, Time: c.Time})
	}
}

// Peel returns what id was remembered to peel to.
func (m *Memo) Peel(id string) (Peeled, bool) {
	if m == nil {
		return Peeled{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.peeled[id]
	return p, ok
}

// PutPeel remembers what id peels to, from a Peel that succeeded.
func (m *Memo) PutPeel(id string, p Peeled) {
	if m == nil {
		return
	}
	if p.Commit != nil {
		p.Commit = &Commit{Tree: p.Commit.Tree, Parents: p.Commit.Parents, Time: p.Commit.Time}
	}
	memoPut(m, &m.peeled, id, p)
}

// Tree returns the parsed entries remembered for the tree id. The caller
// must not modify them.
func (m *Memo) Tree(id string) ([]TreeEntry, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.trees[id]
	return e, ok
}

// PutTree remembers the entries of the tree id, read, verified and parsed
// (with .git names allowed: wsfacts reads trees as git stores them).
func (m *Memo) PutTree(id string, e []TreeEntry) {
	if m == nil || len(e) > MemoTreeEntries {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.trees[id]; ok {
		return
	}
	if m.treeN+len(e) > MemoTreeEntries || len(m.trees) >= MemoMax {
		m.trees, m.treeN = map[string][]TreeEntry{}, 0
	}
	m.trees[id] = e
	m.treeN += len(e)
}
