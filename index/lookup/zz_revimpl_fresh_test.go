package lookup_test

// Reviewer (rev-nav-impl), the builder's doubt on the name check: the file
// changes on disk after the query's snapshot and gopls reads the new bytes
// (it reads disk itself; the client converts against disk now, so its
// columns are right for the new text). finish checks those coordinates
// against the snapshot: for references the asked name refuses a shifted
// line; for implementations "any whole identifier" passes, and the hit is
// marked fresh, with Disk the snapshot's bytes, at another type. An editor
// tab still showing those bytes (clean, not yet reloaded) then lands on it
// (sameText: SeenHash == hit.Disk).

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

const (
	revImplB1 = "package impl\n\ntype Shape interface{ Area() int }\n\ntype Other struct{}\ntype Sq struct{}\n"
	// a line gone above: Sq is at line 5 now, where Other was
	revImplB2 = "package impl\ntype Shape interface{ Area() int }\n\ntype Other struct{}\ntype Sq struct{}\n"
)

type revImplShifter struct {
	fakels.LS
	file string
	loc  Loc
}

func (s *revImplShifter) answer() (Answer, error) {
	if err := os.WriteFile(s.file, []byte(revImplB2), 0o644); err != nil { // gopls reads the new bytes
		return Answer{}, err
	}
	return Answer{Locs: []Loc{s.loc}}, nil
}

func (s *revImplShifter) References(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return s.answer()
}

func (s *revImplShifter) Implementations(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return s.answer()
}

func TestZZRevImplShiftedLineIsNotFresh(t *testing.T) {
	for _, k := range []Kind{KindRefs, KindImpl} {
		t.Run(k.String(), func(t *testing.T) {
			f := newFx(t, map[string]string{"impl/x.go": revImplB1})
			file := filepath.Join(f.root, "impl", "x.go")
			// Sq in the new bytes: line 5, column 6 (the snapshot has Other there)
			ls := &revImplShifter{file: file, loc: Loc{Path: file, Line: 5, Col: 6}}
			svc := New(f.ws, ls)
			name := "Shape"
			if k == KindRefs {
				name = "Sq" // a reference to Sq, asked at the old Sq
			}
			col := 6
			line := 3
			if k == KindRefs {
				line = 6
			}
			res, err := svc.Lookup(context.Background(), Request{Kind: k, Pos: &Pos{Path: "impl/x.go", Line: line, Col: col}, Name: name})
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range res.Hits {
				if h.Path == "impl/x.go" && h.Line == 5 && !h.Stale {
					t.Fatalf("%s: a hit at the snapshot's %q marked fresh: %+v", k, h.Text, h.Hit)
				}
			}
		})
	}
}
