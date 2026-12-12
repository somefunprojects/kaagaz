package lookupwire

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/lookup"
)

type whyReviewMovedSvc struct {
	tracker *FedTracker
}

func (s *whyReviewMovedSvc) Lookup(_ context.Context, r lookup.Request) (*lookup.Result, error) {
	// Simulates offGate returning ModeOff (no walk happened).
	return &lookup.Result{Kind: r.Kind, Fallback: lookup.NoteLookupsOff}, nil
}

func (s *whyReviewMovedSvc) LookupFast(_ context.Context, r lookup.Request) (*lookup.Result, lookup.Confirm, error) {
	// Simulate another request advancing the feed generation while leg 1 ran.
	s.tracker.Feed(func() (map[string]int64, uint64, []string) { return nil, 2, nil })
	return &lookup.Result{Kind: r.Kind, Layer: index.LayerLanguageServer}, func(context.Context) (*lookup.Result, bool, error) {
		return nil, true, nil
	}, nil
}

// SMALL: index/lookup/lookupwire/lookupwire.go:164-170 unconditionally appends
// NoteWalkedOther after l.ask(ctx, req), even when l.ask returned a ModeOff
// refusal (Layer == "", Fallback == NoteLookupsOff) that did not walk.
func TestZZWhyReviewAtFastMovedDoesNotTagModeOffAsWalked(t *testing.T) {
	tr := &FedTracker{}
	svc := &whyReviewMovedSvc{tracker: tr}
	gen := uint64(0)
	l := NewFedTracked(svc, tr, func() (map[string]int64, uint64, []string) {
		gen++
		return nil, gen, nil
	}).(Fast)

	v, conf, err := l.AtFast(context.Background(), "a.go", 1, 1, "X")
	if err != nil || conf != nil {
		t.Fatalf("AtFast: conf=%v err=%v", conf != nil, err)
	}
	if v.Fallback != lookup.NoteLookupsOff {
		t.Fatalf("setup: Fallback = %q, want %q", v.Fallback, lookup.NoteLookupsOff)
	}
	if len(v.Notes) != 0 {
		t.Fatalf("ModeOff refusal tagged as walked: Notes = %q, want empty", v.Notes)
	}
}
