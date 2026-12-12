package lookup_test

import (
	"context"
	"strings"
	"testing"

	. "github.com/somefunprojects/kaagaz/index/lookup"
)

// rev-pos SMALL: a wire client that sends no name (an old client's "pos"
// is now dropped by the JSON decoder, R68) is told refs and def "take a
// name or a buffer position"; no buffer position exists on the wire, so the
// agent is pointed at something it cannot send.
func TestZZRevPosEmptyNameOffersPosition(t *testing.T) {
	f := newFx(t, nil)
	_, err := f.svc.Lookup(context.Background(), Request{Kind: KindRefs})
	if err == nil {
		t.Fatal("no error for an empty name")
	}
	if strings.Contains(err.Error(), "position") {
		t.Errorf("an agent with no name is offered a position: %v", err)
	}
}
