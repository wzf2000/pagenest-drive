package inventory

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/filerequest"
	"github.com/cloudreve/Cloudreve/v4/ent/filerequestsubmission"
	"github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/util"
)

type (
	LoadFileRequestOwner  struct{}
	LoadFileRequestTarget struct{}
)

var (
	ErrFileRequestNotFound     = errors.New("file request not found")
	ErrFileRequestUnavailable  = errors.New("file request is closed, expired, or reached its file limit")
	ErrFileRequestTokenInvalid = errors.New("invalid file request token")
	ErrFileRequestSlugConflict = errors.New("file request slug already exists")
)

type (
	FileRequestClient interface {
		TxOperator
		Create(ctx context.Context, params *CreateFileRequestParams) (*ent.FileRequest, error)
		GetByID(ctx context.Context, id int) (*ent.FileRequest, error)
		GetByIDAndUser(ctx context.Context, id, uid int) (*ent.FileRequest, error)
		GetByToken(ctx context.Context, token string) (*ent.FileRequest, error)
		ListByUser(ctx context.Context, uid, fileID, page, pageSize int) ([]*ent.FileRequest, *PaginationResults, error)
		Update(ctx context.Context, id, uid int, params *UpdateFileRequestParams) (*ent.FileRequest, error)
		Delete(ctx context.Context, id, uid int) error
		TryRecordSubmission(ctx context.Context, params *RecordSubmissionParams) (*ent.FileRequestSubmission, error)
		ListSubmissions(ctx context.Context, fileRequestID, uid, page, pageSize int) ([]*ent.FileRequestSubmission, *PaginationResults, error)
	}

	CreateFileRequestParams struct {
		Token            string
		FileID           int
		UserID           int
		Title            string
		Description      string
		PasswordHash     string
		ExpiresAt        *time.Time
		MaxFileSize      int64
		MaxFiles         int
		AllowedExts      []string
		GroupBySubmitter bool
		Status           filerequest.Status
	}

	UpdateFileRequestParams struct {
		Title            *string
		Description      *string
		PasswordHash     *string
		ClearPassword    bool
		ExpiresAt        *time.Time
		ClearExpires     bool
		MaxFileSize      *int64
		MaxFiles         *int
		AllowedExts      *[]string
		GroupBySubmitter *bool
		Status           *filerequest.Status
	}

	RecordSubmissionParams struct {
		FileRequestID  int
		UploadedFileID *int
		FileName       string
		FileSize       int64
		SubmitterName  string
		SubmitterNote  string
		SubmitterIP    string
		TargetSubpath  string
	}
)

func NewFileRequestClient(client *ent.Client, dbType conf.DBType, hasher hashid.Encoder) FileRequestClient {
	return &fileRequestClient{
		client:      client,
		hasher:      hasher,
		maxSQLParam: sqlParamLimit(dbType),
	}
}

type fileRequestClient struct {
	client      *ent.Client
	hasher      hashid.Encoder
	maxSQLParam int
}

func (c *fileRequestClient) SetClient(newClient *ent.Client) TxOperator {
	return &fileRequestClient{
		client:      newClient,
		hasher:      c.hasher,
		maxSQLParam: c.maxSQLParam,
	}
}

func (c *fileRequestClient) GetClient() *ent.Client {
	return c.client
}

// HashFileRequestPassword hashes a drop-link password with a CSPRNG salt.
func HashFileRequestPassword(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	salt, err := util.SecureRandomString(16)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(salt + ":" + raw))
	return "sha256$" + salt + "$" + hex.EncodeToString(sum[:]), nil
}

// VerifyFileRequestPassword verifies a plain password against a stored hash in constant time.
func VerifyFileRequestPassword(storedHash, raw string) bool {
	if storedHash == "" {
		return true
	}
	parts := strings.Split(storedHash, "$")
	if len(parts) != 3 || parts[0] != "sha256" || parts[1] == "" {
		return false
	}
	expected, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(parts[1] + ":" + raw))
	return subtle.ConstantTimeCompare(sum[:], expected) == 1
}

func withFileRequestEagerLoading(ctx context.Context, q *ent.FileRequestQuery) *ent.FileRequestQuery {
	if v, ok := ctx.Value(LoadFileRequestOwner{}).(bool); ok && v {
		q.WithOwner(func(uq *ent.UserQuery) {
			withUserEagerLoading(ctx, uq)
		})
	}
	if v, ok := ctx.Value(LoadFileRequestTarget{}).(bool); ok && v {
		q.WithTarget(func(fq *ent.FileQuery) {
			withFileEagerLoading(ctx, fq)
		})
	}
	return q
}

func (c *fileRequestClient) Create(ctx context.Context, params *CreateFileRequestParams) (*ent.FileRequest, error) {
	status := params.Status
	if status == "" {
		status = filerequest.StatusEnabled
	}
	q := c.client.FileRequest.Create().
		SetToken(params.Token).
		SetFileID(params.FileID).
		SetUserID(params.UserID).
		SetTitle(params.Title).
		SetDescription(params.Description).
		SetMaxFileSize(params.MaxFileSize).
		SetMaxFiles(params.MaxFiles).
		SetAllowedExts(params.AllowedExts).
		SetGroupBySubmitter(params.GroupBySubmitter).
		SetStatus(status)
	if params.PasswordHash != "" {
		q.SetPasswordHash(params.PasswordHash)
	}
	if params.ExpiresAt != nil {
		q.SetExpiresAt(*params.ExpiresAt)
	}

	created, err := q.Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			return nil, ErrFileRequestSlugConflict
		}
		return nil, err
	}
	return c.GetByID(ctx, created.ID)
}

func (c *fileRequestClient) GetByID(ctx context.Context, id int) (*ent.FileRequest, error) {
	q := withFileRequestEagerLoading(ctx, c.client.FileRequest.Query().Where(filerequest.ID(id)))
	return q.Only(ctx)
}

func (c *fileRequestClient) GetByIDAndUser(ctx context.Context, id, uid int) (*ent.FileRequest, error) {
	q := withFileRequestEagerLoading(ctx, c.client.FileRequest.Query().
		Where(filerequest.ID(id), filerequest.UserID(uid)))
	return q.Only(ctx)
}

func (c *fileRequestClient) GetByToken(ctx context.Context, token string) (*ent.FileRequest, error) {
	q := withFileRequestEagerLoading(ctx, c.client.FileRequest.Query().Where(filerequest.Token(token)))
	return q.Only(ctx)
}

func (c *fileRequestClient) ListByUser(ctx context.Context, uid, fileID, page, pageSize int) ([]*ent.FileRequest, *PaginationResults, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	q := c.client.FileRequest.Query().Where(filerequest.UserID(uid))
	if fileID > 0 {
		q.Where(filerequest.FileID(fileID))
	}
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, nil, err
	}
	q = withFileRequestEagerLoading(ctx, q).
		Order(filerequest.ByID(sql.OrderDesc())).
		Offset((page - 1) * pageSize).
		Limit(pageSize)
	items, err := q.All(ctx)
	if err != nil {
		return nil, nil, err
	}
	return items, &PaginationResults{
		Page:       page,
		PageSize:   pageSize,
		TotalItems: total,
	}, nil
}

func (c *fileRequestClient) Update(ctx context.Context, id, uid int, params *UpdateFileRequestParams) (*ent.FileRequest, error) {
	existing, err := c.client.FileRequest.Query().
		Where(filerequest.ID(id), filerequest.UserID(uid)).
		Only(ctx)
	if err != nil {
		return nil, err
	}

	u := c.client.FileRequest.UpdateOne(existing)
	if params.Title != nil {
		u.SetTitle(*params.Title)
	}
	if params.Description != nil {
		u.SetDescription(*params.Description)
	}
	if params.ClearPassword {
		u.ClearPasswordHash()
	} else if params.PasswordHash != nil {
		u.SetPasswordHash(*params.PasswordHash)
	}
	if params.ClearExpires {
		u.ClearExpiresAt()
	} else if params.ExpiresAt != nil {
		u.SetExpiresAt(*params.ExpiresAt)
	}
	if params.MaxFileSize != nil {
		u.SetMaxFileSize(*params.MaxFileSize)
	}
	if params.MaxFiles != nil {
		u.SetMaxFiles(*params.MaxFiles)
	}
	if params.AllowedExts != nil {
		u.SetAllowedExts(*params.AllowedExts)
	}
	if params.GroupBySubmitter != nil {
		u.SetGroupBySubmitter(*params.GroupBySubmitter)
	}
	if params.Status != nil {
		u.SetStatus(*params.Status)
	}
	if _, err := u.Save(ctx); err != nil {
		return nil, err
	}
	return c.GetByID(ctx, id)
}

func (c *fileRequestClient) Delete(ctx context.Context, id, uid int) error {
	affected, err := c.client.FileRequest.Delete().
		Where(filerequest.ID(id), filerequest.UserID(uid)).
		Exec(ctx)
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrFileRequestNotFound
	}
	return nil
}

func (c *fileRequestClient) TryRecordSubmission(ctx context.Context, params *RecordSubmissionParams) (*ent.FileRequestSubmission, error) {
	txClient, tx, txCtx, err := WithTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer func() { _ = Rollback(tx) }()

	now := time.Now()
	affected, err := txClient.client.FileRequest.Update().
		Where(
			filerequest.ID(params.FileRequestID),
			filerequest.DeletedAtIsNil(),
			filerequest.StatusEQ(filerequest.StatusEnabled),
			filerequest.Or(filerequest.ExpiresAtIsNil(), filerequest.ExpiresAtGT(now)),
			filerequest.HasOwnerWith(user.StatusEQ(user.StatusActive)),
			func(s *sql.Selector) {
				s.Where(sql.Or(
					sql.EQ(s.C(filerequest.FieldMaxFiles), 0),
					sql.P(func(b *sql.Builder) {
						b.Ident(s.C(filerequest.FieldSubmittedCount)).WriteString(" < ").Ident(s.C(filerequest.FieldMaxFiles))
					}),
				))
			},
		).
		AddSubmittedCount(1).
		Save(txCtx)
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrFileRequestUnavailable
	}

	subCreate := txClient.client.FileRequestSubmission.Create().
		SetFileRequestID(params.FileRequestID).
		SetFileName(params.FileName).
		SetFileSize(params.FileSize).
		SetSubmitterName(params.SubmitterName).
		SetSubmitterNote(params.SubmitterNote).
		SetSubmitterIP(params.SubmitterIP).
		SetTargetSubpath(params.TargetSubpath)
	if params.UploadedFileID != nil {
		subCreate.SetUploadedFileID(*params.UploadedFileID)
	}
	sub, err := subCreate.Save(txCtx)
	if err != nil {
		return nil, err
	}
	if err := Commit(tx); err != nil {
		return nil, err
	}
	if !tx.inherited {
		sub.Unwrap()
	}
	return sub, nil
}

func (c *fileRequestClient) ListSubmissions(ctx context.Context, fileRequestID, uid, page, pageSize int) ([]*ent.FileRequestSubmission, *PaginationResults, error) {
	exists, err := c.client.FileRequest.Query().
		Where(filerequest.ID(fileRequestID), filerequest.UserID(uid)).
		Exist(ctx)
	if err != nil {
		return nil, nil, err
	}
	if !exists {
		return nil, nil, ErrFileRequestNotFound
	}
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	q := c.client.FileRequestSubmission.Query().
		Where(filerequestsubmission.FileRequestID(fileRequestID))
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, nil, err
	}
	items, err := q.Order(filerequestsubmission.ByID(sql.OrderDesc())).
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
