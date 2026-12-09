package audit

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent/auditlog"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/auth/requestinfo"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/gofrs/uuid"
)

const (
	defaultBufferSize = 1024
	defaultWriteLimit = 5 * time.Second
)

// Entry represents a single structured audit event captured by callers.
type Entry struct {
	ActorUserID   *int
	ActorEmail    string
	Action        string
	Category      string
	TargetType    string
	TargetID      string
	TargetName    string
	Outcome       auditlog.Outcome
	IPAddress     string
	UserAgent     string
	CorrelationID string
	Details       map[string]any
}

// Recorder asynchronously persists audit entries without blocking request paths.
type Recorder interface {
	Record(ctx context.Context, entry Entry)
	Flush(ctx context.Context) error
	Shutdown(ctx context.Context)
	Dropped() uint64
}

type recorderItem struct {
	entry   Entry
	flushCh chan error
}

type recorder struct {
	client  inventory.AuditLogClient
	logger  logging.Logger
	ch      chan recorderItem
	done    chan struct{}
	mu      sync.RWMutex
	closed  bool
	dropped atomic.Uint64
}

// NewRecorder starts a single-worker asynchronous audit recorder backed by client.
func NewRecorder(client inventory.AuditLogClient, logger logging.Logger, bufferSize ...int) Recorder {
	size := defaultBufferSize
	if len(bufferSize) > 0 && bufferSize[0] > 0 {
		size = bufferSize[0]
	}
	r := &recorder{
		client: client,
		logger: logger,
		ch:     make(chan recorderItem, size),
		done:   make(chan struct{}),
	}
	go r.run()
	return r
}

func (r *recorder) Record(ctx context.Context, entry Entry) {
	if r == nil || entry.Action == "" || entry.Category == "" {
		return
	}
	enriched := enrichFromContext(ctx, entry)

	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		return
	}
	select {
	case r.ch <- recorderItem{entry: enriched}:
	default:
		r.dropped.Add(1)
		if r.logger != nil {
			r.logger.Warning("Audit recorder buffer full; dropped action=%s", enriched.Action)
		}
	}
}

func (r *recorder) Flush(ctx context.Context) error {
	if r == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ack := make(chan error, 1)

	r.mu.RLock()
	if r.closed {
		r.mu.RUnlock()
		select {
		case <-r.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case r.ch <- recorderItem{flushCh: ack}:
		r.mu.RUnlock()
	case <-ctx.Done():
		r.mu.RUnlock()
		return ctx.Err()
	}

	select {
	case err := <-ack:
		return err
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *recorder) Shutdown(ctx context.Context) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.ch)
	}
	r.mu.Unlock()

	if ctx == nil {
		<-r.done
		return
	}
	select {
	case <-r.done:
	case <-ctx.Done():
	}
}

func (r *recorder) Dropped() uint64 {
	if r == nil {
		return 0
	}
	return r.dropped.Load()
}

func (r *recorder) run() {
	defer close(r.done)
	for item := range r.ch {
		if item.flushCh != nil {
			item.flushCh <- nil
			continue
		}
		if r.client == nil {
			continue
		}
		writeCtx, cancel := context.WithTimeout(context.Background(), defaultWriteLimit)
		_, err := r.client.Create(writeCtx, &inventory.CreateAuditLogParams{
			ActorUserID:   item.entry.ActorUserID,
			ActorEmail:    item.entry.ActorEmail,
			Action:        item.entry.Action,
			Category:      item.entry.Category,
			TargetType:    item.entry.TargetType,
			TargetID:      item.entry.TargetID,
			TargetName:    item.entry.TargetName,
			Outcome:       item.entry.Outcome,
			IPAddress:     item.entry.IPAddress,
			UserAgent:     item.entry.UserAgent,
			CorrelationID: item.entry.CorrelationID,
			Details:       item.entry.Details,
		})
		cancel()
		if err != nil && r.logger != nil {
			r.logger.Warning("Failed to write audit log (%s): %s", item.entry.Action, err)
		}
	}
}

func enrichFromContext(ctx context.Context, entry Entry) Entry {
	if entry.Outcome == "" {
		entry.Outcome = auditlog.OutcomeSuccess
	}
	if ctx == nil {
		return entry
	}
	if entry.ActorUserID == nil || entry.ActorEmail == "" {
		if u := inventory.UserFromContext(ctx); u != nil && !inventory.IsAnonymousUser(u) {
			if entry.ActorUserID == nil {
				uid := u.ID
				entry.ActorUserID = &uid
			}
			if entry.ActorEmail == "" {
				entry.ActorEmail = u.Email
			}
		}
	}
	if entry.IPAddress == "" || entry.UserAgent == "" {
		if reqInfo := requestinfo.RequestInfoFromContext(ctx); reqInfo != nil {
			if entry.IPAddress == "" {
				entry.IPAddress = reqInfo.IP
			}
			if entry.UserAgent == "" {
				entry.UserAgent = reqInfo.UserAgent
			}
		}
	}
	if entry.CorrelationID == "" {
		if cid := logging.CorrelationID(ctx); cid != uuid.Nil {
			entry.CorrelationID = cid.String()
		}
	}
	return entry
}
