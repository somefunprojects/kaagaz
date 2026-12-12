package changeset_test

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// Save fast path (front: accepted if save-to-rows is no slower, measured):
// a 2,000-file tree with 20 edited files, one file saved five times; each
// time from the save to the rows. It logs the median and range of the
// path in use beside a full load's, so piece 3b's run of the same test is
// the comparison; it asserts only that the rows after a save are a full
// load's rows. No time is asserted (not in scripts/check.serial).
func TestR117bWalkSaveToRowsTime(t *testing.T) {
	f := newWalkFix(t)
	for i := range 2000 {
		f.write(fmt.Sprintf("d%02d/f%04d.go", i%40, i), fmt.Sprintf("package d\n\n// file %d\nvar V%d = %d\n", i, i, i))
	}
	f.commit()
	for i := 0; i < 2000; i += 100 {
		f.write(fmt.Sprintf("d%02d/f%04d.go", i%40, i), fmt.Sprintf("package d\n\n// file %d, edited\nvar V%d = %d\n", i, i, -i))
	}
	cs := f.load()
	saved := "d05/f0005.go"
	var save, full []time.Duration
	for round := range 5 {
		f.write(saved, fmt.Sprintf("package d\n\n// saved %d\nvar V5 = %d\n", round, round))
		t0 := time.Now()
		c := f.saveRows(cs, []string{saved})
		got := rows(c)
		save = append(save, time.Since(t0))
		t0 = time.Now()
		want := rows(f.load())
		full = append(full, time.Since(t0))
		if !slices.Equal(got, want) {
			t.Fatalf("round %d: rows after the save\n  %q\nfull load\n  %q", round, got, want)
		}
		cs = c
	}
	t.Logf("R117B save-to-rows: median %v range [%v, %v]; full load: median %v range [%v, %v] (2,000 files, 21 rows)",
		median(save), slices.Min(save), slices.Max(save), median(full), slices.Min(full), slices.Max(full))
}

func median(ds []time.Duration) time.Duration {
	s := slices.Clone(ds)
	slices.Sort(s)
	return s[len(s)/2]
}
