package inventory

import (
	"context"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/filesearchindex"
	"github.com/wzf2000/pagenest-drive/ent/schema"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/samber/lo"
)

type (
	FileSearchIndexClient interface {
		TxOperator
		Upsert(ctx context.Context, params *UpsertFileSearchIndexParams) error
		GetByFileID(ctx context.Context, fileID int) (*ent.FileSearchIndex, error)
		DeleteByFileIDs(ctx context.Context, fileIDs ...int) error
		DeleteOrphansForOwner(ctx context.Context, ownerID int, activeFileIDs map[int]struct{}) (int, error)
		StatsByOwner(ctx context.Context, ownerID int) (int, *time.Time, error)
	}

	UpsertFileSearchIndexParams struct {
		FileID        int
		OwnerID       int
		FileName      string
		ContentText   string
		ContentSHA256 string
		Extractor     string
		IndexedAt     time.Time
	}
)

// NewFileSearchIndexClient constructs a FileSearchIndexClient backed by Ent.
func NewFileSearchIndexClient(client *ent.Client, dbType conf.DBType) FileSearchIndexClient {
	return &fileSearchIndexClient{
		client:      client,
		maxSQLParam: sqlParamLimit(dbType),
	}
}

type fileSearchIndexClient struct {
	client      *ent.Client
	maxSQLParam int
}

func (c *fileSearchIndexClient) SetClient(newClient *ent.Client) TxOperator {
	return &fileSearchIndexClient{
		client:      newClient,
		maxSQLParam: c.maxSQLParam,
	}
}

func (c *fileSearchIndexClient) GetClient() *ent.Client {
	return c.client
}

func (c *fileSearchIndexClient) Upsert(ctx context.Context, params *UpsertFileSearchIndexParams) error {
	indexedAt := params.IndexedAt
	if indexedAt.IsZero() {
		indexedAt = time.Now().UTC()
	}
	return c.client.FileSearchIndex.Create().
		SetFileID(params.FileID).
		SetOwnerID(params.OwnerID).
		SetFileName(params.FileName).
		SetContentText(params.ContentText).
		SetContentSha256(params.ContentSHA256).
		SetExtractor(params.Extractor).
		SetIndexedAt(indexedAt).
		SetNillableDeletedAt(nil).
		OnConflictColumns(filesearchindex.FieldFileID).
		UpdateNewValues().
		Exec(ctx)
}

func (c *fileSearchIndexClient) GetByFileID(ctx context.Context, fileID int) (*ent.FileSearchIndex, error) {
	return c.client.FileSearchIndex.Query().
		Where(filesearchindex.FileID(fileID)).
		Only(ctx)
}

func (c *fileSearchIndexClient) DeleteByFileIDs(ctx context.Context, fileIDs ...int) error {
	if len(fileIDs) == 0 {
		return nil
	}
	hardCtx := schema.SkipSoftDelete(ctx)
	chunkSize := max(capPageSize(c.maxSQLParam, 500, 10), 1)
	for _, chunk := range lo.Chunk(fileIDs, chunkSize) {
		if _, err := c.client.FileSearchIndex.Delete().
			Where(filesearchindex.FileIDIn(chunk...)).
			Exec(hardCtx); err != nil {
			return err
		}
	}
	return nil
}

func (c *fileSearchIndexClient) DeleteOrphansForOwner(ctx context.Context, ownerID int, activeFileIDs map[int]struct{}) (int, error) {
	existing, err := c.client.FileSearchIndex.Query().
		Where(filesearchindex.OwnerID(ownerID)).
		Select(filesearchindex.FieldFileID).
		All(ctx)
	if err != nil {
		return 0, err
	}
	var orphanIDs []int
	for _, row := range existing {
		if _, alive := activeFileIDs[row.FileID]; !alive {
			orphanIDs = append(orphanIDs, row.FileID)
		}
	}
	if len(orphanIDs) == 0 {
		return 0, nil
	}
	if err := c.DeleteByFileIDs(ctx, orphanIDs...); err != nil {
		return 0, err
	}
	return len(orphanIDs), nil
}

func (c *fileSearchIndexClient) StatsByOwner(ctx context.Context, ownerID int) (int, *time.Time, error) {
	q := c.client.FileSearchIndex.Query().Where(filesearchindex.OwnerID(ownerID))
	count, err := q.Clone().Count(ctx)
	if err != nil {
		return 0, nil, err
	}
	if count == 0 {
		return 0, nil, nil
	}
	latest, err := q.Order(filesearchindex.ByIndexedAt(sql.OrderDesc())).
		Select(filesearchindex.FieldIndexedAt).
		First(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return count, nil, nil
		}
		return count, nil, err
	}
	ts := latest.IndexedAt
	return count, &ts, nil
}
