package gitlist

import (
	"maps"
	"testing"
)

// R117 B 3b review (last), 3eec8f95d: git's unreadable-folder warning read
// to the first "/': ". A folder below another whose name starts with "': "
// holds "/': " inside its own path: the row must be that folder, not its
// parent with the rest taken for git's reason.
func TestR117b3blastUnreadableNameHoldsSlashQuoteColon(t *testing.T) {
	stderr := []byte("warning: could not open directory 'a/': b/': Permission denied\n" +
		"warning: could not open directory 'c/': Permission denied\n")
	got := unreadableDirs(stderr)
	want := map[string]string{"a/': b/": "Permission denied", "c/": "Permission denied"}
	if !maps.Equal(got, want) {
		t.Errorf("unreadableDirs = %q, want %q", got, want)
	}
}
