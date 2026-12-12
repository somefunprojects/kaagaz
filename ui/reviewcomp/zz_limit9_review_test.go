package reviewcomp

import "testing"

// Review of limit #9's fix (badgeOf checks sameCopyFC on this build's tints
// too). Attack: the base moves under a painted copy whose text stays the
// same, so the copy keeps its document (findCopyDoc matches New only) while
// its change gains a real endings or BOM change and moves on the page with
// the reader on it (a ghost). The new head must show its own badge.
func TestZZL9RBaseMovesUnderSameCopyKeepsRealBadge(t *testing.T) {
	for _, tc := range []struct {
		name, newZ, old1, old2, want string
	}{
		{"crlf", "package z\n\nfunc zf() int {\n\treturn 2\n}\n",
			"package z\n\nfunc zf() int {\n\treturn 1\n}\n",
			"package z\r\n\nfunc zf() int {\n\treturn 1\n}\n",
			"line endings changed"},
		{"bom_added", "\xef\xbb\xbfpackage z\n\nfunc zf() int {\n\treturn 2\n}\n",
			"\xef\xbb\xbfpackage z\n\nfunc zf() int {\n\treturn 1\n}\n",
			"package z\n\nfunc zf() int {\n\treturn 1\n}\n",
			"byte order mark changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newL9Rig(t)
			r.old["z_file.go"] = tc.old1
			r.load(tc.newZ, false, true)
			r.want("premise, painted copy without the change", "")
			r.old["z_file.go"] = tc.old2
			r.load(tc.newZ, true, false)
			t.Logf("ghosts: %d", len(r.src.ghosts))
			r.load(tc.newZ, false, true)
			r.want("painted new head, base moved, same text", tc.want)
		})
	}
}

// The same with no ghost (the copy does not move: reader elsewhere).
func TestZZL9RBaseMovesNoGhostKeepsRealBadge(t *testing.T) {
	newZ := "package z\n\nfunc zf() int {\n\treturn 2\n}\n"
	r := newL9Rig(t)
	r.old["z_file.go"] = "package z\n\nfunc zf() int {\n\treturn 1\n}\n"
	r.load(newZ, false, true)
	r.want("premise", "")
	r.old["z_file.go"] = "package z\r\n\nfunc zf() int {\n\treturn 1\n}\n"
	r.load(newZ, false, true)
	r.want("painted head, base moved, same text", "line endings changed")
}

// The base moves under the same copy text the other way: the endings change
// goes away and the item moves later, past the ghost that shares its
// document. The ghost's stale badge must not show (limit 9, same New).
func TestZZL9RBaseMovesSameCopyDropsStaleBadge(t *testing.T) {
	newZ := "package z\n\nfunc zf() int {\n\treturn 4\n}\n"
	r := newL9Rig(t)
	r.old["z_file.go"] = "package z\r\n\nfunc zf() int {\n\treturn 3\n}\n"
	r.load(newZ, false, true)
	r.want("premise", "line endings changed")
	r.old["z_file.go"] = "package z\n\nfunc zf() int {\n\treturn 3\n}\n"
	r.load(newZ, true, false)
	t.Logf("ghosts: %d", len(r.src.ghosts))
	r.want("unpainted head", "")
	r.load(newZ, false, true)
	r.want("painted head", "")
}
