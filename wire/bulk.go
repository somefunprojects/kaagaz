package wire

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash"
	"math"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// InitialCredit is the initial link-wide bulk byte credit window (64 KiB).
	InitialCredit int64 = 64 << 10
	// MinCredit is the lower bound of the adaptive credit window (64 KiB).
	MinCredit int64 = 64 << 10
	// MaxCredit is the upper bound of the adaptive credit window (4 MiB).
	MaxCredit int64 = 4 << 20

	defaultBulkChunkSize = 32 << 10

	// bulkRespBit distinguishes bulk DATA/END frames sent in response to a
	// CallBulkIn (callee -> caller) from bulk DATA/END frames sent by a
	// CallBulkOut (caller -> callee), avoiding any ID collision in a
	// symmetric bidirectional Peer.
	bulkRespBit uint64 = 1 << 62
)

// endFrame is the JSON body of KindEnd.
type endFrame struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// creditFrame is the JSON body of KindCredit.
type creditFrame struct {
	Bytes int64 `json:"bytes"`
}

// bulkRecv accumulates incoming KindData frames for one transfer and verifies
// size and SHA-256 on KindEnd.
type bulkRecv struct {
	mu      sync.Mutex
	buf     []byte
	hasher  hash.Hash
	size    int64
	started bool
	discard bool
	done    bool
	err     error
	doneCh  chan struct{}
}

func newBulkRecv() *bulkRecv {
	return &bulkRecv{
		hasher: sha256.New(),
		doneCh: make(chan struct{}),
	}
}

func (b *bulkRecv) hasStarted() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.started || b.done
}

func (b *bulkRecv) isDone() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.done
}

func (b *bulkRecv) setDiscard() {
	b.mu.Lock()
	b.discard = true
	b.buf = nil
	b.mu.Unlock()
}

func (b *bulkRecv) appendData(chunk []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done {
		return
	}
	b.started = true
	b.size += int64(len(chunk))
	if b.discard {
		return
	}
	b.buf = append(b.buf, chunk...)
	_, _ = b.hasher.Write(chunk)
}

func (b *bulkRecv) finish(ef endFrame) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done {
		return
	}
	b.done = true
	if !b.discard {
		gotHex := hex.EncodeToString(b.hasher.Sum(nil))
		switch {
		case ef.Size != b.size:
			b.buf = nil
			b.err = Errorf(CodeProtocol, "bulk transfer size mismatch: got %d bytes, expected %d", b.size, ef.Size)
		case ef.SHA256 != gotHex:
			b.buf = nil
			b.err = Errorf(CodeProtocol, "bulk transfer SHA-256 mismatch")
		}
	}
	close(b.doneCh)
}

func (b *bulkRecv) abort(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done {
		return
	}
	b.done = true
	b.buf = nil
	b.err = err
	close(b.doneCh)
}

func (b *bulkRecv) wait(ctx context.Context, peerDone <-chan struct{}) ([]byte, error) {
	select {
	case <-b.doneCh:
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.err != nil {
			return nil, b.err
		}
		out := b.buf
		b.buf = nil
		return out, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-peerDone:
		return nil, errLinkClosed
	}
}

// ---------------------------------------------------------------- outgoing bulk

func (p *Peer) acquireOutBulk(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case p.outBulkSem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return p.mapSendErr(ctx, errLinkClosed)
	}
}

func (p *Peer) releaseOutBulk() {
	select {
	case <-p.outBulkSem:
	default:
	}
}

// sendBulk acquires the outgoing bulk slot and streams data + KindEnd.
// If bulkSent is non-nil, it is set to true once the bulk slot is acquired and
// streaming begins.
func (p *Peer) sendBulk(ctx context.Context, frameID uint64, data []byte, abortCh <-chan answer, bulkSent *atomic.Bool) error {
	if err := p.acquireOutBulk(ctx); err != nil {
		return err
	}
	defer p.releaseOutBulk()
	if bulkSent != nil {
		bulkSent.Store(true)
	}
	_, err := p.streamBulkLocked(ctx, frameID, data, abortCh)
	return err
}

// streamBulkLocked streams data as KindData chunks paced by link-wide credit,
// followed by KindEnd with SHA-256, and waits for KindEnd to be written so
// subsequent higher-priority frames (e.g. KindRes) never overtake KindEnd.
// If abortCh delivers an early KindRes at any point, streamBulkLocked withdraws
// queued bulk frames, sends KindCancel so the receiver cleans up any discard
// bulkRecv, and returns (&answer, nil) so the caller never loses the answer.
func (p *Peer) streamBulkLocked(ctx context.Context, frameID uint64, data []byte, abortCh <-chan answer) (*answer, error) {
	sum := sha256.Sum256(data)
	sentAny := false
	off := 0
	for off < len(data) {
		n, early, err := p.takeCredit(ctx, len(data)-off, abortCh)
		if early != nil || err != nil {
			if sentAny || early != nil {
				p.withdrawBulk(frameID)
				_, _ = p.sendCtrl(KindCancel, frameID, nil)
			}
			return early, err
		}
		chunk := data[off : off+n]
		_, early, err = p.sendBulkFrame(ctx, KindData, frameID, chunk, abortCh)
		if early != nil || err != nil {
			// sendBulkFrame did not enqueue chunk, so refund the credit
			// deducted by takeCredit to keep credit accounting exact.
			p.refundCredit(int64(n))
			if sentAny || early != nil {
				p.withdrawBulk(frameID)
				_, _ = p.sendCtrl(KindCancel, frameID, nil)
			}
			return early, err
		}
		sentAny = true
		off += n
	}
	efBody, err := json.Marshal(endFrame{
		Size:   int64(len(data)),
		SHA256: hex.EncodeToString(sum[:]),
	})
	if err != nil {
		return nil, err
	}
	f, early, err := p.sendBulkFrame(ctx, KindEnd, frameID, efBody, abortCh)
	if early != nil || err != nil {
		if sentAny || early != nil {
			p.withdrawBulk(frameID)
			_, _ = p.sendCtrl(KindCancel, frameID, nil)
		}
		return early, err
	}
	select {
	case <-f.written:
		return nil, nil
	case a := <-abortCh:
		p.withdrawBulk(frameID)
		_, _ = p.sendCtrl(KindCancel, frameID, nil)
		return &a, nil
	case <-ctx.Done():
		p.withdrawBulk(frameID)
		_, _ = p.sendCtrl(KindCancel, frameID, nil)
		return nil, ctx.Err()
	case <-p.done:
		return nil, errLinkClosed
	}
}

func (p *Peer) refundCredit(n int64) {
	if n <= 0 {
		return
	}
	p.credMu.Lock()
	p.outCredit += n
	close(p.credWake)
	p.credWake = make(chan struct{})
	p.credMu.Unlock()
}

func (p *Peer) takeCredit(ctx context.Context, want int, abortCh <-chan answer) (int, *answer, error) {
	if want > p.bulkChunk {
		want = p.bulkChunk
	}
	for {
		p.credMu.Lock()
		if p.outCredit > 0 {
			n := int64(want)
			if n > p.outCredit {
				n = p.outCredit
			}
			p.outCredit -= n
			p.credMu.Unlock()
			return int(n), nil, nil
		}
		wake := p.credWake
		p.credMu.Unlock()
		select {
		case <-wake:
		case a := <-abortCh:
			return 0, &a, nil
		case <-ctx.Done():
			return 0, nil, ctx.Err()
		case <-p.done:
			return 0, nil, errLinkClosed
		}
	}
}

func (p *Peer) handleCredit(body []byte) error {
	var cf creditFrame
	if json.Unmarshal(body, &cf) != nil || cf.Bytes <= 0 {
		return Errorf(CodeProtocol, "malformed or non-positive CREDIT frame")
	}
	p.credMu.Lock()
	if cf.Bytes > math.MaxInt64-p.outCredit {
		p.credMu.Unlock()
		return Errorf(CodeProtocol, "CREDIT frame overflows credit window")
	}
	p.outCredit += cf.Bytes
	close(p.credWake)
	p.credWake = make(chan struct{})
	p.credMu.Unlock()
	return nil
}

// ---------------------------------------------------------------- incoming bulk

// lookupBulkInLocked returns the active bulkRecv for id. Caller must hold p.mu.
func (p *Peer) lookupBulkInLocked(id uint64) *bulkRecv {
	if id&bulkRespBit != 0 {
		return p.respBulkIn[id&^bulkRespBit]
	}
	if b := p.reqBulkIn[id]; b != nil {
		return b
	}
	return p.respBulkIn[id]
}

func (p *Peer) handleData(id uint64, body []byte) error {
	n := int64(len(body))
	if n > p.inCreditAllowed {
		return Errorf(CodeProtocol, "bulk DATA (%d bytes) exceeded granted credit (%d bytes)", n, p.inCreditAllowed)
	}
	p.inCreditAllowed -= n

	p.mu.Lock()
	b := p.lookupBulkInLocked(id)
	if b == nil || b.isDone() {
		p.mu.Unlock()
		return Errorf(CodeProtocol, "unexpected bulk DATA for unknown or finished id %d", id)
	}
	if p.activeInID != 0 && p.activeInID != id {
		p.mu.Unlock()
		return Errorf(CodeProtocol, "interleaved bulk DATA for id %d while id %d is active", id, p.activeInID)
	}
	p.activeInID = id
	p.mu.Unlock()

	b.appendData(body)

	// Update adaptive credit target (rate * RTT clamped to [64 KiB, 4 MiB]).
	now := p.clock.Now()
	if p.inRateStart.IsZero() {
		p.inRateStart = now
		p.inRateBytes = n
	} else {
		p.inRateBytes += n
		if elapsed := now.Sub(p.inRateStart); elapsed > 0 {
			if rtt := p.RTT(); rtt > 0 {
				rate := float64(p.inRateBytes) / elapsed.Seconds()
				target := int64(rate * rtt.Seconds())
				if target < MinCredit {
					target = MinCredit
				} else if target > MaxCredit {
					target = MaxCredit
				}
				p.inWindowTarget = target
			}
		}
	}

	// Grant credit when deficit is at least 1/4 of the target window.
	if grant := p.inWindowTarget - p.inCreditAllowed; grant >= p.inWindowTarget/4 && grant > 0 {
		p.inCreditAllowed += grant
		p.queueCredit(grant)
	}
	return nil
}

func (p *Peer) handleEnd(id uint64, body []byte) error {
	var ef endFrame
	if json.Unmarshal(body, &ef) != nil || ef.Size < 0 {
		return Errorf(CodeProtocol, "malformed END frame")
	}
	p.mu.Lock()
	if p.activeInID != 0 && p.activeInID != id {
		p.mu.Unlock()
		return Errorf(CodeProtocol, "END for id %d while id %d is active", id, p.activeInID)
	}
	var b *bulkRecv
	if id&bulkRespBit != 0 {
		reqID := id &^ bulkRespBit
		b = p.respBulkIn[reqID]
		delete(p.respBulkIn, reqID)
	} else if rb := p.reqBulkIn[id]; rb != nil {
		b = rb
		delete(p.reqBulkIn, id)
	} else if rb := p.respBulkIn[id]; rb != nil {
		b = rb
		delete(p.respBulkIn, id)
	}
	if b == nil || b.isDone() {
		p.mu.Unlock()
		return Errorf(CodeProtocol, "unexpected bulk END for unknown or finished id %d", id)
	}
	p.activeInID = 0
	p.mu.Unlock()

	b.finish(ef)
	p.inRateStart = time.Time{}
	p.inRateBytes = 0
	p.replenishCreditToTarget()
	return nil
}

func (p *Peer) replenishCreditToTarget() {
	if grant := p.inWindowTarget - p.inCreditAllowed; grant > 0 {
		p.inCreditAllowed += grant
		p.queueCredit(grant)
	}
}
