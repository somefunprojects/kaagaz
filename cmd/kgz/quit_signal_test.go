//go:build darwin

package main

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

const secondSignalEnv = "DT_TEST_SECOND_SIGNAL"

// A hangup never cuts the close path; the person's second ctrl-C or kill
// still does, whatever began the quit.
func TestASecondInterruptStillEndsTheProcess(t *testing.T) {
	if os.Getenv(secondSignalEnv) != "" {
		quitOnSignal(func() {
			os.Stdout.WriteString("closing\n")
			time.Sleep(20 * time.Second) // a save that does not end
		})
		os.Stdout.WriteString("ready\n")
		time.Sleep(25 * time.Second)
		os.Exit(3)
	}
	for _, sigs := range [][2]syscall.Signal{{syscall.SIGINT, syscall.SIGINT}, {syscall.SIGTERM, syscall.SIGTERM}, {syscall.SIGHUP, syscall.SIGINT}} {
		t.Run(sigs[0].String()+" then "+sigs[1].String(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestASecondInterruptStillEndsTheProcess$")
			cmd.Env = withChildTmpDir(t, append(os.Environ(), secondSignalEnv+"=1"))
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Process.Kill() // ours
			buf := make([]byte, 64)
			for _, s := range sigs {
				if _, err := out.Read(buf); err != nil { // "ready", then "closing"
					t.Fatal(err)
				}
				if err := cmd.Process.Signal(s); err != nil {
					t.Fatal(err)
				}
			}
			err = cmd.Wait()
			if ctx.Err() != nil {
				t.Fatal("the second signal did not end the process")
			}
			if st, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); !ok || !st.Signaled() || st.Signal() != sigs[1] {
				t.Errorf("ended with %v, want killed by the second signal", err)
			}
		})
	}
}
