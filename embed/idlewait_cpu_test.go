package embed

import (
	"os"
	"sort"
	"syscall"
	"testing"
	"time"
)

// TestIdleWaitCPU measures the CPU a Close spends while it waits 200 ms
// for an input held under way (the front's 5% rule for performance
// changes): the process's user+system CPU over each Close, and over the
// same 200 ms with nothing waiting (the floor), median of the runs. Run
// by hand: KGZ_IDLEWAIT_CPU=1 go test -run TestIdleWaitCPU -v ./embed
func TestIdleWaitCPU(t *testing.T) {
	if os.Getenv("KGZ_IDLEWAIT_CPU") == "" {
		t.Skip("measurement: set KGZ_IDLEWAIT_CPU=1")
	}
	cpu := func() time.Duration {
		var u syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
			t.Fatal(err)
		}
		return time.Duration(u.Utime.Nano() + u.Stime.Nano())
	}
	const runs = 15
	var closes, floors []time.Duration
	for range runs {
		r := newRig(t, Options{Root: localRoot(t)})
		r.open("a.go", Lines{})
		time.Sleep(100 * time.Millisecond) // the open's own work settles

		c0 := cpu()
		time.Sleep(200 * time.Millisecond)
		floors = append(floors, cpu()-c0)

		end := r105Input(t, r)
		timer := time.AfterFunc(200*time.Millisecond, end)
		c0 = cpu()
		if err := r.ed.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		closes = append(closes, cpu()-c0)
		timer.Stop()
		<-r.ed.Done()
	}
	med := func(d []time.Duration) time.Duration {
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		return d[len(d)/2]
	}
	t.Logf("Close waiting 200 ms: median CPU %v (all %v)", med(closes), closes)
	t.Logf("idle 200 ms floor:    median CPU %v", med(floors))
}
