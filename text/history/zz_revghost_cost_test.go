package history

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/marker"
)

// rev-ghost: cost. 3000 comments; the person cuts and undoes them many
// times; a keystroke after must stay cheap, and the undo too.
func TestRevGhostCostManyComments(t *testing.T) {
	loadbudget.Watch(t)
	var sb strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&sb, "line %05d text\n", i)
	}
	b, h, c := setup(sb.String())
	var ids []marker.ID
	for i := range 3000 {
		mk, err := b.AddMarker(marker.Spec{Start: i*16 + 5, End: i*16 + 10, Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, mk.ID)
	}
	var worstUndo, worstKey time.Duration
	for round := range 20 {
		c.tick(time.Second)
		edit(t, b, human, del(0, len(text(b))-16)) // cut nearly everything
		c.tick(time.Second)
		t0 := time.Now()
		gUndo(h, human)
		worstUndo = max(worstUndo, time.Since(t0))
		for k := range 50 {
			t0 = time.Now()
			edit(t, b, agent, ins(len(text(b))-1, "z"))
			_ = b.Snapshot().Markers()
			worstKey = max(worstKey, time.Since(t0))
			_ = k
		}
		_ = round
	}
	s := b.Snapshot()
	for _, id := range ids[:10] {
		if m, _ := s.Marker(id); m.Deleted {
			t.Fatalf("marker %d not back", id)
		}
	}
	t.Logf("worst undo %v, worst agent keystroke %v", worstUndo, worstKey)
	if worstKey > loadbudget.Budget(16*time.Millisecond) {
		t.Errorf("a keystroke took %v with 3000 comments after 20 cut/undo rounds", worstKey)
	}
	if worstUndo > loadbudget.Budget(100*time.Millisecond) {
		t.Errorf("an undo took %v with 3000 comments", worstUndo)
	}
}

var _ = buffer.Tx{}
