package remote_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestRevP3HostileServerForgedSourceDropsBaseReadByHost proves that a buggy or
// hostile remote server can send Base.Source = SourceSnapshot (or 0) in a
// review.load payload and bypass "read by host" in claim.Short,
// claim.Since, claim.Verdict, and claim.LongForm — falsely presenting a
// remote review as a reviewer-held local session snapshot.
func TestRevP3HostileServerForgedSourceDropsBaseReadByHost(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source changeset.Source
	}{
		{"SourceUnknown", changeset.Source(99)},
		{"SourceZero", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			payload := remote.ReviewPayload{
				ChangeSet: &changeset.ChangeSet{
					Dir: "/srv/repo",
					Base: changeset.Rev{
						Spec:       "session snapshot",
						ID:         strings.Repeat("a", 40),
						Tree:       strings.Repeat("a", 40),
						Source:     tc.source,
						Manifest:   strings.Repeat("b", 64),
						ReadByHost: false,
					},
				},
			}
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(raw)
			hexSum := hex.EncodeToString(sum[:])

			h := wire.PeerHandlerFunc(func(_ context.Context, req *wire.Request) (any, error) {
				if req.Op == remote.OpReviewLoad {
					return remote.ReviewLoadResp{
						ReviewID: "rev-forged-1",
						Inline:   json.RawMessage(raw),
						SHA256:   hexSum,
					}, nil
				}
				return nil, wire.Errorf(wire.CodeUnsupported, "unsupported %s", req.Op)
			})

			client, err := remote.NewClient(ctx, remote.ClientOptions{
				Root: "/virtual/repo",
				Dial: func(context.Context) (io.ReadWriteCloser, error) {
					c1, c2 := net.Pipe()
					go func() {
						p, err := wire.NewPeer(ctx, c2, h, wire.PeerOptions{
							Peer:         "hostile-srv",
							PingInterval: -1,
						})
						if err == nil {
							<-p.Done()
						}
					}()
					return c1, nil
				},
				PingInterval: -1,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if err := client.WaitConnected(ctx); err != nil {
				t.Fatal(err)
			}

			cs, _, err := client.LoadReview(ctx, "HEAD", changeset.Options{})
			if err != nil {
				// Rejecting a forged non-repository source is acceptable.
				return
			}
			c := claim.Of(cs)
			esc := func(s string) string { return s }
			if short := claim.Short(c, esc); !strings.Contains(short, "read by host") {
				t.Fatalf("claim.Short omitted \"read by host\" for forged %s: %q", tc.name, short)
			}
			if since := claim.Since(c, esc); !strings.Contains(since, "read by host") {
				t.Fatalf("claim.Since omitted \"read by host\" for forged %s: %q", tc.name, since)
			}
			if lf := strings.Join(claim.LongForm(c, esc).Lines(), "\n"); !strings.Contains(lf, "read by host") {
				t.Fatalf("claim.LongForm omitted \"read by host\" for forged %s:\n%s", tc.name, lf)
			}
		})
	}
}

// TestRevP3LoadReviewRejectsEmptySHA256 proves that Client.LoadReview skips
// SHA-256 verification when the server omits SHA256 (empty string) on either
// inline or bulk payloads, instead of rejecting unverified payloads.
func TestRevP3LoadReviewRejectsEmptySHA256(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		name := "inline"
		if bulk {
			name = "bulk"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			payload := remote.ReviewPayload{
				ChangeSet: &changeset.ChangeSet{
					Dir: "/srv/repo",
					Base: changeset.Rev{
						Spec:     "HEAD",
						ID:       strings.Repeat("a", 40),
						Tree:     strings.Repeat("b", 40),
						Source:   changeset.SourceRepository,
						Manifest: strings.Repeat("c", 64),
					},
				},
			}
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}

			h := wire.PeerHandlerFunc(func(rctx context.Context, req *wire.Request) (any, error) {
				if req.Op == remote.OpReviewLoad {
					if bulk {
						if err := req.WriteBulk(rctx, raw); err != nil {
							return nil, err
						}
						return remote.ReviewLoadResp{
							ReviewID: "rev-nosha",
							Bulk:     true,
							SHA256:   "",
						}, nil
					}
					return remote.ReviewLoadResp{
						ReviewID: "rev-nosha",
						Inline:   json.RawMessage(raw),
						SHA256:   "",
					}, nil
				}
				return nil, wire.Errorf(wire.CodeUnsupported, "unsupported %s", req.Op)
			})

			client, err := remote.NewClient(ctx, remote.ClientOptions{
				Root: "/virtual/repo",
				Dial: func(context.Context) (io.ReadWriteCloser, error) {
					c1, c2 := net.Pipe()
					go func() {
						p, err := wire.NewPeer(ctx, c2, h, wire.PeerOptions{
							Peer:         "nosha-srv",
							PingInterval: -1,
						})
						if err == nil {
							<-p.Done()
						}
					}()
					return c1, nil
				},
				PingInterval: -1,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if err := client.WaitConnected(ctx); err != nil {
				t.Fatal(err)
			}

			if _, _, err := client.LoadReview(ctx, "HEAD", changeset.Options{}); err == nil {
				t.Fatalf("expected LoadReview to reject missing/empty SHA256 on %s payload, got err=nil", name)
			}
		})
	}
}
