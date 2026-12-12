package index

import (
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"sync"

	"github.com/somefunprojects/kaagaz/index/classify"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// Store holds per (language, blob) facts of one repository (keyed by git's
// common directory), so a file shared by many worktrees of the repository
// is analysed once. Facts never hold a path: paths come from a snapshot.
// It lives in memory; a per-repository disk store waits for a measurement
// that asks for it (note 11, attack point 6).
type Store struct {
	mu    sync.Mutex
	facts map[factKey]*facts
	stats StoreStats
}

// StoreStats counts work, for tests and diagnostics.
type StoreStats struct {
	Tokenized int // (language, blob) pairs scanned for token classes
	Parsed    int // (language, blob) pairs parsed for definitions
}

type factKey struct {
	lang string
	blob workspace.Blob
}

type facts struct {
	tokOnce, defOnce sync.Once
	spans            []classify.Span
	defs             []rawDef
}

type rawDef struct {
	Name, Kind, Container, Pkg string
	Off                        int
}

var (
	storesMu sync.Mutex
	stores   = map[string]*Store{}
)

// StoreFor returns the store of the repository a workspace belongs to.
func StoreFor(id workspace.ID) *Store {
	key := id.Common
	if key == "" {
		key = id.Root
	}
	storesMu.Lock()
	defer storesMu.Unlock()
	s := stores[key]
	if s == nil {
		s = &Store{facts: map[factKey]*facts{}}
		stores[key] = s
	}
	return s
}

// Stats returns the store's work counters.
func (s *Store) Stats() StoreStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

func (s *Store) get(lang string, b workspace.Blob) *facts {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := factKey{lang, b}
	f := s.facts[k]
	if f == nil {
		f = &facts{}
		s.facts[k] = f
	}
	return f
}

func (s *Store) count(f func(*StoreStats)) {
	s.mu.Lock()
	f(&s.stats)
	s.mu.Unlock()
}

func (s *Store) spans(l classify.Lang, b workspace.Blob, src []byte) []classify.Span {
	if l.Tokens == nil {
		return nil
	}
	f := s.get(l.Name, b)
	f.tokOnce.Do(func() {
		f.spans = l.Tokens(src)
		s.count(func(st *StoreStats) { st.Tokenized++ })
	})
	return f.spans
}

// goDefs returns the top-level Go definitions of a blob.
func (s *Store) goDefs(b workspace.Blob, src []byte) []rawDef {
	f := s.get("Go", b)
	f.defOnce.Do(func() {
		f.defs = parseGoDefs(src)
		s.count(func(st *StoreStats) { st.Parsed++ })
	})
	return f.defs
}

// parseGoDefs follows the earlier prototype (index/proto, archived at
// archive/index-proto-2026-11-27): funcs, methods (by receiver type), types,
// struct fields, interface methods, consts, vars.
func parseGoDefs(src []byte) []rawDef {
	fset := token.NewFileSet()
	f, _ := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if f == nil || f.Name == nil {
		return nil
	}
	pkg := f.Name.Name
	off := func(p token.Pos) int { return fset.Position(p).Offset }
	var out []rawDef
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			c, kind := "", "func"
			if d.Recv != nil && len(d.Recv.List) > 0 {
				kind = "method"
				c = recvName(d.Recv.List[0].Type)
			}
			out = append(out, rawDef{d.Name.Name, kind, c, pkg, off(d.Name.Pos())})
		case *ast.GenDecl:
			for _, sp := range d.Specs {
				switch sp := sp.(type) {
				case *ast.TypeSpec:
					out = append(out, rawDef{sp.Name.Name, "type", "", pkg, off(sp.Name.Pos())})
					switch t := sp.Type.(type) {
					case *ast.StructType:
						for _, fl := range t.Fields.List {
							for _, n := range fl.Names {
								out = append(out, rawDef{n.Name, "field", sp.Name.Name, pkg, off(n.Pos())})
							}
						}
					case *ast.InterfaceType:
						for _, m := range t.Methods.List {
							for _, n := range m.Names {
								out = append(out, rawDef{n.Name, "method", sp.Name.Name, pkg, off(n.Pos())})
							}
						}
					}
				case *ast.ValueSpec:
					k := "var"
					if d.Tok == token.CONST {
						k = "const"
					}
					for _, n := range sp.Names {
						if n.Name != "_" {
							out = append(out, rawDef{n.Name, k, "", pkg, off(n.Pos())})
						}
					}
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Off < out[j].Off })
	return out
}

func recvName(e ast.Expr) string {
	for {
		switch t := e.(type) {
		case *ast.StarExpr:
			e = t.X
		case *ast.IndexExpr:
			e = t.X
		case *ast.IndexListExpr:
			e = t.X
		case *ast.ParenExpr:
			e = t.X
		case *ast.Ident:
			return t.Name
		default:
			return ""
		}
	}
}
