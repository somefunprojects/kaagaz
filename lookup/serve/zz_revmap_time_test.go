package serve

// The index reads the disk when it is asked. diskLineNow reads DiskText
// when the answer lands: another text, whenever the disk moved.

import (
	"strings"
	"testing"
)

const revmapUse = "package p\n\nvar u = Helper\n"

// BIG. An agent's change is merged between the answer and the landing:
// the old answer is read in the new disk text, where its line number holds
// a commented copy.
func TestZZRevmapIndexOlderThanBuffer(t *testing.T) {
	r := revmapWindow(t, "a.go", map[string]string{"a.go": revmapUse, "b.go": "package p\n\nfunc Helper() {}\n\n// tail\n"})
	r.open("b.go")
	r.edit("// tail", "// typed")
	doc := r.l.W.Document()
	r.open("a.go")
	r.hold()
	r.ask("= Helper")
	r.disk("b.go", "package p\n/*\nfunc Helper() {}\n*/\nfunc Helper() {}\n\n// tail\n")
	doc.CheckDisk()
	r.until("merge", func() bool {
		return strings.Contains(doc.Buf.Snapshot().Text().String(), "/*") && !doc.Busy()
	})
	if !doc.Modified() {
		t.Fatal("the typing is gone")
	}
	r.landed(r.land(), "b.go", "*/\nfunc Helper")
}

// BIG. cmd-S then cmd-B: the index read the old file, the save ends, and
// the file is clean at the landing, so nothing is mapped or checked.
func TestZZRevmapSaveBetweenAnswerAndLanding(t *testing.T) {
	r := revmapWindow(t, "a.go", map[string]string{"a.go": "package p\n\n// doc\nfunc Helper() {}\n\nvar u = Helper\n"})
	r.edit("package p", "// typed\npackage p")
	r.store.saving, r.store.save = make(chan struct{}, 1), make(chan struct{})
	r.key("cmd-S")
	<-r.store.saving
	r.hold()
	r.ask("= Helper")
	close(r.store.save)
	doc := r.l.W.Document()
	r.until("save", func() bool { return !doc.Modified() && !doc.Busy() })
	r.landed(r.land(), "a.go", "func Helper")
}

// BIG. The target was unsaved at the question, and an agent wrote the same
// text before the landing: clean now, the old disk line is used as it is.
func TestZZRevmapCleanedBetweenAnswerAndLanding(t *testing.T) {
	r := revmapWindow(t, "a.go", map[string]string{"a.go": revmapUse, "b.go": "package p\n\n// doc\nfunc Helper() {}\n\n// tail\n"})
	r.open("b.go")
	r.edit("package p", "// typed\npackage p")
	typed, doc := r.text(), r.l.W.Document()
	r.open("a.go")
	r.hold()
	r.ask("= Helper")
	r.disk("b.go", typed)
	doc.CheckDisk()
	r.until("merge", func() bool { return !doc.Modified() && !doc.Busy() })
	r.landed(r.land(), "b.go", "func Helper")
}
