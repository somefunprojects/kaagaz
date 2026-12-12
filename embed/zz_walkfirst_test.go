package embed

import (
	"testing"
	"time"
)

// LookupWalkFirst reaches the lookups' options (serve.Options.WalkFirst),
// beside the other lookup settings; unset, answer-first is on.
func TestLookupWalkFirstReachesServe(t *testing.T) {
	e := &Editor{}
	o := e.serveOptions(ServeOptions{LookupWalkFirst: true, LookupIdle: time.Minute, LookupCap: 2, LookupMemory: 3})
	if !o.WalkFirst || o.Idle != time.Minute || o.Cap != 2 || o.MemLimit != 3 || o.Status == nil {
		t.Fatalf("walk first: %+v", o)
	}
	if o := e.serveOptions(ServeOptions{}); o.WalkFirst {
		t.Fatal("answer-first is off by default")
	}
}
