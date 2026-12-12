package view

import (
	"sync"
	"sync/atomic"
	"testing"
)

// TestSaveSnapshotRacesMergeEnd verifies the dc10 promise: a save never writes
// text older than the buffer's state when the save's decision is made under
// d.mu. In particular, a save pressed just as a merge commits and its flight
// ends must not overwrite the merged file on disk with pre-merge text.
func TestSaveSnapshotRacesMergeEnd(t *testing.T) {
	oldSettle := settleRead
	settleRead = 0
	t.Cleanup(func() { settleRead = oldSettle })

	cases := []struct {
		name     string
		dirty    bool
		preMerge string
		merged   string
	}{
		{
			name:     "dirty_buffer",
			dirty:    true,
			preMerge: "mine one\ntwo\nthree\nfour\nfive\n",
			merged:   "mine one\ntwo\nthree\nfour\nFIVE by agent\n",
		},
		{
			name:     "clean_buffer",
			dirty:    false,
			preMerge: "one\ntwo\nthree\nfour\nfive\n",
			merged:   "one\ntwo\nthree\nfour\nFIVE by agent\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &scriptStore{data: []byte("one\ntwo\nthree\nfour\nfive\n")}
			d := r1mOpen(t, st)
			if tc.dirty {
				r1mType(t, d, 0, "mine ")
			}
			if got := d.Buf.Snapshot().Text().String(); got != tc.preMerge {
				t.Fatalf("setup: buffer=%q want pre-merge %q", got, tc.preMerge)
			}

			st.set("one\ntwo\nthree\nfour\nFIVE by agent\n")
			d.CheckDisk()
			if !d.CanMergeDisk() {
				t.Fatal("setup: CanMergeDisk=false after disk change")
			}

			var fired atomic.Bool
			var hookOnce sync.Once
			saveBeforeLock = func(hd *Document) {
				if hd == d {
					hookOnce.Do(func() {
						fired.Store(true)
						if !d.MergeDisk(Agent) {
							t.Errorf("hook: MergeDisk did not start")
							return
						}
						d.WaitSave()
					})
				}
			}
			t.Cleanup(func() { saveBeforeLock = nil })

			d.Save(false)
			d.WaitSave()

			if !fired.Load() {
				t.Fatal("setup: saveBeforeLock never fired")
			}
			st.mu.Lock()
			disk := string(st.data)
			st.mu.Unlock()

			if disk == tc.preMerge {
				t.Fatalf("file on disk overwritten with pre-merge text %q", disk)
			}
			if !d.DiskConflict() {
				if d.Modified() {
					sv, why := d.Status()
					t.Fatalf("tab stayed modified after save: Status=(%v, %q) disk=%q buf=%q",
						sv, why, disk, d.Buf.Snapshot().Text().String())
				}
				if got := d.Buf.Snapshot().Text().String(); got != disk {
					t.Fatalf("buffer %q != disk %q", got, disk)
				}
				if disk != tc.merged {
					t.Fatalf("disk=%q want %q", disk, tc.merged)
				}
			}
		})
	}
}
