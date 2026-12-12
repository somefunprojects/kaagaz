package gounits

import (
	"hash/maphash"
	"sync"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Analyses carries each Go file's Analysis from Split to its second user
// in the same review load (review/reviewdoc's study), so each side of a
// file is parsed once per load, not twice (Stage 2 L1; DECISIONS.md 13).
//
// One Analyses belongs to one load: the loader makes it, SplitWith fills
// it, the document build takes from it and calls Done. An entry is handed
// out at most once and only for a FileChange whose every input to Analyze
// is the one it was made from: the path, status, content kind, both
// modes' regularity, and both sides' bytes (nil or not, length, and a
// seeded hash of the content, so bytes changed in place or a different
// read of the file both miss). A miss parses again; the result is the
// same as Analyze's either way. Safe for concurrent use; a nil *Analyses
// shares nothing.
type Analyses struct {
	mu   sync.Mutex
	seed maphash.Seed
	m    map[string][]shared // by f.Path()
	done bool
	// counts, for Stats
	kept, handed int
}

type shared struct {
	in inputs
	a  *Analysis
}

// inputs is everything Analyze reads of a FileChange.
type inputs struct {
	path             string
	status           changeset.Status
	content          changeset.Content
	oldReg, newReg   bool
	oldNil, newNil   bool
	oldLen, newLen   int
	oldHash, newHash uint64
}

// NewAnalyses returns an empty Analyses for one load.
func NewAnalyses() *Analyses {
	return &Analyses{seed: maphash.MakeSeed(), m: map[string][]shared{}}
}

func (an *Analyses) inputsOf(f *changeset.FileChange) inputs {
	return inputs{
		path: f.Path(), status: f.Status, content: f.Content,
		oldReg: f.Old.Mode.IsRegular(), newReg: f.New.Mode.IsRegular(),
		oldNil: f.Old.Data == nil, newNil: f.New.Data == nil,
		oldLen: len(f.Old.Data), newLen: len(f.New.Data),
		oldHash: maphash.Bytes(an.seed, f.Old.Data), newHash: maphash.Bytes(an.seed, f.New.Data),
	}
}

// analyze is Analyze(f), kept for the load's second user when a is not nil
// (and not done).
func (an *Analyses) analyze(f *changeset.FileChange) *Analysis {
	a := Analyze(f)
	if an == nil || a == nil {
		return a
	}
	in := an.inputsOf(f)
	an.mu.Lock()
	if !an.done {
		an.m[in.path] = append(an.m[in.path], shared{in, a})
		an.kept++
	}
	an.mu.Unlock()
	return a
}

// Analyze returns Analyze(f): the analysis Split made of the same inputs
// in this load, handed out once and then forgotten, or a new one.
func (an *Analyses) Analyze(f *changeset.FileChange) *Analysis {
	if an == nil || f == nil || !IsGo(f.Path()) {
		return Analyze(f)
	}
	an.mu.Lock()
	n := len(an.m[f.Path()])
	an.mu.Unlock()
	if n == 0 {
		return Analyze(f)
	}
	in := an.inputsOf(f) // hashing outside the lock
	an.mu.Lock()
	list := an.m[in.path]
	for i, s := range list {
		if s.in == in {
			list = append(list[:i:i], list[i+1:]...)
			if len(list) == 0 {
				delete(an.m, in.path)
			} else {
				an.m[in.path] = list
			}
			an.handed++
			an.mu.Unlock()
			return s.a
		}
	}
	an.mu.Unlock()
	return Analyze(f)
}

// Done ends the load's sharing: what is kept is dropped and nothing more
// is kept or handed out (Analyze then parses).
func (an *Analyses) Done() {
	if an == nil {
		return
	}
	an.mu.Lock()
	an.done, an.m = true, nil
	an.mu.Unlock()
}

// Stats says how many analyses this load kept (SplitWith) and how many it
// handed out to a second user instead of parsing again.
func (an *Analyses) Stats() (kept, handed int) {
	if an == nil {
		return 0, 0
	}
	an.mu.Lock()
	defer an.mu.Unlock()
	return an.kept, an.handed
}
