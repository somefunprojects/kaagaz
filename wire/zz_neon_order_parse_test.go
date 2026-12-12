package wire

import (
	"encoding/json"
	"strings"
	"testing"
)

// Empty input clears the order; a non-empty file containing only a "# title"
// with no stops must be refused, not accepted as the empty (clearing) order.
func TestZZNeonOrderTitleOnlyRefused(t *testing.T) {
	title, parts, ps := ParseOrder("# Request path\n")
	if len(ps) == 0 {
		t.Fatalf("title-only order accepted without error (title=%q, parts=%v); would silently clear active order", title, parts)
	}
}

// An order that passes ParseOrder and CheckOrder (500 stops with valid notes
// within TourMaxWords and TourMaxBytes) must fit in a single wire frame
// (MaxFrame) instead of failing at transport framing.
func TestZZNeonOrderMaxStopsFitsWireFrame(t *testing.T) {
	note := strings.Repeat("a", TourMaxBytes) // 1 word, TourMaxBytes bytes
	var b strings.Builder
	for range OrderMaxStops {
		b.WriteString(note)
		b.WriteString("\npkg/internal/service/handler/request_pipeline_handler.go:1\n\n")
	}
	title, parts, ps := ParseOrder(b.String())
	if len(ps) > 0 {
		return // cleanly refused before hitting wire framing
	}
	raw, err := json.Marshal(ShowRequest{Kind: ShowReviewOrder, Title: title, Tour: parts})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > MaxFrame {
		t.Fatalf("ParseOrder accepted %d-stop order whose JSON (%d bytes) exceeds wire.MaxFrame (%d bytes)", len(parts), len(raw), MaxFrame)
	}
}
