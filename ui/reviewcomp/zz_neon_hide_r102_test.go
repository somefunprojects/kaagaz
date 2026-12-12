package reviewcomp

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// BIG (R102): Every hidden item of a section is merged into the section head's
// single segment (e.r0..e.r1). As a result:
//  1. Marking or unmarking one hidden item causes Patch to walk every row of
//     the hidden section on the UI goroutine (O(N_hidden) ticks and work.Rows),
//     even though the hidden section's row does not even show reviewed counts.
//  2. Editing one hidden file on reload invalidates the entire hidden section's
//     segment, causing PatchReload to walk all N_hidden old and new items
//     (gone/made, slots, noteCount, rowsAt) synchronously on the UI goroutine.
func TestZZNeonHideHiddenPatchAndReloadGrowWithHiddenFiles(t *testing.T) {
	gen := Hidden(0).With(reviewdoc.SectionGenerated, true)

	t.Run("mark_hidden_item_patch_grows_with_hidden_files", func(t *testing.T) {
		measure := func(n int) (ticks int, rows int64) {
			f := newHideFixture(t, n)
			s := New(f.bufs)
			defer s.Close()
			o := hideOpts(gen)
			doc := f.sess.Doc()
			s.Update(doc, o)

			if err := f.sess.Mark(f.item("g/f00001.pb.go").Content); err != nil {
				t.Fatal(err)
			}
			next := f.sess.Doc()
			chRows, tail, ok := next.Since(doc.Gen())
			if !ok {
				t.Fatal("premise: no Since rows after marking hidden item")
			}
			work.Start()
			end := work.Call()
			ok = s.Patch(next, o, Change{Rows: chRows, Tail: tail})
			end()
			c := work.Stop()
			if !ok {
				t.Fatalf("Patch refused: %s", s.Refusal())
			}
			return s.Ticks(), c[work.Rows]
		}

		loTicks, loRows := measure(20)
		hiTicks, hiRows := measure(2000)
		t.Logf("Patch(mark 1 hidden item): 20 hidden -> ticks=%d rows=%d; 2000 hidden -> ticks=%d rows=%d",
			loTicks, loRows, hiTicks, hiRows)
		if hiTicks > loTicks*3+64 || hiRows > loRows*3+20 {
			t.Fatalf("Patch of 1 hidden item grew with hidden files (R102): 20 hidden -> ticks=%d rows=%d, 2000 hidden -> ticks=%d rows=%d",
				loTicks, loRows, hiTicks, hiRows)
		}
	})

	t.Run("reload_one_hidden_file_grows_with_hidden_files", func(t *testing.T) {
		measure := func(n int) (ticks int, items, rows int64, made int) {
			f := newHideFixture(t, n)
			s := New(f.bufs)
			defer s.Close()
			o := hideOpts(gen)
			from := f.sess.Doc()
			s.Update(from, o)

			// Edit a single hidden generated file and reload.
			f.write("g/f00001.pb.go", fmt.Sprintf("package g\n\nvar v = 3\nvar extra = %d\n", n))
			if err := f.sess.ReloadWith(f.load(), nil); err != nil {
				t.Fatal(err)
			}
			to := f.sess.Doc()
			plan := PlanReloadHiding(from, to, gen)

			work.Start()
			end := work.Call()
			res, ok := s.PatchReload(o, plan)
			end()
			c := work.Stop()
			if !ok {
				t.Fatalf("PatchReload refused: %s", s.Refusal())
			}
			return s.Ticks(), c[work.Items], c[work.Rows], len(res.Made)
		}

		loTicks, loItems, loRows, loMade := measure(20)
		hiTicks, hiItems, hiRows, hiMade := measure(2000)
		t.Logf("PatchReload(edit 1 hidden file): 20 hidden -> ticks=%d items=%d rows=%d made=%d; 2000 hidden -> ticks=%d items=%d rows=%d made=%d",
			loTicks, loItems, loRows, loMade, hiTicks, hiItems, hiRows, hiMade)
		if hiTicks > loTicks*3+64 || hiItems > loItems*3+100 || hiRows > loRows*3+20 {
			t.Fatalf("PatchReload of 1 edited hidden file grew with hidden files (R102): 20 hidden -> ticks=%d items=%d rows=%d made=%d, 2000 hidden -> ticks=%d items=%d rows=%d made=%d",
				loTicks, loItems, loRows, loMade, hiTicks, hiItems, hiRows, hiMade)
		}
	})
}
