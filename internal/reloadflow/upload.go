// Package uploadflow orders the operations of an explicitly negotiated local
// upload. The application supplies resolved authority, not HTTP path/ID fields.
package uploadflow

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"time"

	"github.com/wzf2000/pagenest-drive/internal/reloadfence"
)

const (
	StartSchema       = "ext-upload-reload-start/v2"
	AckSchema         = "ext-upload-reload-ack/v2"
	ReopenSchema      = "ext-upload-reload-reopen/v2"
	FingerprintFormat = "ext-upload-reload-chain-sha256-v1"
	settleTimeout     = 4 * time.Second
)

var publicOwner = regexp.MustCompile(`^[A-Za-z0-9]{1,128}$`)

// Session is constructed from a fresh authorized application lookup. It is
// never bound from JSON. Owner is the same public hash ID used by the account
// API. The journal also binds the separate internal owner and entity IDs.
type Session struct {
	Owner   string
	Binding uploadfence.Binding
}

type Receipt struct {
	Schema            string `json:"schema"`
	OwnerID           string `json:"ownerId"`
	TargetHash        string `json:"targetHash"`
	BindingHash       string `json:"bindingHash"`
	SessionID         string `json:"sessionId"`
	TotalBytes        int64  `json:"totalBytes"`
	ChunkBytes        int64  `json:"chunkBytes"`
	ExpiresUnix       int64  `json:"expiresUnix"`
	Generation        string `json:"generation"`
	AcknowledgedBytes int64  `json:"acknowledgedBytes"`
}

type ReopenReceipt struct {
	Receipt
	PreviousGeneration string `json:"previousGeneration"`
	FingerprintFormat  string `json:"fingerprintFormat"`
	Prefix             string `json:"prefix"`
}

func (s Session) receipt(schema, generation string, acknowledged int64) (Receipt, error) {
	hash, err := s.Binding.IdentityHash()
	if err != nil || len(s.Owner) > 128 || !publicOwner.MatchString(s.Owner) {
		return Receipt{}, uploadfence.ErrRefused
	}
	b := s.Binding
	return Receipt{schema, s.Owner, b.TargetHash, hash, b.SessionID, b.TotalBytes,
		b.ChunkBytes, b.ExpiresUnix, generation, acknowledged}, nil
}

type journal interface {
	RegisterOn(context.Context, uploadfence.Binding, uploadfence.ApplicationTx) (string, error)
	StartChunk(context.Context, uploadfence.Binding, string, int64) (uploadfence.Claim, error)
	StartCancel(context.Context, uploadfence.Binding, string, int64) (uploadfence.Claim, error)
	Finish(context.Context, uploadfence.Claim) error
	FinishTerminalOn(context.Context, uploadfence.Claim, uploadfence.ApplicationTx) error
	Block(context.Context, uploadfence.Claim) error
	Recover(context.Context, uploadfence.Binding, string, int64, string, uploadfence.PrefixVerifier) (string, error)
}

type Flow struct{ gate journal }

func New(gate *uploadfence.Store) *Flow {
	if gate == nil {
		return &Flow{}
	}
	return &Flow{gate}
}

// RegisterIn belongs in the placeholder+quota transaction. Hold the returned
// data until that transaction and publication of a private v2 cache entry
// have both succeeded. It exposes neither physical path nor internal IDs.
func (f *Flow) RegisterIn(ctx context.Context, session Session, tx uploadfence.ApplicationTx) (Receipt, error) {
	result, err := session.receipt(StartSchema, "", 0)
	if f == nil || f.gate == nil || err != nil || tx == nil {
		return Receipt{}, uploadfence.ErrRefused
	}
	result.Generation, err = f.gate.RegisterOn(ctx, session.Binding, tx)
	if err != nil {
		return Receipt{}, err
	}
	return result, nil
}

// DurableWrite does not open or create an object from client-supplied paths.
// It is called once after StartChunk has committed. The application rechecks
// placeholder/policy identity before opening and returns nil only after exact
// body verification, a successful Sync and Close, and durable first creation.
type DurableWrite func(context.Context, int64, int64, io.Reader) error

// TerminalTransaction must use the same outer inventory transaction for the
// provided journal step and all application metadata/entity/quota changes.
// Run the step once, under the owner/path guards, then return nil only after
// committing. An error from the step requires rollback. No filesystem or KV
// writes before commit; independent best-effort cleanup follows it.
type TerminalTransaction func(context.Context, func(context.Context, uploadfence.ApplicationTx) error) error

func (f *Flow) terminal(ctx context.Context, claim uploadfence.Claim, finish TerminalTransaction) error {
	called := false
	var result error
	err := finish(ctx, func(txctx context.Context, tx uploadfence.ApplicationTx) error {
		if called || tx == nil {
			result = uploadfence.ErrRefused
			return result
		}
		called = true
		result = f.gate.FinishTerminalOn(txctx, claim, tx)
		return result
	})
	if err != nil {
		return err
	}
	if !called {
		return uploadfence.ErrRefused
	}
	return result
}

func (f *Flow) uncertain(ctx context.Context, claim uploadfence.Claim, err error) error {
	// A disconnected client must not reopen a half-written extent. If blocking
	// also fails, the durable Writing/Canceling row still refuses further I/O.
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()
	_ = f.gate.Block(settle, claim)
	return fmt.Errorf("upload result not acknowledged: %w", err)
}

// Chunk rejects a wrong body length/index before claiming storage. It never
// calls the legacy writer, and never returns a success receipt for a partial
// write, a failed journal update, or an uncommitted application transaction.
func (f *Flow) Chunk(ctx context.Context, session Session, generation string, index, contentLength int64, body io.Reader,
	write DurableWrite, finish TerminalTransaction) (Receipt, error) {
	result, err := session.receipt(AckSchema, generation, 0)
	if f == nil || f.gate == nil || err != nil || write == nil || body == nil {
		return Receipt{}, uploadfence.ErrRefused
	}
	b := session.Binding
	last := (b.TotalBytes - 1) / b.ChunkBytes
	if index < 0 || index > last || (index == last && finish == nil) {
		return Receipt{}, uploadfence.ErrRefused
	}
	offset := index * b.ChunkBytes
	length := min(b.ChunkBytes, b.TotalBytes-offset)
	if contentLength != length || ctx.Err() != nil {
		return Receipt{}, uploadfence.ErrRefused
	}
	claim, err := f.gate.StartChunk(ctx, b, generation, index)
	if err != nil {
		return Receipt{}, err
	}
	if err := write(ctx, offset, length, body); err != nil {
		return Receipt{}, f.uncertain(ctx, claim, err)
	}
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()
	if index == last {
		err = f.terminal(settle, claim, finish)
	} else {
		err = f.gate.Finish(settle, claim)
	}
	if err != nil {
		return Receipt{}, f.uncertain(ctx, claim, err)
	}
	result.AcknowledgedBytes = offset + length
	return result, nil
}

// Reopen verifies the exact acknowledged on-disk prefix while no writer or
// cancel may start. It does not inspect or copy the client's whole file.
func (f *Flow) Reopen(ctx context.Context, session Session, generation string, acknowledged int64, clientPrefix string,
	verify uploadfence.PrefixVerifier) (ReopenReceipt, error) {
	result, err := session.receipt(ReopenSchema, generation, acknowledged)
	if f == nil || f.gate == nil || err != nil || verify == nil {
		return ReopenReceipt{}, uploadfence.ErrRefused
	}
	result.Generation, err = f.gate.Recover(ctx, session.Binding, generation, acknowledged, clientPrefix, verify)
	if err != nil {
		return ReopenReceipt{}, err
	}
	return ReopenReceipt{result, generation, FingerprintFormat, clientPrefix}, nil
}

// Cancel is only for a current exact generation and acknowledged next index.
// Do not use the legacy cancellation fallback. Physical cleanup happens only
// after the application transaction successfully cancels the exact entity.
func (f *Flow) Cancel(ctx context.Context, session Session, generation string, next int64, finish TerminalTransaction) error {
	_, err := session.receipt(AckSchema, generation, 0)
	if f == nil || f.gate == nil || err != nil || finish == nil {
		return uploadfence.ErrRefused
	}
	claim, err := f.gate.StartCancel(ctx, session.Binding, generation, next)
	if err != nil {
		return err
	}
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()
	if err := f.terminal(settle, claim, finish); err != nil {
		return f.uncertain(ctx, claim, err)
	}
	return nil
}
