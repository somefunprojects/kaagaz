package goplsclient

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// BIG (wrong kill: a recycled process group). gopls dies (crash, OOM kill) and is reaped by
// waitLoop; the client is closed later (the front closes a failed client when it next looks,
// possibly hours on). doShutdown still calls waitGroupGone, which lists group c.pid's members
// and SIGKILLs -c.pid. Once gopls is reaped and its group is empty that id is free; after
// PIDs wrap (99999 on macOS) it can belong to an unrelated group leader, such as another
// repo's gopls started by this same front with Setpgid. The test models the recycled id by
// pointing the client's recorded pid at a process group the test started itself (only the
// pid field is changed; gopls has already been reaped). Expected: after gopls has been reaped,
// the client never signals its old group id again.
func TestZZRevGopls2ShutdownAfterExitKillsRecycledGroup(t *testing.T) {
	other := exec.Command(os.Args[0], "-test.run=^TestZZRevGoplsHelper$")
	other.Env = append(os.Environ(), "REVGOPLS_HELPER=sleep")
	other.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	otherPID := other.Process.Pid
	exited := make(chan struct{})
	go func() { _ = other.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = syscall.Kill(otherPID, syscall.SIGKILL) // only the PID this test started
		<-exited
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Start(ctx, Options{
		Binary:          os.Args[0],
		Args:            []string{"-test.run=^TestZZRevGoplsHelper$"},
		Folders:         []string{t.TempDir()},
		Env:             append(os.Environ(), "REVGOPLS_HELPER=server", "REVGOPLS_PIDFILE="+t.TempDir()+"/unused"),
		ShutdownTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	goplsPID := c.PID()
	// gopls crashes: the test kills the helper it started, by its PID.
	if err := syscall.Kill(goplsPID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.procDone: // reaped by waitLoop
	case <-ctx.Done():
		t.Fatal("gopls helper was not reaped")
	}

	c.pid = otherPID // the freed group id now names another process group
	_ = c.Close()

	select {
	case <-exited:
		t.Fatalf("Close after gopls was reaped SIGKILLed process group %d, which is no longer gopls's", otherPID)
	case <-time.After(200 * time.Millisecond):
	}
}
