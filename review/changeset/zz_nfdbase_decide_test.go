package changeset

import (
	"io/fs"
	"testing"
)

// oneName, the form step's proof, from stats passed in (no disk): one
// object under one name, which a disk blind to form finds by either
// spelling. A hard link (two names, ext4 or anywhere) and a stat without
// an identity or a link count (systems other than darwin and linux) never
// pass; there and on Linux the step is off (links is nil) as well. Runs on every system.
func TestNFDBaseDecideOneName(t *testing.T) {
	obj := func(ino uint64) fileStat { return fileStat{present: true, mode: 0o644, dev: 1, ino: ino} }
	for _, c := range []struct {
		name  string
		a, b  fileStat
		links uint64
		want  bool
	}{
		{"one object, one link: the disk folded the spelling", obj(7), obj(7), 1, true},
		{"one object, two links: a hard link, two names", obj(7), obj(7), 2, false},
		{"two objects", obj(7), obj(8), 1, false},
		{"no identity, no link count (stat_other)", fileStat{present: true}, fileStat{present: true}, 0, false},
		{"one side missing", obj(7), fileStat{}, 1, false},
		{"a file and a folder", obj(7), fileStat{present: true, mode: fs.ModeDir, dev: 1, ino: 7}, 1, false},
	} {
		if got := c.a.oneName(c.b, c.links); got != c.want {
			t.Errorf("%s: oneName = %v, want %v", c.name, got, c.want)
		}
	}
}

// Without the proof (here neither name is on disk) the form step drops
// nothing and leaves every map as it was. Runs on every system.
func TestNFDBaseDecideNeedsProof(t *testing.T) {
	base := NewManifest()
	base.Entries["café.go"] = MEntry{Type: TypeFile}
	w := &walker{top: t.TempDir(), m: NewManifest()}
	w.m.Entries["café.go"] = MEntry{Type: TypeFile}
	lt := &listed{ids: map[string]string{"café.go": "x"}, converts: map[string]bool{"café.go": false}}
	modes := map[string]Mode{"café.go": 0o100644}
	twin := w.formTwins(base, []string{"café.go", "café/x.go"}, modes, lt)
	if twin("café.go") || twin("café/x.go") || len(lt.ids) != 1 || len(lt.converts) != 1 || len(modes) != 1 {
		t.Fatalf("no proof of one object, yet a name dropped or its state cleared: ids %v, converts %v, modes %v", lt.ids, lt.converts, modes)
	}
}
