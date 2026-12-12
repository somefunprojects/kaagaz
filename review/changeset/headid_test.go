package changeset

import (
	"context"
	"testing"
)

// R22.2: refs are never Load's own default, HeadID or not.
func TestLoadStillRefusesEmptyBase(t *testing.T) {
	if _, err := (&repo{}).rev(""); err == nil {
		t.Fatal(`rev("") resolved`)
	}
	if id, err := HeadID(context.Background(), t.TempDir()); id != "" || err == nil {
		t.Fatalf("outside a repository: %q, %v", id, err)
	}
}
