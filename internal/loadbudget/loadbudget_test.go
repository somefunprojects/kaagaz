package loadbudget

import (
	"testing"
	"time"
)

// The budget is never under the quiet budget.
func TestBudgetScalesFromTheQuietBudget(t *testing.T) {
	Watch(t)
	q := 50 * time.Millisecond
	b, f := Budget(q), Factor()
	if b < q {
		t.Fatalf("Budget(%v) = %v, under the quiet budget", q, b)
	}
	t.Logf("factor %.2f, budget %v", f, b)
}
