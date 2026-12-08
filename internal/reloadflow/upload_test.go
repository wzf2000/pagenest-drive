package uploadflow

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
)

var fault = errors.New("injected failure")

type txStub struct{}

func (*txStub) UploadFenceExecutor() (uploadfence.Executor, error) { return nil, nil }

type gateStub struct {
	events     []string
	fail       string
	persistCtx error
}

func (g *gateStub) event(name string) error {
	g.events = append(g.events, name)
	if g.fail == name {
		return fault
	}
	return nil
}

func (g *gateStub) RegisterOn(_ context.Context, _ uploadfence.Binding, _ uploadfence.ApplicationTx) (string, error) {
	return strings.Repeat("a", 64), g.event("register")
}
func (g *gateStub) StartChunk(_ context.Context, _ uploadfence.Binding, _ string, _ int64) (uploadfence.Claim, error) {
	return uploadfence.Claim{}, g.event("claim-chunk")
}
func (g *gateStub) StartCancel(_ context.Context, _ uploadfence.Binding, _ string, _ int64) (uploadfence.Claim, error) {
	return uploadfence.Claim{}, g.event("claim-cancel")
}
func (g *gateStub) Finish(ctx context.Context, _ uploadfence.Claim) error {
	g.persistCtx = ctx.Err()
	return g.event("progress")
}
func (g *gateStub) FinishTerminalOn(_ context.Context, _ uploadfence.Claim, _ uploadfence.ApplicationTx) error {
	return g.event("journal-terminal")
}
func (g *gateStub) Block(ctx context.Context, _ uploadfence.Claim) error {
	g.persistCtx = ctx.Err()
	return g.event("block")
}
func (g *gateStub) Recover(ctx context.Context, binding uploadfence.Binding, _ string, n int64, prefix string, verify uploadfence.PrefixVerifier) (string, error) {
	if err := g.event("claim-read"); err != nil {
		return "", err
	}
	seen, err := verify(ctx, binding, n)
	if err != nil {
		return "", err
	}
	if seen != prefix {
		return "", uploadfence.ErrPrefixMismatch
	}
	return strings.Repeat("b", 64), g.event("rotate")
}

func session() Session {
	return Session{Owner: "public72", Binding: uploadfence.Binding{SessionID: "00000000-0000-8000-8000-000000000001",
		TargetHash: strings.Repeat("c", 64), PolicyHash: strings.Repeat("d", 64),
		OwnerID: 13, FileID: 23, EntityID: 37, PolicyID: 41, TotalBytes: 11, ChunkBytes: 4, ExpiresUnix: 1800000000}}
}

func events(t *testing.T, g *gateStub, wanted ...string) {
	t.Helper()
	if !reflect.DeepEqual(g.events, wanted) {
		t.Fatalf("events %v; want %v", g.events, wanted)
	}
}

func TestFirstChunkAcknowledgesOnlyAfterDurableWriter(t *testing.T) {
	ctx := context.Background()
	g := &gateStub{}
	f := &Flow{g}
	s := session()
	start, err := f.RegisterIn(ctx, s, &txStub{})
	if err != nil || start.AcknowledgedBytes != 0 || start.Schema != StartSchema || start.Generation == "" {
		t.Fatalf("start: %+v, %v", start, err)
	}
	ack, err := f.Chunk(ctx, s, start.Generation, 0, 4, strings.NewReader("abcd"), func(_ context.Context, offset, length int64, body io.Reader) error {
		if b, err := io.ReadAll(body); err != nil || offset != 0 || length != 4 || string(b) != "abcd" {
			t.Fatal("body/extent changed")
		}
		return g.event("durable-write")
	}, nil)
	if err != nil || ack.AcknowledgedBytes != 4 || ack.Schema != AckSchema || ack.Generation != start.Generation || ack.BindingHash != start.BindingHash {
		t.Fatalf("ack: %+v, %v", ack, err)
	}
	events(t, g, "register", "claim-chunk", "durable-write", "progress")
}

func TestMalformedAndUnclaimedChunksHaveNoEffects(t *testing.T) {
	ctx := context.Background()
	s := session()
	g := &gateStub{}
	f := &Flow{g}
	gen := strings.Repeat("a", 64)
	write := func(context.Context, int64, int64, io.Reader) error { t.Fatal("unclaimed writer"); return nil }
	for _, a := range [][2]int64{{-1, 4}, {3, 4}, {1, -1}, {0, 5}, {1, 3}, {2, 3}, {1 << 62, 4}} {
		ack, err := f.Chunk(ctx, s, gen, a[0], a[1], strings.NewReader("abcd"), write, nil)
		if !errors.Is(err, uploadfence.ErrRefused) || ack != (Receipt{}) {
			t.Fatalf("unexpected result for %v: %+v %v", a, ack, err)
		}
	}
	events(t, g)
	g.fail = "claim-chunk"
	if ack, err := f.Chunk(ctx, s, gen, 1, 4, strings.NewReader("abcd"), write, nil); !errors.Is(err, fault) || ack != (Receipt{}) {
		t.Fatalf("failed claim: %+v %v", ack, err)
	}
	events(t, g, "claim-chunk")
}

func TestPartialAndUnsettledBodyNeverAcknowledge(t *testing.T) {
	for _, fail := range []string{"durable-write", "progress"} {
		t.Run(fail, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			g := &gateStub{fail: fail}
			f := &Flow{g}
			ack, err := f.Chunk(ctx, session(), strings.Repeat("a", 64), 0, 4, strings.NewReader("abcd"), func(_ context.Context, _, _ int64, _ io.Reader) error {
				cancel()
				return g.event("durable-write")
			}, nil)
			if !errors.Is(err, fault) || ack != (Receipt{}) || g.persistCtx != nil {
				t.Fatalf("failed body or settle: %+v %v; settlement context %v", ack, err, g.persistCtx)
			}
			if fail == "progress" {
				events(t, g, "claim-chunk", "durable-write", "progress", "block")
			} else {
				events(t, g, "claim-chunk", "durable-write", "block")
			}
		})
	}
}

func TestFinalAndCancelEnlistJournalBeforeTransactionReturns(t *testing.T) {
	ctx := context.Background()
	gen := strings.Repeat("a", 64)
	for _, fail := range []string{"", "metadata", "journal-terminal", "skip-step"} {
		for _, mode := range []string{"chunk", "cancel"} {
			t.Run(mode+"/"+fail, func(t *testing.T) {
				g := &gateStub{fail: fail}
				f := &Flow{g}
				transaction := func(ctx context.Context, step func(context.Context, uploadfence.ApplicationTx) error) error {
					_ = g.event("begin-inventory")
					if fail == "skip-step" {
						return nil
					}
					if err := step(ctx, &txStub{}); err != nil {
						return err
					}
					if err := g.event("metadata"); err != nil {
						return err
					}
					return g.event("commit-inventory")
				}
				var err error
				prefix := []string{"claim-" + mode}
				if mode == "chunk" {
					prefix = append(prefix, "durable-write")
					var ack Receipt
					ack, err = f.Chunk(ctx, session(), gen, 2, 3, strings.NewReader("ijk"), func(_ context.Context, offset, length int64, _ io.Reader) error {
						if offset != 8 || length != 3 {
							t.Fatal("wrong final extent")
						}
						return g.event("durable-write")
					}, transaction)
					if fail == "" && ack.AcknowledgedBytes != 11 {
						t.Fatalf("missing final ACK: %+v", ack)
					}
					if fail != "" && ack != (Receipt{}) {
						t.Fatalf("ACK on failed final: %+v", ack)
					}
				} else {
					err = f.Cancel(ctx, session(), gen, 2, transaction)
				}
				prefix = append(prefix, "begin-inventory")
				if fail != "skip-step" {
					prefix = append(prefix, "journal-terminal")
				}
				if fail == "" || fail == "metadata" {
					prefix = append(prefix, "metadata")
				}
				if fail == "" {
					if err != nil {
						t.Fatal(err)
					}
					prefix = append(prefix, "commit-inventory")
				} else {
					if err == nil {
						t.Fatal("accepted unsuccessful inventory transaction")
					}
					prefix = append(prefix, "block")
				}
				events(t, g, prefix...)
			})
		}
	}
}

func TestReopenReceiptMatchesStrictClientShape(t *testing.T) {
	s := session()
	g := &gateStub{}
	f := &Flow{g}
	prev, prefix := strings.Repeat("a", 64), strings.Repeat("9", 64)
	row, err := f.Reopen(context.Background(), s, prev, 8, prefix, func(_ context.Context, binding uploadfence.Binding, size int64) (string, error) {
		if binding != s.Binding || size != 8 {
			t.Fatal("different object/extent")
		}
		return prefix, g.event("read-prefix")
	})
	if err != nil {
		t.Fatal(err)
	}
	events(t, g, "claim-read", "read-prefix", "rotate")
	encoded, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	identity, _ := s.Binding.IdentityHash()
	want := map[string]any{"schema": ReopenSchema, "ownerId": s.Owner, "targetHash": s.Binding.TargetHash,
		"bindingHash": identity, "sessionId": s.Binding.SessionID, "totalBytes": float64(11), "chunkBytes": float64(4),
		"expiresUnix": float64(1800000000), "generation": strings.Repeat("b", 64), "acknowledgedBytes": float64(8),
		"previousGeneration": prev, "fingerprintFormat": FingerprintFormat, "prefix": prefix}
	if !reflect.DeepEqual(fields, want) {
		t.Fatalf("incompatible wire shape: %s", encoded)
	}
}
