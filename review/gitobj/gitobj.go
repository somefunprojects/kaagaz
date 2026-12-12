// Package gitobj reads git objects without git.
//
// It exists because the review ledger must not ask the reviewed party what
// the base is. Everything here is read as bytes from a Supplier (a local
// object directory, or later a remote server), and nothing is believed:
//
//   - the id format is fixed by the caller (the length of the id the reviewer
//     holds), never read from the repository's configuration;
//   - every object returned by Store.Read hashes to the id it was asked by
//     (SHA-256, or SHA-1 with detection of the known collision attacks);
//   - pack indexes, offsets, delta chains and sizes are bounded and checked,
//     and since the result is hashed, a lying index or pack can only make a
//     read fail;
//   - trees are parsed strictly (ParseTree).
//
// A Supplier can therefore withhold or damage objects (a read then fails
// with ErrMissing, ErrCorrupt, ErrTooLarge or ErrCollision, which the caller
// shows) but cannot substitute them.
package gitobj

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/somefunprojects/kaagaz/review/gitobj/sha1cd"
)

// Algo is an object id format.
type Algo uint8

// Object id formats.
const (
	SHA1 Algo = iota + 1
	SHA256
)

// Size returns the length of a binary id.
func (a Algo) Size() int {
	if a == SHA256 {
		return 32
	}
	return 20
}

func (a Algo) String() string {
	if a == SHA256 {
		return "sha256"
	}
	return "sha1"
}

// EmptyTree returns the id of the tree without entries.
func (a Algo) EmptyTree() string {
	if a == SHA256 {
		return "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
	}
	return "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
}

// AlgoOf returns the format a full hexadecimal id has by its length: 40
// digits are SHA-1, 64 are SHA-256. ok is false for anything else.
func AlgoOf(id string) (a Algo, ok bool) {
	switch len(id) {
	case 40:
		a = SHA1
	case 64:
		a = SHA256
	default:
		return 0, false
	}
	for i := 0; i < len(id); i++ {
		if c := id[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return 0, false
		}
	}
	return a, true
}

// Errors of Store.Read. They are wrapped with detail; test with errors.Is.
var (
	// ErrMissing: no supplier holds the object (a shallow or partial
	// clone, a deleted file).
	ErrMissing = errors.New("object missing")
	// ErrCorrupt: bytes were found for the id but they are malformed or do
	// not hash to it.
	ErrCorrupt = errors.New("object corrupt")
	// ErrTooLarge: the object, a delta or a delta chain exceeds Limits.
	ErrTooLarge = errors.New("object over the size limit")
	// ErrCollision: the bytes carry the mark of a SHA-1 collision attack.
	ErrCollision = errors.New("SHA-1 collision attack detected")
)

// Hasher computes an object id incrementally.
type Hasher struct {
	a  Algo
	s1 *sha1cd.Hasher
	s2 interface {
		io.Writer
		Sum([]byte) []byte
	}
}

// NewHasher starts the id of an object of type typ holding size bytes.
func NewHasher(a Algo, typ string, size int64) *Hasher {
	h := &Hasher{a: a}
	if a == SHA256 {
		h.s2 = sha256.New()
	} else {
		h.s1 = sha1cd.New()
	}
	fmt.Fprintf(h, "%s %d\x00", typ, size)
	return h
}

func (h *Hasher) Write(p []byte) (int, error) {
	if h.s1 != nil {
		return h.s1.Write(p)
	}
	return h.s2.Write(p)
}

// Sum returns the id in hexadecimal. It returns ErrCollision if the bytes
// carry the mark of a SHA-1 collision attack. Call it once.
func (h *Hasher) Sum() (string, error) {
	if h.s1 != nil {
		sum, coll := h.s1.Finish()
		if coll {
			return hex.EncodeToString(sum[:]), ErrCollision
		}
		return hex.EncodeToString(sum[:]), nil
	}
	return hex.EncodeToString(h.s2.Sum(nil)), nil
}

// HashObject returns the id of an object of type typ holding data.
func HashObject(a Algo, typ string, data []byte) (string, error) {
	h := NewHasher(a, typ, int64(len(data)))
	h.Write(data)
	return h.Sum()
}

// File is an open file of a Supplier.
type File interface {
	io.ReaderAt
	io.Closer
	Size() int64
}

// Supplier supplies the files of one git object directory by name, relative
// to it and with forward slashes: "ab/cdef…" (a loose object),
// "pack/pack-….idx", "pack/pack-….pack". It is not trusted.
type Supplier interface {
	// Open opens a file. A file that does not exist gives an error for
	// which errors.Is(err, fs.ErrNotExist) holds.
	Open(name string) (File, error)
	// List returns the names in the directory dir ("pack").
	List(dir string) ([]string, error)
}

// Limits bound what a read may cost. A zero field means its default.
type Limits struct {
	// MaxObject is the largest object, in bytes, Read returns (default
	// 1 GiB). It also bounds every inflation, so a compression bomb ends
	// at this size.
	MaxObject int64
	// MaxChain is the longest delta chain followed (default 4096).
	MaxChain int
	// CacheBytes bounds the cache of unpacked objects that speeds up
	// delta chains (default 64 MiB).
	CacheBytes int64
}

func (l Limits) maxObject() int64 {
	if l.MaxObject > 0 {
		return l.MaxObject
	}
	return 1 << 30
}

func (l Limits) maxChain() int {
	if l.MaxChain > 0 {
		return l.MaxChain
	}
	return 4096
}

func (l Limits) cacheBytes() int64 {
	if l.CacheBytes > 0 {
		return l.CacheBytes
	}
	return 64 << 20
}

// Store reads verified objects from suppliers. It is safe for concurrent
// use.
type Store struct {
	algo Algo
	lim  Limits
	b    *Budget
	sups []*supState

	mu        sync.Mutex
	cache     map[cacheKey]cached
	cacheList []cacheKey
	cacheSize int64
	whole     map[cacheKey]bool // entryWhole's answers
}

type supState struct {
	sup   Supplier
	once  sync.Once  // initial pack load (kept for existing white-box tests)
	mu    sync.Mutex // guards packs, names, old
	packs []*pack
	names []string // sorted quoted .idx base names from last pack/ listing
	old   []*pack  // replaced packs kept open for in-flight readers until Close
}

func (p *pack) close() {
	if p.idx != nil {
		p.idx.Close()
	}
	if p.data != nil {
		p.data.Close()
	}
}

func samePackSlice(a, b []*pack) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

func (st *supState) getPacks(a Algo) []*pack {
	st.once.Do(func() { st.packs = openPacks(st.sup, a) })
	st.mu.Lock()
	packs := st.packs
	st.mu.Unlock()
	return packs
}

// relistPacks re-lists pack/ under st.mu after a miss against before. If the
// sorted .idx names are unchanged, no packs are opened (returning st.packs
// only if another goroutine already swapped them since before). If the names
// changed, it opens the new packs (retrying up to 3 times if a listed pack
// vanishes mid-open), keeps replaced packs open in st.old until Store.Close,
// and returns the new list.
func (st *supState) relistPacks(a Algo, before []*pack) ([]*pack, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.names == nil && len(st.packs) > 0 {
		st.names = make([]string, len(st.packs))
		for i, p := range st.packs {
			st.names[i] = p.name
		}
	}
	packs, idxNames, unchanged, err := listPacks(st.sup, a, st.names, true)
	if err != nil {
		return nil, false
	}
	if unchanged {
		if !samePackSlice(st.packs, before) {
			return st.packs, true
		}
		return nil, false
	}
	st.old = append(st.old, st.packs...)
	st.packs = packs
	st.names = idxNames
	return packs, true
}

type cacheKey struct {
	p   *pack
	off int64
}

type cached struct {
	typ  string
	data []byte
}

// NewStore returns a store of objects in format a over the suppliers, asked
// in order (a repository's own object directory, then its alternates).
func NewStore(a Algo, lim Limits, b *Budget, suppliers ...Supplier) *Store {
	s := &Store{algo: a, lim: lim, b: b, cache: map[cacheKey]cached{}}
	for _, sup := range suppliers {
		s.sups = append(s.sups, &supState{sup: sup})
	}
	return s
}

// Algo returns the store's id format.
func (s *Store) Algo() Algo { return s.algo }

// Close closes the pack files the store opened.
func (s *Store) Close() {
	for _, st := range s.sups {
		st.once.Do(func() {})
		st.mu.Lock()
		packs, old := st.packs, st.old
		st.packs, st.old = nil, nil
		st.mu.Unlock()
		for _, p := range packs {
			p.close()
		}
		for _, p := range old {
			p.close()
		}
	}
}

// Read returns the type ("blob", "tree", "commit", "tag") and bytes of the
// object id, which must be a full id of the store's format. The bytes hash
// to id. The caller must not modify them.
func (s *Store) Read(id string) (typ string, data []byte, err error) {
	return s.read(id, 0, 0, &readState{busy: map[string]bool{}, failed: map[string]error{}})
}

// Has reports whether a read of id could find all it needs: a loose object
// it can open, or a pack entry that lies inside the pack file, whose delta
// bases are there too (the earlier entry of an offset delta, or the object a
// reference delta names, by Has again, to the chain's limit). It does not
// read or verify the object. A Memo's fact about id stands for its content,
// and Has keeps a reload saying "missing" where a cold load would: an
// object pruned since, a pack cut short, a delta base gone. Damage inside
// an entry's bytes is not seen (memo.go names that case).
func (s *Store) Has(id string) bool {
	if a, ok := AlgoOf(id); !ok || a != s.algo {
		return false
	}
	return s.has(id, 0)
}

func (s *Store) hasInPacks(packs []*pack, bin []byte, depth int) bool {
	for _, p := range packs {
		if off, ok, err := p.find(bin); err == nil && ok && s.entryWhole(p, off, depth) {
			return true
		}
	}
	return false
}

func (s *Store) has(id string, depth int) bool {
	if depth > s.lim.maxChain() {
		return false
	}
	bin, _ := hex.DecodeString(id)
	seen := make([][]*pack, len(s.sups))
	for i, st := range s.sups {
		packs := st.getPacks(s.algo)
		seen[i] = packs
		if s.hasInPacks(packs, bin, depth) {
			return true
		}
		if f, err := st.sup.Open(id[:2] + "/" + id[2:]); err == nil {
			f.Close()
			return true
		}
	}
	if s.b.Err() != nil || deadErr() != nil {
		return false
	}
	for i, st := range s.sups {
		if packs, changed := st.relistPacks(s.algo, seen[i]); changed && s.hasInPacks(packs, bin, depth) {
			return true
		}
	}
	return false
}

// entryWhole reports whether the pack entry at off lies inside the pack
// file (before the next entry's offset, or the trailer) and its delta base,
// if any, is there too. Answers are kept for the store's life.
func (s *Store) entryWhole(p *pack, off int64, depth int) bool {
	if p.bad != nil || p.data == nil || depth > s.lim.maxChain() {
		return false
	}
	k := cacheKey{p, off}
	s.mu.Lock()
	ok, known := s.whole[k]
	s.mu.Unlock()
	if known {
		return ok
	}
	ok = s.entryWholeOnce(p, off, depth)
	s.mu.Lock()
	if s.whole == nil {
		s.whole = map[cacheKey]bool{}
	}
	s.whole[k] = ok
	s.mu.Unlock()
	return ok
}

func (s *Store) entryWholeOnce(p *pack, off int64, depth int) bool {
	size := p.data.Size()
	end := p.endOf(off, size-p.hsize)
	if off < 12 || end <= off || end > size-p.hsize {
		return false
	}
	var h [32 + 64]byte
	n, _ := p.data.ReadAt(h[:min(int64(len(h)), end-off)], off)
	b := h[:n]
	if len(b) == 0 {
		return false
	}
	i := 0
	c := b[i]
	kind := int(c>>4) & 7
	for c&0x80 != 0 {
		if i++; i >= len(b) || i > 10 {
			return false
		}
		c = b[i]
	}
	i++
	switch kind {
	case objCommit, objTree, objBlob, objTag:
		return true
	case objOfsDelta:
		if i >= len(b) {
			return false
		}
		c := b[i]
		back := int64(c & 0x7f)
		for c&0x80 != 0 {
			if i++; i >= len(b) || back > 1<<55 {
				return false
			}
			c = b[i]
			back = (back+1)<<7 | int64(c&0x7f)
		}
		return back > 0 && back < off && s.entryWhole(p, off-back, depth+1)
	case objRefDelta:
		if i+int(p.hsize) > len(b) {
			return false
		}
		return s.has(hex.EncodeToString(b[i:i+int(p.hsize)]), depth+1)
	}
	return false
}

// readState is what one Read knows about the objects it resolves through
// reference deltas. A reference delta names its base by id, and the store
// looks that id up again in every supplier and pack; without this, two
// small packs that each store an id as a delta onto itself make the read of
// an intact object cost 2^chain lookups (review 5). An id already being
// resolved further up the chain is a cycle and fails at once; an id whose
// resolution failed fails again at once. Every id is therefore resolved at
// most once per Read, and the work is linear in the objects and packs.
type readState struct {
	busy   map[string]bool
	failed map[string]error
}

// errDeltaCycle: a reference delta's base is an object the same chain is
// resolving.
var errDeltaCycle = fmt.Errorf("%w: a reference delta's base is the object being resolved (a cycle)", ErrCorrupt)

// read reads id as the base of depth deltas holding held bytes together:
// a chain through reference deltas is bounded like one inside a pack.
func (s *Store) read(id string, depth int, held int64, rs *readState) (string, []byte, error) {
	if err := s.b.Spend(64); err != nil {
		return "", nil, err
	}
	if a, ok := AlgoOf(id); !ok || a != s.algo {
		return "", nil, fmt.Errorf("%q is not a full %v object id", id, s.algo)
	}
	if rs.busy[id] {
		return "", nil, fmt.Errorf("object %s: %w", id, errDeltaCycle)
	}
	if err, ok := rs.failed[id]; ok {
		return "", nil, err
	}
	rs.busy[id] = true
	typ, data, err := s.readOnce(id, depth, held, rs)
	delete(rs.busy, id)
	if err != nil {
		rs.failed[id] = err
	}
	return typ, data, err
}

func (s *Store) readFromPacks(packs []*pack, id string, bin []byte, depth int, held int64, rs *readState, note func(error)) (typ string, data []byte, found bool, ok bool) {
	for _, p := range packs {
		off, hit, err := p.find(bin)
		if err != nil {
			note(err)
			continue
		}
		if !hit {
			continue
		}
		typ, data, err = s.readPacked(p, off, depth, held, rs)
		if err == nil {
			if err = s.verify(id, typ, data); err == nil {
				return typ, data, true, true
			}
		}
		if !errors.Is(err, ErrMissing) {
			found = true
		}
		note(err)
	}
	return "", nil, found, false
}

func (s *Store) readOnce(id string, depth int, held int64, rs *readState) (string, []byte, error) {
	bin, _ := hex.DecodeString(id)
	var firstErr error
	note := func(err error) {
		if firstErr == nil && !errors.Is(err, ErrMissing) {
			firstErr = err
		}
	}
	seen := make([][]*pack, len(s.sups))
	found := false
	// Packs first, then the loose object, as git looks: nearly every
	// object of a repository is packed, and a loose lookup that misses is
	// an open that fails (review speed, 2026-12-02). Either copy is
	// verified against id, so the order changes only the cost.
	for i, st := range s.sups {
		packs := st.getPacks(s.algo)
		seen[i] = packs
		typ, data, hit, ok := s.readFromPacks(packs, id, bin, depth, held, rs, note)
		if ok {
			return typ, data, nil
		}
		found = found || hit
		typ, data, err := s.readLoose(st.sup, id)
		if err == nil {
			if err = s.verify(id, typ, data); err == nil {
				return typ, data, nil
			}
		}
		if !errors.Is(err, ErrMissing) {
			found = true
		}
		note(err)
	}
	// On a miss (the object was in neither a known pack nor loose), re-list
	// each supplier's pack directory once and retry the pack lookup.
	if !found && s.b.Err() == nil && deadErr() == nil {
		for i, st := range s.sups {
			packs, changed := st.relistPacks(s.algo, seen[i])
			if !changed {
				continue
			}
			typ, data, _, ok := s.readFromPacks(packs, id, bin, depth, held, rs, note)
			if ok {
				return typ, data, nil
			}
		}
	}
	if firstErr != nil {
		return "", nil, fmt.Errorf("object %s: %w", id, firstErr)
	}
	return "", nil, fmt.Errorf("object %s: %w", id, ErrMissing)
}

func (s *Store) verify(id, typ string, data []byte) error {
	got, err := HashObject(s.algo, typ, data)
	if err != nil {
		return err
	}
	if got != id {
		return fmt.Errorf("%w: the bytes found do not hash to its id (they hash to %s)", ErrCorrupt, got)
	}
	return nil
}

func validType(t string) bool {
	return t == "blob" || t == "tree" || t == "commit" || t == "tag"
}

// inflate reads exactly size inflated bytes from the zlib stream r.
func (s *Store) inflate(r io.Reader, size int64) ([]byte, error) {
	if size < 0 || size > s.lim.maxObject() {
		return nil, fmt.Errorf("%w (%d bytes)", ErrTooLarge, size)
	}
	if err := s.b.Spend(1 + size/64); err != nil {
		return nil, err
	}
	z, err := zlib.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	defer z.Close()
	var buf bytes.Buffer
	n, err := io.Copy(&buf, io.LimitReader(z, size+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if n != size {
		return nil, fmt.Errorf("%w: inflated size differs from the declared %d bytes", ErrCorrupt, size)
	}
	return buf.Bytes(), nil
}

func (s *Store) readLoose(sup Supplier, id string) (string, []byte, error) {
	f, err := sup.Open(id[:2] + "/" + id[2:])
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil, ErrMissing
		}
		return "", nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	defer f.Close()
	z, err := zlib.NewReader(bufio.NewReader(io.NewSectionReader(f, 0, f.Size())))
	if err != nil {
		return "", nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	defer z.Close()
	br := bufio.NewReader(z)
	var head []byte
	for {
		c, err := br.ReadByte()
		if err != nil {
			return "", nil, fmt.Errorf("%w: loose object header: %v", ErrCorrupt, err)
		}
		if c == 0 {
			break
		}
		if head = append(head, c); len(head) > 32 {
			return "", nil, fmt.Errorf("%w: loose object header too long", ErrCorrupt)
		}
	}
	typ, num, ok := strings.Cut(string(head), " ")
	size, perr := strconv.ParseInt(num, 10, 64)
	if !ok || !validType(typ) || perr != nil || size < 0 || strconv.FormatInt(size, 10) != num {
		return "", nil, fmt.Errorf("%w: loose object header %q", ErrCorrupt, head)
	}
	if size > s.lim.maxObject() {
		return "", nil, fmt.Errorf("%w (%d bytes)", ErrTooLarge, size)
	}
	if err := s.b.Spend(1 + size/64); err != nil {
		return "", nil, err
	}
	var buf bytes.Buffer
	n, err := io.Copy(&buf, io.LimitReader(br, size+1))
	if err != nil {
		return "", nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if n != size {
		return "", nil, fmt.Errorf("%w: loose object size differs from its header", ErrCorrupt)
	}
	return typ, buf.Bytes(), nil
}

// ---- packs

type pack struct {
	name    string
	idx     File
	data    File
	version int   // of the index
	n       int64 // objects
	hsize   int64
	fanout  [256]uint32
	bad     error
	// table is the index's tables (version 2: the ids, CRCs and 32-bit
	// offsets; version 1: the offset and id records), read once when the
	// pack is opened, so that a lookup is a search in memory, not a pread
	// per probe. nil for an index whose tables are larger than
	// maxIndexTable: then find reads them.
	table []byte
	// ends: every entry's offset, sorted (endOf); made once
	endsOnce sync.Once
	ends     []int64
}

// maxIndexTable bounds the id table of one pack index held in memory.
const maxIndexTable = 64 << 20

func idxNamesOf(names []string) []string {
	sorted := slices.Clone(names)
	sort.Strings(sorted)
	var out []string
	for _, n := range sorted {
		if base, ok := strings.CutSuffix(n, ".idx"); ok {
			out = append(out, strconv.Quote(base))
		}
	}
	return out
}

// openPacks opens every pack of a supplier that has an index. A pack that
// cannot be opened is kept as bad, so that a lookup in it reports it; a pack
// that vanishes with fs.ErrNotExist between List and Open (a concurrent
// repack) is retried up to 3 times and never marked corrupt. A
// multi-pack-index is not read: the per-pack indexes it summarizes are, and
// an object only a multi-pack-index could find is reported missing.
func openPacks(sup Supplier, a Algo) []*pack {
	packs, _, _, _ := listPacks(sup, a, nil, false)
	return packs
}

// listPacks lists pack/ and opens each listed .idx pack, retrying up to 3
// times if a listed .idx or .pack vanishes with fs.ErrNotExist mid-open.
// When checkSkip is true and the first listing's sorted .idx names match
// skipIf, it returns unchanged=true without opening any packs.
func listPacks(sup Supplier, a Algo, skipIf []string, checkSkip bool) (packs []*pack, idxNames []string, unchanged bool, err error) {
	for attempt := range 4 {
		names, lerr := sup.List("pack")
		if lerr != nil && !errors.Is(lerr, fs.ErrNotExist) {
			return nil, nil, false, lerr
		}
		idxNames = idxNamesOf(names)
		if attempt == 0 && checkSkip && slices.Equal(skipIf, idxNames) {
			return nil, idxNames, true, nil
		}
		var vanished bool
		packs, vanished = openPacksFromNames(sup, a, names)
		if !vanished || attempt == 3 {
			return packs, idxNames, false, nil
		}
		for _, p := range packs {
			p.close()
		}
	}
	return nil, nil, false, nil
}

func openPacksFromNames(sup Supplier, a Algo, names []string) (out []*pack, vanished bool) {
	sorted := slices.Clone(names)
	sort.Strings(sorted)
	for _, n := range sorted {
		base, ok := strings.CutSuffix(n, ".idx")
		if !ok {
			continue
		}
		idx, err := sup.Open("pack/" + n)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				vanished = true
			}
			continue
		}
		p := &pack{name: strconv.Quote(base), hsize: int64(a.Size()), idx: idx}
		if err := p.readIndexHeader(); err != nil {
			p.bad = err
		} else if p.data, err = sup.Open("pack/" + base + ".pack"); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				idx.Close()
				vanished = true
				continue
			}
			p.bad = fmt.Errorf("%w: pack %s: %v", ErrCorrupt, base, err)
			p.data = nil
		} else {
			var h [12]byte
			if _, err := p.data.ReadAt(h[:], 0); err != nil || string(h[:4]) != "PACK" ||
				(binary.BigEndian.Uint32(h[4:]) != 2 && binary.BigEndian.Uint32(h[4:]) != 3) {
				p.bad = fmt.Errorf("%w: pack %s: bad header", ErrCorrupt, base)
			}
		}
		out = append(out, p)
	}
	return out, vanished
}

func (p *pack) readIndexHeader() error {
	var h [8 + 256*4]byte
	if _, err := p.idx.ReadAt(h[:8], 0); err != nil {
		return fmt.Errorf("%w: pack index %s: %v", ErrCorrupt, p.name, err)
	}
	fan := int64(0)
	p.version = 1
	if string(h[:4]) == "\xfftOc" {
		if v := binary.BigEndian.Uint32(h[4:8]); v != 2 {
			return fmt.Errorf("%w: pack index %s: unsupported version %d", ErrCorrupt, p.name, v)
		}
		p.version, fan = 2, 8
	}
	if _, err := p.idx.ReadAt(h[:256*4], fan); err != nil {
		return fmt.Errorf("%w: pack index %s: %v", ErrCorrupt, p.name, err)
	}
	prev := uint32(0)
	for i := range p.fanout {
		p.fanout[i] = binary.BigEndian.Uint32(h[i*4:])
		if p.fanout[i] < prev {
			return fmt.Errorf("%w: pack index %s: fan-out not monotonic", ErrCorrupt, p.name)
		}
		prev = p.fanout[i]
	}
	p.n = int64(prev)
	need := fan + 1024 + p.n*(p.hsize+4)
	if p.version == 2 {
		need += p.n * 4
	}
	if need > p.idx.Size() {
		return fmt.Errorf("%w: pack index %s: truncated", ErrCorrupt, p.name)
	}
	rec := p.hsize
	if p.version == 1 {
		rec += 4
	}
	size := p.n * rec
	if p.version == 2 {
		size += p.n * 8 // the CRC and offset tables after the ids
	}
	if size <= maxIndexTable {
		t := make([]byte, size)
		if _, err := p.idx.ReadAt(t, p.tableStart()); err != nil {
			return fmt.Errorf("%w: pack index %s: %v", ErrCorrupt, p.name, err)
		}
		p.table = t
	}
	return nil
}

// idAt is the offset in the index of the i-th object's id.
func (p *pack) idAt(i int64) int64 {
	if p.version == 2 {
		return 8 + 1024 + i*p.hsize
	}
	return 1024 + i*(4+p.hsize) + 4
}

// idxAt reads len(buf) bytes of the index at off: from the table in memory
// when it holds them, else from the index file.
func (p *pack) idxAt(buf []byte, off int64) ([]byte, error) {
	if p.table != nil {
		start := off - p.tableStart()
		if start >= 0 && start+int64(len(buf)) <= int64(len(p.table)) {
			return p.table[start : start+int64(len(buf))], nil
		}
	}
	if _, err := p.idx.ReadAt(buf, off); err != nil {
		return nil, fmt.Errorf("%w: pack index %s: %v", ErrCorrupt, p.name, err)
	}
	return buf, nil
}

// endOf returns where the entry at off ends: the next entry's offset, or
// last (the trailer) for the last entry. The sorted offsets are made from
// the index once; an index not held in memory gives last.
func (p *pack) endOf(off, last int64) int64 {
	p.endsOnce.Do(func() {
		if p.table == nil {
			return
		}
		ends := make([]int64, 0, p.n)
		for i := range p.n {
			o, err := p.offsetAt(i)
			if err != nil {
				return
			}
			ends = append(ends, o)
		}
		slices.Sort(ends)
		p.ends = ends
	})
	i, found := slices.BinarySearch(p.ends, off)
	if found && i+1 < len(p.ends) {
		return p.ends[i+1]
	}
	return last
}

// offsetAt returns the pack offset of the i-th object of the index.
func (p *pack) offsetAt(i int64) (int64, error) {
	var o [8]byte
	if p.version == 1 {
		b, err := p.idxAt(o[:4], p.idAt(i)-4)
		if err != nil {
			return 0, err
		}
		return int64(binary.BigEndian.Uint32(b)), nil
	}
	offTable := 8 + 1024 + p.n*p.hsize + p.n*4
	b, err := p.idxAt(o[:4], offTable+i*4)
	if err != nil {
		return 0, err
	}
	v := binary.BigEndian.Uint32(b)
	if v&0x80000000 == 0 {
		return int64(v), nil
	}
	b, err = p.idxAt(o[:], offTable+p.n*4+int64(v&0x7fffffff)*8)
	if err != nil {
		return 0, err
	}
	return int64(binary.BigEndian.Uint64(b)), nil
}

// tableStart is the offset in the index of the first byte of table.
func (p *pack) tableStart() int64 {
	if p.version == 2 {
		return p.idAt(0)
	}
	return p.idAt(0) - 4
}

// find returns the offset in the pack of the object with binary id bin.
func (p *pack) find(bin []byte) (int64, bool, error) {
	if p.bad != nil {
		return 0, false, p.bad
	}
	lo, hi := int64(0), int64(p.fanout[bin[0]])
	if bin[0] > 0 {
		lo = int64(p.fanout[bin[0]-1])
	}
	buf := make([]byte, p.hsize)
	idAt := p.idAt
	for lo < hi {
		mid := (lo + hi) / 2
		got, err := p.idxAt(buf, idAt(mid))
		if err != nil {
			return 0, false, err
		}
		switch c := bytes.Compare(got, bin); {
		case c == 0:
			var o [8]byte
			if p.version == 1 {
				b, err := p.idxAt(o[:4], idAt(mid)-4)
				if err != nil {
					return 0, false, err
				}
				return int64(binary.BigEndian.Uint32(b)), true, nil
			}
			offTable := 8 + 1024 + p.n*p.hsize + p.n*4
			b, err := p.idxAt(o[:4], offTable+mid*4)
			if err != nil {
				return 0, false, err
			}
			v := binary.BigEndian.Uint32(b)
			if v&0x80000000 == 0 {
				return int64(v), true, nil
			}
			if _, err := p.idx.ReadAt(o[:], offTable+p.n*4+int64(v&0x7fffffff)*8); err != nil {
				return 0, false, fmt.Errorf("%w: pack index %s: large offset: %v", ErrCorrupt, p.name, err)
			}
			big := binary.BigEndian.Uint64(o[:])
			if big > 1<<62 {
				return 0, false, fmt.Errorf("%w: pack index %s: large offset out of range", ErrCorrupt, p.name)
			}
			return int64(big), true, nil
		case c < 0:
			lo = mid + 1
		default:
			hi = mid
		}
	}
	return 0, false, nil
}

const (
	objCommit   = 1
	objTree     = 2
	objBlob     = 3
	objTag      = 4
	objOfsDelta = 6
	objRefDelta = 7
)

var packTypes = [...]string{objCommit: "commit", objTree: "tree", objBlob: "blob", objTag: "tag"}

func (s *Store) cacheGet(k cacheKey) (cached, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cache[k]
	return c, ok
}

func (s *Store) cachePut(k cacheKey, c cached) {
	size := int64(len(c.data)) + 64
	if size > s.lim.cacheBytes()/4 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.cache[k]; ok {
		return
	}
	for s.cacheSize+size > s.lim.cacheBytes() && len(s.cacheList) > 0 {
		old := s.cacheList[0]
		s.cacheList = s.cacheList[1:]
		s.cacheSize -= int64(len(s.cache[old].data)) + 64
		delete(s.cache, old)
	}
	s.cache[k] = c
	s.cacheList = append(s.cacheList, k)
	s.cacheSize += size
}

// readPacked unpacks the object at off, following its delta chain. The
// result is not yet verified.
func (s *Store) readPacked(p *pack, off int64, depth int, held int64, rs *readState) (string, []byte, error) {
	var deltas [][]byte
	deltaBytes := held
	var typ string
	var data []byte
	var keys []cacheKey // offsets of the chain, outermost first
	for {
		if depth+len(deltas) > s.lim.maxChain() {
			return "", nil, fmt.Errorf("%w: delta chain longer than %d", ErrTooLarge, s.lim.maxChain())
		}
		k := cacheKey{p, off}
		if c, ok := s.cacheGet(k); ok {
			typ, data = c.typ, c.data
			break
		}
		keys = append(keys, k)
		if off < 12 || off >= p.data.Size() {
			return "", nil, fmt.Errorf("%w: pack %s: offset %d outside the pack", ErrCorrupt, p.name, off)
		}
		br := bufio.NewReaderSize(io.NewSectionReader(p.data, off, p.data.Size()-off), 4096)
		c, err := br.ReadByte()
		if err != nil {
			return "", nil, fmt.Errorf("%w: pack %s: %v", ErrCorrupt, p.name, err)
		}
		kind := int(c>>4) & 7
		size := int64(c & 15)
		for shift := uint(4); c&0x80 != 0; shift += 7 {
			if c, err = br.ReadByte(); err != nil || shift > 57 {
				return "", nil, fmt.Errorf("%w: pack %s: object header", ErrCorrupt, p.name)
			}
			size |= int64(c&0x7f) << shift
		}
		switch kind {
		case objCommit, objTree, objBlob, objTag:
			if data, err = s.inflate(br, size); err != nil {
				return "", nil, err
			}
			typ = packTypes[kind]
		case objOfsDelta:
			c, err := br.ReadByte()
			if err != nil {
				return "", nil, fmt.Errorf("%w: pack %s: delta offset", ErrCorrupt, p.name)
			}
			back := int64(c & 0x7f)
			for c&0x80 != 0 {
				if c, err = br.ReadByte(); err != nil || back > 1<<55 {
					return "", nil, fmt.Errorf("%w: pack %s: delta offset", ErrCorrupt, p.name)
				}
				back = (back+1)<<7 | int64(c&0x7f)
			}
			if back <= 0 || back > off {
				return "", nil, fmt.Errorf("%w: pack %s: delta base outside the pack", ErrCorrupt, p.name)
			}
			d, err := s.inflate(br, size)
			if err != nil {
				return "", nil, err
			}
			if deltaBytes += size; deltaBytes > s.lim.maxObject() {
				return "", nil, fmt.Errorf("%w: delta chain", ErrTooLarge)
			}
			deltas = append(deltas, d)
			off -= back
			continue
		case objRefDelta:
			base := make([]byte, p.hsize)
			if _, err := io.ReadFull(br, base); err != nil {
				return "", nil, fmt.Errorf("%w: pack %s: delta base id", ErrCorrupt, p.name)
			}
			d, err := s.inflate(br, size)
			if err != nil {
				return "", nil, err
			}
			if deltaBytes += size; deltaBytes > s.lim.maxObject() {
				return "", nil, fmt.Errorf("%w: delta chain", ErrTooLarge)
			}
			deltas = append(deltas, d)
			if typ, data, err = s.read(hex.EncodeToString(base), depth+len(deltas), deltaBytes, rs); err != nil {
				return "", nil, fmt.Errorf("delta base: %w", err)
			}
		default:
			return "", nil, fmt.Errorf("%w: pack %s: object type %d", ErrCorrupt, p.name, kind)
		}
		break
	}
	// keys[len(deltas)] (if present) is the base read here; keys[i] the
	// object that deltas[i] produces.
	if len(keys) > len(deltas) {
		s.cachePut(keys[len(deltas)], cached{typ, data})
	}
	for i := len(deltas) - 1; i >= 0; i-- {
		var err error
		if data, err = applyDelta(data, deltas[i], s.lim.maxObject()); err != nil {
			return "", nil, err
		}
		s.cachePut(keys[i], cached{typ, data})
	}
	return typ, data, nil
}

func deltaSize(d []byte) (int64, []byte, bool) {
	var v int64
	for shift := uint(0); ; shift += 7 {
		if len(d) == 0 || shift > 56 {
			return 0, nil, false
		}
		c := d[0]
		d = d[1:]
		v |= int64(c&0x7f) << shift
		if c&0x80 == 0 {
			return v, d, true
		}
	}
}

// applyDelta applies a pack delta to base.
func applyDelta(base, d []byte, limit int64) ([]byte, error) {
	bad := func(what string) ([]byte, error) { return nil, fmt.Errorf("%w: delta: %s", ErrCorrupt, what) }
	srcSize, d, ok := deltaSize(d)
	if !ok || srcSize != int64(len(base)) {
		return bad("base size")
	}
	dstSize, d, ok := deltaSize(d)
	if !ok {
		return bad("result size")
	}
	if dstSize > limit {
		return nil, fmt.Errorf("%w (%d bytes)", ErrTooLarge, dstSize)
	}
	out := make([]byte, 0, min(dstSize, 1<<26))
	for len(d) > 0 {
		c := d[0]
		d = d[1:]
		switch {
		case c&0x80 != 0:
			var off, n int64
			for i := uint(0); i < 4; i++ {
				if c&(1<<i) != 0 {
					if len(d) == 0 {
						return bad("truncated copy")
					}
					off |= int64(d[0]) << (8 * i)
					d = d[1:]
				}
			}
			for i := uint(0); i < 3; i++ {
				if c&(0x10<<i) != 0 {
					if len(d) == 0 {
						return bad("truncated copy")
					}
					n |= int64(d[0]) << (8 * i)
					d = d[1:]
				}
			}
			if n == 0 {
				n = 0x10000
			}
			if off+n > int64(len(base)) || int64(len(out))+n > dstSize {
				return bad("copy out of range")
			}
			out = append(out, base[off:off+n]...)
		case c != 0:
			n := int(c)
			if n > len(d) || int64(len(out)+n) > dstSize {
				return bad("insert out of range")
			}
			out = append(out, d[:n]...)
			d = d[n:]
		default:
			return bad("reserved instruction")
		}
	}
	if int64(len(out)) != dstSize {
		return bad("result size differs")
	}
	return out, nil
}

// ---- trees and commits

// Tree entry modes.
const (
	ModeFile    = 0o100644
	ModeExec    = 0o100755
	ModeSymlink = 0o120000
	ModeGitlink = 0o160000
	ModeTree    = 0o040000
)

// TreeEntry is one entry of a tree object.
type TreeEntry struct {
	Mode uint32 // one of the Mode constants
	Name string
	ID   string // hexadecimal
}

// ParseTree parses a tree object strictly. It rejects what git's own
// checks reject and what would make "the tree at this id" ambiguous:
//
//   - a mode other than a file (100644, 100755, and 100664 as old versions
//     of git wrote it, read as 100644), a symlink, a gitlink or a tree;
//   - an empty name, ".", "..", a name with a slash, and, unless allowDotGit,
//     ".git" in any ASCII case;
//   - two entries with the same name, whatever their types;
//   - entries not in git's order (by name, a tree's name followed by "/").
//
// Names that differ only in case or Unicode normalization are accepted: they
// are distinct to git and exist in real history. What a file system that
// folds them holds is decided by the directory listing, not here.
func ParseTree(a Algo, data []byte, allowDotGit bool) ([]TreeEntry, error) {
	var out []TreeEntry
	seen := map[string]bool{}
	prev := ""
	hs := a.Size()
	for len(data) > 0 {
		sp := bytes.IndexByte(data, ' ')
		if sp <= 0 || sp > 7 {
			return nil, fmt.Errorf("%w: tree: malformed mode", ErrCorrupt)
		}
		var mode uint32
		for _, c := range data[:sp] {
			if c < '0' || c > '7' {
				return nil, fmt.Errorf("%w: tree: malformed mode", ErrCorrupt)
			}
			mode = mode<<3 | uint32(c-'0')
		}
		data = data[sp+1:]
		nul := bytes.IndexByte(data, 0)
		if nul < 0 || len(data) < nul+1+hs {
			return nil, fmt.Errorf("%w: tree: truncated entry", ErrCorrupt)
		}
		name := string(data[:nul])
		id := hex.EncodeToString(data[nul+1 : nul+1+hs])
		data = data[nul+1+hs:]
		switch mode {
		case ModeFile, ModeExec, ModeSymlink, ModeGitlink, ModeTree:
		case 0o100664:
			mode = ModeFile
		default:
			return nil, fmt.Errorf("%w: tree: entry %q has unsupported mode %o", ErrCorrupt, name, mode)
		}
		switch {
		case name == "" || name == "." || name == ".." || strings.Contains(name, "/"):
			return nil, fmt.Errorf("%w: tree: unsafe entry name %q", ErrCorrupt, name)
		case !allowDotGit && strings.EqualFold(name, ".git"):
			return nil, fmt.Errorf("%w: tree: entry named %q", ErrCorrupt, name)
		case seen[name]:
			return nil, fmt.Errorf("%w: tree: duplicate entry %q", ErrCorrupt, name)
		}
		seen[name] = true
		key := name
		if mode == ModeTree {
			key += "/"
		}
		if len(out) > 0 && key <= prev {
			return nil, fmt.Errorf("%w: tree: entry %q out of order", ErrCorrupt, name)
		}
		prev = key
		out = append(out, TreeEntry{Mode: mode, Name: name, ID: id})
	}
	return out, nil
}

// Commit is the part of a commit object the ledger uses.
type Commit struct {
	Tree    string
	Parents []string
	Time    int64 // committer time
	Message []byte
}

// ParseCommit parses a commit object.
func ParseCommit(a Algo, data []byte) (*Commit, error) {
	c := &Commit{}
	head, msg, _ := bytes.Cut(data, []byte("\n\n"))
	c.Message = msg
	for i, line := range strings.Split(string(head), "\n") {
		k, v, _ := strings.Cut(line, " ")
		switch {
		case i == 0:
			if x, ok := AlgoOf(v); k != "tree" || !ok || x != a {
				return nil, fmt.Errorf("%w: commit without a tree line", ErrCorrupt)
			}
			c.Tree = v
		case k == "parent":
			if x, ok := AlgoOf(v); !ok || x != a {
				return nil, fmt.Errorf("%w: commit with a malformed parent", ErrCorrupt)
			}
			c.Parents = append(c.Parents, v)
		case k == "committer":
			f := strings.Fields(v)
			if len(f) >= 2 {
				c.Time, _ = strconv.ParseInt(f[len(f)-2], 10, 64)
			}
		}
	}
	if c.Tree == "" {
		return nil, fmt.Errorf("%w: commit without a tree line", ErrCorrupt)
	}
	return c, nil
}

// Peel reads id and follows tags until a commit or tree: it returns the id
// and type of that object, and the commit when it is one.
func (s *Store) Peel(id string) (string, string, *Commit, error) {
	for range 10 {
		typ, data, err := s.Read(id)
		if err != nil {
			return "", "", nil, err
		}
		switch typ {
		case "commit":
			c, err := ParseCommit(s.algo, data)
			return id, typ, c, err
		case "tree":
			return id, typ, nil, nil
		case "tag":
			line, _, _ := bytes.Cut(data, []byte{'\n'})
			t, ok := strings.CutPrefix(string(line), "object ")
			if x, valid := AlgoOf(t); !ok || !valid || x != s.algo {
				return "", "", nil, fmt.Errorf("%w: tag %s without an object line", ErrCorrupt, id)
			}
			id = t
		default:
			return "", "", nil, fmt.Errorf("object %s is a %s, not a commit or tree", id, typ)
		}
	}
	return "", "", nil, fmt.Errorf("object %s: too many nested tags", id)
}

// Budget returns the budget the store draws on.
func (s *Store) Budget() *Budget { return s.b }
