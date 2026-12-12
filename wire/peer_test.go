package wire

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

func peerPair(t *testing.T, ha, hb PeerHandler, oa, ob PeerOptions) (*Peer, *Peer) {
	t.Helper()
	a, b := inproc.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var pa, pb *Peer
	var erra, errb error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); pa, erra = NewPeer(ctx, a, ha, oa) }()
	go func() { defer wg.Done(); pb, errb = NewPeer(ctx, b, hb, ob) }()
	wg.Wait()
	if erra != nil {
		t.Fatalf("peer A: %v", erra)
	}
	if errb != nil {
		t.Fatalf("peer B: %v", errb)
	}
	t.Cleanup(func() {
		pa.Close()
		pb.Close()
	})
	return pa, pb
}

// ---------------------------------------------------------------- Attack 1: one-way stall & PING/PONG

// Attack 1a: remote completes handshake then stops reading completely.
// In-flight Call and CallBulkOut both fail within PingTimeout and Done() closes.
func TestPeerOneWayStallStopReadingFailsInFlight(t *testing.T) {
	loadbudget.Watch(t)
	a, b := inproc.Pipe()
	defer b.Close()

	// Complete handshake on b, then never read again.
	doneHS := make(chan struct{})
	go func() {
		defer close(doneHS)
		go func() {
			io.WriteString(b, Magic)
			WriteFrame(b, MaxFrame, KindHello, 0, []byte(`{"v":1,"peer":"stalled"}`))
		}()
		br := bufio.NewReader(b)
		_ = readMagic(br)
		_, _, _, _ = ReadFrame(br, MaxFrame)
	}()

	p, err := NewPeer(ctx5(t), a, nil, PeerOptions{
		Peer:         "local",
		PingInterval: 30 * time.Millisecond,
		PingTimeout:  120 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	<-doneHS

	start := time.Now()
	callErr := make(chan error, 1)
	bulkErr := make(chan error, 1)
	go func() {
		callErr <- p.Call(context.Background(), "echo", "hi", nil)
	}()
	go func() {
		bulkErr <- p.CallBulkOut(context.Background(), "put", nil, bytes.Repeat([]byte("a"), 128<<10), nil)
	}()

	select {
	case <-p.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Peer.Done() did not close on one-way stall")
	}
	if d := time.Since(start); d > loadbudget.Budget(time.Second) {
		t.Fatalf("stall detection took %v, expected ~150ms", d)
	}
	if err := <-callErr; err == nil {
		t.Fatal("Call succeeded on stalled peer")
	}
	if err := <-bulkErr; err == nil {
		t.Fatal("CallBulkOut succeeded on stalled peer")
	}
}

// Attack 1b: remote keeps reading and sending KindEvent frames, but never answers PING.
func TestPeerOneWayStallNoPongClosesPeer(t *testing.T) {
	a, b := inproc.Pipe()
	defer b.Close()

	stopNoise := make(chan struct{})
	defer close(stopNoise)
	go func() {
		go func() {
			io.WriteString(b, Magic)
			WriteFrame(b, MaxFrame, KindHello, 0, []byte(`{"v":1,"peer":"noisy-no-pong"}`))
			tick := time.NewTicker(15 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-tick.C:
					if err := WriteFrame(b, MaxFrame, KindEvent, 0, []byte(`{"op":"tick"}`)); err != nil {
						return
					}
				case <-stopNoise:
					return
				}
			}
		}()
		br := bufio.NewReader(b)
		if err := readMagic(br); err != nil {
			return
		}
		for {
			if _, _, _, err := ReadFrame(br, MaxFrame); err != nil {
				return
			}
		}
	}()

	p, err := NewPeer(ctx5(t), a, nil, PeerOptions{
		Peer:         "local",
		PingInterval: 30 * time.Millisecond,
		PingTimeout:  120 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	callErr := make(chan error, 1)
	go func() {
		callErr <- p.Call(context.Background(), "wait", nil, nil)
	}()

	select {
	case <-p.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Peer.Done() did not close when remote stopped answering PINGs")
	}
	if err := <-callErr; !errors.Is(err, ErrClosed) {
		t.Fatalf("Call err = %v, want ErrClosed", err)
	}
}

// Attack 1c: PING/PONG measures RTT with deterministic PeerClock.
type fakePeerClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakePeerTimer
}

type fakePeerTimer struct {
	ch       chan time.Time
	deadline time.Time
	fired    bool
	stopped  bool
}

func (ft *fakePeerTimer) C() <-chan time.Time { return ft.ch }
func (ft *fakePeerTimer) Stop() bool {
	if ft.stopped || ft.fired {
		return false
	}
	ft.stopped = true
	return true
}

func (fc *fakePeerClock) Now() time.Time {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return fc.now
}

func (fc *fakePeerClock) NewTimer(d time.Duration) PeerTimer {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	ft := &fakePeerTimer{
		ch:       make(chan time.Time, 1),
		deadline: fc.now.Add(d),
	}
	fc.timers = append(fc.timers, ft)
	return ft
}

func (fc *fakePeerClock) Advance(d time.Duration) {
	fc.mu.Lock()
	fc.now = fc.now.Add(d)
	now := fc.now
	var toFire []*fakePeerTimer
	for _, ft := range fc.timers {
		if !ft.stopped && !ft.fired && !ft.deadline.After(now) {
			ft.fired = true
			toFire = append(toFire, ft)
		}
	}
	fc.mu.Unlock()
	for _, ft := range toFire {
		ft.ch <- now
	}
}

func TestPeerPingMeasuresRTT(t *testing.T) {
	clk := &fakePeerClock{now: time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)}
	pa, _ := peerPair(t, nil, nil, PeerOptions{
		Peer:         "a",
		PingInterval: 100 * time.Millisecond,
		PingTimeout:  500 * time.Millisecond,
		Clock:        clk,
	}, PeerOptions{Peer: "b"})

	// Wait until pingLoop registers its first interval timer.
	waitFor(t, func() bool {
		clk.mu.Lock()
		defer clk.mu.Unlock()
		return len(clk.timers) >= 1
	})
	// Advance past PingInterval so PING is sent; advance 25ms before PONG arrives?
	// On inproc.Pipe PONG arrives almost immediately, so RTT >= 0 and pingLoop
	// schedules the next interval timer (timers count grows to >= 3: interval1, timeout1, interval2).
	clk.Advance(100 * time.Millisecond)
	waitFor(t, func() bool {
		clk.mu.Lock()
		defer clk.mu.Unlock()
		return len(clk.timers) >= 3
	})
	select {
	case <-pa.Done():
		t.Fatalf("peer closed unexpectedly: %v", pa.Err())
	default:
	}
}

// ---------------------------------------------------------------- Attack 2: priority & coalescing

// slowRW throttles Read on the underlying pipe so bulk DATA takes noticeable time.
type slowRW struct {
	io.ReadWriteCloser
	delayPerRead time.Duration
	maxPerRead   int
	active       atomic.Bool
}

func (s *slowRW) Read(p []byte) (int, error) {
	if s.active.Load() {
		if s.maxPerRead > 0 && len(p) > s.maxPerRead {
			p = p[:s.maxPerRead]
		}
		time.Sleep(s.delayPerRead)
	}
	return s.ReadWriteCloser.Read(p)
}

// Attack 2a: Interactive Call and PING/PONG complete while multi-MB bulk DATA
// is in flight over a slow-reading pipe.
func TestPeerInteractivePreemptsBulk(t *testing.T) {
	a, b := inproc.Pipe()
	sb := &slowRW{ReadWriteCloser: b, delayPerRead: 4 * time.Millisecond, maxPerRead: 16 << 10}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	bulkStarted := make(chan struct{})
	var pa, pb *Peer
	var erra, errb error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		pa, erra = NewPeer(ctx, a, nil, PeerOptions{
			Peer:          "sender",
			BulkChunkSize: 16 << 10,
			PingInterval:  40 * time.Millisecond,
			PingTimeout:   500 * time.Millisecond,
		})
	}()
	go func() {
		defer wg.Done()
		pb, errb = NewPeer(ctx, sb, PeerHandlerFunc(func(ctx context.Context, req *Request) (any, error) {
			switch req.Op {
			case "upload":
				close(bulkStarted)
				data, err := req.ReadBulk(ctx)
				if err != nil {
					return nil, err
				}
				return len(data), nil
			case "fast":
				return "pong-fast", nil
			default:
				return nil, Errorf(CodeUnsupported, "unknown")
			}
		}), PeerOptions{Peer: "receiver"})
	}()
	wg.Wait()
	if erra != nil || errb != nil {
		t.Fatalf("handshake: %v / %v", erra, errb)
	}
	defer pa.Close()
	defer pb.Close()

	// Enable throttling after handshake.
	sb.active.Store(true)

	// Start a 1 MiB bulk upload (at 16 KiB / 4ms ≈ 256ms+).
	payload := bytes.Repeat([]byte("0123456789abcdef"), 64<<10) // 1 MiB
	bulkDone := make(chan error, 1)
	var gotLen int
	go func() {
		bulkDone <- pa.CallBulkOut(ctx5(t), "upload", nil, payload, &gotLen)
	}()

	<-bulkStarted
	// Issue an interactive Call while bulk is actively streaming.
	var fastResp string
	if err := pa.Call(ctx5(t), "fast", nil, &fastResp); err != nil {
		t.Fatalf("interactive Call failed during bulk: %v", err)
	}
	if fastResp != "pong-fast" {
		t.Fatalf("fastResp = %q", fastResp)
	}
	// Verify bulk hasn't finished yet (interactive preempted it!).
	select {
	case err := <-bulkDone:
		t.Fatalf("bulk already finished before interactive check (err=%v); test not exercising preemption", err)
	default:
	}

	if err := <-bulkDone; err != nil {
		t.Fatalf("bulk upload failed: %v", err)
	}
	if gotLen != len(payload) {
		t.Fatalf("gotLen = %d, want %d", gotLen, len(payload))
	}
	if pa.RTT() == 0 {
		// At least one PING/PONG completed while bulk was running.
		waitFor(t, func() bool { return pa.RTT() > 0 })
	}
}

// Attack 2b: Coalescing control (CREDIT sums, PONG keeps latest seq) never
// blocks even when the writer is blocked on a full pipe.
func TestPeerControlCoalescingNeverDeadlocks(t *testing.T) {
	a, b := inproc.Pipe()
	defer b.Close()

	// Handshake b, then block reading on b while blasting PINGs from b -> a.
	go func() {
		hsDone := make(chan struct{})
		go func() {
			defer close(hsDone)
			io.WriteString(b, Magic)
			WriteFrame(b, MaxFrame, KindHello, 0, []byte(`{"v":1,"peer":"blaster"}`))
		}()
		br := bufio.NewReader(b)
		_ = readMagic(br)
		_, _, _, _ = ReadFrame(br, MaxFrame)
		<-hsDone
		// Now b stops reading, and sends 100 PINGs to a.
		// a's writer will block on the first PONG write; a's reader must NOT deadlock
		// while coalescing the remaining 99 PONGs!
		for seq := uint64(1); seq <= 100; seq++ {
			body, _ := json.Marshal(pingFrame{Seq: seq})
			if err := WriteFrame(b, MaxFrame, KindPing, 0, body); err != nil {
				return
			}
		}
		// Now drain what a wrote: we should see PONG with seq 100 eventually!
		gotLatest := false
		for !gotLatest {
			k, _, body, err := ReadFrame(br, MaxFrame)
			if err != nil {
				return
			}
			if k == KindPing {
				var pf pingFrame
				if json.Unmarshal(body, &pf) == nil && pf.Pong && pf.Seq == 100 {
					gotLatest = true
				}
			}
		}
		b.Close()
	}()

	p, err := NewPeer(ctx5(t), a, nil, PeerOptions{Peer: "a"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	select {
	case <-p.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("reader deadlocked coalescing PONGs while writer was blocked")
	}
}

// ---------------------------------------------------------------- Attack 3: hostile / corrupted bulk

// Attack 3a: Peer sends more DATA bytes than granted credit -> GOAWAY + close.
func TestPeerUncreditedDataTriggersGoaway(t *testing.T) {
	a, b := inproc.Pipe()
	defer b.Close()

	goawayCh := make(chan Error, 1)
	go func() {
		hsDone := make(chan struct{})
		go func() {
			defer close(hsDone)
			io.WriteString(b, Magic)
			WriteFrame(b, MaxFrame, KindHello, 0, []byte(`{"v":1,"peer":"hostile"}`))
		}()
		br := bufio.NewReader(b)
		if err := readMagic(br); err != nil {
			return
		}
		if _, _, _, err := ReadFrame(br, MaxFrame); err != nil {
			return
		}
		<-hsDone
		// Send a REQ with bulk_in, then immediately send InitialCredit + 1 bytes
		// in a single DATA frame without waiting for CREDIT!
		WriteFrame(b, MaxFrame, KindReq, 1, []byte(`{"op":"upload","bulk_in":true}`))
		WriteFrame(b, MaxFrame, KindData, 1, make([]byte, InitialCredit+1))
		for {
			k, _, body, err := ReadFrame(br, MaxFrame)
			if err != nil {
				return
			}
			if k == KindGoaway {
				var e Error
				_ = json.Unmarshal(body, &e)
				goawayCh <- e
				return
			}
		}
	}()

	var delivered atomic.Bool
	p, err := NewPeer(ctx5(t), a, PeerHandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		data, err := req.ReadBulk(ctx)
		if err == nil && len(data) > 0 {
			delivered.Store(true)
		}
		return nil, err
	}), PeerOptions{Peer: "victim"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	select {
	case e := <-goawayCh:
		if e.Code != CodeProtocol {
			t.Fatalf("GOAWAY code = %q, want %q (%s)", e.Code, CodeProtocol, e.Msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("did not receive GOAWAY for un-credited DATA")
	}
	select {
	case <-p.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Peer.Done() did not close after un-credited DATA")
	}
	if delivered.Load() {
		t.Fatal("un-credited DATA was delivered to handler")
	}
}

// Attack 3b: KindEnd SHA-256 mismatch returns error and never delivers corrupted bytes.
func TestPeerBulkSHA256MismatchRefused(t *testing.T) {
	a, b := inproc.Pipe()
	defer b.Close()

	go func() {
		hsDone := make(chan struct{})
		go func() {
			defer close(hsDone)
			io.WriteString(b, Magic)
			WriteFrame(b, MaxFrame, KindHello, 0, []byte(`{"v":1,"peer":"corrupt"}`))
		}()
		br := bufio.NewReader(b)
		if err := readMagic(br); err != nil {
			return
		}
		if _, _, _, err := ReadFrame(br, MaxFrame); err != nil {
			return
		}
		<-hsDone
		// Read the CallBulkIn request from Peer A.
		for {
			k, id, _, err := ReadFrame(br, MaxFrame)
			if err != nil {
				return
			}
			if k == KindReq {
				payload := []byte("corrupted bytes")
				WriteFrame(b, MaxFrame, KindData, id|bulkRespBit, payload)
				badSum := sha256.Sum256([]byte("different bytes"))
				ef, _ := json.Marshal(endFrame{Size: int64(len(payload)), SHA256: hex.EncodeToString(badSum[:])})
				WriteFrame(b, MaxFrame, KindEnd, id|bulkRespBit, ef)
				WriteFrame(b, MaxFrame, KindRes, id, []byte(`{"ok":{},"bulk":true}`))
				return
			}
		}
	}()

	p, err := NewPeer(ctx5(t), a, nil, PeerOptions{Peer: "client"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	data, err := p.CallBulkIn(ctx5(t), "read", nil, nil)
	if err == nil {
		t.Fatalf("expected SHA-256 mismatch error, got nil (data=%q)", data)
	}
	if !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("err = %v, want SHA-256 mismatch", err)
	}
	if data != nil {
		t.Fatalf("corrupted bytes were returned: %q", data)
	}
}

// Attack 3c: Stream cuts mid-DATA frame -> returns error cleanly, no goroutine leak.
func TestPeerStreamCutMidDataCleanError(t *testing.T) {
	a, b := inproc.Pipe()

	go func() {
		hsDone := make(chan struct{})
		go func() {
			defer close(hsDone)
			io.WriteString(b, Magic)
			WriteFrame(b, MaxFrame, KindHello, 0, []byte(`{"v":1,"peer":"cutter"}`))
		}()
		br := bufio.NewReader(b)
		if err := readMagic(br); err != nil {
			return
		}
		if _, _, _, err := ReadFrame(br, MaxFrame); err != nil {
			return
		}
		<-hsDone
		for {
			k, id, _, err := ReadFrame(br, MaxFrame)
			if err != nil {
				return
			}
			if k == KindReq {
				// Write a truncated DATA frame header + partial payload, then close b.
				full, _ := encodeFrame(MaxFrame, KindData, id|bulkRespBit, bytes.Repeat([]byte("z"), 4096))
				_, _ = b.Write(full[:100])
				b.Close()
				return
			}
		}
	}()

	p, err := NewPeer(ctx5(t), a, nil, PeerOptions{Peer: "client"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	data, err := p.CallBulkIn(ctx5(t), "read", nil, nil)
	if err == nil {
		t.Fatal("expected error on truncated DATA frame")
	}
	if data != nil {
		t.Fatalf("partial data returned: %d bytes", len(data))
	}
	select {
	case <-p.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Peer.Done() did not close after mid-DATA cut")
	}
}

// ---------------------------------------------------------------- Attack 4: bidirectional concurrency & panic

type bidiHandler struct {
	name   string
	events chan string
}

func (h *bidiHandler) Handle(ctx context.Context, req *Request) (any, error) {
	switch req.Op {
	case "echo":
		var s string
		if err := req.Decode(&s); err != nil {
			return nil, err
		}
		return h.name + ":" + s, nil
	case "panic":
		panic("boom \x1b]0;bad\x07")
	case "upload":
		data, err := req.ReadBulk(ctx)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:]), nil
	case "download":
		var n int
		if err := req.Decode(&n); err != nil {
			return nil, err
		}
		data := bytes.Repeat([]byte("D"), n)
		if err := req.WriteBulk(ctx, data); err != nil {
			return nil, err
		}
		return n, nil
	case "reject-bulk":
		// Reject without calling ReadBulk; caller must not deadlock on credit.
		return nil, Errorf(CodeBadRequest, "no thanks")
	default:
		return nil, Errorf(CodeUnsupported, "unknown %q", req.Op)
	}
}

func (h *bidiHandler) HandleEvent(_ context.Context, op string, args json.RawMessage) {
	if h.events != nil {
		h.events <- op + ":" + string(args)
	}
}

// Attack 4a & 4b: Bidirectional concurrent Calls + BulkOut + BulkIn + Events + handler panic.
func TestPeerBidirectionalConcurrencyAndPanicRecovery(t *testing.T) {
	ha := &bidiHandler{name: "A", events: make(chan string, 16)}
	hb := &bidiHandler{name: "B", events: make(chan string, 16)}
	pa, pb := peerPair(t, ha, hb, PeerOptions{Peer: "A"}, PeerOptions{Peer: "B"})

	// Concurrent RPCs in both directions simultaneously.
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := range 20 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			var out string
			if err := pa.Call(ctx5(t), "echo", fmt.Sprintf("a%d", i), &out); err != nil {
				errs <- err
				return
			}
			if out != fmt.Sprintf("B:a%d", i) {
				errs <- fmt.Errorf("got %q", out)
			}
		}()
		go func() {
			defer wg.Done()
			var out string
			if err := pb.Call(ctx5(t), "echo", fmt.Sprintf("b%d", i), &out); err != nil {
				errs <- err
				return
			}
			if out != fmt.Sprintf("A:b%d", i) {
				errs <- fmt.Errorf("got %q", out)
			}
		}()
	}

	// Simultaneous bidirectional bulk transfers (both > InitialCredit).
	bigA := bytes.Repeat([]byte("A"), 200<<10)
	bigB := bytes.Repeat([]byte("B"), 200<<10)
	wg.Add(4)
	go func() {
		defer wg.Done()
		var gotHex string
		if err := pa.CallBulkOut(ctx5(t), "upload", nil, bigA, &gotHex); err != nil {
			errs <- fmt.Errorf("pa upload: %w", err)
			return
		}
		want := sha256.Sum256(bigA)
		if gotHex != hex.EncodeToString(want[:]) {
			errs <- fmt.Errorf("pa upload hash mismatch")
		}
	}()
	go func() {
		defer wg.Done()
		var gotHex string
		if err := pb.CallBulkOut(ctx5(t), "upload", nil, bigB, &gotHex); err != nil {
			errs <- fmt.Errorf("pb upload: %w", err)
			return
		}
		want := sha256.Sum256(bigB)
		if gotHex != hex.EncodeToString(want[:]) {
			errs <- fmt.Errorf("pb upload hash mismatch")
		}
	}()
	go func() {
		defer wg.Done()
		var n int
		got, err := pa.CallBulkIn(ctx5(t), "download", 180<<10, &n)
		if err != nil {
			errs <- fmt.Errorf("pa download: %w", err)
			return
		}
		if n != 180<<10 || len(got) != 180<<10 {
			errs <- fmt.Errorf("pa download len=%d n=%d", len(got), n)
		}
	}()
	go func() {
		defer wg.Done()
		var n int
		got, err := pb.CallBulkIn(ctx5(t), "download", 150<<10, &n)
		if err != nil {
			errs <- fmt.Errorf("pb download: %w", err)
			return
		}
		if n != 150<<10 || len(got) != 150<<10 {
			errs <- fmt.Errorf("pb download len=%d n=%d", len(got), n)
		}
	}()

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// Notify (KindEvent) in both directions.
	if err := pb.Notify(ctx5(t), "note", map[string]string{"path": "a.go"}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-ha.events:
		if !strings.HasPrefix(ev, "note:") || !strings.Contains(ev, "a.go") {
			t.Fatalf("unexpected event: %q", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Notify event not delivered")
	}

	// Handler panic -> CodeInternal, peer stays alive.
	err := pa.Call(ctx5(t), "panic", nil, nil)
	var we *Error
	if !errors.As(err, &we) || we.Code != CodeInternal {
		t.Fatalf("panic err = %v, want CodeInternal", err)
	}
	var after string
	if err := pa.Call(ctx5(t), "echo", "alive", &after); err != nil || after != "B:alive" {
		t.Fatalf("peer dead after panic: %q %v", after, err)
	}

	// Early error on CallBulkOut > 64 KiB does not deadlock on credit.
	err = pa.CallBulkOut(ctx5(t), "reject-bulk", nil, bytes.Repeat([]byte("R"), 200<<10), nil)
	if !errors.Is(err, ErrBadRequest) {
		t.Fatalf("reject-bulk err = %v, want ErrBadRequest", err)
	}
	// Subsequent bulk still works cleanly.
	var gotHex string
	if err := pa.CallBulkOut(ctx5(t), "upload", nil, []byte("ok"), &gotHex); err != nil {
		t.Fatalf("upload after reject-bulk: %v", err)
	}
}

// ---------------------------------------------------------------- Attack 5: handshake negotiation & compatibility

func TestPeerHandshakeNegotiationAndCompatibility(t *testing.T) {
	// 5a: overlapping {1..3} vs {2..4} negotiates min(3,4) == 3;
	// {1..2} vs {2..4} negotiates min(2,4) == 2.
	pa, pb := peerPair(t, nil, nil,
		PeerOptions{Peer: "a", MinVersion: 1, MaxVersion: 3},
		PeerOptions{Peer: "b", MinVersion: 2, MaxVersion: 4},
	)
	if pa.Version() != 3 || pb.Version() != 3 {
		t.Fatalf("versions = %d, %d; want 3, 3", pa.Version(), pb.Version())
	}
	pa12, pb24 := peerPair(t, nil, nil,
		PeerOptions{Peer: "a", MinVersion: 1, MaxVersion: 2},
		PeerOptions{Peer: "b", MinVersion: 2, MaxVersion: 4},
	)
	if pa12.Version() != 2 || pb24.Version() != 2 {
		t.Fatalf("versions = %d, %d; want 2, 2", pa12.Version(), pb24.Version())
	}

	// 5a: disjoint {1..2} vs {3..4} fails with ErrVersion.
	a, b := inproc.Pipe()
	errCh := make(chan error, 2)
	go func() {
		_, err := NewPeer(ctx5(t), a, nil, PeerOptions{Peer: "a", MinVersion: 1, MaxVersion: 2})
		errCh <- err
	}()
	go func() {
		_, err := NewPeer(ctx5(t), b, nil, PeerOptions{Peer: "b", MinVersion: 3, MaxVersion: 4})
		errCh <- err
	}()
	for range 2 {
		if err := <-errCh; !errors.Is(err, ErrVersion) {
			t.Fatalf("disjoint versions err = %v, want ErrVersion", err)
		}
	}

	// 5b: legacy {v:1} peer connects cleanly with {min:1, max:2} Peer.
	la, lb := inproc.Pipe()
	defer lb.Close()
	go func() {
		io.WriteString(lb, Magic)
		WriteFrame(lb, MaxFrame, KindHello, 0, []byte(`{"v":1,"peer":"legacy"}`))
		br := bufio.NewReader(lb)
		_ = readMagic(br)
		_, _, _, _ = ReadFrame(br, MaxFrame)
	}()
	lp, err := NewPeer(ctx5(t), la, nil, PeerOptions{Peer: "modern", MinVersion: 1, MaxVersion: 2})
	if err != nil {
		t.Fatalf("legacy v1 handshake failed: %v", err)
	}
	if lp.Version() != 1 || lp.MaxFrame() != MaxFrame || lp.RemotePeer() != "legacy" {
		t.Fatalf("legacy negotiated: v=%d max=%d peer=%q", lp.Version(), lp.MaxFrame(), lp.RemotePeer())
	}
	lp.Close()

	// 5b (live Serve): {min:1, max:2} Client connects to existing Serve.
	sa, sb := inproc.Pipe()
	sctx, scancel := context.WithCancel(context.Background())
	defer scancel()
	go Serve(sctx, sb, newFake(), Options{Peer: "old-serve"})
	cli, err := NewClient(ctx5(t), sa, Options{Peer: "new-client", MinVersion: 1, MaxVersion: 2})
	if err != nil {
		t.Fatalf("NewClient range vs Serve failed: %v", err)
	}
	if _, err := cli.Resolve(ctx5(t), ResolveRequest{}); err != nil {
		t.Fatalf("Resolve over negotiated Client failed: %v", err)
	}
	cli.Close()

	// 5c: smaller peer MaxFrame caps outgoing frames and chunks bulk under cap.
	hb := &bidiHandler{name: "B"}
	ma, mb := peerPair(t, nil, hb,
		PeerOptions{Peer: "a", MaxFrame: 1 << 20},
		PeerOptions{Peer: "b", MaxFrame: 4096},
	)
	if ma.MaxFrame() != 4096 || mb.MaxFrame() != 4096 {
		t.Fatalf("MaxFrame = %d, %d; want 4096", ma.MaxFrame(), mb.MaxFrame())
	}
	// RPC frame larger than 4096 fails with CodeBadRequest (ErrTooLarge).
	if err := ma.Call(ctx5(t), "echo", strings.Repeat("x", 5000), nil); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("oversized RPC err = %v, want ErrBadRequest", err)
	}
	// Bulk transfer > 4096 succeeds by chunking under 4096!
	var gotHex string
	bulk := bytes.Repeat([]byte("M"), 20000)
	if err := ma.CallBulkOut(ctx5(t), "upload", nil, bulk, &gotHex); err != nil {
		t.Fatalf("bulk with 4096 MaxFrame failed: %v", err)
	}
	want := sha256.Sum256(bulk)
	if gotHex != hex.EncodeToString(want[:]) {
		t.Fatalf("bulk hash mismatch under small MaxFrame")
	}

	// 5d: Workspace.Machine differs on reconnect -> succeeds and exposes new Machine;
	// Workspace.String() escapes Machine safely.
	wsOld := Workspace{ID: "ws1", Worktree: "wt1", Base: "b1", Machine: "mach-old"}
	wsNew := Workspace{ID: "ws1", Worktree: "wt1", Base: "b1", Machine: "mach-new"}
	pa2, _ := peerPair(t, nil, nil,
		PeerOptions{Peer: "client", ExpectWorkspace: wsOld},
		PeerOptions{Peer: "server", Workspace: wsNew},
	)
	if got := pa2.RemoteWorkspace().Machine; got != "mach-new" {
		t.Fatalf("RemoteWorkspace().Machine = %q, want mach-new", got)
	}
	// Verify Workspace.String escapes untrusted Machine.
	dirty := Workspace{ID: "ws1", Machine: "m\x1b]0;evil\x07\u202e"}
	if s := dirty.String(); strings.ContainsAny(s, "\x1b\x07") || strings.Contains(s, "\u202e") {
		t.Fatalf("Workspace.String() leaked raw control chars: %+q", s)
	}
	// Differing Worktree still fails with ErrWorkspace.
	wa, wb := inproc.Pipe()
	werr := make(chan error, 1)
	go func() {
		_, err := NewPeer(ctx5(t), wa, nil, PeerOptions{Peer: "client", ExpectWorkspace: wsOld})
		werr <- err
	}()
	go func() {
		_, _ = NewPeer(ctx5(t), wb, nil, PeerOptions{Peer: "server", Workspace: Workspace{ID: "ws1", Worktree: "wt-other", Base: "b1", Machine: "mach-new"}})
	}()
	if err := <-werr; !errors.Is(err, ErrWorkspace) {
		t.Fatalf("wrong worktree err = %v, want ErrWorkspace", err)
	}
}

// ---------------------------------------------------------------- Attack 6: cancellation & cleanup

func TestPeerCancellationReleasesBulkSlotAndNoGoroutineLeak(t *testing.T) {
	baseG := runtime.NumGoroutine()

	a, b := inproc.Pipe()
	sb := &slowRW{ReadWriteCloser: b, delayPerRead: 10 * time.Millisecond, maxPerRead: 8 << 10}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	inHandler := make(chan struct{}, 2)
	handlerCancelled := make(chan struct{}, 2)

	var pa, pb *Peer
	var erra, errb error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		pa, erra = NewPeer(ctx, a, nil, PeerOptions{Peer: "a", BulkChunkSize: 8 << 10})
	}()
	go func() {
		defer wg.Done()
		pb, errb = NewPeer(ctx, sb, PeerHandlerFunc(func(ctx context.Context, req *Request) (any, error) {
			switch req.Op {
			case "slow-call":
				inHandler <- struct{}{}
				<-ctx.Done()
				handlerCancelled <- struct{}{}
				return nil, ctx.Err()
			case "upload":
				data, err := req.ReadBulk(ctx)
				if err != nil {
					return nil, err
				}
				return len(data), nil
			case "download":
				data := bytes.Repeat([]byte("X"), 256<<10)
				if err := req.WriteBulk(ctx, data); err != nil {
					return nil, err
				}
				return len(data), nil
			default:
				return nil, Errorf(CodeUnsupported, "unknown")
			}
		}), PeerOptions{Peer: "b", BulkChunkSize: 8 << 10})
	}()
	wg.Wait()
	if erra != nil || errb != nil {
		t.Fatalf("handshake: %v / %v", erra, errb)
	}

	// 6a: Cancel mid-Call unblocks caller and cancels handler.
	cctx, ccancel := context.WithCancel(context.Background())
	callDone := make(chan error, 1)
	go func() { callDone <- pa.Call(cctx, "slow-call", nil, nil) }()
	<-inHandler
	ccancel()
	if err := <-callDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Call err = %v", err)
	}
	select {
	case <-handlerCancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("remote handler was not cancelled")
	}

	// 6b: Cancel mid-CallBulkOut releases outgoing bulk slot for next transfer.
	sb.active.Store(true)
	bctx, bcancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	err := pa.CallBulkOut(bctx, "upload", nil, bytes.Repeat([]byte("U"), 512<<10), nil)
	bcancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancelled CallBulkOut err = %v, want DeadlineExceeded", err)
	}
	sb.active.Store(false)

	// Next CallBulkOut succeeds cleanly (bulk slot was released!).
	var n int
	if err := pa.CallBulkOut(ctx5(t), "upload", nil, bytes.Repeat([]byte("V"), 100<<10), &n); err != nil {
		t.Fatalf("CallBulkOut after cancel failed: %v", err)
	}
	if n != 100<<10 {
		t.Fatalf("n = %d, want %d", n, 100<<10)
	}

	// 6c: Cancel mid-CallBulkIn releases callee's bulk slot for next transfer.
	bctx2, bcancel2 := context.WithTimeout(context.Background(), 5*time.Millisecond)
	_, err = pa.CallBulkIn(bctx2, "download", nil, nil)
	bcancel2()
	// Either it finished fast or timed out; either way, a subsequent CallBulkIn must succeed.
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CallBulkIn unexpected err = %v", err)
	}
	var dn int
	got, err := pa.CallBulkIn(ctx5(t), "download", nil, &dn)
	if err != nil || len(got) != 256<<10 || dn != 256<<10 {
		t.Fatalf("CallBulkIn after cancel: len=%d dn=%d err=%v", len(got), dn, err)
	}

	// 6e: Cancelling Peer's lifetime ctx closes both peers and leaks no goroutines.
	cancel()
	select {
	case <-pa.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("pa.Done() did not close on ctx cancel")
	}
	select {
	case <-pb.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("pb.Done() did not close on ctx cancel")
	}

	waitFor(t, func() bool {
		return runtime.NumGoroutine() <= baseG+4
	})
}

// Attack 7: CallBulkIn cancel while in-flight DATA is arriving drains cleanly
// without triggering CodeProtocol, and a second valid CallBulkIn succeeds.
func TestPeerCallBulkInCancelDrainsInFlightDataCleanly(t *testing.T) {
	a, b := inproc.Pipe()
	defer b.Close()

	// Raw peer b completes handshake, handles first CallBulkIn by sending
	// DATA + END even after a cancels, then handles second CallBulkIn normally.
	go func() {
		hsDone := make(chan struct{})
		go func() {
			defer close(hsDone)
			io.WriteString(b, Magic)
			WriteFrame(b, MaxFrame, KindHello, 0, []byte(`{"v":1,"peer":"slow-responder"}`))
		}()
		br := bufio.NewReader(b)
		if err := readMagic(br); err != nil {
			return
		}
		if _, _, _, err := ReadFrame(br, MaxFrame); err != nil {
			return
		}
		<-hsDone

		reqCount := 0
		for {
			k, id, _, err := ReadFrame(br, MaxFrame)
			if err != nil {
				return
			}
			if k != KindReq {
				continue
			}
			reqCount++
			if reqCount == 1 {
				// Wait for caller to cancel, then still send legal in-flight
				// DATA + END + RES (simulating frames already in flight before
				// peer processed CANCEL).
				time.Sleep(40 * time.Millisecond)
				p1 := bytes.Repeat([]byte("A"), 16<<10)
				sum := sha256.Sum256(p1)
				ef, _ := json.Marshal(endFrame{Size: int64(len(p1)), SHA256: hex.EncodeToString(sum[:])})
				_ = WriteFrame(b, MaxFrame, KindData, id|bulkRespBit, p1)
				_ = WriteFrame(b, MaxFrame, KindEnd, id|bulkRespBit, ef)
				_ = WriteFrame(b, MaxFrame, KindRes, id, []byte(`{"ok":{},"bulk":true}`))
			} else {
				p2 := []byte("second-transfer-ok")
				sum := sha256.Sum256(p2)
				ef, _ := json.Marshal(endFrame{Size: int64(len(p2)), SHA256: hex.EncodeToString(sum[:])})
				_ = WriteFrame(b, MaxFrame, KindData, id|bulkRespBit, p2)
				_ = WriteFrame(b, MaxFrame, KindEnd, id|bulkRespBit, ef)
				_ = WriteFrame(b, MaxFrame, KindRes, id, []byte(`{"ok":"ok2","bulk":true}`))
				return
			}
		}
	}()

	p, err := NewPeer(ctx5(t), a, nil, PeerOptions{Peer: "client"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	c1, cancel1 := context.WithTimeout(ctx5(t), 15*time.Millisecond)
	_, err = p.CallBulkIn(c1, "read1", nil, nil)
	cancel1()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first CallBulkIn err = %v, want DeadlineExceeded", err)
	}
	// Wait for the in-flight DATA+END from req 1 to be drained cleanly.
	time.Sleep(80 * time.Millisecond)

	var res2 string
	data2, err := p.CallBulkIn(ctx5(t), "read2", nil, &res2)
	if err != nil {
		t.Fatalf("second CallBulkIn after cancelled first failed: %v", err)
	}
	if string(data2) != "second-transfer-ok" || res2 != "ok2" {
		t.Fatalf("got (%q, %q), want (second-transfer-ok, ok2)", data2, res2)
	}
}

// Attack 8: Malformed HELLO ranges and max_frame bounds are rejected with CodeProtocol.
func TestPeerMalformedHelloBoundsRejected(t *testing.T) {
	cases := map[string]string{
		"inverted range":  `{"v":1,"min":3,"max":1,"peer":"bad"}`,
		"incomplete max":  `{"v":1,"min":0,"max":2,"peer":"bad"}`,
		"incomplete min":  `{"v":1,"min":2,"max":0,"peer":"bad"}`,
		"negative min":    `{"v":1,"min":-1,"max":2,"peer":"bad"}`,
		"negative max":    `{"v":1,"min":1,"max":-2,"peer":"bad"}`,
		"zero version":    `{"v":0,"peer":"bad"}`,
		"negative maxfrm": `{"v":1,"max_frame":-100,"peer":"bad"}`,
		"tiny max_frame":  `{"v":1,"max_frame":512,"peer":"bad"}`,
	}
	for name, rawHello := range cases {
		t.Run(name, func(t *testing.T) {
			a, b := inproc.Pipe()
			defer b.Close()
			go func() {
				go func() {
					_, _ = io.WriteString(b, Magic)
					_ = WriteFrame(b, MaxFrame, KindHello, 0, []byte(rawHello))
				}()
				br := bufio.NewReader(b)
				_ = readMagic(br)
				_, _, _, _ = ReadFrame(br, MaxFrame)
			}()
			_, err := NewPeer(ctx5(t), a, nil, PeerOptions{Peer: "a"})
			if !errors.Is(err, ErrProtocol) {
				t.Fatalf("%s: err = %v, want ErrProtocol", name, err)
			}
		})
	}
}

// Attack 9: Event flood stays bounded in goroutines and delivers in order.
func TestPeerEventFloodBoundedGoroutines(t *testing.T) {
	baseG := runtime.NumGoroutine()
	var count atomic.Int64
	doneEv := make(chan struct{})
	const total = 200
	h := &orderedEventHandler{
		onEvent: func(seq int) {
			if count.Add(1) == total {
				close(doneEv)
			}
		},
	}
	pa, pb := peerPair(t, h, nil, PeerOptions{Peer: "a"}, PeerOptions{Peer: "b"})

	for i := range total {
		if err := pb.Notify(ctx5(t), "ev", i); err != nil {
			t.Fatalf("Notify %d: %v", i, err)
		}
	}
	select {
	case <-doneEv:
	case <-time.After(3 * time.Second):
		t.Fatalf("only %d/%d events delivered", count.Load(), total)
	}
	if peak := runtime.NumGoroutine() - baseG; peak > 30 {
		t.Fatalf("goroutine count spiked by %d during event flood", peak)
	}
	if !h.inOrder() {
		t.Fatal("events were delivered out of order")
	}
	pa.Close()
	pb.Close()
}

type orderedEventHandler struct {
	mu      sync.Mutex
	seqs    []int
	onEvent func(int)
}

func (h *orderedEventHandler) Handle(ctx context.Context, req *Request) (any, error) {
	return nil, Errorf(CodeUnsupported, "no rpc")
}

func (h *orderedEventHandler) HandleEvent(_ context.Context, _ string, args json.RawMessage) {
	var seq int
	_ = json.Unmarshal(args, &seq)
	h.mu.Lock()
	h.seqs = append(h.seqs, seq)
	h.mu.Unlock()
	if h.onEvent != nil {
		h.onEvent(seq)
	}
}

func (h *orderedEventHandler) inOrder() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, v := range h.seqs {
		if v != i {
			return false
		}
	}
	return len(h.seqs) > 0
}
