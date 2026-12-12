package wire

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// TestRev2CallBulkOutBusyKillsConnection proves that when a Peer is at
// MaxInFlight and receives a CallBulkOut, handleReq rejects it with CodeBusy
// without installing a discard bulkRecv for the pipelined KindData/KindEnd
// frames that the caller immediately streams. The next DATA/END frame then
// hits "unexpected bulk DATA/END for unknown id" -> GOAWAY (CodeProtocol),
// tearing down the entire Peer connection and killing all healthy in-flight
// RPCs.
func TestRev2CallBulkOutBusyKillsConnection(t *testing.T) {
	rawA, rawB := bufPipe()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	inFlightStarted := make(chan struct{})
	releaseInFlight := make(chan struct{})

	var pa, pb *Peer
	var errA, errB error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		pa, errA = NewPeer(ctx, rawA, nil, PeerOptions{Peer: "a"})
	}()
	go func() {
		defer wg.Done()
		h := PeerHandlerFunc(func(ctx context.Context, req *Request) (any, error) {
			if req.Op == "hold" {
				close(inFlightStarted)
				select {
				case <-releaseInFlight:
					return map[string]bool{"held": true}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			data, err := req.ReadBulk(ctx)
			if err != nil {
				return nil, err
			}
			return map[string]int{"n": len(data)}, nil
		})
		pb, errB = NewPeer(ctx, rawB, h, PeerOptions{
			Peer:        "b",
			MaxInFlight: 1,
		})
	}()
	wg.Wait()
	if errA != nil || errB != nil {
		t.Fatalf("NewPeer: a=%v b=%v", errA, errB)
	}
	defer pa.Close()
	defer pb.Close()

	// 1. Occupy pb's single MaxInFlight slot with a healthy RPC.
	holdErrCh := make(chan error, 1)
	var holdRes map[string]bool
	go func() {
		holdErrCh <- pa.Call(ctx, "hold", nil, &holdRes)
	}()

	select {
	case <-inFlightStarted:
	case <-ctx.Done():
		t.Fatal("timed out waiting for hold RPC to start")
	}

	// 2. Make a CallBulkOut while pb is at MaxInFlight. It must fail with
	// ErrBusy and leave the connection and the in-flight "hold" RPC intact.
	bulkErr := pa.CallBulkOut(ctx, "upload", nil, []byte("bulk-payload-while-busy"), nil)
	if !errors.Is(bulkErr, ErrBusy) {
		t.Fatalf("CallBulkOut while at MaxInFlight: got %v, want ErrBusy", bulkErr)
	}

	// 3. Release the healthy in-flight RPC; it must succeed and the Peer must
	// still be open.
	close(releaseInFlight)
	if err := <-holdErrCh; err != nil {
		t.Fatalf("healthy in-flight Call was killed by busy CallBulkOut: %v (pa.Err=%v pb.Err=%v)", err, pa.Err(), pb.Err())
	}
	if !holdRes["held"] {
		t.Fatalf("holdRes = %v, want held=true", holdRes)
	}
	if pa.Err() != nil || pb.Err() != nil {
		t.Fatalf("peers closed after busy CallBulkOut: pa.Err=%v pb.Err=%v", pa.Err(), pb.Err())
	}
}

// TestRev2AnswerNoWaitDropsBusyResponseHangingCaller proves that when a Peer's
// rpcQ is momentarily full and an incoming RPC hits MaxInFlight, answerNoWait
// silently drops the KindRes(ErrBusy) frame. Even after rpcQ drains and the
// connection is completely idle, the caller's Peer.Call hangs until its
// context deadline instead of receiving ErrBusy.
func TestRev2AnswerNoWaitDropsBusyResponseHangingCaller(t *testing.T) {
	rawA, rawB := bufPipe()

	var gateMu sync.Mutex
	blockWrites := false
	writeHit := make(chan struct{}, 1)
	releaseWrites := make(chan struct{})

	gatedB := &gateRWC{
		ReadWriteCloser: rawB,
		onWrite: func(p []byte) {
			gateMu.Lock()
			blocking := blockWrites
			gateMu.Unlock()
			if blocking {
				select {
				case writeHit <- struct{}{}:
				default:
				}
				<-releaseWrites
			}
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	holdStarted := make(chan struct{})
	releaseHold := make(chan struct{})

	var pa, pb *Peer
	var errA, errB error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		pa, errA = NewPeer(ctx, rawA, nil, PeerOptions{Peer: "a"})
	}()
	go func() {
		defer wg.Done()
		h := PeerHandlerFunc(func(ctx context.Context, req *Request) (any, error) {
			if req.Op == "hold" {
				close(holdStarted)
				select {
				case <-releaseHold:
					return map[string]bool{"ok": true}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return map[string]bool{"ok": true}, nil
		})
		pb, errB = NewPeer(ctx, gatedB, h, PeerOptions{
			Peer:        "b",
			MaxInFlight: 1,
			MaxQueued:   2,
		})
	}()
	wg.Wait()
	if errA != nil || errB != nil {
		t.Fatalf("NewPeer: a=%v b=%v", errA, errB)
	}
	var releaseOnce sync.Once
	unblockWrites := func() {
		releaseOnce.Do(func() {
			gateMu.Lock()
			blockWrites = false
			gateMu.Unlock()
			close(releaseWrites)
		})
	}
	defer func() {
		unblockWrites()
		pa.Close()
		pb.Close()
	}()

	// 1. Occupy pb's single MaxInFlight slot.
	holdErrCh := make(chan error, 1)
	go func() {
		holdErrCh <- pa.Call(ctx, "hold", nil, nil)
	}()
	select {
	case <-holdStarted:
	case <-ctx.Done():
		t.Fatal("timed out waiting for hold RPC")
	}

	// 2. Momentarily stall pb's writer and fill pb.rpcQ (1 in writer + 2 in rpcQ).
	gateMu.Lock()
	blockWrites = true
	gateMu.Unlock()

	if err := pb.Notify(ctx, "fill-1", nil); err != nil {
		t.Fatalf("Notify 1: %v", err)
	}
	select {
	case <-writeHit:
	case <-ctx.Done():
		t.Fatal("timed out waiting for pb writer to stall")
	}
	if err := pb.Notify(ctx, "fill-2", nil); err != nil {
		t.Fatalf("Notify 2: %v", err)
	}
	if err := pb.Notify(ctx, "fill-3", nil); err != nil {
		t.Fatalf("Notify 3: %v", err)
	}

	// 3. Send a second Call from pa while pb is at MaxInFlight AND pb.rpcQ is full.
	busyCtx, busyCancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer busyCancel()
	busyErrCh := make(chan error, 1)
	go func() {
		busyErrCh <- pa.Call(busyCtx, "second", nil, nil)
	}()

	// Give pb.reader time to read the second REQ and hit answerNoWait while rpcQ is full.
	time.Sleep(30 * time.Millisecond)

	// 4. Unblock pb's writer and complete the first Call; the connection is now
	// completely drained and healthy.
	unblockWrites()
	close(releaseHold)
	if err := <-holdErrCh; err != nil {
		t.Fatalf("hold Call failed: %v", err)
	}

	// 5. The second Call must receive ErrBusy, NOT hang until deadline.
	err := <-busyErrCh
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("second Call got %v, want ErrBusy (answerNoWait dropped KindRes when rpcQ was full)", err)
	}
}

// TestRev2CancelledCallBulkInLeaksRespBulkMap proves that cancelling a
// CallBulkIn after KindReq is sent — when the server respects ctx and returns
// without calling WriteBulk — leaves the discard *bulkRecv entry in
// Peer.respBulkIn forever, leaking memory on every cancelled CallBulkIn.
func TestRev2CancelledCallBulkInLeaksRespBulkMap(t *testing.T) {
	rawA, rawB := bufPipe()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	reqReceived := make(chan struct{}, 1)

	var pa, pb *Peer
	var errA, errB error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		pa, errA = NewPeer(ctx, rawA, nil, PeerOptions{Peer: "a"})
	}()
	go func() {
		defer wg.Done()
		h := PeerHandlerFunc(func(ctx context.Context, req *Request) (any, error) {
			if req.Op == "ping-sync" {
				return map[string]bool{"ok": true}, nil
			}
			select {
			case reqReceived <- struct{}{}:
			default:
			}
			// Wait for cancellation, then return error without calling WriteBulk.
			<-ctx.Done()
			return nil, ctx.Err()
		})
		pb, errB = NewPeer(ctx, rawB, h, PeerOptions{Peer: "b"})
	}()
	wg.Wait()
	if errA != nil || errB != nil {
		t.Fatalf("NewPeer: a=%v b=%v", errA, errB)
	}
	defer pa.Close()
	defer pb.Close()

	const iterations = 16
	for i := 0; i < iterations; i++ {
		cctx, ccancel := context.WithCancel(ctx)
		errCh := make(chan error, 1)
		go func() {
			_, err := pa.CallBulkIn(cctx, "slow-download", nil, nil)
			errCh <- err
		}()
		select {
		case <-reqReceived:
		case <-ctx.Done():
			t.Fatalf("iter %d: timed out waiting for server to receive CallBulkIn", i)
		}
		ccancel()
		if err := <-errCh; !errors.Is(err, context.Canceled) {
			t.Fatalf("iter %d: CallBulkIn err = %v, want context.Canceled", i, err)
		}
	}

	// Synchronize: wait until all server handlers finish and pa.reader has
	// processed all KindRes frames by issuing a normal Call after pb is idle.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		pb.mu.Lock()
		n := len(pb.inflight)
		pb.mu.Unlock()
		if n == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := pa.Call(ctx, "ping-sync", nil, nil); err != nil {
		t.Fatalf("sync Call: %v", err)
	}

	pa.mu.Lock()
	leaked := len(pa.respBulkIn)
	pa.mu.Unlock()
	if leaked != 0 {
		t.Fatalf("pa.respBulkIn leaked %d entries after %d cancelled CallBulkIn calls (want 0)", leaked, iterations)
	}
}
