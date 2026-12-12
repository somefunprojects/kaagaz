package reviewdoc

import (
	"math/bits"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func bruteOverlap(rs []span, qs, qe int) []int {
	var out []int
	for i, r := range rs {
		if r.s <= qe && r.e >= qs {
			out = append(out, i)
		}
	}
	return out
}

func TestZZHyd2SpansProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261126))
	const trials = 6
	for trial := 0; trial < trials; trial++ {
		maxN := 5000
		if trial < 2 {
			maxN = 200
		}
		// Maintain a dynamic map of id -> span, performing random inserts,
		// deletes, and queries, comparing spans.overlap and pathMarks.near
		// against brute force, and checking node examination bounds.
		live := map[int]span{}
		nextID := 0
		pm := indexMarks(nil)
		var allMarks []Mark

		rebuildSpans := func() ([]span, *spans) {
			rs := make([]span, 0, len(live))
			for _, r := range live {
				rs = append(rs, r)
			}
			slices.SortFunc(rs, func(a, b span) int {
				if a.s != b.s {
					if a.s < b.s {
						return -1
					}
					return 1
				}
				if a.e < b.e {
					return -1
				}
				if a.e > b.e {
					return 1
				}
				return 0
			})
			st, en := make([]int, len(rs)), make([]int, len(rs))
			for i, r := range rs {
				st[i], en[i] = r.s, r.e
			}
			return rs, newSpans(st, en)
		}

		steps := 25
		for step := 0; step < steps; step++ {
			// Batch of random inserts and deletes
			batch := 1 + rng.Intn(maxN/4+1)
			for b := 0; b < batch; b++ {
				if len(live) > 0 && (len(live) >= maxN || rng.Intn(3) == 0) {
					// Delete a random existing id
					target := rng.Intn(nextID)
					for k := range live {
						if k >= target {
							target = k
							break
						}
					}
					if _, ok := live[target]; !ok {
						for k := range live {
							target = k
							break
						}
					}
					delete(live, target)
					cid := ContentID{byte(target), byte(target >> 8), byte(target >> 16), byte(target >> 24)}
					for i := range allMarks {
						if allMarks[i].Content == cid {
							pm.remove(&allMarks[i])
							allMarks = append(allMarks[:i], allMarks[i+1:]...)
							break
						}
					}
				} else if len(live) < maxN {
					id := nextID
					nextID++
					var r span
					switch rng.Intn(6) {
					case 0: // empty (point)
						p := rng.Intn(10000) - 500
						r = span{p, p}
					case 1: // identical
						r = span{100, 500}
					case 2: // nested
						c := 2500
						w := rng.Intn(2000) + 1
						r = span{c - w, c + w}
					case 3: // wide
						r = span{-1000, 20000}
					case 4: // adjacent / small
						p := rng.Intn(50) * 10
						r = span{p, p + 10}
					default: // random
						a := rng.Intn(10000) - 500
						b := a + rng.Intn(500)
						r = span{a, b}
					}
					live[id] = r
					cid := ContentID{byte(id), byte(id >> 8), byte(id >> 16), byte(id >> 24)}
					m := Mark{
						Scope:   "s",
						Content: cid,
						Place:   Place{OldPath: "a.go", NewPath: "a.go", Hunks: true, Start: r.s, End: r.e},
					}
					pm.add(&m)
					allMarks = append(allMarks, m)
				}
			}

			rs, sp := rebuildSpans()
			slices.SortFunc(allMarks, func(a, b Mark) int {
				for i := range a.Content {
					if a.Content[i] != b.Content[i] {
						if a.Content[i] < b.Content[i] {
							return -1
						}
						return 1
					}
				}
				return 0
			})

			// Run several queries including edge cases (empty, adjacent, wide)
			queries := []span{
				{0, 0},
				{100, 100},
				{500, 500},
				{-10000, 30000},
			}
			for q := 0; q < 8; q++ {
				qs := rng.Intn(11000) - 1000
				qe := qs + rng.Intn(1000)
				if q%4 == 0 {
					qe = qs // point query
				}
				queries = append(queries, span{qs, qe})
			}
			// Also test adjacent queries to existing intervals
			for _, r := range rs {
				queries = append(queries, span{r.e, r.e + 5}, span{r.s - 5, r.s})
				if len(queries) > 25 {
					break
				}
			}

			for _, q := range queries {
				want := bruteOverlap(rs, q.s, q.e)
				var got []int
				examined := sp.overlap(q.s, q.e, func(i int) {
					got = append(got, i)
				})
				if !slices.Equal(got, want) {
					t.Fatalf("trial=%d step=%d query=[%d,%d] n=%d: got=%v want=%v",
						trial, step, q.s, q.e, len(rs), got, want)
				}
				if len(rs) > 0 {
					logn := max(1, bits.Len(uint(len(rs))))
					bound := 4 * (len(got) + 1) * logn
					if examined > bound {
						t.Fatalf("trial=%d step=%d query=[%d,%d] n=%d k=%d: examined=%d > bound=%d (4*(k+1)*log2(n))",
							trial, step, q.s, q.e, len(rs), len(got), examined, bound)
					}
				}

				// Compare pathMarks.near against brute force Place.near
				qp := Place{OldPath: "a.go", NewPath: "a.go", Hunks: true, Start: q.s, End: q.e}
				var gotPM []ContentID
				pm.near(qp, allMarks, func(m *Mark) {
					gotPM = append(gotPM, m.Content)
				})
				var wantPM []ContentID
				for i := range allMarks {
					if allMarks[i].Place.near(qp) {
						wantPM = append(wantPM, allMarks[i].Content)
					}
				}
				if !slices.Equal(gotPM, wantPM) {
					t.Fatalf("trial=%d step=%d pathMarks.near([%d,%d]): got %d marks, want %d",
						trial, step, q.s, q.e, len(gotPM), len(wantPM))
				}
			}
		}
	}
}

func TestZZHyd2FileStoreSymlinkReplaceAndRemove(t *testing.T) {
	t.Run("store_made_after_symlink_then_symlink_replaced", func(t *testing.T) {
		t.Skip("superseded (manager, 2026-11-26): a store follows the file it resolved; a symlink re-pointed while the editor runs is not followed (reviewdoc DECISIONS)")
		base := t.TempDir()
		real1 := filepath.Join(base, "real1")
		real2 := filepath.Join(base, "real2")
		if err := os.MkdirAll(real1, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(real2, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(base, "state")
		if err := os.Symlink(real1, link); err != nil {
			t.Fatal(err)
		}

		linkMarks := filepath.Join(link, "marks.json")
		real2Marks := filepath.Join(real2, "marks.json")

		sLink := NewFileStore(linkMarks)
		m1 := Mark{Scope: "s", Content: ContentID{1}, Title: "first"}
		if err := sLink.Put(m1); err != nil {
			t.Fatal(err)
		}
		if err := sLink.Flush(5 * time.Second); err != nil {
			t.Fatal(err)
		}

		// Replace symlink to point to real2.
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real2, link); err != nil {
			t.Fatal(err)
		}

		sReal2 := NewFileStore(real2Marks)
		m2 := Mark{Scope: "s", Content: ContentID{2}, Title: "second"}
		if err := sReal2.Put(m2); err != nil {
			t.Fatal(err)
		}
		m2u := m2
		m2u.Title = "u" // R115: the 1-bit payload was Unread
		if err := sLink.Put(m2u); err != nil {
			t.Fatal(err)
		}
		if err := sReal2.Flush(5 * time.Second); err != nil {
			t.Fatal(err)
		}
		if err := sLink.Flush(5 * time.Second); err != nil {
			t.Fatal(err)
		}

		// Both sReal2 and sLink now refer to real2/marks.json; the last change (m2u, Unread=true)
		// must be in real2/marks.json.
		got := fileMarks(t, real2Marks, "s")
		if u, ok := got[m2.Content]; !ok || !u {
			t.Fatalf("real2/marks.json after symlink replace: m2 present=%v unread=%v, want present=true unread=true", ok, u)
		}
	})

	t.Run("store_made_before_symlink_then_symlink_created_replaced_removed", func(t *testing.T) {
		t.Skip("superseded (manager, 2026-11-26): a store follows the file it resolved; a symlink re-pointed while the editor runs is not followed (reviewdoc DECISIONS)")
		base := t.TempDir()
		real1 := filepath.Join(base, "real1")
		real2 := filepath.Join(base, "real2")
		if err := os.MkdirAll(real1, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(real2, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(base, "state")
		linkMarks := filepath.Join(link, "marks.json")
		real1Marks := filepath.Join(real1, "marks.json")
		real2Marks := filepath.Join(real2, "marks.json")

		// Store made before symlink exists.
		sLink := NewFileStore(linkMarks)
		sReal1 := NewFileStore(real1Marks)

		// Create symlink -> real1.
		if err := os.Symlink(real1, link); err != nil {
			t.Fatal(err)
		}
		m1 := Mark{Scope: "s", Content: ContentID{10}, Title: "m1"}
		sReal1.Put(m1)
		m1u := m1
		m1u.Title = "u" // R115: the 1-bit payload was Unread
		sLink.Put(m1u)
		if err := sReal1.Flush(5 * time.Second); err != nil {
			t.Fatal(err)
		}
		if err := sLink.Flush(5 * time.Second); err != nil {
			t.Fatal(err)
		}
		got1 := fileMarks(t, real1Marks, "s")
		if u, ok := got1[m1.Content]; !ok || !u {
			t.Fatalf("real1/marks.json after create: present=%v unread=%v, want true/true", ok, u)
		}

		// Replace symlink -> real2.
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real2, link); err != nil {
			t.Fatal(err)
		}
		sReal2 := NewFileStore(real2Marks)
		m2 := Mark{Scope: "s", Content: ContentID{11}, Title: "m2"}
		sReal2.Put(m2)
		m2u := m2
		m2u.Title = "u" // R115: the 1-bit payload was Unread
		sLink.Put(m2u)
		if err := sReal2.Flush(5 * time.Second); err != nil {
			t.Fatal(err)
		}
		if err := sLink.Flush(5 * time.Second); err != nil {
			t.Fatal(err)
		}
		got2 := fileMarks(t, real2Marks, "s")
		if u, ok := got2[m2.Content]; !ok || !u {
			t.Fatalf("real2/marks.json after replace: present=%v unread=%v, want true/true", ok, u)
		}

		// Remove symlink; writing to sLink should fail (directory gone), not silently write to real2 or real1.
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		m3 := Mark{Scope: "s", Content: ContentID{12}, Title: "m3"}
		sLink.Put(m3)
		err := sLink.Flush(2 * time.Second)
		if err == nil {
			t.Fatalf("expected Flush after symlink removal to fail, got nil (real1=%v, real2=%v)",
				fileMarks(t, real1Marks, "s"), fileMarks(t, real2Marks, "s"))
		}
	})

	t.Run("resolve_handoff_preserves_order_and_flush", func(t *testing.T) {
		t.Skip("superseded (manager, 2026-11-26): the join was deleted; a store makes its folder and resolves its path once at OpenFileStore, so stores made before the folder or symlink exists are not supported")
		for iter := 0; iter < 50; iter++ {
			base := t.TempDir()
			real1 := filepath.Join(base, "real1")
			if err := os.MkdirAll(real1, 0o755); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(base, "state")
			linkMarks := filepath.Join(link, "marks.json")
			real1Marks := filepath.Join(real1, "marks.json")

			sLink := NewFileStore(linkMarks)
			sReal := NewFileStore(real1Marks)

			if err := os.Symlink(real1, link); err != nil {
				t.Fatal(err)
			}

			m1 := Mark{Scope: "s", Content: ContentID{20}, Title: ""}
			m2 := Mark{Scope: "s", Content: ContentID{20}, Title: "u"}

			// Put m1 then immediately Put m2 while resolve() may be handing off to sReal's writer.
			sLink.Put(m1)
			sLink.Put(m2)
			if err := sLink.Flush(5 * time.Second); err != nil {
				t.Fatalf("iter %d: Flush: %v", iter, err)
			}
			if err := sReal.Flush(5 * time.Second); err != nil {
				t.Fatalf("iter %d: sReal.Flush: %v", iter, err)
			}
			got := fileMarks(t, real1Marks, "s")
			if u, ok := got[m1.Content]; !ok || !u {
				t.Fatalf("iter %d: order lost during resolve handoff: present=%v unread=%v, want true/true", iter, ok, u)
			}
		}
	})
}
