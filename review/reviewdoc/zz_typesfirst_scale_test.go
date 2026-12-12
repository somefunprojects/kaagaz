package reviewdoc

import (
	"fmt"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/review/gounits"
)

// typeUses scans byName[name] linearly (and recomputes path.Dir on every
// candidate) for every identifier token, causing O(N^2 * L) runtime when
// many packages in a large section declare a common type name (e.g. Config).
func TestZZTypesFirstSameNameAcrossManyPackagesLinear(t *testing.T) {
	loadbudget.Watch(t)
	makeItems := func(n int) []*Item {
		var body []byte
		body = append(body, "type Config struct {\n"...)
		for j := range 100 {
			body = append(body, fmt.Sprintf("\tf%d *Config\n", j)...)
		}
		body = append(body, "}\n"...)
		items := make([]*Item, n)
		for i := range n {
			p := fmt.Sprintf("p%04d/config.go", i)
			items[i] = &Item{
				OldPath:  p,
				NewPath:  p,
				Header:   Header{Title: p},
				Decls:    []string{"type Config"},
				Flow:     &gounits.Flow{Values: []string{"Config"}, Types: []string{"Config"}},
				Excerpts: []Excerpt{{Parts: []Part{{Lines: true, TargetLine: 3, New: body}}}},
			}
		}
		return items
	}
	// Warm up once.
	_ = ByCalls(makeItems(50))
	start := time.Now()
	out := ByCalls(makeItems(700))
	elapsed := time.Since(start)
	if len(out) != 700 {
		t.Fatalf("got %d items, want 700", len(out))
	}
	// 2,000 distinct types take ~4ms; 700 same-named types should stay well
	// within the quiet budget (currently ~750ms due to O(N^2 * L) scan in typeUses).
	if budget := loadbudget.Budget(100 * time.Millisecond); elapsed > budget {
		t.Fatalf("ByCalls on 700 packages sharing type name Config took %v (budget %v; O(N^2 * L) scan in typeUses)", elapsed, budget)
	}
}
