package wire

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"sync"
	"testing"
	"time"
)

// gateRWC wraps an io.ReadWriteCloser and lets a test intercept Write calls.
type gateRWC struct {
	io.ReadWriteCloser
	onWrite func(p []byte)
}

func (g *gateRWC) Write(p []byte) (int, error) {
	if g.onWrite != nil {
		g.onWrite(p)
	}
	return g.ReadWriteCloser.Write(p)
}

// bufPipe returns two io.ReadWriteClosers connected by unbounded in-memory
// buffers so writes on one side do not synchronously block on the other side's
// reads (useful for testing one-way write stalls without pipe-level coupling).
func bufPipe() (io.ReadWriteCloser, io.ReadWriteCloser) {
	ab := newBufStream()
	ba := newBufStream()
	return &duplexStream{r: ba, w: ab}, &duplexStream{r: ab, w: ba}
}

type bufStream struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    bytes.Buffer
	closed bool
}

func newBufStream() *bufStream {
	s := &bufStream{}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *bufStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	n, err := s.buf.Write(p)
	s.cond.Broadcast()
	return n, err
}

func (s *bufStream) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.buf.Len() == 0 && !s.closed {
		s.cond.Wait()
	}
	if s.buf.Len() == 0 && s.closed {
		return 0, io.EOF
	}
	return s.buf.Read(p)
}

func (s *bufStream) Close() error {
	s.mu.Lock()
	s.closed = true
	s.cond.Broadcast()
	s.mu.Unlock()
	return nil
}

type duplexStream struct {
	r *bufStream
	w *bufStream
}

func (d *duplexStream) Read(p []byte) (int, error)  { return d.r.Read(p) }
func (d *duplexStream) Write(p []byte) (int, error) { return d.w.Write(p) }
func (d *duplexStream) Close() error {
	_ = d.r.Close()
	_ = d.w.Close()
	return nil
}

// TestRevCallBulkOutHangsWhenEarlyOKArrivesBeforeEndWritten proves that when a
// handler answers OK early without reading bulk and KindRes arrives while
// CallBulkOut is waiting for KindEnd to be written, streamBulkLocked consumes
// the answer from abortCh (the same channel as waitAnswer's ch) and returns
// nil, leaving CallBulkOut hung forever in waitAnswer.
func TestRevCallBulkOutHangsWhenEarlyOKArrivesBeforeEndWritten(t *testing.T) {
	rawA, rawB := bufPipe()
	resSent := make(chan struct{})
	releaseEnd := make(chan struct{})
	var endOnce sync.Once
	endHit := make(chan struct{})

	gatedA := &gateRWC{
		ReadWriteCloser: rawA,
		onWrite: func(p []byte) {
			if len(p) >= 5 && Kind(p[4]) == KindEnd {
				endOnce.Do(func() { close(endHit) })
				<-releaseEnd
			}
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var pa, pb *Peer
	var errA, errB error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		pa, errA = NewPeer(ctx, gatedA, nil, PeerOptions{Peer: "a"})
	}()
	go func() {
		defer wg.Done()
		h := PeerHandlerFunc(func(ctx context.Context, req *Request) (any, error) {
			// Return OK immediately without calling req.ReadBulk.
			defer func() {
				go func() {
					// Give pb's writer a moment to flush KindRes.
					time.Sleep(20 * time.Millisecond)
					close(resSent)
				}()
			}()
			return map[string]string{"status": "early-ok"}, nil
		})
		pb, errB = NewPeer(ctx, rawB, h, PeerOptions{Peer: "b"})
	}()
	wg.Wait()
	if errA != nil || errB != nil {
		t.Fatalf("NewPeer: a=%v b=%v", errA, errB)
	}
	defer pa.Close()
	defer pb.Close()

	callCtx, callCancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer callCancel()

	done := make(chan error, 1)
	var res map[string]string
	go func() {
		done <- pa.CallBulkOut(callCtx, "early", nil, []byte("payload"), &res)
	}()

	// Wait until KindEnd is held in Write and KindRes has been sent to pa.
	select {
	case <-endHit:
	case <-ctx.Done():
		t.Fatal("timed out waiting for KindEnd write")
	}
	select {
	case <-resSent:
	case <-ctx.Done():
		t.Fatal("timed out waiting for KindRes")
	}
	// Let pa.reader deliver KindRes into ch before releasing KindEnd.
	time.Sleep(30 * time.Millisecond)
	close(releaseEnd)

	err := <-done
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CallBulkOut hung until deadline after early OK arrived before KindEnd finished writing: %v", err)
	}
	if err != nil {
		t.Fatalf("CallBulkOut returned unexpected error: %v", err)
	}
	if res["status"] != "early-ok" {
		t.Fatalf("result = %v, want early-ok", res)
	}
}

// TestRevBulkCreditLeakDeadlocksSubsequentTransfers proves that when
// streamBulkLocked takes credit in takeCredit and then sendBulkFrame fails
// (e.g. ctx cancelled while bulkQ is full), the deducted credit is never
// refunded. Repeating this exhausts outCredit to 0 and permanently deadlocks
// all subsequent bulk transfers on the Peer.
func TestRevBulkCreditLeakDeadlocksSubsequentTransfers(t *testing.T) {
	rawA, rawB := bufPipe()

	var gateMu sync.Mutex
	blockData := false
	var dataHit chan struct{}
	var releaseData chan struct{}

	gatedA := &gateRWC{
		ReadWriteCloser: rawA,
		onWrite: func(p []byte) {
			if len(p) >= 5 && Kind(p[4]) == KindData {
				gateMu.Lock()
				blocking := blockData
				hit := dataHit
				rel := releaseData
				gateMu.Unlock()
				if blocking {
					select {
					case hit <- struct{}{}:
					default:
					}
					<-rel
				}
			}
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var pa, pb *Peer
	var errA, errB error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		pa, errA = NewPeer(ctx, gatedA, nil, PeerOptions{
			Peer:          "a",
			BulkChunkSize: 3 << 10,
		})
	}()
	go func() {
		defer wg.Done()
		h := PeerHandlerFunc(func(ctx context.Context, req *Request) (any, error) {
			data, err := req.ReadBulk(ctx)
			if err != nil {
				return nil, err
			}
			return map[string]int{"n": len(data)}, nil
		})
		pb, errB = NewPeer(ctx, rawB, h, PeerOptions{Peer: "b"})
	}()
	wg.Wait()
	if errA != nil || errB != nil {
		t.Fatalf("NewPeer: a=%v b=%v", errA, errB)
	}
	defer pa.Close()
	defer pb.Close()

	payload := bytes.Repeat([]byte("x"), 64<<10)
	// Each cancelled transfer leaks 3 KiB (the chunk taken from outCredit right
	// before sendBulkFrame blocks on full bulkQ and returns ctx.Err()).
	// After 17 iterations, outCredit drops from 64 KiB to 15 KiB, which is below
	// the receiver's 1/4-window credit grant threshold (16 KiB).
	for i := 0; i < 17; i++ {
		hit := make(chan struct{}, 1)
		rel := make(chan struct{})
		gateMu.Lock()
		blockData = true
		dataHit = hit
		releaseData = rel
		gateMu.Unlock()

		cctx, ccancel := context.WithCancel(ctx)
		errCh := make(chan error, 1)
		go func() {
			errCh <- pa.CallBulkOut(cctx, "up", nil, payload, nil)
		}()

		select {
		case <-hit:
		case <-ctx.Done():
			t.Fatalf("iter %d: timed out waiting for DATA write", i)
		}
		// Give streamBulkLocked time to fill bulkQ (4 frames) and block on
		// sendBulkFrame after takeCredit deducted the 6th chunk.
		time.Sleep(10 * time.Millisecond)
		ccancel()

		gateMu.Lock()
		blockData = false
		gateMu.Unlock()
		close(rel)

		if err := <-errCh; !errors.Is(err, context.Canceled) {
			t.Fatalf("iter %d: CallBulkOut err = %v, want context.Canceled", i, err)
		}
		// Let b process KindCancel and send back CREDIT for chunk 1.
		time.Sleep(10 * time.Millisecond)
	}

	// Now a normal 32 KiB bulk transfer must succeed; because outCredit leaked
	// below 16 KiB (inWindowTarget/4), pa sends 15 KiB and hits outCredit=0 while
	// pb's deficit (15 KiB) is below its 16 KiB grant threshold -> permanent deadlock.
	finalCtx, finalCancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer finalCancel()
	var res map[string]int
	finalPayload := bytes.Repeat([]byte("y"), 32<<10)
	if err := pa.CallBulkOut(finalCtx, "up", nil, finalPayload, &res); err != nil {
		t.Fatalf("subsequent CallBulkOut deadlocked after cancelled transfers (credit leak): %v", err)
	}
	if res["n"] != len(finalPayload) {
		t.Fatalf("res[n] = %d, want %d", res["n"], len(finalPayload))
	}
}

// TestRevCreditOverflowWedgesBulkCredit proves that a hostile CREDIT frame
// with math.MaxInt64 bytes overflows outCredit (int64) to a negative number
// instead of rejecting with GOAWAY (CodeProtocol) or saturating, permanently
// wedging subsequent bulk transfers.
func TestRevCreditOverflowWedgesBulkCredit(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Raw peer b completes HELLO, sends overflowing CREDIT, then drains frames.
	peerDone := make(chan struct{})
	go func() {
		defer close(peerDone)
		br := bufio.NewReader(b)
		_, _ = io.WriteString(b, Magic)
		_ = WriteFrame(b, MaxFrame, KindHello, 0, []byte(`{"v":1,"peer":"hostile-credit"}`))
		if err := readMagic(br); err != nil {
			return
		}
		if _, _, _, err := ReadFrame(br, MaxFrame); err != nil {
			return
		}
		// Overflow int64: InitialCredit (65536) + MaxInt64 < 0.
		body, _ := json.Marshal(creditFrame{Bytes: math.MaxInt64})
		_ = WriteFrame(b, MaxFrame, KindCredit, 0, body)
		for {
			k, id, _, err := ReadFrame(br, MaxFrame)
			if err != nil {
				return
			}
			if k == KindEnd {
				_ = WriteFrame(b, MaxFrame, KindRes, id, []byte(`{"ok":{}}`))
			}
		}
	}()

	pa, err := NewPeer(ctx, a, nil, PeerOptions{Peer: "a"})
	if err != nil {
		t.Fatalf("NewPeer: %v", err)
	}
	defer pa.Close()

	// Give pa.reader time to process the overflowing CREDIT frame.
	time.Sleep(30 * time.Millisecond)

	callCtx, callCancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer callCancel()
	err = pa.CallBulkOut(callCtx, "up", nil, []byte("hello"), nil)
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CallBulkOut hung after overflowing CREDIT (outCredit wrapped negative): %v", err)
	}
	if err != nil && !errors.Is(err, ErrProtocol) {
		t.Fatalf("CallBulkOut returned unexpected error %v (want nil or ErrProtocol)", err)
	}
}

type revEventHandler struct {
	got chan string
}

func (h *revEventHandler) Handle(ctx context.Context, req *Request) (any, error) {
	return map[string]bool{"ok": true}, nil
}

func (h *revEventHandler) HandleEvent(ctx context.Context, op string, args json.RawMessage) {
	select {
	case h.got <- op:
	default:
	}
}

// TestRevReaderBlocksOnWriteWhenRPCQueueFull proves that Peer.handleReq calls
// p.answer synchronously on the reader goroutine, which blocks ReadFrame inside
// sendRPC when rpcQ is full and the writer is stalled.
func TestRevReaderBlocksOnWriteWhenRPCQueueFull(t *testing.T) {
	rawA, rawB := bufPipe()
	defer rawB.Close()

	var gateMu sync.Mutex
	blockWrites := false
	releaseWrites := make(chan struct{})
	writeHit := make(chan struct{}, 1)

	gatedA := &gateRWC{
		ReadWriteCloser: rawA,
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

	// Raw peer b completes handshake.
	brB := bufio.NewReader(rawB)
	helloDone := make(chan error, 1)
	go func() {
		_, _ = io.WriteString(rawB, Magic)
		_ = WriteFrame(rawB, MaxFrame, KindHello, 0, []byte(`{"v":1,"peer":"b"}`))
		if err := readMagic(brB); err != nil {
			helloDone <- err
			return
		}
		_, _, _, err := ReadFrame(brB, MaxFrame)
		helloDone <- err
	}()

	evh := &revEventHandler{got: make(chan string, 4)}
	pa, err := NewPeer(ctx, gatedA, evh, PeerOptions{
		Peer:        "a",
		MaxQueued:   2,
		MaxInFlight: 1,
	})
	if err != nil {
		t.Fatalf("NewPeer: %v", err)
	}
	defer func() {
		close(releaseWrites)
		pa.Close()
	}()
	if err := <-helloDone; err != nil {
		t.Fatalf("b handshake: %v", err)
	}

	// Stall pa's writer and fill pa.rpcQ to capacity (1 in writer + 2 in rpcQ).
	gateMu.Lock()
	blockWrites = true
	gateMu.Unlock()

	if err := pa.Notify(ctx, "fill-1", nil); err != nil {
		t.Fatalf("Notify 1: %v", err)
	}
	select {
	case <-writeHit:
	case <-ctx.Done():
		t.Fatal("timed out waiting for writer to block")
	}
	if err := pa.Notify(ctx, "fill-2", nil); err != nil {
		t.Fatalf("Notify 2: %v", err)
	}
	if err := pa.Notify(ctx, "fill-3", nil); err != nil {
		t.Fatalf("Notify 3: %v", err)
	}

	// Now b sends a malformed KindReq followed by a KindEvent. Because pa's
	// reader must never block ReadFrame on a write, pa must still read and
	// deliver the KindEvent even while pa's writer and rpcQ are full.
	if err := WriteFrame(rawB, MaxFrame, KindReq, 1, []byte(`{malformed`)); err != nil {
		t.Fatalf("write malformed req: %v", err)
	}
	if err := WriteFrame(rawB, MaxFrame, KindEvent, 0, []byte(`{"op":"still-reading"}`)); err != nil {
		t.Fatalf("write event: %v", err)
	}

	select {
	case op := <-evh.got:
		if op != "still-reading" {
			t.Fatalf("got event %q, want still-reading", op)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("Peer reader blocked on write (sendRPC) when rpcQ was full; KindEvent was never read")
	}
}

// TestRevDataAfterEndPoisonsActiveBulk proves that sending KindData after
// KindEnd for an already-finished transfer is silently accepted instead of
// rejected as a protocol error, and poisons activeInID so the next valid bulk
// transfer fails.
func TestRevDataAfterEndPoisonsActiveBulk(t *testing.T) {
	rawA, rawB := bufPipe()
	defer rawB.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	brB := bufio.NewReader(rawB)
	helloDone := make(chan error, 1)
	go func() {
		_, _ = io.WriteString(rawB, Magic)
		_ = WriteFrame(rawB, MaxFrame, KindHello, 0, []byte(`{"v":1,"peer":"b"}`))
		if err := readMagic(brB); err != nil {
			helloDone <- err
			return
		}
		_, _, _, err := ReadFrame(brB, MaxFrame)
		helloDone <- err
	}()

	h := PeerHandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		data, err := req.ReadBulk(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]int{"n": len(data)}, nil
	})
	pa, err := NewPeer(ctx, rawA, h, PeerOptions{Peer: "a"})
	if err != nil {
		t.Fatalf("NewPeer: %v", err)
	}
	defer pa.Close()
	if err := <-helloDone; err != nil {
		t.Fatalf("b handshake: %v", err)
	}

	// 1. Complete a valid bulk transfer for id=1.
	payload := []byte("hello")
	sum := sha256.Sum256(payload)
	ef, _ := json.Marshal(endFrame{Size: int64(len(payload)), SHA256: hex.EncodeToString(sum[:])})
	_ = WriteFrame(rawB, MaxFrame, KindReq, 1, []byte(`{"op":"up","bulk_in":true}`))
	_ = WriteFrame(rawB, MaxFrame, KindData, 1, payload)
	_ = WriteFrame(rawB, MaxFrame, KindEnd, 1, ef)

	for {
		k, id, _, err := ReadFrame(brB, MaxFrame)
		if err != nil {
			t.Fatalf("read res 1: %v", err)
		}
		if k == KindRes && id == 1 {
			break
		}
	}

	// 2. Send illegal KindData AFTER KindEnd for already-finished id=1.
	_ = WriteFrame(rawB, MaxFrame, KindData, 1, []byte("after-end"))

	// Peer must reject DATA after END with GOAWAY (CodeProtocol) and close.
	select {
	case <-pa.Done():
		if !errors.Is(pa.Err(), ErrProtocol) {
			t.Fatalf("pa.Err() = %v, want ErrProtocol", pa.Err())
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("Peer silently accepted KindData after KindEnd instead of rejecting with GOAWAY/ErrProtocol")
	}
}

// TestRevTinyMaxFrameDisablesPingAndBreaksPeer proves that negotiating a tiny
// max_frame (e.g. 10 bytes) from a hostile peer is accepted by NewPeer, and
// then causes pingLoop to fail encoding KindPing with ErrTooLarge and silently
// exit without closing the peer — disabling PingTimeout liveness detection.
func TestRevTinyMaxFrameDisablesPingAndBreaksPeer(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	go func() {
		br := bufio.NewReader(b)
		_, _ = io.WriteString(b, Magic)
		_ = WriteFrame(b, MaxFrame, KindHello, 0, []byte(`{"v":1,"peer":"tiny-hostile","max_frame":10}`))
		_ = readMagic(br)
		_, _, _, _ = ReadFrame(br, MaxFrame)
		// Stall forever: never answer PINGs, never close.
		<-ctx.Done()
	}()

	pa, err := NewPeer(ctx, a, nil, PeerOptions{
		Peer:         "a",
		PingInterval: 20 * time.Millisecond,
		PingTimeout:  60 * time.Millisecond,
	})
	if err != nil {
		// Rejecting tiny max_frame at handshake with ErrProtocol is valid.
		if !errors.Is(err, ErrProtocol) {
			t.Fatalf("NewPeer err = %v, want ErrProtocol", err)
		}
		return
	}
	defer pa.Close()

	// If NewPeer accepted the connection, PingTimeout MUST still fire and close pa.
	select {
	case <-pa.Done():
	case <-time.After(300 * time.Millisecond):
		t.Fatalf("NewPeer accepted max_frame=%d and pingLoop silently died; stalled peer never timed out", pa.MaxFrame())
	}
}
