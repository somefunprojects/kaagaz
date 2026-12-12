package filestore

// Review 5 of the save path: resolve must not follow a concurrent rename
// to another directory entry. (R35's kept-copy/holder child tests were
// retired by R39; their unused TestZZRev5Child helper was removed.)

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ---- finding 1: a save can land on another name -------------------------------

// resolve asks the kernel for the stored spelling of the entry: it looks at
// the name, opens it and asks for the path of what it opened (F_GETPATH).
// If the file is renamed between the open and the question, the answer is
// its new name, and since that name is an entry of the directory for the
// same file, resolve takes it: the save, the listing or the read then works
// on another name than the one it was asked for.
//
// Who renames a file like that: every save of a kaagaz (the exchange gives
// the old file the name ".dtsave-…-c"), and any program that moves the old
// version aside before it writes the new one (mv f.txt f.txt.bak).
//
// This is what TestRealTwoSavesAtOnce trips over under load (DECISIONS 31,
// "not explained"): the second save resolved "f.txt" to the first save's
// ".dtsave-…-c", saved there ("saved", How Swapped, hints and all), and the
// first save then unlinked that name (the next test). The test is right
// and the product is wrong.
func TestZZRev5ResolveFollowsARenameToAnotherName(t *testing.T) {
	dir := t.TempDir()
	p, aside := filepath.Join(dir, "f.txt"), filepath.Join(dir, "f.txt.bak")
	if err := os.WriteFile(p, []byte("text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // the other program: the old version aside, and back
		defer wg.Done()
		for !stop.Load() {
			os.Rename(p, aside)
			os.Rename(aside, p)
		}
	}()
	s := hostSys()
	wrong, looks := map[string]int{}, 0
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end) && len(wrong) == 0; looks++ {
		tg, err := resolve(s, p)
		if err != nil {
			continue
		}
		if tg.b != "f.txt" {
			wrong[tg.b]++
		}
		s.Close(tg.D)
	}
	stop.Store(true)
	wg.Wait()
	if len(wrong) > 0 {
		t.Errorf("asked for f.txt, resolve answered with another entry of the directory after %d looks: %v; a save through it writes that entry and reports f.txt saved", looks, wrong)
	}
}
