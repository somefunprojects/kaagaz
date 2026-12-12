package embed

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
)

// h13ToldHook records, per step from first on, the close outcomes the
// editor told (OnCloseOutcome, wrapped for the step on that step's editor).
func h13ToldHook(first int, told map[int][]string, mu *sync.Mutex) func(m *h13Run, i int) func() {
	return func(m *h13Run, i int) func() {
		if i < first {
			return func() {}
		}
		ed := m.ed
		was := ed.opts.OnCloseOutcome
		ed.opts.OnCloseOutcome = func(o CloseOutcome) {
			mu.Lock()
			told[i] = append(told[i], fmt.Sprintf("%+v", o))
			mu.Unlock()
			was(o)
		}
		return func() { ed.opts.OnCloseOutcome = was }
	}
}

// TestZZH13Seed251Replay replays seed 251's first 583 steps (the full run
// on a6105ca00 failed (A) at step 582, "close b.go": a.go's [// t173
// // t176] not on disk, nothing Unsaved or Dirty; not alone), with the
// close outcomes told from step 570 in its trace (H13S251_DUMP prints it).
func TestZZH13Seed251Replay(t *testing.T) {
	if !testing.Short() {
		t.Skip("the full run covers seed 251 (TestH13CloseStateModel)")
	}
	ops := h13Ops(251, 583)
	told := map[int][]string{}
	var mu sync.Mutex
	at, err, trace := h13PlayStore(t, ops, &h13SlowStore{}, h13ToldHook(570, told, &mu))
	if err != nil || os.Getenv("H13S251_DUMP") != "" {
		mu.Lock()
		defer mu.Unlock()
		var lines []string
		for i := max(0, len(trace)-10); i < len(trace); i++ {
			lines = append(lines, fmt.Sprintf("%s; told %v", trace[i], told[i]))
		}
		t.Fatalf("seed 251, step %d: %v\n%s", at, err, strings.Join(lines, "\n"))
	}
}

// TestZZH13Seed251DiscardLook forces seed 117's order on seed 251's step
// 582 ("close b.go", answered Discard all over the hung saves of a.go and
// b.go): the close's decision looks while a.go's discard reload has loaded
// and its flight's look is still reading (h13ForcedDiscardLook). Expected,
// if it is seed 117's gap: CloseRefused and the full run's (A).
func TestZZH13Seed251DiscardLook(t *testing.T) {
	if !testing.Short() {
		t.Skip("a forced order of seed 251's; the full run plays seeds unforced")
	}
	told, at, err, trace := h13ForcedDiscardLook(t, h13Ops(251, 583), 582, "a.go", nil)
	if err != nil || os.Getenv("H13S251_DUMP") != "" {
		t.Fatalf("seed 251 forced, step %d: %v\ntold at 582: %+v\n%s", at, err, told, strings.Join(trace[max(0, len(trace)-2):], "\n"))
	}
}
