package inventory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/entity"
	"github.com/cloudreve/Cloudreve/v4/ent/schema"
	"github.com/cloudreve/Cloudreve/v4/ent/storagepolicy"
	"github.com/cloudreve/Cloudreve/v4/ent/storagescrubrun"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
)

var (
	ErrScrubRunNotFound = errors.New("storage scrub run not found")
)

type (
	ScrubRunClient interface {
		TxOperator
		CreateRun(ctx context.Context, params *CreateScrubRunParams) (*ent.StorageScrubRun, error)
		UpdateRun(ctx context.Context, id int, params *UpdateScrubRunParams) (*ent.StorageScrubRun, error)
		GetRun(ctx context.Context, id int) (*ent.StorageScrubRun, error)
		ListRuns(ctx context.Context, page, pageSize int) ([]*ent.StorageScrubRun, *PaginationResults, error)
		ListLocalPolicies(ctx context.Context, policyID *int) ([]*ent.StoragePolicy, error)
		ListEntitiesByPolicy(ctx context.Context, policyID int, includeSoftDeleted bool, afterID, limit int) ([]*ent.Entity, error)
		CountFileEntityLinks(ctx context.Context, entityIDs []int) (map[int]int, error)
		FixEntityRefcountAtomic(ctx context.Context, entityID int) (oldCount int, newCount int, changed bool, err error)
	}

	CreateScrubRunParams struct {
		PolicyID    *int
		Mode        storagescrubrun.Mode
		Status      storagescrubrun.Status
		TriggeredBy *int
		StartedAt   time.Time
		Summary     *types.StorageScrubSummary
	}

	UpdateScrubRunParams struct {
		Status               storagescrubrun.Status
		ScannedEntities      int64
		ScannedFilesOnDisk   int64
		MissingPhysicalCount int64
		OrphanFileCount      int64
		OrphanBytes          int64
		RefcountDriftCount   int64
		RepairedCount        int64
		Summary              *types.StorageScrubSummary
		FinishedAt           *time.Time
	}
)

func NewScrubRunClient(client *ent.Client, dbType conf.DBType) ScrubRunClient {
	return &scrubRunClient{
		client:      client,
		maxSQLParam: sqlParamLimit(dbType),
	}
}

type scrubRunClient struct {
	client      *ent.Client
	maxSQLParam int
}

func (c *scrubRunClient) SetClient(newClient *ent.Client) TxOperator {
	return &scrubRunClient{client: newClient, maxSQLParam: c.maxSQLParam}
}

func (c *scrubRunClient) GetClient() *ent.Client {
	return c.client
}

func (c *scrubRunClient) CreateRun(ctx context.Context, params *CreateScrubRunParams) (*ent.StorageScrubRun, error) {
	q := c.client.StorageScrubRun.Create().
		SetMode(params.Mode).
		SetStatus(params.Status).
		SetStartedAt(params.StartedAt)
	if params.PolicyID != nil && *params.PolicyID > 0 {
		q.SetPolicyID(*params.PolicyID)
	}
	if params.TriggeredBy != nil && *params.TriggeredBy > 0 {
		q.SetTriggeredBy(*params.TriggeredBy)
	}
	if params.Summary != nil {
		q.SetSummary(params.Summary)
	}
	return q.Save(ctx)
}

func (c *scrubRunClient) UpdateRun(ctx context.Context, id int, params *UpdateScrubRunParams) (*ent.StorageScrubRun, error) {
	q := c.client.StorageScrubRun.UpdateOneID(id).
		SetStatus(params.Status).
		SetScannedEntities(params.ScannedEntities).
		SetScannedFilesOnDisk(params.ScannedFilesOnDisk).
		SetMissingPhysicalCount(params.MissingPhysicalCount).
		SetOrphanFileCount(params.OrphanFileCount).
		SetOrphanBytes(params.OrphanBytes).
		SetRefcountDriftCount(params.RefcountDriftCount).
		SetRepairedCount(params.RepairedCount)
	if params.Summary != nil {
		q.SetSummary(params.Summary)
	}
	if params.FinishedAt != nil {
		q.SetFinishedAt(*params.FinishedAt)
	}
	return q.Save(ctx)
}

func (c *scrubRunClient) GetRun(ctx context.Context, id int) (*ent.StorageScrubRun, error) {
	r, err := c.client.StorageScrubRun.Get(ctx, id)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrScrubRunNotFound
		}
		return nil, err
	}
	return r, nil
}

func (c *scrubRunClient) ListRuns(ctx context.Context, page, pageSize int) ([]*ent.StorageScrubRun, *PaginationResults, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	q := c.client.StorageScrubRun.Query()
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, nil, err
	}
	items, err := q.
		Order(storagescrubrun.ByCreatedAt(sql.OrderDesc()), storagescrubrun.ByID(sql.OrderDesc())).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}
	return items, &PaginationResults{
		Page:       page,
		PageSize:   pageSize,
		TotalItems: total,
	}, nil
}

func (c *scrubRunClient) ListLocalPolicies(ctx context.Context, policyID *int) ([]*ent.StoragePolicy, error) {
	q := c.client.StoragePolicy.Query().Where(storagepolicy.TypeEQ(types.PolicyTypeLocal))
	if policyID != nil && *policyID > 0 {
		q = q.Where(storagepolicy.ID(*policyID))
	}
	return q.Order(storagepolicy.ByID(sql.OrderAsc())).All(ctx)
}

func (c *scrubRunClient) ListEntitiesByPolicy(ctx context.Context, policyID int, includeSoftDeleted bool, afterID, limit int) ([]*ent.Entity, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	queryCtx := ctx
	if includeSoftDeleted {
		queryCtx = schema.SkipSoftDelete(ctx)
	}
	q := c.client.Entity.Query().
		Where(entity.StoragePolicyEntities(policyID))
	if afterID > 0 {
		q = q.Where(entity.IDGT(afterID))
	}
	return q.Order(entity.ByID(sql.OrderAsc())).Limit(limit).All(queryCtx)
}

func (c *scrubRunClient) CountFileEntityLinks(ctx context.Context, entityIDs []int) (map[int]int, error) {
	counts := make(map[int]int, len(entityIDs))
	if len(entityIDs) == 0 {
		return counts, nil
	}
	batchSize := capPageSize(c.maxSQLParam, 500, 10)
	if batchSize < 1 {
		batchSize = 100
	}

	for start := 0; start < len(entityIDs); start += batchSize {
		end := start + batchSize
		if end > len(entityIDs) {
			end = len(entityIDs)
		}
		chunk := entityIDs[start:end]
		placeholders := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for i, id := range chunk {
			placeholders[i] = "?"
			args[i] = id
		}
		query := fmt.Sprintf(
			"SELECT entity_id, COUNT(*) FROM file_entities WHERE entity_id IN (%s) GROUP BY entity_id",
			strings.Join(placeholders, ","),
		)
		rows, err := c.client.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("count file_entities links: %w", err)
		}
		for rows.Next() {
			var eid, cnt int
			if scanErr := rows.Scan(&eid, &cnt); scanErr != nil {
				_ = rows.Close()
				return nil, scanErr
			}
			counts[eid] = cnt
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return counts, nil
}

func (c *scrubRunClient) FixEntityRefcountAtomic(ctx context.Context, entityID int) (int, int, bool, error) {
	mapped, tx, txCtx, err := WithTx(ctx, c)
	if err != nil {
		return 0, 0, false, err
	}
	defer func() {
		if !tx.finished && !tx.inherited {
			_ = Rollback(tx)
		}
	}()

	q := mapped.client.Entity.Query().Where(entity.ID(entityID))
	if mapped.client.Dialect() != dialect.SQLite {
		q = q.Where(func(s *sql.Selector) {
			s.ForUpdate()
		})
	}
	entModel, err := q.Only(txCtx)
	if err != nil {
		return 0, 0, false, err
	}

	rows, err := mapped.client.QueryContext(txCtx, "SELECT COUNT(*) FROM file_entities WHERE entity_id = ?", entityID)
	if err != nil {
		return 0, 0, false, err
	}
	actual := 0
	if rows.Next() {
		if scanErr := rows.Scan(&actual); scanErr != nil {
			_ = rows.Close()
			return 0, 0, false, scanErr
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, 0, false, err
	}
	if err := rows.Close(); err != nil {
		return 0, 0, false, err
	}

	if entModel.ReferenceCount == actual {
		if err := Commit(tx); err != nil {
			return entModel.ReferenceCount, actual, false, err
		}
		return entModel.ReferenceCount, actual, false, nil
	}

	if err := mapped.client.Entity.UpdateOneID(entityID).SetReferenceCount(actual).Exec(txCtx); err != nil {
		return 0, 0, false, err
	}
	if err := Commit(tx); err != nil {
		return 0, 0, false, err
	}
	return entModel.ReferenceCount, actual, true, nil
}
